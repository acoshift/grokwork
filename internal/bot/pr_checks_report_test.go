package bot

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/acoshift/grokwork/internal/checks"
	"github.com/acoshift/grokwork/internal/ghpr"
)

// fakeStatuses is GitHub's side: the newest state of each context, by commit.
type fakeStatuses struct {
	mu    sync.Mutex
	posts []string // "context state", in order
	now   map[string]string
	text  map[string]string
	fail  error
}

func (f *fakeStatuses) run(_ context.Context, _, _ string, args ...string) ([]byte, error) {
	i := slices.IndexFunc(args, func(a string) bool { return strings.Contains(a, "/statuses/") })
	if i < 0 {
		return nil, errors.New("not in this test")
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.fail != nil {
		return nil, f.fail
	}
	_, sha, _ := strings.Cut(args[i], "/statuses/")
	v := map[string]string{}
	for _, a := range args {
		if k, val, ok := strings.Cut(a, "="); ok {
			v[k] = val
		}
	}
	f.posts = append(f.posts, v["context"]+" "+v["state"])
	f.now[sha+" "+v["context"]], f.text[sha+" "+v["context"]] = v["state"], v["description"]
	return fmt.Appendf(nil, `{"state":%q}`, v["state"]), nil
}

func (f *fakeStatuses) get(sha, name string) (state, text string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.now[sha+" "+name], f.text[sha+" "+name]
}

func reportingBot(t *testing.T) (*Bot, *fakeStatuses, func(string, map[string]string) string, func(int, string, string)) {
	t.Helper()
	b, push, track := checksBot(t)
	f := &fakeStatuses{now: map[string]string{}, text: map[string]string{}}
	b.ghRunner = f.run
	b.cfg.WebPublicBaseURL = "https://work.example/"
	if err := b.cfg.SetProjectChecks("app", true, true); err != nil {
		t.Fatal(err)
	}
	return b, f, push, track
}

func waitStatus(t *testing.T, f *fakeStatuses, sha, name, want string) string {
	t.Helper()
	state, text := "", ""
	for range 1000 {
		if state, text = f.get(sha, name); state == want {
			return text
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("%s is %q (%s), want %q", name, state, text, want)
	return ""
}

func TestChecksAreReportedToGitHub(t *testing.T) {
	b, f, push, track := reportingBot(t)
	push("main", map[string]string{checks.Path: twoChecks})
	sha := push("feature", map[string]string{"api/x": "1"})
	track(1, "feature", sha)
	b.startPRChecks(time.Now())
	if text := waitStatus(t, f, sha, "grokwork", "success"); text != "1 passed, 1 not needed." {
		t.Errorf("sum: %s", text)
	}
	if state, text := f.get(sha, "grokwork/web"); state != "success" || !strings.Contains(text, "Not needed") {
		t.Errorf("a required check that is not needed would wait for ever: %s %s", state, text)
	}
	// The sum is never green before a check is.
	f.mu.Lock()
	if i, j := slices.Index(f.posts, "grokwork/api success"), slices.Index(f.posts, "grokwork success"); i < 0 || i > j {
		t.Errorf("posts=%q", f.posts)
	}
	n := len(f.posts)
	f.mu.Unlock()
	b.reportPRChecks(t.Context(), time.Now())
	if len(f.posts) != n {
		t.Errorf("told GitHub again: %q", f.posts[n:])
	}

	sha = push("feature", map[string]string{"web/y": "1", checks.Path: twoChecks + "  own: {run: echo 'the reason'; exit 3}\n"})
	track(1, "feature", sha)
	b.startPRChecks(time.Now())
	if text := waitStatus(t, f, sha, "grokwork", "failure"); !strings.Contains(text, "own, web") || !strings.Contains(text, "changes its own checks") {
		t.Errorf("sum: %s", text)
	}
	if _, text := f.get(sha, "grokwork/own"); text != "Failed with exit code 3" {
		t.Errorf("own: %s", text)
	}
	// An agent that has to fix it cannot read this log from GitHub.
	text, failed := b.serverChecksLog("O", "R", sha, 4000)
	prompt := buildFixCIPrompt(ghpr.Info{Number: 1}, "feature", failed, text)
	if !strings.Contains(prompt, "the reason") || !strings.Contains(prompt, "- grokwork/own") || !strings.Contains(prompt, "Do not change that file to make them pass") {
		t.Errorf("prompt:\n%s", prompt)
	}
}

func TestDeletingTheChecksFileIsNoWayAround(t *testing.T) {
	b, f, push, track := reportingBot(t)
	old := push("old", map[string]string{"a": "1"})
	track(2, "old", old)
	b.startPRChecks(time.Now())
	if r := checksOf(t, b, 2); r.Status != checks.Skipped {
		t.Fatalf("a repository without checks: %+v", r)
	}
	b.reportPRChecks(t.Context(), time.Now())
	if len(f.posts) != 0 {
		t.Fatalf("posts=%q", f.posts)
	}
	proj, _ := b.cfg.ProjectPath("app")
	runGit(t, proj, "checkout", "-q", "-b", "with", "main")
	push("main", map[string]string{checks.Path: twoChecks})
	b.prChecks.Tidy(time.Now().Add(100 * 24 * time.Hour)) // forget the first result
	b.startPRChecks(time.Now())
	// The branch does not need the file itself: that of the base branch counts.
	if text := waitStatus(t, f, old, "grokwork", "failure"); !strings.Contains(text, "api, web") {
		t.Errorf("text: %s", text)
	}
}

func TestReportTriesAgainAndStoppedIsNoFailure(t *testing.T) {
	b, f, push, track := reportingBot(t)
	sha := push("feature", map[string]string{checks.Path: "version: 1\nchecks: {slow: {run: sleep 60}}\n"})
	track(3, "feature", sha)
	f.fail = errors.New("HTTP 502 from /Users/me/x")
	b.startPRChecks(time.Now())
	pr := checks.PR{Project: "app", Owner: "o", Repo: "r", Number: 3}
	waitRun := func(what string, ok func(checks.Run) bool) checks.Run {
		t.Helper()
		for range 1000 {
			if r, _ := b.prChecks.Store().Latest(pr); ok(r) {
				return r
			}
			time.Sleep(10 * time.Millisecond)
		}
		t.Fatal("never: " + what)
		return checks.Run{}
	}
	r := waitRun("a failed report", func(r checks.Run) bool { return r.ReportError != "" })
	if strings.Contains(r.ReportError, "/Users/") {
		t.Errorf("error: %s", r.ReportError)
	}
	f.mu.Lock()
	f.fail = nil
	f.mu.Unlock()
	b.queueChecksReport() // as each poll does
	waitStatus(t, f, sha, "grokwork", "pending")
	waitRun("the error is gone", func(r checks.Run) bool { return r.ReportError == "" })
	if got := b.serverChecks(pr, sha); got != ServerChecksRunning {
		t.Errorf("state %q", got)
	}
	if err := b.prChecks.Cancel(r.ID); err != nil {
		t.Fatal(err)
	}
	waitRun("it stops", func(r checks.Run) bool { return r.Status == checks.Cancelled })
	for range 500 {
		if _, text := f.get(sha, "grokwork"); strings.Contains(text, "Stopped") {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	// Red would send an agent to fix it.
	if state, text := f.get(sha, "grokwork"); state != "pending" || !strings.Contains(text, "Stopped") {
		t.Errorf("stopped: %s %s", state, text)
	}
	if got := b.serverChecks(pr, sha); got != ServerChecksStopped {
		t.Errorf("state %q", got)
	}
	if r := (ShipPRRow{State: "OPEN", Checks: "✓ 3", MergeState: "CLEAN"}); !shipRowReady(r) {
		t.Fatal("the row must be ready without checks here")
	} else {
		for _, s := range []ServerChecks{ServerChecksMissing, ServerChecksRunning, ServerChecksFailed, ServerChecksStopped} {
			if r.ServerChecks = s; shipRowReady(r) {
				t.Errorf("%s counts as ready, because GitHub did not know yet", s)
			}
		}
	}
}

// What GitHub said can be from before the checks here had started.
func TestMergeWaitsForChecksOnThisServer(t *testing.T) {
	b, f, push, _ := reportingBot(t)
	b.mergeJobTick = 20 * time.Millisecond
	sha := push("feature", map[string]string{checks.Path: "version: 1\nchecks: {a: {run: sleep 1}}\n"})
	var mu sync.Mutex
	var mergedWith checks.Status
	run := func(ctx context.Context, dir, name string, args ...string) ([]byte, error) {
		joined := strings.Join(args, " ")
		switch {
		case strings.Contains(joined, "/statuses/"):
			return f.run(ctx, dir, name, args...)
		case strings.Contains(joined, "/merge"):
			mu.Lock()
			defer mu.Unlock()
			r, _ := b.prChecks.Store().Latest(checks.PR{Project: "app", Owner: "o", Repo: "r", Number: 4})
			mergedWith = r.Status
			return []byte(`{"merged":true,"sha":"x"}`), nil
		case slices.Contains(args, "checks"):
			return []byte(`[{"name":"ci","state":"SUCCESS","bucket":"pass"}]`), nil
		}
		return fmt.Appendf(nil, `{"number":4,"title":"t","state":"OPEN","headRefOid":%q,"headRefName":"feature","baseRefName":"main"}`, sha), nil
	}
	b.ghRunner = run
	proj, _ := b.cfg.ProjectPath("app")
	if _, err := b.StartMerge(StartMergeOpts{Project: "app", Owner: "o", Repo: "r", Number: 4, CWD: proj, Actor: Actor{ID: "u1"}, Runner: run}); err != nil {
		t.Fatal(err)
	}
	for range 1500 {
		mu.Lock()
		got := mergedWith
		mu.Unlock()
		if got != "" {
			if got != checks.Passed {
				t.Fatalf("merged while the checks were %q", got)
			}
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	job, _ := b.MergeJobFor("o", "r", 4)
	t.Fatalf("never merged: %+v", job)
}
