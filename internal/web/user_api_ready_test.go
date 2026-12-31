package web

import (
	"testing"

	"github.com/acoshift/grokwork/internal/audit"
	"github.com/acoshift/grokwork/internal/config"
)

func TestReadyNoticesSwitch(t *testing.T) {
	f := newAuthFixture(t, nil)
	pc := f.cfg.Projects["proj"]
	pc.AllowedUserIDs = append(pc.AllowedUserIDs, "member-1", "viewer-1")
	f.cfg.Projects["proj"] = pc
	f.cfg.Projects["hidden"] = config.ProjectConfig{Path: t.TempDir()}
	member, viewer := signIn(t, f.srv, "member-1", config.WebRoleMember), signIn(t, f.srv, "viewer-1", config.WebRoleViewer)

	const path = "/projects/proj/ready-notices"
	member.get(path).want(200, `"available":true`, `"all":false`)
	// Naming somebody else changes nothing for them.
	member.post(path, map[string]any{"all": true, "actorId": "viewer-1", "actor": "viewer-1"}).want(200, `"all":true`)
	viewer.get(path).want(200, `"all":false`)
	if ev := lastAuditRow(t, f.srv, audit.ActionReadyNoticeSet, true); ev.Actor != "member-1" || ev.Detail["project"] != "proj" || ev.Detail["all"] != true {
		t.Fatalf("audit=%+v", ev)
	}
	viewer.post(path, map[string]any{"all": true}).want(200, `"all":true`)
	viewer.post(path, map[string]any{"all": false}).want(200, `"all":false`)
	member.get(path).want(200, `"all":true`)

	member.post(path, map[string]any{"all": "yes"}).want(400)
	member.get("/projects/hidden/ready-notices").want(404)
	member.post("/projects/hidden/ready-notices", map[string]any{"all": true}).want(404)
	lastAuditRow(t, f.srv, audit.ActionReadyNoticeSet, false)
	if f.srv.bot.ReadyNoticesOn("member-1", "hidden") || !f.srv.bot.ReadyNoticesOn("member-1", "proj") {
		t.Fatal("a refused call changed a switch")
	}
}

func TestReadyNoticesNeedAccounts(t *testing.T) {
	srv, cfg, _ := testServer(t)
	path := "/projects/" + cfg.ProjectNames()[0] + "/ready-notices"
	c := signInOpen(t, srv)
	c.get(path).want(200, `"available":false`, `"all":false`)
	c.post(path, map[string]any{"all": true}).want(400)
}

func TestLinkMovesReadyNotices(t *testing.T) {
	f := newAuthFixture(t, withProviders(true, false))
	linkFixture(t, f, nil)
	sid, _ := f.login(t, "member-1", config.WebRoleMember)
	if err := f.srv.bot.SetReadyNotices("google:sub-1", "proj", true); err != nil {
		t.Fatal(err)
	}
	if msg := redirectErr(t, linkVia(t, f, config.ActorKindGoogle, "g-admin", sid)); msg != "" {
		t.Fatal(msg)
	}
	if !f.srv.bot.ReadyNoticesOn("member-1", "proj") || f.srv.bot.ReadyNoticesOn("google:sub-1", "proj") {
		t.Fatal("the switch did not move to the account")
	}
}
