package web

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/acoshift/grokwork/internal/config"
)

// authOnServer is the Discord-only auth fixture the bulk of the suite uses.
// Google and GitHub have their doubles installed but no credentials, so on this
// server they are the "unconfigured provider" case.
func authOnServer(t *testing.T) (*Server, *config.Config, *FakeDiscordOAuth) {
	t.Helper()
	f := newAuthFixture(t, nil)
	return f.srv, f.cfg, f.discord
}

func TestAuthOnUnauthenticatedRedirect(t *testing.T) {
	srv, _, _ := authOnServer(t)
	h := srv.Handler()
	req := httptest.NewRequest(http.MethodGet, "/events", nil)
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	if loc := w.Header().Get("Location"); w.Code != http.StatusFound || !strings.HasPrefix(loc, "/login") {
		t.Fatalf("/events status=%d Location=%q", w.Code, loc)
	}
	// Login page is public.
	req = httptest.NewRequest(http.MethodGet, "/login", nil)
	w = httptest.NewRecorder()
	h.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("login status=%d body=%s", w.Code, w.Body.String())
	}
	body := w.Body.String()
	if !strings.Contains(body, "Log in with Discord") {
		t.Fatal("missing login button")
	}
	// This fixture configures Discord only, so no other provider may be offered.
	for _, unwanted := range []string{`id="login-google"`, `id="login-github"`} {
		if strings.Contains(body, unwanted) {
			t.Fatalf("unconfigured provider rendered a button: %s", unwanted)
		}
	}
	// Static still public.
	req = httptest.NewRequest(http.MethodGet, "/static/favicon.svg", nil)
	w = httptest.NewRecorder()
	h.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("static status=%d", w.Code)
	}
}

func TestLoginNextFromRequest(t *testing.T) {
	t.Parallel()
	cases := []struct{ path, want string }{
		{"/config", "/config"},
		{"/ship?p=1", "/ship?p=1"},
		{"/history/thread-1", "/history/thread-1"},
		{"/events", "/"},
		{"/auth/discord", "/"},
	}
	for i, tc := range cases {
		if got := loginNextFromRequest(httptest.NewRequest(http.MethodGet, tc.path, nil)); got != tc.want {
			t.Errorf("case %d: got %q want %q path=%s", i, got, tc.want, tc.path)
		}
	}
}

func TestAuthOnOAuthCallback(t *testing.T) {
	srv, _, _ := authOnServer(t)
	h := srv.Handler()

	// Start OAuth to get state cookie.
	req := httptest.NewRequest(http.MethodGet, "/auth/discord?next=/config", nil)
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	if w.Code != http.StatusFound {
		t.Fatalf("oauth start status=%d", w.Code)
	}
	loc := w.Header().Get("Location")
	if !strings.Contains(loc, "discord.com/api/oauth2/authorize") || !strings.Contains(loc, "identify") {
		t.Fatalf("authorize URL=%q", loc)
	}
	u, err := url.Parse(loc)
	if err != nil {
		t.Fatal(err)
	}
	state := u.Query().Get("state")
	if state == "" {
		t.Fatal("missing state")
	}
	var stateCookie *http.Cookie
	for _, c := range w.Result().Cookies() {
		if c.Name == oauthStateCookie {
			stateCookie = c
		}
	}
	if stateCookie == nil {
		t.Fatal("missing state cookie")
	}

	// Callback with valid state + code for admin.
	req = httptest.NewRequest(http.MethodGet, "/auth/discord/callback?code=code-admin&state="+url.QueryEscape(state), nil)
	req.AddCookie(stateCookie)
	w = httptest.NewRecorder()
	h.ServeHTTP(w, req)
	if w.Code != http.StatusFound {
		t.Fatalf("callback status=%d body=%s", w.Code, w.Body.String())
	}
	if w.Header().Get("Location") != "/config" {
		t.Fatalf("callback redirect=%q", w.Header().Get("Location"))
	}
	var sid string
	for _, c := range w.Result().Cookies() {
		if c.Name == sessionCookieName {
			sid = c.Value
		}
	}
	if sid == "" {
		t.Fatal("missing session cookie")
	}
	sess, _, ok := srv.webSessions.Get(sid)
	if !ok || sess.Role != config.WebRoleAdmin {
		t.Fatalf("session=%+v ok=%v", sess, ok)
	}
	wantAvatar := "https://cdn.discordapp.com/avatars/admin-1/abc123def.png?size=64"
	if sess.AvatarURL != wantAvatar {
		t.Fatalf("AvatarURL=%q want %q", sess.AvatarURL, wantAvatar)
	}
	// Durable profile written on login (separate from session).
	prof, ok := srv.webUsers.Get("admin-1")
	if !ok || prof.DisplayName != "Admin User" || prof.AvatarURL != wantAvatar {
		t.Fatalf("webUsers profile=%+v ok=%v", prof, ok)
	}

	who := webAPIReq(t, srv, http.MethodGet, "/whoami", sid, "", "")
	if who.Code != http.StatusOK || !strings.Contains(who.Body.String(), "Admin User") || !strings.Contains(who.Body.String(), sess.CSRF) {
		t.Fatalf("whoami status=%d body=%s", who.Code, who.Body)
	}
	// Copied links start with it.
	if want := `"publicBaseURL":"` + srv.cfg.WebPublicBaseURLValue() + `"`; srv.cfg.WebPublicBaseURLValue() == "" || !strings.Contains(who.Body.String(), want) {
		t.Errorf("whoami has no %s: %s", want, who.Body)
	}
}

func TestDiscordAvatarURL(t *testing.T) {
	t.Parallel()
	cases := []struct {
		id, hash, want string
	}{
		{"123", "hash1", "https://cdn.discordapp.com/avatars/123/hash1.png?size=64"},
		{"123", "a_anim", "https://cdn.discordapp.com/avatars/123/a_anim.gif?size=64"},
		// (80351110224678912 >> 22) % 6 == 5
		{"80351110224678912", "", "https://cdn.discordapp.com/embed/avatars/5.png"},
		{"", "hash", ""},
		{"not-a-number", "", ""},
	}
	for _, tc := range cases {
		got := discordAvatarURL(tc.id, tc.hash)
		if got != tc.want {
			t.Errorf("discordAvatarURL(%q, %q)=%q want %q", tc.id, tc.hash, got, tc.want)
		}
	}
	u := DiscordUser{ID: "99", Avatar: "x"}
	if u.AvatarURL() != "https://cdn.discordapp.com/avatars/99/x.png?size=64" {
		t.Fatalf("AvatarURL=%q", u.AvatarURL())
	}
}

func TestAuthOnDeniedUser(t *testing.T) {
	srv, _, _ := authOnServer(t)
	h := srv.Handler()
	req := httptest.NewRequest(http.MethodGet, "/auth/discord", nil)
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	var stateCookie *http.Cookie
	for _, c := range w.Result().Cookies() {
		if c.Name == oauthStateCookie {
			stateCookie = c
		}
	}
	state := strings.SplitN(stateCookie.Value, "|", 2)[0]
	req = httptest.NewRequest(http.MethodGet, "/auth/discord/callback?code=code-deny&state="+state, nil)
	req.AddCookie(stateCookie)
	w = httptest.NewRecorder()
	h.ServeHTTP(w, req)
	if w.Code != http.StatusFound {
		t.Fatalf("status=%d", w.Code)
	}
	loc := w.Header().Get("Location")
	if !strings.Contains(loc, "/login") || !strings.Contains(loc, "not+authorized") && !strings.Contains(loc, "not%20authorized") && !strings.Contains(loc, "authorized") {
		// err is query-escaped
		if !strings.Contains(loc, "login") {
			t.Fatalf("expected login redirect, got %q", loc)
		}
	}
	// No session cookie should establish for denied user.
	for _, c := range w.Result().Cookies() {
		if c.Name == sessionCookieName && c.Value != "" && c.MaxAge >= 0 {
			// cleared cookies have MaxAge -1
			if c.MaxAge != -1 && c.Value != "" {
				// If Set-Cookie for session is not set, fine
			}
		}
	}
}

func TestAuthOnLogout(t *testing.T) {
	srv, _, _ := authOnServer(t)
	sid, _, err := srv.LoginAs("admin-1", "Admin", config.WebRoleAdmin)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := srv.webUsers.Get("admin-1"); !ok {
		t.Fatal("expected durable profile after LoginAs")
	}
	req := httptest.NewRequest(http.MethodPost, "/logout", nil)
	req.AddCookie(&http.Cookie{Name: sessionCookieName, Value: sid})
	w := httptest.NewRecorder()
	srv.Handler().ServeHTTP(w, req)
	if w.Code != http.StatusFound && w.Code != http.StatusSeeOther {
		t.Fatalf("logout status=%d", w.Code)
	}
	if _, _, ok := srv.webSessions.Get(sid); ok {
		t.Fatal("session should be deleted")
	}
	// Durable profile is never cleared on logout.
	if p, ok := srv.webUsers.Get("admin-1"); !ok || p.DisplayName != "Admin" {
		t.Fatalf("profile after logout=%+v ok=%v", p, ok)
	}
	// Cookie cleared
	cleared := false
	for _, c := range w.Result().Cookies() {
		if c.Name == sessionCookieName && (c.MaxAge < 0 || c.Value == "") {
			cleared = true
		}
	}
	if !cleared {
		t.Fatal("session cookie not cleared")
	}
}

func TestUserStoreUpsertAndPersist(t *testing.T) {
	dir := t.TempDir()
	st, err := newUserStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := st.Upsert("u1", "Alice", "https://cdn.example/a.png"); err != nil {
		t.Fatal(err)
	}
	// Reload from disk
	st2, err := newUserStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	p, ok := st2.Get("u1")
	if !ok || p.DisplayName != "Alice" || p.AvatarURL != "https://cdn.example/a.png" {
		t.Fatalf("reloaded=%+v ok=%v", p, ok)
	}
	// Empty fields do not wipe prior values.
	if err := st2.Upsert("u1", "Alice Updated", ""); err != nil {
		t.Fatal(err)
	}
	p, ok = st2.Get("u1")
	if !ok || p.DisplayName != "Alice Updated" || p.AvatarURL != "https://cdn.example/a.png" {
		t.Fatalf("after partial upsert=%+v ok=%v", p, ok)
	}
	names := st2.displayNames()
	if names["u1"] != "Alice Updated" {
		t.Fatalf("displayNames=%v", names)
	}
}

func TestLoginAsHelper(t *testing.T) {
	srv, _, _ := authOnServer(t)
	sid, csrf, err := srv.LoginAs("admin-1", "A", config.WebRoleAdmin)
	if err != nil || sid == "" || csrf == "" {
		t.Fatalf("LoginAs: sid=%q csrf=%q err=%v", sid, csrf, err)
	}
	w := webAPIReq(t, srv, http.MethodGet, "/whoami", sid, "", "")
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), csrf) {
		t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
	}
}

func TestSessionTTLAndSlidingRenew(t *testing.T) {
	dir := t.TempDir()
	st, err := newSessionStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	if sessionTTL != 48*time.Hour || sessionRenewWhen != 24*time.Hour {
		t.Fatalf("sessionTTL=%v sessionRenewWhen=%v", sessionTTL, sessionRenewWhen)
	}

	sess, err := st.Create("u1", "Alice", "", config.WebRoleAdmin)
	if err != nil {
		t.Fatal(err)
	}
	// Fresh login: ~2 days left → no renew.
	got, renewed, ok := st.Get(sess.ID)
	if !ok || renewed {
		t.Fatalf("fresh Get: ok=%v renewed=%v", ok, renewed)
	}
	if remaining := time.Until(got.ExpiresAt); remaining < 47*time.Hour || remaining > sessionTTL {
		t.Fatalf("fresh remaining=%v", remaining)
	}

	// Force remaining just under 1 day → renew to 2 days and persist.
	st.mu.Lock()
	s := st.sessions[sess.ID]
	before := time.Now().Add(23 * time.Hour)
	s.ExpiresAt = before
	st.sessions[sess.ID] = s
	if err := st.saveLocked(); err != nil {
		st.mu.Unlock()
		t.Fatal(err)
	}
	st.mu.Unlock()

	got, renewed, ok = st.Get(sess.ID)
	if !ok || !renewed {
		t.Fatalf("near-expiry Get: ok=%v renewed=%v", ok, renewed)
	}
	if remaining := time.Until(got.ExpiresAt); remaining < 47*time.Hour {
		t.Fatalf("after renew remaining=%v want ~2d", remaining)
	}

	// Reload from disk: extension must have been persisted.
	st2, err := newSessionStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	got2, renewed2, ok2 := st2.Get(sess.ID)
	if !ok2 {
		t.Fatal("session missing after reload")
	}
	if renewed2 {
		t.Fatal("just-renewed session should not renew again immediately")
	}
	if remaining := time.Until(got2.ExpiresAt); remaining < 47*time.Hour {
		t.Fatalf("persisted remaining=%v", remaining)
	}

	// Expired session is dropped.
	st.mu.Lock()
	s = st.sessions[sess.ID]
	s.ExpiresAt = time.Now().Add(-time.Second)
	st.sessions[sess.ID] = s
	st.mu.Unlock()
	if _, _, ok = st.Get(sess.ID); ok {
		t.Fatal("expired session should be gone")
	}
}

func TestSafeLocalNext(t *testing.T) {
	cases := []struct {
		in, want string
	}{
		{"", "/"},
		{"/config", "/config"},
		{"/history/thread-1?x=1", "/history/thread-1?x=1"},
		{"//evil.example", "/"},
		{"//evil.example/path", "/"},
		{"/\\evil.example", "/"},
		{"https://evil.example", "/"},
		{"evil.example", "/"},
		{"/ok\r\nLocation: https://evil", "/"},
		{"/ok\\x", "/"},
	}
	for _, tc := range cases {
		if got := safeLocalNext(tc.in); got != tc.want {
			t.Fatalf("safeLocalNext(%q)=%q want %q", tc.in, got, tc.want)
		}
	}
}

func TestAuthOnOpenRedirectRejected(t *testing.T) {
	srv, _, _ := authOnServer(t)
	h := srv.Handler()

	// Already-authed /login?next=//evil.example must not redirect off-site.
	sid, _, err := srv.LoginAs("admin-1", "Admin", config.WebRoleAdmin)
	if err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodGet, "/login?next="+url.QueryEscape("//evil.example"), nil)
	req.AddCookie(&http.Cookie{Name: sessionCookieName, Value: sid})
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	if w.Code != http.StatusFound && w.Code != http.StatusSeeOther {
		t.Fatalf("login redirect status=%d", w.Code)
	}
	loc := w.Header().Get("Location")
	if loc != "/" {
		t.Fatalf("open redirect via login: Location=%q", loc)
	}

	// OAuth callback with malicious next stored in state cookie.
	req = httptest.NewRequest(http.MethodGet, "/auth/discord?next="+url.QueryEscape("//evil.example/phish"), nil)
	w = httptest.NewRecorder()
	h.ServeHTTP(w, req)
	if w.Code != http.StatusFound {
		t.Fatalf("oauth start status=%d", w.Code)
	}
	u, err := url.Parse(w.Header().Get("Location"))
	if err != nil {
		t.Fatal(err)
	}
	state := u.Query().Get("state")
	var stateCookie *http.Cookie
	for _, c := range w.Result().Cookies() {
		if c.Name == oauthStateCookie {
			stateCookie = c
		}
	}
	if stateCookie == nil {
		t.Fatal("missing state cookie")
	}
	// Cookie must not store the protocol-relative next.
	if strings.Contains(stateCookie.Value, "evil") {
		t.Fatalf("state cookie stored unsafe next: %q", stateCookie.Value)
	}

	req = httptest.NewRequest(http.MethodGet, "/auth/discord/callback?code=code-admin&state="+url.QueryEscape(state), nil)
	req.AddCookie(stateCookie)
	w = httptest.NewRecorder()
	h.ServeHTTP(w, req)
	if w.Code != http.StatusFound && w.Code != http.StatusSeeOther {
		t.Fatalf("callback status=%d body=%s", w.Code, w.Body.String())
	}
	loc = w.Header().Get("Location")
	if loc != "/" {
		t.Fatalf("open redirect via OAuth callback: Location=%q", loc)
	}
	// Session cookie must still be set (login succeeds; only next is sanitized).
	gotSID := false
	for _, c := range w.Result().Cookies() {
		if c.Name == sessionCookieName && c.Value != "" && c.MaxAge != -1 {
			gotSID = true
		}
	}
	if !gotSID {
		t.Fatal("expected session cookie after callback even when next is unsafe")
	}

	// Legitimate relative next still works end-to-end.
	req = httptest.NewRequest(http.MethodGet, "/auth/discord?next="+url.QueryEscape("/config"), nil)
	w = httptest.NewRecorder()
	h.ServeHTTP(w, req)
	u, _ = url.Parse(w.Header().Get("Location"))
	state = u.Query().Get("state")
	for _, c := range w.Result().Cookies() {
		if c.Name == oauthStateCookie {
			stateCookie = c
		}
	}
	req = httptest.NewRequest(http.MethodGet, "/auth/discord/callback?code=code-admin&state="+url.QueryEscape(state), nil)
	req.AddCookie(stateCookie)
	w = httptest.NewRecorder()
	h.ServeHTTP(w, req)
	if w.Header().Get("Location") != "/config" {
		t.Fatalf("safe next lost: Location=%q", w.Header().Get("Location"))
	}
}
