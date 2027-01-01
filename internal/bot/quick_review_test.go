package bot

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/acoshift/grokwork/internal/config"
	"github.com/acoshift/grokwork/internal/history"
	"github.com/acoshift/grokwork/internal/sessionstore"
)

const quickAnswerText = `{"summary":"Refunds go out once.","findings":[{"severity":"high","file":"pay/refund.go","line":3,"title":"Refund twice"}]}`

// quickReviewBot has one ready pull request, #1, in a project with quick reviews on.
func quickReviewBot(t *testing.T, answer func(prompt string) (string, error)) *Bot {
	t.Helper()
	b, _ := mergeJobBot(t)
	if err := b.cfg.SetProjectQuickReview("app", true, nil); err == nil {
		t.Fatal("turned on without a model")
	}
	if err := b.cfg.SetAgentSettings(config.AgentSettings{Model: "grok-4.5-high", QuickReviewModel: "claude-haiku-5-5-high"}); err != nil {
		t.Fatal(err)
	}
	if err := b.cfg.SetProjectQuickReview("app", true, []string{" **/pay/** ", ""}); err != nil {
		t.Fatal(err)
	}
	SetQuickAnswerForTest(b, answer)
	b.SetGHRunner(func(_ context.Context, _, _ string, args ...string) ([]byte, error) {
		joined := strings.Join(args, " ")
		switch {
		case strings.Contains(joined, "pr view"):
			e, _ := b.sessions.Get("work")
			return fmt.Appendf(nil, `{"number":1,"title":"Refund","body":"Fixes it","state":"OPEN","headRefOid":%q,"baseRefName":"main"}`, e.PRs[0].HeadSHA), nil
		case strings.Contains(joined, "pr diff"):
			return []byte("diff --git a/pay/refund.go b/pay/refund.go\n--- a/pay/refund.go\n+++ b/pay/refund.go\n@@ -1 +1 @@\n-a\n+b\n"), nil
		}
		return nil, errors.New("unexpected gh call: " + joined)
	})
	if err := b.sessions.Set("work", readyEntry(1, time.Now(), nil)); err != nil {
		t.Fatal(err)
	}
	rememberMerge(t, b, 1, "CLEAN")
	return b
}

func waitQuickReview(t *testing.T, b *Bot) QuickReview {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for {
		q := b.QuickReviewFor("app", "Acme", "app", 1)
		if !q.Running {
			return q
		}
		if time.Now().After(deadline) {
			t.Fatal("still running")
		}
		time.Sleep(2 * time.Millisecond)
	}
}

func TestQuickReviewOncePerCommitAndInTheNotice(t *testing.T) {
	var calls atomic.Int32
	hold := make(chan struct{})
	b := quickReviewBot(t, func(prompt string) (string, error) {
		calls.Add(1)
		<-hold
		if !strings.Contains(prompt, "pay/refund.go") || !strings.Contains(prompt, "Title: Refund") {
			return "", errors.New("the prompt lacks the change")
		}
		return quickAnswerText, nil
	})
	if n := b.notifyReadyPRs(); n != 0 {
		t.Fatal("the notice did not wait for the review that is due")
	}
	if n := b.startQuickReviews(); n != 1 {
		t.Fatalf("started %d", n)
	}
	if n := b.startQuickReviews(); n != 0 {
		t.Fatalf("started %d more while one runs", n)
	}
	if b.notifyReadyPRs() != 0 {
		t.Fatal("the notice did not wait for the review that runs")
	}
	close(hold)
	q := waitQuickReview(t, b)
	if q.HeadSHA != "head" || q.Model != "claude-haiku-5-5-high" || q.High() != 1 || !q.Deep() || len(q.Sensitive) != 1 || q.Error != "" {
		t.Fatalf("review=%+v", q)
	}
	b.drainWG.Wait()
	items, err := b.Inbox().List("u1")
	if err != nil || len(items) != 1 || items[0].Body != "Needs a review: 1 finding (1 high), deep review suggested · Change" {
		t.Fatalf("inbox=%+v err=%v", items, err)
	}
	if n := b.startQuickReviews(); n != 0 || calls.Load() != 1 {
		t.Fatalf("the same commit was read again: %d started, %d calls", n, calls.Load())
	}
	// A new commit gets its own, and the earlier result no longer speaks for it.
	if _, _, err := b.sessions.Patch("work", func(e *sessionstore.Entry) { e.PRs[0].HeadSHA = "head2" }); err != nil {
		t.Fatal(err)
	}
	row := b.ListShipBoard("app", "open").Rows[0]
	if b.quickReviewLine(row) != "" || !b.quickReviewDue(row) {
		t.Fatal("the old result still counts")
	}
	used := 0
	if err := b.QuickReviews().Walk(func(th history.Thread) error { used += len(th.Turns); return nil }); err != nil || used != 1 {
		t.Fatalf("recorded %d calls, err=%v", used, err)
	}
}

func TestQuickReviewDueOnlyWhenItHelps(t *testing.T) {
	b := quickReviewBot(t, func(string) (string, error) { return quickAnswerText, nil })
	ready := b.ListShipBoard("app", "open").Rows[0]
	if !b.quickReviewDue(ready) {
		t.Fatal("a ready pull request is not due")
	}
	for name, edit := range map[string]func(*ShipPRRow){
		"draft":    func(r *ShipPRRow) { r.State = "DRAFT" },
		"running":  func(r *ShipPRRow) { r.Running = true },
		"queued":   func(r *ShipPRRow) { r.Queue = 1 },
		"old":      func(r *ShipPRRow) { r.Old = true },
		"failing":  func(r *ShipPRRow) { r.ChecksFailing = true },
		"conflict": func(r *ShipPRRow) { r.MergeState = "DIRTY" },
		"merging":  func(r *ShipPRRow) { r.MergeJob = MergeJob{Status: MergeJobMerging} },
	} {
		r := ready
		edit(&r)
		if b.quickReviewDue(r) {
			t.Errorf("%s: due", name)
		}
	}
	if err := b.cfg.SetProjectQuickReview("app", false, nil); err != nil {
		t.Fatal(err)
	}
	if b.quickReviewDue(ready) {
		t.Error("due in a project that has it off")
	}
	// A person can still ask.
	if err := b.StartQuickReview("app", "acme", "app", 1, nil); err != nil {
		t.Fatal(err)
	}
	if q := waitQuickReview(t, b); q.HeadSHA != "head" || q.Automatic != 0 {
		t.Fatalf("review=%+v", q)
	}
	if err := b.cfg.SetAgentSettings(config.AgentSettings{Model: "grok-4.5-high"}); err != nil {
		t.Fatal(err)
	}
	if err := b.StartQuickReview("app", "acme", "app", 1, nil); !errors.Is(err, ErrNoQuickReviewModel) {
		t.Fatalf("err=%v: it must not fall back to the task model", err)
	}
}

// A model that never gives a usable answer must not hold the notice back, or be asked
// for ever.
func TestQuickReviewGivesUp(t *testing.T) {
	var calls atomic.Int32
	b := quickReviewBot(t, func(string) (string, error) { calls.Add(1); return "I would rather not.", nil })
	for range 5 {
		b.startQuickReviews()
		waitQuickReview(t, b)
		b.drainWG.Wait()
	}
	q := b.QuickReviewFor("app", "acme", "app", 1)
	if calls.Load() != quickReviewTries || q.Tries != quickReviewTries || !strings.Contains(q.Error, "form") {
		t.Fatalf("%d calls, record=%+v", calls.Load(), q)
	}
	items, err := b.Inbox().List("u1")
	if err != nil || len(items) != 1 || items[0].Body != "Change" {
		t.Fatalf("inbox=%+v err=%v", items, err)
	}
}

// The stored commit can lag behind GitHub. The commit GitHub names is read once, not
// at every poll until the store catches up.
func TestQuickReviewStoreBehindGitHub(t *testing.T) {
	var calls atomic.Int32
	b := quickReviewBot(t, func(string) (string, error) { calls.Add(1); return quickAnswerText, nil })
	inner := b.ghRun()
	state := "OPEN"
	b.SetGHRunner(func(ctx context.Context, dir, name string, args ...string) ([]byte, error) {
		if strings.Contains(strings.Join(args, " "), "pr view") {
			return fmt.Appendf(nil, `{"number":1,"title":"Refund","state":%q,"headRefOid":"newer","baseRefName":"main"}`, state), nil
		}
		return inner(ctx, dir, name, args...)
	})
	for range 4 {
		b.startQuickReviews()
		waitQuickReview(t, b)
	}
	q := b.QuickReviewFor("app", "acme", "app", 1)
	if calls.Load() != 1 || q.HeadSHA != "newer" || q.Error != "" {
		t.Fatalf("%d calls, record=%+v", calls.Load(), q)
	}
	b.drainWG.Wait()
	state = "MERGED"
	b.startQuickReviews()
	if q := waitQuickReview(t, b); calls.Load() != 1 || q.Error != "" {
		t.Fatalf("%d calls, error=%q for a merged pull request", calls.Load(), q.Error)
	}
}
