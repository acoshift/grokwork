package web

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/acoshift/grokwork/internal/ghpr"
	"github.com/acoshift/grokwork/internal/sessionstore"
)

func TestGatesPartialUsesFreshPoll(t *testing.T) {
	srv := workflowServer(t)
	e := sessionstore.Entry{Project: "proj", SessionID: "s-gates"}
	e.UpsertPR(sessionstore.TrackedPR{
		URL: "https://github.com/acme/app/pull/9", Number: 9, State: "OPEN",
		Title: "Ship feature", Owner: "acme", Repo: "app",
		HeadSHA: "abc", BaseSHA: "baseabc", BaseRef: "main", HeadRef: "feat",
		Checks: "✓ 9", Review: "APPROVED",
	})
	if err := srv.sessions.Set("gates-unit", e); err != nil {
		t.Fatal(err)
	}
	srv.bot.NotePRViewed("acme", "app", 9)
	srv.bot.RememberMergeStatus("acme", "app", 9, ghpr.MergeStatus{
		HeadSHA: "abc", BaseTip: "baseabc", Mergeable: "MERGEABLE", MergeStateStatus: "CLEAN",
	}, "abc", "baseabc")

	srv.ghRunner = func(ctx context.Context, dir, name string, args ...string) ([]byte, error) {
		joined := strings.Join(args, " ")
		if strings.HasPrefix(joined, "pr view") || strings.HasPrefix(joined, "pr checks") {
			t.Errorf("fresh gates called gh: %s", joined)
		}
		return nil, nil
	}
	req := httptest.NewRequest(http.MethodGet, "/partials/prs/acme/app/9/gates?project=proj", nil)
	req.Header.Set("HX-Request", "true")
	w := httptest.NewRecorder()
	srv.Handler().ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
	}
	body := w.Body.String()
	for _, want := range []string{`class="pr-gates"`, "✓ 9", "CLEAN", "APPROVED"} {
		if !strings.Contains(body, want) {
			t.Fatalf("gates missing %q body=%s", want, body)
		}
	}
}
