package web

import (
	"bytes"
	"context"
	"encoding/json"
	"log"
	"net/http"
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

func TestAccountAPILinkOptions(t *testing.T) {
	f := newAuthFixture(t, withProviders(true, true))
	linkFixture(t, f, map[string]string{"github:999": "viewer-1"})
	type account struct {
		Logins []struct {
			ActorID   string
			Canonical bool
		}
		LinkOptions []struct{ Key string }
	}
	var out account
	signIn(t, f.srv, "viewer-1", config.WebRoleViewer).get("/account").want(200).json(&out)
	if len(out.Logins) != 2 {
		t.Fatalf("logins=%+v", out.Logins)
	}
	for _, l := range out.Logins {
		if l.Canonical != (l.ActorID == "viewer-1") {
			t.Fatalf("login=%+v", l)
		}
	}
	// Discord is the account itself and GitHub is linked, so Google is left.
	if len(out.LinkOptions) != 1 || out.LinkOptions[0].Key != config.ActorKindGoogle {
		t.Fatalf("link options=%+v", out.LinkOptions)
	}

	srv, _, _ := testServer(t)
	var open account
	signInOpen(t, srv).get("/account").want(200).json(&open)
	if len(open.LinkOptions) != 0 {
		t.Fatalf("auth off offers links: %+v", open.LinkOptions)
	}
}

func TestAccountAPICursorKey(t *testing.T) {
	var logs bytes.Buffer
	log.SetOutput(&logs)
	t.Cleanup(func() { log.SetOutput(os.Stderr) })
	t.Setenv("GROK_WORK_CURSOR_API_KEY", "")
	f := newAuthFixture(t, nil)
	enableUserMCP(t, f.cfg)
	f.cfg.GrokBuildHook = &config.GrokBuildHookConfig{Enabled: true, UserIDs: []string{"member-1"}}
	member, other := signIn(t, f.srv, "member-1", config.WebRoleMember), signIn(t, f.srv, "viewer-1", config.WebRoleViewer)
	tok := createLoginToken(t, f.srv.Handler(), member.sid, member.csrf, "")
	wakeOffered := func() bool {
		t.Helper()
		return strings.Contains(mcpRPC(t, f.srv, tok, "tools/list", nil).Body.String(), `"session_wake"`)
	}

	const path = "/account/settings/cursor-key"
	keys := f.srv.bot.CursorKeys()
	for i, key := range []string{"first-SECRET-key", "second-SECRET-key"} {
		member.post(path, map[string]any{"key": key}).want(200, `"cursorKeySet":true`).wantNot("SECRET")
		if keys.Key("member-1") != key {
			t.Fatalf("save %d did not store the key", i)
		}
		if ev := lastAuditRow(t, f.srv, audit.ActionCursorKeySet, true); ev.Detail["replaced"] != (i == 1) {
			t.Fatalf("audit=%+v", ev)
		}
	}
	member.post(path, map[string]any{"key": "bad SECRET value"}).want(400).wantNot("SECRET")
	if keys.Key("member-1") != "second-SECRET-key" {
		t.Fatal("a refused key replaced the saved one")
	}
	member.get("/account/settings").want(200, `"cursorKeySet":true`).wantNot("SECRET")
	other.get("/account/settings").want(200, `"cursorKeySet":false`)
	if !wakeOffered() {
		t.Fatal("own key: session_wake should be offered")
	}

	// Without the CSRF token, or signed out, nothing changes.
	for _, c := range []struct {
		sid  string
		code int
	}{{member.sid, http.StatusForbidden}, {"", http.StatusUnauthorized}} {
		for _, p := range []string{path, path + "/clear"} {
			if w := webAPIReq(t, f.srv, http.MethodPost, p, c.sid, "", `{"key":"other"}`); w.Code != c.code {
				t.Fatalf("%s status=%d want %d", p, w.Code, c.code)
			}
		}
	}
	if keys.Key("member-1") != "second-SECRET-key" {
		t.Fatal("a refused request changed the key")
	}

	member.post(path+"/clear", nil).want(200, `"cursorKeySet":false`)
	if wakeOffered() {
		t.Fatal("no key at all: session_wake should be gone")
	}
	rows, _ := json.Marshal(append(auditRows(t, f.srv, audit.ActionCursorKeySet), auditRows(t, f.srv, audit.ActionCursorKeyClear)...))
	if strings.Contains(logs.String()+string(rows), "SECRET") {
		t.Fatal("key bytes in a log or the audit trail")
	}
}

// A login token stops at the instant the person chose. A date means the whole
// local day.
func TestAccountAPILoginTokenExpiry(t *testing.T) {
	f := newAuthFixture(t, nil)
	h := f.srv.Handler()
	c := signIn(t, f.srv, "member-1", config.WebRoleMember)
	at := func(day, hour, minute int) time.Time {
		return time.Date(2026, 6, day, hour, minute, 0, 0, time.Local)
	}
	clock := at(15, 12, 0)
	f.srv.loginTokens.SetNow(func() time.Time { return clock })
	works := func(secret string, when time.Time) bool {
		t.Helper()
		clock = when
		defer func() { clock = at(15, 12, 0) }()
		return postedSessionID(postLoginToken(t, h, secret, "/")) != ""
	}

	dated := createLoginToken(t, h, c.sid, c.csrf, "2026-06-15")
	c.get("/account/tokens").want(200, `"expiry":"2026-06-15"`)
	timed := createLoginToken(t, h, c.sid, c.csrf, "2026-06-15T18:30")
	open := createLoginToken(t, h, c.sid, c.csrf, "")
	for name, ok := range map[string]bool{
		"dated, late that day": works(dated, at(15, 23, 30)),
		"dated, next day":      !works(dated, at(16, 0, 0)),
		"timed, before":        works(timed, at(15, 18, 29)),
		"timed, at the time":   !works(timed, at(15, 18, 30)),
		"open, years later":    works(open, at(15, 12, 0).AddDate(8, 0, 0)),
	} {
		if !ok {
			t.Errorf("%s: wrong answer", name)
		}
	}

	// A person can paste a token into the date field, so it is never repeated.
	for _, bad := range []string{"2026-06-14", dated, "soon"} {
		c.post("/account/tokens", map[string]any{"expires": bad}).want(400).wantNot("gl_")
	}
	if n := len(f.srv.loginTokens.ListByOwner("member-1")); n != 3 {
		t.Fatalf("%d tokens, want 3", n)
	}
	raw, err := os.ReadFile(filepath.Join(f.cfg.DataDir, logintoken.FileName))
	if err != nil {
		t.Fatal(err)
	}
	kept := string(raw) + auditText(t, f.srv.audit.Dir())
	for _, secret := range []string{dated, timed, open} {
		if strings.Contains(kept, secret) {
			t.Fatal("a token's secret is in the store or the audit log")
		}
	}
	lastAuditRow(t, f.srv, audit.ActionLoginTokenCreate, false)
}

func TestAccountAPILoginTokensAreTheOwners(t *testing.T) {
	f := newAuthFixture(t, nil)
	h := f.srv.Handler()
	member, admin := signIn(t, f.srv, "member-1", config.WebRoleMember), signIn(t, f.srv, "admin-1", config.WebRoleAdmin)
	secret := createLoginToken(t, h, member.sid, member.csrf, "")
	createLoginToken(t, h, admin.sid, admin.csrf, "")
	memberID, adminID := loginTokenID(t, h, member.sid), loginTokenID(t, h, admin.sid)
	member.get("/account/tokens").want(200, memberID).wantNot(adminID, secret)
	admin.get("/account/tokens").want(200, adminID).wantNot(memberID, secret)
	alive := func(when string) {
		t.Helper()
		if len(f.srv.loginTokens.ListByOwner("member-1")) != 1 || postedSessionID(postLoginToken(t, h, secret, "/")) == "" {
			t.Fatalf("%s changed the member's token", when)
		}
	}
	args := map[string]any{"id": memberID}
	admin.post("/account/tokens/revoke", args).want(404)
	alive("another person's revoke")
	noCSRF := member
	noCSRF.csrf = "not-the-token"
	noCSRF.post("/account/tokens", nil).want(403)
	noCSRF.post("/account/tokens/revoke", args).want(403)
	alive("a request without CSRF")
	member.post("/account/tokens/revoke", args).want(200)
	if postedSessionID(postLoginToken(t, h, secret, "/")) != "" {
		t.Fatal("revoked token still logs in")
	}
	lastAuditRow(t, f.srv, audit.ActionLoginTokenRevoke, true)

	// With web auth off there is no account to own a token.
	srv, _, _ := testServer(t)
	off := signInOpen(t, srv)
	off.post("/account/tokens", nil).want(403).wantNot("gl_")
}

// A session made with a login token cannot make or end tokens, also not after
// it was renewed or the server restarted.
func TestAccountAPITokenSessionCannotManageTokens(t *testing.T) {
	f := newAuthFixture(t, nil)
	h := f.srv.Handler()
	owner := signIn(t, f.srv, "member-1", config.WebRoleMember)
	secret := createLoginToken(t, h, owner.sid, owner.csrf, "")
	id := loginTokenID(t, h, owner.sid)
	sid := postedSessionID(postLoginToken(t, h, secret, "/"))
	c := webClient{t: t, srv: f.srv, sid: sid, csrf: csrfFor(t, h, sid)}
	refused := func() {
		t.Helper()
		c.get("/whoami").want(200, "member-1")
		c.get("/account/tokens").want(403).wantNot(id)
		c.post("/account/tokens", nil).want(403).wantNot("gl_")
		c.post("/account/tokens/revoke", map[string]any{"id": id}).want(403)
		if len(f.srv.loginTokens.ListByOwner("member-1")) != 1 {
			t.Fatal("a token session changed the tokens")
		}
	}
	refused()

	ageSession(f.srv, sid)
	w := webAPIReq(t, f.srv, http.MethodGet, "/whoami", sid, "", "")
	if postedSessionID(w) != sid {
		t.Fatal("session not renewed")
	}
	refused()

	reloaded, err := newSessionStore(f.cfg.DataDir)
	if err != nil {
		t.Fatal(err)
	}
	f.srv.webSessions = reloaded
	refused()
}

// ageSession leaves a session so little life that its next request renews it.
func ageSession(srv *Server, sid string) {
	srv.webSessions.mu.Lock()
	defer srv.webSessions.mu.Unlock()
	s := srv.webSessions.sessions[sid]
	s.ExpiresAt = time.Now().Add(12 * time.Hour)
	srv.webSessions.sessions[sid] = s
}

// The app never loads a server page, so the API has to keep a session alive.
func TestAccountAPIRenewsTheSessionCookie(t *testing.T) {
	srv, _, _ := authOnServer(t)
	c := signIn(t, srv, "member-1", config.WebRoleMember)
	cookie := func() *http.Cookie {
		t.Helper()
		w := webAPIReq(t, srv, http.MethodGet, "/projects", c.sid, "", "")
		for _, ck := range w.Result().Cookies() {
			if ck.Name == sessionCookieName {
				return ck
			}
		}
		return nil
	}
	if cookie() != nil {
		t.Fatal("a new session was sent again")
	}
	ageSession(srv, c.sid)
	if ck := cookie(); ck == nil || ck.Value != c.sid || ck.MaxAge != int(sessionTTL.Seconds()) {
		t.Fatalf("cookie=%+v", ck)
	}
}

func TestGitHubImageAPI(t *testing.T) {
	srv := workflowServer(t)
	c := signInOpen(t, srv)
	var fetched int
	ctype, body := "application/octet-stream", githubImagePNG
	srv.githubImageGet = func(context.Context, string) (string, []byte, error) {
		fetched++
		return ctype, body, nil
	}
	image := func(project, u string) webReply {
		t.Helper()
		return c.get("/projects/" + project + "/github-images?u=" + url.QueryEscape(u))
	}
	const asset = "https://github.com/user-attachments/assets/"

	// Refused before anything is fetched: the fetch uses the server's login.
	image("proj", "https://github.com/acme/app/raw/main/secret.png").want(400)
	image("nope", asset+"abcd").want(404)
	if fetched != 0 {
		t.Fatal("fetched a refused image")
	}
	for range 2 {
		w := webAPIReq(t, srv, http.MethodGet, "/projects/proj/github-images?u="+asset+"abcd", "", "", "")
		if w.Code != 200 || w.Header().Get("Content-Type") != "image/png" || !bytes.Equal(w.Body.Bytes(), githubImagePNG) {
			t.Fatalf("status=%d type=%q", w.Code, w.Header().Get("Content-Type"))
		}
	}
	if fetched != 1 {
		t.Fatalf("fetched %d times, want 1", fetched)
	}
	ctype, body = "text/html", []byte("<html>nope</html>")
	image("proj", asset+"page").want(415).wantNot("<html>")
}
