package gitworktree

import (
	"context"
	"fmt"
	"strings"
)

// FastForwardCheckout moves a main checkout to the origin tip of its primary
// branch, so agents that read its files see current ones. It never discards
// anything: a checkout with local changes, on another branch, or with commits of
// its own is an error and stays as it is. It does not fetch.
func FastForwardCheckout(ctx context.Context, repo, preferred string) error {
	name, remoteRef, err := ResolvePrimaryBranch(ctx, repo, preferred)
	if err != nil {
		return err
	}
	remoteRef = qualifyOriginRef(remoteRef)
	if !strings.HasPrefix(remoteRef, "refs/remotes/origin/") {
		return nil
	}
	if cur := headBranch(ctx, repo); cur != name {
		return fmt.Errorf("on branch %q, not %q", cur, name)
	}
	tip, err := ResolveRefSHA(ctx, repo, remoteRef)
	if err != nil {
		return err
	}
	if head, err := HeadSHA(ctx, repo); err == nil && head == tip {
		return nil
	}
	status, err := gitOutput(ctx, repo, "status", "--porcelain", "--untracked-files=no")
	if err != nil {
		return err
	}
	if status != "" {
		return fmt.Errorf("checkout has local changes")
	}
	return runGit(ctx, repo, "merge", "--ff-only", "--quiet", remoteRef)
}

// OriginURL is the origin remote of a checkout.
func OriginURL(ctx context.Context, repo string) (string, error) {
	return gitOutput(ctx, repo, "remote", "get-url", "origin")
}

// LinkedWorktrees counts the worktrees of a main checkout besides itself. One
// whose folder is gone does not count.
func LinkedWorktrees(ctx context.Context, repo string) (int, error) {
	_ = pruneStaleWorktrees(ctx, repo)
	out, err := gitOutput(ctx, repo, "worktree", "list", "--porcelain")
	if err != nil {
		return 0, err
	}
	n := 0
	for line := range strings.SplitSeq(out, "\n") {
		if strings.HasPrefix(line, "worktree ") {
			n++
		}
	}
	return max(n-1, 0), nil
}
