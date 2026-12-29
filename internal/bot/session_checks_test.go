package bot

import (
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/acoshift/grokwork/internal/checks"
	"github.com/acoshift/grokwork/internal/config"
	"github.com/acoshift/grokwork/internal/sessionstore"
)

func verifyNow(t *testing.T, b *Bot, name string) (sessionstore.LastVerify, checks.Run) {
	t.Helper()
	ended := make(chan error, 1)
	if _, err := b.StartVerify("w_g", name, "1", func(_ []string, err error) { ended <- err }); err != nil {
		t.Fatal(err)
	}
	select {
	case <-ended:
	case <-time.After(20 * time.Second):
		t.Fatal("did not end")
	}
	b.drainWG.Wait()
	e, _ := b.sessions.Get("w_g")
	r, err := b.prChecks.Store().Get(e.LastVerify.RunID)
	if err != nil {
		t.Fatalf("no run: %v", err)
	}
	return *e.LastVerify, r
}

func TestSessionRunsTheChecksOfItsFiles(t *testing.T) {
	t.Setenv("TMPDIR", t.TempDir())
	b, cwd, _ := gitSessionBot(t)
	// The settings' commands are for repositories without the file.
	pc := b.cfg.Projects["app"]
	pc.VerifyCommands = []config.VerifyCommand{{Name: "old", Command: "exit 9"}}
	b.cfg.Projects["app"] = pc
	commitIn(t, cwd, ".gitignore", "secret\n")
	writeIn(t, cwd, "secret", "x")
	writeIn(t, cwd, "a.txt", "changed, not committed\n")
	writeIn(t, cwd, "new.txt", "new\n")
	if err := exec.Command("mkdir", filepath.Join(cwd, ".grokwork")).Run(); err != nil {
		t.Fatal(err)
	}
	writeIn(t, cwd, checks.Path, `version: 1
checks:
  mine: {run: "grep changed a.txt && test -f new.txt && test ! -e secret && touch litter"}
  other: {paths: [web/**], run: "exit 1"}
`)
	status := func() string {
		out, err := exec.Command("git", "-C", cwd, "status", "--porcelain").Output()
		if err != nil {
			t.Fatal(err)
		}
		return string(out)
	}
	before := status()
	e, _ := b.sessions.Get("w_g")
	if !b.CanVerify(e) {
		t.Fatal("the page would offer no checks")
	}

	// This change has a new checks file, so all of them run.
	last, run := verifyNow(t, b, "")
	if last.OK || last.Name != "mine, other" || run.Session != "w_g" || run.Checks[0].Status != checks.Passed {
		t.Fatalf("last=%+v run=%+v", last, run)
	}
	if status() != before {
		t.Fatalf("the worktree changed:\n%s", status())
	}
	// With the file on the main branch, only what the change needs.
	runGitWave2(t, cwd, "update-ref", "refs/remotes/origin/main", snapshotOf(t, cwd))
	writeIn(t, cwd, "new.txt", "newer\n")
	if last, run = verifyNow(t, b, ""); !last.OK || last.Name != "mine" || run.Checks[1].Status != checks.Skipped {
		t.Fatalf("last=%+v run=%+v", last, run)
	}
	// One that is asked for runs all the same.
	if last, _ = verifyNow(t, b, "other"); last.OK || last.Name != "other" {
		t.Fatalf("last=%+v", last)
	}
	if _, err := b.StartVerify("w_g", "old", "1", nil); err == nil || !strings.Contains(err.Error(), "mine, other") {
		t.Fatalf("unknown name: %v", err)
	}
	if _, running := b.Verifying("w_g"); running {
		t.Fatal("a refused start left the session busy")
	}
	// No pull request gets this result.
	if _, ok := b.prChecks.Store().Latest(run.PR); ok {
		t.Fatal("a session's run counts for a pull request")
	}

	paused := b.cfg.ChecksSettings()
	paused.Paused = true
	if err := b.cfg.SetChecksSettings(paused); err != nil {
		t.Fatal(err)
	}
	if _, err := b.StartVerify("w_g", "", "1", nil); err == nil || !strings.Contains(err.Error(), "paused") {
		t.Fatalf("paused: %v", err)
	}
}

func snapshotOf(t *testing.T, cwd string) string {
	t.Helper()
	runGitWave2(t, cwd, "add", "-A")
	runGitWave2(t, cwd, "-c", "user.name=t", "-c", "user.email=t@example.com", "commit", "-q", "-m", "x")
	out, err := exec.Command("git", "-C", cwd, "rev-parse", "HEAD").Output()
	if err != nil {
		t.Fatal(err)
	}
	return strings.TrimSpace(string(out))
}

// A fork's code is that of somebody who cannot push here.
func TestSessionChecksNeverRunAFork(t *testing.T) {
	b, cwd, _ := gitSessionBot(t)
	runGitWave2(t, cwd, "remote", "set-url", "origin", "https://github.com/o/r.git")
	if err := exec.Command("mkdir", filepath.Join(cwd, ".grokwork")).Run(); err != nil {
		t.Fatal(err)
	}
	writeIn(t, cwd, checks.Path, "version: 1\nchecks:\n  a: {run: 'true'}\n")
	set := func(e sessionstore.Entry) {
		t.Helper()
		e.Project, e.Cwd, e.WorktreeBranch = "app", cwd, "patch-1"
		if err := b.sessions.Set("w_g", e); err != nil {
			t.Fatal(err)
		}
	}
	set(sessionstore.Entry{PRs: []sessionstore.TrackedPR{{Owner: "o", Repo: "r", Number: 1, State: "OPEN", HeadRef: "patch-1"}}})
	if _, err := b.StartVerify("w_g", "", "1", nil); err == nil || !strings.Contains(err.Error(), "fork") {
		t.Fatalf("fork: %v", err)
	}
	set(sessionstore.Entry{AskPRKey: "o/r#1"})
	if e, _ := b.sessions.Get("w_g"); b.CanVerify(e) {
		t.Fatal("offered for a question on a pull request")
	}
	if _, err := b.StartVerify("w_g", "", "1", nil); err == nil {
		t.Fatal("ran for a question on a pull request")
	}
	if n := len(b.prChecks.Store().List(func(checks.Run) bool { return true })); n != 0 {
		t.Fatalf("%d runs", n)
	}
	runGitWave2(t, cwd, "update-ref", "refs/remotes/origin/patch-1", "HEAD")
	set(sessionstore.Entry{PRs: []sessionstore.TrackedPR{{Owner: "o", Repo: "r", Number: 1, State: "OPEN", HeadRef: "patch-1"}}})
	if last, _ := verifyNow(t, b, ""); !last.OK {
		t.Fatalf("own branch: %+v", last)
	}
}

func TestVerifyCommandThatLeavesSomethingRunning(t *testing.T) {
	b, cwd, _ := gitSessionBot(t)
	res := b.runOneVerify(cwd, config.VerifyCommand{Name: "x", Command: "sleep 20 & echo ok"})
	if !res.OK || res.Elapsed > 15*time.Second {
		t.Fatalf("%+v", res)
	}
	if card := formatVerifyCard(verifyResult{Name: "x", Log: "/Users/someone/data/checks/work/c_1/api/a.go:3: broken"}); strings.Contains(card, "someone") || !strings.Contains(card, "broken") {
		t.Fatalf("card: %s", card)
	}
}
