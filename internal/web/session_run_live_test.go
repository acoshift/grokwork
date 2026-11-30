package web

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/acoshift/grokwork/internal/bot"
	"github.com/acoshift/grokwork/internal/history"
	"github.com/acoshift/grokwork/internal/sessionstore"
)

func TestSessionRunPartialSkipsHistoryGet(t *testing.T) {
	srv, cfg, _ := testServer(t)
	h := srv.Handler()

	const sealed = "sealed-turn-sentence-live-refresh"
	if err := srv.history.Append("thread-99", history.Turn{
		User: "alice#0", Prompt: "one more sealed turn",
		Response: sealed, Status: "done", Project: "proj",
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := srv.history.List(); err != nil {
		t.Fatal(err)
	}

	before := srv.history.GetCalls()
	sealedBody := getSessionPartial(t, h, "/partials/sessions/thread-99")
	if !strings.Contains(sealedBody, sealed) {
		t.Fatalf("sealed partial missing sentence:\n%s", sealedBody)
	}
	if srv.history.GetCalls() <= before {
		t.Fatalf("sealed partial history.Get calls %d -> %d", before, srv.history.GetCalls())
	}

	if err := os.WriteFile(filepath.Join(cfg.DataDir, "history", "thread-99.json"), []byte("not-json"), 0o644); err != nil {
		t.Fatal(err)
	}
	tlPath := filepath.Join(cfg.DataDir, "timeline", "thread-99.jsonl")
	if err := os.MkdirAll(filepath.Dir(tlPath), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(tlPath, []byte("not-a-timeline"), 0o644); err != nil {
		t.Fatal(err)
	}

	if err := bot.SeedActiveRunForTest(srv.bot, "thread-99", "proj", "live-prompt-xyz", "live-text-xyz"); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { bot.FinishRunForTest(srv.bot, "thread-99") })

	calls := srv.history.GetCalls()
	body := getSessionPartial(t, h, "/partials/sessions/thread-99/run")
	if got := srv.history.GetCalls(); got != calls {
		t.Fatalf("run partial history.Get calls %d -> %d", calls, got)
	}
	for _, want := range []string{
		"live-text-xyz",
		"#5",
		`id="session-run"`,
		`id="live-stream-body"`,
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("run partial missing %q:\n%s", want, body)
		}
	}
	if strings.Contains(body, sealed) {
		t.Fatal("run partial included sealed sentence")
	}
	if !strings.Contains(body, ">0s<") && !strings.Contains(body, ">1s<") {
		t.Fatalf("run partial elapsed is neither 0s nor 1s:\n%s", body)
	}
}

func TestSessionRunPartialIdleWhileOtherRun(t *testing.T) {
	srv, cfg, _ := testServer(t)
	h := srv.Handler()

	if err := srv.sessions.Set("thread-idle-1", sessionstore.Entry{
		Project: "proj",
		Goal:    "sitting idle",
	}); err != nil {
		t.Fatal(err)
	}
	const sealed = "idle-sealed-sentence"
	if err := srv.history.Append("thread-idle-1", history.Turn{
		User: "alice#0", Prompt: "idle ask",
		Response: sealed, Status: "done", Project: "proj",
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := srv.history.List(); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cfg.DataDir, "history", "thread-idle-1.json"), []byte("corrupt-idle"), 0o644); err != nil {
		t.Fatal(err)
	}

	const otherLive = "thread-99-live-text-xyz"
	if err := bot.SeedActiveRunForTest(srv.bot, "thread-99", "proj", "other-prompt-xyz", otherLive); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { bot.FinishRunForTest(srv.bot, "thread-99") })

	calls := srv.history.GetCalls()
	body := getSessionPartial(t, h, "/partials/sessions/thread-idle-1/run")
	if got := srv.history.GetCalls(); got != calls {
		t.Fatalf("idle run partial history.Get calls %d -> %d", calls, got)
	}
	if strings.Contains(body, sealed) {
		t.Fatal("idle run partial included sealed sentence")
	}
	if strings.Contains(body, otherLive) {
		t.Fatal("idle run partial included another thread's live text")
	}
	if strings.Contains(body, `id="turn-live"`) {
		t.Fatal("idle session rendered a live turn")
	}
	// session_run prints the next turn number only while this thread is
	// RunBusy, so an idle partial has no #N. The cached count (one sealed
	// turn → #2) is checked once this thread has its own run, file still
	// corrupt, with the other run still active.
	const ownLive = "idle-own-live-text-xyz"
	if err := bot.SeedActiveRunForTest(srv.bot, "thread-idle-1", "proj", "idle-own-prompt-xyz", ownLive); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { bot.FinishRunForTest(srv.bot, "thread-idle-1") })

	calls = srv.history.GetCalls()
	body = getSessionPartial(t, h, "/partials/sessions/thread-idle-1/run")
	if got := srv.history.GetCalls(); got != calls {
		t.Fatalf("own-run partial history.Get calls %d -> %d", calls, got)
	}
	for _, want := range []string{"#2", ownLive, `id="session-run"`, `id="live-stream-body"`} {
		if !strings.Contains(body, want) {
			t.Fatalf("own-run partial missing %q:\n%s", want, body)
		}
	}
	for _, ban := range []string{sealed, otherLive} {
		if strings.Contains(body, ban) {
			t.Fatalf("own-run partial included %q:\n%s", ban, body)
		}
	}
}

func getSessionPartial(t *testing.T, h http.Handler, path string) string {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, path, nil)
	req.Header.Set("HX-Request", "true")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("%s status=%d body=%s", path, w.Code, w.Body.String())
	}
	return w.Body.String()
}
