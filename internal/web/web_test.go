package web

import (
	"bufio"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/acoshift/grokwork/internal/bot"
	"github.com/acoshift/grokwork/internal/config"
	"github.com/acoshift/grokwork/internal/history"
	"github.com/acoshift/grokwork/internal/sessionstore"
)

func testServer(t *testing.T) (*Server, *config.Config, string) {
	t.Helper()
	dir := t.TempDir()
	proj := filepath.Join(dir, "proj")
	if err := os.MkdirAll(proj, 0o755); err != nil {
		t.Fatal(err)
	}
	// /config/skills renders the table only when discovery finds a package.
	// Seed one under the fixture project so the page markers do not depend
	// on whatever skills happen to be installed on the host.
	skillDir := filepath.Join(proj, ".grok", "skills", "demo")
	if err := os.MkdirAll(skillDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(skillDir, "SKILL.md"), []byte("---\nname: demo\ndescription: fixture skill\n---\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	cfgPath := filepath.Join(dir, "config.json")
	cfg := &config.Config{
		Model:           "grok-4.5",
		DiscordToken:    "tok",
		DiscordClientID: "424242424242424242",
		Projects: config.ProjectsMap{
			"proj": {Path: proj, AllowedUserIDs: []string{"u0"}},
		},
		Channels:   map[string]string{"ch": "proj"},
		GrokBin:    "grok",
		MaxTurns:   40,
		TimeoutMs:  1000,
		HTTPListen: "127.0.0.1:0",
		ConfigPath: cfgPath,
		DataDir:    filepath.Join(dir, "data"),
	}
	if err := cfg.Save(); err != nil {
		t.Fatal(err)
	}
	store, err := sessionstore.New(cfg.DataDir)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Set("thread-99", sessionstore.Entry{
		SessionID: "sess-99",
		Project:   "proj",
		LastUser:  "alice#0",
		Goal:      "please fix the flaky test",
	}); err != nil {
		t.Fatal(err)
	}
	hist, err := history.New(cfg.DataDir)
	if err != nil {
		t.Fatal(err)
	}
	if err := hist.Append("thread-99", history.Turn{
		User: "alice#0", Prompt: "please fix the flaky test",
		Response: "I fixed it by waiting for the race.", Status: "done", Project: "proj",
	}); err != nil {
		t.Fatal(err)
	}
	if err := hist.Append("thread-99", history.Turn{
		User: "alice#0", Prompt: "ship a PR",
		Response: "Opened https://example.com/pr/1", Status: "done", Project: "proj",
	}); err != nil {
		t.Fatal(err)
	}
	if err := hist.Append("thread-99", history.Turn{
		User: "alice#0", Prompt: "do a huge refactor",
		Response: "Working…", Status: "error", ExitCode: 1,
		Error: "Reached max turns before a final reply", Project: "proj",
	}); err != nil {
		t.Fatal(err)
	}
	b := bot.New(cfg, store, hist)
	stopBotOnCleanup(t, b)
	return New(cfg, store, hist, b), cfg, dir
}

func stopBotOnCleanup(t *testing.T, b *bot.Bot) {
	t.Helper()
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		b.Stop(ctx)
	})
}

func TestSessionsActiveRecency(t *testing.T) {
	now := time.Date(2026, 7, 24, 12, 0, 0, 0, time.UTC)
	rows := []history.Summary{
		{ThreadID: "open-old", Label: "open", UpdatedAt: "2026-06-01T00:00:00Z"},
		{ThreadID: "done-fresh", Label: "done", UpdatedAt: "2026-07-24T02:00:00Z"},
		{ThreadID: "done-stale", Label: "done", UpdatedAt: "2026-07-23T02:00:00Z"},
		{ThreadID: "abandoned-fresh", Label: "abandoned", UpdatedAt: "2026-07-24T11:00:00Z"},
		{ThreadID: "abandoned-stale", Label: "abandoned", UpdatedAt: "2026-07-20T00:00:00Z"},
		{ThreadID: "case-fresh", Mode: "case", Phase: "closed", Label: "blocked", UpdatedAt: "2026-07-24T00:00:00Z"},
		{ThreadID: "case-stale", Mode: "case", Phase: "closed", Label: "blocked", UpdatedAt: "2026-07-22T00:00:00Z"},
		{ThreadID: "done-notime", Label: "done"},
		// Shipped work: all PRs terminal but label still needs_review (no auto-done).
		{ThreadID: "merged-fresh", Label: "needs_review", AllPRsTerminal: true, UpdatedAt: "2026-07-24T10:00:00Z"},
		{ThreadID: "merged-stale", Label: "needs_review", AllPRsTerminal: true, UpdatedAt: "2026-07-20T00:00:00Z"},
		// Live run on a fully-merged unit still counts as active.
		{ThreadID: "merged-running", Label: "needs_review", AllPRsTerminal: true, Running: true, UpdatedAt: "2026-07-01T00:00:00Z"},
		// Open case with terminal PRs is still in flight (phase lifecycle owns it).
		{ThreadID: "case-pr-old", Mode: "case", Phase: "fixing", Label: "needs_review", AllPRsTerminal: true, UpdatedAt: "2026-06-01T00:00:00Z"},
		// History-only (no session overlay → empty Label): not in-flight.
		{ThreadID: "hist-fresh", UpdatedAt: "2026-07-24T11:30:00Z"},
		{ThreadID: "hist-stale", UpdatedAt: "2026-06-01T00:00:00Z"},
	}
	ids := func(rows []history.Summary) string {
		out := make([]string, 0, len(rows))
		for _, r := range rows {
			out = append(out, r.ThreadID)
		}
		return strings.Join(out, " ")
	}

	// Active: true in-flight regardless of age; settled only within 24h;
	// live Running always; settled-without-timestamp never.
	got := ids(filterSessionRows(rows, sessionFilters{State: "active"}, now))
	if want := "open-old done-fresh abandoned-fresh case-fresh merged-fresh merged-running case-pr-old hist-fresh"; got != want {
		t.Fatalf("active: got %q want %q", got, want)
	}
	// All: everything, any age.
	got = ids(filterSessionRows(rows, sessionFilters{State: "all"}, now))
	if got != ids(rows) {
		t.Fatalf("all: got %q want every row", got)
	}
	// Explicit label filters are age-independent…
	got = ids(filterSessionRows(rows, sessionFilters{State: "done"}, now))
	if want := "done-fresh done-stale done-notime"; got != want {
		t.Fatalf("done: got %q want %q", got, want)
	}
	// …and closed cases match only "closed" (frozen label never leaks).
	got = ids(filterSessionRows(rows, sessionFilters{State: "closed"}, now))
	if want := "case-fresh case-stale"; got != want {
		t.Fatalf("closed: got %q want %q", got, want)
	}
	got = ids(filterSessionRows(rows, sessionFilters{State: "blocked"}, now))
	if got != "" {
		t.Fatalf("blocked: got %q want no rows", got)
	}
	// needs_review still lists shipped units (label filter ≠ Active).
	got = ids(filterSessionRows(rows, sessionFilters{State: "needs_review"}, now))
	if want := "merged-fresh merged-stale merged-running case-pr-old"; got != want {
		t.Fatalf("needs_review: got %q want %q", got, want)
	}
	// History-only defaults to open for the open label filter.
	got = ids(filterSessionRows(rows, sessionFilters{State: "open"}, now))
	if want := "open-old hist-fresh hist-stale"; got != want {
		t.Fatalf("open: got %q want %q", got, want)
	}

	owned := []history.Summary{
		{ThreadID: "mine-own", OwnerID: "u-me", Label: "open"},
		{ThreadID: "mine-co", OwnerID: "u-them", CoOwnerIDs: []string{"u-other", "u-me"}, Label: "open"},
		{ThreadID: "theirs", OwnerID: "u-them", Label: "open"},
		{ThreadID: "unowned", Label: "open"},
	}
	got = ids(filterSessionRows(owned, sessionFilters{State: "all", Owner: sessionOwnerMine, ViewerID: "u-me"}, now))
	if want := "mine-own mine-co"; got != want {
		t.Fatalf("mine: got %q want %q", got, want)
	}
	got = ids(filterSessionRows(owned, sessionFilters{State: "all", Owner: sessionOwnerMine}, now))
	if got != "" {
		t.Fatalf("mine without viewer: got %q want no rows", got)
	}
	got = ids(filterSessionRows(owned, sessionFilters{State: "all"}, now))
	if got != ids(owned) {
		t.Fatalf("anyone: got %q want every row", got)
	}
}

// syncRecorder serializes access to an httptest.ResponseRecorder.
//
// ResponseRecorder is not safe for concurrent use, and an SSE handler keeps
// writing for as long as the stream is open. A test that polls Body.String() to
// wait for the first event therefore races every Write in the handler goroutine
// — which is what -race reported against TestSSE.
//
// It must implement http.Flusher by type assertion rather than relying on
// http.ResponseController: Server.sse does `flusher, ok := w.(http.Flusher)` and
// gives up when that fails, so a wrapper without Flush would silently change
// what this test exercises.
type syncRecorder struct {
	mu  sync.Mutex
	rec *httptest.ResponseRecorder
}

func newSyncRecorder() *syncRecorder {
	return &syncRecorder{rec: httptest.NewRecorder()}
}

// Header is unguarded: the handler sets headers before starting the write loop,
// and the test only reads them after <-done.
func (s *syncRecorder) Header() http.Header { return s.rec.Header() }

func (s *syncRecorder) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.rec.Write(p)
}

func (s *syncRecorder) WriteHeader(code int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.rec.WriteHeader(code)
}

func (s *syncRecorder) Flush() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.rec.Flush()
}

func (s *syncRecorder) body() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.rec.Body.String()
}

func (s *syncRecorder) code() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.rec.Code
}

func TestSSE(t *testing.T) {
	srv, _, _ := testServer(t)
	h := srv.Handler()

	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()

	req := httptest.NewRequest(http.MethodGet, "/events", nil).WithContext(ctx)
	w := newSyncRecorder()
	done := make(chan struct{})
	go func() {
		defer close(done)
		h.ServeHTTP(w, req)
	}()

	deadline := time.Now().Add(2 * time.Second)
	var body string
	for time.Now().Before(deadline) {
		body = w.body()
		if strings.Contains(body, "data:") {
			cancel()
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	<-done

	ct := w.Header().Get("Content-Type")
	if !strings.Contains(ct, "text/event-stream") {
		t.Fatalf("Content-Type=%q", ct)
	}
	if w.code() != http.StatusOK {
		t.Fatalf("status=%d", w.code())
	}

	var payload string
	sc := bufio.NewScanner(strings.NewReader(body))
	for sc.Scan() {
		line := sc.Text()
		if strings.HasPrefix(line, "data: ") {
			payload = strings.TrimPrefix(line, "data: ")
			break
		}
	}
	if payload == "" {
		t.Fatalf("no data event in body: %q", body)
	}
	var hello struct {
		Domain string `json:"domain"`
		Revs   *struct {
			Dashboard string `json:"dashboard"`
			Ship      string `json:"ship"`
			Cases     string `json:"cases"`
			History   string `json:"history"`
			Worktrees string `json:"worktrees"`
			Config    string `json:"config"`
		} `json:"revs"`
		bot.StatusSnapshot
	}
	if err := json.Unmarshal([]byte(payload), &hello); err != nil {
		t.Fatalf("unmarshal payload %q: %v", payload, err)
	}
	if hello.Domain != "hello" {
		t.Fatalf("expected domain=hello got %q", hello.Domain)
	}
	if hello.SessionCount < 1 {
		t.Fatalf("expected sessionCount>=1 got %+v", hello.StatusSnapshot)
	}
	if hello.ProjectCount < 1 {
		t.Fatalf("expected projectCount>=1 got %+v", hello.StatusSnapshot)
	}
	if hello.Time.IsZero() {
		t.Fatal("time zero in SSE payload")
	}
	if hello.Revs == nil {
		t.Fatal("hello missing revs for reconnect catch-up")
	}
	if hello.Revs.Dashboard == "" || hello.Revs.Ship == "" || hello.Revs.Cases == "" ||
		hello.Revs.History == "" || hello.Revs.Worktrees == "" || hello.Revs.Config == "" {
		t.Fatalf("hello revs incomplete: %+v", hello.Revs)
	}
}
