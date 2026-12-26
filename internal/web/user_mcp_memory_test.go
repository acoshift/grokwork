package web

import (
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/acoshift/grokwork/internal/audit"
	"github.com/acoshift/grokwork/internal/config"
	"github.com/acoshift/grokwork/internal/projmemory"
	"github.com/acoshift/grokwork/internal/usermcp"
)

const memoryAPI = "/projects/proj/memory"

func TestMemoryAPI(t *testing.T) {
	f := projectAgentFixture(t)
	c := webAPIAs(t, f.srv, "member-1", config.WebRoleMember)
	rev := func(raw string) int64 {
		t.Helper()
		var v struct{ Revision int64 }
		if err := json.Unmarshal([]byte(raw), &v); err != nil || v.Revision == 0 {
			t.Fatalf("no revision in %s", raw)
		}
		return v.Revision
	}
	post := func(path string, body map[string]any, want int) string {
		t.Helper()
		got := c.post(t, memoryAPI+path, body)
		if got.code != want {
			t.Fatalf("POST %s: %d %s", path, got.code, got.raw)
		}
		return string(got.raw)
	}
	before := f.srv.computeLiveRevs().Memory
	one := rev(post("/tests", map[string]any{"description": "how to test", "body": "PRIVATE-BODY"}, http.StatusOK))
	if f.srv.computeLiveRevs().Memory == before {
		t.Error("open pages do not learn of a change")
	}
	two := rev(post("/tests", map[string]any{"description": "how to test", "body": "PRIVATE-TWO", "revision": one}, http.StatusOK))
	if raw := post("/tests", map[string]any{"description": "d", "body": "b", "revision": one}, http.StatusConflict); !strings.Contains(raw, `"conflict"`) {
		t.Errorf("conflict: %s", raw)
	}
	post("/none", map[string]any{"description": "d", "body": "b", "revision": 5}, http.StatusNotFound)
	if got := c.get(t, memoryAPI); got.code != http.StatusOK || !strings.Contains(string(got.raw), `"how to test"`) || strings.Contains(string(got.raw), "PRIVATE") {
		t.Errorf("list: %d %s", got.code, got.raw)
	}
	if got := c.get(t, memoryAPI+"/tests"); !strings.Contains(string(got.raw), "PRIVATE-TWO") {
		t.Errorf("read: %s", got.raw)
	}
	gone := rev(post("/tests/delete", map[string]any{"revision": two}, http.StatusOK))
	if got := c.get(t, memoryAPI+"?trash=1"); !strings.Contains(string(got.raw), `"deletedBy"`) {
		t.Errorf("trash: %s", got.raw)
	}
	post("/tests/restore", map[string]any{"revision": gone}, http.StatusOK)
	for _, action := range []string{audit.ActionMemoryWrite, audit.ActionMemoryDelete, audit.ActionMemoryRestore} {
		rows := auditRows(t, f.srv, action)
		raw, _ := json.Marshal(rows)
		if len(rows) == 0 || rows[0].Actor != "member-1" || rows[0].Detail["name"] != "tests" || strings.Contains(string(raw), "PRIVATE") {
			t.Errorf("%s: %s", action, raw)
		}
	}
}

// A note steers runs that ship, so changing one takes that capability.
func TestMemoryChangesNeedShip(t *testing.T) {
	f := projectAgentFixture(t)
	setCapability(t, f.srv.cfg, "proj", "member-1", "investigator")
	n, err := f.srv.bot.Memory().Write("proj", "tests", "d", "b", 0, projmemory.By{ActorID: "allow-user"})
	if err != nil {
		t.Fatal(err)
	}
	c := webAPIAs(t, f.srv, "member-1", config.WebRoleMember)
	if got := c.get(t, memoryAPI+"/tests"); got.code != http.StatusOK {
		t.Errorf("a member cannot read: %d", got.code)
	}
	for path, action := range map[string]string{"/tests": audit.ActionMemoryWrite, "/tests/delete": audit.ActionMemoryDelete, "/tests/restore": audit.ActionMemoryRestore} {
		if got := c.post(t, memoryAPI+path, map[string]any{"description": "d", "body": "b", "revision": n.Revision}); got.code != http.StatusForbidden {
			t.Errorf("%s: %d", path, got.code)
		}
		lastAuditRow(t, f.srv, action, false)
	}
}

func TestMemorySwitchHidesNotesFromAgentsOnly(t *testing.T) {
	f := projectAgentFixture(t)
	if _, err := f.srv.bot.Memory().Write("proj", "tests", "d", "b", 0, projmemory.By{}); err != nil {
		t.Fatal(err)
	}
	cred := chatCred("member-1")
	if !slices.Contains(toolNames(t, f.srv, cred), usermcp.ToolMemoryWrite) {
		t.Error("the project agent is not offered notes")
	}
	if _, err := f.srv.ProjectAgentCall(t.Context(), cred, usermcp.ToolMemoryRead, map[string]any{"name": "tests"}); err != nil {
		t.Error(err)
	}
	if err := f.srv.cfg.SetProjectMemory("proj", false); err != nil {
		t.Fatal(err)
	}
	if slices.Contains(toolNames(t, f.srv, cred), usermcp.ToolMemoryRead) {
		t.Error("still offered while off")
	}
	for _, name := range []string{usermcp.ToolMemoryList, usermcp.ToolMemoryRead, usermcp.ToolMemoryWrite, usermcp.ToolMemoryDelete} {
		args := map[string]any{"name": "tests", "description": "d", "body": "b"}
		if _, err := f.srv.ProjectAgentCall(t.Context(), cred, name, args); err == nil {
			t.Errorf("project agent: %s worked while off", name)
		}
		args["project"] = "proj"
		if _, err := f.srv.callUserMCPTool(t.Context(), userMCPPrincipal{ActorID: "member-1", Role: config.WebRoleMember}, name, args); err == nil {
			t.Errorf("user MCP: %s worked while off", name)
		}
	}
	got := webAPIAs(t, f.srv, "member-1", config.WebRoleMember).get(t, memoryAPI)
	if got.code != http.StatusOK || !strings.Contains(string(got.raw), `"enabled":false`) || !strings.Contains(string(got.raw), `"tests"`) {
		t.Errorf("page while off: %d %s", got.code, got.raw)
	}
}

func TestRemovedProjectLeavesNoNotesBehind(t *testing.T) {
	f := projectAgentFixture(t)
	path := f.srv.cfg.Projects["proj"].Path
	if _, err := f.srv.bot.Memory().Write("proj", "tests", "d", "b", 0, projmemory.By{}); err != nil {
		t.Fatal(err)
	}
	if got := webAPIAs(t, f.srv, "admin-1", config.WebRoleAdmin).post(t, "/config/project-remove", map[string]any{"project": "proj"}); got.code != http.StatusOK {
		t.Fatalf("%d %s", got.code, got.raw)
	}
	if err := f.srv.cfg.AddProject("proj", path, ""); err != nil {
		t.Fatal(err)
	}
	if notes, err := f.srv.bot.Memory().List("proj"); err != nil || len(notes) != 0 {
		t.Fatalf("%v %v", notes, err)
	}
}
