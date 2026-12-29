package web

import (
	"net/http"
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
