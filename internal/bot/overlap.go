package bot

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/acoshift/grokwork/internal/ghpr"
	"github.com/acoshift/grokwork/internal/gitworktree"
	"github.com/acoshift/grokwork/internal/sessionstore"
)

// Sessions that change the same files end in merge conflicts. A scan keeps the list of
// files that each active session changes, so that people and agents see it while there
// is still something to do about it. It is information only and stops nobody.

const (
	overlapTick    = time.Minute
	overlapTimeout = 30 * time.Second
	overlapRetry   = 10 * time.Minute
	// overlapIdle is how long a session without a pull request counts as active after
	// its last run. One with an open pull request counts until that is old.
	overlapIdle     = 3 * 24 * time.Hour
	overlapMaxFiles = 2000
	// overlapPromptMax is the most bytes of the list in a prompt.
	overlapPromptMax = 3000
)

// How a file that two sessions change will merge.
const (
	OverlapConflict = "conflict"
	OverlapClean    = "clean"
	// OverlapUnknown is for changes that are not committed yet.
	OverlapUnknown = "unknown"
)

// Overlap is another session that changes the same files.
type Overlap struct {
	ThreadID string
	State    string
	// Files are the shared ones, the ones that conflict first.
	Files []string
}

// branchWork is what one session changes in one repository.
type branchWork struct {
	threadID string
	repo     string // the main checkout, which its worktrees share
	branch   string
	changed  gitworktree.Changed
	prs      []string // keys of the session's pull requests
	prNumber int
}

type cachedWork struct {
	stamp string
	work  []branchWork
	// retryAt is set when the worktree could not be read.
	retryAt time.Time
}

func (b *Bot) startOverlapScan() {
	go func() {
		ctx := b.bgContext()
		for sleepCtx(ctx, overlapTick) {
			b.scanOverlaps(ctx, time.Now())
		}
	}()
}

// overlapActive reports whether a session's changes are still on their way to the main
// branch. A session that is done counts while its pull request is open: agents end
// theirs as soon as they opened one.
func overlapActive(e sessionstore.Entry, busy bool, now time.Time) bool {
	if e.OwnerOnly() || e.IsPRReview() || e.IsPRAsk() || e.EffectiveLabel() == sessionstore.LabelAbandoned {
		return false
	}
	if busy {
		return true
	}
	at, _ := sessionstore.ParseStamp(e.UpdatedAt)
	if len(e.OpenPRs()) > 0 {
		return now.Sub(at) < oldPRAfter
	}
	return !sessionstore.IsTerminalLabel(e.EffectiveLabel()) && now.Sub(at) < overlapIdle
}

// scanOverlaps is only ever run by one goroutine: b.overlapCache and b.overlapMerges
// are its own.
func (b *Bot) scanOverlaps(ctx context.Context, now time.Time) {
	if b.sessions == nil || b.stopping.Load() {
		return
	}
	cache := map[string]cachedWork{}
	byProject := map[string][]branchWork{}
	for _, listed := range b.sessions.List() {
		e := listed.Entry
		e.NormalizePRs()
		repos := e.WorkRepos()
		busy := b.isThreadBusy(listed.ThreadID)
		if len(repos) == 0 || b.cfg.ProjectDisabled(e.Project) || !overlapActive(e, busy, now) {
			continue
		}
		// An idle session's files are read again only after something happened to it.
		stamp := e.UpdatedAt
		if busy {
			stamp = ""
		}
		got, ok := b.overlapCache[listed.ThreadID]
		if !ok || stamp == "" || got.stamp != stamp || !got.retryAt.IsZero() && now.After(got.retryAt) {
			got = cachedWork{stamp: stamp}
			var err error
			if got.work, err = b.sessionWork(ctx, listed.ThreadID, e, repos); err != nil {
				log.Printf("warn: overlap thread=%s: %v", listed.ThreadID, err)
				got.retryAt = now.Add(overlapRetry)
			}
		}
		if ctx.Err() != nil {
			return
		}
		cache[listed.ThreadID] = got
		byProject[e.Project] = append(byProject[e.Project], got.work...)
	}
	merges := map[[2]string][]string{}
	overlaps := map[string][]Overlap{}
	for _, works := range byProject {
		b.compareWork(ctx, works, merges, overlaps)
	}
	if ctx.Err() != nil {
		return
	}
	b.overlapCache, b.overlapMerges = cache, merges
	b.overlapMu.Lock()
	defer b.overlapMu.Unlock()
	if !overlapsEqual(b.overlaps, overlaps) {
		b.overlapRev++
	}
	b.overlaps, b.overlapWork = overlaps, byProject
}

func overlapsEqual(a, b map[string][]Overlap) bool {
	if len(a) != len(b) {
		return false
	}
	for id, list := range a {
		if !slices.EqualFunc(list, b[id], func(x, y Overlap) bool {
			return x.ThreadID == y.ThreadID && x.State == y.State && slices.Equal(x.Files, y.Files)
		}) {
			return false
		}
	}
	return true
}

func (b *Bot) sessionWork(ctx context.Context, threadID string, e sessionstore.Entry, repos []sessionstore.SessionRepo) ([]branchWork, error) {
	ctx, cancel := context.WithTimeout(ctx, overlapTimeout)
	defer cancel()
	var keys []string
	for _, pr := range e.PRs {
		if k := pr.PRKey(); k != "" {
			keys = append(keys, k)
		}
	}
	var out []branchWork
	var errs []error
	for _, r := range repos {
		// Without a worktree of its own, a folder has everybody's changes in it.
		if r.Cwd == "" || r.Cwd == r.MainCwd || !gitworktree.IsRepo(r.Cwd) {
			continue
		}
		w := branchWork{threadID: threadID, repo: r.MainCwd, branch: r.Branch, prs: keys}
		preferred := b.cfg.ProjectPrimaryBranch(e.Project)
		for _, pr := range e.OpenPRs() {
			if pr.HeadRef == r.Branch {
				preferred, w.prNumber = cmp.Or(pr.BaseRef, preferred), pr.Number
			}
		}
		base, err := detectBaseRef(ctx, r.Cwd, preferred)
		if err == nil {
			w.changed, err = gitworktree.ChangedFiles(ctx, r.Cwd, base)
		}
		if err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", r.Name, err))
			continue
		}
		// Nobody resolves a conflict in a generated file by hand.
		w.changed.Files = slices.DeleteFunc(w.changed.Files, func(f string) bool { return ghpr.IsGeneratedPath(f) || isAgentMetaPath(f) })
		w.changed.Files = w.changed.Files[:min(len(w.changed.Files), overlapMaxFiles)]
		if len(w.changed.Files) > 0 {
			out = append(out, w)
		}
	}
	return out, errors.Join(errs...)
}

// sameWork reports whether two sessions work on one change together, such as a fix
// session on another one's pull request.
func sameWork(a, b branchWork) bool {
	return a.threadID == b.threadID || a.branch == b.branch ||
		slices.ContainsFunc(a.prs, func(k string) bool { return slices.Contains(b.prs, k) })
}

func (b *Bot) compareWork(ctx context.Context, works []branchWork, merges map[[2]string][]string, out map[string][]Overlap) {
	add := func(id string, o Overlap) {
		// In a project with several repositories, two sessions can meet in more than one.
		if i := slices.IndexFunc(out[id], func(x Overlap) bool { return x.ThreadID == o.ThreadID }); i >= 0 {
			prev := &out[id][i]
			prev.Files = append(prev.Files, o.Files...)
			if overlapRank(o.State) < overlapRank(prev.State) {
				prev.State = o.State
			}
			return
		}
		out[id] = append(out[id], o)
	}
	several := severalRepos(works)
	for i, x := range works {
		for _, y := range works[i+1:] {
			if x.repo != y.repo || sameWork(x, y) {
				continue
			}
			shared := sharedFiles(x.changed.Files, y.changed.Files)
			if len(shared) == 0 {
				continue
			}
			state, files := b.overlapState(ctx, x, y, shared, merges)
			for i, f := range files {
				files[i] = workFile(several, x.repo, f)
			}
			add(x.threadID, Overlap{ThreadID: y.threadID, State: state, Files: files})
			add(y.threadID, Overlap{ThreadID: x.threadID, State: state, Files: slices.Clone(files)})
		}
	}
	for _, list := range out {
		slices.SortFunc(list, func(a, b Overlap) int {
			return cmp.Or(cmp.Compare(overlapRank(a.State), overlapRank(b.State)), cmp.Compare(len(b.Files), len(a.Files)), strings.Compare(a.ThreadID, b.ThreadID))
		})
	}
}

func severalRepos(works []branchWork) bool {
	return slices.ContainsFunc(works, func(w branchWork) bool { return w.repo != works[0].repo })
}

// workFile names a file, with its repository when the project has several.
func workFile(several bool, repo, file string) string {
	if several {
		return filepath.Base(repo) + ": " + file
	}
	return file
}

func overlapRank(state string) int {
	return slices.Index([]string{OverlapConflict, OverlapUnknown, OverlapClean}, state)
}

// sharedFiles returns what is in both sorted lists.
func sharedFiles(a, b []string) []string {
	var out []string
	for _, f := range a {
		if _, ok := slices.BinarySearch(b, f); ok {
			out = append(out, f)
		}
	}
	return out
}

// overlapState merges the commits of both sessions as a test, in no worktree.
func (b *Bot) overlapState(ctx context.Context, x, y branchWork, shared []string, merges map[[2]string][]string) (string, []string) {
	key := [2]string{min(x.changed.Head, y.changed.Head), max(x.changed.Head, y.changed.Head)}
	conflicts, ok := b.overlapMerges[key]
	if !ok {
		cctx, cancel := context.WithTimeout(ctx, overlapTimeout)
		defer cancel()
		var err error
		if conflicts, err = gitworktree.MergeConflicts(cctx, x.repo, key[0], key[1]); err != nil {
			if ctx.Err() == nil {
				log.Printf("warn: overlap %s and %s: %v", x.threadID, y.threadID, err)
			}
			return OverlapUnknown, shared
		}
	}
	merges[key] = conflicts
	// A conflict in another file is between one of them and the main branch.
	bad := func(f string) bool { return slices.Contains(conflicts, f) }
	if slices.ContainsFunc(shared, bad) {
		slices.SortStableFunc(shared, func(a, b string) int {
			return cmp.Compare(btoi(!bad(a)), btoi(!bad(b)))
		})
		return OverlapConflict, shared
	}
	if slices.ContainsFunc(shared, func(f string) bool {
		return slices.Contains(x.changed.Dirty, f) || slices.Contains(y.changed.Dirty, f)
	}) {
		return OverlapUnknown, shared
	}
	return OverlapClean, shared
}

func btoi(v bool) int {
	if v {
		return 1
	}
	return 0
}

// Overlaps lists the sessions that change files this one changes too, the ones that
// conflict first. It can be a minute old.
func (b *Bot) Overlaps(threadID string) []Overlap {
	if b == nil {
		return nil
	}
	b.overlapMu.Lock()
	defer b.overlapMu.Unlock()
	return slices.Clone(b.overlaps[threadID])
}

// SetOverlapsForTest stands in for a scan.
func SetOverlapsForTest(b *Bot, overlaps map[string][]Overlap) {
	b.overlapMu.Lock()
	defer b.overlapMu.Unlock()
	b.overlaps = overlaps
	b.overlapRev++
}

// OverlapRev changes with every change of what Overlaps returns.
func (b *Bot) OverlapRev() uint64 {
	if b == nil {
		return 0
	}
	b.overlapMu.Lock()
	defer b.overlapMu.Unlock()
	return b.overlapRev
}

// overlapPromptBlock tells an agent that will change code which files other sessions
// change now. It names branches and never what a session is about, because a session's
// title can come from text that strangers wrote.
func (b *Bot) overlapPromptBlock(threadID, project string, pol RunPolicy) string {
	if pol.PrefixKind != "remote" {
		return ""
	}
	var keys []string
	if e, ok := b.sessions.Get(threadID); ok {
		e.NormalizePRs()
		for _, pr := range e.PRs {
			keys = append(keys, pr.PRKey())
		}
	}
	b.overlapMu.Lock()
	mine, works := b.overlaps[threadID], b.overlapWork[project]
	b.overlapMu.Unlock()

	shared := map[string]bool{}
	for _, o := range mine {
		for _, f := range o.Files {
			shared[f] = true
		}
	}
	type entry struct {
		file string
		who  []string
	}
	byFile := map[string]*entry{}
	several := severalRepos(works)
	for _, w := range works {
		if sameWork(w, branchWork{threadID: threadID, prs: keys}) {
			continue
		}
		who := "`" + w.branch + "`"
		if w.prNumber > 0 {
			who += fmt.Sprintf(" (PR #%d)", w.prNumber)
		}
		for _, f := range w.changed.Files {
			if len(f) > 200 || strings.ContainsFunc(f, func(r rune) bool { return r < ' ' || r == '`' }) {
				continue
			}
			name := workFile(several, w.repo, f)
			if byFile[name] == nil {
				byFile[name] = &entry{file: name}
			}
			byFile[name].who = append(byFile[name].who, who)
		}
	}
	if len(byFile) == 0 {
		return ""
	}
	list := make([]*entry, 0, len(byFile))
	for _, x := range byFile {
		list = append(list, x)
	}
	slices.SortFunc(list, func(x, y *entry) int {
		return cmp.Or(cmp.Compare(btoi(!shared[x.file]), btoi(!shared[y.file])), cmp.Compare(len(y.who), len(x.who)), strings.Compare(x.file, y.file))
	})
	var sb strings.Builder
	sb.WriteString("Other sessions change this project now, each on its own branch. These are the files they change. If your task does not need one of them, leave it alone. If it does, keep your change there small, and do not move or reformat the code around it. Do not touch their branches, do not wait for them, and never leave out a part of your task because of this list.\n")
	shown := 0
	for _, x := range list {
		who := strings.Join(x.who[:min(len(x.who), 3)], ", ")
		if n := len(x.who) - 3; n > 0 {
			who += fmt.Sprintf(" and %d more", n)
		}
		line := fmt.Sprintf("- `%s` in %s", x.file, who)
		if shared[x.file] {
			line += ", and you changed it too"
		}
		if sb.Len()+len(line) > overlapPromptMax {
			break
		}
		sb.WriteString(line + "\n")
		shown++
	}
	if n := len(list) - shown; n > 0 {
		fmt.Fprintf(&sb, "And %d more files.\n", n)
	}
	sb.WriteByte('\n')
	return sb.String()
}
