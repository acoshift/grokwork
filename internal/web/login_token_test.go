package web

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/acoshift/grokwork/internal/audit"
	"github.com/acoshift/grokwork/internal/config"
	"github.com/acoshift/grokwork/internal/logintoken"
)

func TestLoginTokenPageAndAdmit(t *testing.T) {
	f := newAuthFixture(t, nil)
	h := f.srv.Handler()

	req := httptest.NewRequest(http.MethodGet, "/login", nil)
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("login status=%d", w.Code)
	}
	body := w.Body.String()
	for _, want := range []string{
		`id="page-login"`,
		`id="login-with-token"`,
		`href="/login/token"`,
		`>Log in with token</a>`,
		`id="login-discord"`,
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("login page missing %q", want)
		}
	}
	for _, unwanted := range []string{
		`id="login-token-form"`,
		`name="token"`,
		`type="password"`,
		`id="login-token-or"`,
		`id="page-login-token"`,
	} {
		if strings.Contains(body, unwanted) {
			t.Fatalf("first screen must not contain %q", unwanted)
		}
	}

	tokenReq := httptest.NewRequest(http.MethodGet, "/login/token?next="+url.QueryEscape("/config"), nil)
	tokenPage := httptest.NewRecorder()
	h.ServeHTTP(tokenPage, tokenReq)
	if tokenPage.Code != http.StatusOK {
		t.Fatalf("token page status=%d", tokenPage.Code)
	}
	tokenBody := tokenPage.Body.String()
	for _, want := range []string{
		`id="page-login-token"`,
		`id="login-token-form"`,
		`name="token"`,
		`id="login-token"`,
		`type="password"`,
		`id="login-token-submit"`,
		`name="next" value="/config"`,
		`id="login-token-back"`,
		`href="/login?next=%2Fconfig"`,
	} {
		if !strings.Contains(tokenBody, want) {
			t.Fatalf("token page missing %q", want)
		}
	}
	for _, unwanted := range []string{
		`id="login-discord"`,
		`id="login-with-token"`,
		`id="page-login"`,
	} {
		if strings.Contains(tokenBody, unwanted) {
			t.Fatalf("token page must not contain %q", unwanted)
		}
	}
	unsafe := httptest.NewRecorder()
	h.ServeHTTP(unsafe, httptest.NewRequest(http.MethodGet, "/login/token?next="+url.QueryEscape("//evil.example/phish"), nil))
	if unsafe.Code != http.StatusOK {
		t.Fatalf("unsafe next status=%d", unsafe.Code)
	}
	if strings.Contains(unsafe.Body.String(), "evil.example") || strings.Contains(unsafe.Body.String(), `name="next"`) {
		t.Fatal("unsafe next survived onto the token page")
	}

	sid, _, err := f.srv.LoginAs("member-1", "Member", config.WebRoleMember)
	if err != nil {
		t.Fatal(err)
	}
	authedToken := authedGet(t, h, "/login/token?next="+url.QueryEscape("/config"), sid)
	if authedToken.Code < 300 || authedToken.Code >= 400 || locationPath(t, authedToken) != "/config" {
		t.Fatalf("signed-in token page status=%d location=%q", authedToken.Code, authedToken.Header().Get("Location"))
	}
	secret := createLoginToken(t, h, sid, csrfFor(t, h, sid), "")
	wantRole, ok := f.cfg.ResolveWebRoleForConfig("member-1")
	if !ok {
		t.Fatal("member-1 has no web role")
	}

	var cookies []string
	for range 2 {
		w = postLoginToken(t, h, secret, "/config")
		if w.Code < 300 || w.Code >= 400 {
			t.Fatalf("login status=%d body=%s", w.Code, w.Body.String())
		}
		if path := locationPath(t, w); path != "/config" {
			t.Fatalf("next path=%q", path)
		}
		gotSID := postedSessionID(w)
		if gotSID == "" {
			t.Fatal("valid token set no session cookie")
		}
		cookies = append(cookies, gotSID)
		sess, _, found := f.srv.webSessions.Get(gotSID)
		if !found {
			t.Fatal("session cookie does not resolve")
		}
		if sess.DiscordUserID != "member-1" || sess.Role != wantRole || !sess.TokenLogin {
			t.Fatalf("session actor=%q role=%q token=%v want actor=member-1 role=%q token", sess.DiscordUserID, sess.Role, sess.TokenLogin, wantRole)
		}
	}
	if cookies[0] == cookies[1] {
		t.Fatal("two logins reused one session")
	}
	for _, c := range cookies {
		who := authedGet(t, h, webAPIPrefix+"/whoami", c)
		if who.Code != http.StatusOK || !strings.Contains(who.Body.String(), `"actorId":"member-1"`) {
			t.Fatalf("follow-up is not the minting account: status=%d", who.Code)
		}
	}

	w = postLoginToken(t, h, secret, "//evil.example/phish")
	loc := w.Header().Get("Location")
	if strings.Contains(loc, "evil") {
		t.Fatalf("open redirect: %s", loc)
	}
	if path := locationPath(t, w); path != "/" {
		t.Fatalf("unsafe next path=%q", path)
	}

	text := auditText(t, f.srv.audit.Dir())
	if strings.Contains(text, secret) {
		t.Fatal("audit row contains the login token")
	}
	if !strings.Contains(text, audit.ActionLoginTokenOK) {
		t.Fatal("successful token login was not audited")
	}
}

func TestLoginTokenRejectsUnknownRevokedExpiredAndRoleless(t *testing.T) {
	f := newAuthFixture(t, nil)
	h := f.srv.Handler()
	sid, _, err := f.srv.LoginAs("member-1", "Member", config.WebRoleMember)
	if err != nil {
		t.Fatal(err)
	}
	csrf := csrfFor(t, h, sid)

	unknown := "gl_0123456789abcdef_THISSECRETMUSTNOTBELOGGED"
	w := postLoginToken(t, h, unknown, "/config")
	assertLoginRefused(t, h, w, unknown)
	if path := locationPath(t, w); path == "/config" || !strings.HasPrefix(path, "/login/token") {
		t.Fatalf("unknown token location=%q", path)
	}

	secret := createLoginToken(t, h, sid, csrf, "")
	id := loginTokenID(t, h, sid)
	rw := webAPIReq(t, f.srv, http.MethodPost, "/account/tokens/revoke", sid, csrf, `{"id":"`+id+`"}`)
	if rw.Code != http.StatusOK {
		t.Fatalf("revoke status=%d body=%s", rw.Code, rw.Body.String())
	}
	w = postLoginToken(t, h, secret, "/")
	assertLoginRefused(t, h, w, secret)

	loc := time.Local
	clock := time.Date(2026, 6, 15, 15, 4, 0, 0, loc)
	f.srv.loginTokens.SetNow(func() time.Time { return clock })
	dated := createLoginToken(t, h, sid, csrf, "2026-06-15")
	clock = time.Date(2026, 6, 15, 23, 30, 0, 0, loc)
	if id := postedSessionID(postLoginToken(t, h, dated, "/")); id == "" {
		t.Fatal("token refused during the chosen local date")
	}
	clock = time.Date(2026, 6, 16, 0, 0, 0, 0, loc)
	w = postLoginToken(t, h, dated, "/")
	assertLoginRefused(t, h, w, dated)

	clock = time.Date(2026, 6, 15, 12, 0, 0, 0, loc)
	timed := createLoginToken(t, h, sid, csrf, "2026-06-15T18:30")
	if id := postedSessionID(postLoginToken(t, h, timed, "/")); id == "" {
		t.Fatal("datetime token refused before its instant")
	}
	clock = time.Date(2026, 6, 15, 18, 30, 0, 0, loc)
	w = postLoginToken(t, h, timed, "/")
	assertLoginRefused(t, h, w, timed)

	if _, ok := f.cfg.ResolveWebRoleForConfig("stranger"); ok {
		t.Fatal("fixture stranger resolved a role")
	}
	roleless, _, err := f.srv.loginTokens.Mint(logintoken.MintOpts{OwnerID: "stranger"})
	if err != nil {
		t.Fatal(err)
	}
	w = postLoginToken(t, h, roleless, "/config")
	assertLoginRefused(t, h, w, roleless)
	if path := locationPath(t, w); !strings.HasPrefix(path, "/login/token") {
		t.Fatalf("role-less location=%q", path)
	}

	text := auditText(t, f.srv.audit.Dir())
	for _, secret := range []string{unknown, dated, timed, roleless} {
		if strings.Contains(text, secret) {
			t.Fatal("audit row contains a login token")
		}
	}
	if !strings.Contains(text, audit.ActionLoginTokenFail) {
		t.Fatal("refused token login was not audited")
	}
	raw, err := os.ReadFile(filepath.Join(f.cfg.DataDir, logintoken.FileName))
	if err != nil {
		t.Fatal(err)
	}
	for _, secret := range []string{dated, timed, roleless} {
		if strings.Contains(string(raw), secret) {
			t.Fatal("store file contains a plaintext token")
		}
	}
}

func TestLoginTokenNotAnAPIBearer(t *testing.T) {
	f := newAuthFixture(t, nil)
	h := f.srv.Handler()
	sid, _, err := f.srv.LoginAs("member-1", "Member", config.WebRoleMember)
	if err != nil {
		t.Fatal(err)
	}
	secret := createLoginToken(t, h, sid, csrfFor(t, h, sid), "")
	if err := f.cfg.SetAPIEnabled(true); err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodGet, "/api/v1/whoami", nil)
	req.Header.Set("Authorization", "Bearer "+secret)
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("login token as API bearer status=%d body=%s", w.Code, w.Body.String())
	}
	if _, err := f.srv.apiTokens.Authenticate(secret); err == nil {
		t.Fatal("api token store accepted a login token")
	}
}

func TestLoginTokenAuthOff(t *testing.T) {
	srv, _, _ := testServer(t)
	h := srv.Handler()
	login := postLoginToken(t, h, "gl_0123456789abcdef_nope", "/config")
	if postedSessionID(login) != "" {
		t.Fatal("auth-off login set a session cookie")
	}
	if path := locationPath(t, login); path != "/" {
		t.Fatalf("auth-off login path=%q", path)
	}
	gate := httptest.NewRecorder()
	h.ServeHTTP(gate, httptest.NewRequest(http.MethodGet, "/login/token", nil))
	if gate.Code < 300 || gate.Code >= 400 || locationPath(t, gate) != "/" {
		t.Fatalf("auth-off token page status=%d location=%q", gate.Code, gate.Header().Get("Location"))
	}
}

func postLoginToken(t *testing.T, h http.Handler, token, next string) *httptest.ResponseRecorder {
	t.Helper()
	form := url.Values{"token": {token}}
	if next != "" {
		form.Set("next", next)
	}
	return postAuthedForm(t, h, http.MethodPost, "/login", "", form)
}

func postAuthedForm(t *testing.T, h http.Handler, method, path, sid string, form url.Values) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, path, strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	if sid != "" {
		req.AddCookie(sessCookie(sid))
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	return w
}

func authedGet(t *testing.T, h http.Handler, path, sid string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, path, nil)
	req.AddCookie(sessCookie(sid))
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	return w
}

func createLoginToken(t *testing.T, h http.Handler, sid, csrf, expires string) string {
	t.Helper()
	body, err := json.Marshal(map[string]string{"expires": expires})
	if err != nil {
		t.Fatal(err)
	}
	r := httptest.NewRequest(http.MethodPost, webAPIPrefix+"/account/tokens", bytes.NewReader(body))
	r.Header.Set("X-CSRF-Token", csrf)
	r.AddCookie(sessCookie(sid))
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	var out struct {
		Secret string `json:"secret"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil || w.Code != http.StatusOK || out.Secret == "" {
		t.Fatalf("create token: status=%d", w.Code)
	}
	return out.Secret
}

func loginTokenID(t *testing.T, h http.Handler, sid string) string {
	t.Helper()
	var out struct {
		Tokens []struct {
			ID string `json:"id"`
		} `json:"tokens"`
	}
	w := authedGet(t, h, webAPIPrefix+"/account/tokens", sid)
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil || len(out.Tokens) == 0 {
		t.Fatalf("no login token listed (status=%d)", w.Code)
	}
	return out.Tokens[0].ID
}

func postedSessionID(w *httptest.ResponseRecorder) string {
	for _, c := range w.Result().Cookies() {
		if c.Name == sessionCookieName && c.Value != "" && c.MaxAge >= 0 {
			return c.Value
		}
	}
	return ""
}

func locationPath(t *testing.T, w *httptest.ResponseRecorder) string {
	t.Helper()
	loc := w.Header().Get("Location")
	u, err := url.Parse(loc)
	if err != nil {
		t.Fatal(err)
	}
	if u.RawQuery != "" {
		return u.Path + "?" + u.RawQuery
	}
	return u.Path
}

func assertLoginRefused(t *testing.T, h http.Handler, w *httptest.ResponseRecorder, secret string) {
	t.Helper()
	if postedSessionID(w) != "" {
		t.Fatal("refused login set a session cookie")
	}
	loc := w.Header().Get("Location")
	if strings.Contains(loc, secret) || strings.Contains(w.Body.String(), secret) {
		t.Fatal("refused login echoed the token")
	}
	path := locationPath(t, w)
	if !strings.HasPrefix(path, "/login/token") {
		t.Fatalf("refused login location=%q", loc)
	}
	page := httptest.NewRecorder()
	h.ServeHTTP(page, httptest.NewRequest(http.MethodGet, path, nil))
	if page.Code != http.StatusOK {
		t.Fatalf("token page after refusal status=%d", page.Code)
	}
	pageBody := page.Body.String()
	if strings.Contains(pageBody, secret) {
		t.Fatal("token page echoed the refused token")
	}
	if !strings.Contains(pageBody, `id="page-login-token"`) || !strings.Contains(pageBody, `id="login-token-form"`) {
		t.Fatal("refused login did not return to the token page")
	}
	if strings.Contains(pageBody, `id="login-with-token"`) {
		t.Fatal("refused login returned to the first screen")
	}
	follow := httptest.NewRecorder()
	h.ServeHTTP(follow, httptest.NewRequest(http.MethodGet, webAPIPrefix+"/config", nil))
	if follow.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated follow-up status=%d", follow.Code)
	}
}

func auditText(t *testing.T, dir string) string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var b strings.Builder
	for _, e := range entries {
		if !strings.HasSuffix(e.Name(), ".jsonl") {
			continue
		}
		raw, err := os.ReadFile(filepath.Join(dir, e.Name()))
		if err != nil {
			t.Fatal(err)
		}
		b.Write(raw)
	}
	return b.String()
}
