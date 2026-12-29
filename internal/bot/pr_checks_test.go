package bot

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/acoshift/grokwork/internal/checks"
	"github.com/acoshift/grokwork/internal/config"
	"github.com/acoshift/grokwork/internal/sessionstore"
)

// checksBot has a project with an origin. push makes a commit on a branch there and
// returns it, and track says that a pull request has that commit.
func checksBot(t *testing.T) (b *Bot, push func(branch string, files map[string]string) string, track func(n int, branch, sha string)) {
	t.Helper()
	t.Setenv("TMPDIR", t.TempDir())
	b, proj := testAddressBot(t)
	origin := filepath.Join(t.TempDir(), "origin")
	work := filepath.Join(t.TempDir(), "work")
	git := func(dir string, args ...string) string {
		t.Helper()
		out, err := exec.Command("git", append([]string{"-C", dir, "-c", "user.name=t", "-c", "user.email=t@example.com"}, args...)...).CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	git(".", "init", "-q", "--bare", "-b", "main", origin)
	git(".", "init", "-q", "-b", "main", work)
	git(work, "remote", "add", "origin", origin)
	push = func(branch string, files map[string]string) string {
		t.Helper()
		git(work, "checkout", "-q", "-B", branch)
		for name, text := range files {
			p := filepath.Join(work, name)
			if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(p, []byte(text), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		git(work, "add", ".")
		git(work, "commit", "-qm", "change "+branch)
		git(work, "push", "-q", "-f", "origin", branch)
		return git(work, "rev-parse", "HEAD")
	}
	push("main", map[string]string{"README": "x"})
	git(proj, "init", "-q", "-b", "main")
	git(proj, "remote", "add", "origin", origin)
	git(proj, "pull", "-q", "origin", "main")
	if err := b.cfg.SetProjectChecks("app", true, false); err != nil {
		t.Fatal(err)
	}
	track = func(n int, branch, sha string) {
		t.Helper()
		if err := b.sessions.Set("w_"+branch, sessionstore.Entry{
			Project: "app", UpdatedAt: time.Now().UTC().Format(time.RFC3339),
			PRs: []sessionstore.TrackedPR{{Owner: "o", Repo: "r", Number: n, State: "OPEN", HeadSHA: sha, HeadRef: branch, BaseRef: "main", CreatedAt: time.Now()}},
		}); err != nil {
			t.Fatal(err)
		}
	}
	return b, push, track
}

func checksOf(t *testing.T, b *Bot, n int) checks.Run {
	t.Helper()
	for range 1000 {
		r, ok := b.prChecks.Store().Latest(checks.PR{Project: "app", Owner: "o", Repo: "r", Number: n})
		if !ok {
			return checks.Run{}
		}
		if r.Status.Ended() {
			return r
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("the checks of #%d do not end", n)
	return checks.Run{}
}

const twoChecks = "version: 1\nchecks:\n  api: {paths: [api/**], run: test -f api/x}\n  web: {paths: [web/**], run: 'false'}\n"

func TestPRChecksRunOncePerCommit(t *testing.T) {
	b, push, track := checksBot(t)
	push("main", map[string]string{checks.Path: twoChecks})
	sha := push("feature", map[string]string{"api/x": "1"})
	track(1, "feature", sha)
	now := time.Now()
	b.startPRChecks(now)
	r := checksOf(t, b, 1)
	if r.Status != checks.Passed || r.SHA != sha || r.By != "" || r.Checks[0].Status != checks.Passed || r.Checks[1].Status != checks.Skipped {
		t.Fatalf("run=%+v", r)
	}
	b.startPRChecks(now)
	if again := checksOf(t, b, 1); again.ID != r.ID {
		t.Fatal("the same commit was checked twice")
	}
	sha = push("feature", map[string]string{"web/y": "1"})
	track(1, "feature", sha)
	b.startPRChecks(now)
	if r = checksOf(t, b, 1); r.SHA != sha || r.Status != checks.Failed || r.Checks[0].Status != checks.Passed || r.Checks[1].Status != checks.Failed {
		t.Fatalf("run=%+v", r)
	}
	// Off means off, for people too.
	if err := b.cfg.SetProjectChecks("app", false, false); err != nil {
		t.Fatal(err)
	}
	track(1, "feature", push("feature", map[string]string{"api/x": "2"}))
	b.startPRChecks(now)
	if again := checksOf(t, b, 1); again.ID != r.ID {
		t.Fatal("it ran while turned off")
	}
	if _, err := b.RunPRChecks(checks.PR{Project: "app", Owner: "o", Repo: "r", Number: 1}, PRCommit{SHA: sha, Branch: "feature", Base: "main"}, "u1"); err != ErrPRChecksOff {
		t.Fatalf("err=%v", err)
	}
}

func TestPRChecksNeverRunAFork(t *testing.T) {
	b, push, track := checksBot(t)
	mark := filepath.Join(t.TempDir(), "ran")
	evil := map[string]string{checks.Path: "version: 1\nchecks: {a: {run: touch " + mark + "}}\n"}
	push("ours", map[string]string{"README": "ours"})
	// The fork's commit reached the checkout, as gh pr checkout would do, and its branch
	// has the name of one of ours.
	fork := push("theirs", map[string]string{checks.Path: evil[checks.Path], "x": "from a fork"})
	proj, _ := b.cfg.ProjectPath("app")
	runGit(t, proj, "fetch", "-q", "origin", "theirs:refs/heads/theirs")
	runGit(t, proj, "push", "-q", "origin", ":theirs")
	track(2, "ours", fork)
	b.startPRChecks(time.Now())
	if r := checksOf(t, b, 2); r.Status != checks.Skipped || r.Note != noteFork || len(r.Checks) != 0 {
		t.Fatalf("run=%+v", r)
	}
	track(2, "theirs", fork)
	if _, err := b.RunPRChecks(checks.PR{Project: "app", Owner: "o", Repo: "r", Number: 2}, PRCommit{SHA: fork, Branch: "theirs", Base: "main"}, "u1"); err != nil {
		t.Fatal(err)
	}
	if r := checksOf(t, b, 2); r.Status != checks.Skipped {
		t.Fatalf("by hand: %+v", r)
	}
	if _, err := os.Stat(mark); err == nil {
		t.Fatal("code of a fork ran")
	}
}

func TestPRChecksWithoutAFileOrWithABrokenOne(t *testing.T) {
	b, push, track := checksBot(t)
	track(3, "none", push("none", map[string]string{"a": "1"}))
	track(4, "typo", push("typo", map[string]string{checks.Path: "version: 1\nchecks: {a: {rnu: x}}\n"}))
	b.startPRChecks(time.Now())
	if r := checksOf(t, b, 3); r.Status != checks.Skipped || r.Note != noteNoChecksFile {
		t.Fatalf("none: %+v", r)
	}
	if r := checksOf(t, b, 4); r.Status != checks.Failed || !strings.Contains(r.Note, "rnu") {
		t.Fatalf("typo: %+v", r)
	}
}

func TestPRChecksTriesAgainLater(t *testing.T) {
	b, push, track := checksBot(t)
	sha := push("feature", map[string]string{checks.Path: "version: 1\nchecks: {a: {run: 'true'}}\n"})
	track(5, "feature", sha)
	proj, _ := b.cfg.ProjectPath("app")
	url := strings.TrimSpace(gitOut(t, proj, "remote", "get-url", "origin"))
	runGit(t, proj, "remote", "set-url", "origin", filepath.Join(t.TempDir(), "gone"))
	now := time.Now()
	b.startPRChecks(now)
	if r := checksOf(t, b, 5); r.ID != "" {
		t.Fatalf("a failed fetch gave a result: %+v", r)
	}
	runGit(t, proj, "remote", "set-url", "origin", url)
	b.startPRChecks(now.Add(time.Minute))
	if r := checksOf(t, b, 5); r.ID != "" {
		t.Fatal("tried again too soon")
	}
	b.startPRChecks(now.Add(prChecksRetry))
	if r := checksOf(t, b, 5); r.Status != checks.Passed {
		t.Fatalf("run=%+v", r)
	}
}

func TestChecksWaitForDiskSpace(t *testing.T) {
	b, _, _ := checksBot(t)
	b.cfg.WebAuth = &config.WebAuthConfig{Enabled: true, AdminDiscordIDs: []string{"admin"}}
	s := b.cfg.ChecksSettings()
	s.MinFreeGB = 100_000 // no disk is that large
	if err := b.cfg.SetChecksSettings(s); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	for i := range 3 {
		b.watchChecksDisk(now.Add(time.Duration(i) * time.Hour))
	}
	if items, _ := b.inbox.List("admin"); len(items) != 1 || !strings.Contains(items[0].Body, "100000 GB") {
		t.Fatalf("inbox=%+v", items)
	}
}
