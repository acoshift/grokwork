package gitworktree

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"strings"
)

// ErrCommitsMissing means base or head is not in this checkout, so merge-tree
// cannot run. The caller may fetch and retry. It is not a conflict.
var ErrCommitsMissing = errors.New("merge commits are not in this checkout")

// CommitMerge is the git-only half of a pull request's merge status.
// DIRTY is a conflict. BEHIND means the base tip is not contained in head.
// CLEAN means the trees merge and head already contains the base tip.
// Branch protection, required reviews, and required checks are not in git.
type CommitMerge struct {
	Mergeable        string // MERGEABLE or CONFLICTING
	MergeStateStatus string // CLEAN, DIRTY, or BEHIND
}

// CommitMergeStatus merges head into base with git merge-tree and reports
// whether base is an ancestor of head. Both arguments are commit SHAs.
func CommitMergeStatus(ctx context.Context, repo, base, head string) (CommitMerge, error) {
	base = strings.TrimSpace(base)
	head = strings.TrimSpace(head)
	if !validCommitSHA(base) || !validCommitSHA(head) {
		return CommitMerge{}, fmt.Errorf("merge status: bad commit")
	}
	if !commitPresent(ctx, repo, base) || !commitPresent(ctx, repo, head) {
		return CommitMerge{}, ErrCommitsMissing
	}
	code, err := gitStatus(ctx, repo, "merge-tree", "--write-tree", base, head)
	if err != nil {
		return CommitMerge{}, err
	}
	if code == 1 {
		return CommitMerge{Mergeable: "CONFLICTING", MergeStateStatus: "DIRTY"}, nil
	}
	if code != 0 {
		return CommitMerge{}, fmt.Errorf("git merge-tree: exit %d", code)
	}
	anc, err := gitStatus(ctx, repo, "merge-base", "--is-ancestor", base, head)
	if err != nil {
		return CommitMerge{}, err
	}
	if anc == 1 {
		return CommitMerge{Mergeable: "MERGEABLE", MergeStateStatus: "BEHIND"}, nil
	}
	if anc != 0 {
		return CommitMerge{}, fmt.Errorf("git merge-base: exit %d", anc)
	}
	return CommitMerge{Mergeable: "MERGEABLE", MergeStateStatus: "CLEAN"}, nil
}

// LocalBaseTip reads refs/remotes/origin/<branch>. The shorthand origin/<branch>
// is not used: a local branch of that name hides the remote-tracking ref.
func LocalBaseTip(ctx context.Context, repo, branch string) (string, error) {
	branch = strings.TrimSpace(branch)
	if !validBaseBranch(branch) {
		return "", fmt.Errorf("merge status: bad base branch")
	}
	ref := qualifyOriginRef("origin/" + branch)
	tip, err := gitOutput(ctx, repo, "rev-parse", "--verify", ref+"^{commit}")
	if err != nil {
		return "", err
	}
	return tip, nil
}

func commitPresent(ctx context.Context, repo, sha string) bool {
	code, err := gitStatus(ctx, repo, "cat-file", "-e", sha+"^{commit}")
	return err == nil && code == 0
}

// HeadContains reports whether the checkout at dir has the commit in its history. It
// says no when it cannot tell.
func HeadContains(ctx context.Context, dir, sha string) bool {
	if !validCommitSHA(sha) {
		return false
	}
	code, err := gitStatus(ctx, dir, "merge-base", "--is-ancestor", sha, "HEAD")
	return err == nil && code == 0
}

// IsAncestor reports whether ancestor is an ancestor of descendant (or the
// same commit). A missing object is ErrCommitsMissing, not "not an ancestor".
func IsAncestor(ctx context.Context, repo, ancestor, descendant string) (bool, error) {
	ancestor = strings.TrimSpace(ancestor)
	descendant = strings.TrimSpace(descendant)
	if !validCommitSHA(ancestor) || !validCommitSHA(descendant) {
		return false, fmt.Errorf("merge status: bad commit")
	}
	if !commitPresent(ctx, repo, ancestor) || !commitPresent(ctx, repo, descendant) {
		return false, ErrCommitsMissing
	}
	code, err := gitStatus(ctx, repo, "merge-base", "--is-ancestor", ancestor, descendant)
	if err != nil {
		return false, err
	}
	if code == 0 {
		return true, nil
	}
	if code == 1 {
		return false, nil
	}
	return false, fmt.Errorf("git merge-base: exit %d", code)
}

func validCommitSHA(s string) bool {
	if len(s) < 4 || len(s) > 64 {
		return false
	}
	for _, c := range s {
		switch {
		case c >= '0' && c <= '9', c >= 'a' && c <= 'f', c >= 'A' && c <= 'F':
		default:
			return false
		}
	}
	return true
}

func validBaseBranch(s string) bool {
	if s == "" || len(s) > 200 || strings.HasPrefix(s, "-") || strings.HasPrefix(s, "/") || strings.HasSuffix(s, "/") {
		return false
	}
	if strings.Contains(s, "..") || strings.Contains(s, "@{") || strings.ContainsAny(s, " \t\r\n~^:?*[\\") {
		return false
	}
	return true
}

// gitStatus runs git and returns its exit code. A cancelled context is an error.
// Exit codes 0 and 1 are results, not failures: merge-tree uses 1 for conflicts
// and merge-base --is-ancestor uses 1 when the commit is not an ancestor.
func gitStatus(ctx context.Context, dir string, args ...string) (int, error) {
	if err := ctx.Err(); err != nil {
		return -1, err
	}
	cmd := exec.CommandContext(ctx, "git", append([]string{"-C", dir}, args...)...)
	cmd.Stdout = io.Discard
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	err := cmd.Run()
	if err == nil {
		return 0, nil
	}
	if ctx.Err() != nil {
		return -1, ctx.Err()
	}
	if ee, ok := errors.AsType[*exec.ExitError](err); ok {
		return ee.ExitCode(), nil
	}
	return -1, err
}
