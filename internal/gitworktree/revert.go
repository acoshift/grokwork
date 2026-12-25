package gitworktree

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"
)

// maxRevertBranches caps the revert-<sha>-N names tried for one commit.
const maxRevertBranches = 20

// RevertOpts reverts one commit that is on origin/<Base>.
type RevertOpts struct {
	Repo     string
	Checkout string // unique path from CherryPickCheckoutPath
	Base     string // short branch name; the commit must be on it
	SHA      string
	// NewBranch pushes the revert to a new revert-<sha> branch, for a pull
	// request into Base. False pushes onto Base itself (never a force-push).
	NewBranch bool
	// Reuse is asked about each revert branch of this commit that is already
	// on origin. True stops there: nothing is pushed and Branch names it.
	Reuse func(ctx context.Context, branch string) (bool, error)
}

// RevertResult is the outcome of Revert.
type RevertResult struct {
	Base    string
	SHA     string // full SHA of the reverted commit
	FromSHA string // origin/<Base> the revert was made on
	ToSHA   string // the revert commit
	Branch  string // where it was pushed (Base, or the new branch)
	Subject string // subject of the revert commit
	Noop    bool   // Base already lacks the commit's change
	Reused  bool
}

// RevertConflictError means the revert does not apply cleanly. Nothing was
// pushed and the checkout is gone.
type RevertConflictError struct {
	Base  string
	SHA   string
	Files []string
}

func (e *RevertConflictError) Error() string {
	return fmt.Sprintf("reverting %s on %s conflicts in %s; nothing was pushed (use a fix session to revert it by hand)",
		shortSHA(e.SHA), e.Base, strings.Join(e.Files, ", "))
}

// Revert makes a revert commit on top of origin/<Base> in an ephemeral detached
// worktree and pushes it. A merge commit is reverted against its first parent.
func Revert(ctx context.Context, opts RevertOpts) (RevertResult, error) {
	repo := strings.TrimSpace(opts.Repo)
	checkout := strings.TrimSpace(opts.Checkout)
	base := strings.TrimSpace(opts.Base)
	sha := strings.TrimSpace(opts.SHA)
	out := RevertResult{Base: base}
	fail := func(err error) (RevertResult, error) {
		return out, scrubCherryPickErr(err, repo, checkout)
	}

	if repo == "" || !IsRepo(repo) {
		return out, fmt.Errorf("main repo is not a git repository")
	}
	if checkout == "" {
		return out, fmt.Errorf("checkout path is required")
	}
	if filepath.Clean(repo) == filepath.Clean(checkout) {
		return out, fmt.Errorf("refuse to revert in the main repo checkout")
	}
	if base == "" || base == "HEAD" || strings.HasPrefix(base, "-") || IsManagedBranch(base) {
		return out, fmt.Errorf("invalid branch %q", base)
	}
	if !IsHexSHA(sha) {
		return out, fmt.Errorf("invalid commit sha %q", sha)
	}

	unlock := lockCherryPickRepo(repo)
	defer unlock()

	if err := runGit(ctx, repo, "fetch", "origin", "--prune"); err != nil {
		return fail(fmt.Errorf("fetch origin: %w", err))
	}
	// A commit at a shallow boundary looks like a root commit, and reverting
	// that would delete every file.
	if isShallowRepo(ctx, repo) {
		if err := runGit(ctx, repo, "fetch", "origin", "--prune", "--unshallow"); err != nil {
			return fail(fmt.Errorf("fetch full history: %w", err))
		}
	}

	from, _ := remoteTargetCommit(ctx, repo, base)
	if from == "" {
		return out, fmt.Errorf("branch %q not found on origin", base)
	}
	out.FromSHA = from
	full, err := gitOutput(ctx, repo, "rev-parse", "--verify", sha+"^{commit}")
	if err != nil || full == "" {
		return out, fmt.Errorf("unknown commit %s", shortSHA(sha))
	}
	out.SHA = full
	if runGit(ctx, repo, "merge-base", "--is-ancestor", full, from) != nil {
		return out, fmt.Errorf("commit %s is not on %s; nothing to revert there", shortSHA(full), base)
	}

	branch := base
	if opts.NewBranch {
		var reused bool
		branch, reused, err = revertBranch(ctx, repo, full, opts.Reuse)
		if err != nil {
			return fail(err)
		}
		if reused {
			out.Branch, out.Reused = branch, true
			return out, nil
		}
	}

	if err := AddDetached(ctx, repo, checkout, from); err != nil {
		return fail(err)
	}
	// The caller's deadline may be what ended the run; the checkout still goes.
	defer func() { _ = Remove(context.WithoutCancel(ctx), repo, checkout, "") }()

	args := []string{"revert", "--no-commit"}
	if _, perr := gitOutput(ctx, repo, "rev-parse", "--verify", full+"^2"); perr == nil {
		args = append(args, "-m", "1")
	}
	if err := runGit(ctx, checkout, append(args, full)...); err != nil {
		if files := conflictFiles(ctx, checkout); len(files) > 0 {
			return out, &RevertConflictError{Base: base, SHA: full, Files: files}
		}
		return fail(fmt.Errorf("revert %s: %w", shortSHA(full), err))
	}
	if runGit(ctx, checkout, "diff", "--cached", "--quiet", "HEAD") == nil {
		out.Noop = true
		return out, nil
	}
	// git revert runs no pre-commit hook, and neither does this.
	if err := runGit(ctx, checkout, "commit", "--no-edit", "--no-verify"); err != nil {
		return fail(fmt.Errorf("commit revert of %s: %w", shortSHA(full), err))
	}
	head, err := gitOutput(ctx, checkout, "rev-parse", "HEAD")
	if err != nil {
		return fail(err)
	}
	subject, err := gitOutput(ctx, checkout, "log", "-1", "--format=%s")
	if err != nil {
		return fail(err)
	}
	out.ToSHA, out.Subject = head, subject

	if err := pushTarget(ctx, repo, head, branch, "", true); err != nil {
		return fail(fmt.Errorf("push to %s rejected (non-fast-forward or protected): %w", branch, err))
	}
	out.Branch = branch
	_ = runGit(ctx, repo, "fetch", "origin", "refs/heads/"+branch+":refs/remotes/origin/"+branch)
	NoteFetched(repo)
	return out, nil
}

// revertBranch picks the first revert-<sha>[-N] name that origin does not have,
// or an existing one that reuse accepts.
func revertBranch(ctx context.Context, repo, sha string, reuse func(context.Context, string) (bool, error)) (string, bool, error) {
	name := "revert-" + shortSHA(sha)
	for n := range maxRevertBranches {
		branch := name
		if n > 0 {
			branch = fmt.Sprintf("%s-%d", name, n+1)
		}
		// Asks origin: a single-branch clone tracks no other branch.
		got, err := gitOutput(ctx, repo, "ls-remote", "origin", "refs/heads/"+branch)
		if err != nil {
			return "", false, fmt.Errorf("list origin branches: %w", err)
		}
		if got == "" {
			return branch, false, nil
		}
		if reuse == nil {
			continue
		}
		ok, err := reuse(ctx, branch)
		if err != nil {
			return "", false, err
		}
		if ok {
			return branch, true, nil
		}
	}
	return "", false, fmt.Errorf("too many revert branches for %s on origin", shortSHA(sha))
}

// DeleteRevertBranch removes a branch Revert created, unless it moved since.
func DeleteRevertBranch(ctx context.Context, repo string, res RevertResult) error {
	if res.ToSHA == "" || res.Branch == res.Base || !strings.HasPrefix(res.Branch, "revert-") {
		return fmt.Errorf("not a revert branch")
	}
	ref := "refs/heads/" + res.Branch
	return runGit(ctx, repo, "push", "--force-with-lease="+ref+":"+res.ToSHA, "origin", ":"+ref)
}
