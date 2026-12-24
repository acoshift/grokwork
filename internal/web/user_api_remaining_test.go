package web

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/acoshift/grokwork/internal/bot"
	"github.com/acoshift/grokwork/internal/config"
	"github.com/acoshift/grokwork/internal/filestore"
	"github.com/acoshift/grokwork/internal/history"
	"github.com/acoshift/grokwork/internal/iosdevice"
	"github.com/acoshift/grokwork/internal/sessionstore"
)

func TestUserAPIPRDiffIndexMarksGeneratedFiles(t *testing.T) {
	f := newAuthFixture(t, func(cfg *config.Config) {
		pc := cfg.Projects["proj"]
		pc.GitHub = &config.ProjectGitHubConfig{Repos: []config.GitHubRepoRef{{Owner: "acme", Repo: "app"}}}
		cfg.Projects["proj"] = pc
	})
	enableUserAPI(t, f.cfg)
	f.srv.ghRunner = func(_ context.Context, _, name string, args ...string) ([]byte, error) {
		joined := strings.Join(args, " ")
		if name == "gh" && strings.HasPrefix(joined, "pr diff") {
			return []byte("diff --git a/foo.go b/foo.go\n--- a/foo.go\n+++ b/foo.go\n@@ -1 +1 @@\n-old\n+new\n" +
				"diff --git a/go.sum b/go.sum\n--- a/go.sum\n+++ b/go.sum\n@@ -1 +1,2 @@\n keep\n+example.com/mod v1.0.0 h1:abc=\n"), nil
		}
		return []byte("{}"), nil
	}
	secret := mintMemberLoginToken(t, f.srv)
	w := userAPIReq(t, f.srv, http.MethodGet, "/api/user/v1/prs/acme/app/9/diff", secret, "", "")
	if w.Code != http.StatusOK {
		t.Fatalf("diff status=%d body=%s", w.Code, w.Body.String())
	}
	var out map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	files, _ := out["files"].([]any)
	got := map[string]any{}
	for _, item := range files {
		file, _ := item.(map[string]any)
		path, _ := file["path"].(string)
		got[path] = file["generated"]
	}
	if got["go.sum"] != true {
		t.Fatalf("go.sum generated=%v body=%s", got["go.sum"], w.Body.String())
	}
	if got["foo.go"] != false {
		t.Fatalf("foo.go generated=%v body=%s", got["foo.go"], w.Body.String())
	}
}

func TestUserAPIGitHubImageProxyServesBearer(t *testing.T) {
	f := newAuthFixture(t, nil)
	enableUserAPI(t, f.cfg)
	var saw string
	f.srv.githubImageGet = func(_ context.Context, rawURL string) (string, []byte, error) {
		saw = rawURL
		return "image/png", githubImagePNG, nil
	}
	secret := mintMemberLoginToken(t, f.srv)
	const asset = "https://github.com/user-attachments/assets/aaaaaaaa-bbbb-cccc-dddd-eeeeeeeeeeee"
	path := "/api/user/v1/projects/proj/github-images?u=" + asset

	cookieOnly := userAPIReq(t, f.srv, http.MethodGet, path, "", "cookie-sid", "")
	if cookieOnly.Code != http.StatusUnauthorized {
		t.Fatalf("cookie status=%d", cookieOnly.Code)
	}

	w := userAPIReq(t, f.srv, http.MethodGet, path, secret, "", "")
	if w.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
	}
	if saw != asset {
		t.Fatalf("fetched %q", saw)
	}
	if w.Header().Get("Content-Type") != "image/png" {
		t.Fatalf("ctype=%q", w.Header().Get("Content-Type"))
	}
	if w.Header().Get("X-Content-Type-Options") != "nosniff" {
		t.Fatal("missing nosniff")
	}
	if !bytes.Equal(w.Body.Bytes(), githubImagePNG) {
		t.Fatalf("body mismatch len=%d", len(w.Body.Bytes()))
	}

	hidden := userAPIReq(t, f.srv, http.MethodGet, "/api/user/v1/projects/nope/github-images?u="+asset, secret, "", "")
	if hidden.Code != http.StatusNotFound {
		t.Fatalf("hidden project status=%d", hidden.Code)
	}

	raw := userAPIReq(t, f.srv, http.MethodGet, "/api/user/v1/projects/proj/github-images?u=https://github.com/acme/app/raw/main/secret.png", secret, "", "")
	if raw.Code != http.StatusBadRequest {
		t.Fatalf("raw repo url status=%d", raw.Code)
	}
}

func TestUserAPIProjectAgentGatesAndChat(t *testing.T) {
	f, hold := agentFixture(t)
	enableUserAPI(t, f.cfg)
	member := mintMemberLoginToken(t, f.srv)
	viewer := mintViewerLoginToken(t, f.srv)

	if w := userAPIReq(t, f.srv, http.MethodGet, "/api/user/v1/projects/proj/agent", viewer, "", ""); w.Code != http.StatusForbidden {
		t.Fatalf("viewer GET=%d body=%s", w.Code, w.Body.String())
	}
	if w := userAPIReq(t, f.srv, http.MethodPost, "/api/user/v1/projects/proj/agent", viewer, "", `{"prompt":"hi"}`); w.Code != http.StatusForbidden {
		t.Fatalf("viewer POST=%d body=%s", w.Code, w.Body.String())
	}

	empty := userAPIReq(t, f.srv, http.MethodGet, "/api/user/v1/projects/proj/agent", member, "", "")
	if empty.Code != http.StatusOK {
		t.Fatalf("empty GET=%d body=%s", empty.Code, empty.Body.String())
	}
	var first map[string]any
	if err := json.Unmarshal(empty.Body.Bytes(), &first); err != nil {
		t.Fatal(err)
	}
	if first["started"] != false {
		t.Fatalf("first visit started=%v", first["started"])
	}
	if _, ok := first["cwd"]; ok {
		t.Fatal("agent JSON must not include cwd")
	}

	if err := os.WriteFile(hold, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	post := userAPIReq(t, f.srv, http.MethodPost, "/api/user/v1/projects/proj/agent", member, "", `{"prompt":"fix the login bug"}`)
	if post.Code != http.StatusOK {
		t.Fatalf("POST=%d body=%s", post.Code, post.Body.String())
	}
	id := f.srv.bot.FindProjectAgent("proj", "member-1")
	if id == "" {
		t.Fatal("chat was not created")
	}
	live := userAPIReq(t, f.srv, http.MethodGet, "/api/user/v1/projects/proj/agent", member, "", "")
	if live.Code != http.StatusOK {
		t.Fatalf("live GET=%d body=%s", live.Code, live.Body.String())
	}
	var liveOut map[string]any
	if err := json.Unmarshal(live.Body.Bytes(), &liveOut); err != nil {
		t.Fatal(err)
	}
	if liveOut["busy"] != true || liveOut["started"] != true {
		t.Fatalf("live chat=%s", live.Body.String())
	}

	otherSID, _, err := f.srv.LoginAs("allow-user", "Allow", config.WebRoleMember)
	if err != nil {
		t.Fatal(err)
	}
	other := createLoginToken(t, f.srv.Handler(), otherSID, csrfFor(t, f.srv.Handler(), otherSID), "")
	otherGet := userAPIReq(t, f.srv, http.MethodGet, "/api/user/v1/projects/proj/agent", other, "", "")
	if otherGet.Code != http.StatusOK {
		t.Fatalf("other GET=%d", otherGet.Code)
	}
	if strings.Contains(otherGet.Body.String(), "login bug") {
		t.Fatal("another person's chat is visible")
	}

	if err := os.Remove(hold); err != nil {
		t.Fatal(err)
	}
	bot.WaitIdleForTest(f.srv.bot, 10*time.Second)

	done := userAPIReq(t, f.srv, http.MethodGet, "/api/user/v1/projects/proj/agent", member, "", "")
	if done.Code != http.StatusOK {
		t.Fatalf("done GET=%d body=%s", done.Code, done.Body.String())
	}
	if !strings.Contains(done.Body.String(), "the fix") || !strings.Contains(done.Body.String(), "fix the login bug") {
		t.Fatalf("transcript missing: %s", done.Body.String())
	}

	reset := userAPIReq(t, f.srv, http.MethodPost, "/api/user/v1/projects/proj/agent/new", member, "", `{}`)
	if reset.Code != http.StatusOK {
		t.Fatalf("new=%d body=%s", reset.Code, reset.Body.String())
	}

	f.cfg.WebAuth.Features.ProjectAgent = false
	off := userAPIReq(t, f.srv, http.MethodGet, "/api/user/v1/projects/proj/agent", member, "", "")
	if off.Code != http.StatusNotFound {
		t.Fatalf("flag off GET=%d body=%s", off.Code, off.Body.String())
	}
	offPost := userAPIReq(t, f.srv, http.MethodPost, "/api/user/v1/projects/proj/agent", member, "", `{"prompt":"hi"}`)
	if offPost.Code != http.StatusNotFound {
		t.Fatalf("flag off POST=%d body=%s", offPost.Code, offPost.Body.String())
	}
}

func TestUserAPIProjectAgentHiddenProjectLooksMissing(t *testing.T) {
	f, _ := agentFixture(t)
	enableUserAPI(t, f.cfg)
	member := mintMemberLoginToken(t, f.srv)
	w := userAPIReq(t, f.srv, http.MethodGet, "/api/user/v1/projects/secret/agent", member, "", "")
	if w.Code != http.StatusNotFound {
		t.Fatalf("hidden project status=%d body=%s", w.Code, w.Body.String())
	}
}

func TestWebNewRefusesCorruptIOSDevices(t *testing.T) {
	f := newAuthFixture(t, nil)
	path := filepath.Join(f.cfg.DataDir, iosdevice.FileName)
	if err := os.WriteFile(path, []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	defer func() {
		if recover() == nil {
			t.Fatal("corrupt ios-devices.json must stop boot")
		}
	}()
	_ = New(f.cfg, f.srv.sessions, f.srv.history, f.srv.bot)
}

func TestEnsureIOSDevicesDoesNotSwallowLoadError(t *testing.T) {
	f := newAuthFixture(t, nil)
	f.srv.iosDevices = nil
	path := filepath.Join(f.cfg.DataDir, iosdevice.FileName)
	if err := os.WriteFile(path, []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	defer func() {
		if recover() == nil {
			t.Fatal("ensureIOSDevices must not swallow a corrupt store")
		}
	}()
	_ = f.srv.ensureIOSDevices()
}

func TestUserAPIProjectAgentDoesNotLeakOtherChatHistory(t *testing.T) {
	f, _ := agentFixture(t)
	enableUserAPI(t, f.cfg)
	if err := f.srv.sessions.Set("w_theirs", sessionstore.Entry{
		Project: "proj", OwnerID: "allow-user", SessionKind: sessionstore.SessionKindProjectAgent,
	}); err != nil {
		t.Fatal(err)
	}
	if err := f.srv.history.Append("w_theirs", history.Turn{
		Prompt: "secret prompt", Response: "secret reply", Status: "done", RunKind: bot.RunKindChat,
	}); err != nil {
		t.Fatal(err)
	}
	member := mintMemberLoginToken(t, f.srv)
	w := userAPIReq(t, f.srv, http.MethodGet, "/api/user/v1/projects/proj/agent", member, "", "")
	if w.Code != http.StatusOK {
		t.Fatalf("GET=%d body=%s", w.Code, w.Body.String())
	}
	if strings.Contains(w.Body.String(), "secret prompt") || strings.Contains(w.Body.String(), "secret reply") {
		t.Fatalf("leaked another chat: %s", w.Body.String())
	}
}

func TestUserAPIProjectAgentOlderTurns(t *testing.T) {
	f, _ := agentFixture(t)
	enableUserAPI(t, f.cfg)
	if err := f.srv.sessions.Set("w_chat", sessionstore.Entry{
		Project: "proj", OwnerID: "member-1", SessionKind: sessionstore.SessionKindProjectAgent,
	}); err != nil {
		t.Fatal(err)
	}
	for i := range agentTurnsShown + 5 {
		if err := f.srv.history.Append("w_chat", history.Turn{
			Project: "proj", Prompt: fmt.Sprintf("message-%02d.", i), Response: "ok",
		}); err != nil {
			t.Fatal(err)
		}
	}
	member := mintMemberLoginToken(t, f.srv)
	recent := userAPIReq(t, f.srv, http.MethodGet, "/api/user/v1/projects/proj/agent", member, "", "")
	if recent.Code != http.StatusOK {
		t.Fatalf("recent GET=%d body=%s", recent.Code, recent.Body.String())
	}
	var recentOut map[string]any
	if err := json.Unmarshal(recent.Body.Bytes(), &recentOut); err != nil {
		t.Fatal(err)
	}
	if recentOut["older"] != float64(5) {
		t.Fatalf("older=%v body=%s", recentOut["older"], recent.Body.String())
	}
	if strings.Contains(recent.Body.String(), "message-00.") || !strings.Contains(recent.Body.String(), "message-05.") {
		t.Fatalf("recent window=%s", recent.Body.String())
	}

	all := userAPIReq(t, f.srv, http.MethodGet, "/api/user/v1/projects/proj/agent?all=1", member, "", "")
	if all.Code != http.StatusOK {
		t.Fatalf("all GET=%d body=%s", all.Code, all.Body.String())
	}
	var allOut map[string]any
	if err := json.Unmarshal(all.Body.Bytes(), &allOut); err != nil {
		t.Fatal(err)
	}
	if _, ok := allOut["older"]; ok {
		t.Fatalf("all=1 still reports older: %s", all.Body.String())
	}
	if !strings.Contains(all.Body.String(), "message-00.") {
		t.Fatalf("all=1 missing oldest turn: %s", all.Body.String())
	}
}

func TestUserAPIFilesListIncludesDriveFolderURL(t *testing.T) {
	f := newAuthFixture(t, func(cfg *config.Config) {
		cfg.WebAuth.Features.Storage = true
	})
	enableUserAPI(t, f.cfg)
	if err := f.cfg.SetProjectStorageDrive("proj", "0ABcdEfghIjKlMnOp", "/etc/keys/drive.json"); err != nil {
		t.Fatal(err)
	}
	const folderURL = "https://drive.google.com/drive/folders/0ABcdEfghIjKlMnOp"
	fake := &fakeFilesBackend{
		folderOpenURL: folderURL,
		listEntries:   []filestore.Entry{{Name: "brief.pdf", Size: 4096}},
	}
	f.srv.filesBackendFn = func(filestore.Target) (filestore.Backend, error) { return fake, nil }

	member := mintMemberLoginToken(t, f.srv)
	w := userAPIReq(t, f.srv, http.MethodGet, "/api/user/v1/projects/proj/files", member, "", "")
	if w.Code != http.StatusOK {
		t.Fatalf("list status=%d body=%s", w.Code, w.Body.String())
	}
	var out map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	if out["folderOpenURL"] != folderURL {
		t.Fatalf("folderOpenURL=%v body=%s", out["folderOpenURL"], w.Body.String())
	}

	hidden := userAPIReq(t, f.srv, http.MethodGet, "/api/user/v1/projects/secret/files", member, "", "")
	if hidden.Code != http.StatusNotFound {
		t.Fatalf("hidden project status=%d body=%s", hidden.Code, hidden.Body.String())
	}
	if strings.Contains(hidden.Body.String(), folderURL) {
		t.Fatalf("hidden project leaked folder URL: %s", hidden.Body.String())
	}

	viewer := mintViewerLoginToken(t, f.srv)
	view := userAPIReq(t, f.srv, http.MethodGet, "/api/user/v1/projects/proj/files", viewer, "", "")
	if view.Code != http.StatusOK {
		t.Fatalf("viewer list status=%d body=%s", view.Code, view.Body.String())
	}
	if !strings.Contains(view.Body.String(), folderURL) {
		t.Fatalf("viewer list missing folder URL: %s", view.Body.String())
	}
}

func TestUserAPIFilesListGCSOmitsFolderURL(t *testing.T) {
	f := newAuthFixture(t, func(cfg *config.Config) {
		cfg.WebAuth.Features.Storage = true
	})
	enableUserAPI(t, f.cfg)
	if err := f.cfg.SetProjectStorageGCS("proj", "test-bucket", "pre", "/etc/keys/svc.json"); err != nil {
		t.Fatal(err)
	}
	fake := &fakeFilesBackend{listEntries: []filestore.Entry{{Name: "notes.txt", Size: 4}}}
	f.srv.filesBackendFn = func(filestore.Target) (filestore.Backend, error) { return fake, nil }

	member := mintMemberLoginToken(t, f.srv)
	w := userAPIReq(t, f.srv, http.MethodGet, "/api/user/v1/projects/proj/files", member, "", "")
	if w.Code != http.StatusOK {
		t.Fatalf("list status=%d body=%s", w.Code, w.Body.String())
	}
	if strings.Contains(w.Body.String(), "folderOpenURL") {
		t.Fatalf("GCS list included folderOpenURL: %s", w.Body.String())
	}
}

func TestUserAPIGrokOriginProbeGatesAndStatus(t *testing.T) {
	f := newAuthFixture(t, nil)
	enableUserAPI(t, f.cfg)
	admin := mintAdminLoginToken(t, f.srv)
	member := mintMemberLoginToken(t, f.srv)
	viewer := mintViewerLoginToken(t, f.srv)
	path := "/api/user/v1/config/projects/proj/grok-origin"

	if w := userAPIReq(t, f.srv, http.MethodGet, path, member, "", ""); w.Code != http.StatusForbidden {
		t.Fatalf("member status=%d body=%s", w.Code, w.Body.String())
	}
	if w := userAPIReq(t, f.srv, http.MethodGet, path, viewer, "", ""); w.Code != http.StatusForbidden {
		t.Fatalf("viewer status=%d body=%s", w.Code, w.Body.String())
	}

	unset := userAPIReq(t, f.srv, http.MethodGet, path, admin, "", "")
	if unset.Code != http.StatusOK {
		t.Fatalf("unconfigured status=%d body=%s", unset.Code, unset.Body.String())
	}
	var unsetOut map[string]any
	if err := json.Unmarshal(unset.Body.Bytes(), &unsetOut); err != nil {
		t.Fatal(err)
	}
	if unsetOut["state"] != "unconfigured" || unsetOut["label"] != "not configured" {
		t.Fatalf("unconfigured=%s", unset.Body.String())
	}

	projPath, ok := f.cfg.ProjectPath("proj")
	if !ok {
		t.Fatal("missing project path")
	}
	if err := exec.Command("git", "init", "-q", projPath).Run(); err != nil {
		t.Fatal(err)
	}
	if err := f.cfg.SetProjectRepoFetch("proj", 5, true, "cursoruser/app"); err != nil {
		t.Fatal(err)
	}
	failed := userAPIReq(t, f.srv, http.MethodGet, path+"?repo=evil/other", admin, "", "")
	if failed.Code != http.StatusOK {
		t.Fatalf("configured status=%d body=%s", failed.Code, failed.Body.String())
	}
	var failedOut map[string]any
	if err := json.Unmarshal(failed.Body.Bytes(), &failedOut); err != nil {
		t.Fatal(err)
	}
	if failedOut["state"] != "failed" || failedOut["label"] != "not connected" {
		t.Fatalf("failed=%s", failed.Body.String())
	}
	if failedOut["detail"] != "origin remote is not available" {
		t.Fatalf("detail=%v body=%s", failedOut["detail"], failed.Body.String())
	}
	body := failed.Body.String()
	for _, leak := range []string{projPath, "evil/other", "/etc/", "tok", "credentials"} {
		if strings.Contains(body, leak) {
			t.Fatalf("probe leaked %q: %s", leak, body)
		}
	}

	missing := userAPIReq(t, f.srv, http.MethodGet, "/api/user/v1/config/projects/missing/grok-origin", admin, "", "")
	if missing.Code != http.StatusNotFound {
		t.Fatalf("missing project status=%d body=%s", missing.Code, missing.Body.String())
	}
}
