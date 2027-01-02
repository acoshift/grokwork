package gitworktree

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestCommitMergeStatus(t *testing.T) {
	t.Parallel()
	repo := initMergeRepo(t)
	base := gitRev(t, repo, "HEAD")

	runMergeGit(t, repo, "checkout", "-b", "feature")
	writeFile(t, filepath.Join(repo, "b.txt"), "feature\n")
	runMergeGit(t, repo, "add", "b.txt")
	runMergeGit(t, repo, "commit", "-m", "feature")
	head := gitRev(t, repo, "HEAD")

	runMergeGit(t, repo, "checkout", "main")
	writeFile(t, filepath.Join(repo, "c.txt"), "main\n")
	runMergeGit(t, repo, "add", "c.txt")
	runMergeGit(t, repo, "commit", "-m", "main moves")
	moved := gitRev(t, repo, "HEAD")

	clean, err := CommitMergeStatus(t.Context(), repo, base, head)
	if err != nil {
		t.Fatal(err)
	}
	if clean.Mergeable != "MERGEABLE" || clean.MergeStateStatus != "CLEAN" {
		t.Fatalf("contained base: %+v", clean)
	}

	behind, err := CommitMergeStatus(t.Context(), repo, moved, head)
	if err != nil {
		t.Fatal(err)
	}
	if behind.Mergeable != "MERGEABLE" || behind.MergeStateStatus != "BEHIND" {
		t.Fatalf("base moved: %+v", behind)
	}

	runMergeGit(t, repo, "checkout", "feature")
	writeFile(t, filepath.Join(repo, "a.txt"), "feature\n")
	runMergeGit(t, repo, "add", "a.txt")
	runMergeGit(t, repo, "commit", "-m", "edit on feature")
	runMergeGit(t, repo, "checkout", "main")
	writeFile(t, filepath.Join(repo, "a.txt"), "main\n")
	runMergeGit(t, repo, "add", "a.txt")
	runMergeGit(t, repo, "commit", "-m", "edit on main")
	conflictHead := gitRev(t, repo, "feature")
	conflictBase := gitRev(t, repo, "HEAD")
	dirty, err := CommitMergeStatus(t.Context(), repo, conflictBase, conflictHead)
	if err != nil {
		t.Fatal(err)
	}
	if dirty.Mergeable != "CONFLICTING" || dirty.MergeStateStatus != "DIRTY" {
		t.Fatalf("conflict: %+v", dirty)
	}

	_, err = CommitMergeStatus(t.Context(), repo, "0123456789abcdef0123456789abcdef01234567", head)
	if !errors.Is(err, ErrCommitsMissing) {
		t.Fatalf("missing commit: %v", err)
	}
	if _, err := CommitMergeStatus(t.Context(), repo, "not a sha", head); err == nil {
		t.Fatal("accepted a bad sha")
	}
}

func TestIsAncestor(t *testing.T) {
	t.Parallel()
	repo := initMergeRepo(t)
	parent := gitRev(t, repo, "HEAD")
	runMergeGit(t, repo, "commit", "--allow-empty", "-m", "child")
	child := gitRev(t, repo, "HEAD")

	yes, err := IsAncestor(t.Context(), repo, parent, child)
	if err != nil || !yes {
		t.Fatalf("parent of child: %v %v", yes, err)
	}
	same, err := IsAncestor(t.Context(), repo, child, child)
	if err != nil || !same {
		t.Fatalf("commit is its own ancestor: %v %v", same, err)
	}
	no, err := IsAncestor(t.Context(), repo, child, parent)
	if err != nil || no {
		t.Fatalf("child is not an ancestor of its parent: %v %v", no, err)
	}
	_, err = IsAncestor(t.Context(), repo, "0123456789abcdef0123456789abcdef01234567", child)
	if !errors.Is(err, ErrCommitsMissing) {
		t.Fatalf("missing commit: %v", err)
	}
}

func TestLocalBaseTip(t *testing.T) {
	t.Parallel()
	repo := initMergeRepo(t)
	want := gitRev(t, repo, "HEAD")
	bare := t.TempDir()
	runMergeGit(t, bare, "init", "--bare")
	runMergeGit(t, repo, "remote", "add", "origin", bare)
	runMergeGit(t, repo, "push", "-u", "origin", "main")
	// A local branch named origin/main must not hide the remote-tracking ref.
	runMergeGit(t, repo, "branch", "origin/main", "HEAD")

	got, err := LocalBaseTip(t.Context(), repo, "main")
	if err != nil {
		t.Fatal(err)
	}
	if got != want {
		t.Fatalf("tip %s want %s", got, want)
	}
	if _, err := LocalBaseTip(t.Context(), repo, ""); err == nil {
		t.Fatal("accepted an empty branch")
	}
	if _, err := LocalBaseTip(t.Context(), repo, "-main"); err == nil {
		t.Fatal("accepted a flag-shaped branch")
	}
}

func initMergeRepo(t *testing.T) string {
	t.Helper()
	repo := t.TempDir()
	runMergeGit(t, repo, "init", "-b", "main")
	writeFile(t, filepath.Join(repo, "a.txt"), "v1\n")
	runMergeGit(t, repo, "add", "a.txt")
	runMergeGit(t, repo, "commit", "-m", "v1")
	return repo
}

func writeFile(t *testing.T, path, body string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func gitRev(t *testing.T, repo, rev string) string {
	t.Helper()
	cmd := exec.Command("git", "-C", repo, "rev-parse", rev)
	out, err := cmd.Output()
	if err != nil {
		t.Fatal(err)
	}
	return strings.TrimSpace(string(out))
}

func runMergeGit(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
	cmd.Env = append(os.Environ(),
		"GIT_AUTHOR_NAME=test",
		"GIT_AUTHOR_EMAIL=test@example.com",
		"GIT_COMMITTER_NAME=test",
		"GIT_COMMITTER_EMAIL=test@example.com",
	)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
}
