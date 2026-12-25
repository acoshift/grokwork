package web

import (
	"encoding/json"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/acoshift/grokwork/internal/config"
)

func webAPIReq(t *testing.T, srv *Server, method, path, sid, csrf, body string) *httptest.ResponseRecorder {
	t.Helper()
	r := httptest.NewRequest(method, webAPIPrefix+path, strings.NewReader(body))
	if sid != "" {
		r.AddCookie(sessCookie(sid))
	}
	if csrf != "" {
		r.Header.Set("X-CSRF-Token", csrf)
	}
	w := httptest.NewRecorder()
	srv.Handler().ServeHTTP(w, r)
	return w
}

func webAPISession(t *testing.T, srv *Server, actor string, role config.WebRole) (sid, csrf string) {
	t.Helper()
	sid, _, err := srv.LoginAs(actor, actor, role)
	if err != nil {
		t.Fatal(err)
	}
	w := webAPIReq(t, srv, http.MethodGet, "/whoami", sid, "", "")
	if w.Code != http.StatusOK {
		t.Fatalf("whoami status=%d body=%s", w.Code, w.Body)
	}
	var who struct {
		ActorID     string `json:"actorId"`
		CSRF        string `json:"csrf"`
		AuthEnabled bool   `json:"authEnabled"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &who); err != nil {
		t.Fatal(err)
	}
	if who.ActorID != actor || who.CSRF == "" || !who.AuthEnabled {
		t.Fatalf("whoami = %+v", who)
	}
	return sid, who.CSRF
}

func TestWebAPINeedsSessionCookie(t *testing.T) {
	f := newAuthFixture(t, nil)
	if w := webAPIReq(t, f.srv, http.MethodGet, "/whoami", "", "", ""); w.Code != http.StatusUnauthorized {
		t.Fatalf("no cookie: status=%d", w.Code)
	}
	if w := webAPIReq(t, f.srv, http.MethodGet, "/whoami", "nope", "", ""); w.Code != http.StatusUnauthorized {
		t.Fatalf("unknown session: status=%d", w.Code)
	}
	// A login token is for native clients. It must not work on this mount.
	r := httptest.NewRequest(http.MethodGet, webAPIPrefix+"/whoami", nil)
	r.Header.Set("Authorization", "Bearer "+mintMemberLoginToken(t, f.srv))
	w := httptest.NewRecorder()
	f.srv.Handler().ServeHTTP(w, r)
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("bearer: status=%d", w.Code)
	}
}

func TestWebAPIWorksWithUserAPIOff(t *testing.T) {
	f := newAuthFixture(t, nil)
	if f.cfg.UserAPIEnabled() {
		t.Fatal("fixture must leave userAPI off")
	}
	webAPISession(t, f.srv, "member-1", config.WebRoleMember)
}

func TestWebAPIWriteNeedsCSRF(t *testing.T) {
	f := newAuthFixture(t, nil)
	sid, csrf := webAPISession(t, f.srv, "admin-1", config.WebRoleAdmin)
	const path, body = "/config/ci", `{"autoFixCI":true,"autoFixCIMax":7}`
	for _, bad := range []string{"", "wrong", webAPIOpenCSRF} {
		if w := webAPIReq(t, f.srv, http.MethodPost, path, sid, bad, body); w.Code != http.StatusForbidden {
			t.Fatalf("csrf %q: status=%d", bad, w.Code)
		}
	}
	if got := f.cfg.AutoFixCIMaxAttempts(); got == 7 {
		t.Fatal("a refused write was applied")
	}
	if w := webAPIReq(t, f.srv, http.MethodPost, path, sid, csrf, body); w.Code != http.StatusOK {
		t.Fatalf("good csrf: status=%d body=%s", w.Code, w.Body)
	}
	if got := f.cfg.AutoFixCIMaxAttempts(); got != 7 {
		t.Fatalf("autoFixCIMax=%d, want 7", got)
	}
}

// The session remembers the role it logged in with. A role taken away since
// then must not survive in it.
func TestWebAPIReadsRoleLive(t *testing.T) {
	f := newAuthFixture(t, nil)
	sid, csrf := webAPISession(t, f.srv, "viewer-1", config.WebRoleAdmin)
	if w := webAPIReq(t, f.srv, http.MethodPost, "/config/ci", sid, csrf, `{"autoFixCI":true}`); w.Code != http.StatusForbidden {
		t.Fatalf("stale admin session: status=%d", w.Code)
	}
	gone, _, err := f.srv.LoginAs("stranger", "stranger", config.WebRoleAdmin)
	if err != nil {
		t.Fatal(err)
	}
	if w := webAPIReq(t, f.srv, http.MethodGet, "/whoami", gone, "", ""); w.Code != http.StatusForbidden {
		t.Fatalf("no grant: status=%d", w.Code)
	}
}

func TestWebAPIHidesOtherProjects(t *testing.T) {
	f := newAuthFixture(t, func(c *config.Config) {
		c.Projects["secret"] = config.ProjectConfig{Path: t.TempDir()}
	})
	sid, _ := webAPISession(t, f.srv, "member-1", config.WebRoleMember)
	w := webAPIReq(t, f.srv, http.MethodGet, "/projects", sid, "", "")
	if w.Code != http.StatusOK || strings.Contains(w.Body.String(), "secret") {
		t.Fatalf("status=%d body=%s", w.Code, w.Body)
	}
	if w := webAPIReq(t, f.srv, http.MethodGet, "/projects/secret", sid, "", ""); w.Code == http.StatusOK {
		t.Fatalf("hidden project was served: %s", w.Body)
	}
}

func TestWebAPIAuthOffIsOpenAdmin(t *testing.T) {
	srv, cfg, _ := testServer(t)
	w := webAPIReq(t, srv, http.MethodGet, "/whoami", "", "", "")
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"role":"admin"`) || !strings.Contains(w.Body.String(), `"authEnabled":false`) {
		t.Fatalf("status=%d body=%s", w.Code, w.Body)
	}
	const body = `{"autoFixCI":true,"autoFixCIMax":7}`
	if w := webAPIReq(t, srv, http.MethodPost, "/config/ci", "", "", body); w.Code != http.StatusForbidden {
		t.Fatalf("write without the header: status=%d", w.Code)
	}
	if w := webAPIReq(t, srv, http.MethodPost, "/config/ci", "", webAPIOpenCSRF, body); w.Code != http.StatusOK {
		t.Fatalf("write: status=%d body=%s", w.Code, w.Body)
	}
	if got := cfg.AutoFixCIMaxAttempts(); got != 7 {
		t.Fatalf("autoFixCIMax=%d, want 7", got)
	}
}

// An agent can attach any file. Opened from this origin with the viewer's cookie,
// an HTML one would otherwise run as the viewer.
func TestWebAPIResponsesNeverRender(t *testing.T) {
	f := newAuthFixture(t, nil)
	sid, _ := webAPISession(t, f.srv, "member-1", config.WebRoleMember)
	for _, path := range []string{"/whoami", "/sessions/none/artifacts/x.html"} {
		h := webAPIReq(t, f.srv, http.MethodGet, path, sid, "", "").Header()
		if h.Get("Content-Disposition") != "attachment" || !strings.Contains(h.Get("Content-Security-Policy"), "sandbox") || h.Get("X-Content-Type-Options") != "nosniff" {
			t.Errorf("%s: headers = %v", path, h)
		}
	}
}

func TestWebAPIHasNoDeviceRoutes(t *testing.T) {
	f := newAuthFixture(t, nil)
	sid, csrf := webAPISession(t, f.srv, "member-1", config.WebRoleMember)
	if w := webAPIReq(t, f.srv, http.MethodPut, "/devices/d1", sid, csrf, `{}`); w.Code != http.StatusNotFound {
		t.Fatalf("status=%d", w.Code)
	}
}

func webAppGet(dist fs.FS, path string) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	webAppHandler(dist).ServeHTTP(w, httptest.NewRequest(http.MethodGet, path, nil))
	return w
}

func TestWebAppHandler(t *testing.T) {
	dist := fstest.MapFS{
		"index.html":              {Data: []byte("<html>shell")},
		"_app/immutable/a.abc.js": {Data: []byte("js")},
		"_app/version.json":       {Data: []byte("{}")},
		".gitignore":              {Data: []byte("*")},
	}
	for _, tc := range []struct {
		path, body, cache string
		code              int
	}{
		{"/", "shell", "no-cache", 200},
		{"/index.html", "shell", "no-cache", 200},
		{"/sessions/139", "shell", "no-cache", 200},
		{"/projects/a.b/code", "shell", "no-cache", 200},
		{"/.gitignore", "shell", "no-cache", 200},
		{"/_app/immutable/a.abc.js", "js", "public, max-age=31536000, immutable", 200},
		{"/_app/version.json", "{}", "no-cache", 200},
		{"/_app/immutable/gone.js", "", "", 404},
		{"/api/web/v1/nope", "", "", 404},
		{"/.well-known/oauth-authorization-server", "", "", 404},
		{"/mcp", "", "", 404},
		{"/apiary", "shell", "no-cache", 200},
	} {
		w := webAppGet(dist, tc.path)
		if w.Code != tc.code || !strings.Contains(w.Body.String(), tc.body) {
			t.Errorf("%s: status=%d body=%q", tc.path, w.Code, w.Body)
		}
		if tc.cache != "" && w.Header().Get("Cache-Control") != tc.cache {
			t.Errorf("%s: cache=%q", tc.path, w.Header().Get("Cache-Control"))
		}
	}
	if w := webAppGet(fstest.MapFS{}, "/"); w.Code != http.StatusServiceUnavailable || !strings.Contains(w.Body.String(), "bun run build") {
		t.Errorf("no build: status=%d body=%q", w.Code, w.Body)
	}
}

func TestWebAppRouteIsPublic(t *testing.T) {
	f := newAuthFixture(t, nil)
	r := httptest.NewRequest(http.MethodGet, "/no-old-page-here", nil)
	w := httptest.NewRecorder()
	f.srv.Handler().ServeHTTP(w, r)
	if w.Code == http.StatusFound || !strings.HasPrefix(w.Header().Get("Content-Type"), "text/html") {
		t.Fatalf("status=%d type=%q", w.Code, w.Header().Get("Content-Type"))
	}
}

// A time limit of a million milliseconds or more used to be refused when it was
// sent as a JSON number.
func TestWebAPIRunTimeoutAsNumber(t *testing.T) {
	f := newAuthFixture(t, nil)
	sid, csrf := webAPISession(t, f.srv, "admin-1", config.WebRoleAdmin)
	for body, want := range map[string]int{`{"timeoutMs":1800000}`: 1_800_000, `{"timeoutMs":"45m"}`: 2_700_000} {
		if w := webAPIReq(t, f.srv, http.MethodPost, "/config/run", sid, csrf, body); w.Code != http.StatusOK {
			t.Fatalf("%s: status=%d body=%s", body, w.Code, w.Body)
		}
		if got := f.srv.cfg.TimeoutMsValue(); got != want {
			t.Fatalf("%s: timeout=%d, want %d", body, got, want)
		}
	}
}

// The earlier server-rendered UI is gone. Its pages are the app now, its form
// posts and partials are not served, and its addresses that people still hold
// lead to the new ones.
func TestOldUIAddresses(t *testing.T) {
	f := newAuthFixture(t, nil)
	do := func(method, path string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		f.srv.Handler().ServeHTTP(w, httptest.NewRequest(method, path, nil))
		return w
	}
	// Without a build the app answers 503, and with one 200.
	want := do(http.MethodGet, "/")
	for _, path := range []string{"/sessions", "/account", "/config", "/projects/webapp/ship", "/projects/webapp/cases/new"} {
		if w := do(http.MethodGet, path); w.Code != want.Code || w.Body.String() != want.Body.String() {
			t.Errorf("GET %s: status=%d, want the app", path, w.Code)
		}
	}
	for path := range strings.FieldsSeq(`
		/account/settings/cursor-key /account/settings/cursor-key/clear /account/tokens /account/tokens/revoke /config/agent
		/config/api-tokens /config/api-tokens/revoke /config/board /config/channels /config/channels/remove /config/ci
		/config/guild /config/model-rates /config/model-rates/official /config/models /config/notify /config/pr-links
		/config/projects /config/projects/actions-rule /config/projects/actions-rule/remove /config/projects/agent-mcp
		/config/projects/capabilities/users /config/projects/capabilities/users/remove /config/projects/case-key
		/config/projects/channel /config/projects/cherry-pick-targets /config/projects/clickup /config/projects/deploy/enabled
		/config/projects/deploy/environment /config/projects/deploy/environment/remove /config/projects/deploy/var
		/config/projects/deploy/var/remove /config/projects/disabled /config/projects/errors-deploys
		/config/projects/errors-deploys/generate-token /config/projects/errors-gcp /config/projects/errors-sentry
		/config/projects/fetch /config/projects/figma /config/projects/github /config/projects/linear /config/projects/members
		/config/projects/mode /config/projects/primary-branch /config/projects/remove /config/projects/safe-team
		/config/projects/ship /config/projects/sla /config/projects/storage /config/projects/teams
		/config/projects/teams/members /config/projects/teams/members/remove /config/projects/teams/remove
		/config/projects/users /config/projects/users/remove /config/projects/verify /config/projects/verify/generate
		/config/resume /config/risky /config/run /config/storage /config/worktrees /inbox/read
		/projects/webapp/actions/dispatch /projects/webapp/agent /projects/webapp/agent/cancel /projects/webapp/agent/new
		/projects/webapp/agent/queue/remove /projects/webapp/cases/new /projects/webapp/cherrypick/1/abort
		/projects/webapp/cherrypick/1/continue /projects/webapp/cherrypick/1/file /projects/webapp/cherrypick/1/ours
		/projects/webapp/cherrypick/1/suggest /projects/webapp/cherrypick/1/theirs /projects/webapp/clickup/1/fix
		/projects/webapp/code/fetch /projects/webapp/commits/abc/revert /projects/webapp/commits/abc/review
		/projects/webapp/commits/cherrypick /projects/webapp/commits/fetch /projects/webapp/commits/force-push
		/projects/webapp/deploys /projects/webapp/deploys/1/cancel /projects/webapp/deploys/1/redeploy
		/projects/webapp/deploys/generate /projects/webapp/errors/sentry/1/fix /projects/webapp/errors/sentry/1/investigate
		/projects/webapp/errors/sentry/1/resolve /projects/webapp/files/delete /projects/webapp/files/upload
		/projects/webapp/issues/1/close /projects/webapp/issues/1/comments /projects/webapp/issues/1/fix
		/projects/webapp/issues/1/implement /projects/webapp/issues/1/items/start /projects/webapp/issues/1/plan
		/projects/webapp/issues/fix /projects/webapp/issues/new /projects/webapp/linear/1/fix /projects/webapp/start
		/prs/a/b/1/address-ci /prs/a/b/1/address-review /prs/a/b/1/agent-review /prs/a/b/1/ask /prs/a/b/1/close
		/prs/a/b/1/comments /prs/a/b/1/github-reviews /prs/a/b/1/merge /prs/a/b/1/resolve-conflicts /prs/a/b/1/review-requests
		/prs/a/b/1/review-requests/cancel /prs/a/b/1/reviews /prs/a/b/1/update-branch /sessions/1/cancel
		/sessions/1/case/answer /sessions/1/case/close /sessions/1/case/customer-update /sessions/1/case/escalate
		/sessions/1/case/link /sessions/1/case/reopen /sessions/1/case/unlink /sessions/1/claim /sessions/1/continue
		/sessions/1/goal /sessions/1/label /sessions/1/queue/remove /sessions/1/reset /sessions/1/unwatch /sessions/1/watch
		/worktrees/prune /worktrees/prune-idle
	`) {
		if w := do(http.MethodPost, path); w.Code != http.StatusMethodNotAllowed {
			t.Errorf("POST %s: status=%d", path, w.Code)
		}
	}
	if w := do(http.MethodGet, "/login"); w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "page-login") {
		t.Errorf("login: status=%d", w.Code)
	}
	for path := range strings.FieldsSeq(`
		/partials/ /partials/cases/counts /partials/cases/list /partials/cases/pipeline /partials/config/channels
		/partials/config/lists /partials/config/projects/webapp/grok-origin /partials/deploys/board /partials/history/table
		/partials/history/turns/1 /partials/home/counts /partials/home/projects /partials/home/runs /partials/inbox/list
		/partials/issues/table /partials/nav/counts /partials/projects/pulse /partials/projects/pulse/counts
		/partials/projects/pulse/runs /partials/projects/webapp/actions/runs /partials/projects/webapp/actions/workflows
		/partials/projects/webapp/agent /partials/projects/webapp/agent/run /partials/projects/webapp/agent/tasks
		/partials/prs/a/b/1/ask /partials/prs/a/b/1/ask/run /partials/prs/a/b/1/branch /partials/prs/a/b/1/flash
		/partials/prs/a/b/1/gates /partials/prs/a/b/1/merge /partials/prs/a/b/1/state /partials/sessions/1
		/partials/sessions/1/rail /partials/sessions/1/run /partials/ship/stats /partials/ship/table /partials/today/list
		/partials/worktrees/table /static/htmx.min.js /static/sse.js /static/live-morph.js
	`) {
		if w := do(http.MethodGet, path); w.Code != http.StatusNotFound {
			t.Errorf("GET %s: status=%d", path, w.Code)
		}
	}
	for from, to := range map[string]string{"/app/sessions/1?back=x": "/sessions/1?back=x", "/app/": "/",
		"/c/WEBAPP-1":                         "/cases/WEBAPP-1",
		"/projects/webapp/cases/WEBAPP-1?a=b": "/cases/WEBAPP-1?a=b",
		"/config/projects/a%2Fb/workflow":     "/projects/a%2Fb/settings",
		"/config/projects/new":                "/config?pane=projects",
		"/config/run":                         "/config?pane=general",
		"/config/api-tokens":                  "/config?pane=access",
		"/config/pr-links":                    "/config?pane=discord",
		"/config/storage":                     "/config?pane=storage",
		"/config/nothing":                     "/config",
		"/config/projects/webapp/deploy":      "/projects/webapp/settings?pane=deploys",
		"/config/projects/webapp":             "/projects/webapp/settings",
		"/projects/webapp/deploys/d1/log.txt": "/projects/webapp/deploys/d1",
		"/account/tokens":                     "/account",
		"/projects/a%2Fb/today":               "/today?project=a%2Fb",
		"/projects/webapp/commits/abc/file":   "/projects/webapp/commits/abc/diff",
		"/prs/a/b/1/diff/file":                "/prs/a/b/1/diff",
		"/projects/webapp/code/raw?path=a.go": "/projects/webapp/code?path=a.go",
		"/projects/webapp/files/download":     "/projects/webapp/files",
		"/history/1":                          "/sessions/1",
		"/projects/webapp/actions/runs/9":     "/projects/webapp/actions/9",
		"/sessions/1/turns/2/files/a.png":     "/api/web/v1/sessions/1/turns/2/files/a.png",
		"/commits":                            "/",
		"/app/%5Cevil.example":                "/evil.example"} {
		if got := do(http.MethodGet, from).Header().Get("Location"); got != to {
			t.Errorf("%s -> %q, want %q", from, got, to)
		}
	}
}

func TestWebAPILoginTokens(t *testing.T) {
	f := newAuthFixture(t, nil)
	sid, csrf := webAPISession(t, f.srv, "member-1", config.WebRoleMember)
	if w := webAPIReq(t, f.srv, http.MethodPost, "/account/tokens", sid, csrf, `{"expires":"2001-01-01"}`); w.Code != http.StatusBadRequest {
		t.Fatalf("past expiry: status=%d", w.Code)
	}
	w := webAPIReq(t, f.srv, http.MethodPost, "/account/tokens", sid, csrf, `{}`)
	var made struct{ ID, Secret string }
	if err := json.Unmarshal(w.Body.Bytes(), &made); err != nil || w.Code != http.StatusOK || !strings.HasPrefix(made.Secret, "gl_") {
		t.Fatalf("create: status=%d body=%s", w.Code, w.Body)
	}
	if w := webAPIReq(t, f.srv, http.MethodGet, "/account/tokens", sid, "", ""); !strings.Contains(w.Body.String(), made.ID) || strings.Contains(w.Body.String(), made.Secret) {
		t.Fatalf("list: %s", w.Body)
	}
	revoke := `{"id":"` + made.ID + `"}`
	other, otherCSRF := webAPISession(t, f.srv, "admin-1", config.WebRoleAdmin)
	if w := webAPIReq(t, f.srv, http.MethodPost, "/account/tokens/revoke", other, otherCSRF, revoke); w.Code != http.StatusNotFound {
		t.Fatalf("someone else's token: status=%d", w.Code)
	}
	sess, err := f.srv.webSessions.CreateTokenLogin("member-1", "m", "", config.WebRoleMember)
	if err != nil {
		t.Fatal(err)
	}
	if w := webAPIReq(t, f.srv, http.MethodPost, "/account/tokens", sess.ID, sess.CSRF, `{}`); w.Code != http.StatusForbidden {
		t.Fatalf("token session: status=%d", w.Code)
	}
	if w := webAPIReq(t, f.srv, http.MethodPost, "/account/tokens/revoke", sid, csrf, revoke); w.Code != http.StatusOK {
		t.Fatalf("revoke: status=%d body=%s", w.Code, w.Body)
	}
	if _, err := f.srv.loginTokens.Authenticate(made.Secret); err == nil {
		t.Fatal("revoked token still works")
	}
}
