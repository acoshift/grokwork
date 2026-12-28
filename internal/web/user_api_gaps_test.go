package web

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/acoshift/grokwork/internal/bot"
	"github.com/acoshift/grokwork/internal/config"
	"github.com/acoshift/grokwork/internal/grokrun"
	"github.com/acoshift/grokwork/internal/history"
	"github.com/acoshift/grokwork/internal/inbox"
	"github.com/acoshift/grokwork/internal/iosdevice"
	"github.com/acoshift/grokwork/internal/sessionstore"
)

func TestLockScreenCaseCopy(t *testing.T) {
	f := newAuthFixture(t, nil)
	if err := f.srv.sessions.Set("w_case", sessionstore.Entry{
		Project: "proj", Mode: "case", CaseKey: "PROJ-14",
		CustomerTitle:  "Checkout fails after coupon",
		Goal:           "investigate checkout",
		CustomerUpdate: "please refund card 4111 and call me",
	}); err != nil {
		t.Fatal(err)
	}
	title, body := lockScreenCopy(f.srv, inbox.Item{
		Kind: "sla.breached", Subject: "SLA", Body: "customer draft must not appear",
		UnitID: "w_case", Project: "proj",
	})
	if title != "PROJ-14" {
		t.Fatalf("title=%q", title)
	}
	if body != "Checkout fails after coupon" {
		t.Fatalf("body=%q", body)
	}
	long := strings.Repeat("あ", 90)
	if err := f.srv.sessions.Set("w_long", sessionstore.Entry{
		Project: "proj", Mode: "case", CaseKey: "PROJ-15", CustomerTitle: long,
	}); err != nil {
		t.Fatal(err)
	}
	_, truncated := lockScreenCopy(f.srv, inbox.Item{UnitID: "w_long", Body: "ignored"})
	if truncated == long || !strings.HasPrefix(truncated, strings.Repeat("あ", 80)) {
		t.Fatalf("truncated body=%q", truncated)
	}
}

func TestPushPayloadOmitsPathPromptAndCustomerDraft(t *testing.T) {
	f := newAuthFixture(t, nil)
	enableUserAPI(t, f.cfg)
	if err := f.srv.sessions.Set("w_case", sessionstore.Entry{
		Project: "proj", Mode: "case", CaseKey: "PROJ-9",
		CustomerTitle:  "Login loop",
		Goal:           "fix login",
		CustomerUpdate: "my password is hunter2",
		Cwd:            "/secret/worktree/path",
	}); err != nil {
		t.Fatal(err)
	}
	payloads := captureAPNs(t, f)
	secret := mintMemberLoginToken(t, f.srv)
	tok := strings.Repeat("cd", 32)
	reg := userAPIReq(t, f.srv, http.MethodPut, "/api/user/v1/devices/phone-1", secret, "", `{"apnsToken":"`+tok+`"}`)
	if reg.Code != http.StatusOK {
		t.Fatalf("register status=%d body=%s", reg.Code, reg.Body.String())
	}
	if _, err := f.srv.bot.Inbox().Append("member-1", inbox.Item{
		Kind: "sla.breached", Subject: "SLA", Body: "prompt: rm -rf / and /var/data/secret",
		UnitID: "w_case", Project: "proj",
	}); err != nil {
		t.Fatal(err)
	}
	raw := waitAPNs(t, payloads)
	for _, leak := range []string{"/secret/worktree/path", "hunter2", "rm -rf", "/var/data/secret", "prompt:"} {
		if strings.Contains(raw, leak) {
			t.Fatalf("push leaked %q: %s", leak, raw)
		}
	}
	if !strings.Contains(raw, "PROJ-9") || !strings.Contains(raw, "Login loop") {
		t.Fatalf("case copy missing: %s", raw)
	}
}

func TestLiveActivityStateIncludesStartedAt(t *testing.T) {
	f := newAuthFixture(t, nil)
	if err := f.srv.sessions.Set("w_run", sessionstore.Entry{
		Project: "proj", Goal: "ship it", OwnerID: "member-1",
	}); err != nil {
		t.Fatal(err)
	}
	if err := bot.SeedActiveRunForTest(f.srv.bot, "w_run", "proj", "secret prompt", "live transcript"); err != nil {
		t.Fatal(err)
	}
	state, idle := f.srv.liveActivityState(iosdevice.Device{FocusSessionID: "w_run"})
	if idle {
		t.Fatal("seeded run should be busy")
	}
	started, _ := state["startedAt"].(string)
	if started == "" {
		t.Fatalf("startedAt missing: %v", state)
	}
	if _, err := time.Parse(time.RFC3339, started); err != nil {
		t.Fatalf("startedAt=%q: %v", started, err)
	}
	for _, key := range []string{"project", "goal", "caseKey", "phase", "activity", "elapsed", "startedAt", "queueLen", "label", "state", "stale"} {
		if _, ok := state[key]; !ok {
			t.Fatalf("live state missing %s: %v", key, state)
		}
	}
	if state["goal"] != "ship it" || state["state"] != "running" || state["stale"] != false {
		t.Fatalf("live state=%v", state)
	}
	for _, old := range []string{"title", "phases", "running", "idle"} {
		if _, ok := state[old]; ok {
			t.Fatalf("live state still sends %s: %v", old, state)
		}
	}
	raw, _ := json.Marshal(state)
	for _, leak := range []string{"live transcript", "secret prompt", "cwd", "LiveText"} {
		if strings.Contains(string(raw), leak) {
			t.Fatalf("live state leaked %q: %s", leak, raw)
		}
	}
}

func TestLiveActivityDebouncesUnchangedState(t *testing.T) {
	f := newAuthFixture(t, nil)
	enableUserAPI(t, f.cfg)
	if err := f.srv.sessions.Set("w_run", sessionstore.Entry{
		Project: "proj", Goal: "ship it", OwnerID: "member-1",
	}); err != nil {
		t.Fatal(err)
	}
	if err := bot.SeedActiveRunForTest(f.srv.bot, "w_run", "proj", "go", ""); err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	hits := 0
	enableFakeAPNs(t, f, func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		hits++
		mu.Unlock()
		w.WriteHeader(http.StatusOK)
	})
	secret := mintMemberLoginToken(t, f.srv)
	tok := strings.Repeat("ef", 32)
	if w := userAPIReq(t, f.srv, http.MethodPut, "/api/user/v1/devices/phone-1", secret, "", `{"apnsToken":"`+tok+`"}`); w.Code != http.StatusOK {
		t.Fatalf("register %d %s", w.Code, w.Body.String())
	}
	focus := userAPIReq(t, f.srv, http.MethodPut, "/api/user/v1/devices/phone-1/live-activity", secret, "", `{"liveActivityToken":"`+tok+`","sessionId":"w_run"}`)
	if focus.Code != http.StatusOK {
		t.Fatalf("focus %d %s", focus.Code, focus.Body.String())
	}
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		mu.Lock()
		n := hits
		mu.Unlock()
		if n >= 1 {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	f.srv.pushLiveActivities()
	f.srv.pushLiveActivities()
	mu.Lock()
	n := hits
	mu.Unlock()
	if n != 1 {
		t.Fatalf("unchanged live activity pushed %d times, want 1", n)
	}
}

func TestPushBadgeCountsVisibleUnreadOnly(t *testing.T) {
	f := newAuthFixture(t, func(cfg *config.Config) {
		cfg.Projects["secret"] = config.ProjectConfig{Path: cfg.Projects["proj"].Path, AllowedUserIDs: []string{"admin-1"}}
	})
	enableUserAPI(t, f.cfg)
	if _, err := f.srv.bot.Inbox().Append("member-1", inbox.Item{Subject: "hidden", Project: "secret", Kind: "run.done"}); err != nil {
		t.Fatal(err)
	}
	if _, err := f.srv.bot.Inbox().Append("member-1", inbox.Item{Subject: "visible", Project: "proj", Kind: "run.done"}); err != nil {
		t.Fatal(err)
	}
	if n := f.srv.bot.Inbox().UnreadCount("member-1"); n != 2 {
		t.Fatalf("store unread=%d", n)
	}
	if n := f.srv.inboxUnreadVisibleFor("member-1"); n != 1 {
		t.Fatalf("visible unread=%d", n)
	}
	payloads := captureAPNs(t, f)
	secret := mintMemberLoginToken(t, f.srv)
	tok := strings.Repeat("11", 32)
	if w := userAPIReq(t, f.srv, http.MethodPut, "/api/user/v1/devices/phone-1", secret, "", `{"apnsToken":"`+tok+`"}`); w.Code != http.StatusOK {
		t.Fatalf("register %d %s", w.Code, w.Body.String())
	}
	if _, err := f.srv.bot.Inbox().Append("member-1", inbox.Item{Subject: "again", Project: "proj", Kind: "run.done"}); err != nil {
		t.Fatal(err)
	}
	raw := waitAPNs(t, payloads)
	var payload map[string]any
	if err := json.Unmarshal([]byte(raw), &payload); err != nil {
		t.Fatal(err)
	}
	aps, _ := payload["aps"].(map[string]any)
	if aps["badge"] != float64(2) {
		t.Fatalf("badge=%v payload=%s", aps["badge"], raw)
	}
}

func TestUserAPIUploadAcceptsOverJSONLimit(t *testing.T) {
	f := newAuthFixture(t, func(cfg *config.Config) {
		cfg.WebAuth.Features.Storage = true
	})
	enableUserAPI(t, f.cfg)
	if err := f.cfg.SetProjectStorageGCS("proj", "test-bucket", "pre", "/etc/keys/svc.json"); err != nil {
		t.Fatal(err)
	}
	f.srv.gcsRunner = func(ctx context.Context, dir string, env []string, name string, args ...string) ([]byte, error) {
		joined := strings.Join(args, " ")
		if strings.HasPrefix(joined, "storage objects describe") {
			return nil, fmt.Errorf("gcloud storage objects describe: not found: 404")
		}
		return nil, nil
	}
	secret := mintMemberLoginToken(t, f.srv)
	big := strings.Repeat("a", (1<<20)+4096)
	ordinary := userAPIReq(t, f.srv, http.MethodPost, "/api/user/v1/sessions/w_missing/label", secret, "", `{"label":"`+big+`"}`)
	if ordinary.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("ordinary write status=%d body=%s", ordinary.Code, ordinary.Body.String())
	}
	body, err := json.Marshal(map[string]any{"key": "notes.txt", "content": big, "encoding": "text"})
	if err != nil {
		t.Fatal(err)
	}
	up := userAPIReq(t, f.srv, http.MethodPost, "/api/user/v1/projects/proj/files/upload", secret, "", string(body))
	if up.Code != http.StatusOK {
		t.Fatalf("upload status=%d body=%s", up.Code, up.Body.String())
	}
}

func TestUserAPIDeployListMarksGatedEnv(t *testing.T) {
	f := newAuthFixture(t, nil)
	enableUserAPI(t, f.cfg)
	if err := f.cfg.SetProjectDeployEnvPolicy("proj", "prod", config.DeployEnvPolicy{RequireCapability: "approve"}); err != nil {
		t.Fatal(err)
	}
	if err := f.cfg.SetProjectDeployEnvPolicy("proj", "dev", config.DeployEnvPolicy{}); err != nil {
		t.Fatal(err)
	}
	secret := mintMemberLoginToken(t, f.srv)
	w := userAPIReq(t, f.srv, http.MethodGet, "/api/user/v1/projects/proj/deploys", secret, "", "")
	if w.Code != http.StatusOK {
		t.Fatalf("deploy list status=%d body=%s", w.Code, w.Body.String())
	}
	var out map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	gated, _ := out["gated"].(map[string]any)
	if gated["prod"] != true || gated["dev"] != false {
		t.Fatalf("gated=%v", out["gated"])
	}
	// member-1 can ship but not approve, and deploys are off until the feature is on.
	if can, _ := out["canDeploy"].(map[string]any); can["prod"] != false || can["dev"] != false {
		t.Fatalf("feature off: canDeploy=%v", out["canDeploy"])
	}
	f.cfg.WebAuth.Features.Deploy = true
	w = userAPIReq(t, f.srv, http.MethodGet, "/api/user/v1/projects/proj/deploys", secret, "", "")
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	if can, _ := out["canDeploy"].(map[string]any); can["prod"] != false || can["dev"] != true {
		t.Fatalf("canDeploy=%v", out["canDeploy"])
	}
}

func TestUserAPIAdminConfigGetIncludesWritableFields(t *testing.T) {
	f := newAuthFixture(t, nil)
	enableUserAPI(t, f.cfg)
	if err := f.cfg.SetDisabledModels([]string{"grok-4.6"}); err != nil {
		t.Fatal(err)
	}
	secret := mintUserAPIAdminToken(t, f.srv)
	w := userAPIReq(t, f.srv, http.MethodGet, "/api/user/v1/config", secret, "", "")
	if w.Code != http.StatusOK {
		t.Fatalf("config status=%d body=%s", w.Code, w.Body.String())
	}
	var out map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"disabledModels", "resumeActiveRuns", "riskyPathGlobs", "riskyPathUseDefault", "modelRates"} {
		if _, ok := out[key]; !ok {
			t.Fatalf("missing %s in %s", key, w.Body.String())
		}
	}
	projects, _ := out["projects"].([]any)
	if len(projects) == 0 {
		t.Fatal("no projects")
	}
	proj, _ := projects[0].(map[string]any)
	for _, key := range []string{"sla", "verifyCommands", "teams", "capabilityByUser"} {
		if _, ok := proj[key]; !ok {
			t.Fatalf("missing project.%s in %v", key, proj)
		}
	}
}

func TestUserAPIFilesPreviewAndCodeRaw(t *testing.T) {
	f := newAuthFixture(t, func(cfg *config.Config) {
		cfg.WebAuth.Features.Storage = true
	})
	enableUserAPI(t, f.cfg)
	if err := f.cfg.SetProjectStorageGCS("proj", "test-bucket", "pre", "/etc/keys/svc.json"); err != nil {
		t.Fatal(err)
	}
	f.srv.gcsRunner = func(ctx context.Context, dir string, env []string, name string, args ...string) ([]byte, error) {
		joined := strings.Join(args, " ")
		switch {
		case strings.Contains(joined, "notes.txt"):
			if strings.HasPrefix(joined, "storage objects describe") {
				return []byte(`{"name":"pre/notes.txt","size":"5","contentType":"text/plain"}`), nil
			}
			return nil, os.WriteFile(args[len(args)-1], []byte("hello"), 0o600)
		case strings.Contains(joined, "shot.png"):
			if strings.HasPrefix(joined, "storage objects describe") {
				return []byte(`{"name":"pre/shot.png","size":"4","contentType":"image/png"}`), nil
			}
			return nil, os.WriteFile(args[len(args)-1], []byte("PNG!"), 0o600)
		}
		return nil, nil
	}
	secret := mintMemberLoginToken(t, f.srv)
	preview := userAPIReq(t, f.srv, http.MethodGet, "/api/user/v1/projects/proj/files/preview?object=shot.png", secret, "", "")
	if preview.Code != http.StatusOK {
		t.Fatalf("preview status=%d body=%s", preview.Code, preview.Body.String())
	}
	if !strings.Contains(preview.Body.String(), `"previewKind":"image"`) {
		t.Fatalf("preview=%s", preview.Body.String())
	}
	denied := userAPIReq(t, f.srv, http.MethodGet, "/api/user/v1/projects/proj/files/preview?object=notes.txt", secret, "", "")
	if denied.Code != http.StatusUnsupportedMediaType {
		t.Fatalf("text preview status=%d body=%s", denied.Code, denied.Body.String())
	}

	root, _ := f.cfg.ProjectPath("proj")
	if err := execGitInit(t, root); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "blob.bin"), []byte{0x00, 0x01, 0x02, 0xff}, 0o644); err != nil {
		t.Fatal(err)
	}
	gitIn(t, root, "add", "blob.bin")
	gitIn(t, root, "commit", "-m", "bin")
	file := userAPIReq(t, f.srv, http.MethodGet, "/api/user/v1/projects/proj/code/file?path=blob.bin", secret, "", "")
	if strings.Contains(file.Body.String(), `"content"`) {
		t.Fatalf("code/file should omit binary content: %s", file.Body.String())
	}
	raw := userAPIReq(t, f.srv, http.MethodGet, "/api/user/v1/projects/proj/code/raw?path=blob.bin", secret, "", "")
	if raw.Code != http.StatusOK {
		t.Fatalf("raw status=%d body=%s", raw.Code, raw.Body.String())
	}
	if !strings.Contains(raw.Body.String(), `"encoding":"base64"`) || !strings.Contains(raw.Body.String(), `"binary":true`) {
		t.Fatalf("raw=%s", raw.Body.String())
	}
}

func TestUserAPIDeviceDeleteAndStartFallback(t *testing.T) {
	f := newAuthFixture(t, func(cfg *config.Config) {
		cfg.WebAuth.Features.StartSessions = true
	})
	enableUserAPI(t, f.cfg)
	secret := mintMemberLoginToken(t, f.srv)
	tok := strings.Repeat("22", 32)
	if w := userAPIReq(t, f.srv, http.MethodPut, "/api/user/v1/devices/phone-1", secret, "", `{"apnsToken":"`+tok+`"}`); w.Code != http.StatusOK {
		t.Fatalf("register %d %s", w.Code, w.Body.String())
	}
	del := userAPIReq(t, f.srv, http.MethodDelete, "/api/user/v1/devices/phone-1", secret, "", "")
	if del.Code != http.StatusOK {
		t.Fatalf("delete %d %s", del.Code, del.Body.String())
	}
	start := userAPIReq(t, f.srv, http.MethodPost, "/api/user/v1/projects/proj/sessions", secret, "", `{"prompt":"hello from phone"}`)
	if start.Code != http.StatusOK {
		t.Fatalf("start %d %s", start.Code, start.Body.String())
	}
	var out map[string]any
	if err := json.Unmarshal(start.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	id, _ := out["sessionId"].(string)
	if !strings.HasPrefix(id, "w_") {
		t.Fatalf("gateway down should allocate w_*, got %q", id)
	}
}

func TestUserAPIRateLimitKeysOnRemoteAddr(t *testing.T) {
	f := newAuthFixture(t, nil)
	enableUserAPI(t, f.cfg)
	f.srv.userAPILimit = newUserAPIAuthLimiter()
	f.srv.userAPILimit.max = 2

	if got := userAPIClientIP(&http.Request{RemoteAddr: "203.0.113.9:4444", Header: http.Header{"X-Forwarded-For": []string{"198.51.100.7"}}}); got != "203.0.113.9" {
		t.Fatalf("client IP=%q, want RemoteAddr host", got)
	}

	failFrom := func(remote, forwarded string) *httptest.ResponseRecorder {
		t.Helper()
		r := httptest.NewRequest(http.MethodGet, "/api/user/v1/whoami", nil)
		r.RemoteAddr = remote
		r.Header.Set("Authorization", "Bearer gl_aaaaaaaaaaaaaaaa_bad")
		if forwarded != "" {
			r.Header.Set("X-Forwarded-For", forwarded)
			r.Header.Set("X-Real-IP", forwarded)
		}
		w := httptest.NewRecorder()
		f.srv.Handler().ServeHTTP(w, r)
		return w
	}
	if w := failFrom("203.0.113.9:1111", "198.51.100.7"); w.Code != http.StatusUnauthorized {
		t.Fatalf("first fail status=%d", w.Code)
	}
	if w := failFrom("203.0.113.9:1112", "198.51.100.8"); w.Code != http.StatusUnauthorized {
		t.Fatalf("second fail status=%d", w.Code)
	}
	if w := failFrom("203.0.113.9:1113", "198.51.100.9"); w.Code != http.StatusTooManyRequests {
		t.Fatalf("same RemoteAddr should be limited, status=%d body=%s", w.Code, w.Body.String())
	}
	f.srv.userAPILimit.mu.Lock()
	_, keyedRemote := f.srv.userAPILimit.hits["203.0.113.9"]
	_, keyedForwarded := f.srv.userAPILimit.hits["198.51.100.7"]
	f.srv.userAPILimit.mu.Unlock()
	if !keyedRemote {
		t.Fatal("limiter did not key the RemoteAddr host")
	}
	if keyedForwarded {
		t.Fatal("limiter keyed a forwarded header the web auth path does not trust")
	}
	if w := failFrom("198.51.100.7:2222", ""); w.Code != http.StatusUnauthorized {
		t.Fatalf("other RemoteAddr status=%d body=%s", w.Code, w.Body.String())
	}
}

func TestUserAPIStartPrefersDiscordWhenGatewayAvailable(t *testing.T) {
	f := newAuthFixture(t, func(cfg *config.Config) {
		cfg.WebAuth.Features.StartSessions = true
		cfg.DiscordGuildID = "guild-1"
	})
	enableUserAPI(t, f.cfg)
	if err := f.cfg.SetProjectDiscordChannel("proj", "ch"); err != nil {
		t.Fatal(err)
	}
	fake := &bot.FakeThreadAPI{NextMsg: "m1", NextTh: "th-ios-prefer"}
	bot.SetThreadAPIForTest(f.srv.bot, fake)
	t.Cleanup(func() { bot.WaitIdleForTest(f.srv.bot, 5*time.Second) })

	secret := mintMemberLoginToken(t, f.srv)
	start := userAPIReq(t, f.srv, http.MethodPost, "/api/user/v1/projects/proj/sessions", secret, "", `{"prompt":"hello from phone"}`)
	if start.Code != http.StatusOK {
		t.Fatalf("start %d %s", start.Code, start.Body.String())
	}
	var out map[string]any
	if err := json.Unmarshal(start.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	id, _ := out["sessionId"].(string)
	if id != "th-ios-prefer" {
		t.Fatalf("sessionId=%q want Discord thread th-ios-prefer", id)
	}
	if strings.HasPrefix(id, "w_") {
		t.Fatal("Discord-prefer start allocated a web-native unit")
	}
	if fake.StartCount() != 1 {
		t.Fatalf("Discord thread creates=%d", fake.StartCount())
	}
}

func TestUserAPIAdminConfigGetErrorIntegrationsRoundTrip(t *testing.T) {
	f := newAuthFixture(t, nil)
	enableUserAPI(t, f.cfg)
	admin := mintUserAPIAdminToken(t, f.srv)

	gcp := userAPIReq(t, f.srv, http.MethodPost, "/api/user/v1/config/project-errors-gcp", admin, "", `{
		"name":"proj","enabled":true,"projectId":"acme-prod","projectNumber":"123456",
		"service":"api","credentialsFile":"/secret/gcp-errors.json"
	}`)
	if gcp.Code != http.StatusOK {
		t.Fatalf("gcp write status=%d body=%s", gcp.Code, gcp.Body.String())
	}
	sentry := userAPIReq(t, f.srv, http.MethodPost, "/api/user/v1/config/project-errors-sentry", admin, "", `{
		"name":"proj","enabled":true,"org":"acme","sentryProject":"app",
		"baseURL":"https://sentry.example","authToken":"sentry-secret-token"
	}`)
	if sentry.Code != http.StatusOK {
		t.Fatalf("sentry write status=%d body=%s", sentry.Code, sentry.Body.String())
	}
	deploys := userAPIReq(t, f.srv, http.MethodPost, "/api/user/v1/config/project-errors-deploys", admin, "", `{
		"name":"proj","enabled":true,"deploysProject":"acme","location":"gke.cluster",
		"deployment":"api","apiToken":"deploys-secret-token"
	}`)
	if deploys.Code != http.StatusOK {
		t.Fatalf("deploys write status=%d body=%s", deploys.Code, deploys.Body.String())
	}

	w := userAPIReq(t, f.srv, http.MethodGet, "/api/user/v1/config?project=proj", admin, "", "")
	if w.Code != http.StatusOK {
		t.Fatalf("config status=%d body=%s", w.Code, w.Body.String())
	}
	body := w.Body.String()
	for _, leak := range []string{"sentry-secret-token", "deploys-secret-token"} {
		if strings.Contains(body, leak) {
			t.Fatalf("config GET leaked %q: %s", leak, body)
		}
	}
	var out map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	projects, _ := out["projects"].([]any)
	if len(projects) != 1 {
		t.Fatalf("projects=%v", out["projects"])
	}
	proj, _ := projects[0].(map[string]any)
	want := map[string]any{
		"gcpErrorsEnabled":        true,
		"gcpProjectId":            "acme-prod",
		"gcpProjectNumber":        "123456",
		"gcpService":              "api",
		"gcpCredentialsFile":      "/secret/gcp-errors.json",
		"sentryEnabled":           true,
		"sentryOrg":               "acme",
		"sentryProject":           "app",
		"sentryBaseURL":           "https://sentry.example",
		"sentryAuthTokenSet":      true,
		"deploysErrorsEnabled":    true,
		"deploysErrorsProject":    "acme",
		"deploysErrorsLocation":   "gke.cluster",
		"deploysErrorsDeployment": "api",
		"deploysAPITokenSet":      true,
	}
	for key, val := range want {
		if proj[key] != val {
			t.Fatalf("%s=%v want %v in %v", key, proj[key], val, proj)
		}
	}
}

func TestUserAPIAdminVerifyGenerateAndDeploysToken(t *testing.T) {
	f := newAuthFixture(t, nil)
	enableUserAPI(t, f.cfg)
	f.srv.suggestVerify = func(ctx context.Context, cli grokrun.CLI, cwd string, timeout time.Duration, hooks *grokrun.SuggestStreamHooks) (string, error) {
		return "unit | go test ./...\n", nil
	}
	const minted = "minted-deploys-secret-do-not-leak"
	f.srv.deploysCLI = func(_ context.Context, name string, args ...string) ([]byte, error) {
		return []byte(`{"token":"` + minted + `","expiresAt":"2026-08-25T12:00:00Z","project":"acme"}`), nil
	}

	member := mintMemberLoginToken(t, f.srv)
	denied := userAPIReq(t, f.srv, http.MethodPost, "/api/user/v1/config/project-verify-generate", member, "", `{"name":"proj"}`)
	if denied.Code != http.StatusForbidden {
		t.Fatalf("member verify generate status=%d body=%s", denied.Code, denied.Body.String())
	}
	deniedTok := userAPIReq(t, f.srv, http.MethodPost, "/api/user/v1/config/project-errors-deploys-generate-token", member, "", `{"name":"proj","deploysProject":"acme","enabled":true}`)
	if deniedTok.Code != http.StatusForbidden {
		t.Fatalf("member generate-token status=%d body=%s", deniedTok.Code, deniedTok.Body.String())
	}

	admin := mintUserAPIAdminToken(t, f.srv)
	gen := userAPIReq(t, f.srv, http.MethodPost, "/api/user/v1/config/project-verify-generate", admin, "", `{"name":"proj"}`)
	if gen.Code != http.StatusOK {
		t.Fatalf("verify generate status=%d body=%s", gen.Code, gen.Body.String())
	}
	if !strings.Contains(gen.Body.String(), "go test") {
		t.Fatalf("verify generate body=%s", gen.Body.String())
	}
	for _, proj := range f.cfg.Snapshot().Projects {
		if proj.Name == "proj" && strings.Contains(proj.VerifyCommandsText, "go test") {
			t.Fatal("generate must not persist verify commands")
		}
	}

	tok := userAPIReq(t, f.srv, http.MethodPost, "/api/user/v1/config/project-errors-deploys-generate-token", admin, "", `{"name":"proj","deploysProject":"acme","enabled":true,"location":"gke","deployment":"api"}`)
	if tok.Code != http.StatusOK {
		t.Fatalf("generate-token status=%d body=%s", tok.Code, tok.Body.String())
	}
	if strings.Contains(tok.Body.String(), minted) {
		t.Fatalf("generate-token leaked secret: %s", tok.Body.String())
	}
	cfgGet := userAPIReq(t, f.srv, http.MethodGet, "/api/user/v1/config?project=proj", admin, "", "")
	if strings.Contains(cfgGet.Body.String(), minted) {
		t.Fatalf("config GET leaked minted token: %s", cfgGet.Body.String())
	}
	if !strings.Contains(cfgGet.Body.String(), `"deploysAPITokenSet":true`) {
		t.Fatalf("token was not stored: %s", cfgGet.Body.String())
	}
}

func captureAPNs(t *testing.T, f *authFixture) <-chan string {
	t.Helper()
	ch := make(chan string, 8)
	enableFakeAPNs(t, f, func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		ch <- string(raw)
		w.WriteHeader(http.StatusOK)
	})
	return ch
}

func enableFakeAPNs(t *testing.T, f *authFixture, h http.HandlerFunc) {
	t.Helper()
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
	apple := httptest.NewServer(h)
	t.Cleanup(apple.Close)
	if err := f.cfg.SetAPNs(config.APNsConfig{
		Enabled: true, TeamID: "TEAM", KeyID: "KEY", BundleID: "app.grok.work", KeyFile: keyPath, Sandbox: true,
	}); err != nil {
		t.Fatal(err)
	}
	f.srv.apnsHTTP = apple.Client()
	f.srv.apnsHost = apple.URL
	f.srv.startIOSPush()
}

func waitAPNs(t *testing.T, ch <-chan string) string {
	t.Helper()
	select {
	case raw := <-ch:
		return raw
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for APNs payload")
		return ""
	}
}

func TestUserAPISessionListAndGetCarryWatchersFilesAndCoOwners(t *testing.T) {
	f := newAuthFixture(t, nil)
	enableUserAPI(t, f.cfg)
	if err := f.srv.sessions.Set("w_watch", sessionstore.Entry{
		Project: "proj", OwnerID: "admin-1", Goal: "watch me",
		CoOwnerIDs: []string{"member-1"}, WatcherIDs: []string{"member-1"},
	}); err != nil {
		t.Fatal(err)
	}
	src := filepath.Join(t.TempDir(), "note.txt")
	if err := os.WriteFile(src, []byte("hello"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := f.srv.history.AppendFiles("w_watch", history.Turn{
		Prompt: "see file", Response: "ok", Status: "done", Project: "proj",
	}, []history.File{{Path: src, Name: "note.txt", ContentType: "text/plain"}}); err != nil {
		t.Fatal(err)
	}
	if _, err := f.srv.history.PutArtifact("w_watch", history.File{
		Path: src, Name: "out.txt", ContentType: "text/plain",
	}); err != nil {
		t.Fatal(err)
	}
	if err := bot.SeedActiveRunForTest(f.srv.bot, "w_watch", "proj", "prompt", ""); err != nil {
		t.Fatal(err)
	}
	bot.PublishRunAttachmentsForTest(f.srv.bot, "w_watch", []string{src})

	secret := mintMemberLoginToken(t, f.srv)
	list := userAPIReq(t, f.srv, http.MethodGet, "/api/user/v1/sessions", secret, "", "")
	if list.Code != http.StatusOK {
		t.Fatalf("list status=%d body=%s", list.Code, list.Body.String())
	}
	var listed map[string]any
	if err := json.Unmarshal(list.Body.Bytes(), &listed); err != nil {
		t.Fatal(err)
	}
	rows, _ := listed["sessions"].([]any)
	var row map[string]any
	for _, item := range rows {
		m, _ := item.(map[string]any)
		if m["sessionId"] == "w_watch" {
			row = m
		}
	}
	if row == nil {
		t.Fatalf("session missing from list: %s", list.Body.String())
	}
	if row["watching"] != true {
		t.Fatalf("watching=%v", row["watching"])
	}
	watchers, _ := row["watcherIds"].([]any)
	if len(watchers) != 1 || watchers[0] != "member-1" {
		t.Fatalf("watcherIds=%v", row["watcherIds"])
	}

	get := userAPIReq(t, f.srv, http.MethodGet, "/api/user/v1/sessions/w_watch", secret, "", "")
	if get.Code != http.StatusOK {
		t.Fatalf("get status=%d body=%s", get.Code, get.Body.String())
	}
	var sess map[string]any
	if err := json.Unmarshal(get.Body.Bytes(), &sess); err != nil {
		t.Fatal(err)
	}
	co, _ := sess["coOwnerIds"].([]any)
	if len(co) != 1 || co[0] != "member-1" {
		t.Fatalf("coOwnerIds=%v", sess["coOwnerIds"])
	}
	turns, _ := sess["turns"].([]any)
	if len(turns) != 1 {
		t.Fatalf("turns=%v", sess["turns"])
	}
	turn, _ := turns[0].(map[string]any)
	files, _ := turn["files"].([]any)
	if len(files) != 1 {
		t.Fatalf("turn files=%v", turn["files"])
	}
	file, _ := files[0].(map[string]any)
	if file["name"] != "note.txt" {
		t.Fatalf("turn file=%v", file)
	}
	runFiles, _ := sess["runFiles"].([]any)
	if len(runFiles) != 1 {
		t.Fatalf("runFiles=%v", sess["runFiles"])
	}
	arts, _ := sess["artifacts"].([]any)
	if len(arts) != 1 {
		t.Fatalf("artifacts=%v", sess["artifacts"])
	}
}

func TestUserAPIDiffIndexMarksGeneratedFiles(t *testing.T) {
	f := newAuthFixture(t, nil)
	enableUserAPI(t, f.cfg)
	repo, _ := f.cfg.ProjectPath("proj")
	runGit := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = repo
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	runGit("init")
	runGit("config", "user.email", "t@example.com")
	runGit("config", "user.name", "t")
	if err := os.WriteFile(filepath.Join(repo, "README"), []byte("hi\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGit("add", "README")
	runGit("commit", "-m", "init")
	if err := os.WriteFile(filepath.Join(repo, "go.sum"), []byte("example.com/mod v1.0.0 h1:abc=\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGit("add", "go.sum")
	if err := f.srv.sessions.Set("w_diff", sessionstore.Entry{
		Project: "proj", OwnerID: "member-1", Goal: "diff", Cwd: repo,
	}); err != nil {
		t.Fatal(err)
	}
	secret := mintMemberLoginToken(t, f.srv)
	w := userAPIReq(t, f.srv, http.MethodGet, "/api/user/v1/sessions/w_diff/diff", secret, "", "")
	if w.Code != http.StatusOK {
		t.Fatalf("diff status=%d body=%s", w.Code, w.Body.String())
	}
	var out map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	files, _ := out["files"].([]any)
	found := false
	for _, item := range files {
		file, _ := item.(map[string]any)
		if file["path"] == "go.sum" {
			found = true
			if file["generated"] != true {
				t.Fatalf("go.sum generated=%v", file["generated"])
			}
		}
	}
	if !found {
		t.Fatalf("go.sum missing from diff: %s", w.Body.String())
	}
}

func TestUserAPIModelRatesOfficial(t *testing.T) {
	f := newAuthFixture(t, nil)
	enableUserAPI(t, f.cfg)
	doc := func(body string) *httptest.Server {
		t.Helper()
		s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			io.WriteString(w, body)
		}))
		t.Cleanup(s.Close)
		return s
	}
	xai := doc(`| Model | Input / 1M tokens | Cached input / 1M tokens | Output / 1M tokens |
| --- | --- | --- | --- |
| grok-4.6 (< 200k prompt tokens) | $2.00 | $0.50 | $6.00 |
`)
	anth := doc(`| Model | Base Input Tokens | 5m Cache Writes | Cache Hits & Refreshes | Output Tokens |
| --- | --- | --- | --- | --- |
| Claude Opus 5 | $5 / MTok | $6.25 / MTok | $0.50 / MTok | $25 / MTok |
`)
	google := httptest.NewServer(http.NotFoundHandler())
	t.Cleanup(google.Close)
	f.srv.officialRateHTTP = xai.Client()
	f.srv.officialRateURLs = config.OfficialRateURLs{XAI: xai.URL, Anthropic: anth.URL, Google: google.URL}

	member := mintMemberLoginToken(t, f.srv)
	denied := userAPIReq(t, f.srv, http.MethodPost, "/api/user/v1/config/model-rates/official", member, "", "")
	if denied.Code != http.StatusForbidden {
		t.Fatalf("member official rates status=%d body=%s", denied.Code, denied.Body.String())
	}
	admin := mintUserAPIAdminToken(t, f.srv)
	w := userAPIReq(t, f.srv, http.MethodPost, "/api/user/v1/config/model-rates/official", admin, "", "")
	if w.Code != http.StatusOK {
		t.Fatalf("official rates status=%d body=%s", w.Code, w.Body.String())
	}
	rates := f.cfg.ModelRatesCopy()
	got, ok := rates["grok-4.6"]
	if !ok || got.InputPerMTok == nil || *got.InputPerMTok != 2 {
		t.Fatalf("grok-4.6 rate=%v ok=%v", got, ok)
	}
	// A page that could not be read is named, or its old prices would pass for new ones.
	var res struct{ Errors []string }
	if err := json.Unmarshal(w.Body.Bytes(), &res); err != nil || !slices.Equal(res.Errors, []string{"Google: HTTP 404"}) {
		t.Fatalf("errors=%v err=%v", res.Errors, err)
	}
}

func TestUserAPIConfigGetIntegrationCatalog(t *testing.T) {
	f := newAuthFixture(t, nil)
	enableUserAPI(t, f.cfg)
	if err := f.cfg.SetProjectGitHubRepos("proj", []config.GitHubRepoRef{{Owner: "acme", Repo: "app"}}); err != nil {
		t.Fatal(err)
	}
	if err := f.cfg.SetProjectClickUp("proj", true, "ws-1", "list-9", "DEV", "clickup-secret", false); err != nil {
		t.Fatal(err)
	}
	if err := f.cfg.SetProjectFigma("proj", true, "Acme org", "figma-secret", false); err != nil {
		t.Fatal(err)
	}
	admin := mintUserAPIAdminToken(t, f.srv)
	w := userAPIReq(t, f.srv, http.MethodGet, "/api/user/v1/config?project=proj", admin, "", "")
	if w.Code != http.StatusOK {
		t.Fatalf("config status=%d body=%s", w.Code, w.Body.String())
	}
	body := w.Body.String()
	for _, leak := range []string{"clickup-secret", "figma-secret"} {
		if strings.Contains(body, leak) {
			t.Fatalf("config GET leaked %q: %s", leak, body)
		}
	}
	var out map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	projects, _ := out["projects"].([]any)
	if len(projects) != 1 {
		t.Fatalf("projects=%v", out["projects"])
	}
	proj, _ := projects[0].(map[string]any)
	if proj["clickUpWorkspaceId"] != "ws-1" || proj["clickUpListId"] != "list-9" || proj["clickUpCustomIdPrefix"] != "DEV" {
		t.Fatalf("clickup ids=%v %v prefix=%v", proj["clickUpWorkspaceId"], proj["clickUpListId"], proj["clickUpCustomIdPrefix"])
	}
	if _, ok := proj["clickUpAPIKey"]; ok {
		t.Fatal("config GET must not return the ClickUp API key")
	}
	if proj["figmaAccountLabel"] != "Acme org" {
		t.Fatalf("figmaAccountLabel=%v", proj["figmaAccountLabel"])
	}
	repos, _ := proj["githubRepos"].([]any)
	if len(repos) != 1 {
		t.Fatalf("githubRepos=%v", proj["githubRepos"])
	}
	repo, _ := repos[0].(map[string]any)
	if repo["owner"] != "acme" || repo["repo"] != "app" {
		t.Fatalf("githubRepos[0]=%v", repo)
	}
}

func TestPushAlertFallbackKeysWhenURLAbsent(t *testing.T) {
	f := newAuthFixture(t, nil)
	enableUserAPI(t, f.cfg)
	payloads := captureAPNs(t, f)
	secret := mintMemberLoginToken(t, f.srv)
	tok := strings.Repeat("ef", 32)
	reg := userAPIReq(t, f.srv, http.MethodPut, "/api/user/v1/devices/phone-1", secret, "", `{"apnsToken":"`+tok+`"}`)
	if reg.Code != http.StatusOK {
		t.Fatalf("register status=%d body=%s", reg.Code, reg.Body.String())
	}
	if _, err := f.srv.bot.Inbox().Append("member-1", inbox.Item{
		Kind: inbox.KindReviewRequested, Subject: "Review requested · acme/app#12",
		Project: "proj",
	}); err != nil {
		t.Fatal(err)
	}
	raw := waitAPNs(t, payloads)
	var review map[string]any
	if err := json.Unmarshal([]byte(raw), &review); err != nil {
		t.Fatal(err)
	}
	if review["owner"] != "acme" || review["repo"] != "app" || review["number"] != float64(12) {
		t.Fatalf("review fallback=%s", raw)
	}
	runID := "d_" + strings.Repeat("ab", 16)
	if _, err := f.srv.bot.Inbox().Append("member-1", inbox.Item{
		Kind: "deploy.done", Subject: "Deploy api → prod failed", Body: runID, Project: "proj",
	}); err != nil {
		t.Fatal(err)
	}
	raw = waitAPNs(t, payloads)
	var deploy map[string]any
	if err := json.Unmarshal([]byte(raw), &deploy); err != nil {
		t.Fatal(err)
	}
	if deploy["runId"] != runID {
		t.Fatalf("deploy fallback=%s", raw)
	}
}

func TestUserAPIClickUpFigmaOmittedFieldsKeepStored(t *testing.T) {
	f := newAuthFixture(t, nil)
	enableUserAPI(t, f.cfg)
	if err := f.cfg.SetProjectClickUp("proj", true, "ws-1", "list-9", "DEV", "clickup-secret", false); err != nil {
		t.Fatal(err)
	}
	if err := f.cfg.SetProjectFigma("proj", true, "Acme org", "figma-secret", false); err != nil {
		t.Fatal(err)
	}
	admin := mintUserAPIAdminToken(t, f.srv)

	keepClick := userAPIReq(t, f.srv, http.MethodPost, "/api/user/v1/config/project-clickup", admin, "", `{"name":"proj","enabled":true}`)
	if keepClick.Code != http.StatusOK {
		t.Fatalf("clickup omit status=%d body=%s", keepClick.Code, keepClick.Body.String())
	}
	if f.cfg.ProjectClickUpWorkspaceID("proj") != "ws-1" || f.cfg.ProjectClickUpListID("proj") != "list-9" || f.cfg.ProjectClickUpCustomIdPrefix("proj") != "DEV" {
		t.Fatalf("omitted clickup fields wiped: ws=%q list=%q prefix=%q", f.cfg.ProjectClickUpWorkspaceID("proj"), f.cfg.ProjectClickUpListID("proj"), f.cfg.ProjectClickUpCustomIdPrefix("proj"))
	}
	if f.cfg.ProjectClickUpAPIKey("proj") != "clickup-secret" {
		t.Fatal("empty apiKey must keep the stored ClickUp key")
	}

	keepFigma := userAPIReq(t, f.srv, http.MethodPost, "/api/user/v1/config/project-figma", admin, "", `{"name":"proj","enabled":true}`)
	if keepFigma.Code != http.StatusOK {
		t.Fatalf("figma omit status=%d body=%s", keepFigma.Code, keepFigma.Body.String())
	}
	if f.cfg.ProjectFigmaAccountLabel("proj") != "Acme org" {
		t.Fatalf("omitted accountLabel wiped: %q", f.cfg.ProjectFigmaAccountLabel("proj"))
	}
	if f.cfg.ProjectFigmaAPIKey("proj") != "figma-secret" {
		t.Fatal("empty apiKey must keep the stored Figma key")
	}

	clearClick := userAPIReq(t, f.srv, http.MethodPost, "/api/user/v1/config/project-clickup", admin, "", `{"name":"proj","enabled":true,"workspaceId":"","listId":"","customIdPrefix":""}`)
	if clearClick.Code != http.StatusOK {
		t.Fatalf("clickup clear status=%d body=%s", clearClick.Code, clearClick.Body.String())
	}
	if f.cfg.ProjectClickUpWorkspaceID("proj") != "" || f.cfg.ProjectClickUpListID("proj") != "" || f.cfg.ProjectClickUpCustomIdPrefix("proj") != "" {
		t.Fatalf("explicit empty clickup fields kept: ws=%q list=%q prefix=%q", f.cfg.ProjectClickUpWorkspaceID("proj"), f.cfg.ProjectClickUpListID("proj"), f.cfg.ProjectClickUpCustomIdPrefix("proj"))
	}

	clearFigma := userAPIReq(t, f.srv, http.MethodPost, "/api/user/v1/config/project-figma", admin, "", `{"name":"proj","enabled":true,"accountLabel":""}`)
	if clearFigma.Code != http.StatusOK {
		t.Fatalf("figma clear status=%d body=%s", clearFigma.Code, clearFigma.Body.String())
	}
	if f.cfg.ProjectFigmaAccountLabel("proj") != "" {
		t.Fatalf("explicit empty accountLabel kept: %q", f.cfg.ProjectFigmaAccountLabel("proj"))
	}
}

func TestUserAPIConfigOmitPreserveAndGetFields(t *testing.T) {
	f := newAuthFixture(t, nil)
	enableUserAPI(t, f.cfg)
	if err := f.cfg.SetWorktreeSettings(14, "/data/worktrees-custom", 9); err != nil {
		t.Fatal(err)
	}
	if err := f.cfg.SetBoardSettings(5, "digest-chan"); err != nil {
		t.Fatal(err)
	}
	if err := f.cfg.SetProjectRepoFetch("proj", 12, true, "acme/app"); err != nil {
		t.Fatal(err)
	}
	if err := f.cfg.SetAutoFixCI(false, 4); err != nil {
		t.Fatal(err)
	}
	if err := f.cfg.SetNotifyOnDone("long_only", 120000); err != nil {
		t.Fatal(err)
	}
	admin := mintUserAPIAdminToken(t, f.srv)

	omitWT := userAPIReq(t, f.srv, http.MethodPost, "/api/user/v1/config/worktrees", admin, "", `{"worktreeIdleTTLDays":14}`)
	if omitWT.Code != http.StatusOK {
		t.Fatalf("worktrees omit status=%d body=%s", omitWT.Code, omitWT.Body.String())
	}
	if f.cfg.WorktreeDirValue() != "/data/worktrees-custom" || f.cfg.TerminalSessionTTLDaysValue() != 9 {
		t.Fatalf("omitted worktree fields wiped: dir=%q term=%d", f.cfg.WorktreeDirValue(), f.cfg.TerminalSessionTTLDaysValue())
	}
	writeWT := userAPIReq(t, f.srv, http.MethodPost, "/api/user/v1/config/worktrees", admin, "", `{"worktreeIdleTTLDays":7,"worktreeDir":"/data/other","terminalSessionTTLDays":3}`)
	if writeWT.Code != http.StatusOK {
		t.Fatalf("worktrees write status=%d body=%s", writeWT.Code, writeWT.Body.String())
	}
	if f.cfg.WorktreeDirValue() != "/data/other" || f.cfg.TerminalSessionTTLDaysValue() != 3 || f.cfg.WorktreeIdleTTLDaysValue() != 7 {
		t.Fatalf("explicit worktree write failed: dir=%q term=%d idle=%d", f.cfg.WorktreeDirValue(), f.cfg.TerminalSessionTTLDaysValue(), f.cfg.WorktreeIdleTTLDaysValue())
	}

	omitBoard := userAPIReq(t, f.srv, http.MethodPost, "/api/user/v1/config/board", admin, "", `{"boardStaleDays":5}`)
	if omitBoard.Code != http.StatusOK {
		t.Fatalf("board omit status=%d body=%s", omitBoard.Code, omitBoard.Body.String())
	}
	if f.cfg.BoardDigestChannelValue() != "digest-chan" {
		t.Fatalf("omitted boardDigestChannel wiped: %q", f.cfg.BoardDigestChannelValue())
	}
	writeBoard := userAPIReq(t, f.srv, http.MethodPost, "/api/user/v1/config/board", admin, "", `{"boardStaleDays":8,"boardDigestChannel":"other-chan"}`)
	if writeBoard.Code != http.StatusOK {
		t.Fatalf("board write status=%d body=%s", writeBoard.Code, writeBoard.Body.String())
	}
	if f.cfg.BoardDigestChannelValue() != "other-chan" || f.cfg.BoardStaleDaysValue() != 8 {
		t.Fatalf("explicit board write failed: chan=%q days=%d", f.cfg.BoardDigestChannelValue(), f.cfg.BoardStaleDaysValue())
	}

	omitFetch := userAPIReq(t, f.srv, http.MethodPost, "/api/user/v1/config/project-fetch", admin, "", `{"name":"proj","repoFetchIntervalMinutes":12}`)
	if omitFetch.Code != http.StatusOK {
		t.Fatalf("project-fetch omit status=%d body=%s", omitFetch.Code, omitFetch.Body.String())
	}
	origin := f.cfg.ProjectGrokOriginSettings("proj")
	if !origin.Prefer || origin.Repo != "acme/app" {
		t.Fatalf("omitted origin fields wiped: %+v", origin)
	}
	writeFetch := userAPIReq(t, f.srv, http.MethodPost, "/api/user/v1/config/project-fetch", admin, "", `{"name":"proj","repoFetchIntervalMinutes":6,"preferGrokOrigin":false,"grokOriginRepo":"acme/other"}`)
	if writeFetch.Code != http.StatusOK {
		t.Fatalf("project-fetch write status=%d body=%s", writeFetch.Code, writeFetch.Body.String())
	}
	origin = f.cfg.ProjectGrokOriginSettings("proj")
	if origin.Prefer || origin.Repo != "acme/other" || f.cfg.ProjectRepoFetchIntervalMinutes("proj") != 6 {
		t.Fatalf("explicit fetch write failed: %+v mins=%d", origin, f.cfg.ProjectRepoFetchIntervalMinutes("proj"))
	}

	omitCI := userAPIReq(t, f.srv, http.MethodPost, "/api/user/v1/config/ci", admin, "", `{"autoFixCI":true}`)
	if omitCI.Code != http.StatusOK {
		t.Fatalf("ci omit status=%d body=%s", omitCI.Code, omitCI.Body.String())
	}
	if !f.cfg.AutoFixCIEnabled() || f.cfg.AutoFixCIMaxAttempts() != 4 {
		t.Fatalf("ci omit wiped max: on=%v max=%d", f.cfg.AutoFixCIEnabled(), f.cfg.AutoFixCIMaxAttempts())
	}
	writeCI := userAPIReq(t, f.srv, http.MethodPost, "/api/user/v1/config/ci", admin, "", `{"autoFixCI":false,"autoFixCIMax":2}`)
	if writeCI.Code != http.StatusOK {
		t.Fatalf("ci write status=%d body=%s", writeCI.Code, writeCI.Body.String())
	}
	if f.cfg.AutoFixCIEnabled() || f.cfg.AutoFixCIMaxAttempts() != 2 {
		t.Fatalf("explicit ci write failed: on=%v max=%d", f.cfg.AutoFixCIEnabled(), f.cfg.AutoFixCIMaxAttempts())
	}

	w := userAPIReq(t, f.srv, http.MethodGet, "/api/user/v1/config", admin, "", "")
	if w.Code != http.StatusOK {
		t.Fatalf("config get status=%d body=%s", w.Code, w.Body.String())
	}
	var out map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	if out["worktreeDir"] != "/data/other" {
		t.Fatalf("worktreeDir=%v", out["worktreeDir"])
	}
	if out["boardDigestChannel"] != "other-chan" {
		t.Fatalf("boardDigestChannel=%v", out["boardDigestChannel"])
	}
	if out["notifyOnDoneLongMs"] != float64(120000) {
		t.Fatalf("notifyOnDoneLongMs=%v", out["notifyOnDoneLongMs"])
	}
	body := w.Body.String()
	for _, leak := range []string{"client-secret", "DiscordToken", `"keyFile":`} {
		if strings.Contains(body, leak) {
			t.Fatalf("config GET leaked %q", leak)
		}
	}
}

func TestUserAPIAdminPartialWritesKeepStored(t *testing.T) {
	f := newAuthFixture(t, nil)
	enableUserAPI(t, f.cfg)
	admin := mintUserAPIAdminToken(t, f.srv)

	if err := f.cfg.SetAgentSettings(config.AgentSettings{
		Model: "grok-4.6-high", GrokBin: "/opt/grok", ClaudeBin: "/opt/claude",
		ProjectAgentModel: "claude-sonnet-5-6-low",
	}); err != nil {
		t.Fatal(err)
	}
	agentOmit := userAPIReq(t, f.srv, http.MethodPost, "/api/user/v1/config/agent", admin, "", `{"model":"grok-4.6-high"}`)
	if agentOmit.Code != http.StatusOK {
		t.Fatalf("agent omit status=%d body=%s", agentOmit.Code, agentOmit.Body.String())
	}
	snap := f.cfg.Snapshot()
	if snap.GrokBin != "/opt/grok" || snap.ClaudeBin != "/opt/claude" {
		t.Fatalf("agent omit wiped bins: grok=%q claude=%q", snap.GrokBin, snap.ClaudeBin)
	}
	// A client that predates the field must not clear it.
	if snap.ProjectAgentModel != "claude-sonnet-5-6-low" {
		t.Fatalf("agent omit wiped projectAgentModel: %q", snap.ProjectAgentModel)
	}
	agentWrite := userAPIReq(t, f.srv, http.MethodPost, "/api/user/v1/config/agent", admin, "", `{"agent":"grok","model":"grok-4.6-high","grokBin":"/opt/grok2","claudeBin":"/opt/claude2","projectAgentModel":"claude-opus-5-6-high"}`)
	if agentWrite.Code != http.StatusOK {
		t.Fatalf("agent write status=%d body=%s", agentWrite.Code, agentWrite.Body.String())
	}
	snap = f.cfg.Snapshot()
	if snap.GrokBin != "/opt/grok2" || snap.ClaudeBin != "/opt/claude2" {
		t.Fatalf("agent write failed: grok=%q claude=%q", snap.GrokBin, snap.ClaudeBin)
	}
	if snap.ProjectAgentModel != "claude-opus-5-6-high" {
		t.Fatalf("agent write projectAgentModel=%q", snap.ProjectAgentModel)
	}
	if w := userAPIReq(t, f.srv, http.MethodGet, "/api/user/v1/config", admin, "", ""); !strings.Contains(w.Body.String(), `"projectAgentModel":"claude-opus-5-6-high"`) {
		t.Fatalf("config read lacks projectAgentModel: status=%d body=%s", w.Code, w.Body.String())
	}

	if err := f.cfg.SetGlobalStorage(config.StorageInput{
		Backend: "gcs", GCSBucket: "bucket-a", Prefix: "p", CredentialsFile: "/keys/gcs.json",
	}); err != nil {
		t.Fatal(err)
	}
	storeOmit := userAPIReq(t, f.srv, http.MethodPost, "/api/user/v1/config/storage", admin, "", `{"gcsBucket":"bucket-a"}`)
	if storeOmit.Code != http.StatusOK {
		t.Fatalf("storage omit status=%d body=%s", storeOmit.Code, storeOmit.Body.String())
	}
	if f.cfg.Snapshot().StorageCredentialsFile != "/keys/gcs.json" {
		t.Fatalf("storage omit wiped credentialsFile: %q", f.cfg.Snapshot().StorageCredentialsFile)
	}
	if err := f.cfg.SetProjectStorage("proj", config.StorageInput{
		Backend: "gcs", GCSBucket: "bucket-b", CredentialsFile: "/keys/proj.json",
	}); err != nil {
		t.Fatal(err)
	}
	projStore := userAPIReq(t, f.srv, http.MethodPost, "/api/user/v1/config/project-storage", admin, "", `{"name":"proj","gcsBucket":"bucket-b"}`)
	if projStore.Code != http.StatusOK {
		t.Fatalf("project storage omit status=%d body=%s", projStore.Code, projStore.Body.String())
	}

	gcp := userAPIReq(t, f.srv, http.MethodPost, "/api/user/v1/config/project-errors-gcp", admin, "", `{
		"name":"proj","enabled":true,"projectId":"acme-prod","credentialsFile":"/secret/gcp-errors.json","service":"api"
	}`)
	if gcp.Code != http.StatusOK {
		t.Fatalf("gcp write status=%d body=%s", gcp.Code, gcp.Body.String())
	}
	gcpOmit := userAPIReq(t, f.srv, http.MethodPost, "/api/user/v1/config/project-errors-gcp", admin, "", `{"name":"proj","enabled":true}`)
	if gcpOmit.Code != http.StatusOK {
		t.Fatalf("gcp omit status=%d body=%s", gcpOmit.Code, gcpOmit.Body.String())
	}

	if err := f.cfg.SetProjectDeployEnvPolicy("proj", "prod", config.DeployEnvPolicy{
		RequireCapability: "merge", AllowedRefs: []string{"main"}, StepTimeoutMaxMs: new(120000),
	}); err != nil {
		t.Fatal(err)
	}
	envOmit := userAPIReq(t, f.srv, http.MethodPost, "/api/user/v1/config/project-deploy-env", admin, "", `{"name":"proj","env":"prod"}`)
	if envOmit.Code != http.StatusOK {
		t.Fatalf("deploy env omit status=%d body=%s", envOmit.Code, envOmit.Body.String())
	}
	stored, ok := f.cfg.ProjectDeployEnv("proj", "prod")
	if !ok || stored.StepTimeoutMaxMs == nil || *stored.StepTimeoutMaxMs != 120000 || stored.RequireCapability != "merge" {
		t.Fatalf("deploy env omit wiped policy: %+v", stored)
	}
	envWrite := userAPIReq(t, f.srv, http.MethodPost, "/api/user/v1/config/project-deploy-env", admin, "", `{"name":"proj","env":"prod","stepTimeoutMaxMs":60000}`)
	if envWrite.Code != http.StatusOK {
		t.Fatalf("deploy env write status=%d body=%s", envWrite.Code, envWrite.Body.String())
	}
	stored, _ = f.cfg.ProjectDeployEnv("proj", "prod")
	if stored.StepTimeoutMaxMs == nil || *stored.StepTimeoutMaxMs != 60000 {
		t.Fatalf("deploy env write timeout=%v", stored.StepTimeoutMaxMs)
	}

	if err := f.cfg.SetProjectActionsRule("proj", config.ActionsDispatchRule{
		Repo: "acme/app", Workflow: "ci.yml", Branches: []string{"main"},
	}); err != nil {
		t.Fatal(err)
	}
	ruleOmit := userAPIReq(t, f.srv, http.MethodPost, "/api/user/v1/config/project-actions-rule", admin, "", `{"name":"proj","repo":"acme/app","workflow":"ci.yml"}`)
	if ruleOmit.Code != http.StatusOK {
		t.Fatalf("actions omit status=%d body=%s", ruleOmit.Code, ruleOmit.Body.String())
	}

	w := userAPIReq(t, f.srv, http.MethodGet, "/api/user/v1/config?project=proj", admin, "", "")
	if w.Code != http.StatusOK {
		t.Fatalf("config get status=%d body=%s", w.Code, w.Body.String())
	}
	var out map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	if out["grokBin"] != "/opt/grok2" || out["claudeBin"] != "/opt/claude2" {
		t.Fatalf("agent GET=%v %v", out["grokBin"], out["claudeBin"])
	}
	storage, _ := out["storage"].(map[string]any)
	if storage["credentialsFile"] != "/keys/gcs.json" {
		t.Fatalf("storage credentialsFile=%v", storage["credentialsFile"])
	}
	projects, _ := out["projects"].([]any)
	if len(projects) != 1 {
		t.Fatalf("projects=%v", out["projects"])
	}
	proj, _ := projects[0].(map[string]any)
	if proj["storageCredentialsFile"] != "/keys/proj.json" {
		t.Fatalf("storageCredentialsFile=%v", proj["storageCredentialsFile"])
	}
	if proj["gcpCredentialsFile"] != "/secret/gcp-errors.json" || proj["gcpProjectId"] != "acme-prod" {
		t.Fatalf("gcp GET path=%v id=%v", proj["gcpCredentialsFile"], proj["gcpProjectId"])
	}
	rules, _ := proj["actionsRules"].([]any)
	if len(rules) != 1 {
		t.Fatalf("actionsRules=%v", proj["actionsRules"])
	}
	rule, _ := rules[0].(map[string]any)
	branches, _ := rule["branches"].([]any)
	if rule["workflow"] != "ci.yml" || len(branches) != 1 || branches[0] != "main" {
		t.Fatalf("actions rule=%v", rule)
	}
}

func TestUserAPITeamSaveKeepsOmittedLabelAndCapabilities(t *testing.T) {
	f := newAuthFixture(t, nil)
	enableUserAPI(t, f.cfg)
	if err := f.cfg.SetProjectTeam("proj", "eng", "Engineering", "builder"); err != nil {
		t.Fatal(err)
	}
	if err := f.cfg.AddProjectTeamMember("proj", "eng", "member-1"); err != nil {
		t.Fatal(err)
	}
	admin := mintUserAPIAdminToken(t, f.srv)

	omit := userAPIReq(t, f.srv, http.MethodPost, "/api/user/v1/config/project-team-set", admin, "", `{"name":"proj","key":"eng"}`)
	if omit.Code != http.StatusOK {
		t.Fatalf("team omit status=%d body=%s", omit.Code, omit.Body.String())
	}

	w := userAPIReq(t, f.srv, http.MethodGet, "/api/user/v1/config?project=proj", admin, "", "")
	if w.Code != http.StatusOK {
		t.Fatalf("config get status=%d body=%s", w.Code, w.Body.String())
	}
	var out map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	projects, _ := out["projects"].([]any)
	if len(projects) != 1 {
		t.Fatalf("projects=%v", out["projects"])
	}
	proj, _ := projects[0].(map[string]any)
	teams, _ := proj["teams"].([]any)
	if len(teams) != 1 {
		t.Fatalf("teams=%v", proj["teams"])
	}
	team, _ := teams[0].(map[string]any)
	if team["label"] != "Engineering" || team["capabilities"] != "builder" {
		t.Fatalf("omitted team save wiped fields: %v", team)
	}
	members, _ := team["members"].([]any)
	if len(members) != 1 {
		t.Fatalf("members=%v", team["members"])
	}

	write := userAPIReq(t, f.srv, http.MethodPost, "/api/user/v1/config/project-team-set", admin, "", `{"name":"proj","key":"eng","label":"Platform","capabilities":"builder"}`)
	if write.Code != http.StatusOK {
		t.Fatalf("team write status=%d body=%s", write.Code, write.Body.String())
	}
	w = userAPIReq(t, f.srv, http.MethodGet, "/api/user/v1/config?project=proj", admin, "", "")
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	projects, _ = out["projects"].([]any)
	proj, _ = projects[0].(map[string]any)
	teams, _ = proj["teams"].([]any)
	team, _ = teams[0].(map[string]any)
	if team["label"] != "Platform" || team["capabilities"] != "builder" {
		t.Fatalf("explicit team write failed: %v", team)
	}
}
