package web

import (
	"bytes"
	"io"
	"mime"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/acoshift/grokwork/internal/audit"
	"github.com/acoshift/grokwork/internal/bot"
	"github.com/acoshift/grokwork/internal/history"
	"github.com/acoshift/grokwork/internal/usermcp"
)

func downloadFixture(t *testing.T) (*authFixture, string) {
	t.Helper()
	f := projectAgentFixture(t)
	enableUserMCP(t, f.cfg)
	return f, mintMemberLoginToken(t, f.srv)
}

func putArtifact(t *testing.T, srv *Server, sessionID, name string, body []byte) string {
	t.Helper()
	att, err := srv.history.PutArtifact(sessionID, history.File{Name: name, Bytes: body})
	if err != nil {
		t.Fatal(err)
	}
	return att.Name
}

func createDownload(t *testing.T, srv *Server, token string, args map[string]any) (out map[string]any, path string) {
	t.Helper()
	out, isErr, w := mcpTool(t, srv, token, usermcp.ToolSessionFileGet, args)
	if isErr || out == nil {
		t.Fatalf("session_file_get %v: %v %s", args, out, w.Body)
	}
	_, id, ok := strings.Cut(out["url"].(string), "/mcp/user/downloads/")
	if !ok || !strings.HasPrefix(out["url"].(string), srv.cfg.WebPublicBaseURLValue()+"/") {
		t.Fatalf("url=%v", out["url"])
	}
	return out, "/mcp/user/downloads/" + id
}

func download(srv *Server, method, path string) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	srv.Handler().ServeHTTP(w, httptest.NewRequest(method, path, nil))
	return w
}

func wantDownloadGone(t *testing.T, srv *Server, why, path string) {
	t.Helper()
	for _, method := range []string{http.MethodHead, http.MethodGet} {
		w := download(srv, method, path)
		if w.Code != http.StatusNotFound || w.Header().Get("Cache-Control") != "no-store" || (method == http.MethodGet && w.Body.String() != "download not found or expired\n") {
			t.Errorf("%s: %s = %d %s", why, method, w.Code, w.Body)
		}
	}
}

func TestUserMCPDownloadSources(t *testing.T) {
	f, token := downloadFixture(t)
	dir := t.TempDir()
	file := func(name, body string) string {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		return p
	}
	if err := f.srv.history.AppendFiles("w_here", history.Turn{Prompt: "look", Status: "done", Project: "proj"}, []history.File{
		{Path: file("page.html", "<script>"), Name: "page.html", ContentType: "text/html"},
	}); err != nil {
		t.Fatal(err)
	}
	putArtifact(t, f.srv, "w_here", "secret-report.csv", []byte("a,b"))
	if err := bot.SeedActiveRunForTest(f.srv.bot, "w_here", "proj", "p", ""); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { bot.FinishRunForTest(f.srv.bot, "w_here") })
	bot.PublishRunAttachmentsForTest(f.srv.bot, "w_here", []string{file("live.txt", "live")})
	putArtifact(t, f.srv, "w_mine", "chat.txt", []byte("mine"))
	putArtifact(t, f.srv, "w_theirs", "chat.txt", []byte("theirs"))

	// session_get is where an agent finds the arguments.
	got, _, _ := mcpTool(t, f.srv, token, usermcp.ToolSessionGet, map[string]any{"sessionId": "w_here"})
	first := func(list any) map[string]any { return list.([]any)[0].(map[string]any) }
	turn := first(got["turns"])
	for _, tc := range []struct {
		args       map[string]any
		body, kind string
	}{
		{map[string]any{"sessionId": "w_here", "name": first(got["artifacts"])["name"]}, "a,b", "text/csv"},
		{map[string]any{"sessionId": "w_here", "name": first(turn["files"])["name"], "source": "turn", "turn": turn["n"]}, "<script>", "text/html"},
		{map[string]any{"sessionId": "w_here", "name": first(got["runFiles"])["name"], "source": "run"}, "live", "text/plain"},
		{map[string]any{"sessionId": "w_mine", "name": "chat.txt"}, "mine", "text/plain"},
	} {
		out, path := createDownload(t, f.srv, token, tc.args)
		if out["name"] != tc.args["name"] || out["size"] != float64(len(tc.body)) || out["contentType"] != tc.kind || out["method"] != "GET" {
			t.Errorf("%v: %v", tc.args, out)
		}
		if at, err := time.Parse(time.RFC3339, out["expiresAt"].(string)); err != nil || time.Until(at) > userMCPDownloadTTL || time.Until(at) < userMCPDownloadTTL-time.Minute {
			t.Errorf("expiresAt=%v", out["expiresAt"])
		}
		// HEAD tells the size and spends nothing.
		if w := download(f.srv, http.MethodHead, path); w.Code != 200 || w.Body.Len() != 0 || w.Header().Get("Content-Length") == "" {
			t.Errorf("HEAD = %d %v", w.Code, w.Header())
		}
		w := download(f.srv, http.MethodGet, path)
		h := w.Header()
		if w.Code != 200 || w.Body.String() != tc.body || h.Get("Content-Type") != tc.kind {
			t.Errorf("%v: %d %q %v", tc.args, w.Code, w.Body, h)
		}
		_, params, err := mime.ParseMediaType(h.Get("Content-Disposition"))
		if err != nil || params["filename"] != tc.args["name"] || h.Get("X-Content-Type-Options") != "nosniff" || h.Get("Cache-Control") != "no-store" ||
			h.Get("Content-Security-Policy") != "default-src 'none'; sandbox" || h.Get("Referrer-Policy") != "no-referrer" {
			t.Errorf("headers=%v", h)
		}
		wantDownloadGone(t, f.srv, "spent", path)
		if auditContains(t, f.srv, filepath.Base(path)) {
			t.Error("the audit log holds a link")
		}
	}
	if ev := lastAudit(t, f, audit.ActionSessionFileLink); !ev.OK || ev.Actor != "member-1" || ev.Detail["threadId"] != "w_mine" || ev.Detail["size"] != 4.0 || ev.Detail["source"] != "user-mcp" {
		t.Errorf("audit=%+v", ev)
	}
	if auditContains(t, f.srv, "secret-report") {
		t.Error("the audit log holds a file name")
	}

	const missing = "file not found: use a name and source that session_get lists"
	for _, tc := range []struct {
		args map[string]any
		want string
	}{
		{map[string]any{"sessionId": "w_theirs", "name": "chat.txt"}, "not found"},
		{map[string]any{"sessionId": "nope", "name": "chat.txt"}, "not found"},
		{map[string]any{"sessionId": "w_here"}, "name is required"},
		{map[string]any{"sessionId": "w_here", "name": "x", "source": "disk"}, "source must be artifact, turn, or run"},
		{map[string]any{"sessionId": "w_here", "name": "page.html", "source": "turn"}, "turn is required with source turn: use the turn's n from session_get"},
		{map[string]any{"sessionId": "w_here", "name": "page.html", "source": "turn", "turn": 9}, missing},
		{map[string]any{"sessionId": "w_here", "name": "page.html"}, missing},
		{map[string]any{"sessionId": "w_here", "name": "../artifacts.json"}, missing},
		{map[string]any{"sessionId": "w_here", "name": "../../../config.json"}, missing},
		{map[string]any{"sessionId": "w_here", "name": f.cfg.ConfigPath, "source": "run"}, missing},
		{map[string]any{"sessionId": "w_here", "name": "..", "source": "turn", "turn": 1}, missing},
	} {
		if out, isErr, _ := mcpTool(t, f.srv, token, usermcp.ToolSessionFileGet, tc.args); !isErr || out["error"] != tc.want {
			t.Errorf("%v: %v, want %q", tc.args, out, tc.want)
		}
	}
}

func TestUserMCPDownloadChecksAccessAgain(t *testing.T) {
	for name, revoke := range map[string]func(*testing.T, *authFixture){
		"user MCP off": func(t *testing.T, f *authFixture) {
			if err := f.cfg.SetUserMCPEnabled(false); err != nil {
				t.Fatal(err)
			}
		},
		"no web role": func(t *testing.T, f *authFixture) {
			f.cfg.WebAuth.MemberDiscordIDs = nil
			for name, pc := range f.cfg.Projects { // members of a project may sign in too
				pc.AllowedUserIDs = []string{"allow-user"}
				f.cfg.Projects[name] = pc
			}
			if role, ok := f.cfg.ResolveWebRoleForConfig("member-1"); ok {
				t.Fatalf("still has role %s", role)
			}
		},
		"off the project": func(t *testing.T, f *authFixture) {
			pc := f.cfg.Projects["proj"]
			pc.AllowedUserIDs = []string{"allow-user"}
			f.cfg.Projects["proj"] = pc
		},
		"session gone": func(t *testing.T, f *authFixture) {
			if err := f.srv.sessions.Delete("w_here"); err != nil {
				t.Fatal(err)
			}
			if err := os.RemoveAll(filepath.Join(f.cfg.DataDir, "history")); err != nil {
				t.Fatal(err)
			}
		},
		"file replaced": func(t *testing.T, f *authFixture) {
			p := filepath.Join(filepath.Join(f.cfg.DataDir, "history"), "w_here", "out", "a.txt")
			if err := os.WriteFile(p, []byte("other bytes"), 0o600); err != nil {
				t.Fatal(err)
			}
		},
		"file gone": func(t *testing.T, f *authFixture) {
			if err := os.Remove(filepath.Join(filepath.Join(f.cfg.DataDir, "history"), "w_here", "out", "a.txt")); err != nil {
				t.Fatal(err)
			}
		},
		"login token revoked": func(t *testing.T, f *authFixture) {
			for _, rec := range f.srv.loginTokens.ListByOwner("member-1") {
				if err := f.srv.loginTokens.Revoke("member-1", rec.ID); err != nil {
					t.Fatal(err)
				}
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			f, token := downloadFixture(t)
			putArtifact(t, f.srv, "w_here", "a.txt", []byte("x"))
			_, path := createDownload(t, f.srv, token, map[string]any{"sessionId": "w_here", "name": "a.txt"})
			if w := download(f.srv, http.MethodHead, path); w.Code != 200 {
				t.Fatalf("before: %d", w.Code)
			}
			revoke(t, f)
			wantDownloadGone(t, f.srv, name, path)
		})
	}
}

// Also covers the server's ReadTimeout, which a slow transfer outlives.
func TestUserMCPDownloadCutOffCanBeRetried(t *testing.T) {
	f, token := downloadFixture(t)
	big := bytes.Repeat([]byte("0123456789abcdef"), 24<<20/16)
	putArtifact(t, f.srv, "w_here", "big.bin", big)
	_, path := createDownload(t, f.srv, token, map[string]any{"sessionId": "w_here", "name": "big.bin"})

	f.srv.App().Server().ReadTimeout = 200 * time.Millisecond
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	go func() { _ = f.srv.App().Serve(ln) }()
	t.Cleanup(func() { _ = f.srv.Shutdown() })
	get := func() *http.Response {
		t.Helper()
		req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, "http://"+ln.Addr().String()+path, nil)
		if err != nil {
			t.Fatal(err)
		}
		// A range must not turn one link into many partial downloads.
		req.Header.Set("Range", "bytes=0-9")
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		return res
	}

	first := get()
	if _, err := io.ReadFull(first.Body, make([]byte, 1024)); err != nil || first.StatusCode != 200 {
		t.Fatal(first.StatusCode, err)
	}
	second := get()
	second.Body.Close()
	if second.StatusCode != http.StatusConflict {
		t.Fatalf("a second download at the same time = %d", second.StatusCode)
	}
	first.Body.Close()

	var res *http.Response
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		if res = get(); res.StatusCode != http.StatusConflict {
			break
		}
		res.Body.Close()
		if time.Now().After(deadline) {
			t.Fatal("the link stayed busy after the client went away")
		}
	}
	defer res.Body.Close()
	time.Sleep(400 * time.Millisecond)
	if got, err := io.ReadAll(res.Body); err != nil || res.StatusCode != 200 || !bytes.Equal(got, big) {
		t.Fatalf("retry: %d, %d bytes, %v", res.StatusCode, len(got), err)
	}
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		if _, ok := f.srv.mcpDownloads.get(filepath.Base(path)); !ok {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("a completed download did not spend its link")
		}
	}
	wantDownloadGone(t, f.srv, "spent", path)
}

func TestUserMCPDownloadLinksExpireAndAreCapped(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var d userMCPDownloads
		mine := userMCPDownload{p: userMCPPrincipal{ActorID: "a"}}
		id, err := d.create(mine)
		if err != nil {
			t.Fatal(err)
		}
		for range userMCPDownloadMaxOpen - 1 {
			if _, err := d.create(mine); err != nil {
				t.Fatal(err)
			}
		}
		if _, err := d.create(mine); err == nil {
			t.Error("no cap on open links")
		}
		if _, err := d.create(userMCPDownload{p: userMCPPrincipal{ActorID: "b"}}); err != nil {
			t.Errorf("one account's links count against another: %v", err)
		}
		time.Sleep(userMCPDownloadTTL - time.Second)
		if _, ok := d.get(id); !ok {
			t.Error("expired early")
		}
		time.Sleep(2 * time.Second)
		if ok, busy := d.begin(id); ok || busy || len(d.m) != 0 {
			t.Errorf("after expiry: ok=%v busy=%v left=%d", ok, busy, len(d.m))
		}
		if _, err := d.create(mine); err != nil {
			t.Errorf("expired links still count: %v", err)
		}
	})
}

func TestShellSafeFileName(t *testing.T) {
	for in, want := range map[string]string{
		"report.xlsx":        "report.xlsx",
		"my report (1).pdf":  "my_report__1_.pdf",
		"รายงานปีนี้.pdf":    "รายงานปีนี้.pdf",
		"a'; touch pwned; '": "a___touch_pwned___",
		"$(id)`id`":          "__id__id_",
		"-o.txt":             "o.txt",
		"-":                  "download",
		"..":                 "download",
		".bashrc":            "bashrc",
		"../../etc/passwd":   "_.._etc_passwd",
		`..\x`:               "_x",
		"a\nb\r\x00\x1b[2J":  "a_b____2J",
		"a\u202egnp.exe":     "a_gnp.exe",
		"\xff\xfe":           "__",
		"":                   "download",
	} {
		if got := shellSafeFileName(in); got != want {
			t.Errorf("%q = %q, want %q", in, got, want)
		}
	}
}

// Runs the returned command in a real shell, with a curl that records its arguments.
func TestUserMCPDownloadCommandWithHostileNames(t *testing.T) {
	sh, err := exec.LookPath("sh")
	if err != nil {
		t.Skip("no sh")
	}
	f, token := downloadFixture(t)
	bin := t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, "curl"), []byte("#!/bin/sh\nfor a in \"$@\"; do printf '%s\\n' \"$a\"; done\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"it's; touch pwned; '.txt", "$(touch pwned)", "`touch pwned`", "-K evil", "a\n touch pwned\n.txt", "quo\"te.txt", ".envrc"} {
		stored := putArtifact(t, f.srv, "w_here", name, []byte("x"))
		out, path := createDownload(t, f.srv, token, map[string]any{"sessionId": "w_here", "name": stored})
		dir := t.TempDir()
		cmd := exec.CommandContext(t.Context(), sh, "-c", out["command"].(string))
		cmd.Dir = dir
		cmd.Env = []string{"PATH=" + bin + ":/usr/bin:/bin"}
		raw, err := cmd.Output()
		want := "--fail-with-body\n-o\n" + shellSafeFileName(stored) + "\n" + out["url"].(string) + "\n"
		if left, _ := os.ReadDir(dir); err != nil || string(raw) != want || len(left) != 0 {
			t.Errorf("%q: %v args=%q left=%v", name, err, raw, left)
		}
		w := download(f.srv, http.MethodGet, path)
		_, params, err := mime.ParseMediaType(w.Header().Get("Content-Disposition"))
		if err != nil || w.Code != 200 || params["filename"] != stored {
			t.Errorf("%q: %d %v %v", name, w.Code, params, err)
		}
	}
}
