package web

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/acoshift/grokwork/internal/bot"
	"github.com/acoshift/grokwork/internal/config"
	"github.com/acoshift/grokwork/internal/history"
	"github.com/acoshift/grokwork/internal/sessionstore"
	"github.com/acoshift/grokwork/internal/timeline"
)

func TestWebAPISessionFiles(t *testing.T) {
	srv, _, dir := testServer(t)
	file := func(name, body string) string {
		t.Helper()
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		return path
	}
	if err := srv.history.AppendFiles("thread-99", history.Turn{Prompt: "look", Response: "ok", Status: "done", Project: "proj"}, []history.File{
		{Path: file("shot.png", "png-bytes"), Name: "shot.png", ContentType: "image/png"},
		{Path: file("logo.svg", "<svg onload=alert(1)>"), Name: "logo.svg", ContentType: "image/svg+xml"},
		{Path: file("page.html", "<script>alert(1)</script>"), Name: "page.html", ContentType: "text/html"},
	}); err != nil {
		t.Fatal(err)
	}
	done, err := srv.history.PutArtifact("thread-99", history.File{Path: file("report.xlsx", "sheet-bytes"), Name: "report.xlsx", ContentType: "application/vnd.ms-excel"})
	if err != nil {
		t.Fatal(err)
	}
	if err := srv.history.Append("thread-99", history.Turn{Prompt: "export", Status: "done", Project: "proj", Artifacts: []history.Attachment{done}}); err != nil {
		t.Fatal(err)
	}
	live, err := srv.history.PutArtifact("thread-99", history.File{Path: file("live.xlsx", "live-sheet"), Name: "live.xlsx", ContentType: "application/vnd.ms-excel"})
	if err != nil {
		t.Fatal(err)
	}
	if err := bot.SeedActiveRunForTest(srv.bot, "thread-99", "proj", "p", ""); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { bot.FinishRunForTest(srv.bot, "thread-99") })
	bot.PublishRunAttachmentsForTest(srv.bot, "thread-99", []string{file("live.txt", "live-file")})
	bot.PublishRunArtifactForTest(srv.bot, "thread-99", live)

	turn := webAPIOpen(srv).get(t, "/sessions/thread-99").want(t, 200).body["turnCount"].(float64) - 1
	const at = "/sessions/thread-99"
	files := at + fmt.Sprintf("/turns/%.0f/files/", turn)
	for path, want := range map[string]string{
		files + "shot.png":            "png-bytes",
		files + "logo.svg":            "<svg onload=alert(1)>",
		files + "page.html":           "<script>alert(1)</script>",
		at + "/artifacts/report.xlsx": "sheet-bytes",
		at + "/artifacts/live.xlsx":   "live-sheet",
		at + "/run/files/live.txt":    "live-file",
	} {
		w := webAPIReq(t, srv, "GET", path, "", "", "")
		if w.Code != 200 || w.Body.String() != want {
			t.Errorf("%s: %d %s", path, w.Code, w.Body)
			continue
		}
		// They came from outside, and here they are served next to the session cookie.
		h := w.Header()
		if h.Get("X-Content-Type-Options") != "nosniff" || !strings.HasPrefix(h.Get("Content-Disposition"), "attachment") || !strings.Contains(h.Get("Content-Security-Policy"), "sandbox") {
			t.Errorf("%s: headers=%v", path, h)
		}
	}
	for _, path := range []string{
		files + "missing.bin", at + "/turns/1/files/shot.png", at + "/turns/99/files/shot.png", at + "/turns/0/files/shot.png",
		"/sessions/no-such/turns/1/files/shot.png", at + "/artifacts/other.xlsx", at + "/run/files/other.txt", at + "/artifacts/..%2F..%2Fsessions.json",
	} {
		webAPIOpen(srv).get(t, path).want(t, 404)
	}
}

func TestWebAPISessionLiveTurn(t *testing.T) {
	srv, _, _ := testServer(t)
	c := webAPIOpen(srv)
	if got := c.get(t, "/sessions/thread-99/live").want(t, 200); got.body["running"] != false || got.body["prompt"] != nil {
		t.Fatalf("idle=%s", got.raw)
	}
	if err := bot.SeedActiveRunForTest(srv.bot, "thread-99", "proj", "please stream this turn", "Here is the live reply so far"); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { bot.FinishRunForTest(srv.bot, "thread-99") })
	got := c.get(t, "/sessions/thread-99/live").want(t, 200)
	if got.body["running"] != true || got.str("prompt") != "please stream this turn" || got.str("liveText") != "Here is the live reply so far" || got.str("activity") == "" {
		t.Fatalf("live=%s", got.raw)
	}
}

// The timeline is the only copy of what a stopped run wrote. It covers all
// runs of a session, so only the newest turn may take text from it.
func TestWebAPIStoppedRunKeepsItsOutput(t *testing.T) {
	srv, _, _ := testServer(t)
	c := webAPIOpen(srv)
	for _, turn := range []history.Turn{
		{Prompt: "first ask", Status: "cancelled", Error: "Cancelled"},
		{Prompt: "second ask", Status: "cancelled", Error: "Cancelled"},
	} {
		if err := srv.history.Append("thread-99", turn); err != nil {
			t.Fatal(err)
		}
	}
	if strings.Contains(c.get(t, "/sessions/thread-99").want(t, 200).raw, "SECOND RUN PARTIAL") {
		t.Fatal("text from nowhere")
	}
	if _, err := srv.bot.Events().Append("thread-99", timeline.KindTextBlock, timeline.TextBlock{Text: "SECOND RUN PARTIAL"}); err != nil {
		t.Fatal(err)
	}
	if got := c.get(t, "/sessions/thread-99").want(t, 200); strings.Count(got.raw, "SECOND RUN PARTIAL") != 1 {
		t.Fatalf("session=%s", got.raw)
	}
}

func TestWebAPICompletionUncommitted(t *testing.T) {
	for _, tc := range []struct {
		name string
		diff bot.DiffSummary
		want bool
	}{
		{"committed", bot.DiffSummary{FileCount: 3, HasCommits: true}, false},
		{"only an untracked leftover", bot.DiffSummary{HasCommits: true, Dirty: true, NameStatus: []string{"M\tapi/a.go", "?\treports/"}}, false},
		{"a changed file", bot.DiffSummary{Dirty: true, DirtyStat: "app.go | 2 ++", NameStatus: []string{"M\tapp.go"}}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv, _, _ := testServer(t)
			c := webAPIOpen(srv)
			if got := c.get(t, "/sessions/thread-99").want(t, 200); got.body["completion"] != nil {
				t.Fatalf("completion without a record: %s", got.raw)
			}
			if _, err := srv.bot.Events().Append("thread-99", timeline.KindCompletion, bot.CompletionCardInput{Status: "Done", Project: "proj", Diff: tc.diff}); err != nil {
				t.Fatal(err)
			}
			done, _ := c.get(t, "/sessions/thread-99").want(t, 200).body["completion"].(map[string]any)
			if done["uncommitted"] != tc.want {
				t.Fatalf("completion=%v", done)
			}
		})
	}
}

// A merge brings the checkout up to date; a merge that waits for a fix does not.
func TestWebAPIMergeFetches(t *testing.T) {
	for _, tc := range []struct {
		name    string
		blocked bool
	}{{"merged", false}, {"conflict", true}} {
		t.Run(tc.name, func(t *testing.T) {
			srv, cfg, _ := writeEnabledServer(t)
			remote, seed := testRemotePair(t)
			clone := t.TempDir()
			gitRun(t, clone, "clone", remote, ".")
			pointMergeProjectAt(cfg, clone)
			before := gitOut(t, clone, "rev-parse", "refs/remotes/origin/main")
			advanceRemote(t, seed)
			want := gitOut(t, seed, "rev-parse", "HEAD")
			if tc.blocked {
				want = before
				seedTrackedMerge(t, srv, "DIRTY", "CONFLICTING", "", "OPEN", false)
				srv.ghRunner = func(_ context.Context, _, _ string, args ...string) ([]byte, error) {
					joined := strings.Join(args, " ")
					switch {
					case strings.Contains(joined, "pulls/9/merge"):
						t.Error("merged a PR with conflicts")
					case strings.Contains(joined, "pr view"):
						return []byte(`{"number":9,"url":"https://github.com/acme/app/pull/9","title":"T","state":"OPEN","isDraft":false,"headRefOid":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","headRefName":"f","baseRefName":"main","body":"","author":{"login":"z"}}`), nil
					case strings.Contains(joined, "pr checks"):
						return []byte(`[{"name":"ci","state":"SUCCESS","bucket":"pass"}]`), nil
					}
					return nil, nil
				}
			}
			webAPIAs(t, srv, "admin-1", config.WebRoleAdmin).post(t, "/prs/acme/app/9/merge", map[string]any{"project": "proj", "method": "squash"}).want(t, 200)
			deadline := time.Now().Add(5 * time.Second)
			if tc.blocked {
				deadline = time.Now().Add(500 * time.Millisecond)
			}
			got := before
			for time.Now().Before(deadline) && (tc.blocked || got != want) {
				time.Sleep(20 * time.Millisecond)
				got = gitOut(t, clone, "rev-parse", "refs/remotes/origin/main")
			}
			if got != want {
				t.Fatalf("origin/main=%s want %s", got, want)
			}
		})
	}
}

func TestWebAPIIssueWorkState(t *testing.T) {
	srv := workflowServer(t)
	inner := srv.ghRunner
	srv.ghRunner = func(ctx context.Context, dir, name string, args ...string) ([]byte, error) {
		if name == "gh" && args[0] == "issue" && args[1] == "list" {
			return []byte(`[
				{"number":7,"url":"https://github.com/acme/api/issues/7","title":"Being fixed","state":"OPEN","author":{"login":"alice"},"labels":[],"body":"b","closedByPullRequestsReferences":[]},
				{"number":8,"url":"https://github.com/acme/api/issues/8","title":"Idle","state":"OPEN","author":{"login":"bob"},"labels":[],"body":"b","closedByPullRequestsReferences":[]}
			]`), nil
		}
		return inner(ctx, dir, name, args...)
	}
	fixing := sessionstore.Entry{Project: "proj", Label: sessionstore.LabelInProgress}
	for _, repo := range []string{"api", "app"} {
		fixing.UpsertIssue(sessionstore.TrackedIssue{Owner: "acme", Repo: repo, Number: 7, Keyword: sessionstore.IssueKeywordFixes})
	}
	seedSessions(t, srv, map[string]sessionstore.Entry{"w_fix": fixing})
	c := webAPIOpen(srv)
	for state, want := range map[string]string{"": "Being fixed,Idle", "active": "Being fixed,Idle", "all": "Being fixed,Idle", "fixing": "Being fixed", "open": "Idle"} {
		got := c.get(t, "/projects/proj/issues?owner=acme&repo=api&state="+state).want(t, 200)
		if titles := strings.Join(jsonStrings(got.rows("issues"), "title"), ","); titles != want {
			t.Errorf("state %q: %s want %s", state, titles, want)
		}
		for _, row := range got.rows("issues") {
			if (row["workState"] == bot.IssueWorkStateFixing) != (row["title"] == "Being fixed") {
				t.Errorf("state %q: %v", state, row)
			}
		}
	}
	one := c.get(t, "/projects/proj/issues/7?owner=acme&repo=app").want(t, 200)
	if one.str("workState") != bot.IssueWorkStateFixing || len(one.rows("sessions")) != 1 {
		t.Fatalf("issue=%s", one.raw)
	}
}

// The real listener: the pages' first calls, one change, and the event stream
// that tells an open page about the change.
func TestWebAppOverHTTP(t *testing.T) {
	srv, cfg, _ := testServer(t)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	served := make(chan error, 1)
	go func() { served <- srv.App().Serve(ln) }()
	t.Cleanup(func() {
		_ = srv.Shutdown()
		select {
		case <-served:
		case <-time.After(2 * time.Second):
			t.Error("the server did not stop while a stream was open")
		}
	})
	base := "http://" + ln.Addr().String()
	api := base + "/api/web/v1"
	client := &http.Client{Timeout: 5 * time.Second}
	for _, path := range []string{"/whoami", "/projects", "/ship", "/sessions", "/history/thread-99", "/config"} {
		res, err := client.Get(api + path)
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		if res.StatusCode != 200 {
			t.Fatalf("GET %s: %d", path, res.StatusCode)
		}
	}

	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, base+"/events", nil)
	if err != nil {
		t.Fatal(err)
	}
	stream, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer stream.Body.Close()
	if ct := stream.Header.Get("Content-Type"); stream.StatusCode != 200 || !strings.Contains(ct, "text/event-stream") {
		t.Fatalf("events: %d %s", stream.StatusCode, ct)
	}
	events := make(chan map[string]any, 64)
	go func() {
		defer close(events)
		sc := bufio.NewScanner(stream.Body)
		sc.Buffer(nil, 1<<20)
		for sc.Scan() {
			if data, ok := strings.CutPrefix(sc.Text(), "data: "); ok {
				var ev map[string]any
				if json.Unmarshal([]byte(data), &ev) == nil {
					events <- ev
				}
			}
		}
	}()
	next := func(domain string) map[string]any {
		t.Helper()
		timeout := time.After(10 * time.Second)
		for {
			select {
			case ev, ok := <-events:
				if !ok {
					t.Fatalf("the stream ended before %q", domain)
				}
				if ev["domain"] == domain {
					return ev
				}
			case <-timeout:
				t.Fatalf("no %q event", domain)
			}
		}
	}
	revs, _ := next("hello")["revs"].(map[string]any)
	for _, domain := range []string{"dashboard", "ship", "cases", "history", "worktrees", "config"} {
		if rev, _ := revs[domain].(string); rev == "" {
			t.Errorf("hello has no %s revision: %v", domain, revs)
		}
	}

	change, err := http.NewRequestWithContext(t.Context(), http.MethodPost, api+"/config/project-members-add", strings.NewReader(`{"project":"proj","userId":"live-user"}`))
	if err != nil {
		t.Fatal(err)
	}
	change.Header.Set("Content-Type", "application/json")
	change.Header.Set("X-CSRF-Token", webAPIOpenCSRF)
	res, err := client.Do(change)
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != 200 || !cfg.AccessAllowed("proj", "live-user") {
		t.Fatalf("config change: %d", res.StatusCode)
	}
	next("config")
	if raw, err := os.ReadFile(cfg.ConfigPath); err != nil || !strings.Contains(string(raw), "live-user") {
		t.Fatalf("not saved: %v", err)
	}
}
