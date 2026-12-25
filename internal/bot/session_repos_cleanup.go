package bot

import (
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/acoshift/grokwork/internal/ghpr"
	"github.com/acoshift/grokwork/internal/gitworktree"
	"github.com/acoshift/grokwork/internal/sessionstore"
)

func (b *Bot) lockSessionRepos(threadID string) (unlock func()) {
	l, _ := b.repoOpens.LoadOrStore(threadID, new(sync.Mutex))
	mu := l.(*sync.Mutex)
	mu.Lock()
	return mu.Unlock
}

// repoWork reports changes that exist only in a session's worktree: uncommitted
// ones, and commits that are on no other branch and in no pull request. A squash merge
// leaves the commits off the primary branch, so the pull request's head counts.
// An error means nobody could tell, and is to be read as work.
func repoWork(ctx context.Context, r sessionstore.SessionRepo, prs []sessionstore.TrackedPR) (bool, error) {
	dir, rev := r.Cwd, "HEAD"
	if gitworktree.IsRepo(dir) {
		out, err := gitOutput(ctx, dir, "status", "--porcelain")
		if err != nil {
			return true, err
		}
		for line := range strings.SplitSeq(out, "\n") {
			if p := porcelainPath(line); p != "" && !isAgentMetaPath(p) {
				return true, nil
			}
		}
	} else {
		// The folder is gone, but its branch may still hold commits.
		dir, rev = r.MainCwd, "refs/heads/"+r.Branch
		if !gitworktree.IsRepo(dir) {
			return false, nil
		}
		if _, err := gitOutput(ctx, dir, "rev-parse", "--verify", "--quiet", rev); err != nil {
			return false, nil
		}
	}
	// Commits that another branch holds are safe. The session's own branch on
	// a remote does not count: without a pull request nobody looks at it, and a new
	// worktree starts from the primary branch without them.
	n, err := gitOutput(ctx, dir, "rev-list", "--count", rev, "--not",
		"--exclude=*/"+r.Branch, "--remotes", "--exclude="+r.Branch, "--branches")
	if err != nil {
		return true, err
	}
	return n != "0" && !commitsInPR(ctx, dir, rev, prs, false), nil
}

// commitsInPR reports that a pull request holds every commit of rev.
func commitsInPR(ctx context.Context, dir, rev string, prs []sessionstore.TrackedPR, terminal bool) bool {
	for _, pr := range prs {
		if pr.HeadSHA == "" || terminal && !ghpr.IsTerminal(pr.State) {
			continue
		}
		if _, err := gitOutput(ctx, dir, "merge-base", "--is-ancestor", rev, pr.HeadSHA); err == nil {
			return true
		}
	}
	return false
}

// primaryRepo is the repository the session started in, if it has a worktree.
func primaryRepo(e sessionstore.Entry) (sessionstore.SessionRepo, bool) {
	e.Repos = nil
	if rs := e.WorkRepos(); len(rs) > 0 {
		return rs[0], true
	}
	return sessionstore.SessionRepo{}, false
}

// keepsPrimaryWork reports a session that also changes other repositories and
// has unsaved work in the one it started in. Its pull requests can all be closed
// before that work has one.
func keepsPrimaryWork(ctx context.Context, e sessionstore.Entry) bool {
	r, ok := primaryRepo(e)
	if !ok || len(e.Repos) == 0 {
		return false
	}
	work, err := repoWork(ctx, r, e.PRs)
	return work || err != nil
}

// sessionReposWithWork names the repositories cleanup must leave alone.
func (b *Bot) sessionReposWithWork(ctx context.Context, e sessionstore.Entry) []string {
	if len(e.Repos) == 0 {
		return nil
	}
	e.NormalizePRs()
	var out []string
	for _, r := range e.WorkRepos() {
		if work, err := repoWork(ctx, r, e.PRs); work || err != nil {
			out = append(out, r.Name)
		}
	}
	return out
}

// removeSessionRepos removes the worktrees of a session's opened repositories,
// each through its own main checkout. With keepWork, those with unsaved work
// stay. The session keeps the list of what it worked in.
func (b *Bot) removeSessionRepos(threadID string, keepWork bool) error {
	defer b.lockSessionRepos(threadID)()
	e, ok := b.sessions.Get(threadID)
	if !ok {
		return nil
	}
	e.NormalizePRs()
	disabled := b.cfg.ProjectDisabled(e.Project)
	var errs []error
	for _, r := range e.Repos {
		if r.Branch == "" {
			continue
		}
		ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
		err := b.removeSessionRepo(ctx, threadID, e, r, keepWork, disabled)
		cancel()
		if errors.Is(err, errRepoHasWork) {
			log.Printf("session-repos: keep unsaved work thread=%s repo=%s", threadID, r.Name)
			continue
		}
		if err != nil {
			log.Printf("warn: session-repos: remove thread=%s repo=%s: %v", threadID, r.Name, err)
			errs = append(errs, fmt.Errorf("remove the worktree of %s", r.Name))
			continue
		}
		r.Cwd, r.Branch = "", ""
		if _, _, err := b.sessions.Patch(threadID, func(ent *sessionstore.Entry) { ent.SetRepo(r) }); err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

var errRepoHasWork = errors.New("the worktree has unsaved work")

func (b *Bot) removeSessionRepo(ctx context.Context, threadID string, e sessionstore.Entry, r sessionstore.SessionRepo, keepWork, disabled bool) error {
	if !gitworktree.IsRepo(r.MainCwd) {
		if keepWork && dirExists(r.Cwd) {
			return errRepoHasWork
		}
		return nil // the repository left the project, and its worktrees with it
	}
	if keepWork {
		if work, err := repoWork(ctx, r, e.PRs); work || err != nil {
			return errRepoHasWork
		}
	}
	// A branch whose pull request is over must also go from GitHub, or the next
	// pull request on it cannot be pushed. One that has commits after it stays.
	if !disabled && commitsInPR(ctx, r.MainCwd, "refs/heads/"+r.Branch, e.PRs, true) {
		opts := gitworktree.EnsureOpts{BranchPrefix: gitworktree.PrefixFromBranch(r.Branch), Path: r.Cwd}
		cleaned, _, err := gitworktree.CleanupIfPRDoneWith(ctx, r.MainCwd, b.cfg.WorktreesRoot(), e.Project, threadID, opts)
		if cleaned {
			return nil
		}
		if err != nil {
			log.Printf("session-repos: pull request check thread=%s repo=%s: %v", threadID, r.Name, err)
		}
	}
	return gitworktree.Remove(ctx, r.MainCwd, r.Cwd, r.Branch)
}

// removeSessionFolder deletes the folder that held a session's repositories, once
// none of them is left in it.
func (b *Bot) removeSessionFolder(threadID, project string) {
	if threadID == "" || project == "" {
		return
	}
	dir := gitworktree.SessionReposPath(b.cfg.DataDir, project, threadID)
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	for _, e := range entries {
		if gitworktree.IsRepo(filepath.Join(dir, e.Name())) {
			return
		}
	}
	if err := os.RemoveAll(dir); err != nil {
		log.Printf("warn: session-repos: remove folder thread=%s: %v", threadID, err)
	}
}

// reposCleanupPending reports opened repositories that can be cleaned up now.
// One that is kept for its work must not count, or every poll would try again.
func reposCleanupPending(e sessionstore.Entry) bool {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	for _, r := range e.Repos {
		if r.Branch == "" {
			continue
		}
		if work, err := repoWork(ctx, r, e.PRs); !work && err == nil {
			return true
		}
	}
	return false
}
