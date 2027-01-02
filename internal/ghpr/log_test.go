package ghpr

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/acoshift/grokwork/internal/gitworktree"
)

func TestParseCommitLog(t *testing.T) {
	raw := []byte(strings.Join([]string{
		"abc123def456\x1fFix bug\x1fAda\x1fada@ex.com\x1f2026-07-20T12:00:00Z",
		"deadbeef0001\x1fAdd feature\x1fBob\x1fbob@ex.com\x1f2026-07-19T08:30:00+00:00",
	}, "\n"))
	list, err := parseCommitLog(raw)
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 2 {
		t.Fatalf("len=%d", len(list))
	}
	if list[0].SHA != "abc123def456" || list[0].ShortSHA != "abc123d" || list[0].Subject != "Fix bug" {
		t.Fatalf("%+v", list[0])
	}
	if list[0].AuthorName != "Ada" || list[0].AuthorEmail != "ada@ex.com" {
		t.Fatalf("author %+v", list[0])
	}
	if !list[0].AuthorDate.Equal(time.Date(2026, 7, 20, 12, 0, 0, 0, time.UTC)) {
		t.Fatalf("date %v", list[0].AuthorDate)
	}
	if list[1].Subject != "Add feature" {
		t.Fatalf("%+v", list[1])
	}
}

func TestParseCommitLogEmpty(t *testing.T) {
	list, err := parseCommitLog(nil)
	if err != nil || list != nil {
		t.Fatalf("%v %v", list, err)
	}
}

func TestListCommitsWith(t *testing.T) {
	var saw []string
	run := func(ctx context.Context, dir, name string, args ...string) ([]byte, error) {
		saw = append([]string{name}, args...)
		if name != "git" || args[0] != "log" {
			t.Fatalf("unexpected %s %v", name, args)
		}
		return []byte("aa11bb22cc33\x1fHello\x1fX\x1fx@y.z\x1f2026-01-01T00:00:00Z\n"), nil
	}
	list, err := ListCommitsWith(context.Background(), run, "/repo", CommitListOpts{Ref: "main", Limit: 10})
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 1 || list[0].Subject != "Hello" {
		t.Fatalf("%+v", list)
	}
	joined := strings.Join(saw, " ")
	if !strings.Contains(joined, "log") || !strings.Contains(joined, "main") || !strings.Contains(joined, "-n 10") {
		t.Fatalf("args %v", saw)
	}
	if len(saw) < 2 || saw[len(saw)-2] != "--end-of-options" || saw[len(saw)-1] != "main" {
		t.Fatalf("ref not isolated from options: %v", saw)
	}
}

func TestFetchWith(t *testing.T) {
	var calls []string
	run := func(ctx context.Context, dir, name string, args ...string) ([]byte, error) {
		if dir != "/repo" {
			t.Fatalf("dir=%q", dir)
		}
		joined := strings.Join(append([]string{name}, args...), " ")
		calls = append(calls, joined)
		if len(args) > 0 && args[0] == "rev-parse" {
			return []byte("false\n"), nil
		}
		return []byte("ok\n"), nil
	}
	if err := FetchWith(context.Background(), run, "/repo"); err != nil {
		t.Fatal(err)
	}
	if len(calls) != 2 {
		t.Fatalf("calls %v", calls)
	}
	if calls[0] != "git rev-parse --is-shallow-repository" {
		t.Fatalf("probe %q", calls[0])
	}
	if calls[1] != "git fetch --all --prune" {
		t.Fatalf("fetch %q", calls[1])
	}
	if err := FetchWith(context.Background(), run, "  "); err == nil {
		t.Fatal("expected empty path error")
	}
}

func TestFetchWithUnshallowsShallowRepo(t *testing.T) {
	var fetchArgs []string
	run := func(ctx context.Context, dir, name string, args ...string) ([]byte, error) {
		if len(args) > 0 && args[0] == "rev-parse" {
			return []byte("true\n"), nil
		}
		fetchArgs = append([]string{name}, args...)
		return []byte("ok\n"), nil
	}
	if err := FetchWith(context.Background(), run, "/shallow"); err != nil {
		t.Fatal(err)
	}
	if strings.Join(fetchArgs, " ") != "git fetch --all --prune --unshallow" {
		t.Fatalf("args %v", fetchArgs)
	}
}

func TestFetchWithRateLimitStaysOnGitHubWithoutRepo(t *testing.T) {
	rateErr := errors.New("git fetch --all --prune: The requested URL returned error: 429")
	var calls []string
	run := func(ctx context.Context, dir, name string, args ...string) ([]byte, error) {
		joined := strings.Join(append([]string{name}, args...), " ")
		calls = append(calls, joined)
		if len(args) > 0 && args[0] == "rev-parse" {
			return []byte("false\n"), nil
		}
		if len(args) > 0 && args[0] == "remote" {
			t.Fatalf("origin URL read without a configured Grok Origin repo: %s", joined)
		}
		if len(args) > 1 && args[1] == "--all" {
			return nil, rateErr
		}
		t.Fatalf("unexpected git: %s", joined)
		return nil, nil
	}
	if err := FetchWith(t.Context(), run, "/repo"); !errors.Is(err, rateErr) {
		t.Fatalf("err %v", err)
	}
	if len(calls) != 2 || calls[1] != "git fetch --all --prune" {
		t.Fatalf("calls %v", calls)
	}
}

func TestFetchWithOptsFallsBackToGrokOrigin(t *testing.T) {
	rateErr := errors.New("git fetch --all --prune: The requested URL returned error: 429")
	var calls []string
	run := func(ctx context.Context, dir, name string, args ...string) ([]byte, error) {
		joined := strings.Join(append([]string{name}, args...), " ")
		calls = append(calls, joined)
		if len(args) > 0 && args[0] == "rev-parse" {
			return []byte("false\n"), nil
		}
		if len(args) > 0 && args[0] == "remote" {
			return []byte("https://github.com/acme/app.git\n"), nil
		}
		if len(args) > 1 && args[1] == "--all" {
			return nil, rateErr
		}
		return []byte("ok\n"), nil
	}
	opts := gitworktree.FetchOpts{GrokOriginRepo: "acme/app"}
	if err := FetchWithOpts(t.Context(), run, "/repo", opts); err != nil {
		t.Fatal(err)
	}
	want := "git fetch -- https://origin.cursor.com/acme/app.git refs/heads/*:refs/remotes/origin/*"
	if len(calls) != 4 || calls[3] != want {
		t.Fatalf("calls %v", calls)
	}
}

func TestListCommitsDefaultRefAndCap(t *testing.T) {
	var nArg string
	var ref string
	run := func(ctx context.Context, dir, name string, args ...string) ([]byte, error) {
		for i, a := range args {
			if a == "-n" && i+1 < len(args) {
				nArg = args[i+1]
			}
		}
		if len(args) > 0 {
			ref = args[len(args)-1]
		}
		return nil, nil
	}
	_, err := ListCommitsWith(context.Background(), run, "/r", CommitListOpts{Limit: 5000})
	if err != nil {
		t.Fatal(err)
	}
	if nArg != "2000" {
		t.Fatalf("limit cap want 2000 got %s", nArg)
	}
	if ref != "HEAD" {
		t.Fatalf("ref=%q", ref)
	}
}

func TestListCommitsSkip(t *testing.T) {
	var saw []string
	run := func(ctx context.Context, dir, name string, args ...string) ([]byte, error) {
		saw = append([]string{name}, args...)
		return []byte("aa11bb22cc33\x1fHello\x1fX\x1fx@y.z\x1f2026-01-01T00:00:00Z\n"), nil
	}
	_, err := ListCommitsWith(context.Background(), run, "/repo", CommitListOpts{Ref: "main", Limit: 50, Skip: 100})
	if err != nil {
		t.Fatal(err)
	}
	joined := strings.Join(saw, " ")
	if !strings.Contains(joined, "--skip 100") || !strings.Contains(joined, "-n 50") || !strings.Contains(joined, "main") {
		t.Fatalf("args %v", saw)
	}
	// Skip 0 must not emit --skip.
	saw = nil
	_, err = ListCommitsWith(context.Background(), run, "/repo", CommitListOpts{Limit: 10, Skip: 0})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(strings.Join(saw, " "), "--skip") {
		t.Fatalf("unexpected --skip: %v", saw)
	}
}

func TestShowCommitWith(t *testing.T) {
	full := "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	hasArg := func(args []string, want string) bool {
		for _, a := range args {
			if a == want {
				return true
			}
		}
		return false
	}
	run := func(ctx context.Context, dir, name string, args ...string) ([]byte, error) {
		switch {
		case len(args) > 0 && args[0] == "rev-parse":
			return []byte(full + "\n"), nil
		case hasArg(args, "-s"):
			return []byte(full + "\x1fSubject line\x1fAnn\x1fa@b.c\x1f2026-07-01T10:00:00Z\x1fBody paragraph.\n"), nil
		case hasArg(args, "--stat"):
			return []byte(" foo.go | 2 +-\n 1 file changed\n"), nil
		case hasArg(args, "-p"):
			return []byte(samplePatch), nil
		default:
			t.Fatalf("unexpected args %v", args)
			return nil, nil
		}
	}
	d, err := ShowCommitWith(context.Background(), run, "/repo", "aaaaaaa", DiffCaps{})
	if err != nil {
		t.Fatal(err)
	}
	if d.SHA != full || d.ShortSHA != "aaaaaaa" {
		t.Fatalf("sha %+v", d.CommitSummary)
	}
	if d.Subject != "Subject line" || d.Body != "Body paragraph." {
		t.Fatalf("meta %+v", d)
	}
	if !strings.Contains(d.Stat, "foo.go") {
		t.Fatalf("stat %q", d.Stat)
	}
	if len(d.Diff.Files) != 2 {
		t.Fatalf("diff files=%d", len(d.Diff.Files))
	}
}

func TestShowCommitEmptySHA(t *testing.T) {
	_, err := ShowCommitWith(context.Background(), nil, "/r", "  ", DiffCaps{})
	if err == nil {
		t.Fatal("expected error")
	}
}

func TestCompareCommits(t *testing.T) {
	dir := t.TempDir()
	git := func(args ...string) string {
		t.Helper()
		out, err := defaultRunner(t.Context(), dir, "git", append([]string{"-c", "user.name=t", "-c", "user.email=t@example.com"}, args...)...)
		if err != nil {
			t.Fatal(err)
		}
		return strings.TrimSpace(string(out))
	}
	git("init", "-b", "main")
	var shas []string
	for _, subject := range []string{"one", "two", "three", "four"} {
		git("commit", "--allow-empty", "-m", subject)
		shas = append(shas, git("rev-parse", "HEAD"))
	}
	got, err := CompareCommits(t.Context(), nil, dir, shas[0], shas[3], 2)
	if err != nil || got.Ahead != 3 || got.Behind != 0 || len(got.Commits) != 2 || got.Commits[0].Subject != "four" {
		t.Fatalf("newer: %+v %v", got, err)
	}
	got, err = CompareCommits(t.Context(), nil, dir, shas[3], shas[1], 10)
	if err != nil || got.Ahead != 0 || got.Behind != 2 || len(got.Commits) != 0 {
		t.Fatalf("older: %+v %v", got, err)
	}
	for _, bad := range []string{"", "main", "--output=x", "0123456789012345678901234567890123456789"} {
		if _, err := CompareCommits(t.Context(), nil, dir, bad, shas[0], 5); err == nil {
			t.Errorf("%q was taken", bad)
		}
	}
}
