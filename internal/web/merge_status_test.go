package web

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/acoshift/grokwork/internal/ghpr"
)

func TestPRDetailShowsCachedMergeStatus(t *testing.T) {
	srv := workflowServer(t)
	const (
		head  = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
		base  = "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
		moved = "dddddddddddddddddddddddddddddddddddddddd"
	)
	if !srv.bot.RememberMergeStatus("acme", "app", 9, ghpr.MergeStatus{
		HeadSHA: head, BaseTip: base,
		Mergeable: "MERGEABLE", MergeStateStatus: "CLEAN",
	}, head, base) {
		t.Fatal("prime")
	}

	var mu sync.Mutex
	upstream := head
	var started, finished atomic.Int32
	orig := srv.ghRunner
	srv.ghRunner = func(ctx context.Context, dir, name string, args ...string) ([]byte, error) {
		joined := strings.Join(args, " ")
		fields := ghJSONFields(args)
		if name == "gh" && strings.HasPrefix(joined, "pr view") && (ghJSONField(fields, "mergeable") || ghJSONField(fields, "mergeStateStatus")) {
			started.Add(1)
			<-ctx.Done()
			finished.Add(1)
			return nil, ctx.Err()
		}
		if name == "gh" && strings.HasPrefix(joined, "pr view") {
			mu.Lock()
			h := upstream
			mu.Unlock()
			return []byte(`{
				"number":9,"url":"https://github.com/acme/app/pull/9","title":"Ship feature",
				"state":"OPEN","isDraft":false,"reviewDecision":"APPROVED","headRefOid":"` + h + `",
				"headRefName":"feat","baseRefName":"main","baseRefOid":"` + base + `","body":"pr body",
				"author":{"login":"zoe"},"additions":1,"deletions":0,"changedFiles":1,"comments":[]
			}`), nil
		}
		return orig(ctx, dir, name, args...)
	}

	body := getPRDetail(t, srv, &started, &finished)
	if !strings.Contains(body, "Merge status") || !strings.Contains(body, ">CLEAN<") {
		t.Fatalf("cached merge status missing from %s", body)
	}

	mu.Lock()
	upstream = moved
	mu.Unlock()
	body = getPRDetail(t, srv, &started, &finished)
	if strings.Contains(body, "Merge status") || strings.Contains(body, ">CLEAN<") {
		t.Fatalf("stale merge status shown as current: %s", body)
	}
	if !strings.Contains(body, "Mergeable") {
		t.Fatalf("unresolved gate missing: %s", body)
	}
}

func TestPRDetailMergeStatusDisabledProject(t *testing.T) {
	srv := workflowServer(t)
	const (
		head = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
		base = "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
	)
	if !srv.bot.RememberMergeStatus("acme", "app", 9, ghpr.MergeStatus{
		HeadSHA: head, BaseTip: base,
		Mergeable: "MERGEABLE", MergeStateStatus: "CLEAN",
	}, head, base) {
		t.Fatal("prime")
	}
	if err := srv.cfg.SetProjectDisabled("proj", true); err != nil {
		t.Fatal(err)
	}

	var started, finished atomic.Int32
	orig := srv.ghRunner
	srv.ghRunner = func(ctx context.Context, dir, name string, args ...string) ([]byte, error) {
		joined := strings.Join(args, " ")
		fields := ghJSONFields(args)
		if name == "gh" && strings.HasPrefix(joined, "pr view") && (ghJSONField(fields, "mergeable") || ghJSONField(fields, "mergeStateStatus")) {
			started.Add(1)
			<-ctx.Done()
			finished.Add(1)
			return nil, ctx.Err()
		}
		if name == "gh" && strings.HasPrefix(joined, "pr view") {
			return []byte(`{
				"number":9,"url":"https://github.com/acme/app/pull/9","title":"Ship feature",
				"state":"OPEN","isDraft":false,"reviewDecision":"APPROVED","headRefOid":"` + head + `",
				"headRefName":"feat","baseRefName":"main","baseRefOid":"` + base + `","body":"pr body",
				"author":{"login":"zoe"},"additions":1,"deletions":0,"changedFiles":1,"comments":[]
			}`), nil
		}
		return orig(ctx, dir, name, args...)
	}

	body := getPRDetail(t, srv, &started, &finished)
	if strings.Contains(body, "Merge status") || strings.Contains(body, ">CLEAN<") {
		t.Fatalf("inactive project rendered cached merge status: %s", body)
	}
}

func getPRDetail(t *testing.T, srv *Server, started, finished *atomic.Int32) string {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, "/prs/acme/app/9?project=proj", nil)
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()
	req = req.WithContext(ctx)
	w := httptest.NewRecorder()
	done := make(chan struct{})
	go func() {
		srv.Handler().ServeHTTP(w, req)
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		cancel()
		t.Fatal("PR detail handler blocked on merge status")
	}
	if w.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
	}
	if started.Load() != 0 || finished.Load() != 0 {
		t.Fatalf("merge-status calculation started=%d finished=%d", started.Load(), finished.Load())
	}
	return w.Body.String()
}

func ghJSONFields(args []string) string {
	for i := range args {
		if args[i] == "--json" && i+1 < len(args) {
			return args[i+1]
		}
	}
	return ""
}

func ghJSONField(fields, name string) bool {
	for f := range strings.SplitSeq(fields, ",") {
		if strings.TrimSpace(f) == name {
			return true
		}
	}
	return false
}
