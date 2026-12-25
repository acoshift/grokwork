package web

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/acoshift/grokwork/internal/apitoken"
	"github.com/acoshift/grokwork/internal/bot"
	"github.com/acoshift/grokwork/internal/config"
	"github.com/acoshift/grokwork/internal/inbox"
	"github.com/acoshift/grokwork/internal/sessionstore"
)

func enableUserAPI(t *testing.T, cfg *config.Config) {
	t.Helper()
	if err := cfg.SetUserAPIEnabled(true); err != nil {
		t.Fatal(err)
	}
}

func userAPIReq(t *testing.T, srv *Server, method, path, bearer, cookieSID, body string) *httptest.ResponseRecorder {
	t.Helper()
	var r *http.Request
	if body != "" {
		r = httptest.NewRequest(method, path, strings.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
	} else {
		r = httptest.NewRequest(method, path, nil)
	}
	if bearer != "" {
		r.Header.Set("Authorization", "Bearer "+bearer)
	}
	if cookieSID != "" {
		r.AddCookie(sessCookie(cookieSID))
	}
	w := httptest.NewRecorder()
	srv.Handler().ServeHTTP(w, r)
	return w
}

func mintUserAPIAdminToken(t *testing.T, srv *Server) string {
	t.Helper()
	sid, _, err := srv.LoginAs("admin-1", "Admin", config.WebRoleAdmin)
	if err != nil {
		t.Fatal(err)
	}
	h := srv.Handler()
	return createLoginToken(t, h, sid, csrfFor(t, h, sid), "")
}

func TestUserAPIDisabled404(t *testing.T) {
	f := newAuthFixture(t, nil)
	secret := mintMemberLoginToken(t, f.srv)
	w := userAPIReq(t, f.srv, http.MethodGet, "/api/user/v1/whoami", secret, "", "")
	if w.Code != http.StatusNotFound {
		t.Fatalf("disabled userAPI status=%d body=%s", w.Code, w.Body.String())
	}
}

func TestUserAPIAuthOff404EvenIfFlagOn(t *testing.T) {
	srv, cfg, _ := testServer(t)
	cfg.UserAPI = &config.UserAPIConfig{Enabled: true}
	if cfg.WebAuthEnabled() {
		t.Fatal("test server must have auth off")
	}
	w := userAPIReq(t, srv, http.MethodGet, "/api/user/v1/whoami", "gl_aaaaaaaaaaaaaaaa_secret", "", "")
	if w.Code != http.StatusNotFound {
		t.Fatalf("auth-off userAPI status=%d body=%s", w.Code, w.Body.String())
	}
}

func TestUserAPIAuthFailures(t *testing.T) {
	f := newAuthFixture(t, nil)
	enableUserAPI(t, f.cfg)
	secret := mintMemberLoginToken(t, f.srv)
	sid, _, err := f.srv.LoginAs("member-1", "Member", config.WebRoleMember)
	if err != nil {
		t.Fatal(err)
	}

	missing := userAPIReq(t, f.srv, http.MethodGet, "/api/user/v1/whoami", "", "", "")
	if missing.Code != http.StatusUnauthorized {
		t.Fatalf("missing bearer status=%d", missing.Code)
	}
	bad := userAPIReq(t, f.srv, http.MethodGet, "/api/user/v1/whoami", "gl_aaaaaaaaaaaaaaaa_not-the-secret", "", "")
	if bad.Code != http.StatusUnauthorized {
		t.Fatalf("bad token status=%d", bad.Code)
	}
	apiWire, _ := mintAPIToken(t, f.srv, apitoken.CapsMask{})
	gw := userAPIReq(t, f.srv, http.MethodGet, "/api/user/v1/whoami", apiWire, "", "")
	if gw.Code != http.StatusUnauthorized {
		t.Fatalf("gw_ bearer status=%d body=%s", gw.Code, gw.Body.String())
	}
	cookieOnly := userAPIReq(t, f.srv, http.MethodGet, "/api/user/v1/whoami", "", sid, "")
	if cookieOnly.Code != http.StatusUnauthorized {
		t.Fatalf("cookie-only status=%d", cookieOnly.Code)
	}
	ok := userAPIReq(t, f.srv, http.MethodGet, "/api/user/v1/whoami", secret, "", "")
	if ok.Code != http.StatusOK {
		t.Fatalf("good gl_ status=%d body=%s", ok.Code, ok.Body.String())
	}
	if cookies := ok.Result().Cookies(); len(cookies) != 0 {
		t.Fatalf("user API success set cookies: %v", cookies)
	}
}

func TestUserAPIGLRejectedOnAPIv1(t *testing.T) {
	f := newAuthFixture(t, nil)
	enableUserAPI(t, f.cfg)
	if err := f.cfg.SetAPIEnabled(true); err != nil {
		t.Fatal(err)
	}
	secret := mintMemberLoginToken(t, f.srv)
	w := userAPIReq(t, f.srv, http.MethodGet, "/api/v1/whoami", secret, "", "")
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("gl_ on /api/v1 status=%d body=%s", w.Code, w.Body.String())
	}
}

func TestUserAPIViewerCannotStartMergeOrConfig(t *testing.T) {
	f := newAuthFixture(t, func(cfg *config.Config) {
		cfg.WebAuth.Features.StartSessions = true
		cfg.WebAuth.Features.Merge = true
	})
	enableUserAPI(t, f.cfg)
	secret := mintViewerLoginToken(t, f.srv)

	start := userAPIReq(t, f.srv, http.MethodPost, "/api/user/v1/projects/proj/sessions", secret, "", `{"prompt":"hi"}`)
	if start.Code != http.StatusNotFound && start.Code != http.StatusForbidden {
		t.Fatalf("viewer start status=%d body=%s", start.Code, start.Body.String())
	}
	merge := userAPIReq(t, f.srv, http.MethodPost, "/api/user/v1/prs/acme/app/1/merge", secret, "", `{}`)
	if merge.Code != http.StatusNotFound && merge.Code != http.StatusForbidden {
		t.Fatalf("viewer merge status=%d body=%s", merge.Code, merge.Body.String())
	}
	cfg := userAPIReq(t, f.srv, http.MethodGet, "/api/user/v1/config", secret, "", "")
	if cfg.Code != http.StatusForbidden && cfg.Code != http.StatusNotFound {
		t.Fatalf("viewer config status=%d body=%s", cfg.Code, cfg.Body.String())
	}
}

func TestUserAPIMemberWithoutMergeCannotMerge(t *testing.T) {
	f := newAuthFixture(t, func(cfg *config.Config) {
		cfg.WebAuth.Features.Merge = false
		cfg.WebAuth.Features.GitHubWrites = true
	})
	enableUserAPI(t, f.cfg)
	secret := mintMemberLoginToken(t, f.srv)
	w := userAPIReq(t, f.srv, http.MethodPost, "/api/user/v1/prs/acme/app/1/merge", secret, "", `{}`)
	if w.Code != http.StatusNotFound {
		t.Fatalf("merge feature off status=%d body=%s", w.Code, w.Body.String())
	}
}

func TestUserAPIMemberWithoutGitHubWritesCannotGitHubReview(t *testing.T) {
	f := newAuthFixture(t, func(cfg *config.Config) {
		cfg.WebAuth.Features.GitHubWrites = false
	})
	enableUserAPI(t, f.cfg)
	secret := mintMemberLoginToken(t, f.srv)
	w := userAPIReq(t, f.srv, http.MethodPost, "/api/user/v1/prs/acme/app/1/github-reviews", secret, "", `{"verdict":"approve"}`)
	if w.Code != http.StatusNotFound {
		t.Fatalf("githubWrites off status=%d body=%s", w.Code, w.Body.String())
	}
}

func TestUserAPISessionGetVisibleNotOwnerOnly(t *testing.T) {
	f := newAuthFixture(t, nil)
	enableUserAPI(t, f.cfg)
	if err := f.srv.sessions.Set("w_visible", sessionstore.Entry{
		Project: "proj", OwnerID: "someone-else", Goal: "shared work",
	}); err != nil {
		t.Fatal(err)
	}
	secret := mintMemberLoginToken(t, f.srv)
	w := userAPIReq(t, f.srv, http.MethodGet, "/api/user/v1/sessions/w_visible", secret, "", "")
	if w.Code != http.StatusOK {
		t.Fatalf("visible session status=%d body=%s", w.Code, w.Body.String())
	}
	var out map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	if out["sessionId"] != "w_visible" {
		t.Fatalf("session=%v", out)
	}
	if _, ok := out["cwd"]; ok {
		t.Fatal("session JSON must not include cwd")
	}
	if _, ok := out["branch"]; ok {
		t.Fatal("session JSON must not include branch")
	}
	if _, ok := out["liveText"]; ok {
		t.Fatal("session JSON must not include liveText")
	}
}

func TestUserAPISessionStatusHasLiveFieldsNoPaths(t *testing.T) {
	f := newAuthFixture(t, nil)
	enableUserAPI(t, f.cfg)
	if err := f.srv.sessions.Set("w_case", sessionstore.Entry{
		Project: "proj", OwnerID: "member-1", Goal: "Pay wall", Mode: "case",
		CaseKey: "PROJ-1", Phase: "intake",
		OpenQuestions: []sessionstore.OpenQuestion{{ID: "q1", Text: "Ship?", Status: "open"}},
	}); err != nil {
		t.Fatal(err)
	}
	if err := bot.SeedActiveRunForTest(f.srv.bot, "w_case", "proj", "secret prompt", "live transcript"); err != nil {
		t.Fatal(err)
	}
	secret := mintMemberLoginToken(t, f.srv)
	w := userAPIReq(t, f.srv, http.MethodGet, "/api/user/v1/sessions/w_case/status", secret, "", "")
	if w.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
	}
	body := w.Body.String()
	for _, leak := range []string{`"cwd"`, `"branch"`, `"liveText"`, `"LiveText"`} {
		if strings.Contains(body, leak) {
			t.Fatalf("status leaked %s: %s", leak, body)
		}
	}
	var out map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	if out["caseKey"] != "PROJ-1" {
		t.Fatalf("caseKey=%v", out["caseKey"])
	}
	if out["casePhase"] != "intake" {
		t.Fatalf("casePhase=%v", out["casePhase"])
	}
	if out["openQuestionCount"] != float64(1) {
		t.Fatalf("openQuestionCount=%v", out["openQuestionCount"])
	}
	if _, ok := out["elapsed"]; !ok {
		t.Fatal("elapsed missing")
	}
	if _, ok := out["phases"]; !ok {
		t.Fatal("phases missing")
	}
	started, _ := out["startedAt"].(string)
	if started == "" {
		t.Fatal("startedAt missing")
	}
}

func TestUserAPIHiddenProjectInboxAndSearch(t *testing.T) {
	f := newAuthFixture(t, func(cfg *config.Config) {
		cfg.Projects["secret"] = config.ProjectConfig{Path: cfg.Projects["proj"].Path, AllowedUserIDs: []string{"admin-1"}}
	})
	enableUserAPI(t, f.cfg)
	if f.srv.bot != nil && f.srv.bot.Inbox() != nil {
		_, _ = f.srv.bot.Inbox().Append("member-1", inbox.Item{Subject: "hidden", Project: "secret", Kind: "run.done"})
		_, _ = f.srv.bot.Inbox().Append("member-1", inbox.Item{Subject: "visible", Project: "proj", Kind: "run.done"})
	}
	secret := mintMemberLoginToken(t, f.srv)
	w := userAPIReq(t, f.srv, http.MethodGet, "/api/user/v1/inbox", secret, "", "")
	if w.Code != http.StatusOK {
		t.Fatalf("inbox status=%d body=%s", w.Code, w.Body.String())
	}
	if strings.Contains(w.Body.String(), "hidden") {
		t.Fatalf("hidden inbox row leaked: %s", w.Body.String())
	}
	if !strings.Contains(w.Body.String(), "visible") {
		t.Fatalf("visible inbox row missing: %s", w.Body.String())
	}
	if err := f.srv.sessions.Set("w_hidden", sessionstore.Entry{
		Project: "secret", Goal: "hidden-search-needle", OwnerID: "admin-1",
	}); err != nil {
		t.Fatal(err)
	}
	if err := f.srv.sessions.Set("w_shown", sessionstore.Entry{
		Project: "proj", Goal: "visible-search-needle", OwnerID: "member-1",
	}); err != nil {
		t.Fatal(err)
	}
	hiddenSearch := userAPIReq(t, f.srv, http.MethodGet, "/api/user/v1/search?q=hidden-search-needle", secret, "", "")
	if hiddenSearch.Code != http.StatusOK {
		t.Fatalf("search status=%d body=%s", hiddenSearch.Code, hiddenSearch.Body.String())
	}
	if strings.Contains(hiddenSearch.Body.String(), "w_hidden") || strings.Contains(hiddenSearch.Body.String(), `"project":"secret"`) {
		t.Fatalf("hidden search row leaked: %s", hiddenSearch.Body.String())
	}
	shownSearch := userAPIReq(t, f.srv, http.MethodGet, "/api/user/v1/search?q=visible-search-needle", secret, "", "")
	if !strings.Contains(shownSearch.Body.String(), "visible-search-needle") && !strings.Contains(shownSearch.Body.String(), "w_shown") {
		t.Fatalf("visible search row missing: %s", shownSearch.Body.String())
	}
}

func TestUserAPICaseKeyForbiddenLooksMissing(t *testing.T) {
	f := newAuthFixture(t, func(cfg *config.Config) {
		cfg.Projects["secret"] = config.ProjectConfig{Path: cfg.Projects["proj"].Path, AllowedUserIDs: []string{"admin-1"}}
	})
	enableUserAPI(t, f.cfg)
	if err := f.srv.sessions.Set("w_secret", sessionstore.Entry{
		Project: "secret", Mode: "case", CaseKey: "SECRET-1", Goal: "nope",
	}); err != nil {
		t.Fatal(err)
	}
	secret := mintMemberLoginToken(t, f.srv)
	hidden := userAPIReq(t, f.srv, http.MethodGet, "/api/user/v1/cases/SECRET-1", secret, "", "")
	missing := userAPIReq(t, f.srv, http.MethodGet, "/api/user/v1/cases/SECRET-9", secret, "", "")
	if hidden.Code != http.StatusNotFound || missing.Code != http.StatusNotFound {
		t.Fatalf("hidden=%d missing=%d", hidden.Code, missing.Code)
	}
}

func TestUserAPIFailedBearerRateLimited(t *testing.T) {
	f := newAuthFixture(t, nil)
	enableUserAPI(t, f.cfg)
	f.srv.userAPILimit = newUserAPIAuthLimiter()
	f.srv.userAPILimit.max = 3
	var last *httptest.ResponseRecorder
	for range 4 {
		last = userAPIReq(t, f.srv, http.MethodGet, "/api/user/v1/whoami", "gl_aaaaaaaaaaaaaaaa_bad", "", "")
	}
	if last.Code != http.StatusTooManyRequests {
		t.Fatalf("rate limit status=%d body=%s", last.Code, last.Body.String())
	}
}

func TestUserAPIRevokedTokenCannotRegisterDevice(t *testing.T) {
	f := newAuthFixture(t, nil)
	enableUserAPI(t, f.cfg)
	h := f.srv.Handler()
	sid, _, err := f.srv.LoginAs("member-1", "Member", config.WebRoleMember)
	if err != nil {
		t.Fatal(err)
	}
	secret := createLoginToken(t, h, sid, csrfFor(t, h, sid), "")
	id := loginTokenID(t, h, sid)
	if err := f.srv.loginTokens.Revoke("member-1", id); err != nil {
		t.Fatal(err)
	}
	tok := strings.Repeat("ab", 32)
	w := userAPIReq(t, f.srv, http.MethodPut, "/api/user/v1/devices/phone-1", secret, "", `{"apnsToken":"`+tok+`"}`)
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("revoked register status=%d body=%s", w.Code, w.Body.String())
	}
}

func TestUserAPIAdminConfigGetHasNoSecrets(t *testing.T) {
	f := newAuthFixture(t, func(cfg *config.Config) {
		cfg.DiscordToken = "super-secret-discord"
		cfg.APNs = &config.APNsConfig{Enabled: true, TeamID: "TEAM", KeyID: "KEY", BundleID: "app.x", KeyFile: "/secret/AuthKey.p8"}
	})
	enableUserAPI(t, f.cfg)
	secret := mintUserAPIAdminToken(t, f.srv)
	w := userAPIReq(t, f.srv, http.MethodGet, "/api/user/v1/config", secret, "", "")
	if w.Code != http.StatusOK {
		t.Fatalf("config status=%d body=%s", w.Code, w.Body.String())
	}
	body := w.Body.String()
	for _, leak := range []string{"super-secret-discord", "/secret/AuthKey.p8", "client-secret"} {
		if strings.Contains(body, leak) {
			t.Fatalf("config GET leaked %q: %s", leak, body)
		}
	}
}

func TestUserAPIAdminConfigGetReturnsInviteURL(t *testing.T) {
	f := newAuthFixture(t, func(cfg *config.Config) {
		cfg.DiscordToken = "super-secret-discord"
		cfg.DiscordClientID = "424242424242424242"
	})
	enableUserAPI(t, f.cfg)
	secret := mintUserAPIAdminToken(t, f.srv)
	w := userAPIReq(t, f.srv, http.MethodGet, "/api/user/v1/config", secret, "", "")
	if w.Code != http.StatusOK {
		t.Fatalf("config status=%d body=%s", w.Code, w.Body.String())
	}
	var out map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	want := config.BuildInviteURL("424242424242424242", config.BotInvitePermissions, config.BotInviteScopes)
	if out["inviteURL"] != want {
		t.Fatalf("inviteURL=%v want %s", out["inviteURL"], want)
	}
	if out["clientId"] != "424242424242424242" {
		t.Fatalf("clientId=%v", out["clientId"])
	}
	if out["inviteError"] != "" {
		t.Fatalf("inviteError=%v", out["inviteError"])
	}
	body := w.Body.String()
	if strings.Contains(body, "super-secret-discord") || strings.Contains(body, "discordToken") {
		t.Fatalf("config GET leaked a Discord token: %s", body)
	}

	member := mintMemberLoginToken(t, f.srv)
	denied := userAPIReq(t, f.srv, http.MethodGet, "/api/user/v1/config", member, "", "")
	if denied.Code != http.StatusForbidden && denied.Code != http.StatusNotFound {
		t.Fatalf("member config status=%d body=%s", denied.Code, denied.Body.String())
	}
}

func TestUserAPIInboxAppendSucceedsIfPushOff(t *testing.T) {
	f := newAuthFixture(t, nil)
	enableUserAPI(t, f.cfg)
	if f.srv.bot == nil || f.srv.bot.Inbox() == nil {
		t.Fatal("inbox")
	}
	it, err := f.srv.bot.Inbox().Append("member-1", inbox.Item{Subject: "hello", Kind: "run.done"})
	if err != nil {
		t.Fatal(err)
	}
	if it.Seq == 0 {
		t.Fatal("seq")
	}
}

func TestUserAPIInboxAppendSucceedsIfAPNsFails(t *testing.T) {
	f := newAuthFixture(t, nil)
	enableUserAPI(t, f.cfg)
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	der, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}
	keyPath := filepath.Join(t.TempDir(), "AuthKey.p8")
	if err := os.WriteFile(keyPath, pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der}), 0o600); err != nil {
		t.Fatal(err)
	}
	apple := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, `{"reason":"InternalServerError"}`, http.StatusInternalServerError)
	}))
	t.Cleanup(apple.Close)
	if err := f.cfg.SetAPNs(config.APNsConfig{
		Enabled: true, TeamID: "TEAM", KeyID: "KEY", BundleID: "app.grok.work", KeyFile: keyPath, Sandbox: true,
	}); err != nil {
		t.Fatal(err)
	}
	f.srv.apnsHTTP = apple.Client()
	f.srv.apnsHost = apple.URL
	f.srv.startIOSPush()

	secret := mintMemberLoginToken(t, f.srv)
	tok := strings.Repeat("ab", 32)
	reg := userAPIReq(t, f.srv, http.MethodPut, "/api/user/v1/devices/phone-1", secret, "", `{"apnsToken":"`+tok+`"}`)
	if reg.Code != http.StatusOK {
		t.Fatalf("register status=%d body=%s", reg.Code, reg.Body.String())
	}
	it, err := f.srv.bot.Inbox().Append("member-1", inbox.Item{Subject: "still stored", Kind: "run.done", Project: "proj"})
	if err != nil {
		t.Fatal(err)
	}
	items, err := f.srv.bot.Inbox().List("member-1")
	if err != nil {
		t.Fatal(err)
	}
	if it.Seq == 0 || len(items) == 0 || items[0].Subject != "still stored" {
		t.Fatalf("inbox lost the row: seq=%d items=%v", it.Seq, items)
	}
}

func TestUserAPIInboxRead(t *testing.T) {
	f := newAuthFixture(t, nil)
	enableUserAPI(t, f.cfg)
	if _, err := f.srv.bot.Inbox().Append("member-1", inbox.Item{Subject: "hello", Kind: "run.done", Project: "proj"}); err != nil {
		t.Fatal(err)
	}
	secret := mintMemberLoginToken(t, f.srv)
	w := userAPIReq(t, f.srv, http.MethodPost, "/api/user/v1/inbox/read", secret, "", `{"all":true}`)
	if w.Code != http.StatusOK {
		t.Fatalf("read status=%d body=%s", w.Code, w.Body.String())
	}
}

func TestUserAPISessionGetIncludesOpenQuestions(t *testing.T) {
	f := newAuthFixture(t, nil)
	enableUserAPI(t, f.cfg)
	if err := f.srv.sessions.Set("w_q", sessionstore.Entry{
		Project: "proj", OwnerID: "member-1", Goal: "decide",
		OpenQuestions: []sessionstore.OpenQuestion{{
			ID: "q1", Text: "Ship?", Status: "open", Options: []string{"Yes", "No"},
		}},
	}); err != nil {
		t.Fatal(err)
	}
	secret := mintMemberLoginToken(t, f.srv)
	w := userAPIReq(t, f.srv, http.MethodGet, "/api/user/v1/sessions/w_q", secret, "", "")
	if w.Code != http.StatusOK {
		t.Fatalf("session status=%d body=%s", w.Code, w.Body.String())
	}
	var out map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	qs, _ := out["openQuestions"].([]any)
	if len(qs) != 1 {
		t.Fatalf("openQuestions=%v", out["openQuestions"])
	}
}

func TestUserAPIQuestionAnswerGatesAndRecords(t *testing.T) {
	f := newAuthFixture(t, func(cfg *config.Config) {
		cfg.WebAuth.Features.StartSessions = true
		cfg.Projects["secret"] = config.ProjectConfig{Path: cfg.Projects["proj"].Path, AllowedUserIDs: []string{"admin-1"}}
	})
	enableUserAPI(t, f.cfg)
	if err := f.srv.sessions.Set("w_q", sessionstore.Entry{
		Project: "proj", OwnerID: "member-1", Goal: "decide",
		OpenQuestions: []sessionstore.OpenQuestion{{
			ID: "q1", Text: "Ship?", Status: "open", Options: []string{"Yes", "No"},
		}},
	}); err != nil {
		t.Fatal(err)
	}
	if err := f.srv.sessions.Set("w_secret", sessionstore.Entry{
		Project: "secret", OwnerID: "admin-1", Goal: "hidden",
		OpenQuestions: []sessionstore.OpenQuestion{{ID: "q1", Text: "Ship?", Status: "open", Options: []string{"Yes", "No"}}},
	}); err != nil {
		t.Fatal(err)
	}

	off := newAuthFixture(t, nil)
	enableUserAPI(t, off.cfg)
	if err := off.srv.sessions.Set("w_q", sessionstore.Entry{
		Project: "proj", OwnerID: "member-1",
		OpenQuestions: []sessionstore.OpenQuestion{{ID: "q1", Text: "Ship?", Status: "open", Options: []string{"Yes"}}},
	}); err != nil {
		t.Fatal(err)
	}
	offTok := mintMemberLoginToken(t, off.srv)
	feat := userAPIReq(t, off.srv, http.MethodPost, "/api/user/v1/sessions/w_q/questions/q1/answer", offTok, "", `{"answer":"Yes"}`)
	if feat.Code != http.StatusNotFound {
		t.Fatalf("feature off status=%d body=%s", feat.Code, feat.Body.String())
	}

	viewer := mintViewerLoginToken(t, f.srv)
	vw := userAPIReq(t, f.srv, http.MethodPost, "/api/user/v1/sessions/w_q/questions/q1/answer", viewer, "", `{"answer":"Yes"}`)
	if vw.Code != http.StatusForbidden {
		t.Fatalf("viewer status=%d body=%s", vw.Code, vw.Body.String())
	}

	member := mintMemberLoginToken(t, f.srv)
	hidden := userAPIReq(t, f.srv, http.MethodPost, "/api/user/v1/sessions/w_secret/questions/q1/answer", member, "", `{"answer":"Yes"}`)
	if hidden.Code != http.StatusNotFound {
		t.Fatalf("hidden status=%d body=%s", hidden.Code, hidden.Body.String())
	}
	missing := userAPIReq(t, f.srv, http.MethodPost, "/api/user/v1/sessions/w_q/questions/nope/answer", member, "", `{"answer":"Yes"}`)
	if missing.Code != http.StatusNotFound {
		t.Fatalf("missing question status=%d body=%s", missing.Code, missing.Body.String())
	}
	bad := userAPIReq(t, f.srv, http.MethodPost, "/api/user/v1/sessions/w_q/questions/q1/answer", member, "", `{"answer":"Maybe"}`)
	if bad.Code != http.StatusBadRequest {
		t.Fatalf("bad option status=%d body=%s", bad.Code, bad.Body.String())
	}

	w := userAPIReq(t, f.srv, http.MethodPost, "/api/user/v1/sessions/w_q/questions/q1/answer", member, "", `{"optionIndex":0}`)
	if w.Code != http.StatusOK {
		t.Fatalf("answer status=%d body=%s", w.Code, w.Body.String())
	}
	ent, ok := f.srv.sessions.Get("w_q")
	if !ok || len(ent.OpenQuestions) != 1 || ent.OpenQuestions[0].Status != "answered" || ent.OpenQuestions[0].Answer != "Yes" {
		t.Fatalf("question not recorded: %+v", ent.OpenQuestions)
	}
	again := userAPIReq(t, f.srv, http.MethodPost, "/api/user/v1/sessions/w_q/questions/q1/answer", member, "", `{"answer":"No"}`)
	if again.Code != http.StatusBadRequest {
		t.Fatalf("second answer status=%d body=%s", again.Code, again.Body.String())
	}
}

func TestUserAPIActionsJobLog(t *testing.T) {
	srv, cfg, _ := actionsServer(t)
	enableUserAPI(t, cfg)
	secret := mintMemberLoginToken(t, srv)

	missing := userAPIReq(t, srv, http.MethodGet, "/api/user/v1/projects/proj/actions/runs/99/job", secret, "", "")
	if missing.Code != http.StatusBadRequest {
		t.Fatalf("missing job status=%d body=%s", missing.Code, missing.Body.String())
	}
	hidden := userAPIReq(t, srv, http.MethodGet, "/api/user/v1/projects/secret/actions/runs/99/job?job=1", secret, "", "")
	if hidden.Code != http.StatusNotFound {
		t.Fatalf("hidden project status=%d body=%s", hidden.Code, hidden.Body.String())
	}
	w := userAPIReq(t, srv, http.MethodGet, "/api/user/v1/projects/proj/actions/runs/99/job?job=1", secret, "", "")
	if w.Code != http.StatusOK {
		t.Fatalf("job log status=%d body=%s", w.Code, w.Body.String())
	}
	var out map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	if out["jobId"] != float64(1) {
		t.Fatalf("jobId=%v", out["jobId"])
	}
	logText, _ := out["jobLog"].(string)
	if !strings.Contains(logText, "ok") {
		t.Fatalf("jobLog=%q", logText)
	}
	alias := userAPIReq(t, srv, http.MethodGet, "/api/user/v1/projects/proj/actions/runs/99/job?jobId=1", secret, "", "")
	if alias.Code != http.StatusOK {
		t.Fatalf("jobId alias status=%d body=%s", alias.Code, alias.Body.String())
	}
}

func TestUserAPIAdminCanSetModelRates(t *testing.T) {
	f := newAuthFixture(t, nil)
	enableUserAPI(t, f.cfg)
	member := mintMemberLoginToken(t, f.srv)
	denied := userAPIReq(t, f.srv, http.MethodPost, "/api/user/v1/config/model-rates", member, "", `{"rates":{"grok-4.6":{"inputPerMTok":3}}}`)
	if denied.Code != http.StatusForbidden {
		t.Fatalf("member model-rates status=%d body=%s", denied.Code, denied.Body.String())
	}

	admin := mintUserAPIAdminToken(t, f.srv)
	missing := userAPIReq(t, f.srv, http.MethodPost, "/api/user/v1/config/model-rates", admin, "", `{}`)
	if missing.Code != http.StatusBadRequest {
		t.Fatalf("missing rates status=%d body=%s", missing.Code, missing.Body.String())
	}
	body := `{"rates":{"grok-4.6":{"inputPerMTok":3,"outputPerMTok":15,"cacheReadPerMTok":0.75,"cacheWritePerMTok":3.75}}}`
	w := userAPIReq(t, f.srv, http.MethodPost, "/api/user/v1/config/model-rates", admin, "", body)
	if w.Code != http.StatusOK {
		t.Fatalf("set model-rates status=%d body=%s", w.Code, w.Body.String())
	}
	got, ok := f.cfg.ModelRateFor("grok-4.6")
	if !ok || got.InputPerMTok == nil || *got.InputPerMTok != 3 || got.OutputPerMTok == nil || *got.OutputPerMTok != 15 {
		t.Fatalf("stored rate=%+v ok=%v", got, ok)
	}
	cfgGet := userAPIReq(t, f.srv, http.MethodGet, "/api/user/v1/config", admin, "", "")
	if cfgGet.Code != http.StatusOK {
		t.Fatalf("config get status=%d body=%s", cfgGet.Code, cfgGet.Body.String())
	}
	var snap map[string]any
	if err := json.Unmarshal(cfgGet.Body.Bytes(), &snap); err != nil {
		t.Fatal(err)
	}
	rates, _ := snap["modelRates"].(map[string]any)
	row, _ := rates["grok-4.6"].(map[string]any)
	if row["inputPerMTok"] != float64(3) {
		t.Fatalf("config modelRates=%v", snap["modelRates"])
	}
}

func TestUserAPIIndependentOfUserMCP(t *testing.T) {
	f := newAuthFixture(t, nil)
	enableUserAPI(t, f.cfg)
	if f.cfg.UserMCPEnabled() {
		t.Fatal("mcp should stay off")
	}
	secret := mintMemberLoginToken(t, f.srv)
	w := userAPIReq(t, f.srv, http.MethodGet, "/api/user/v1/whoami", secret, "", "")
	if w.Code != http.StatusOK {
		t.Fatalf("user API with MCP off status=%d body=%s", w.Code, w.Body.String())
	}
	mcp := mcpRPC(t, f.srv, secret, "ping", nil)
	if mcp.Code != http.StatusNotFound {
		t.Fatalf("MCP should stay 404, status=%d", mcp.Code)
	}
}

func TestUserAPIProjectGetForcePushTargets(t *testing.T) {
	f := newAuthFixture(t, nil)
	enableUserAPI(t, f.cfg)
	secret := mintMemberLoginToken(t, f.srv)

	w := userAPIReq(t, f.srv, http.MethodGet, "/api/user/v1/projects/proj", secret, "", "")
	if w.Code != http.StatusOK {
		t.Fatalf("project get status=%d body=%s", w.Code, w.Body.String())
	}
	var out map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	if out["forcePushTargets"] != false {
		t.Fatalf("default forcePushTargets=%v", out["forcePushTargets"])
	}

	if err := f.cfg.SetProjectCherryPickConfig("proj", []string{"staging"}, true); err != nil {
		t.Fatal(err)
	}
	w = userAPIReq(t, f.srv, http.MethodGet, "/api/user/v1/projects/proj", secret, "", "")
	if w.Code != http.StatusOK {
		t.Fatalf("project get after enable status=%d body=%s", w.Code, w.Body.String())
	}
	body := w.Body.String()
	for _, leak := range []string{"tok", "client-secret", "DiscordToken", "apns", "keyFile"} {
		if strings.Contains(body, leak) {
			t.Fatalf("project GET leaked %q: %s", leak, body)
		}
	}
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	if out["forcePushTargets"] != true {
		t.Fatalf("forcePushTargets=%v", out["forcePushTargets"])
	}

	denied := userAPIReq(t, f.srv, http.MethodGet, "/api/user/v1/config", secret, "", "")
	if denied.Code != http.StatusForbidden {
		t.Fatalf("member config GET status=%d body=%s", denied.Code, denied.Body.String())
	}
}

func TestUserAPIProjectGetOptionalScreens(t *testing.T) {
	f := newAuthFixture(t, nil)
	enableUserAPI(t, f.cfg)
	secret := mintMemberLoginToken(t, f.srv)
	check := func(want bool) {
		t.Helper()
		w := userAPIReq(t, f.srv, http.MethodGet, "/api/user/v1/projects/proj", secret, "", "")
		if w.Code != http.StatusOK {
			t.Fatalf("project get status=%d body=%s", w.Code, w.Body.String())
		}
		var out map[string]any
		if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
			t.Fatal(err)
		}
		for _, key := range []string{"linearEnabled", "clickUpEnabled", "deployEnabled", "storageEnabled"} {
			if out[key] != want {
				t.Errorf("%s=%v, want %v", key, out[key], want)
			}
		}
		if strings.Contains(w.Body.String(), "lin_secret") || strings.Contains(w.Body.String(), "pk_secret") {
			t.Fatalf("project GET leaked a key: %s", w.Body.String())
		}
	}
	check(false)

	if err := f.cfg.SetProjectLinear("proj", true, "ENG", "lin_secret", false); err != nil {
		t.Fatal(err)
	}
	if err := f.cfg.SetProjectClickUp("proj", true, "123", "", "", "pk_secret", false); err != nil {
		t.Fatal(err)
	}
	if err := f.cfg.SetProjectDeployEnabled("proj", true); err != nil {
		t.Fatal(err)
	}
	if err := f.cfg.SetProjectStorageGCS("proj", "bucket", "", ""); err != nil {
		t.Fatal(err)
	}
	check(true)
}
