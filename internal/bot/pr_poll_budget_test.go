package bot

import (
	"context"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/acoshift/grokwork/internal/sessionstore"
)

func TestPollReusesSnapshot(t *testing.T) {
	b, _ := rateLimitPollBot(t)
	var views, checks int
	b.SetGHRunner(func(ctx context.Context, dir, name string, args ...string) ([]byte, error) {
		joined := strings.Join(args, " ")
		switch {
		case strings.HasPrefix(joined, "pr checks"):
			checks++
			return []byte(`[{"name":"ci","state":"SUCCESS","bucket":"pass"}]`), nil
		case strings.HasPrefix(joined, "pr view"):
			views++
			return rateLimitViewJSON(joined), nil
		default:
			t.Fatalf("unexpected gh: %s", joined)
			return nil, nil
		}
	})
	b.pollPRStatuses(nil)
	if views != 2 || checks != 2 {
		t.Fatalf("first poll views=%d checks=%d", views, checks)
	}
	b.pollPRStatuses(nil)
	if views != 2 || checks != 2 {
		t.Fatalf("fresh snapshot was read again: views=%d checks=%d", views, checks)
	}
}

func TestPollKeepsReadingPendingCI(t *testing.T) {
	b, _ := rateLimitPollBot(t)
	var views int
	pending := []byte(`[{"name":"ci","state":"PENDING","bucket":"pending"}]`)
	b.SetGHRunner(func(ctx context.Context, dir, name string, args ...string) ([]byte, error) {
		joined := strings.Join(args, " ")
		switch {
		case strings.HasPrefix(joined, "pr checks"):
			return pending, nil
		case strings.HasPrefix(joined, "pr view"):
			views++
			return rateLimitViewJSON(joined), nil
		default:
			t.Fatalf("unexpected gh: %s", joined)
			return nil, nil
		}
	})
	b.pollPRStatuses(nil)
	b.pollPRStatuses(nil)
	if views != 4 {
		t.Fatalf("pending views=%d want 4", views)
	}
}

func TestPollCapsChecks(t *testing.T) {
	b, store := rateLimitPollBot(t)
	e, ok := store.Get("unit")
	if !ok {
		t.Fatal("missing session")
	}
	for n := 10; n <= 15; n++ {
		e.UpsertPR(sessionstore.TrackedPR{
			URL: "https://github.com/acme/app/pull/" + strconv.Itoa(n), Number: n, State: "OPEN",
			Title: "more", HeadSHA: mergeHead, HeadRef: "feat", BaseSHA: mergeBase, BaseRef: "main",
			Owner: "acme", Repo: "app",
		})
	}
	if err := store.Set("unit", e); err != nil {
		t.Fatal(err)
	}
	var checks int
	b.SetGHRunner(func(ctx context.Context, dir, name string, args ...string) ([]byte, error) {
		joined := strings.Join(args, " ")
		switch {
		case strings.HasPrefix(joined, "pr checks"):
			checks++
			return []byte(`[{"name":"ci","state":"SUCCESS","bucket":"pass"}]`), nil
		case strings.HasPrefix(joined, "pr view"):
			return []byte(`{"number":1,"url":"https://github.com/acme/app/pull/1","title":"t","state":"OPEN","headRefOid":"` + mergeHead + `","headRefName":"feat","baseRefName":"main","baseRefOid":"` + mergeBase + `","reviewDecision":"APPROVED"}`), nil
		default:
			t.Fatalf("unexpected gh: %s", joined)
			return nil, nil
		}
	})
	b.pollPRStatuses(nil)
	if checks != pollChecksPerCycle {
		t.Fatalf("checks=%d want cap %d", checks, pollChecksPerCycle)
	}
}

func TestPollDedupesPRAcrossSessions(t *testing.T) {
	b, store := rateLimitPollBot(t)
	e := sessionstore.Entry{Project: "app", SessionID: "s-other"}
	e.UpsertPR(sessionstore.TrackedPR{
		URL: "https://github.com/acme/app/pull/7", Number: 7, State: "OPEN", Title: "one",
		HeadSHA: mergeHead, HeadRef: "feat", BaseSHA: mergeBase, BaseRef: "main",
		Owner: "acme", Repo: "app", Checks: "✓ 4", Review: "APPROVED",
	})
	if err := store.Set("other", e); err != nil {
		t.Fatal(err)
	}
	var views int
	b.SetGHRunner(func(ctx context.Context, dir, name string, args ...string) ([]byte, error) {
		joined := strings.Join(args, " ")
		switch {
		case strings.HasPrefix(joined, "pr checks"):
			return []byte(`[{"name":"ci","state":"SUCCESS","bucket":"pass"}]`), nil
		case strings.HasPrefix(joined, "pr view"):
			if strings.Contains(joined, "/pull/7") {
				views++
			}
			return rateLimitViewJSON(joined), nil
		default:
			t.Fatalf("unexpected gh: %s", joined)
			return nil, nil
		}
	})
	b.pollPRStatuses(nil)
	if views != 1 {
		t.Fatalf("views of #7=%d want 1", views)
	}
}

func TestPollPauseSkipsGitHub(t *testing.T) {
	b, _ := rateLimitPollBot(t)
	b.pauseGitHubPoll(time.Now().Add(time.Minute))
	b.SetGHRunner(func(ctx context.Context, dir, name string, args ...string) ([]byte, error) {
		t.Fatalf("paused poll called gh: %s", strings.Join(args, " "))
		return nil, nil
	})
	b.pollPRStatuses(nil)
}

func TestLowGraphQLBudgetPausesBackground(t *testing.T) {
	b, _ := rateLimitPollBot(t)
	reset := time.Now().Add(30 * time.Minute).UTC()
	b.SetGHRunner(func(ctx context.Context, dir, name string, args ...string) ([]byte, error) {
		joined := strings.Join(args, " ")
		if strings.Contains(joined, "rateLimit") {
			return []byte(`{"data":{"rateLimit":{"remaining":10,"resetAt":"` + reset.Format(time.RFC3339) + `"}}}`), nil
		}
		t.Fatalf("gh after a low budget: %s", joined)
		return nil, nil
	})
	b.considerGitHubBudget(t.Context())
	if !b.checksPollPaused() {
		t.Fatal("low budget did not pause")
	}
	if got := b.githubResetUnix.Load(); got == 0 {
		t.Fatal("reset was not stored")
	}
	b.pollPRStatuses(nil)
}

func TestFreshPolledPR(t *testing.T) {
	b, _ := rateLimitPollBot(t)
	if _, ok := b.FreshPolledPR("app", "acme", "app", 7); ok {
		t.Fatal("unstamped view was treated as fresh")
	}
	b.NotePRViewed("acme", "app", 7)
	got, ok := b.FreshPolledPR("app", "acme", "app", 7)
	if !ok || got.Checks != "✓ 4" || got.HeadSHA != mergeHead || got.BaseSHA != mergeBase {
		t.Fatalf("fresh=%+v ok=%v", got, ok)
	}
	b.viewMu.Lock()
	b.viewAt[mergeStatusKey("acme", "app", 7)] = time.Now().Add(-prViewInterval - time.Second)
	b.viewMu.Unlock()
	if _, ok := b.FreshPolledPR("app", "acme", "app", 7); ok {
		t.Fatal("expired view was treated as fresh")
	}
	b.pauseGitHubPoll(time.Now().Add(time.Minute))
	if _, ok := b.FreshPolledPR("app", "acme", "app", 7); !ok {
		t.Fatal("pause should keep serving the stored pull request")
	}
}
