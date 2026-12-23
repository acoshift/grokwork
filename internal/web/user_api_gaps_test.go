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
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/acoshift/grokwork/internal/bot"
	"github.com/acoshift/grokwork/internal/config"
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
	ordinary := userAPIReq(t, f.srv, http.MethodPost, "/api/user/v1/sessions/w_missing/continue", secret, "", `{"prompt":"`+big+`"}`)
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
