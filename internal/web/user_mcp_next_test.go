package web

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/acoshift/grokwork/internal/audit"
	"github.com/acoshift/grokwork/internal/clickup"
	"github.com/acoshift/grokwork/internal/config"
	"github.com/acoshift/grokwork/internal/filestore"
	"github.com/acoshift/grokwork/internal/linear"
	"github.com/acoshift/grokwork/internal/sessionstore"
	"github.com/acoshift/grokwork/internal/usermcp"
)

func TestUserMCPSessionWebhook(t *testing.T) {
	f, token := downloadFixture(t)
	listed := func() bool {
		return strings.Contains(mcpRPC(t, f.srv, token, "tools/list", nil).Body.String(), `"session_webhook"`)
	}
	const target = "https://hooks.example.com/in/URL-SECRET"
	args := map[string]any{"sessionId": "w_here", "url": target}
	if _, isErr, _ := mcpTool(t, f.srv, token, "session_webhook", args); !isErr || listed() {
		t.Fatal("offered while it is off")
	}
	f.cfg.SessionWebhook = &config.SessionWebhookConfig{Enabled: true, AllowedHosts: []string{"hooks.example.com"}}
	out, isErr, w := mcpTool(t, f.srv, token, "session_webhook", args)
	secret, _ := out["secret"].(string)
	if isErr || !listed() || secret == "" || out["idle"] != true {
		t.Fatalf("set: %s", w.Body)
	}
	if e := mustSession(t, f.srv, "w_here"); e.WebhookURL != target || e.WebhookActorID != "member-1" {
		t.Fatalf("entry = %+v", e)
	}
	if ev := lastAuditRow(t, f.srv, audit.ActionSessionWebhook, true); ev.Detail["host"] != "hooks.example.com" {
		t.Errorf("audit = %+v", ev)
	}
	// Neither secret is shown again, to anybody.
	for _, tool := range []string{"session_get", "session_status", "sessions_list"} {
		_, _, w := mcpTool(t, f.srv, token, tool, map[string]any{"sessionId": "w_here"})
		if body := w.Body.String(); strings.Contains(body, "URL-SECRET") || strings.Contains(body, secret) {
			t.Errorf("%s shows a secret", tool)
		}
	}
	rows, _ := filepath.Glob(filepath.Join(f.cfg.DataDir, "audit", "*"))
	for _, name := range rows {
		if raw, _ := os.ReadFile(name); bytes.Contains(raw, []byte("URL-SECRET")) || bytes.Contains(raw, []byte(secret)) {
			t.Error("the audit log holds a secret")
		}
	}
	for _, bad := range []map[string]any{
		{"sessionId": "w_here", "url": "https://169.254.169.254/"},
		{"sessionId": "w_missing", "url": target},
		{"sessionId": "w_mine", "url": target}, // a chat with the project's agent
		{"sessionId": "w_theirs", "url": target},
	} {
		if _, isErr, _ := mcpTool(t, f.srv, token, "session_webhook", bad); !isErr {
			t.Errorf("accepted %v", bad)
		}
	}
	if out, isErr, _ := mcpTool(t, f.srv, token, "session_webhook", map[string]any{"sessionId": "w_here"}); isErr || out["webhook"] != false || out["secret"] != nil {
		t.Errorf("clear: %v", out)
	}
	if e := mustSession(t, f.srv, "w_here"); e.WebhookURL+e.WebhookSecret+e.WebhookActorID != "" {
		t.Errorf("not cleared: %+v", e)
	}
}

func TestUserMCPUnreadableTicketStartsNothing(t *testing.T) {
	srv, cfg, _ := fixEnabledServer(t)
	if err := cfg.SetProjectLinear("proj", true, "ENG", "lin-key", false); err != nil {
		t.Fatal(err)
	}
	if err := cfg.SetProjectClickUp("proj", true, "123", "155", "DEV", "cu-key", false); err != nil {
		t.Fatal(err)
	}
	down := &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) { return nil, errors.New("tracker down") })}
	srv.linearNew = func(key string) *linear.Client { c := linear.New(key); c.HTTP = down; return c }
	srv.clickupNew = func(key string) *clickup.Client { c := clickup.New(key); c.HTTP = down; return c }
	member := mcpAs("member-1", config.WebRoleMember)
	mcpRefused(t, srv, member, usermcp.ToolLinearFix, map[string]any{"project": "proj", "identifier": "ENG-9"}, "could not read ENG-9")
	lastAuditRow(t, srv, audit.ActionSessionStart, false)
	mcpRefused(t, srv, member, usermcp.ToolClickUpFix, map[string]any{"project": "proj", "id": "DEV-9"}, "could not read DEV-9")
	if n := srv.sessions.Count(); n != 0 {
		t.Fatalf("made %d sessions", n)
	}
}

// storageBackend keeps what was uploaded, and can fail.
type storageBackend struct {
	fakeFilesBackend
	stored map[string][]byte
	err    error
}

func (b *storageBackend) Upload(_ context.Context, local string, _ filestore.Target, object string, _ bool) error {
	if b.err != nil {
		return b.err
	}
	raw, err := os.ReadFile(local)
	b.stored[object] = raw
	return err
}

func (b *storageBackend) Describe(_ context.Context, _ filestore.Target, object string) (filestore.Entry, bool, error) {
	raw, ok := b.stored[object]
	return filestore.Entry{Name: filepath.Base(object), Size: int64(len(raw)), ContentType: "text/plain"}, ok, nil
}

func (b *storageBackend) Download(_ context.Context, _ filestore.Target, object, dest string) error {
	if b.err != nil {
		return b.err
	}
	return os.WriteFile(dest, b.stored[object], 0o600)
}

func TestUserMCPStorageByURL(t *testing.T) {
	f, token := downloadFixture(t)
	f.cfg.WebAuth.Features.Storage = true
	f.cfg.WebAuth.Features.StartSessions = false // storage alone must offer upload_create
	if err := f.cfg.SetProjectStorageDrive("proj", "0ABcdEfghIjKlMnOp", "/etc/keys/drive.json"); err != nil {
		t.Fatal(err)
	}
	be := &storageBackend{stored: map[string][]byte{}}
	f.srv.filesBackendFn = func(filestore.Target) (filestore.Backend, error) { return be, nil }
	big := bytes.Repeat([]byte("0123456789abcdef"), 1<<20/16)

	id, put := createUpload(t, f.srv, token, "a.txt")
	store := map[string]any{"project": "proj", "key": "dir/a.txt", "upload": id}
	if _, isErr, _ := mcpTool(t, f.srv, token, "files_upload", store); !isErr {
		t.Fatal("stored an upload with no file")
	}
	if w := putUpload(f.srv, put, big); w.Code != http.StatusOK {
		t.Fatal(w.Body)
	}
	for _, bad := range []map[string]any{
		{"project": "proj", "key": "k"},
		{"project": "proj", "key": "k", "upload": id, "content": "x"},
	} {
		if _, isErr, w := mcpTool(t, f.srv, token, "files_upload", bad); !isErr || !strings.Contains(w.Body.String(), "exactly one") {
			t.Errorf("%v: %s", bad, w.Body)
		}
	}
	// A failed store keeps the upload.
	be.err = errors.New("storage down")
	if _, isErr, _ := mcpTool(t, f.srv, token, "files_upload", store); !isErr {
		t.Fatal("storage error was dropped")
	}
	be.err = nil
	if _, isErr, w := mcpTool(t, f.srv, token, "files_upload", store); isErr || !bytes.Equal(be.stored["dir/a.txt"], big) {
		t.Fatalf("store: %s", w.Body)
	}
	if _, isErr, _ := mcpTool(t, f.srv, token, "files_upload", store); !isErr {
		t.Error("the upload was not spent")
	}
	staged, _ := filepath.Glob(filepath.Join(f.cfg.DataDir, "attachments", "web", "*"))
	if len(staged) != 0 {
		t.Errorf("left staged files: %v", staged)
	}
	if _, isErr, w := mcpTool(t, f.srv, token, "files_upload", map[string]any{"project": "proj", "key": "s.txt", "content": "small"}); isErr {
		t.Fatalf("content: %s", w.Body)
	}

	link := func(key string) string {
		t.Helper()
		out, isErr, w := mcpTool(t, f.srv, token, "files_download", map[string]any{"project": "proj", "key": key})
		if isErr || out["content"] != nil {
			t.Fatalf("files_download: %s", w.Body)
		}
		_, id, _ := strings.Cut(out["url"].(string), "/mcp/user/downloads/")
		return "/mcp/user/downloads/" + id
	}
	path := link("dir/a.txt")
	if w := download(f.srv, http.MethodHead, path); w.Code != http.StatusOK || w.Body.Len() != 0 {
		t.Errorf("HEAD = %d", w.Code)
	}
	be.err = errors.New("storage down")
	if w := download(f.srv, http.MethodGet, path); w.Code != http.StatusBadGateway || strings.Contains(w.Body.String(), "storage down") {
		t.Errorf("failed fetch = %d %s", w.Code, w.Body)
	}
	be.err = nil
	if w := download(f.srv, http.MethodGet, path); w.Code != http.StatusOK || !bytes.Equal(w.Body.Bytes(), big) || w.Header().Get("Content-Security-Policy") == "" {
		t.Errorf("GET = %d, %d bytes", w.Code, w.Body.Len())
	}
	wantDownloadGone(t, f.srv, "used", path)

	inline := func(key string) (map[string]any, bool) {
		out, isErr, _ := mcpTool(t, f.srv, token, "files_download", map[string]any{"project": "proj", "key": key, "inline": true})
		return out, isErr
	}
	if out, isErr := inline("s.txt"); isErr || out["content"] != "c21hbGw=" {
		t.Errorf("inline: %v", out)
	}
	if _, isErr := inline("dir/a.txt"); !isErr {
		t.Error("inline returned a large file")
	}

	// Access is read again when the URL is used.
	path = link("s.txt")
	pc := f.cfg.Projects["proj"]
	pc.AllowedUserIDs, pc.Teams = []string{"999"}, nil
	f.cfg.Projects["proj"] = pc
	wantDownloadGone(t, f.srv, "access lost", path)
}

func TestUserMCPToolGroups(t *testing.T) {
	f, token := downloadFixture(t)
	list := func(query string) (int, string) {
		r := httptest.NewRequest(http.MethodPost, "/mcp/user"+query, strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"tools/list"}`))
		r.Header.Set("Authorization", "Bearer "+token)
		w := httptest.NewRecorder()
		f.srv.Handler().ServeHTTP(w, r)
		return w.Code, w.Body.String()
	}
	if code, body := list("?tools=prs"); code != 200 || !strings.Contains(body, `"pr_get"`) || !strings.Contains(body, `"session_start"`) || strings.Contains(body, `"issue_get"`) {
		t.Errorf("prs: %d", code)
	}
	if _, body := list(""); !strings.Contains(body, `"issue_get"`) {
		t.Error("the default list is not complete")
	}
	if code, _ := list("?tools=nope"); code != http.StatusBadRequest {
		t.Errorf("unknown group = %d", code)
	}
}

func TestUserMCPSessionCommandsAccess(t *testing.T) {
	f, _ := downloadFixture(t)
	if _, _, err := f.srv.sessions.Patch("w_here", func(e *sessionstore.Entry) { e.SetOwner("admin-1", "Admin"); e.CoOwnerIDs = nil }); err != nil {
		t.Fatal(err)
	}
	member := mcpAs("member-1", config.WebRoleMember)
	// Someone else's session: only its owner may hand it off or change its tickets.
	mcpRefused(t, f.srv, member, usermcp.ToolSessionHandOff, map[string]any{"sessionId": "w_here", "to": "member-1"}, "")
	lastAuditRow(t, f.srv, audit.ActionSessionHandOff, false)
	mcpRefused(t, f.srv, member, usermcp.ToolSessionIssueLink, map[string]any{"sessionId": "w_here", "ref": "#1"}, "")
	for _, tool := range []string{usermcp.ToolSessionHandOff, usermcp.ToolSessionCheckpoint, usermcp.ToolSessionRestore, usermcp.ToolSessionSync, usermcp.ToolSessionVerify, usermcp.ToolSessionIssueLink, usermcp.ToolSessionIssueUnlink} {
		mcpRefused(t, f.srv, mcpAs("viewer-1", config.WebRoleViewer), tool, map[string]any{"sessionId": "w_here", "ref": "#1"}, "")
		mcpRefused(t, f.srv, member, tool, map[string]any{"sessionId": "w_theirs", "ref": "#1"}, "")
	}
	owner := mcpAs("admin-1", config.WebRoleAdmin)
	mcpRefused(t, f.srv, owner, usermcp.ToolSessionHandOff, map[string]any{"sessionId": "w_here", "to": "stranger"}, "member-1")
	mcpCall(t, f.srv, owner, usermcp.ToolSessionHandOff, map[string]any{"sessionId": "w_here", "to": "member-1"})
	if e := mustSession(t, f.srv, "w_here"); e.OwnerID != "member-1" {
		t.Fatalf("owner = %q", e.OwnerID)
	}
	mcpCall(t, f.srv, member, usermcp.ToolSessionIssueLink, map[string]any{"sessionId": "w_here", "ref": "acme/app#5"})
	lastAuditRow(t, f.srv, audit.ActionSessionIssueLink, true)
	mcpRefused(t, f.srv, member, usermcp.ToolSessionSync, map[string]any{"sessionId": "w_here"}, "no worktree")
}
