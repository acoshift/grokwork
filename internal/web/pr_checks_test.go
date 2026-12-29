package web

import (
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/acoshift/grokwork/internal/checks"
	"github.com/acoshift/grokwork/internal/config"
)

func TestChecksAPI(t *testing.T) {
	srv := twoProjectAuthServer(t)
	srv.cfg.WebAuth.Features.StartSessions = true
	e := srv.bot.PRChecks()
	record := func(project string, status checks.Status, note string) string {
		if err := e.Record(checks.Run{PR: checks.PR{Project: project, Owner: "acme", Repo: project, Number: 1}, SHA: "abc", Title: "TITLE-" + project, Status: status, Note: note}); err != nil {
			t.Fatal(err)
		}
		return e.Store().List(func(r checks.Run) bool { return r.Project == project })[0].ID
	}
	hidden := record("secret", checks.Failed, "SECRET-NOTE")
	record("public", checks.Skipped, "no file")
	before := srv.computeLiveRevs().Checks
	id := record("public", checks.Failed, "a typo")
	if srv.computeLiveRevs().Checks == before {
		t.Error("open pages do not hear of a new result")
	}
	c := signIn(t, srv, "member-1", config.WebRoleMember)
	// A commit without checks is no result, so it is not in the list.
	c.get("/projects/public/checks").want(http.StatusOK, "a typo", `"total":1`, `"enabled":false`).wantNot("SECRET-NOTE", "no file")
	c.get("/projects/public/checks/"+id).want(http.StatusOK, "TITLE-public")
	c.get("/projects/public/checks/" + hidden).want(http.StatusNotFound).wantNot("SECRET-NOTE")
	c.get("/projects/public/checks/" + hidden + "/log?check=a").want(http.StatusNotFound)
	c.get("/projects/public/checks/" + id + "/log?check=../../x").want(http.StatusNotFound)
	c.post("/projects/public/checks/"+hidden+"/stop", nil).want(http.StatusNotFound)
	c.post("/projects/public/checks/"+id+"/stop", nil).want(http.StatusBadRequest, "ended already")
}

func TestChecksSettingsAPI(t *testing.T) {
	srv, cfg, _ := authOnServer(t)
	c := signIn(t, srv, "admin-1", config.WebRoleAdmin)
	c.post("/config/project-checks", map[string]any{"name": "proj", "enabled": true}).want(http.StatusOK)
	c.post("/config/checks", map[string]any{"paused": true}).want(http.StatusOK)
	c.post("/config/checks", map[string]any{"cpus": 0}).want(http.StatusBadRequest)
	if s := cfg.ChecksSettings(); !s.Paused || !cfg.ProjectChecks("proj") {
		t.Fatalf("settings=%+v", s)
	}
	c.get("/config?project=proj").want(http.StatusOK, `"checksEnabled":true`, `"paused":true`)
	c.get("/projects/proj/checks").want(http.StatusOK, "paused in Settings")
}

func TestChecksFileAPI(t *testing.T) {
	srv, cfg, _ := authOnServer(t)
	cfg.WebAuth.Features.StartSessions = true
	dir, _ := cfg.ProjectPath("proj")
	git := func(args ...string) {
		t.Helper()
		if out, err := exec.Command("git", append([]string{"-C", dir, "-c", "user.name=t", "-c", "user.email=t@example.com"}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	write := func(text string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Join(dir, ".grokwork"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, checks.Path), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
		git("add", "-A")
		git("commit", "-qm", "checks")
	}
	git("init", "-q", "-b", "main")
	git("commit", "-q", "--allow-empty", "-m", "first")
	c := signIn(t, srv, "admin-1", config.WebRoleAdmin)
	at := "/projects/proj/checks-file"
	c.get(at).want(http.StatusOK, `"found":false`)
	write("version: 1\nchecks:\n  api: {paths: [api/**], run: go vet ./...}\n")
	c.get(at).want(http.StatusOK, `"found":true`, "go vet ./...", "api/**").wantNot(dir)
	write("version: 1\ncheks: {}\n")
	c.get(at).want(http.StatusOK, `"found":true`, "cheks").wantNot(dir)
	c.post(at, map[string]any{"repo": "../other"}).want(http.StatusBadRequest, "no such repository")
}
