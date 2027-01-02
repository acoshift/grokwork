package gitworktree

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestFastForwardCheckout(t *testing.T) {
	t.Parallel()
	seed := initTestRepo(t)
	branch := strings.TrimSpace(gitOutputOrFatal(t, seed, "rev-parse", "--abbrev-ref", "HEAD"))
	repo := filepath.Join(t.TempDir(), "clone")
	runGitTest(t, seed, "clone", "-q", seed, repo)
	write := func(dir, name, body string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	push := func(body string) string {
		t.Helper()
		write(seed, "new.txt", body)
		runGitTest(t, seed, "add", ".")
		runGitTest(t, seed, "commit", "-qm", body)
		runGitTest(t, repo, "fetch", "-q", "origin")
		return strings.TrimSpace(gitOutputOrFatal(t, seed, "rev-parse", "HEAD"))
	}
	head := func() string { return strings.TrimSpace(gitOutputOrFatal(t, repo, "rev-parse", "HEAD")) }

	tip := push("one")
	if err := FastForwardCheckout(t.Context(), repo, ""); err != nil || head() != tip {
		t.Fatalf("err=%v head=%s want %s", err, head(), tip)
	}

	push("two")
	write(repo, "new.txt", "local work")
	if err := FastForwardCheckout(t.Context(), repo, ""); err == nil || head() != tip {
		t.Fatalf("moved a checkout with local changes: err=%v", err)
	}
	if b, _ := os.ReadFile(filepath.Join(repo, "new.txt")); string(b) != "local work" {
		t.Fatalf("local change lost: %q", b)
	}

	runGitTest(t, repo, "checkout", "-q", "--", ".")
	runGitTest(t, repo, "checkout", "-qb", "other")
	if err := FastForwardCheckout(t.Context(), repo, ""); err == nil || head() != tip {
		t.Fatalf("moved another branch: err=%v", err)
	}
	runGitTest(t, repo, "checkout", "-q", branch)
	if err := FastForwardCheckout(t.Context(), repo, "missing"); err == nil {
		t.Fatal("a missing primary branch was accepted")
	}
}

// Two owners can have a repository of the same name.
func TestResolveLocalRepoPrefersMatchingOrigin(t *testing.T) {
	t.Parallel()
	project := t.TempDir()
	add := func(dir, origin string) string {
		t.Helper()
		p := filepath.Join(project, dir)
		runGitTest(t, project, "init", "-q", p)
		runGitTest(t, p, "remote", "add", "origin", "https://github.com/"+origin+".git")
		return p
	}
	a := add("api", "a/api")
	b := add("b-api", "b/api")
	for owner, want := range map[string]string{"a": a, "b": b, "renamed": a} {
		if got, err := ResolveLocalRepo(t.Context(), project, owner, "api"); err != nil || got != want {
			t.Errorf("%s/api = %q, %v; want %q", owner, got, err, want)
		}
	}
}
