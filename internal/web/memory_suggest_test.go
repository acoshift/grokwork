package web

import (
	"net/http"
	"testing"

	"github.com/acoshift/grokwork/internal/audit"
	"github.com/acoshift/grokwork/internal/config"
	"github.com/acoshift/grokwork/internal/projmemory"
	"github.com/acoshift/grokwork/internal/sessionstore"
)

func TestSuggestedNotesAPI(t *testing.T) {
	srv, cfg, _ := authOnServer(t)
	cfg.WebAuth.Features.StartSessions = true
	mem := srv.bot.Memory()
	if err := srv.sessions.Set("w_1", sessionstore.Entry{Project: "proj", Goal: "THE-GOAL"}); err != nil {
		t.Fatal(err)
	}
	if err := srv.sessions.Set("w_moved", sessionstore.Entry{Project: "elsewhere", Goal: "HIDDEN-GOAL"}); err != nil {
		t.Fatal(err)
	}
	if _, err := mem.Suggest("proj", []projmemory.Suggestion{
		{Name: "one", Description: "First", Body: "b", Sessions: []string{"w_1", "w_moved"}}, {Name: "two", Description: "Second", Body: "b"},
	}, nil); err != nil {
		t.Fatal(err)
	}
	got, _ := mem.Suggested("proj")
	base := "/projects/proj/memory-suggestions"
	one, two := base+"/"+got.Waiting[0].ID, base+"/"+got.Waiting[1].ID
	c := signIn(t, srv, "member-1", config.WebRoleMember)
	c.get(base).want(http.StatusOK, "First", "THE-GOAL", `"running":false`).wantNot("HIDDEN-GOAL")
	c.get("/projects/proj/memory").want(http.StatusOK).wantNot("First")

	// Someone who may not ship cannot decide what agents that ship believe.
	if err := cfg.SetProjectCapabilityByUser("proj", "member-1", "investigator"); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{base, one + "/keep", one + "/reject"} {
		c.post(path, map[string]any{"name": "one", "description": "d", "body": "b"}).want(http.StatusForbidden)
	}
	if err := cfg.SetProjectCapabilityByUser("proj", "member-1", "builder"); err != nil {
		t.Fatal(err)
	}
	c.post(one+"/keep", map[string]any{"name": "one", "description": "Edited", "body": "b"}).want(http.StatusOK)
	if ev := lastAuditRow(t, srv, audit.ActionMemoryWrite, true); ev.Detail["suggested"] != true {
		t.Fatalf("audit=%+v", ev)
	}
	c.post(one+"/keep", map[string]any{"name": "one-more", "description": "d", "body": "b"}).want(http.StatusNotFound)
	c.post(two+"/reject", map[string]any{}).want(http.StatusOK)
	c.get("/projects/proj/memory").want(http.StatusOK, "Edited").wantNot("Second")
	if err := cfg.SetProjectMemory("proj", false); err != nil {
		t.Fatal(err)
	}
	c.post(base, map[string]any{}).want(http.StatusBadRequest, "turned off")
}
