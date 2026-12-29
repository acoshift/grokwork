package gitworktree

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os/exec"
	"slices"
	"strings"
)

// Changed is what a worktree changes, compared with the branch it started from.
type Changed struct {
	Head string
	// Files are sorted, without the ones whose content is on base by now.
	Files []string
	// Dirty are the files with changes that are not committed.
	Dirty []string
}

// ChangedFiles reads a worktree without taking git's locks, because an agent may be
// working in it.
func ChangedFiles(ctx context.Context, dir, base string) (Changed, error) {
	if base = strings.TrimSpace(base); base == "" || strings.HasPrefix(base, "-") {
		return Changed{}, fmt.Errorf("bad base %q", base)
	}
	head, err := gitOutput(ctx, dir, "rev-parse", "--verify", "HEAD^{commit}")
	if err != nil {
		return Changed{}, err
	}
	start, err := gitOutput(ctx, dir, "merge-base", base, "HEAD")
	if err != nil {
		return Changed{}, err
	}
	diff := func(from string) ([]string, error) {
		return gitNames(ctx, dir, "--no-optional-locks", "diff", "--name-only", "--no-renames", "-z", from, "--")
	}
	changed, err := diff(start)
	if err != nil {
		return Changed{}, err
	}
	// What was merged with a squash still differs from the start, but not from base.
	unmerged, err := diff(base)
	if err != nil {
		return Changed{}, err
	}
	dirty, err := diff("HEAD")
	if err != nil {
		return Changed{}, err
	}
	added, err := gitNames(ctx, dir, "--no-optional-locks", "ls-files", "--others", "--exclude-standard", "-z")
	if err != nil {
		return Changed{}, err
	}
	out := Changed{Head: head, Dirty: append(dirty, added...)}
	differs := make(map[string]bool, len(unmerged))
	for _, f := range unmerged {
		differs[f] = true
	}
	out.Files = append(slices.DeleteFunc(changed, func(f string) bool { return !differs[f] }), added...)
	slices.Sort(out.Files)
	out.Files = slices.Compact(out.Files)
	return out, nil
}

func gitNames(ctx context.Context, dir string, args ...string) ([]string, error) {
	raw, err := gitOutputRaw(ctx, dir, args...)
	if err != nil {
		return nil, err
	}
	return splitNames(raw), nil
}

func splitNames(raw []byte) []string {
	var out []string
	for name := range strings.SplitSeq(string(raw), "\x00") {
		if name != "" {
			out = append(out, name)
		}
	}
	return out
}

// MergeConflicts lists the files that conflict when two commits are merged. It changes
// no branch and no worktree.
func MergeConflicts(ctx context.Context, repo, a, b string) ([]string, error) {
	if !validCommitSHA(a) || !validCommitSHA(b) {
		return nil, fmt.Errorf("merge conflicts: bad commit")
	}
	cmd := exec.CommandContext(ctx, "git", "-C", repo, "merge-tree", "--write-tree", "--name-only", "--no-messages", "-z", a, b)
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	err := cmd.Run()
	if err == nil {
		return nil, nil
	}
	if ee, ok := errors.AsType[*exec.ExitError](err); !ok || ee.ExitCode() != 1 || ctx.Err() != nil {
		return nil, fmt.Errorf("git merge-tree: %w: %s", err, strings.TrimSpace(stderr.String()))
	}
	names := splitNames(stdout.Bytes())
	if len(names) == 0 {
		return nil, errors.New("git merge-tree: no answer")
	}
	return names[1:], nil // the first one is the tree
}

// OnOriginBranch reports whether a commit is on a branch of origin, as the last fetch
// saw it. Anything that it cannot tell is a no.
func OnOriginBranch(ctx context.Context, repo, branch, sha string) bool {
	if !validBaseBranch(branch) || !validCommitSHA(sha) || !commitPresent(ctx, repo, sha) {
		return false
	}
	code, err := gitStatus(ctx, repo, "merge-base", "--is-ancestor", sha, "refs/remotes/origin/"+branch)
	return err == nil && code == 0
}

// FilesSince lists the files that sha changed since it left origin's branch base.
func FilesSince(ctx context.Context, repo, base, sha string) ([]string, error) {
	if !validBaseBranch(base) || !validCommitSHA(sha) {
		return nil, fmt.Errorf("bad base %q or commit", base)
	}
	return gitNames(ctx, repo, "diff", "--name-only", "--no-renames", "-z", "refs/remotes/origin/"+base+"..."+sha, "--")
}
