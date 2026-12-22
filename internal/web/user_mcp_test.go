package web

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/acoshift/grokwork/internal/apitoken"
	"github.com/acoshift/grokwork/internal/bot"
	"github.com/acoshift/grokwork/internal/config"
	"github.com/acoshift/grokwork/internal/gitworktree"
)

func enableUserMCP(t *testing.T, cfg *config.Config) {
	t.Helper()
	if err := cfg.SetUserMCPEnabled(true); err != nil {
		t.Fatal(err)
	}
}

func mcpPOST(t *testing.T, srv *Server, bearer, cookieSID, body string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, "/mcp/user", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	if bearer != "" {
		req.Header.Set("Authorization", "Bearer "+bearer)
	}
	if cookieSID != "" {
		req.AddCookie(sessCookie(cookieSID))
	}
	w := httptest.NewRecorder()
	srv.Handler().ServeHTTP(w, req)
	return w
}

func mcpRPC(t *testing.T, srv *Server, bearer, method string, params any) *httptest.ResponseRecorder {
	t.Helper()
	payload := map[string]any{"jsonrpc": "2.0", "id": 1, "method": method}
	if params != nil {
		payload["params"] = params
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		t.Fatal(err)
	}
	return mcpPOST(t, srv, bearer, "", string(raw))
}

func mcpTool(t *testing.T, srv *Server, bearer, name string, args map[string]any) (map[string]any, bool, *httptest.ResponseRecorder) {
	t.Helper()
	w := mcpRPC(t, srv, bearer, "tools/call", map[string]any{"name": name, "arguments": args})
	if w.Code != http.StatusOK {
		return nil, false, w
	}
	var resp struct {
		Result struct {
			Content []struct {
				Text string `json:"text"`
			} `json:"content"`
			IsError bool `json:"isError"`
		} `json:"result"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode tools/call: %v body=%s", err, w.Body.String())
	}
	if len(resp.Result.Content) == 0 {
		t.Fatalf("tools/call missing content: %s", w.Body.String())
	}
	if resp.Result.IsError {
		return map[string]any{"error": resp.Result.Content[0].Text}, true, w
	}
	var out map[string]any
	if err := json.Unmarshal([]byte(resp.Result.Content[0].Text), &out); err != nil {
		t.Fatalf("tool result json: %v text=%s", err, resp.Result.Content[0].Text)
	}
	return out, false, w
}

func mintMemberLoginToken(t *testing.T, srv *Server) string {
	t.Helper()
	sid, _, err := srv.LoginAs("member-1", "Member", config.WebRoleMember)
	if err != nil {
		t.Fatal(err)
	}
	h := srv.Handler()
	return createLoginToken(t, h, sid, csrfFor(t, h, sid), "")
}

func TestUserMCPDisabled404(t *testing.T) {
	f := newAuthFixture(t, nil)
	secret := mintMemberLoginToken(t, f.srv)
	w := mcpRPC(t, f.srv, secret, "ping", nil)
	if w.Code != http.StatusNotFound {
		t.Fatalf("disabled userMCP status=%d body=%s", w.Code, w.Body.String())
	}
}

func TestUserMCPAuthOff404EvenIfFlagOn(t *testing.T) {
	srv, cfg, _ := testServer(t)
	cfg.UserMCP = &config.UserMCPConfig{Enabled: true}
	if cfg.WebAuthEnabled() {
		t.Fatal("test server must have auth off")
	}
	w := mcpRPC(t, srv, "gl_aaaaaaaaaaaaaaaa_secret", "ping", nil)
	if w.Code != http.StatusNotFound {
		t.Fatalf("auth-off userMCP status=%d body=%s", w.Code, w.Body.String())
	}
}

func TestUserMCPAuthFailures(t *testing.T) {
	f := newAuthFixture(t, nil)
	enableUserMCP(t, f.cfg)
	secret := mintMemberLoginToken(t, f.srv)
	sid, _, err := f.srv.LoginAs("member-1", "Member", config.WebRoleMember)
	if err != nil {
		t.Fatal(err)
	}

	missing := mcpPOST(t, f.srv, "", "", `{"jsonrpc":"2.0","id":1,"method":"ping"}`)
	if missing.Code != http.StatusUnauthorized {
		t.Fatalf("missing bearer status=%d", missing.Code)
	}

	bad := mcpRPC(t, f.srv, "gl_aaaaaaaaaaaaaaaa_not-the-secret", "ping", nil)
	if bad.Code != http.StatusUnauthorized {
		t.Fatalf("bad token status=%d", bad.Code)
	}

	apiWire, _ := mintAPIToken(t, f.srv, apitoken.CapsMask{})
	gw := mcpRPC(t, f.srv, apiWire, "ping", nil)
	if gw.Code != http.StatusUnauthorized {
		t.Fatalf("gw_ bearer status=%d body=%s", gw.Code, gw.Body.String())
	}

	cookieOnly := mcpPOST(t, f.srv, "", sid, `{"jsonrpc":"2.0","id":1,"method":"ping"}`)
	if cookieOnly.Code != http.StatusUnauthorized {
		t.Fatalf("cookie-only status=%d", cookieOnly.Code)
	}

	ok := mcpRPC(t, f.srv, secret, "ping", nil)
	if ok.Code != http.StatusOK {
		t.Fatalf("good gl_ ping status=%d body=%s", ok.Code, ok.Body.String())
	}
	if cookies := ok.Result().Cookies(); len(cookies) != 0 {
		t.Fatalf("MCP success set cookies: %v", cookies)
	}
}

func TestUserMCPWhoami(t *testing.T) {
	f := newAuthFixture(t, nil)
	enableUserMCP(t, f.cfg)
	secret := mintMemberLoginToken(t, f.srv)

	init := mcpRPC(t, f.srv, secret, "initialize", map[string]any{})
	if init.Code != http.StatusOK {
		t.Fatalf("initialize status=%d body=%s", init.Code, init.Body.String())
	}
	if !strings.Contains(init.Body.String(), `"grokwork-user"`) {
		t.Fatalf("initialize missing server name: %s", init.Body.String())
	}

	out, isErr, w := mcpTool(t, f.srv, secret, "whoami", nil)
	if w.Code != http.StatusOK || isErr {
		t.Fatalf("whoami status=%d err=%v body=%s", w.Code, isErr, w.Body.String())
	}
	if out["actorId"] != "member-1" {
		t.Fatalf("actorId=%v", out["actorId"])
	}
	if out["role"] != "member" {
		t.Fatalf("role=%v", out["role"])
	}
}

func TestUserMCPRevokeStopsBearerCookieSurvives(t *testing.T) {
	f := newAuthFixture(t, nil)
	enableUserMCP(t, f.cfg)
	h := f.srv.Handler()
	owner, _, err := f.srv.LoginAs("member-1", "Member", config.WebRoleMember)
	if err != nil {
		t.Fatal(err)
	}
	secret := createLoginToken(t, h, owner, csrfFor(t, h, owner), "")
	tokenID := loginTokenID(t, h, owner)

	login := postLoginToken(t, h, secret, "/")
	cookieSID := postedSessionID(login)
	if cookieSID == "" {
		t.Fatal("POST /login did not mint a cookie session")
	}

	ok := mcpRPC(t, f.srv, secret, "ping", nil)
	if ok.Code != http.StatusOK {
		t.Fatalf("pre-revoke MCP status=%d", ok.Code)
	}

	rev := postAuthedForm(t, h, http.MethodPost, "/account/tokens/revoke", owner, url.Values{
		"csrf": {csrfFor(t, h, owner)},
		"id":   {tokenID},
	})
	if rev.Code < 300 || rev.Code >= 400 {
		t.Fatalf("revoke status=%d body=%s", rev.Code, rev.Body.String())
	}

	denied := mcpRPC(t, f.srv, secret, "ping", nil)
	if denied.Code != http.StatusUnauthorized {
		t.Fatalf("revoked MCP status=%d body=%s", denied.Code, denied.Body.String())
	}

	page := authedGet(t, h, "/", cookieSID)
	if page.Code != http.StatusOK {
		t.Fatalf("cookie session after revoke status=%d", page.Code)
	}
}

func TestUserMCPLoginTokenStillNotAPIBearer(t *testing.T) {
	f := newAuthFixture(t, nil)
	enableUserMCP(t, f.cfg)
	secret := mintMemberLoginToken(t, f.srv)
	if err := f.cfg.SetAPIEnabled(true); err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodGet, "/api/v1/whoami", nil)
	req.Header.Set("Authorization", "Bearer "+secret)
	w := httptest.NewRecorder()
	f.srv.Handler().ServeHTTP(w, req)
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("gl_ on /api/v1/whoami status=%d body=%s", w.Code, w.Body.String())
	}
}

func TestUserMCPSessionStartDiscordPrefer(t *testing.T) {
	srv, cfg, b := fixEnabledServer(t)
	t.Cleanup(func() { bot.WaitIdleForTest(b, 5*time.Second) })
	enableUserMCP(t, cfg)
	secret := mintMemberLoginToken(t, srv)

	out, isErr, w := mcpTool(t, srv, secret, "session_start", map[string]any{
		"project": "proj",
		"prompt":  "add a widget and open a PR",
		"title":   "Ship the widget",
		"mode":    "investigate",
	})
	if w.Code != http.StatusOK || isErr {
		t.Fatalf("session_start status=%d err=%v body=%s out=%v", w.Code, isErr, w.Body.String(), out)
	}
	if out["sessionId"] != "th-web-1" {
		t.Fatalf("sessionId=%v want discord thread th-web-1", out["sessionId"])
	}
	if discord, _ := out["discordUrl"].(string); discord == "" {
		t.Fatalf("discordUrl empty: %v", out)
	}
}

func TestUserMCPSessionStartWebNativeFallback(t *testing.T) {
	srv, cfg, b := fixEnabledServer(t)
	t.Cleanup(func() { bot.WaitIdleForTest(b, 5*time.Second) })
	bot.SetThreadAPIForTest(b, nil)
	enableUserMCP(t, cfg)
	secret := mintMemberLoginToken(t, srv)

	out, isErr, w := mcpTool(t, srv, secret, "session_start", map[string]any{
		"project": "proj",
		"prompt":  "investigate the flake",
		"mode":    "investigate",
	})
	if w.Code != http.StatusOK || isErr {
		t.Fatalf("session_start status=%d err=%v body=%s out=%v", w.Code, isErr, w.Body.String(), out)
	}
	id, _ := out["sessionId"].(string)
	if !gitworktree.IsWebUnitID(id) {
		t.Fatalf("sessionId=%q want web-native w_*", id)
	}
}

func TestUserMCPViewerCannotStart(t *testing.T) {
	srv, cfg, _ := fixEnabledServer(t)
	enableUserMCP(t, cfg)
	sid, _, err := srv.LoginAs("viewer-1", "Viewer", config.WebRoleViewer)
	if err != nil {
		t.Fatal(err)
	}
	h := srv.Handler()
	secret := createLoginToken(t, h, sid, csrfFor(t, h, sid), "")

	list := mcpRPC(t, srv, secret, "tools/list", nil)
	if list.Code != http.StatusOK {
		t.Fatalf("tools/list status=%d body=%s", list.Code, list.Body.String())
	}
	if strings.Contains(list.Body.String(), `"session_start"`) {
		t.Fatalf("viewer tools/list leaked session_start: %s", list.Body.String())
	}

	out, isErr, w := mcpTool(t, srv, secret, "session_start", map[string]any{
		"project": "proj",
		"prompt":  "do the thing",
	})
	if w.Code != http.StatusOK {
		t.Fatalf("viewer start HTTP status=%d", w.Code)
	}
	if !isErr {
		t.Fatalf("viewer session_start succeeded: %v", out)
	}
}
