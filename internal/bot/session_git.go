package bot

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/acoshift/grokwork/internal/gitworktree"
	"github.com/acoshift/grokwork/internal/sessionstore"
)

// The web and MCP side of /checkpoint, /restore, /sync, /verify, /hand-off, and
// /link. Callers check access and write the audit row.

var (
	errSessionBusy  = errors.New("the session is running or has queued work: wait for it with session_wait, or cancel it")
	errNoWorktree   = errors.New("the session has no worktree: it is made by the first run and removed once the work is done")
	errNoCheckpoint = errors.New("no such checkpoint: session_get lists them")
)

// whileIdle runs fn with no run on threadID, and holds back new ones until fn
// returns. Keep fn short: everything that looks at the session's run waits too.
func (b *Bot) whileIdle(threadID string, fn func() error) error {
	st := b.stateFor(threadID)
	st.mu.Lock()
	defer st.mu.Unlock()
	if st.job != nil || len(st.queue) > 0 || (b.resumeEnabled() && b.runs != nil && b.runs.HasWork(threadID)) {
		return errSessionBusy
	}
	return fn()
}

func (b *Bot) worktreeSession(threadID string) (sessionstore.Entry, error) {
	e, ok := b.sessions.Get(threadID)
	if !ok {
		return e, errors.New("no session")
	}
	repos := liveRepos(e)
	if len(repos) == 0 || slices.ContainsFunc(repos, func(r sessionstore.SessionRepo) bool { return !gitworktree.IsManagedBranch(r.Branch) }) {
		return e, errNoWorktree
	}
	return e, nil
}

// liveRepos lists the repositories whose worktree is there now.
func liveRepos(e sessionstore.Entry) []sessionstore.SessionRepo {
	return slices.DeleteFunc(e.WorkRepos(), func(r sessionstore.SessionRepo) bool { return !dirExists(r.Cwd) })
}

// CheckpointSession records the worktree's current commit, to restore later.
func (b *Bot) CheckpointSession(threadID string, actor Actor, label string) (sessionstore.CheckpointMeta, error) {
	e, err := b.worktreeSession(threadID)
	if err != nil {
		return sessionstore.CheckpointMeta{}, err
	}
	return b.createCheckpoint(threadID, e, actor, label)
}

// RestoreSession resets the worktree to a checkpoint, the latest when id is
// empty. force also discards uncommitted changes.
func (b *Bot) RestoreSession(threadID, id string, force bool) (sessionstore.CheckpointMeta, error) {
	e, err := b.worktreeSession(threadID)
	if err != nil {
		return sessionstore.CheckpointMeta{}, err
	}
	cp, ok := e.LatestCheckpoint()
	if id != "" {
		cp, ok = e.FindCheckpoint(id)
	}
	if !ok {
		return sessionstore.CheckpointMeta{}, errNoCheckpoint
	}
	err = b.whileIdle(threadID, func() error { return b.resetToCheckpoint(threadID, e, cp, force) })
	if errors.Is(err, errDirtyWorktree) {
		err = errors.New("the worktree has uncommitted changes: pass force true to discard them")
	}
	return cp, err
}

// SyncResult is what SyncSession did. With Conflicts, it changed nothing.
type SyncResult struct {
	// Base is the branch merged in. With several repositories it is that of the
	// first one, or of the one that conflicts.
	Base      string
	Head      string
	Conflicts []string // files, each after its repository's name if there are several
}

// SyncSession fetches origin and merges the primary branch into the session's
// branch, without pushing, in every repository the session works in. If one
// conflicts, all of them are put back.
func (b *Bot) SyncSession(ctx context.Context, threadID string) (SyncResult, error) {
	e, err := b.worktreeSession(threadID)
	if err != nil {
		return SyncResult{}, err
	}
	if b.isThreadBusy(threadID) {
		return SyncResult{}, errSessionBusy
	}
	repos := liveRepos(e)
	named := func(r sessionstore.SessionRepo, err error) error {
		if err != nil && len(repos) > 1 {
			return fmt.Errorf("%s: %w", r.Name, err)
		}
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, 3*time.Minute)
	defer cancel()
	out := SyncResult{}
	bases := make([]string, len(repos))
	for i, r := range repos {
		g := b.cfg.ProjectGrokOriginSettings(e.Project)
		if len(e.Repos) > 0 {
			g = b.cfg.GrokOriginSettingsForPath(r.MainCwd)
		}
		if err := gitworktree.FetchOriginOpts(ctx, r.Cwd, gitworktree.FetchOpts{PreferGrokOrigin: g.Prefer, GrokOriginRepo: g.Repo}); err != nil {
			return SyncResult{}, named(r, fmt.Errorf("fetch: %w", err))
		}
		if len(e.Repos) > 0 {
			bases[i], _, err = gitworktree.ResolvePrimaryBranch(ctx, r.MainCwd, b.cfg.ProjectPrimaryBranch(e.Project))
		} else {
			bases[i], err = b.sessionPrimaryBranch(ctx, e)
		}
		if err != nil {
			return out, named(r, err)
		}
	}
	out.Base = bases[0]
	// The merge must not be cut off halfway by a caller that hangs up.
	mctx, mcancel := context.WithTimeout(context.WithoutCancel(ctx), time.Minute)
	defer mcancel()
	err = b.whileIdle(threadID, func() error {
		heads := make([]string, len(repos))
		for i, r := range repos {
			if branch := gitworktree.HeadBranchName(mctx, r.Cwd); branch != r.Branch {
				return named(r, fmt.Errorf("the worktree is on branch %q, not the session's %q", branch, r.Branch))
			}
			// Undoing a merge would also undo changes made before it.
			dirty, err := gitworktree.WorkingTreeDirty(mctx, r.Cwd)
			if err != nil {
				return named(r, err)
			}
			if dirty {
				return named(r, errors.New("the worktree has uncommitted changes: have the session commit them first"))
			}
			if heads[i], err = gitworktree.HeadSHA(mctx, r.Cwd); err != nil {
				return named(r, err)
			}
		}
		for i, r := range repos {
			mergeErr := gitworktree.MergeOriginBase(mctx, r.Cwd, bases[i])
			if mergeErr == nil {
				continue
			}
			files, _ := gitworktree.ConflictedFiles(mctx, r.Cwd)
			abortErr := gitworktree.AbortMerge(mctx, r.Cwd)
			for k := range i {
				if err := gitworktree.HardResetToSHA(mctx, repos[k].Cwd, heads[k]); err != nil {
					return named(repos[k], fmt.Errorf("could not undo its merge: %w", err))
				}
			}
			if len(files) == 0 { // a hook refused it, or it never began: then there is nothing to abort
				return named(r, mergeErr)
			}
			if len(repos) > 1 {
				for k := range files {
					files[k] = r.Name + "/" + files[k]
				}
			}
			out.Base, out.Conflicts = bases[i], files
			return named(r, abortErr)
		}
		return nil
	})
	if err != nil {
		return out, err
	}
	out.Head, _ = gitworktree.HeadSHA(mctx, repos[0].Cwd)
	return out, nil
}

func (b *Bot) sessionPrimaryBranch(ctx context.Context, e sessionstore.Entry) (string, error) {
	if base := strings.TrimSpace(e.PrimaryBranch); base != "" {
		return base, nil
	}
	repo := e.MainCwd
	if repo == "" {
		repo, _ = b.cfg.ProjectPath(e.Project)
	}
	if repo == "" {
		repo = e.Cwd
	}
	name, _, err := gitworktree.ResolvePrimaryBranch(ctx, repo, b.cfg.ProjectPrimaryBranch(e.Project))
	return name, err
}

// StartVerify runs the project's verify commands (all of them when name is
// empty) in the session's worktree, in the background. The result is stored as
// the session's LastVerify, and done is told whether all passed.
func (b *Bot) StartVerify(threadID, name string, done func(names []string, err error)) ([]string, error) {
	e, ok := b.sessions.Get(threadID)
	if !ok {
		return nil, errors.New("no session")
	}
	if !dirExists(e.Cwd) && len(liveRepos(e)) == 0 {
		return nil, errNoWorktree
	}
	cmds := b.cfg.ProjectVerifyCommands(e.Project)
	if len(cmds) == 0 {
		return nil, errors.New("this project has no verify commands: an admin sets them in the project's settings")
	}
	run := filterVerifyCmds(cmds, name)
	if len(run) == 0 {
		var known []string
		for _, c := range cmds {
			known = append(known, c.Name)
		}
		return nil, fmt.Errorf("no such verify command: this project has %s", strings.Join(known, ", "))
	}
	run, dirs, err := b.verifyDirs(e, run, name != "" && !strings.EqualFold(name, "all"))
	if err != nil {
		return nil, err
	}
	if b.isThreadBusy(threadID) {
		return nil, errSessionBusy
	}
	if _, busy := b.verifying.LoadOrStore(threadID, true); busy {
		return nil, errors.New("a verify is already running for this session")
	}
	var names []string
	for _, c := range run {
		names = append(names, c.Name)
	}
	go func() {
		defer b.verifying.Delete(threadID)
		var results []verifyResult
		var err error
		for i, c := range run {
			res := b.runOneVerify(dirs[i], c)
			results = append(results, res)
			if !res.OK {
				err = errVerifyFailed
			}
		}
		b.storeLastVerify(threadID, results, "")
		done(names, err)
	}()
	return names, nil
}

// Verifying reports whether StartVerify is still running for the session.
func (b *Bot) Verifying(threadID string) bool {
	_, ok := b.verifying.Load(threadID)
	return ok
}

// HandOffSession makes to the session's owner and keeps the last one as
// co-owner. The caller has checked that to may see the project.
func (b *Bot) HandOffSession(threadID string, from, to Actor) error {
	if to.ID == "" || to.ID == from.ID {
		return errors.New("hand off to someone else: use session_claim to take it yourself")
	}
	_, ok, err := b.sessions.Patch(threadID, func(e *sessionstore.Entry) {
		if !e.HasOwner() && from.ID != "" {
			e.SetOwner(from.ID, from.String())
		}
		e.HandOff(to.ID, to.String())
	})
	if err == nil && !ok {
		err = errors.New("no session")
	}
	return err
}

// LinkIssue binds a GitHub, Linear, or ClickUp ticket to the session. text is as
// in /link: a reference, or a keyword (fixes, refs) and a reference.
func (b *Bot) LinkIssue(threadID, text string) ([]sessionstore.TrackedIssue, error) {
	e, ok := b.sessions.Get(threadID)
	if !ok {
		return nil, errors.New("no session")
	}
	keyword, rest := splitLinkKeyword(strings.TrimSpace(text))
	refs, err := b.parseLinkRefs(e.Project, e, rest)
	if err != nil {
		return nil, err
	}
	if len(refs) == 0 {
		return nil, errors.New("could not read an issue from ref: use #42, owner/repo#42, an issue URL, or a Linear or ClickUp id")
	}
	for i := range refs {
		if keyword != "" {
			refs[i].Keyword = keyword
		}
	}
	out, _, err := b.sessions.Patch(threadID, func(ent *sessionstore.Entry) {
		for _, iss := range refs {
			ent.UpsertIssueForceKeyword(iss)
		}
	})
	for i := range refs {
		if full, ok := out.FindIssue(refs[i].DisplayRef()); ok {
			refs[i] = full
		}
	}
	return refs, err
}

// UnlinkIssue drops one ticket from the session.
func (b *Bot) UnlinkIssue(threadID, ref string) (string, error) {
	removed, found := "", false
	_, _, err := b.sessions.Patch(threadID, func(e *sessionstore.Entry) {
		if iss, ok := e.FindIssue(ref); ok {
			removed = iss.DisplayRef()
		}
		found = e.RemoveIssue(ref)
	})
	if err == nil && !found {
		err = errors.New("no linked issue matches ref")
	}
	return removed, err
}
