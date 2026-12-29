package web

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/acoshift/grokwork/internal/clickup"
	"github.com/acoshift/grokwork/internal/config"
	"github.com/acoshift/grokwork/internal/linear"
	"github.com/acoshift/grokwork/internal/sessionstore"
)

const (
	userAPICoverOK   = "ok"
	userAPICoverGate = "gate"
)

// userAPIUncoveredRoutes are the /api/user/v1 routes that had no Bearer test
// on 3411e5e. Each call uses a gl_ token. want is ok (2xx) or gate (403/404).
var userAPIUncoveredRoutes = []struct {
	method, path, body, token, want string
}{
	{http.MethodDelete, "/devices/phone-cover/live-activity", "", "member", userAPICoverOK},
	{http.MethodGet, "/projects/proj/today", "", "member", userAPICoverOK},
	{http.MethodGet, "/history", "", "member", userAPICoverOK},
	{http.MethodGet, "/projects/proj/spend", "", "member", userAPICoverOK},
	{http.MethodGet, "/projects/proj/sessions", "", "member", userAPICoverOK},
	{http.MethodPost, "/sessions/w_cover/verify", `{}`, "member", userAPICoverGate},
	{http.MethodPost, "/sessions/w_cover/ship", `{}`, "member", userAPICoverGate},
	{http.MethodPost, "/sessions/w_cover/goal", `{"goal":"cover"}`, "member", userAPICoverGate},
	{http.MethodPost, "/sessions/w_cover/watch", `{}`, "member", userAPICoverOK},
	{http.MethodPost, "/sessions/w_cover/unwatch", `{}`, "member", userAPICoverOK},
	{http.MethodGet, "/sessions/w_cover/turns/1/files/note.txt", "", "member", userAPICoverGate},
	{http.MethodGet, "/sessions/w_cover/run/files/note.txt", "", "member", userAPICoverGate},
	{http.MethodGet, "/sessions/w_cover/artifacts/note.txt", "", "member", userAPICoverGate},
	{http.MethodGet, "/cases", "", "member", userAPICoverOK},
	{http.MethodPost, "/sessions/w_cover/case/reopen", `{}`, "member", userAPICoverGate},
	{http.MethodPost, "/sessions/w_cover/case/link", `{"key":"PROJ-2"}`, "member", userAPICoverGate},
	{http.MethodPost, "/sessions/w_cover/case/unlink", `{"key":"PROJ-2"}`, "member", userAPICoverGate},
	{http.MethodGet, "/agent-chats", "", "member", userAPICoverGate},
	{http.MethodPost, "/projects/proj/agent/cancel", `{}`, "member", userAPICoverGate},
	{http.MethodPost, "/projects/proj/agent/queue/remove", `{}`, "member", userAPICoverGate},
	{http.MethodGet, "/projects/proj/issues", "", "member", userAPICoverOK},
	{http.MethodGet, "/projects/proj/issues/1", "", "member", userAPICoverOK},
	{http.MethodPost, "/projects/proj/issues", `{"kind":"bug","title":"t","body":"b"}`, "member", userAPICoverGate},
	{http.MethodPost, "/projects/proj/issues/1/comments", `{"body":"b"}`, "member", userAPICoverGate},
	{http.MethodPost, "/projects/proj/issues/1/close", `{}`, "member", userAPICoverGate},
	{http.MethodPost, "/projects/proj/issues/1/fix", `{}`, "member", userAPICoverGate},
	{http.MethodPost, "/projects/proj/issues/1/implement", `{}`, "member", userAPICoverGate},
	{http.MethodPost, "/projects/proj/issues/1/plan", `{}`, "member", userAPICoverGate},
	{http.MethodPost, "/projects/proj/issues/1/items/start", `{}`, "member", userAPICoverGate},
	{http.MethodGet, "/projects/proj/linear", "", "member", userAPICoverOK},
	{http.MethodGet, "/projects/proj/linear/ENG-1", "", "member", userAPICoverOK},
	{http.MethodPost, "/projects/proj/linear/ENG-1/fix", `{}`, "member", userAPICoverGate},
	{http.MethodGet, "/projects/proj/clickup", "", "member", userAPICoverOK},
	{http.MethodGet, "/projects/proj/clickup/abc", "", "member", userAPICoverOK},
	{http.MethodPost, "/projects/proj/clickup/abc/fix", `{}`, "member", userAPICoverGate},
	{http.MethodPost, "/projects/proj/errors/sentry/err-1/investigate", `{}`, "member", userAPICoverGate},
	{http.MethodGet, "/projects/proj/ship", "", "member", userAPICoverOK},
	{http.MethodGet, "/projects/proj/reviews", "", "member", userAPICoverOK},
	{http.MethodGet, "/prs/acme/app/1", "", "member", userAPICoverOK},
	{http.MethodPost, "/prs/acme/app/1/comments", `{"body":"b"}`, "member", userAPICoverGate},
	{http.MethodPost, "/prs/acme/app/1/close", `{}`, "member", userAPICoverGate},
	{http.MethodPost, "/prs/acme/app/1/agent-review", `{}`, "member", userAPICoverGate},
	{http.MethodPost, "/prs/acme/app/1/quick-review", `{}`, "member", userAPICoverGate},
	{http.MethodPost, "/prs/acme/app/1/fix-findings", `{}`, "member", userAPICoverGate},
	{http.MethodPost, "/prs/acme/app/1/address-ci", `{}`, "member", userAPICoverGate},
	{http.MethodPost, "/prs/acme/app/1/address-review", `{}`, "member", userAPICoverGate},
	{http.MethodPost, "/prs/acme/app/1/ask", `{"prompt":"why?"}`, "member", userAPICoverGate},
	{http.MethodPost, "/prs/acme/app/1/resolve-conflicts", `{}`, "member", userAPICoverGate},
	{http.MethodPost, "/prs/acme/app/1/merge/cancel", `{}`, "member", userAPICoverGate},
	{http.MethodGet, "/projects/proj/commits/SHA/diff", "", "member", userAPICoverOK},
	{http.MethodPost, "/projects/proj/commits/fetch", `{}`, "member", userAPICoverOK},
	{http.MethodPost, "/projects/proj/commits/SHA/review", `{}`, "member", userAPICoverGate},
	{http.MethodPost, "/projects/missing/commits/cherrypick", `{"target":"staging","sha":"SHA"}`, "member", userAPICoverGate},
	{http.MethodPost, "/projects/missing/commits/force-push", `{"target":"staging","sha":"SHA"}`, "member", userAPICoverGate},
	{http.MethodGet, "/projects/proj/cherrypick/job-1", "", "member", userAPICoverGate},
	{http.MethodPost, "/projects/proj/cherrypick/job-1/file", `{"path":"README"}`, "member", userAPICoverGate},
	{http.MethodPost, "/projects/proj/cherrypick/job-1/ours", `{}`, "member", userAPICoverGate},
	{http.MethodPost, "/projects/proj/cherrypick/job-1/theirs", `{}`, "member", userAPICoverGate},
	{http.MethodPost, "/projects/proj/cherrypick/job-1/continue", `{}`, "member", userAPICoverGate},
	{http.MethodPost, "/projects/proj/cherrypick/job-1/abort", `{}`, "member", userAPICoverGate},
	{http.MethodPost, "/projects/proj/cherrypick/job-1/suggest", `{}`, "member", userAPICoverGate},
	{http.MethodPost, "/projects/proj/code/fetch", `{}`, "member", userAPICoverOK},
	{http.MethodGet, "/projects/proj/deploys/run-1/log", "", "member", userAPICoverGate},
	{http.MethodPost, "/projects/proj/deploys", `{"env":"staging"}`, "member", userAPICoverGate},
	{http.MethodPost, "/projects/proj/deploys/run-1/cancel", `{}`, "member", userAPICoverGate},
	{http.MethodPost, "/projects/proj/deploys/run-1/redeploy", `{}`, "member", userAPICoverGate},
	{http.MethodGet, "/projects/proj/actions/runs/1", "", "member", userAPICoverOK},
	{http.MethodPost, "/projects/proj/actions/dispatch", `{"workflow":"ci.yml","ref":"main"}`, "member", userAPICoverGate},
	{http.MethodGet, "/projects/proj/checks", "", "member", userAPICoverOK},
	{http.MethodGet, "/projects/proj/checks-file", "", "member", userAPICoverOK},
	{http.MethodPost, "/projects/proj/checks-file", `{}`, "member", userAPICoverGate},
	{http.MethodGet, "/projects/proj/checks/c_0123456789abcdef", "", "member", userAPICoverGate},
	{http.MethodGet, "/projects/proj/checks/c_0123456789abcdef/log", "", "member", userAPICoverGate},
	{http.MethodPost, "/projects/proj/checks/c_0123456789abcdef/stop", `{}`, "member", userAPICoverGate},
	{http.MethodPost, "/prs/acme/app/1/checks", `{}`, "member", userAPICoverGate},
	{http.MethodGet, "/projects/proj/schedules", "", "member", userAPICoverOK},
	{http.MethodPost, "/projects/proj/schedules", `{"name":"n"}`, "member", userAPICoverGate},
	{http.MethodPost, "/projects/proj/schedules/sch_1", `{"name":"n"}`, "member", userAPICoverGate},
	{http.MethodPost, "/projects/proj/schedules/sch_1/pause", `{}`, "member", userAPICoverGate},
	{http.MethodPost, "/projects/proj/schedules/sch_1/resume", `{}`, "member", userAPICoverGate},
	{http.MethodPost, "/projects/proj/schedules/sch_1/run", `{}`, "member", userAPICoverGate},
	{http.MethodPost, "/projects/proj/schedules/sch_1/delete", `{}`, "member", userAPICoverGate},
	{http.MethodGet, "/projects/proj/memory", "", "member", userAPICoverOK},
	{http.MethodGet, "/projects/proj/memory/note", "", "member", userAPICoverGate},
	{http.MethodGet, "/projects/proj/memory-suggestions", "", "member", userAPICoverOK},
	{http.MethodPost, "/projects/proj/memory-suggestions", `{}`, "member", userAPICoverGate},
	{http.MethodPost, "/projects/proj/memory-suggestions/sg_1/keep", `{"name":"n","description":"d","body":"b"}`, "member", userAPICoverGate},
	{http.MethodPost, "/projects/proj/memory-suggestions/sg_1/reject", `{}`, "member", userAPICoverGate},
	{http.MethodPost, "/projects/proj/memory/note", `{"description":"d","body":"b"}`, "member", userAPICoverOK},
	{http.MethodPost, "/projects/proj/memory/note/delete", `{"revision":1}`, "member", userAPICoverOK},
	{http.MethodPost, "/projects/proj/memory/note/restore", `{"revision":2}`, "member", userAPICoverOK},
	{http.MethodGet, "/projects/missing/files/download?path=missing.txt", "", "member", userAPICoverGate},
	{http.MethodPost, "/projects/proj/files/delete", `{"path":"missing.txt"}`, "member", userAPICoverGate},
	{http.MethodGet, "/projects/proj/worktrees", "", "member", userAPICoverOK},
	{http.MethodPost, "/worktrees/prune", `{"project":"proj","threadId":"w_cover"}`, "member", userAPICoverGate},
	{http.MethodPost, "/worktrees/prune-idle", `{}`, "member", userAPICoverGate},
	{http.MethodGet, "/config/api-tokens", "", "admin", userAPICoverOK},
	{http.MethodPost, "/config/api-tokens", `{"name":"cover"}`, "admin", userAPICoverOK},
	{http.MethodPost, "/config/api-tokens/revoke", `{"id":"missing"}`, "admin", userAPICoverGate},
	{http.MethodGet, "/projects/proj/folder", "", "member", userAPICoverGate},
	{http.MethodGet, "/projects/proj/folder/file?path=note.txt", "", "member", userAPICoverGate},
	{http.MethodGet, "/projects/proj/folder/history", "", "member", userAPICoverGate},
	{http.MethodGet, "/projects/proj/folder/diff?path=note.txt&id=1", "", "member", userAPICoverGate},
	{http.MethodPost, "/projects/proj/folder/upload", `{"path":"note.txt","content":"YQ=="}`, "admin", userAPICoverGate},
	{http.MethodPost, "/projects/proj/folder/delete", `{"path":"note.txt"}`, "admin", userAPICoverGate},
	{http.MethodPost, "/projects/proj/folder/restore", `{"path":"note.txt","id":"1"}`, "admin", userAPICoverGate},
}

func TestUserAPIUncoveredRoutesAnswerBearer(t *testing.T) {
	if len(userAPIUncoveredRoutes) != 106 {
		t.Fatalf("route table has %d entries, want 106", len(userAPIUncoveredRoutes))
	}
	f := newAuthFixture(t, func(cfg *config.Config) {
		pc := cfg.Projects["proj"]
		pc.GitHub = &config.ProjectGitHubConfig{Repos: []config.GitHubRepoRef{{Owner: "acme", Repo: "app"}}}
		cfg.Projects["proj"] = pc
	})
	enableUserAPI(t, f.cfg)
	if err := f.cfg.SetProjectLinear("proj", true, "ENG", "lin-key", false); err != nil {
		t.Fatal(err)
	}
	if err := f.cfg.SetProjectClickUp("proj", true, "123", "155", "DEV", "cu-key", false); err != nil {
		t.Fatal(err)
	}
	sha := initUserAPICoverRepo(t, f.cfg.Projects["proj"].Path)
	stubUserAPICoverTickets(t, f.srv)
	f.srv.ghRunner = func(_ context.Context, _, name string, args ...string) ([]byte, error) {
		if name == "gh" {
			joined := strings.Join(args, " ")
			switch {
			case strings.HasPrefix(joined, "issue list"), strings.HasPrefix(joined, "pr list"):
				return []byte("[]"), nil
			case strings.HasPrefix(joined, "issue view"):
				return []byte(`{"number":1,"title":"t","body":"b","state":"OPEN","url":"https://github.com/acme/app/issues/1"}`), nil
			case strings.HasPrefix(joined, "pr view"), strings.HasPrefix(joined, "pr diff"):
				return []byte(`{"number":1,"title":"t","body":"b","state":"OPEN","url":"https://github.com/acme/app/pull/1"}`), nil
			}
			return []byte("{}"), nil
		}
		cmd := exec.Command(name, args...)
		cmd.Dir = f.cfg.Projects["proj"].Path
		return cmd.Output()
	}
	if err := f.srv.sessions.Set("w_cover", sessionstore.Entry{
		Project: "proj", OwnerID: "member-1", Goal: "cover routes",
	}); err != nil {
		t.Fatal(err)
	}

	member := mintMemberLoginToken(t, f.srv)
	admin := mintAdminLoginToken(t, f.srv)
	tok := strings.Repeat("22", 32)
	if w := userAPIReq(t, f.srv, http.MethodPut, "/api/user/v1/devices/phone-cover", member, "", `{"apnsToken":"`+tok+`"}`); w.Code != http.StatusOK {
		t.Fatalf("register device status=%d body=%s", w.Code, w.Body.String())
	}

	seen := map[string]bool{}
	for _, rt := range userAPIUncoveredRoutes {
		path := strings.ReplaceAll(rt.path, "SHA", sha)
		full := "/api/user/v1" + path
		key := rt.method + " " + rt.path
		if seen[key] {
			t.Fatalf("duplicate route %s", key)
		}
		seen[key] = true

		bearer := member
		if rt.token == "admin" {
			bearer = admin
		}
		w := userAPIReq(t, f.srv, rt.method, full, bearer, "", rt.body)
		assertUserAPICovered(t, w, key, rt.want)
	}
}

func stubUserAPICoverTickets(t *testing.T, srv *Server) {
	t.Helper()
	issue := map[string]any{
		"id": "1", "identifier": "ENG-1", "title": "Lin fixture",
		"url": "https://linear.app/x/issue/ENG-1", "description": "d",
		"state": map[string]string{"name": "Todo"},
		"team":  map[string]string{"key": "ENG"},
	}
	srv.linearNew = func(apiKey string) *linear.Client {
		c := linear.New(apiKey)
		c.HTTP = &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
			payload := map[string]any{
				"data": map[string]any{
					"issues": map[string]any{"nodes": []map[string]any{issue}},
				},
			}
			raw, _ := json.Marshal(payload)
			return &http.Response{
				StatusCode: http.StatusOK,
				Body:       io.NopCloser(strings.NewReader(string(raw))),
				Header:     make(http.Header),
			}, nil
		})}
		return c
	}
	task := map[string]any{
		"id": "abc", "custom_id": "DEV-1", "name": "One", "url": "https://app.clickup.com/t/abc",
		"status": map[string]string{"status": "open"}, "markdown_description": "task text",
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/api/v2/list/155/task", func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"tasks": []any{task}})
	})
	mux.HandleFunc("/api/v2/task/", func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(task)
	})
	api := httptest.NewServer(mux)
	t.Cleanup(api.Close)
	srv.clickupNew = func(key string) *clickup.Client {
		c := clickup.New(key)
		c.Base, c.HTTP = api.URL, api.Client()
		return c
	}
}

func initUserAPICoverRepo(t *testing.T, dir string) string {
	t.Helper()
	run := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
		cmd.Env = append(os.Environ(),
			"GIT_AUTHOR_NAME=test", "GIT_AUTHOR_EMAIL=test@example.com",
			"GIT_COMMITTER_NAME=test", "GIT_COMMITTER_EMAIL=test@example.com",
		)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	run("init", "-b", "main")
	run("config", "user.name", "test")
	run("config", "user.email", "test@example.com")
	if err := os.WriteFile(filepath.Join(dir, "README"), []byte("hi\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	run("add", "README")
	run("commit", "-m", "init")
	out, err := exec.Command("git", "-C", dir, "rev-parse", "HEAD").Output()
	if err != nil {
		t.Fatal(err)
	}
	return strings.TrimSpace(string(out))
}

func assertUserAPICovered(t *testing.T, w *httptest.ResponseRecorder, key, want string) {
	t.Helper()
	code, body := w.Code, w.Body.String()
	if code == http.StatusUnauthorized {
		t.Errorf("%s bearer rejected: %s", key, body)
		return
	}
	if code >= 500 {
		t.Errorf("%s server error status=%d body=%s", key, code, body)
		return
	}
	if strings.Contains(body, "404 page not found") {
		t.Errorf("%s route missing: status=%d body=%s", key, code, body)
		return
	}
	switch want {
	case userAPICoverOK:
		if code < 200 || code > 299 {
			t.Errorf("%s status=%d want success body=%s", key, code, body)
			return
		}
	case userAPICoverGate:
		if code != http.StatusForbidden && code != http.StatusNotFound {
			t.Errorf("%s status=%d want gate body=%s", key, code, body)
			return
		}
	default:
		t.Errorf("%s unknown want %q", key, want)
		return
	}
	trim := strings.TrimSpace(body)
	if strings.HasPrefix(trim, "{") || strings.HasPrefix(trim, "[") {
		var raw any
		if err := json.Unmarshal([]byte(body), &raw); err != nil {
			t.Errorf("%s JSON: %v body=%s", key, err, body)
		}
		return
	}
	if want == userAPICoverOK && code == http.StatusOK {
		return
	}
	t.Errorf("%s non-JSON status=%d body=%s", key, code, body)
}
