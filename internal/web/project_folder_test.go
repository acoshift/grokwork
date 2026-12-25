package web

import (
	"encoding/base64"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/acoshift/grokwork/internal/audit"
	"github.com/acoshift/grokwork/internal/config"
	"github.com/acoshift/grokwork/internal/projfiles"
)

func folderServer(t *testing.T) (srv *Server, root string) {
	t.Helper()
	srv, cfg, _ := authOnServer(t)
	signIn(t, srv, "admin-1", config.WebRoleAdmin).post("/config/project-create", map[string]any{"name": "shop"}).want(200)
	root, _ = cfg.ProjectRoot("shop")
	if err := os.MkdirAll(filepath.Join(root, "api", ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "api", "secret.txt"), []byte("IN-REPO"), 0o644); err != nil {
		t.Fatal(err)
	}
	return srv, root
}

func TestProjectFolderFiles(t *testing.T) {
	srv, root := folderServer(t)
	c := signIn(t, srv, "admin-1", config.WebRoleAdmin)
	b64 := func(s string) string { return base64.StdEncoding.EncodeToString([]byte(s)) }
	up := func(path, text string, overwrite bool) webReply {
		return c.post("/projects/shop/folder/upload", map[string]any{"path": path, "content": b64(text), "overwrite": overwrite})
	}
	up("spec/cart.md", "PRIVATE-ONE", false).want(200)
	up("spec/cart.md", "PRIVATE-TWO", false).want(400, "already here")
	up("spec/cart.md", "PRIVATE-TWO", true).want(200)
	c.get("/projects/shop/folder").want(200, "spec/cart.md").wantNot("secret.txt", root)
	c.get("/projects/shop/folder/file?path=spec/cart.md").want(200, "PRIVATE-TWO")

	var h struct {
		Changes []struct {
			ID, Kind, ActorID string
			Files             []projfiles.File
		}
	}
	c.get("/projects/shop/folder/history?path=spec/cart.md").want(200).json(&h)
	if len(h.Changes) != 2 || h.Changes[0].Kind != projfiles.KindPerson || h.Changes[0].ActorID != "admin-1" {
		t.Fatalf("history=%+v", h)
	}
	first, second := h.Changes[1].ID, h.Changes[0].ID
	c.get("/projects/shop/folder/diff?path=spec/cart.md&id="+second).want(200, "-PRIVATE-ONE", "+PRIVATE-TWO")
	c.get("/projects/shop/folder/file?path=spec/cart.md&id="+first).want(200, "PRIVATE-ONE")

	c.post("/projects/shop/folder/delete", map[string]any{"path": "spec/cart.md"}).want(200)
	c.get("/projects/shop/folder/file?path=spec/cart.md").want(404)
	c.post("/projects/shop/folder/restore", map[string]any{"path": "spec/cart.md", "id": first}).want(200)
	if raw, _ := os.ReadFile(filepath.Join(root, "spec", "cart.md")); string(raw) != "PRIVATE-ONE" {
		t.Fatalf("restored %q", raw)
	}

	for _, action := range []string{audit.ActionProjectFileWrite, audit.ActionProjectFileDelete, audit.ActionProjectFileRestore} {
		if ev := lastAuditRow(t, srv, action, true); ev.Actor != "admin-1" || ev.Detail["file"] != "spec/cart.md" {
			raw, _ := json.Marshal(ev)
			t.Errorf("%s: %s", action, raw)
		}
	}

	// Nothing here reaches into a repository or out of the folder.
	for _, p := range []string{"api/secret.txt", "../shop/spec/cart.md", "/etc/hosts", "api/.git/config", ""} {
		c.get("/projects/shop/folder/file?path=" + p).want(400).wantNot("IN-REPO")
		up(p, "x", true).want(400)
		c.post("/projects/shop/folder/delete", map[string]any{"path": p}).want(400)
	}
	assertAuditDetailOmits(t, srv, "PRIVATE")
	assertAuditDetailOmits(t, srv, b64("PRIVATE-ONE"))
}

// Members see project files, as their sessions do. Only admins change them, and
// a project nobody gave them stays hidden.
func TestProjectFolderAccess(t *testing.T) {
	srv, root := folderServer(t)
	if err := os.WriteFile(filepath.Join(root, "a.md"), []byte("hello"), 0o644); err != nil {
		t.Fatal(err)
	}
	m := signIn(t, srv, "member-1", config.WebRoleMember)
	m.get("/projects/shop/folder").want(404)
	m.get("/projects/shop/folder/file?path=a.md").want(404)
	if err := srv.cfg.AddProjectAllowedUser("shop", "member-1"); err != nil {
		t.Fatal(err)
	}
	m.get("/projects/shop/folder").want(200, "a.md", `"canWrite":false`)
	m.get("/projects/shop/folder/file?path=a.md").want(200, "hello")
	for action, name := range map[string]string{"upload": audit.ActionProjectFileWrite, "delete": audit.ActionProjectFileDelete, "restore": audit.ActionProjectFileRestore} {
		m.post("/projects/shop/folder/"+action, map[string]any{"path": "a.md"}).want(403)
		lastAuditRow(t, srv, name, false)
	}
	// A project whose folder is not grokwork's has none.
	signIn(t, srv, "admin-1", config.WebRoleAdmin).get("/projects/proj/folder").want(404)
}
