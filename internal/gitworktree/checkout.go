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
