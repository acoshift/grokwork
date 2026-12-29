package gitworktree

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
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

// OnOrigin reports whether origin had the branch at the last fetch.
func OnOrigin(ctx context.Context, repo, branch string) bool {
	return validBaseBranch(branch) && commitRefExists(ctx, repo, "refs/remotes/origin/"+branch)
}

// FilesSince lists the files that sha changed since it left origin's branch base.
func FilesSince(ctx context.Context, repo, base, sha string) ([]string, error) {
	if !validBaseBranch(base) || !validCommitSHA(sha) {
		return nil, fmt.Errorf("bad base %q or commit", base)
	}
	return gitNames(ctx, repo, "diff", "--name-only", "--no-renames", "-z", "refs/remotes/origin/"+base+"..."+sha, "--")
}

// ownIdentity is for commits that are on no branch and that nobody sees.
var ownIdentity = []string{"GIT_AUTHOR_NAME=Grok Work", "GIT_AUTHOR_EMAIL=grokwork@localhost", "GIT_COMMITTER_NAME=Grok Work", "GIT_COMMITTER_EMAIL=grokwork@localhost"}

// MergedCommit gives the commit that a merge of sha into base would make. It is on no
// branch. When one of the two has all of the other, that one is the answer. conflict
// says that they do not merge.
func MergedCommit(ctx context.Context, repo, base, sha string) (commit string, conflict bool, err error) {
	if !validCommitSHA(base) || !validCommitSHA(sha) {
		return "", false, errors.New("merged commit: bad commit")
	}
	if in, err := IsAncestor(ctx, repo, base, sha); err != nil {
		return "", false, err
	} else if in {
		return sha, false, nil
	}
	if in, err := IsAncestor(ctx, repo, sha, base); err != nil {
		return "", false, err
	} else if in {
		return base, false, nil
	}
	cmd := exec.CommandContext(ctx, "git", "-C", repo, "merge-tree", "--write-tree", "--no-messages", base, sha)
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		if ee, ok := errors.AsType[*exec.ExitError](err); ok && ee.ExitCode() == 1 && ctx.Err() == nil {
			return "", true, nil
		}
		return "", false, fmt.Errorf("git merge-tree: %w: %s", err, strings.TrimSpace(stderr.String()))
	}
	cmd = exec.CommandContext(ctx, "git", "-C", repo, "commit-tree", strings.TrimSpace(stdout.String()), "-p", base, "-p", sha, "-m", "The change merged, for its checks")
	cmd.Env = append(os.Environ(), ownIdentity...)
	out, err := cmd.Output()
	if err != nil {
		return "", false, fmt.Errorf("git commit-tree: %w", err)
	}
	return strings.TrimSpace(string(out)), false, nil
}

// CommitOf resolves a ref to its commit, or gives nothing.
func CommitOf(ctx context.Context, repo, ref string) string {
	if ref = strings.TrimSpace(ref); ref == "" || strings.HasPrefix(ref, "-") {
		return ""
	}
	sha, err := gitOutput(ctx, repo, "rev-parse", "--verify", "--quiet", ref+"^{commit}")
	if err != nil {
		return ""
	}
	return sha
}

// FilesDiffering lists the files that differ between two commits or trees.
func FilesDiffering(ctx context.Context, repo, a, b string) ([]string, error) {
	if !validCommitSHA(a) || !validCommitSHA(b) {
		return nil, errors.New("differing files: bad commit")
	}
	return gitNames(ctx, repo, "diff-tree", "-r", "--name-only", "--no-renames", "-z", a, b, "--")
}

// Snapshot makes a commit of a worktree as it is now, with changes that are not
// committed and new files that git does not ignore. It is on no branch, and the
// worktree, its index, and its HEAD stay as they are, so an agent can go on working.
func Snapshot(ctx context.Context, dir string) (string, error) {
	index, err := gitOutput(ctx, dir, "rev-parse", "--git-path", "index")
	if err != nil {
		return "", err
	}
	if !filepath.IsAbs(index) {
		index = filepath.Join(dir, index)
	}
	tmp, err := os.MkdirTemp("", "grokwork-snapshot-")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(tmp)
	mine := filepath.Join(tmp, "index")
	// A copy knows which files are unchanged, so git does not read all of them.
	// It keeps the time of the original: git reads a file again when it changed at about
	// the time that the index was written.
	raw, err := os.ReadFile(index)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return "", err
	}
	if err == nil {
		st, err := os.Stat(index)
		if err != nil {
			return "", err
		}
		if err := errors.Join(os.WriteFile(mine, raw, 0o600), os.Chtimes(mine, st.ModTime(), st.ModTime())); err != nil {
			return "", err
		}
	}
	run := func(args ...string) (string, error) {
		cmd := exec.CommandContext(ctx, "git", append([]string{"-C", dir}, args...)...)
		cmd.Env = append(append(os.Environ(), ownIdentity...), "GIT_INDEX_FILE="+mine)
		var stdout, stderr bytes.Buffer
		cmd.Stdout, cmd.Stderr = &stdout, &stderr
		if err := cmd.Run(); err != nil {
			return "", fmt.Errorf("git %s: %w: %s", args[0], err, strings.TrimSpace(stderr.String()))
		}
		return strings.TrimSpace(stdout.String()), nil
	}
	if _, err := run("add", "-A"); err != nil {
		return "", err
	}
	tree, err := run("write-tree")
	if err != nil {
		return "", err
	}
	return run("commit-tree", tree, "-p", "HEAD", "-m", "Files of a session, for its checks")
}

// TreeHash is git's hash of all files of a commit, or empty when it cannot be read. Two
// commits with the same one have the same files.
func TreeHash(ctx context.Context, repo, sha string) string {
	if !validCommitSHA(sha) {
		return ""
	}
	tree, err := gitOutput(ctx, repo, "rev-parse", "--verify", sha+"^{tree}")
	if err != nil {
		return ""
	}
	return tree
}

// FilesBetween lists the files that sha changed since it left ref.
func FilesBetween(ctx context.Context, repo, ref, sha string) ([]string, error) {
	if ref == "" || strings.HasPrefix(ref, "-") || !validCommitSHA(sha) {
		return nil, fmt.Errorf("bad base %q or commit", ref)
	}
	return gitNames(ctx, repo, "diff", "--name-only", "--no-renames", "-z", ref+"..."+sha, "--")
}
