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

// The server a person runs has the app at every page address, and none of the
// old pages or form posts.
func TestOldUIIsOff(t *testing.T) {
	prev := testRoutes
	testRoutes = nil
	t.Cleanup(func() { testRoutes = prev })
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
	for _, path := range []string{"/config/run", "/worktrees/prune", "/projects/webapp/start"} {
		if w := do(http.MethodPost, path); w.Code != http.StatusMethodNotAllowed {
			t.Errorf("POST %s: status=%d", path, w.Code)
		}
	}
	if w := do(http.MethodGet, "/login"); w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "page-login") {
		t.Errorf("login: status=%d", w.Code)
	}
	if w := do(http.MethodGet, "/partials/ship/table"); w.Code != http.StatusNotFound {
		t.Errorf("partial: status=%d", w.Code)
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
