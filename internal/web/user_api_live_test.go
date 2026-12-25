package web

import (
	"net/http"
	"strings"
	"testing"

	"github.com/acoshift/grokwork/internal/audit"
	"github.com/acoshift/grokwork/internal/bot"
	"github.com/acoshift/grokwork/internal/config"
	"github.com/acoshift/grokwork/internal/sessionstore"
)

// userAPITokenFor signs a role in and mints its phone token.
func userAPITokenFor(t *testing.T, srv *Server, actor string, role config.WebRole) string {
	t.Helper()
	sid, _, err := srv.LoginAs(actor, actor, role)
	if err != nil {
		t.Fatal(err)
	}
	h := srv.Handler()
	return createLoginToken(t, h, sid, csrfFor(t, h, sid), "")
}

func TestUserAPISessionLive(t *testing.T) {
	srv, cfg, _ := authOnServer(t)
	enableUserAPI(t, cfg)
	tok := mintMemberLoginToken(t, srv)
	for id, e := range map[string]sessionstore.Entry{
		"w_live": {Project: "proj", OwnerID: "member-1"},
		// Another person's PR question is private.
		"w_ask": {Project: "proj", SessionKind: sessionstore.SessionKindPRAsk, AskPRKey: "acme/app#9", OwnerID: "other"},
	} {
		if err := srv.sessions.Set(id, e); err != nil {
			t.Fatal(err)
		}
		if err := bot.SeedActiveRunForTest(srv.bot, id, "proj", "the prompt", "partial reply"); err != nil {
			t.Fatal(err)
		}
	}
	w := userAPIReq(t, srv, http.MethodGet, "/api/user/v1/sessions/w_live/live", tok, "", "")
	out := userAPIDecodeMap(t, w.Body)
	if w.Code != http.StatusOK || out["running"] != true || out["liveText"] != "partial reply" || out["prompt"] != "the prompt" {
		t.Fatalf("status=%d out=%v", w.Code, out)
	}
	if got := userAPIReq(t, srv, http.MethodGet, "/api/user/v1/sessions/w_live/status", tok, "", "").Body.String(); strings.Contains(got, "partial reply") {
		t.Fatal("status must stay free of reply text")
	}
	for _, id := range []string{"w_ask", "nope"} {
		if w := userAPIReq(t, srv, http.MethodGet, "/api/user/v1/sessions/"+id+"/live", tok, "", ""); w.Code != http.StatusNotFound {
			t.Fatalf("%s status=%d", id, w.Code)
		}
	}
}

func TestUserAPIPRAskGet(t *testing.T) {
	srv, cfg, _ := revertServer(t)
	enableUserAPI(t, cfg)
	tok := mintMemberLoginToken(t, srv)
	const path = "/api/user/v1/prs/acme/app/9/ask"
	ask := func(id, owner, text string) {
		t.Helper()
		if err := srv.sessions.Set(id, sessionstore.Entry{
			Project: "proj", SessionKind: sessionstore.SessionKindPRAsk, AskPRKey: "acme/app#9", OwnerID: owner,
		}); err != nil {
			t.Fatal(err)
		}
		if err := bot.SeedActiveRunForTest(srv.bot, id, "proj", "q", text); err != nil {
			t.Fatal(err)
		}
	}
	ask("w_other", "other", "their answer")
	w := userAPIReq(t, srv, http.MethodGet, path, tok, "", "")
	if w.Code != http.StatusOK || strings.Contains(w.Body.String(), "their answer") || strings.Contains(w.Body.String(), "w_other") {
		t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
	}
	ask("w_mine", "member-1", "my answer")
	out := userAPIDecodeMap(t, userAPIReq(t, srv, http.MethodGet, path, tok, "", "").Body)
	if out["sessionId"] != "w_mine" || out["liveText"] != "my answer" {
		t.Fatalf("out=%v", out)
	}
}

func TestUserAPIPickers(t *testing.T) {
	srv, cfg, sha := revertServer(t)
	enableUserAPI(t, cfg)
	cfg.WebAuth.Features.StartSessions = true
	member := mintMemberLoginToken(t, srv)
	viewer := userAPITokenFor(t, srv, "viewer-1", config.WebRoleViewer)
	get := func(tok, path string) map[string]any {
		t.Helper()
		w := userAPIReq(t, srv, http.MethodGet, "/api/user/v1/projects/proj/"+path, tok, "", "")
		if w.Code != http.StatusOK {
			t.Fatalf("%s status=%d body=%s", path, w.Code, w.Body.String())
		}
		return userAPIDecodeMap(t, w.Body)
	}
	if groups := get(member, "models")["groups"].([]any); len(groups) == 0 {
		t.Fatal("member got no models")
	}
	for _, path := range []string{"commits", "commits/" + sha} {
		if got := get(member, path)["cherryPickTargets"].([]any); len(got) != 1 || got[0] != "staging" {
			t.Fatalf("%s targets=%v", path, got)
		}
	}
	if w := userAPIReq(t, srv, http.MethodGet, "/api/user/v1/projects/hidden/models", member, "", ""); w.Code != http.StatusNotFound {
		t.Fatalf("hidden project status=%d", w.Code)
	}
	if groups := get(viewer, "models")["groups"].([]any); len(groups) != 0 {
		t.Fatalf("viewer models=%v", groups)
	}
	if got := get(viewer, "commits")["cherryPickTargets"].([]any); len(got) != 0 {
		t.Fatalf("viewer targets=%v", got)
	}
}

func TestUserAPICodeTokens(t *testing.T) {
	out := map[string]any{"path": "a.go", "content": "package a\n\n// hi"}
	userAPICodeTokens(out)
	rows := out["tokens"].([][][2]string)
	if len(rows) != 3 || rows[0][0] != [2]string{"kw", "package"} || len(rows[1]) != 0 || rows[2][0] != [2]string{"com", "// hi"} {
		t.Fatalf("rows=%v", rows)
	}
	plain := map[string]any{"path": "a.txt", "content": "x"}
	userAPICodeTokens(plain)
	if _, ok := plain["tokens"]; ok {
		t.Fatal("unknown language should have no tokens")
	}
}

func TestUserAPICursorKey(t *testing.T) {
	f := newAuthFixture(t, nil)
	enableUserAPI(t, f.cfg)
	tok := mintMemberLoginToken(t, f.srv)
	const base = "/api/user/v1/account/settings"
	do := func(method, path, body string, want int) string {
		t.Helper()
		w := userAPIReq(t, f.srv, method, path, tok, "", body)
		if w.Code != want || strings.Contains(w.Body.String(), "SECRET") {
			t.Fatalf("%s %s status=%d body=%s", method, path, w.Code, w.Body.String())
		}
		return w.Body.String()
	}
	if got := do(http.MethodGet, base, "", 200); !strings.Contains(got, `"cursorKeySet":false`) {
		t.Fatal(got)
	}
	if got := do(http.MethodPost, base+"/cursor-key", `{"key":"SECRET-1"}`, 200); !strings.Contains(got, `"cursorKeySet":true`) {
		t.Fatal(got)
	}
	if f.srv.bot.CursorKeys().Key("member-1") != "SECRET-1" {
		t.Fatal("key not saved")
	}
	if ev := lastAudit(t, f, audit.ActionCursorKeySet); !ev.OK || ev.Actor != "member-1" {
		t.Fatalf("audit=%+v", ev)
	}
	do(http.MethodPost, base+"/cursor-key", `{"key":"bad SECRET"}`, 400)
	if f.srv.bot.CursorKeys().Key("member-1") != "SECRET-1" {
		t.Fatal("a refused key replaced the saved one")
	}
	if got := do(http.MethodPost, base+"/cursor-key/clear", "", 200); !strings.Contains(got, `"cursorKeySet":false`) {
		t.Fatal(got)
	}
}
