package gitworktree

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestResolveNewBranchStartPrefersOrigin(t *testing.T) {
	t.Parallel()
	repo := initTestRepo(t)
	ctx := context.Background()
	if got := resolveNewBranchStart(ctx, repo, ""); got != "HEAD" {
		t.Fatalf("no origin: got %q want HEAD", got)
	}
	if got := PrimaryStartRef(ctx, repo, ""); got != "HEAD" {
		t.Fatalf("PrimaryStartRef no origin: got %q want HEAD", got)
	}

	// Simulate origin/main without a real remote.
	runGitTest(t, repo, "update-ref", "refs/remotes/origin/main", "HEAD")
	if got := resolveNewBranchStart(ctx, repo, ""); got != "origin/main" {
		t.Fatalf("got %q want origin/main", got)
	}
	if got := PrimaryStartRef(ctx, repo, ""); got != "origin/main" {
		t.Fatalf("PrimaryStartRef: got %q want origin/main", got)
	}

	runGitTest(t, repo, "symbolic-ref", "refs/remotes/origin/HEAD", "refs/remotes/origin/main")
	if got := resolveNewBranchStart(ctx, repo, ""); got != "origin/main" {
		t.Fatalf("symbolic-ref: got %q", got)
	}
}

func TestPrimaryStartRefPreferred(t *testing.T) {
	t.Parallel()
	repo := initTestRepo(t)
	ctx := t.Context()
	runGitTest(t, repo, "update-ref", "refs/remotes/origin/main", "HEAD")
	runGitTest(t, repo, "update-ref", "refs/remotes/origin/prod", "HEAD")
	// Preferred wins over origin/HEAD → main.
	runGitTest(t, repo, "symbolic-ref", "refs/remotes/origin/HEAD", "refs/remotes/origin/main")
	if got := PrimaryStartRef(ctx, repo, "prod"); got != "origin/prod" {
		t.Fatalf("got %q want origin/prod", got)
	}
	// Missing preferred still returns the string tip.
	if got := PrimaryStartRef(ctx, repo, "missing"); got != "origin/missing" {
		t.Fatalf("missing tip: got %q", got)
	}
	name, remote, err := ResolvePrimaryBranch(ctx, repo, "prod")
	if err != nil {
		t.Fatal(err)
	}
	if name != "prod" || remote != "origin/prod" {
		t.Fatalf("resolve: name=%q remote=%q", name, remote)
	}
	if _, _, err := ResolvePrimaryBranch(ctx, repo, "missing"); err == nil {
		t.Fatal("expected error for missing preferred")
	}
}

func TestEnsureUsesRemoteTrackingWhenOriginNameIsAmbiguous(t *testing.T) {
	t.Parallel()
	repo := initTestRepo(t)
	ctx := t.Context()
	base, err := gitOutput(ctx, repo, "rev-parse", "HEAD")
	if err != nil {
		t.Fatal(err)
	}
	base = strings.TrimSpace(base)
	runGitTest(t, repo, "update-ref", "refs/remotes/origin/main", base)
	runGitTest(t, repo, "symbolic-ref", "refs/remotes/origin/HEAD", "refs/remotes/origin/main")

	// Move the local checkout and plant refs/heads/origin/main there. A
	// shorthand start ref is then ambiguous, and falling back to HEAD would
	// base the worktree on this commit instead of the remote-tracking tip.
	if err := os.WriteFile(filepath.Join(repo, "later.txt"), []byte("later\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGitTest(t, repo, "add", "later.txt")
	runGitTest(t, repo, "commit", "-m", "later")
	later, err := gitOutput(ctx, repo, "rev-parse", "HEAD")
	if err != nil {
		t.Fatal(err)
	}
	later = strings.TrimSpace(later)
	if later == base {
		t.Fatal("fixture did not advance HEAD")
	}
	runGitTest(t, repo, "update-ref", "refs/heads/origin/main", later)

	tr, err := Ensure(ctx, repo, t.TempDir(), "app", "1556901710432043090")
	if err != nil {
		t.Fatal(err)
	}
	got, err := gitOutput(ctx, tr.Path, "rev-parse", "HEAD")
	if err != nil {
		t.Fatal(err)
	}
	if strings.TrimSpace(got) != base {
		t.Fatalf("worktree HEAD=%s want remote tip %s (local HEAD %s)", strings.TrimSpace(got), base, later)
	}
}

func TestEnsurePreferredNoHEADFallback(t *testing.T) {
	t.Parallel()
	repo := initTestRepo(t)
	ctx := t.Context()
	// Only origin/main exists — preferred prod must fail without HEAD fallback.
	runGitTest(t, repo, "update-ref", "refs/remotes/origin/main", "HEAD")
	data := t.TempDir()
	_, err := EnsureWith(ctx, repo, data, "app", "tid-pref", EnsureOpts{PreferredPrimary: "prod"})
	if err == nil {
		t.Fatal("expected ensure error when preferred missing")
	}
	if !strings.Contains(err.Error(), "prod") {
		t.Fatalf("error should name prod: %v", err)
	}
}

func TestMaybeFetchIntervalThrottle(t *testing.T) {
	resetFetchStateForTest()
	t.Cleanup(resetFetchStateForTest)

	remote, seed := initRemotePair(t)
	repo := t.TempDir()
	runGitTest(t, repo, "clone", remote, ".")
	resetFetchStateForTest()

	ctx := context.Background()
	ran, err := MaybeFetch(ctx, repo, time.Hour)
	if err != nil || !ran {
		t.Fatalf("first fetch ran=%v err=%v", ran, err)
	}
	// Second call within interval must skip.
	ran, err = MaybeFetch(ctx, repo, time.Hour)
	if err != nil || ran {
		t.Fatalf("throttled fetch ran=%v err=%v", ran, err)
	}
	ran, err = MaybeFetch(ctx, repo, 0)
	if err != nil || ran {
		t.Fatalf("interval 0 ran=%v err=%v", ran, err)
	}
	// NoteFetched from outside should also throttle.
	resetFetchStateForTest()
	NoteFetched(repo)
	runGitTest(t, repo, "remote", "set-url", "origin", "/nonexistent-remote-path")
	ran, err = MaybeFetch(ctx, repo, time.Hour)
	if err != nil || ran {
		t.Fatalf("should skip after NoteFetched: ran=%v err=%v", ran, err)
	}
	_ = seed
}

func TestFetchNowBypassesThrottle(t *testing.T) {
	resetFetchStateForTest()
	t.Cleanup(resetFetchStateForTest)

	remote, seed := initRemotePair(t)
	repo := t.TempDir()
	runGitTest(t, repo, "clone", remote, ".")
	resetFetchStateForTest()
	NoteFetched(repo)

	if err := os.WriteFile(filepath.Join(seed, "a.txt"), []byte("v2\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGitTest(t, seed, "add", "a.txt")
	runGitTest(t, seed, "commit", "-m", "v2")
	runGitTest(t, seed, "push", "origin", "main")
	want, err := gitOutput(t.Context(), seed, "rev-parse", "HEAD")
	if err != nil {
		t.Fatal(err)
	}

	ran, err := FetchNow(t.Context(), repo)
	if err != nil || !ran {
		t.Fatalf("FetchNow ran=%v err=%v", ran, err)
	}
	got, err := gitOutput(t.Context(), repo, "rev-parse", "refs/remotes/origin/main")
	if err != nil {
		t.Fatal(err)
	}
	if got != want {
		t.Fatalf("origin/main=%s want %s", got, want)
	}
	ran, err = MaybeFetch(t.Context(), repo, time.Hour)
	if err != nil || ran {
		t.Fatalf("FetchNow should throttle the idle loop: ran=%v err=%v", ran, err)
	}
}

func TestFetchNowSkipAndFailureDoNotStamp(t *testing.T) {
	resetFetchStateForTest()
	t.Cleanup(resetFetchStateForTest)

	ran, err := FetchNow(t.Context(), "  ")
	if err != nil || ran {
		t.Fatalf("empty ran=%v err=%v", ran, err)
	}
	ran, err = FetchNow(t.Context(), t.TempDir())
	if err != nil || ran {
		t.Fatalf("non-repo ran=%v err=%v", ran, err)
	}

	remote, _ := initRemotePair(t)
	repo := t.TempDir()
	runGitTest(t, repo, "clone", remote, ".")
	resetFetchStateForTest()
	runGitTest(t, repo, "remote", "set-url", "origin", filepath.Join(t.TempDir(), "missing"))
	ran, err = FetchNow(t.Context(), repo)
	if err == nil || ran {
		t.Fatalf("bad origin ran=%v err=%v", ran, err)
	}
	runGitTest(t, repo, "remote", "set-url", "origin", remote)
	ran, err = MaybeFetch(t.Context(), repo, time.Hour)
	if err != nil || !ran {
		t.Fatalf("failed FetchNow stamped the throttle: ran=%v err=%v", ran, err)
	}
}

func TestFetchNowCancelledDoesNotStamp(t *testing.T) {
	resetFetchStateForTest()
	t.Cleanup(resetFetchStateForTest)

	remote, _ := initRemotePair(t)
	repo := t.TempDir()
	runGitTest(t, repo, "clone", remote, ".")
	resetFetchStateForTest()

	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	ran, err := FetchNow(ctx, repo)
	if !errors.Is(err, context.Canceled) || ran {
		t.Fatalf("ran=%v err=%v", ran, err)
	}
	ran, err = MaybeFetch(t.Context(), repo, time.Hour)
	if err != nil || !ran {
		t.Fatalf("cancelled FetchNow stamped the throttle: ran=%v err=%v", ran, err)
	}
}

func TestEnsureFetchesAndStartsFromOrigin(t *testing.T) {
	resetFetchStateForTest()
	t.Cleanup(resetFetchStateForTest)

	remote, seed := initRemotePair(t)

	// Freeze a local clone at the first tip.
	repo := t.TempDir()
	runGitTest(t, repo, "clone", remote, ".")
	out, err := exec.Command("git", "-C", repo, "rev-parse", "HEAD").Output()
	if err != nil {
		t.Fatal(err)
	}
	localSHA := strings.TrimSpace(string(out))

	// Advance remote without local fetch.
	if err := os.WriteFile(filepath.Join(seed, "a.txt"), []byte("v2\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGitTest(t, seed, "add", "a.txt")
	runGitTest(t, seed, "commit", "-m", "v2")
	runGitTest(t, seed, "push", "origin", "main")
	out, err = exec.Command("git", "-C", seed, "rev-parse", "HEAD").Output()
	if err != nil {
		t.Fatal(err)
	}
	wantSHA := strings.TrimSpace(string(out))
	if wantSHA == localSHA {
		t.Fatal("setup failed: remote should have advanced")
	}

	data := t.TempDir()
	ctx := context.Background()
	tr, err := EnsureWith(ctx, repo, data, "app", "fetch-tid", EnsureOpts{})
	if err != nil {
		t.Fatal(err)
	}
	got, err := exec.Command("git", "-C", tr.Path, "rev-parse", "HEAD").Output()
	if err != nil {
		t.Fatal(err)
	}
	if strings.TrimSpace(string(got)) != wantSHA {
		t.Fatalf("worktree HEAD=%s want remote tip %s (local was %s)",
			strings.TrimSpace(string(got)), wantSHA, localSHA)
	}

	// Reuse must not require fetch (and keeps same path).
	tr2, err := EnsureWith(ctx, repo, data, "app", "fetch-tid", EnsureOpts{})
	if err != nil {
		t.Fatal(err)
	}
	if tr2.Path != tr.Path {
		t.Fatalf("reuse path %q vs %q", tr2.Path, tr.Path)
	}
}

// initRemotePair returns a bare remote and a seed checkout with one commit on main.
func initRemotePair(t *testing.T) (remote, seed string) {
	t.Helper()
	remote = t.TempDir()
	runGitTest(t, remote, "init", "--bare")
	seed = t.TempDir()
	runGitTest(t, seed, "init")
	if err := os.WriteFile(filepath.Join(seed, "a.txt"), []byte("v1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGitTest(t, seed, "add", "a.txt")
	runGitTest(t, seed, "commit", "-m", "v1")
	runGitTest(t, seed, "branch", "-M", "main")
	runGitTest(t, seed, "remote", "add", "origin", remote)
	runGitTest(t, seed, "push", "-u", "origin", "main")
	// Bare default branch is often master; point HEAD at main so clone checks out.
	runGitTest(t, remote, "symbolic-ref", "HEAD", "refs/heads/main")
	return remote, seed
}

func runGitTest(t *testing.T, dir string, args ...string) {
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
