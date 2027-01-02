package gitworktree

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func TestChangedFilesAndMergeConflicts(t *testing.T) {
	t.Parallel()
	repo := t.TempDir()
	git := func(dir string, args ...string) string {
		t.Helper()
		return gitOutputOrFatal(t, dir, append([]string{"-c", "user.name=t", "-c", "user.email=t@example.com"}, args...)...)
	}
	write := func(dir, name, text string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	git(repo, "init", "-q", "-b", "main")
	for _, f := range []string{"same.txt", "other.txt", "squashed.txt", "moved.txt"} {
		write(repo, f, "start\n")
	}
	git(repo, "add", ".")
	git(repo, "commit", "-qm", "start")
	a, b := filepath.Join(t.TempDir(), "a"), filepath.Join(t.TempDir(), "b")
	git(repo, "worktree", "add", "-q", "-b", "a", a)
	git(repo, "worktree", "add", "-q", "-b", "b", b)

	write(a, "same.txt", "from a\n")
	write(a, "squashed.txt", "merged already\n")
	git(a, "mv", "moved.txt", "ไทย name.txt")
	git(a, "commit", "-qam", "a")
	write(b, "same.txt", "from b\n")
	git(b, "commit", "-qam", "b")
	// main got one of a's changes with a squash, and one that a does not have.
	write(repo, "squashed.txt", "merged already\n")
	write(repo, "other.txt", "main went on\n")
	git(repo, "commit", "-qam", "squash")
	write(a, "new.txt", "not added\n")
	write(a, "other.txt", "not committed\n")

	got, err := ChangedFiles(t.Context(), a, "main")
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"moved.txt", "new.txt", "other.txt", "same.txt", "ไทย name.txt"}; !slices.Equal(got.Files, want) {
		t.Fatalf("files=%q", got.Files)
	}
	if slices.Sort(got.Dirty); !slices.Equal(got.Dirty, []string{"new.txt", "other.txt"}) {
		t.Fatalf("dirty=%q", got.Dirty)
	}
	other, err := ChangedFiles(t.Context(), b, "main")
	if err != nil {
		t.Fatal(err)
	}
	conflicts, err := MergeConflicts(t.Context(), repo, got.Head, other.Head)
	if err != nil || !slices.Equal(conflicts, []string{"same.txt"}) {
		t.Fatalf("conflicts=%q err=%v", conflicts, err)
	}
	if conflicts, err := MergeConflicts(t.Context(), repo, got.Head, got.Head); err != nil || len(conflicts) != 0 {
		t.Fatalf("conflicts=%q err=%v", conflicts, err)
	}
	if _, err := MergeConflicts(t.Context(), repo, got.Head, "0123456789012345678901234567890123456789"); err == nil {
		t.Fatal("a commit that is not there must not read as no conflict")
	}
	if _, err := ChangedFiles(t.Context(), a, "no-such-branch"); err == nil {
		t.Fatal("no base must not read as no changes")
	}
}
