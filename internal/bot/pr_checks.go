package bot

import (
	"context"
	"errors"
	"fmt"
	"log"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/acoshift/grokwork/internal/checks"
	"github.com/acoshift/grokwork/internal/gitworktree"
	"github.com/acoshift/grokwork/internal/inbox"
)

// Checks of pull requests on this machine (internal/checks). The poll finds commits
// that were not checked yet. Unless the project reports them to GitHub
// (pr_checks_report.go), the results are shown in grokwork only and nothing waits for
// them.

const (
	// prChecksRetry is how soon a commit that could not be read is tried again.
	prChecksRetry      = 10 * time.Minute
	prChecksGitTimeout = 2 * time.Minute
)

// notes of runs without a result.
const (
	noteNoChecksFile = "the commit has no " + checks.Path
	noteFileMissing  = "the branch has no " + checks.Path + ", and the base branch has one: bring the branch up to date"
	noteFork         = "the commit is not on a branch of this repository, so it does not run here"
)

// PRChecks is the engine. It is nil when its folder could not be opened.
func (b *Bot) PRChecks() *checks.Engine {
	if b == nil {
		return nil
	}
	return b.prChecks
}

func (b *Bot) openPRChecks(dataDir string) {
	e, err := checks.New(dataDir, func() checks.Limits {
		s := b.cfg.ChecksSettings()
		if s.Paused {
			s.MaxParallel = 0
		}
		return checks.Limits{Parallel: s.MaxParallel, CPUs: s.CPUs, CacheBytes: int64(s.CacheMaxGB) << 30, MinFreeBytes: int64(s.MinFreeGB) << 30}
	})
	if err != nil {
		log.Printf("error: checks of pull requests are unavailable: %v", err)
		return
	}
	b.prChecks = e
	e.OnChange(b.queueChecksReport)
}

// startPRChecks starts the checks of commits that have none yet. It runs after each
// poll.
func (b *Bot) startPRChecks(now time.Time) {
	if b.prChecks == nil || b.stopping.Load() || !slices.ContainsFunc(b.cfg.ProjectNames(), b.cfg.ProjectChecks) {
		return
	}
	b.prChecksMu.Lock()
	maps.DeleteFunc(b.prChecksFailed, func(_ string, at time.Time) bool { return now.Sub(at) >= prChecksRetry })
	b.prChecksMu.Unlock()
	for _, r := range b.ListShipBoard("", "open").Rows {
		if !b.cfg.ProjectChecks(r.Project) || b.cfg.ProjectDisabled(r.Project) {
			continue
		}
		pr := checks.PR{Project: r.Project, Owner: r.GHOwner, Repo: r.GHRepo, Number: r.Number}
		if r.Old || r.HeadSHA == "" || r.HeadRef == "" || r.GHOwner == "" || r.GHRepo == "" || r.Number <= 0 || !b.prChecksDue(pr, r.HeadSHA) {
			continue
		}
		b.ensurePRChecks(pr, PRCommit{SHA: r.HeadSHA, Branch: r.HeadRef, Base: b.prBaseRef(r), Title: r.Title}, now)
	}
	b.watchChecksDisk(now)
	b.queueChecksReport() // what GitHub did not take the last time
}

// ensurePRChecks starts the checks of a commit that has none. The poll and a merge can
// both ask for the same one.
func (b *Bot) ensurePRChecks(pr checks.PR, c PRCommit, now time.Time) {
	b.prChecksStart.Lock()
	defer b.prChecksStart.Unlock()
	if !b.prChecksDue(pr, c.SHA) {
		return
	}
	if _, err := b.runPRChecks(pr, c, "", true); err != nil {
		log.Printf("warn: checks: %s/%s#%d project=%s: %v", pr.Owner, pr.Repo, pr.Number, pr.Project, err)
		b.prChecksMu.Lock()
		b.prChecksFailed[prChecksKey(pr, c.SHA)] = now
		b.prChecksMu.Unlock()
	}
}

func prChecksKey(pr checks.PR, sha string) string {
	return strings.ToLower(fmt.Sprintf("%s/%s/%s#%d@%s", pr.Project, pr.Owner, pr.Repo, pr.Number, sha))
}

func (b *Bot) prChecksDue(pr checks.PR, sha string) bool {
	b.prChecksMu.Lock()
	_, failed := b.prChecksFailed[prChecksKey(pr, sha)]
	b.prChecksMu.Unlock()
	if failed {
		return false
	}
	last, ok := b.prChecks.Store().Latest(pr)
	return !ok || !strings.EqualFold(last.SHA, sha) || last.Status == checks.Interrupted
}

// prBaseRef is the base branch that a session has on record for the pull request.
func (b *Bot) prBaseRef(r ShipPRRow) string {
	if e, ok := b.sessions.Get(r.ThreadID); ok {
		e.NormalizePRs()
		for _, pr := range e.PRs {
			if prMatches(pr, r.GHOwner, r.GHRepo, r.Number) && pr.BaseRef != "" {
				return pr.BaseRef
			}
		}
	}
	return b.cfg.ProjectPrimaryBranch(r.Project)
}

// PRCommit is the commit of a pull request to check.
type PRCommit struct {
	SHA, Branch, Base, Title string
}

// ErrPRChecksOff means that the project's checks do not run on this machine.
var ErrPRChecksOff = errors.New("checks on this server are turned off for this project")

// RunPRChecks checks a commit again, for actorID.
func (b *Bot) RunPRChecks(pr checks.PR, c PRCommit, actorID string) (checks.Run, error) {
	switch {
	case b.prChecks == nil:
		return checks.Run{}, errors.New("checks are unavailable on this server")
	case !b.cfg.ProjectChecks(pr.Project):
		return checks.Run{}, ErrPRChecksOff
	case b.stopping.Load():
		return checks.Run{}, ErrShuttingDown
	}
	return b.runPRChecks(pr, c, actorID, false)
}

// runPRChecks starts the checks of a commit. With reuse, those that passed on the same
// files before the push do not run again.
func (b *Bot) runPRChecks(pr checks.PR, c PRCommit, by string, reuse bool) (checks.Run, error) {
	ctx, cancel := context.WithTimeout(b.bgContext(), prChecksGitTimeout)
	defer cancel()
	root, ok := b.cfg.ProjectPath(pr.Project)
	if !ok {
		return checks.Run{}, fmt.Errorf("unknown project %q", pr.Project)
	}
	repo, err := gitworktree.ResolveLocalRepo(ctx, root, pr.Owner, pr.Repo)
	if err != nil {
		return checks.Run{}, errors.New("the project has no checkout of this repository")
	}
	r := checks.Run{PR: pr, Title: c.Title, Branch: c.Branch, Base: c.Base, SHA: c.SHA, By: by, Reuse: reuse}
	leave := func(status checks.Status, note string) (checks.Run, error) {
		r.Status, r.Note = status, note
		return r, b.prChecks.Record(r)
	}
	// From GitHub itself: a mirror that is behind would make a new commit look like one
	// from a fork.
	if err := gitworktree.FetchOriginOpts(ctx, repo, gitworktree.FetchOpts{}); err != nil {
		return checks.Run{}, fmt.Errorf("fetch: %w", err)
	}
	// A pull request from a fork is code of somebody who cannot push here. Its commit
	// is on no branch of this repository, whatever its branch is called.
	if !gitworktree.OnOriginBranch(ctx, repo, c.Branch, c.SHA) {
		return leave(checks.Skipped, noteFork)
	}
	specs, err := checks.Load(ctx, repo, c.SHA)
	if err != nil {
		return leave(checks.Failed, truncateRunes(err.Error(), 500))
	}
	if specs == nil {
		// Without the file there would be nothing to pass, so a pull request could get
		// rid of its checks by deleting it.
		if base, err := checks.Load(ctx, repo, "refs/remotes/origin/"+c.Base); c.Base != "" && (base != nil || err != nil) {
			return leave(checks.Failed, noteFileMissing)
		}
		return leave(checks.Skipped, noteNoChecksFile)
	}
	changed, err := gitworktree.FilesSince(ctx, repo, c.Base, c.SHA)
	r.OwnFile = slices.Contains(changed, checks.Path)
	if err != nil {
		// Better all of them than one too few.
		log.Printf("warn: checks: changed files of %s/%s#%d: %v", pr.Owner, pr.Repo, pr.Number, err)
		changed = []string{checks.Path}
	}
	r.Tree = gitworktree.TreeHash(ctx, repo, c.SHA)
	r, work, err := b.prChecks.Start(b.bgContext(), r, repo, specs, changed)
	if err != nil {
		return checks.Run{}, err
	}
	b.drainWG.Go(work)
	return r, nil
}

// watchChecksDisk tells the web admins, once a day, that checks wait for disk space.
func (b *Bot) watchChecksDisk(now time.Time) {
	if !b.prChecks.LowDisk() {
		return
	}
	b.prChecks.Tidy(now) // no check can start, so nothing else would
	if !b.prChecks.LowDisk() || now.Sub(b.prChecksDiskAt) < 24*time.Hour {
		return
	}
	b.prChecksDiskAt = now
	log.Printf("warn: checks: less than %d GB of disk space is free, so none start", b.cfg.ChecksSettings().MinFreeGB)
	for _, id := range b.cfg.WebAuthAdminIDs() {
		if err := b.QueueInbox(id, inbox.KindChecksDisk, "Checks wait for disk space",
			fmt.Sprintf("Less than %d GB is free on the server. Checks of pull requests start again when there is more.", b.cfg.ChecksSettings().MinFreeGB), "", "", ""); err != nil {
			log.Printf("warn: checks: inbox: %v", err)
		}
	}
}
