package web

import (
	"bytes"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/acoshift/grokwork/internal/bot"
	"github.com/acoshift/grokwork/internal/sessionstore"
)

func uploadServer(t *testing.T) (*Server, *bot.Bot, string) {
	t.Helper()
	srv, b := addressEnabledServer(t)
	t.Cleanup(func() { bot.WaitIdleForTest(b, 5*time.Second) })
	enableUserMCP(t, srv.cfg)
	if err := srv.sessions.Set("s-up", sessionstore.Entry{Project: "proj", Origin: "web"}); err != nil {
		t.Fatal(err)
	}
	return srv, b, mintMemberLoginToken(t, srv)
}

func createUpload(t *testing.T, srv *Server, secret, name string) (id, path string) {
	t.Helper()
	out, isErr, w := mcpTool(t, srv, secret, "upload_create", map[string]any{"name": name})
	if isErr || out == nil {
		t.Fatalf("upload_create: %v %s", out, w.Body.String())
	}
	id = out["uploadId"].(string)
	if !strings.HasPrefix(out["url"].(string), "http") {
		t.Fatalf("url is not absolute: %v", out["url"])
	}
	return id, "/mcp/user/uploads/" + id
}

func putUpload(srv *Server, path string, body []byte) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	srv.Handler().ServeHTTP(w, httptest.NewRequest(http.MethodPut, path, bytes.NewReader(body)))
	return w
}

func TestUserMCPUploadAttachesToStarts(t *testing.T) {
	srv, b, secret := uploadServer(t)
	big := bytes.Repeat([]byte("0123456789abcdef"), 30<<20/16) // over the web form's 25 MiB cap
	for _, tc := range []struct {
		tool string
		args map[string]any
	}{
		{"session_start", map[string]any{"project": "proj", "prompt": "read it", "mode": "investigate"}},
		{"session_continue", map[string]any{"sessionId": "s-up", "prompt": "read it"}},
		{"case_create", map[string]any{"project": "proj", "title": "broken"}},
	} {
		t.Run(tc.tool, func(t *testing.T) {
			var names []string
			var sizes []int64
			bot.SetStartTaskHookForTest(b, func(opts bot.StartTaskOpts) {
				for _, p := range opts.AttachmentPaths {
					fi, err := os.Stat(p)
					if err != nil {
						t.Error(err)
						continue
					}
					names, sizes = append(names, filepath.Base(p)), append(sizes, fi.Size())
				}
			})
			id1, url1 := createUpload(t, srv, secret, "app.log")
			id2, url2 := createUpload(t, srv, secret, "app.log")
			tc.args["uploads"] = []string{id1, id2}
			if out, isErr, _ := mcpTool(t, srv, secret, tc.tool, tc.args); !isErr || !strings.Contains(out["error"].(string), "no file yet") {
				t.Fatalf("start before the PUT = %v", out)
			}
			if w := putUpload(srv, url1, big); w.Code != http.StatusOK {
				t.Fatalf("PUT status=%d body=%s", w.Code, w.Body.String())
			}
			if w := putUpload(srv, url1, big); w.Code != http.StatusConflict {
				t.Fatalf("second PUT status=%d", w.Code)
			}
			if w := putUpload(srv, url2, []byte("small")); w.Code != http.StatusOK {
				t.Fatalf("PUT status=%d", w.Code)
			}
			if out, isErr, _ := mcpTool(t, srv, secret, tc.tool, tc.args); isErr {
				t.Fatalf("%s: %v", tc.tool, out)
			}
			if len(names) != 2 || names[0] != "app.log" || names[1] != "app_2.log" || sizes[0] != int64(len(big)) || sizes[1] != 5 {
				t.Fatalf("attached %v %v", names, sizes)
			}
			if out, isErr, _ := mcpTool(t, srv, secret, tc.tool, tc.args); !isErr {
				t.Fatalf("a spent upload was accepted again: %v", out)
			}
			bot.WaitIdleForTest(b, 5*time.Second)
			if left, _ := os.ReadDir(filepath.Join(srv.cfg.DataDir, "attachments", "web")); len(left) != 0 {
				t.Fatalf("staging leftovers: %v", left)
			}
		})
	}
}

func TestUserMCPUploadSurvivesFailedStartAndIsPrivate(t *testing.T) {
	srv, _, secret := uploadServer(t)
	id, url := createUpload(t, srv, secret, "../../etc/a.txt")
	if w := putUpload(srv, url, nil); w.Code != http.StatusBadRequest {
		t.Fatalf("empty PUT status=%d", w.Code)
	}
	if w := putUpload(srv, url, []byte("x")); w.Code != http.StatusOK {
		t.Fatalf("PUT after a failed one status=%d body=%s", w.Code, w.Body.String())
	}
	args := map[string]any{"uploads": []any{id}}
	files, err := srv.claimUserMCPUploads(userMCPPrincipal{ActorID: "member-1"}, args)
	if err != nil {
		t.Fatal(err)
	}
	root := filepath.Join(srv.cfg.DataDir, "attachments", "web")
	if rel, err := filepath.Rel(root, files.paths[0]); err != nil || strings.HasPrefix(rel, "..") {
		t.Fatalf("staged outside the root: %s", files.paths[0])
	}
	files.finish(io.ErrUnexpectedEOF)
	if _, err := os.Stat(files.paths[0]); !os.IsNotExist(err) {
		t.Fatalf("failed start left its files: %v", err)
	}
	if _, err := srv.claimUserMCPUploads(userMCPPrincipal{ActorID: "someone-else"}, args); err == nil || !strings.Contains(err.Error(), "not found") {
		t.Fatalf("another actor's claim = %v", err)
	}
	if files, err = srv.claimUserMCPUploads(userMCPPrincipal{ActorID: "member-1"}, args); err != nil {
		t.Fatalf("retry after a failed start: %v", err)
	}
	files.finish(io.ErrUnexpectedEOF)
	srv.mcpUploads.drop(id) // what expiry runs
	if left, _ := os.ReadDir(root); len(left) != 0 {
		t.Fatalf("expired upload left files: %v", left)
	}
	if w := putUpload(srv, url, []byte("x")); w.Code != http.StatusNotFound {
		t.Fatalf("PUT after expiry status=%d", w.Code)
	}
}

func TestUserMCPUploadLimits(t *testing.T) {
	srv, _, secret := uploadServer(t)
	_, url := createUpload(t, srv, secret, "a")
	req := httptest.NewRequest(http.MethodPut, url, strings.NewReader("x"))
	req.ContentLength = userMCPUploadMaxBytes + 1
	w := httptest.NewRecorder()
	srv.Handler().ServeHTTP(w, req)
	if w.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("oversize status=%d", w.Code)
	}
	for range userMCPUploadMaxOpen - 1 {
		createUpload(t, srv, secret, "a")
	}
	if out, isErr, _ := mcpTool(t, srv, secret, "upload_create", map[string]any{"name": "a"}); !isErr {
		t.Fatalf("no cap on open uploads: %v", out)
	}
	if err := srv.cfg.SetUserMCPEnabled(false); err != nil {
		t.Fatal(err)
	}
	if w := putUpload(srv, url, []byte("x")); w.Code != http.StatusNotFound {
		t.Fatalf("PUT with user MCP off status=%d", w.Code)
	}
}

// The server's ReadTimeout covers a whole request, so without the moving
// deadline any file slower than that is cut off.
func TestUserMCPUploadOutlivesReadTimeout(t *testing.T) {
	srv, _, secret := uploadServer(t)
	_, path := createUpload(t, srv, secret, "slow.bin")
	srv.App().Server().ReadTimeout = 200 * time.Millisecond
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	go func() { _ = srv.App().Serve(ln) }()
	t.Cleanup(func() { _ = srv.Shutdown() })
	pr, pw := io.Pipe()
	go func() {
		for range 6 {
			_, _ = pw.Write([]byte("chunk"))
			time.Sleep(100 * time.Millisecond)
		}
		_ = pw.Close()
	}()
	req, err := http.NewRequestWithContext(t.Context(), http.MethodPut, "http://"+ln.Addr().String()+path, pr)
	if err != nil {
		t.Fatal(err)
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	if body, _ := io.ReadAll(res.Body); res.StatusCode != http.StatusOK || !strings.Contains(string(body), `"size":30`) {
		t.Fatalf("status=%d body=%s", res.StatusCode, body)
	}
}

func TestProjectAgentIsNotOfferedUploads(t *testing.T) {
	if _, ok := projectAgentTools["upload_create"]; ok {
		t.Fatal("a chat has no shell to upload with")
	}
	def, _ := userMCPKnownTool("session_start")
	if props := withoutProjectArg(def.InputSchema)["properties"].(map[string]any); props["uploads"] != nil {
		t.Fatal("uploads is offered to the project agent")
	}
}
