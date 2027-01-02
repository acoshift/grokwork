package bot

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/acoshift/grokwork/internal/config"
	"github.com/acoshift/grokwork/internal/deploy"
	"github.com/acoshift/grokwork/internal/gitworktree"
	"github.com/acoshift/grokwork/internal/history"
	"github.com/acoshift/grokwork/internal/inbox"
	"github.com/acoshift/grokwork/internal/nextstep"
	"github.com/acoshift/grokwork/internal/sessionstore"
)

// stepFixture is a bot whose steps run in a fake of the web server.
type stepFixture struct {
	*Bot
	chat string

	mu      sync.Mutex
	refuse  error
	run     func(args map[string]any) (map[string]any, error)
	calls   []map[string]any
	deploys map[string]deploy.Status
	prs     map[int]string // number: state and head of GitHub's answer
}

func (f *stepFixture) CheckNextStep(nextstep.Step) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.refuse
}

func (f *stepFixture) RunNextStep(_ context.Context, chatID string, s nextstep.Step, args map[string]any) (map[string]any, error) {
	if x, _ := f.nextSteps.Get(s.ID); x.State != nextstep.Started || chatID != f.chat {
		return nil, fmt.Errorf("called before it was written down: %s", x.State)
	}
	f.mu.Lock()
	f.calls = append(f.calls, args)
	n, run := len(f.calls), f.run
	f.mu.Unlock()
	if run != nil {
		return run(args)
	}
	return map[string]any{"sessionId": cmp.Or(fmt.Sprint(args["sessionId"]), ""), "n": n}, nil
}

func (f *stepFixture) DeployRun(id string) (deploy.Run, bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	st, ok := f.deploys[id]
	return deploy.Run{ID: id, Service: "api", Env: "staging", Status: st}, ok, nil
}

func newStepFixture(t *testing.T) *stepFixture {
	t.Helper()
	b, _, chat := reportBot(t)
	b.cfg.Model = pricedModel
	f := &stepFixture{Bot: b, chat: chat, deploys: map[string]deploy.Status{}, prs: map[int]string{}}
	n := 0
	f.run = func(args map[string]any) (map[string]any, error) {
		id, _ := args["sessionId"].(string)
		if id == "" && args["prompt"] != nil {
			n++
			id = fmt.Sprintf("new-%d", n)
			f.session(t, id, fmt.Sprint(args["title"]))
		}
		return map[string]any{"sessionId": id}, nil
	}
	b.nextStepHost = f
	b.ghRunner = func(_ context.Context, _, _ string, args ...string) ([]byte, error) {
		f.mu.Lock()
		defer f.mu.Unlock()
		for num, answer := range f.prs {
			if slices.Contains(args, fmt.Sprintf("https://github.com/acme/app/pull/%d", num)) {
				state, sha, _ := strings.Cut(answer, " ")
				return fmt.Appendf(nil, `{"number":%d,"url":"https://github.com/acme/app/pull/%d","title":"Login fix","state":%q,"headRefOid":%q,"headRefName":"fix"}`, num, num, state, sha), nil
			}
		}
		return nil, errors.New("gh is down")
	}
	return f
}

// session stores a session that is idle after one good run.
func (f *stepFixture) session(t *testing.T, id, goal string, prs ...sessionstore.TrackedPR) {
	t.Helper()
	e := sessionstore.Entry{Project: "app", Goal: goal, OwnerID: alice.ID}
	for _, pr := range prs {
		e.UpsertPR(pr)
	}
	if err := f.sessions.Set(id, e); err != nil {
		t.Fatal(err)
	}
	f.turn(t, id, "done")
}

func (f *stepFixture) turn(t *testing.T, id, status string) {
	t.Helper()
	if err := f.history.Append(id, history.Turn{Prompt: "p", Status: status, Project: "app"}); err != nil {
		t.Fatal(err)
	}
}

func ownPR(id string, n int, state string) sessionstore.TrackedPR {
	return sessionstore.TrackedPR{
		Owner: "acme", Repo: "app", Number: n, State: state, URL: fmt.Sprintf("https://github.com/acme/app/pull/%d", n),
		HeadRef: gitworktree.BranchNameForUnit(id), HeadSHA: "abc",
	}
}

func (f *stepFixture) setPR(t *testing.T, id string, n int, state string) {
	t.Helper()
	if _, _, err := f.sessions.Patch(id, func(e *sessionstore.Entry) { e.UpsertPR(ownPR(id, n, state)) }); err != nil {
		t.Fatal(err)
	}
}

func (f *stepFixture) add(t *testing.T, after nextstep.After, do nextstep.Do) nextstep.Step {
	t.Helper()
	s, err := f.AddNextStep(nextstep.Step{Project: "app", OwnerID: alice.ID, After: after, Do: do})
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func (f *stepFixture) check() {
	f.checkNextSteps(time.Now())
	settle(f.Bot)
}

func (f *stepFixture) want(t *testing.T, id string, want nextstep.State) nextstep.Step {
	t.Helper()
	s, ok := f.nextSteps.Get(id)
	if !ok || s.State != want {
		t.Fatalf("step is %q (%s), want %q", s.State, s.Why, want)
	}
	return s
}

func (f *stepFixture) notices(t *testing.T) []inbox.Item {
	t.Helper()
	items, err := f.Inbox().List(alice.ID)
	if err != nil {
		t.Fatal(err)
	}
	return slices.DeleteFunc(items, func(i inbox.Item) bool { return i.Kind != inbox.KindNextStep })
}

var start = nextstep.Do{Tool: nextstep.StartSession, Prompt: "Build the page", Title: "Logout page"}

func TestChainRunsFromMergeToMerge(t *testing.T) {
	f := newStepFixture(t)
	f.session(t, "w_login", "Login fix", ownPR("w_login", 1, "OPEN"))
	a := f.add(t, nextstep.After{Session: "w_login", Until: nextstep.UntilMerged}, start)
	b := f.add(t, nextstep.After{Step: a.ID, Until: nextstep.UntilMerged}, nextstep.Do{Tool: nextstep.StartSession, Prompt: "Settings", Title: "Settings page"})
	c := f.add(t, nextstep.After{Step: b.ID, Until: nextstep.UntilMerged}, nextstep.Do{Tool: nextstep.Deploy, Services: []string{"api"}, Env: "staging"})

	f.check()
	if len(f.calls) != 0 {
		t.Fatalf("ran before the merge: %v", f.calls)
	}
	f.setPR(t, "w_login", 1, "MERGED")
	f.check()
	got := f.want(t, a.ID, nextstep.Ran)
	if got.Result.Session != "new-1" || f.calls[0]["prompt"] != "Build the page" || f.calls[0]["title"] != "Logout page" {
		t.Fatalf("%+v %v", got, f.calls)
	}
	f.want(t, b.ID, nextstep.Waiting)

	f.setPR(t, "new-1", 2, "OPEN")
	f.check()
	f.want(t, b.ID, nextstep.Waiting)
	f.setPR(t, "new-1", 2, "MERGED")
	f.check()
	f.want(t, b.ID, nextstep.Ran)
	f.want(t, c.ID, nextstep.Waiting)
	f.setPR(t, "new-2", 3, "MERGED")
	f.run = func(map[string]any) (map[string]any, error) {
		return map[string]any{"runs": []map[string]any{{"id": "d_1"}}}, nil
	}
	f.check()
	if got := f.want(t, c.ID, nextstep.Ran); !slices.Equal(got.Result.Deploys, []string{"d_1"}) {
		t.Fatalf("%+v", got)
	}
	if len(f.calls) != 3 || len(f.notices(t)) != 0 {
		t.Fatalf("calls=%v notices=%v", f.calls, f.notices(t))
	}
	var lines []string
	for _, n := range chatNotices(t, f.Bot, f.chat) {
		if strings.Contains(n, "Next step started") {
			lines = append(lines, n)
		}
	}
	if len(lines) != 3 || !strings.Contains(lines[0], "/sessions/new-1") || !strings.Contains(lines[2], "/deploys/d_1") {
		t.Fatalf("lines=%q", lines)
	}
}

func TestTwoEventsRunAStepOnce(t *testing.T) {
	f := newStepFixture(t)
	f.session(t, "w_1", "Login fix", ownPR("w_1", 1, "OPEN"))
	a := f.add(t, nextstep.After{Session: "w_1", Until: nextstep.UntilMerged}, start)
	f.setPR(t, "w_1", 1, "MERGED")
	inner := f.run
	f.run = func(args map[string]any) (map[string]any, error) {
		time.Sleep(20 * time.Millisecond)
		return inner(args)
	}
	var wg sync.WaitGroup
	for range 10 {
		wg.Go(func() { f.checkNextSteps(time.Now()) })
		wg.Go(func() { _ = f.StartNextStep("app", alice.ID, a.ID, "") })
	}
	wg.Wait()
	f.check()
	f.want(t, a.ID, nextstep.Ran)
	if len(f.calls) != 1 {
		t.Fatalf("ran %d times", len(f.calls))
	}
}

func TestImpossibleConditionCancelsTheChainWithOneNotice(t *testing.T) {
	f := newStepFixture(t)
	f.session(t, "w_1", "Login fix", ownPR("w_1", 1, "OPEN"))
	a := f.add(t, nextstep.After{Session: "w_1", Until: nextstep.UntilMerged}, start)
	b := f.add(t, nextstep.After{Step: a.ID, Until: nextstep.UntilMerged}, nextstep.Do{Tool: nextstep.StartSession, Prompt: "x", Title: "Settings page"})
	c := f.add(t, nextstep.After{Step: b.ID, Until: nextstep.UntilMerged}, nextstep.Do{Tool: nextstep.Deploy, Services: []string{"api"}, Env: "staging"})
	f.setPR(t, "w_1", 1, "CLOSED")
	f.check()
	f.check()
	for _, id := range []string{a.ID, b.ID, c.ID} {
		f.want(t, id, nextstep.Cancelled)
	}
	items := f.notices(t)
	if len(items) != 1 || !strings.Contains(items[0].Subject, "Logout page") || !strings.Contains(items[0].Body, "Settings page") ||
		!strings.Contains(items[0].Body, "Deploy api to staging") || !strings.Contains(items[0].Body, "closed without a merge") {
		t.Fatalf("items=%+v", items)
	}
	if n := slices.DeleteFunc(chatNotices(t, f.Bot, f.chat), func(s string) bool { return !strings.Contains(s, "Next step cancelled") }); len(n) != 1 {
		t.Fatalf("lines=%q", n)
	}
	if got := f.ListNextSteps("app", alice.ID); len(got) != 3 || got[0].Why == "" || got[0].Waits != "" {
		t.Fatalf("list=%+v", got)
	}
}

func TestCrashBetweenStartedAndTheAct(t *testing.T) {
	f := newStepFixture(t)
	f.session(t, "w_1", "Login fix", ownPR("w_1", 1, "OPEN"))
	a := f.add(t, nextstep.After{Session: "w_1", Until: nextstep.UntilMerged}, start)
	b := f.add(t, nextstep.After{Step: a.ID, Until: nextstep.UntilMerged}, start)
	if _, err := f.nextSteps.Update(a.ID, []nextstep.State{nextstep.Waiting}, func(s *nextstep.Step) { s.State = nextstep.Started }); err != nil {
		t.Fatal(err)
	}
	f.setPR(t, "w_1", 1, "MERGED")
	// The next process reads the same file.
	store, err := nextstep.New(f.cfg.DataDir)
	if err != nil {
		t.Fatal(err)
	}
	f.nextSteps = store
	f.check()
	f.want(t, a.ID, nextstep.CutOff)
	f.want(t, b.ID, nextstep.Cancelled)
	if len(f.calls) != 0 || len(f.notices(t)) != 1 {
		t.Fatalf("calls=%v notices=%v", f.calls, f.notices(t))
	}
}

// What ended while grokwork was down is read from the records, and nothing is looked at
// before the runs of the last process are recovered.
func TestStepsAfterARestart(t *testing.T) {
	f := newStepFixture(t)
	f.session(t, "w_1", "Login fix", ownPR("w_1", 1, "OPEN"))
	f.deploys["d_1"] = deploy.StatusRunning
	a := f.add(t, nextstep.After{Session: "w_1", Until: nextstep.UntilMerged}, start)
	b := f.add(t, nextstep.After{Deploys: []string{"d_1"}}, start)
	f.setPR(t, "w_1", 1, "MERGED")
	f.deploys["d_1"] = deploy.StatusSucceeded
	store, err := nextstep.New(f.cfg.DataDir)
	if err != nil {
		t.Fatal(err)
	}
	f.nextSteps = store
	f.EnableReadyGate()
	f.check()
	f.want(t, a.ID, nextstep.Waiting)
	f.SetReady(true)
	f.check()
	f.check() // one session starts at a time
	f.want(t, a.ID, nextstep.Ran)
	f.want(t, b.ID, nextstep.Ran)
}

func TestShutdownBeforeAnythingHappenedWaits(t *testing.T) {
	for _, err := range []error{ErrShuttingDown, ErrQueueFull, fmt.Errorf("x: %w", ErrNextStepLater), deploy.ErrQueueFull} {
		f := newStepFixture(t)
		f.deploys["d_1"] = deploy.StatusRunning
		a := f.add(t, nextstep.After{Deploys: []string{"d_1"}}, start)
		f.deploys["d_1"] = deploy.StatusSucceeded
		inner := f.run
		f.run = func(map[string]any) (map[string]any, error) { return nil, err }
		f.check()
		if s := f.want(t, a.ID, nextstep.Waiting); s.Why == "" || !s.RanAt.IsZero() {
			t.Fatalf("%+v", s)
		}
		f.run = inner
		f.check()
		f.want(t, a.ID, nextstep.Ran)
		if len(f.notices(t)) != 0 {
			t.Fatal("told of something that passed")
		}
	}
}

func TestFailedStepCancelsWhatWaitsForIt(t *testing.T) {
	f := newStepFixture(t)
	f.deploys["d_1"] = deploy.StatusRunning
	a := f.add(t, nextstep.After{Deploys: []string{"d_1"}}, start)
	b := f.add(t, nextstep.After{Step: a.ID, Until: nextstep.UntilFinished}, start)
	f.deploys["d_1"] = deploy.StatusSucceeded
	f.run = func(map[string]any) (map[string]any, error) { return nil, errors.New("no model") }
	f.check()
	if s := f.want(t, a.ID, nextstep.Failed); s.Why != "No model." {
		t.Fatalf("why=%q", s.Why)
	}
	f.want(t, b.ID, nextstep.Cancelled)
	if len(f.notices(t)) != 1 {
		t.Fatalf("notices=%v", f.notices(t))
	}
}

func TestLostAccessCancels(t *testing.T) {
	f := newStepFixture(t)
	f.deploys["d_1"] = deploy.StatusRunning
	a := f.add(t, nextstep.After{Deploys: []string{"d_1"}}, start)
	f.deploys["d_1"] = deploy.StatusSucceeded
	f.refuse = errors.New("you have no access to this project")
	if err := f.StartNextStep("app", alice.ID, a.ID, ""); err == nil {
		t.Fatal("started by hand")
	}
	f.want(t, a.ID, nextstep.Waiting)
	f.check()
	f.want(t, a.ID, nextstep.Cancelled)
	if len(f.calls) != 0 || len(f.notices(t)) != 1 {
		t.Fatalf("calls=%v notices=%v", f.calls, f.notices(t))
	}
}

func TestInactiveProjectAndSpendingLimitCancel(t *testing.T) {
	for name, set := range map[string]func(f *stepFixture){
		"inactive": func(f *stepFixture) {
			pc := f.cfg.Projects["app"]
			pc.Disabled = true
			f.cfg.Projects["app"] = pc
		},
		"limit": func(f *stepFixture) {
			setLimit(t, f.Bot, 1, config.SpendLimitStop)
			spendTurn(t, f.Bot, pricedModel, 5)
		},
	} {
		t.Run(name, func(t *testing.T) {
			f := newStepFixture(t)
			f.deploys["d_1"] = deploy.StatusRunning
			a := f.add(t, nextstep.After{Deploys: []string{"d_1"}}, start)
			f.deploys["d_1"] = deploy.StatusSucceeded
			set(f)
			f.check()
			f.want(t, a.ID, nextstep.Cancelled)
			if len(f.calls) != 0 || len(f.notices(t)) != 1 {
				t.Fatalf("calls=%v notices=%v", f.calls, f.notices(t))
			}
		})
	}
}

func TestFullCapWaits(t *testing.T) {
	f := newStepFixture(t)
	f.deploys["d_1"] = deploy.StatusRunning
	a := f.add(t, nextstep.After{Deploys: []string{"d_1"}}, start)
	f.deploys["d_1"] = deploy.StatusSucceeded
	f.cfg.MaxConcurrentRuns = new(1)
	f.stateFor("other").job = &runJob{}
	now := time.Now()
	f.checkNextSteps(now)
	f.drainWG.Wait()
	if s := f.want(t, a.ID, nextstep.Waiting); !strings.Contains(s.Why, "limit") {
		t.Fatalf("why=%q", s.Why)
	}
	if err := f.StartNextStep("app", alice.ID, a.ID, ""); err == nil {
		t.Fatal("a start by hand went over the limit")
	}
	f.stateFor("other").job = nil
	f.check()
	f.want(t, a.ID, nextstep.Ran)
}

func TestNamedPullRequestWithANewHeadIsHeld(t *testing.T) {
	f := newStepFixture(t)
	f.prs[7] = "OPEN aaa"
	f.deploys["d_1"] = deploy.StatusRunning
	a := f.add(t, nextstep.After{Deploys: []string{"d_1"}}, nextstep.Do{Tool: nextstep.Merge, PR: &nextstep.PR{Owner: "acme", Repo: "app", Number: 7}})
	if a.Do.PR.SHA != "aaa" {
		t.Fatalf("head=%q", a.Do.PR.SHA)
	}
	f.prs[7] = "OPEN bbb"
	f.deploys["d_1"] = deploy.StatusSucceeded
	f.check()
	f.check()
	if s := f.want(t, a.ID, nextstep.Held); s.SeenSHA != "bbb" || len(f.calls) != 0 || len(f.notices(t)) != 1 {
		t.Fatalf("%+v calls=%v notices=%v", s, f.calls, f.notices(t))
	}
	// Without the commit, or with an older one, nothing is merged.
	for _, sha := range []string{"", "aaa"} {
		if err := f.StartNextStep("app", alice.ID, a.ID, sha); err == nil {
			t.Fatalf("merged with %q", sha)
		}
	}
	// It moved again after the page was read.
	f.prs[7] = "OPEN ccc"
	if err := f.StartNextStep("app", alice.ID, a.ID, "bbb"); err == nil {
		t.Fatal("merged a commit that nobody saw")
	}
	if s := f.want(t, a.ID, nextstep.Held); s.SeenSHA != "ccc" || len(f.calls) != 0 {
		t.Fatalf("%+v", s)
	}
	if err := f.StartNextStep("app", alice.ID, a.ID, "ccc"); err != nil {
		t.Fatal(err)
	}
	f.want(t, a.ID, nextstep.Ran)
	if len(f.calls) != 1 || f.calls[0]["number"] != 7 {
		t.Fatalf("calls=%v", f.calls)
	}
}

func TestHeldStepEndsWithItsPullRequest(t *testing.T) {
	for state, want := range map[string]nextstep.State{"MERGED": nextstep.Ran, "CLOSED": nextstep.Cancelled} {
		f := newStepFixture(t)
		f.session(t, "w_1", "x", ownPR("w_1", 7, "OPEN"))
		f.prs[7] = "OPEN aaa"
		f.deploys["d_1"] = deploy.StatusRunning
		a := f.add(t, nextstep.After{Deploys: []string{"d_1"}}, nextstep.Do{Tool: nextstep.Merge, PR: &nextstep.PR{Owner: "acme", Repo: "app", Number: 7}})
		f.prs[7] = "OPEN bbb"
		f.deploys["d_1"] = deploy.StatusSucceeded
		f.check()
		f.want(t, a.ID, nextstep.Held)
		f.setPR(t, "w_1", 7, state)
		f.check()
		f.want(t, a.ID, want)
	}
}

func TestOnlyOwnPullRequestsAreMerged(t *testing.T) {
	f := newStepFixture(t)
	named := ownPR("w_1", 2, "OPEN")
	named.HeadRef = "somebody/else"
	other := ownPR("w_other", 3, "OPEN")
	f.session(t, "w_1", "Login fix", ownPR("w_1", 1, "OPEN"), named, other)
	f.deploys["d_1"] = deploy.StatusRunning
	a := f.add(t, nextstep.After{Deploys: []string{"d_1"}}, nextstep.Do{Tool: nextstep.Merge, Session: "w_1"})
	b := f.add(t, nextstep.After{Step: a.ID}, start)
	f.deploys["d_1"] = deploy.StatusSucceeded
	f.check()
	if s := f.want(t, a.ID, nextstep.Ran); len(f.calls) != 1 || f.calls[0]["number"] != 1 || len(s.Result.PRs) != 1 {
		t.Fatalf("calls=%v %+v", f.calls, s.Result)
	}
	// The step after it waits for that merge.
	f.check()
	f.want(t, b.ID, nextstep.Waiting)
	f.mergeJobsMu.Lock()
	f.mergeJobs = map[string]*mergeJobRuntime{mergeRequestKey("acme", "app", 1): {job: MergeJob{Owner: "acme", Repo: "app", Number: 1, Status: MergeJobFailed}}}
	f.mergeJobsMu.Unlock()
	f.check()
	f.want(t, b.ID, nextstep.Cancelled)

	f = newStepFixture(t)
	f.session(t, "w_1", "Login fix", named)
	f.deploys["d_1"] = deploy.StatusRunning
	a = f.add(t, nextstep.After{Deploys: []string{"d_1"}}, nextstep.Do{Tool: nextstep.Merge, Session: "w_1"})
	f.deploys["d_1"] = deploy.StatusSucceeded
	f.check()
	f.want(t, a.ID, nextstep.Cancelled)
	if len(f.calls) != 0 {
		t.Fatalf("calls=%v", f.calls)
	}
}

func TestSeveralServicesAllHaveToSucceed(t *testing.T) {
	f := newStepFixture(t)
	f.deploys["d_1"], f.deploys["d_2"] = deploy.StatusRunning, deploy.StatusRunning
	a := f.add(t, nextstep.After{Deploys: []string{"d_1", "d_2"}}, start)
	f.deploys["d_1"] = deploy.StatusSucceeded
	f.check()
	f.want(t, a.ID, nextstep.Waiting)
	f.deploys["d_2"] = deploy.StatusFailed
	f.check()
	if s := f.want(t, a.ID, nextstep.Cancelled); !strings.Contains(s.Why, "did not succeed") {
		t.Fatalf("why=%q", s.Why)
	}
}

func TestSessionVerdicts(t *testing.T) {
	merged, finished := nextstep.UntilMerged, nextstep.UntilFinished
	direct := func(e *sessionstore.Entry) {
		e.ShipMode, e.ShippedAt = sessionstore.ShipModeDirect, "2027-01-02T10:00:00Z"
	}
	for _, tc := range []struct {
		name   string
		until  string
		status string
		prs    []string
		edit   func(*sessionstore.Entry)
		past   nextstep.Past
		want   verdict
		told   bool
	}{
		{name: "merged", until: merged, status: "done", prs: []string{"MERGED"}, want: reached},
		{name: "one still open", until: merged, status: "done", prs: []string{"MERGED", "OPEN"}},
		{name: "one closed", until: merged, status: "done", prs: []string{"MERGED", "CLOSED"}, want: impossible},
		{name: "an older one does not count", until: merged, status: "done", prs: []string{"MERGED"}, past: nextstep.Past{PRs: []string{"https://github.com/acme/app/pull/1"}}, told: true},
		{name: "merged although the last run failed", until: merged, status: "error", prs: []string{"MERGED"}, want: reached},
		{name: "shipped to main", until: merged, status: "done", edit: direct, want: reached},
		{name: "shipped before", until: merged, status: "done", edit: direct, past: nextstep.Past{ShippedAt: "2027-01-02T10:00:00Z"}, told: true},
		{name: "ship held back", until: merged, status: "done", edit: func(e *sessionstore.Entry) { direct(e); e.ShipBlocked = "checks failed" }, told: true},
		{name: "nothing to merge", until: merged, status: "done", told: true},
		{name: "abandoned", until: merged, status: "done", edit: func(e *sessionstore.Entry) { e.Label = sessionstore.LabelAbandoned }, want: impossible},
		{name: "finished", until: finished, status: "done", want: reached},
		{name: "failed", until: finished, status: "error", want: impossible},
		{name: "stopped", until: finished, status: "cancelled", want: impossible},
		{name: "no new run", until: finished, status: "done", past: nextstep.Past{Turns: 1}, want: impossible},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newStepFixture(t)
			e := sessionstore.Entry{Project: "app", Goal: "x"}
			for i, state := range tc.prs {
				e.UpsertPR(ownPR("w_1", i+1, state))
			}
			if tc.edit != nil {
				tc.edit(&e)
			}
			if err := f.sessions.Set("w_1", e); err != nil {
				t.Fatal(err)
			}
			f.turn(t, "w_1", tc.status)
			if got, why := f.sessionVerdict("w_1", tc.until, tc.past); got != tc.want || (why != "") != (tc.told || tc.want == impossible) {
				t.Fatalf("verdict=%d why=%q", got, why)
			}
			f.stateFor("w_1").job = &runJob{}
			if got, _ := f.sessionVerdict("w_1", tc.until, tc.past); got != notYet {
				t.Fatalf("verdict=%d while it runs", got)
			}
			f.stateFor("w_1").job = nil
		})
	}
	f := newStepFixture(t)
	if got, _ := f.sessionVerdict("gone", merged, nextstep.Past{}); got != impossible {
		t.Fatalf("a session that is gone: %d", got)
	}
}

// A session that ends without a pull request would leave the step waiting for a month.
func TestPersonIsToldOnceWhenNothingWillBeMerged(t *testing.T) {
	f := newStepFixture(t)
	f.session(t, "w_1", "Login fix", ownPR("w_1", 1, "OPEN"))
	a := f.add(t, nextstep.After{Session: "w_1", Until: nextstep.UntilMerged}, start)
	if _, _, err := f.sessions.Patch("w_1", func(e *sessionstore.Entry) { e.PRs, e.PRURL, e.PRNumber = nil, "", 0 }); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	f.checkNextSteps(now)
	if n := len(f.notices(t)); n != 0 {
		t.Fatalf("told at once: %d", n)
	}
	for i := range 3 {
		f.checkNextSteps(now.Add(time.Duration(i+3) * time.Minute))
	}
	if s := f.want(t, a.ID, nextstep.Waiting); len(f.notices(t)) != 1 || !strings.Contains(s.Why, "without anything to merge") {
		t.Fatalf("%+v notices=%v", s, f.notices(t))
	}
	f.setPR(t, "w_1", 1, "OPEN")
	f.check()
	if s := f.want(t, a.ID, nextstep.Waiting); s.Why != "" {
		t.Fatalf("why=%q", s.Why)
	}
	f.checkNextSteps(now.Add(31 * 24 * time.Hour))
	f.want(t, a.ID, nextstep.Cancelled)
}

func TestAddRefusesWhatCannotOrNeedNotWait(t *testing.T) {
	f := newStepFixture(t)
	f.session(t, "w_merged", "a", ownPR("w_merged", 1, "MERGED"))
	f.session(t, "w_done", "b")
	f.session(t, "w_open", "c", ownPR("w_open", 2, "OPEN"))
	f.prs[1], f.prs[2], f.prs[3] = "MERGED a", "OPEN b", "CLOSED c"
	f.deploys["d_ok"], f.deploys["d_bad"] = deploy.StatusSucceeded, deploy.StatusFailed
	investigate := f.add(t, nextstep.After{Session: "w_open", Until: nextstep.UntilMerged}, nextstep.Do{Tool: nextstep.StartSession, Prompt: "x", Mode: "investigate"})
	pr := func(n int) *nextstep.PR { return &nextstep.PR{Owner: "acme", Repo: "app", Number: n} }
	for name, tc := range map[string]struct {
		after nextstep.After
		do    nextstep.Do
		want  string
	}{
		"session merged":        {nextstep.After{Session: "w_merged", Until: nextstep.UntilMerged}, start, "happened already"},
		"session finished":      {nextstep.After{Session: "w_done", Until: nextstep.UntilFinished}, start, "happened already"},
		"nothing to merge":      {nextstep.After{Session: "w_done", Until: nextstep.UntilMerged}, start, "not happen by itself"},
		"pull request merged":   {nextstep.After{PR: pr(1)}, start, "happened already"},
		"pull request closed":   {nextstep.After{PR: pr(3)}, start, "closed"},
		"deploy done":           {nextstep.After{Deploys: []string{"d_ok"}}, start, "happened already"},
		"deploy failed":         {nextstep.After{Deploys: []string{"d_bad"}}, start, "cannot happen"},
		"merge of an old one":   {nextstep.After{PR: pr(2)}, nextstep.Do{Tool: nextstep.Merge, PR: pr(3)}, "not open"},
		"nothing from a search": {nextstep.After{Step: investigate.ID, Until: nextstep.UntilMerged}, start, "investigate"},
		"unknown mode":          {nextstep.After{PR: pr(2)}, nextstep.Do{Tool: nextstep.StartSession, Prompt: "x", Mode: "dance"}, "mode"},
		"unknown model":         {nextstep.After{PR: pr(2)}, nextstep.Do{Tool: nextstep.StartSession, Prompt: "x", Model: "no-such-model"}, "no-such-model"},
	} {
		_, err := f.AddNextStep(nextstep.Step{Project: "app", OwnerID: alice.ID, After: tc.after, Do: tc.do})
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if n := len(f.nextSteps.All()); n != 1 {
		t.Fatalf("%d steps", n)
	}
}

// A pull request that nobody follows here would never be seen to merge.
func TestNamedPullRequestIsFollowed(t *testing.T) {
	f := newStepFixture(t)
	f.prs[9] = "OPEN aaa"
	a := f.add(t, nextstep.After{PR: &nextstep.PR{Owner: "acme", Repo: "app", Number: 9}}, start)
	if _, ok := f.trackedMergePR("app", "acme", "app", 9); !ok {
		t.Fatal("not tracked")
	}
	if v := f.ViewNextStep(a); v.Waits != `Waits for the merge of #9 "Login fix"` || v.What != `Start "Logout page"` {
		t.Fatalf("%+v", v)
	}
	f.NotePREnded("acme", "app", 9, "MERGED")
	settle(f.Bot)
	f.check()
	f.want(t, a.ID, nextstep.Ran)
}

func TestNewSessionGetsTheMergedCode(t *testing.T) {
	f := newStepFixture(t)
	repo := t.TempDir()
	gitIn(t, repo, "init", "-q")
	gitIn(t, repo, "remote", "add", "origin", "https://github.com/acme/app")
	pc := f.cfg.Projects["app"]
	pc.Path = repo
	f.cfg.Projects["app"] = pc
	old := runRepoFetch
	t.Cleanup(func() { runRepoFetch = old })
	var fetched []string
	fail := true
	runRepoFetch = func(_ context.Context, dir string, _ gitworktree.FetchOpts) (bool, error) {
		if len(f.calls) > 0 {
			t.Error("fetched after the start")
		}
		fetched = append(fetched, dir)
		if fail {
			return false, errors.New("no network")
		}
		return true, nil
	}
	f.deploys["d_1"] = deploy.StatusRunning
	a := f.add(t, nextstep.After{Deploys: []string{"d_1"}}, start)
	f.deploys["d_1"] = deploy.StatusSucceeded
	f.check()
	if s := f.want(t, a.ID, nextstep.Waiting); s.Why == "" || len(f.calls) != 0 {
		t.Fatalf("%+v", s)
	}
	fail = false
	f.check()
	f.want(t, a.ID, nextstep.Ran)
	if !slices.Equal(fetched, []string{repo, repo}) {
		t.Fatalf("fetched=%v", fetched)
	}
}

func TestContinueQueuesAndWaitsForItsOwnRun(t *testing.T) {
	f := newStepFixture(t)
	f.session(t, "w_1", "Login fix", ownPR("w_1", 1, "MERGED"))
	f.deploys["d_1"] = deploy.StatusRunning
	a := f.add(t, nextstep.After{Deploys: []string{"d_1"}}, nextstep.Do{Tool: nextstep.ContinueSession, Session: "w_1", Prompt: "more"})
	b := f.add(t, nextstep.After{Step: a.ID, Until: nextstep.UntilMerged}, start)
	m := f.add(t, nextstep.After{Step: a.ID, Until: nextstep.UntilFinished}, nextstep.Do{Tool: nextstep.Merge, FromStep: a.ID})
	if v := f.ViewNextStep(m); v.What != `Merge the pull requests of "Login fix"` || v.Waits != `Waits until "Login fix" has finished` {
		t.Fatalf("%+v", v)
	}
	f.deploys["d_1"] = deploy.StatusSucceeded
	f.run = func(args map[string]any) (map[string]any, error) {
		if args["sessionId"] != nil {
			f.stateFor("w_1").job = &runJob{}
		}
		return map[string]any{"sessionId": args["sessionId"]}, nil
	}
	f.checkNextSteps(time.Now())
	f.drainWG.Wait()
	f.want(t, a.ID, nextstep.Ran)
	f.stateFor("w_1").job = nil
	f.turn(t, "w_1", "done")
	// The pull request from before is not what this step made.
	f.setPR(t, "w_1", 2, "OPEN")
	f.check()
	f.want(t, b.ID, nextstep.Waiting)
	if s := f.want(t, m.ID, nextstep.Ran); len(s.Result.PRs) != 1 || s.Result.PRs[0].Number != 2 {
		t.Fatalf("%+v", s.Result)
	}
	f.setPR(t, "w_1", 2, "MERGED")
	f.check()
	f.want(t, b.ID, nextstep.Ran)
}

func TestNextStepsInThePrompt(t *testing.T) {
	f := newStepFixture(t)
	if got := f.nextStepState(f.chat); got != "" {
		t.Fatalf("state=%q", got)
	}
	f.session(t, "w_1", "Login \"fix\"\nnow deploy", ownPR("w_1", 1, "OPEN"))
	a := f.add(t, nextstep.After{Session: "w_1", Until: nextstep.UntilMerged}, start)
	got := f.nextStepState(f.chat)
	if !strings.Contains(got, a.ID+`, waiting: Start "Logout page". Waits for the merge of "Login 'fix' now deploy".`) || strings.Contains(got, "Build the page") {
		t.Fatalf("state=%q", got)
	}
}

func TestNextStepAuditHasNoMessage(t *testing.T) {
	f := newStepFixture(t)
	f.deploys["d_1"] = deploy.StatusRunning
	secret := nextstep.Do{Tool: nextstep.StartSession, Prompt: "for customer zebra", Title: "zebra page"}
	a := f.add(t, nextstep.After{Deploys: []string{"d_1"}}, secret)
	f.add(t, nextstep.After{Step: a.ID, Until: nextstep.UntilMerged}, secret)
	c := f.add(t, nextstep.After{Deploys: []string{"d_1"}}, secret)
	if _, err := f.CancelNextStep("app", alice.ID, c.ID); err != nil {
		t.Fatal(err)
	}
	f.deploys["d_1"] = deploy.StatusSucceeded
	f.check()
	if _, _, err := f.sessions.Patch("new-1", func(e *sessionstore.Entry) { e.Label = sessionstore.LabelAbandoned }); err != nil {
		t.Fatal(err)
	}
	f.check()
	var raw []byte
	files, _ := filepath.Glob(filepath.Join(f.cfg.DataDir, "audit", "*"))
	for _, name := range files {
		part, err := os.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		raw = append(raw, part...)
	}
	for _, action := range []string{"add", "run", "cancel", "stop"} {
		if !strings.Contains(string(raw), `"project_agent.step.`+action+`"`) {
			t.Errorf("no row for %s", action)
		}
	}
	if strings.Contains(string(raw), "zebra") {
		t.Fatalf("a message is in the log:\n%s", raw)
	}
}
