package bot

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/acoshift/grokwork/internal/inbox"
	"github.com/acoshift/grokwork/internal/sessionstore"
)

// fakePR is one pull request of fakeGitHub.
type fakePR struct {
	head     string
	base     string
	checks   string // pass, pending, fail, or none
	conflict bool
	merged   bool
}

// fakeGitHub answers the gh calls of merge jobs.
type fakeGitHub struct {
	mu        sync.Mutex
	prs       map[int]*fakePR
	merges    []int
	merging   int
	overlap   bool
	mergeTime time.Duration
	refuse    []string // answers for the next merges, in order
	behind    int
	updates   int
	views     int
	onUpdate  func(*fakePR)
	// checksDown makes the checks lookup fail.
	checksDown bool
}

var (
	fakePRNumber    = regexp.MustCompile(`/pulls?/(\d+)`)
	fakeOldHead     = strings.Repeat("a", 40)
	fakeUpdatedHead = strings.Repeat("b", 40)
)

func (g *fakeGitHub) run(_ context.Context, _, _ string, args ...string) ([]byte, error) {
	joined := strings.Join(args, " ")
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.checksDown && strings.Contains(joined, "pr checks") {
		return nil, errors.New("gh pr checks: HTTP 502")
	}
	if strings.Contains(joined, "/compare/") {
		return fmt.Appendf(nil, `{"behind_by":%d}`, g.behind), nil
	}
	if strings.Contains(joined, "updatePullRequestBranch") {
		g.updates++
		g.behind = 0
		for _, pr := range g.prs {
			g.onUpdate(pr)
		}
		return []byte(`{"data":{"updatePullRequestBranch":{"pullRequest":{"url":"https://github.com/acme/app/pull/1"}}}}`), nil
	}
	m := fakePRNumber.FindStringSubmatch(joined)
	if m == nil {
		return nil, errors.New("unexpected gh call: " + joined)
	}
	n, _ := strconv.Atoi(m[1])
	pr := g.prs[n]
	switch {
	case strings.Contains(joined, "pr view"):
		g.views++
		state, status := "OPEN", "CLEAN"
		if pr.merged {
			state = "MERGED"
		}
		if pr.conflict {
			status = "DIRTY"
		}
		return fmt.Appendf(nil, `{"id":"PR_%d","number":%d,"url":"https://github.com/acme/app/pull/%d","title":"T","state":%q,"headRefOid":%q,"headRefName":"feat","baseRefName":%q,"baseRefOid":%q,"mergeStateStatus":%q}`,
			n, n, n, state, pr.head, pr.base, strings.Repeat("c", 40), status), nil
	case strings.Contains(joined, "pr checks"):
		if pr.checks == "none" {
			return nil, errors.New("no checks reported on the 'feat' branch")
		}
		return fmt.Appendf(nil, `[{"name":"ci","state":"X","bucket":%q}]`, pr.checks), nil
	case strings.Contains(joined, "/merge"):
		if len(g.refuse) > 0 {
			msg := g.refuse[0]
			g.refuse = g.refuse[1:]
			return fmt.Appendf(nil, `{"message":%q}`, msg), nil
		}
		g.merging++
		g.overlap = g.overlap || g.merging > 1
		g.mu.Unlock()
		time.Sleep(g.mergeTime)
		g.mu.Lock()
		g.merging--
		pr.merged = true
		g.merges = append(g.merges, n)
		return []byte(`{"merged":true}`), nil
	}
	return nil, errors.New("unexpected gh call: " + joined)
}

func (g *fakeGitHub) set(n int, f func(*fakePR)) {
	g.mu.Lock()
	defer g.mu.Unlock()
	f(g.prs[n])
}

func (g *fakeGitHub) merged() []int {
	g.mu.Lock()
	defer g.mu.Unlock()
	return slices.Clone(g.merges)
}

// waitSteps returns once n more steps have begun, so n-1 have run to their end.
func (g *fakeGitHub) waitSteps(t *testing.T, n int) {
	t.Helper()
	g.mu.Lock()
	want := g.views + n
	g.mu.Unlock()
	deadline := time.Now().Add(10 * time.Second)
	for {
		g.mu.Lock()
		views, merges := g.views, len(g.merges)
		g.mu.Unlock()
		if views >= want || merges > 0 {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("%d steps, want %d", views, want)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func mergeQueueBot(t *testing.T, prs map[int]*fakePR) (*Bot, *fakeGitHub) {
	t.Helper()
	b, _ := mergeJobBot(t)
	for _, pr := range prs {
		if pr.head == "" {
			pr.head = fakeOldHead
		}
		if pr.base == "" {
			pr.base = "main"
		}
	}
	g := &fakeGitHub{prs: prs}
	b.SetGHRunner(g.run)
	return b, g
}

func startMerge(t *testing.T, b *Bot, n int) {
	t.Helper()
	if _, err := b.StartMerge(StartMergeOpts{Project: "app", Owner: "acme", Repo: "app", Number: n, Actor: Actor{ID: "u1"}}); err != nil {
		t.Fatal(err)
	}
}

func waitMergeJob(t *testing.T, b *Bot, n int, status string) MergeJob {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		job, _ := b.MergeJobFor("acme", "app", n)
		if job.Status == status {
			return job
		}
		if time.Now().After(deadline) {
			t.Fatalf("#%d never became %q: %+v", n, status, job)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func TestMergeQueueMergesOneAtATime(t *testing.T) {
	b, g := mergeQueueBot(t, map[int]*fakePR{1: {checks: "pass"}, 2: {checks: "pass"}, 3: {checks: "pass"}})
	g.mergeTime = 60 * time.Millisecond
	for n := 1; n <= 3; n++ {
		startMerge(t, b, n)
	}
	for n := 1; n <= 3; n++ {
		waitMergeJob(t, b, n, MergeJobMerged)
	}
	if g.overlap || len(g.merged()) != 3 {
		t.Fatalf("overlap=%v merges=%v", g.overlap, g.merged())
	}
}

func TestMergeQueueOtherBranchesDoNotWait(t *testing.T) {
	b, g := mergeQueueBot(t, map[int]*fakePR{1: {checks: "pass"}, 2: {checks: "pass", base: "release"}})
	g.mergeTime = 300 * time.Millisecond
	startMerge(t, b, 1)
	startMerge(t, b, 2)
	waitMergeJob(t, b, 1, MergeJobMerged)
	waitMergeJob(t, b, 2, MergeJobMerged)
	if !g.overlap {
		t.Fatal("a merge into another branch waited")
	}
}

func TestMergeQueueWaitingForChecksDoesNotBlock(t *testing.T) {
	b, g := mergeQueueBot(t, map[int]*fakePR{1: {checks: "pending"}, 2: {checks: "pass"}})
	startMerge(t, b, 1)
	waitMergeJob(t, b, 1, MergeJobWaitingChecks)
	startMerge(t, b, 2)
	waitMergeJob(t, b, 2, MergeJobMerged)
	g.set(1, func(pr *fakePR) { pr.checks = "pass" })
	waitMergeJob(t, b, 1, MergeJobMerged)
}

// The fix and the checks on it keep the turn: a merge in between would move the
// base and could make the fix useless.
func TestMergeQueueConflictFixKeepsTheTurn(t *testing.T) {
	b, g := mergeQueueBot(t, map[int]*fakePR{1: {checks: "pass", conflict: true}, 2: {checks: "pass"}, 3: {checks: "pass", conflict: true}})
	fixes := make(chan int, 8)
	SetMergeFixHooksForTest(b, nil, func(job MergeJob) (string, error) {
		fixes <- job.Number
		g.set(job.Number, func(pr *fakePR) { pr.conflict, pr.checks, pr.head = false, "pending", fakeUpdatedHead })
		return "w_fix", nil
	})
	startMerge(t, b, 1)
	if n := <-fixes; n != 1 {
		t.Fatalf("fixed #%d", n)
	}
	startMerge(t, b, 3)
	waitMergeJob(t, b, 3, MergeJobQueued)
	startMerge(t, b, 2)
	job := waitMergeJob(t, b, 2, MergeJobQueued)
	if job.Phase != "In the merge queue, after #1" || b.MergeJobsAhead(job) != 1 {
		t.Fatalf("job=%+v ahead=%d", job, b.MergeJobsAhead(job))
	}
	third, _ := b.MergeJobFor("acme", "app", 3)
	if b.MergeJobsAhead(third) != 2 {
		t.Fatalf("the conflict should wait for both, ahead=%d", b.MergeJobsAhead(third))
	}
	time.Sleep(60 * time.Millisecond)
	if got := g.merged(); len(got) != 0 || len(fixes) != 0 {
		t.Fatalf("merges=%v fixes=%d while the turn was taken", got, len(fixes))
	}
	g.set(1, func(pr *fakePR) { pr.checks = "pass" })
	waitMergeJob(t, b, 2, MergeJobMerged)
	if n := <-fixes; n != 3 {
		t.Fatalf("fixed #%d", n)
	}
	g.set(3, func(pr *fakePR) { pr.checks = "pass" })
	waitMergeJob(t, b, 3, MergeJobMerged)
	if got := g.merged(); !slices.Equal(got, []int{1, 2, 3}) {
		t.Fatalf("merges=%v", got)
	}
}

func TestMergeQueueWaitingAsksGitHubNothing(t *testing.T) {
	b, g := mergeQueueBot(t, map[int]*fakePR{1: {checks: "pass", conflict: true}, 2: {checks: "pass"}})
	hold := make(chan struct{})
	SetMergeFixHooksForTest(b, nil, func(MergeJob) (string, error) {
		<-hold
		g.set(1, func(pr *fakePR) { pr.conflict = false })
		return "", nil
	})
	defer close(hold)
	startMerge(t, b, 1)
	deadline := time.Now().Add(3 * time.Second)
	for job, _ := b.MergeJobFor("acme", "app", 1); job.HeldAt.IsZero() && time.Now().Before(deadline); job, _ = b.MergeJobFor("acme", "app", 1) {
		time.Sleep(5 * time.Millisecond)
	}
	startMerge(t, b, 2)
	waitMergeJob(t, b, 2, MergeJobQueued)
	rev := b.MergeJobRev()
	g.mu.Lock()
	views := g.views
	g.mu.Unlock()
	time.Sleep(100 * time.Millisecond)
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.views != views || b.MergeJobRev() != rev {
		t.Fatalf("a waiting job asked GitHub %d times and wrote %d times", g.views-views, b.MergeJobRev()-rev)
	}
}

func TestMergeQueueCancel(t *testing.T) {
	b, g := mergeQueueBot(t, map[int]*fakePR{1: {checks: "pending"}})
	if _, err := b.CancelMerge("acme", "app", 1); !errors.Is(err, ErrMergeNotQueued) {
		t.Fatalf("err=%v", err)
	}
	startMerge(t, b, 1)
	waitMergeJob(t, b, 1, MergeJobWaitingChecks)
	if _, err := b.CancelMerge("acme", "app", 1); err != nil {
		t.Fatal(err)
	}
	g.set(1, func(pr *fakePR) { pr.checks = "pass" })
	time.Sleep(80 * time.Millisecond)
	if job, _ := b.MergeJobFor("acme", "app", 1); job.Status != MergeJobCancelled || len(g.merged()) != 0 {
		t.Fatalf("job=%+v merges=%v", job, g.merged())
	}
	startMerge(t, b, 1)
	waitMergeJob(t, b, 1, MergeJobMerged)
	if got := g.merged(); len(got) != 1 {
		t.Fatalf("merges=%v", got)
	}
}

func TestMergeQueueCancelRefusedWhileMerging(t *testing.T) {
	b, g := mergeQueueBot(t, map[int]*fakePR{1: {checks: "pass"}})
	g.mergeTime = 300 * time.Millisecond
	startMerge(t, b, 1)
	waitMergeJob(t, b, 1, MergeJobMerging)
	if _, err := b.CancelMerge("acme", "app", 1); !errors.Is(err, ErrMergeRunning) {
		t.Fatalf("err=%v", err)
	}
	waitMergeJob(t, b, 1, MergeJobMerged)
}

// A step that began before the cancel must not bring the job back.
func TestMergeQueueStaleStepDoesNotWrite(t *testing.T) {
	b, _ := mergeQueueBot(t, map[int]*fakePR{1: {checks: "pending"}})
	startMerge(t, b, 1)
	old := waitMergeJob(t, b, 1, MergeJobWaitingChecks)
	if _, err := b.CancelMerge("acme", "app", 1); err != nil {
		t.Fatal(err)
	}
	key := mergeRequestKey("acme", "app", 1)
	old.Phase = "stale"
	if b.storeMergeJob(key, old) || b.takeMergeTurn(key, &old, mergeWantMerge) {
		t.Fatal("a cancelled job was written")
	}
	startMerge(t, b, 1)
	if b.storeMergeJob(key, old) {
		t.Fatal("the step of the first merge wrote over the second")
	}
}

func TestMergeQueueTurnExpires(t *testing.T) {
	b, _ := mergeQueueBot(t, map[int]*fakePR{})
	now := time.Now()
	key := mergeRequestKey("acme", "app", 1)
	stuck := MergeJob{Owner: "acme", Repo: "app", Number: 1, BaseRef: "main", Status: MergeJobFixingConflict, StartedAt: now, HeldAt: now.Add(-mergeTurnMax)}
	next := MergeJob{Owner: "acme", Repo: "app", Number: 2, BaseRef: "main", Status: MergeJobWaitingChecks, StartedAt: now}
	b.mergeJobs[key] = &mergeJobRuntime{job: stuck}
	b.mergeJobs[mergeRequestKey("acme", "app", 2)] = &mergeJobRuntime{job: next}
	if !b.takeMergeTurn(mergeRequestKey("acme", "app", 2), &next, mergeWantMerge) {
		t.Fatal("a stuck job still blocks the queue")
	}
}

func TestMergeQueueRetriesWhileGitHubCatchesUp(t *testing.T) {
	b, g := mergeQueueBot(t, map[int]*fakePR{1: {checks: "pass"}})
	g.refuse = []string{"Base branch was modified. Review and try the merge again.", "Pull Request is not mergeable"}
	startMerge(t, b, 1)
	waitMergeJob(t, b, 1, MergeJobMerged)
}

func TestMergeQueueFailureTellsWhoAsked(t *testing.T) {
	b, g := mergeQueueBot(t, map[int]*fakePR{1: {checks: "pass"}})
	g.refuse = []string{"At least 1 approving review is required"}
	startMerge(t, b, 1)
	waitMergeJob(t, b, 1, MergeJobFailed)
	deadline := time.Now().Add(2 * time.Second)
	for {
		items, err := b.Inbox().List("u1")
		if err != nil {
			t.Fatal(err)
		}
		if len(items) == 1 && items[0].Kind == inbox.KindMergeFailed && strings.Contains(items[0].Body, "approving review") {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("inbox=%+v", items)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func TestMergeQueueRetest(t *testing.T) {
	for _, on := range []bool{false, true} {
		t.Run(strconv.FormatBool(on), func(t *testing.T) {
			b, g := mergeQueueBot(t, map[int]*fakePR{1: {checks: "pass"}})
			g.behind = 3
			// GitHub reports no checks for a moment after a push.
			g.onUpdate = func(pr *fakePR) { pr.head, pr.checks = fakeUpdatedHead, "none" }
			if err := b.cfg.SetProjectRetestBeforeMerge("app", on); err != nil {
				t.Fatal(err)
			}
			startMerge(t, b, 1)
			if on {
				deadline := time.Now().Add(3 * time.Second)
				for g.mu.Lock(); g.updates == 0 && time.Now().Before(deadline); g.mu.Lock() {
					g.mu.Unlock()
					time.Sleep(5 * time.Millisecond)
				}
				g.mu.Unlock()
				g.waitSteps(t, 3)
				if got := g.merged(); len(got) != 0 {
					t.Fatal("merged before the checks ran again")
				}
				g.set(1, func(pr *fakePR) { pr.checks = "pass" })
			}
			waitMergeJob(t, b, 1, MergeJobMerged)
			if want := map[bool]int{true: 1}[on]; g.updates != want {
				t.Fatalf("branch updates=%d, want %d", g.updates, want)
			}
		})
	}
}

// The stored checks belong to the commit they were read for. A lookup that fails
// after a push must not merge the new commit on them.
func TestMergeQueueOldChecksDoNotCountForANewCommit(t *testing.T) {
	b, g := mergeQueueBot(t, map[int]*fakePR{1: {head: fakeUpdatedHead, checks: "pass"}})
	g.checksDown = true
	if err := b.sessions.Set("work", sessionstore.Entry{
		Project: "app",
		PRs: []sessionstore.TrackedPR{{
			URL: "https://github.com/acme/app/pull/1", Number: 1, State: "OPEN", Owner: "acme", Repo: "app",
			HeadSHA: fakeOldHead, BaseRef: "main", Checks: "✓ 3",
		}},
	}); err != nil {
		t.Fatal(err)
	}
	startMerge(t, b, 1)
	g.waitSteps(t, 3)
	if got := g.merged(); len(got) != 0 {
		t.Fatal("merged on another commit's checks")
	}
	g.mu.Lock()
	g.checksDown = false
	g.mu.Unlock()
	waitMergeJob(t, b, 1, MergeJobMerged)
}
