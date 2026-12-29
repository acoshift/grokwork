package bot

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/acoshift/grokwork/internal/checks"
	"github.com/acoshift/grokwork/internal/config"
	"github.com/acoshift/grokwork/internal/gitworktree"
	"github.com/acoshift/grokwork/internal/grokrun"
	"github.com/acoshift/grokwork/internal/sessionstore"
)

// otherClone works on the project's origin like somebody else: push makes a commit on
// branch, started from another one, and removes the files that are empty.
func otherClone(t *testing.T, b *Bot) (push func(branch, from string, files map[string]string) string) {
	t.Helper()
	proj, _ := b.cfg.ProjectPath("app")
	origin := strings.TrimSpace(gitOut(t, proj, "remote", "get-url", "origin"))
	dir := filepath.Join(t.TempDir(), "other")
	if out, err := exec.Command("git", "clone", "-q", origin, dir).CombinedOutput(); err != nil {
		t.Fatalf("clone: %v %s", err, out)
	}
	return func(branch, from string, files map[string]string) string {
		t.Helper()
		runGit(t, dir, "fetch", "-q", "origin")
		runGit(t, dir, "checkout", "-q", "-B", branch, "origin/"+from)
		for name, body := range files {
			if body == "" {
				runGit(t, dir, "rm", "-q", name)
				continue
			}
			put(t, dir, name, body)
		}
		runGit(t, dir, "add", "-A")
		runGit(t, dir, "-c", "user.name=t", "-c", "user.email=t@example.com", "commit", "-qm", "change "+branch)
		runGit(t, dir, "push", "-q", "-f", "origin", branch)
		return strings.TrimSpace(gitOut(t, dir, "rev-parse", "HEAD"))
	}
}

// Each change is right alone, and the two break the main branch together.
const notBoth = "version: 1\nchecks:\n  both: {paths: [a, b], run: \"! { test -f a && test -f b; }\"}\n  web: {paths: [web/**], run: \"true\"}\n"

func TestChecksSeeTheChangeMerged(t *testing.T) {
	b, _, track := checksBot(t)
	push := otherClone(t, b)
	base := push("main", "main", map[string]string{checks.Path: notBoth, "same": "1"})
	one := push("one", "main", map[string]string{"a": "1"})
	track(1, "one", one)
	b.startPRChecks(time.Now())
	if r := checksOf(t, b, 1); r.Status != checks.Passed || r.Commit != "" || r.BaseSHA != base {
		t.Fatalf("up to date: %+v", r)
	}
	two := push("two", "main", map[string]string{"b": "1"})
	clash := push("clash", "main", map[string]string{"same": "2", "a": "1"})
	gone := push("gone", "main", map[string]string{checks.Path: ""})
	base = push("main", "main", map[string]string{"a": "1", "same": "3"})
	track(2, "two", two)
	track(3, "clash", clash)
	track(4, "gone", gone)
	b.startPRChecks(time.Now())
	if r := checksOf(t, b, 2); r.Status != checks.Failed || r.SHA != two || r.Commit == "" || r.BaseSHA != base || r.Conflict {
		t.Fatalf("merged: %+v", r)
	}
	r := checksOf(t, b, 3)
	if r.Status != checks.Passed || !r.Conflict || r.Commit != "" {
		t.Fatalf("conflict: %+v", r)
	}
	if st := b.runStatuses(r); !strings.Contains(st[len(st)-1].Description, "conflicts with main") {
		t.Fatalf("GitHub hears: %+v", st)
	}
	if r := checksOf(t, b, 4); r.Status != checks.Failed || r.Note != noteFileRemoved {
		t.Fatalf("deleted the file: %+v", r)
	}
}

func TestPRGetsChecksWhenTheBaseBranchDoes(t *testing.T) {
	b, _, track := checksBot(t)
	push := otherClone(t, b)
	track(1, "old", push("old", "main", map[string]string{"a": "1"}))
	b.startPRChecks(time.Now())
	first := checksOf(t, b, 1)
	b.startPRChecks(time.Now())
	if again := checksOf(t, b, 1); first.Note != noteNoChecksFile || again.ID != first.ID {
		t.Fatalf("first=%+v again=%+v", first, again)
	}
	track(2, "clash", push("clash", "main", map[string]string{"README": "mine"}))
	push("main", "main", map[string]string{checks.Path: notBoth, "README": "theirs"})
	proj, _ := b.cfg.ProjectPath("app")
	runGit(t, proj, "fetch", "-q", "origin")
	b.startPRChecks(time.Now())
	if r := checksOf(t, b, 2); r.Status != checks.Failed || r.Note != noteFileMissing {
		t.Fatalf("it conflicts, so it cannot get the file: %+v", r)
	}
	if r := checksOf(t, b, 1); r.Status != checks.Passed || r.Checks[0].Name != "both" {
		t.Fatalf("run=%+v", r)
	}
}

func TestMergeTestsAgainWhenTheBaseBranchMoved(t *testing.T) {
	b, f, _, track := reportingBot(t)
	push := otherClone(t, b)
	b.mergeJobTick = 20 * time.Millisecond
	push("main", "main", map[string]string{checks.Path: notBoth})
	good, bad := push("good", "main", map[string]string{"web/x": "1", "b2": "1"}), push("bad", "main", map[string]string{"b": "1"})
	track(1, "good", good)
	track(2, "bad", bad)
	b.startPRChecks(time.Now())
	if checksOf(t, b, 1).Status != checks.Passed || checksOf(t, b, 2).Status != checks.Passed {
		t.Fatal("each one is right alone")
	}
	// Somebody else's change goes in.
	tip := push("main", "main", map[string]string{"a": "1"})
	var mu sync.Mutex
	merged := map[string]bool{}
	run := func(ctx context.Context, dir, name string, args ...string) ([]byte, error) {
		joined := strings.Join(args, " ")
		n, sha, head := 1, good, "good"
		if strings.Contains(joined, "pulls/2") || strings.Contains(joined, "pull/2") || slices.Contains(args, "2") {
			n, sha, head = 2, bad, "bad"
		}
		switch {
		case strings.Contains(joined, "/statuses/"):
			return f.run(ctx, dir, name, args...)
		case strings.Contains(joined, "/merge"):
			mu.Lock()
			defer mu.Unlock()
			merged[head] = true
			return []byte(`{"merged":true,"sha":"x"}`), nil
		case slices.Contains(args, "checks"):
			return []byte(`[{"name":"ci","state":"SUCCESS","bucket":"pass"}]`), nil
		}
		return fmt.Appendf(nil, `{"number":%d,"title":"t","state":"OPEN","headRefOid":%q,"headRefName":%q,"baseRefName":"main"}`, n, sha, head), nil
	}
	b.ghRunner = run
	SetMergeFixHooksForTest(b, func(MergeJob) (string, error) { return "", fmt.Errorf("no fix in this test") }, nil)
	proj, _ := b.cfg.ProjectPath("app")
	for n := 1; n <= 2; n++ {
		if _, err := b.StartMerge(StartMergeOpts{Project: "app", Owner: "o", Repo: "r", Number: n, CWD: proj, Actor: Actor{ID: "u1"}, Runner: run}); err != nil {
			t.Fatal(err)
		}
	}
	one, ok := WaitMergeJobForTest(b, "o", "r", 1, 20*time.Second)
	if !ok || one.Status != MergeJobMerged {
		t.Fatalf("one=%+v", one)
	}
	if r := checksOf(t, b, 1); r.BaseSHA != tip || r.Checks[1].From == "" {
		t.Fatalf("what the base branch changed does not concern web: %+v", r)
	}
	two, ok := WaitMergeJobForTest(b, "o", "r", 2, 20*time.Second)
	if !ok || two.Status != MergeJobFailed {
		t.Fatalf("two=%+v", two)
	}
	mu.Lock()
	defer mu.Unlock()
	if !merged["good"] || merged["bad"] {
		t.Fatalf("merged=%v", merged)
	}
	if text, _ := b.serverChecksLog("o", "r", bad, 4000); !strings.Contains(text, "merged with origin/main at "+tip[:7]) {
		t.Fatalf("the agent is not told: %s", text)
	}
}

// directSession is a session w_d that ships without a pull request, with one commit.
func directSession(t *testing.T, b *Bot, files map[string]string) (cwd string, ship func(anyway bool) bool) {
	t.Helper()
	proj, _ := b.cfg.ProjectPath("app")
	runGit(t, proj, "fetch", "-q", "origin")
	cwd = filepath.Join(t.TempDir(), "work")
	runGit(t, proj, "worktree", "add", "-q", "-b", "grokwork/w_d", cwd, "origin/main")
	if err := b.sessions.Set("w_d", sessionstore.Entry{Project: "app", Cwd: cwd, MainCwd: proj, WorktreeBranch: "grokwork/w_d", ShipMode: sessionstore.ShipModeDirect, Goal: "a change", Label: sessionstore.LabelDone, LabelManual: true}); err != nil {
		t.Fatal(err)
	}
	commitAll(t, cwd, files)
	return cwd, func(anyway bool) bool {
		return b.shipDirectAfterTask(t.Context(), nil, false, "w_d", projectRef{Name: "app", Cwd: proj}, cwd, "grokwork/w_d", Actor{ID: "u1"}, grokrun.Result{}, anyway)
	}
}

func commitAll(t *testing.T, cwd string, files map[string]string) {
	t.Helper()
	for name, body := range files {
		put(t, cwd, name, body)
	}
	runGit(t, cwd, "add", "-A")
	runGit(t, cwd, "-c", "user.name=t", "-c", "user.email=t@example.com", "commit", "-qm", "work")
}

func onMain(t *testing.T, b *Bot, sha string) bool {
	t.Helper()
	proj, _ := b.cfg.ProjectPath("app")
	runGit(t, proj, "fetch", "-q", "origin")
	return gitworktree.OnOriginBranch(t.Context(), proj, "main", sha)
}

func TestDirectShipWaitsForItsChecks(t *testing.T) {
	b, _, _, _ := reportingBot(t)
	setGitIdentity(t)
	push := otherClone(t, b)
	push("main", "main", map[string]string{checks.Path: notBoth, "a": "1"})
	cwd, ship := directSession(t, b, map[string]string{"b": "1"})
	bad := strings.TrimSpace(gitOut(t, cwd, "rev-parse", "HEAD"))
	if ship(false) || onMain(t, b, bad) {
		t.Fatal("it shipped with a failing check")
	}
	e, _ := b.sessions.Get("w_d")
	if !strings.Contains(e.ShipBlocked, "both") || e.Label != sessionstore.LabelBlocked || e.LastVerify == nil || e.LastVerify.OK {
		t.Fatalf("entry=%+v", e)
	}
	if items, _ := b.Inbox().List("u1"); len(items) != 1 || items[0].Kind != "ship.blocked" {
		t.Fatalf("inbox=%+v", items)
	}
	// Fixed, and the main branch moved meanwhile.
	runGit(t, cwd, "rm", "-q", "b")
	commitAll(t, cwd, map[string]string{"web/x": "1"})
	push("main", "main", map[string]string{"other": "1"})
	head := strings.TrimSpace(gitOut(t, cwd, "rev-parse", "HEAD"))
	if !ship(false) || !onMain(t, b, head) {
		e, _ = b.sessions.Get("w_d")
		t.Fatalf("not shipped: %q", e.ShipBlocked)
	}
	if e, _ = b.sessions.Get("w_d"); e.ShipBlocked != "" || e.Label != sessionstore.LabelDone {
		t.Fatalf("entry=%+v", e)
	}
	if _, running := b.Verifying("w_d"); running {
		t.Fatal("it is still marked as running")
	}
}

func TestShipAnywayAndAgain(t *testing.T) {
	b, _, _ := checksBot(t)
	setGitIdentity(t)
	push := otherClone(t, b)
	push("main", "main", map[string]string{checks.Path: notBoth, "a": "1"})
	cwd, ship := directSession(t, b, map[string]string{"b": "1"})
	head := strings.TrimSpace(gitOut(t, cwd, "rev-parse", "HEAD"))
	pc := b.cfg.Projects["app"]
	pc.AllowedUserIDs, pc.SafeTeamMode, pc.CapabilityByUser = []string{"u1", "reader"}, new(true), map[string]string{"u1": "builder", "reader": "operator"}
	b.cfg.Projects["app"] = pc
	if b.ShipAgain("w_d", true, Actor{ID: "u1"}) == nil {
		t.Fatal("nothing waits yet")
	}
	if ship(false) {
		t.Fatal("shipped")
	}
	if err := b.ShipAgain("w_d", true, Actor{ID: "reader"}); err == nil {
		t.Fatal("somebody who may not ship did")
	}
	wait := func() sessionstore.Entry {
		t.Helper()
		for range 1500 {
			if !b.isThreadBusy("w_d") {
				e, _ := b.sessions.Get("w_d")
				return e
			}
			time.Sleep(10 * time.Millisecond)
		}
		t.Fatal("still busy")
		return sessionstore.Entry{}
	}
	if err := b.ShipAgain("w_d", false, Actor{ID: "u1"}); err != nil {
		t.Fatal(err)
	}
	if e := wait(); e.ShipBlocked == "" || onMain(t, b, head) {
		t.Fatalf("the check still fails: %+v", e)
	}
	if err := b.ShipAgain("w_d", true, Actor{ID: "u1"}); err != nil {
		t.Fatal(err)
	}
	if e := wait(); e.ShipBlocked != "" || !onMain(t, b, head) {
		t.Fatalf("not shipped: %+v", e)
	}
	if turns := historyTurns(b, "w_d"); turns != 0 {
		t.Fatalf("%d turns, but no agent ran", turns)
	}
}

func historyTurns(b *Bot, id string) int {
	th, err := b.history.Get(id)
	if err != nil {
		return 0
	}
	return len(th.Turns)
}

func TestShipChecksAgainWhenTheMainBranchMoves(t *testing.T) {
	b, _, _ := checksBot(t)
	setGitIdentity(t)
	push := otherClone(t, b)
	gate := filepath.Join(t.TempDir(), "gate")
	push("main", "main", map[string]string{checks.Path: "version: 1\nchecks:\n  slow: {run: \"touch '" + gate + ".in'; while [ ! -f '" + gate + "' ]; do sleep 0.05; done; ! { test -f a && test -f b; }\"}\n"})
	cwd, ship := directSession(t, b, map[string]string{"b": "1"})
	head := strings.TrimSpace(gitOut(t, cwd, "rev-parse", "HEAD"))
	done := make(chan bool, 1)
	go func() { done <- ship(false) }()
	for range 1000 {
		if _, err := os.Stat(gate + ".in"); err == nil {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	push("main", "main", map[string]string{"a": "1"})
	if err := os.WriteFile(gate, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if <-done || onMain(t, b, head) {
		t.Fatal("it shipped on the result of the old main branch")
	}
}

func TestShipStopsWithTheRunAndPausedIsNoPass(t *testing.T) {
	b, _, _ := checksBot(t)
	setGitIdentity(t)
	push := otherClone(t, b)
	push("main", "main", map[string]string{checks.Path: "version: 1\nchecks: {slow: {run: sleep 60}}\n"})
	cwd, ship := directSession(t, b, map[string]string{"b": "1"})
	proj, _ := b.cfg.ProjectPath("app")
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	start := time.Now()
	if b.shipDirectAfterTask(ctx, nil, false, "w_d", projectRef{Name: "app", Cwd: proj}, cwd, "grokwork/w_d", Actor{ID: "u1"}, grokrun.Result{}, false) || time.Since(start) > 30*time.Second {
		t.Fatal("cancel did not stop it")
	}
	set := b.cfg.ChecksSettings()
	set.Paused = true
	if err := b.cfg.SetChecksSettings(set); err != nil {
		t.Fatal(err)
	}
	if ship(false) {
		t.Fatal("shipped without its checks")
	}
	if e, _ := b.sessions.Get("w_d"); !strings.Contains(e.ShipBlocked, "paused") {
		t.Fatalf("entry=%+v", e)
	}
}

func TestShippedCommitIsReported(t *testing.T) {
	b, f, _, _ := reportingBot(t)
	setGitIdentity(t)
	push := otherClone(t, b)
	push("main", "main", map[string]string{checks.Path: notBoth})
	cwd, ship := directSession(t, b, map[string]string{"web/x": "1"})
	proj, _ := b.cfg.ProjectPath("app")
	origin := strings.TrimSpace(gitOut(t, proj, "remote", "get-url", "origin"))
	// The checks know the repository by its GitHub address.
	e, _ := b.sessions.Get("w_d")
	r := shipRepo{SessionRepo: sessionstore.SessionRepo{Name: "app", Cwd: cwd, MainCwd: proj, Branch: "grokwork/w_d"}, primary: "main"}
	runGit(t, proj, "remote", "set-url", "origin", "https://github.com/o/r.git")
	x, run, err := b.startShipChecks(t.Context(), "w_d", e, r)
	if err != nil || run == nil {
		t.Fatalf("%+v %v", x, err)
	}
	run.work()
	runGit(t, proj, "remote", "set-url", "origin", origin)
	if !ship(false) {
		t.Fatal("not shipped")
	}
	head := strings.TrimSpace(gitOut(t, cwd, "rev-parse", "HEAD"))
	waitStatus(t, f, head, "grokwork/web", "success")
	waitStatus(t, f, head, "grokwork", "success")
	list := b.prChecks.Store().List(func(r checks.Run) bool { return r.Session == "" })
	if len(list) != 1 || list[0].Number != 0 || list[0].Branch != "main" || list[0].SHA != head {
		t.Fatalf("list=%+v", list)
	}
}

func TestShipChecksOfSeveralRepos(t *testing.T) {
	b, api, ui := twoRepoSession(t)
	setProject(t, b, func(pc *config.ProjectConfig) { pc.DirectToPrimary = new(true) })
	setGitIdentity(t)
	t.Setenv("TMPDIR", t.TempDir())
	a := commitFile(t, api.Cwd, "a.txt", "a")
	put(t, ui.Cwd, checks.Path, "version: 1\nchecks: {ok: {run: test ! -f bad}}\n")
	commitFile(t, ui.Cwd, "bad", "1")
	gitIn(t, ui.Cwd, "add", "-A")
	gitIn(t, ui.Cwd, "commit", "-qm", "checks")
	ship := func() bool {
		return b.shipSessionRepos(t.Context(), nil, false, "s1", "shop", Actor{}, grokrun.Result{}, false)
	}
	if ship() || gitRev(t, api.MainCwd, "refs/remotes/origin/main") == a {
		t.Fatal("api went out while a check of ui fails")
	}
	if e := entry(t, b, "s1"); !strings.Contains(e.ShipBlocked, "ok") {
		t.Fatalf("entry=%+v", e)
	}
	// One that cannot start leaves none of the others waiting.
	put(t, api.Cwd, checks.Path, "version: 1\nchecks: {fine: {run: 'true'}}\n")
	put(t, ui.Cwd, checks.Path, "version: 1\nchecks: {ok: {rnu: x}}\n")
	for _, r := range []sessionstore.SessionRepo{api, ui} {
		gitIn(t, r.Cwd, "add", "-A")
		gitIn(t, r.Cwd, "commit", "-qm", "more checks")
	}
	if ship() || !strings.Contains(entry(t, b, "s1").ShipBlocked, "rnu") {
		t.Fatalf("a broken file: %q", entry(t, b, "s1").ShipBlocked)
	}
	if left := b.prChecks.Store().List(func(r checks.Run) bool { return !r.Status.Ended() }); len(left) != 0 {
		t.Fatalf("still waiting: %+v", left)
	}
	a = gitRev(t, api.Cwd, "HEAD")
	put(t, ui.Cwd, checks.Path, "version: 1\nchecks: {ok: {run: test ! -f bad}}\n")
	gitIn(t, ui.Cwd, "add", "-A")
	gitIn(t, ui.Cwd, "rm", "-q", "-f", "bad")
	gitIn(t, ui.Cwd, "commit", "-qm", "fix")
	if !ship() || gitRev(t, api.MainCwd, "refs/remotes/origin/main") != a {
		t.Fatalf("not shipped: %q", entry(t, b, "s1").ShipBlocked)
	}
}
