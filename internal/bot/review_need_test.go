package bot

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/acoshift/grokwork/internal/checks"
	"github.com/acoshift/grokwork/internal/config"
	"github.com/acoshift/grokwork/internal/ghpr"
	"github.com/acoshift/grokwork/internal/gitworktree"
	"github.com/acoshift/grokwork/internal/quickreview"
	"github.com/acoshift/grokwork/internal/sessionstore"
)

// needBot looks at pull request #1 of a repository whose main branch has files. rows is
// what gh pr checks answers, and look takes the quick review and returns its record.
func needBot(t *testing.T, files map[string]string) (b *Bot, sha string, rows *atomic.Value, look func() QuickReview) {
	t.Helper()
	b, push, track := checksBot(t)
	push("main", files)
	sha = push("feature", map[string]string{"api/list.go": "package api\n"})
	track(1, "feature", sha)
	proj, _ := b.cfg.ProjectPath("app")
	if err := gitworktree.FetchOrigin(t.Context(), proj); err != nil {
		t.Fatal(err)
	}
	if err := b.cfg.SetAgentSettings(config.AgentSettings{Model: "grok-4.5-high", QuickReviewModel: "claude-haiku-5-5-high"}); err != nil {
		t.Fatal(err)
	}
	SetQuickAnswerForTest(b, func(string) (string, error) {
		return `{"summary":"Lists are sorted.","person":"none"}`, nil
	})
	rows = new(atomic.Value)
	rows.Store("[]")
	b.SetGHRunner(func(_ context.Context, _, _ string, args ...string) ([]byte, error) {
		switch joined := strings.Join(args, " "); {
		case strings.Contains(joined, "pr view"):
			return fmt.Appendf(nil, `{"number":1,"title":"Sort","state":"OPEN","headRefOid":%q,"headRefName":"feature","baseRefName":"main"}`, sha), nil
		case strings.Contains(joined, "pr diff"):
			return []byte("diff --git a/api/list.go b/api/list.go\n--- a/api/list.go\n+++ b/api/list.go\n@@ -1 +1 @@\n-a\n+b\n"), nil
		case strings.Contains(joined, "pr checks"):
			return []byte(rows.Load().(string)), nil
		default:
			return nil, errors.New("unexpected gh call: " + joined)
		}
	})
	return b, sha, rows, func() QuickReview {
		t.Helper()
		if err := b.StartQuickReview("app", "o", "r", 1, nil); err != nil {
			t.Fatal(err)
		}
		for range 2000 {
			if q := b.QuickReviewFor("app", "o", "r", 1); !q.Running {
				if q.HeadSHA != sha || q.Error != "" {
					t.Fatalf("review=%+v", q)
				}
				return q
			}
			time.Sleep(5 * time.Millisecond)
		}
		t.Fatal("still running")
		return QuickReview{}
	}
}

const goWorkflow = "on: {pull_request: null}\njobs:\n  test:\n    name: Test\n    steps:\n    - run: go test ./...\n"

func TestReviewNeedFollowsTheChecks(t *testing.T) {
	b, sha, rows, look := needBot(t, map[string]string{".github/workflows/test.yaml": goWorkflow})
	need := func(checks string, changes bool) ReviewNeed {
		return b.ReviewNeedFor("app", "o", "r", 1, sha, checks, changes)
	}
	if got := need("✓ 1", false); got.Need != "" {
		t.Fatalf("an answer before the review: %+v", got)
	}
	q := look()
	if len(q.Rules.Tests) != 1 || len(q.Rules.Reasons) != 0 {
		t.Fatalf("rules=%+v", q.Rules)
	}
	for _, tc := range []struct {
		checks  string
		changes bool
		want    string
		text    string
	}{
		{"", false, quickreview.NeedWait, ""},
		{"✓ 1 · … 1", false, quickreview.NeedWait, ""},
		{"none", false, quickreview.NeedLook, "No checks ran"},
		{"✓ 1", false, quickreview.NeedLook, "No check that tests these files has passed"}, // another check, such as a bot's
		{"✗ 1", false, quickreview.NeedFull, "did not pass"},
		{"✓ 1", true, quickreview.NeedFull, "asked for changes"},
	} {
		got := need(tc.checks, tc.changes)
		if got.Need != tc.want || tc.text != "" && !strings.Contains(got.Reasons[0].Text, tc.text) {
			t.Errorf("%q: %+v, want %s %q", tc.checks, got, tc.want, tc.text)
		}
	}

	// The poll sees the tests end.
	info, stored := ghpr.Info{Owner: "o", Repo: "r", Number: 1, HeadSHA: sha}, sessionstore.TrackedPR{Owner: "o", Repo: "r", Number: 1, HeadSHA: sha}
	rows.Store(`[{"name":"Test","bucket":"skipping"},{"name":"CodeRabbit","bucket":"pass"}]`)
	b.fillPollChecks(t.Context(), ".", &info, stored, nil)
	if got := need("✓ 1", false); got.Need != quickreview.NeedLook {
		t.Fatalf("a skipped test counts: %+v", got)
	}
	rows.Store(`[{"name":"Test","bucket":"pass"},{"name":"CodeRabbit","bucket":"pass"}]`)
	rev := b.QuickReviewRev()
	b.fillPollChecks(t.Context(), ".", &info, stored, nil)
	if got := need("✓ 2", false); got.Need != quickreview.NeedNone || len(got.Reasons) != 0 {
		t.Fatalf("need=%+v", got)
	}
	if b.QuickReviewRev() == rev {
		t.Error("open pages are not told")
	}
	// They may also have ended before the review did.
	if q := look(); len(q.Passed) != 1 {
		t.Fatalf("passed=%q", q.Passed)
	}
	if got := b.ReviewNeedFor("app", "o", "r", 1, "another", "✓ 2", false); got.Need != "" {
		t.Fatalf("the answer speaks for another commit: %+v", got)
	}
}

// A check of this server that was skipped is a success on GitHub, so only the engine is
// asked about those.
func TestReviewNeedWithTheServersOwnChecks(t *testing.T) {
	script := "version: 1\nchecks:\n  api: {run: \"go() { true; }\\ngo test ./...\"}\n"
	b, sha, rows, look := needBot(t, map[string]string{checks.Path: script})
	rows.Store(`[{"name":"grokwork/api","bucket":"pass"}]`)
	if q := look(); len(q.Rules.Tests) != 1 || len(q.Passed) != 0 {
		t.Fatalf("tests=%+v passed=%q", q.Rules.Tests, q.Passed)
	}
	if got := b.ReviewNeedFor("app", "o", "r", 1, sha, "✓ 1", false); got.Need != quickreview.NeedLook {
		t.Fatalf("GitHub's word was enough: %+v", got)
	}
	b.startPRChecks(time.Now())
	if r := checksOf(t, b, 1); r.Status != checks.Passed {
		t.Fatalf("run=%+v", r)
	}
	for _, summary := range []string{"✓ 1", "none"} {
		if got := b.ReviewNeedFor("app", "o", "r", 1, sha, summary, false); got.Need != quickreview.NeedNone {
			t.Fatalf("%s: %+v", summary, got)
		}
	}
}

// A failed check counts also when GitHub is not told of it.
func TestReviewNeedWhenTheServersOwnCheckFails(t *testing.T) {
	b, sha, _, look := needBot(t, map[string]string{
		".github/workflows/test.yaml": goWorkflow,
		checks.Path:                   "version: 1\nchecks:\n  lint: {run: 'false'}\n",
	})
	look()
	b.noteTestChecks("o", "r", 1, sha, []ghpr.Check{{Name: "Test", Bucket: "pass"}})
	if got := b.ReviewNeedFor("app", "o", "r", 1, sha, "✓ 1", false); got.Need != quickreview.NeedNone {
		t.Fatalf("before: %+v", got)
	}
	b.startPRChecks(time.Now())
	if r := checksOf(t, b, 1); r.Status != checks.Failed {
		t.Fatalf("run=%+v", r)
	}
	if got := b.ReviewNeedFor("app", "o", "r", 1, sha, "✓ 1", false); got.Need != quickreview.NeedFull {
		t.Fatalf("after: %+v", got)
	}
}

// Results from before the rules are looked at again, once.
func TestQuickReviewAgainForOlderResults(t *testing.T) {
	b := quickReviewBot(t, func(string) (string, error) { return quickAnswerText, nil })
	if err := b.quickReviews.Update(quickPR("app", "acme", "app", 1), time.Now(), func(r *quickreview.Record) {
		r.HeadSHA, r.At = "head", time.Now()
	}); err != nil {
		t.Fatal(err)
	}
	if n := b.startQuickReviews(); n != 1 {
		t.Fatalf("started %d", n)
	}
	if q := waitQuickReview(t, b); !q.Rules.Rated() {
		t.Fatalf("review=%+v", q)
	}
	b.drainWG.Wait()
	if n := b.startQuickReviews(); n != 0 {
		t.Fatalf("started %d more", n)
	}
}
