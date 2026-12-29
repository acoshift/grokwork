package web

import (
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/acoshift/grokwork/internal/audit"
	"github.com/acoshift/grokwork/internal/bot"
	"github.com/acoshift/grokwork/internal/config"
)

func TestWebAPISchedules(t *testing.T) {
	srv, b := addressEnabledServer(t)
	t.Cleanup(func() { bot.WaitIdleForTest(b, 5*time.Second) })
	const base = "/projects/proj/schedules"
	body := func(kv ...any) map[string]any {
		out := map[string]any{
			"name": "Weekly deps", "prompt": "PRIVATE-TASK-TEXT", "every": "week", "days": []int{1}, "time": "09:00", "timezone": "Asia/Bangkok",
		}
		for i := 0; i < len(kv); i += 2 {
			out[kv[i].(string)] = kv[i+1]
		}
		return out
	}
	c := webAPIAs(t, srv, "member-1", config.WebRoleMember)
	for want, bad := range map[string]map[string]any{
		"time zone":         body("timezone", "Mars/Base"),
		"day of the week":   body("days", []int{}),
		"0 to 6":            body("days", []any{"monday"}),
		"must be a number":  body("limitUsd", "20"),
		"0 or more":         body("limitUsd", -1),
		"unknown mode":      body("mode", "dance"),
		"not a known model": body("model", "gpt-9"),
		"name":              body("name", ""),
	} {
		c.post(t, base, bad).refused(t, http.StatusBadRequest, want)
	}
	created := c.post(t, base, body("limitUsd", 20.5)).want(t, http.StatusOK)
	id := created.str("id")
	ev := wantAuditRow(t, c, audit.ActionScheduleSave, true)
	if ev.Detail["scheduleId"] != id || strings.Contains(auditBlob(t, srv, ""), "PRIVATE-TASK-TEXT") {
		t.Fatalf("detail=%v", ev.Detail)
	}
	list := c.get(t, base).want(t, http.StatusOK)
	rows := list.rows("schedules")
	if len(rows) != 1 || rows[0]["when"] != "every Monday at 09:00" || rows[0]["limitUsd"] != 20.5 || rows[0]["canManage"] != true || rows[0]["ownerId"] != "member-1" || list.body["canCreate"] != true {
		t.Fatalf("list=%s", list.raw)
	}

	// Another member sees it, and may not touch it.
	if err := srv.cfg.AddProjectAllowedUser("proj", "member-2"); err != nil {
		t.Fatal(err)
	}
	srv.cfg.WebAuth.MemberDiscordIDs = append(srv.cfg.WebAuth.MemberDiscordIDs, "member-2")
	other := webAPIAs(t, srv, "member-2", config.WebRoleMember)
	if rows := other.get(t, base).want(t, http.StatusOK).rows("schedules"); len(rows) != 1 || rows[0]["canManage"] != false {
		t.Fatalf("rows=%v", rows)
	}
	for _, path := range []string{"", "/pause", "/resume", "/run", "/delete"} {
		if got := other.post(t, base+"/"+id+path, body()); got.code != http.StatusForbidden {
			t.Errorf("%q: another member got %d: %s", path, got.code, got.raw)
		}
	}
	if got := c.post(t, base+"/sch_none/pause", map[string]any{}); got.code != http.StatusNotFound {
		t.Errorf("a missing one answers %d", got.code)
	}

	// An admin may, and then the runs have the admin's access.
	admin := webAPIAs(t, srv, "admin-1", config.WebRoleAdmin)
	admin.post(t, base+"/"+id, body("name", "Renamed")).want(t, http.StatusOK)
	if row := c.get(t, base).rows("schedules")[0]; row["ownerId"] != "admin-1" || row["name"] != "Renamed" || row["canManage"] != false || row["limitUsd"] != 0.0 {
		t.Fatalf("row=%v", row)
	}

	if row := admin.post(t, base+"/"+id+"/pause", map[string]any{}).want(t, http.StatusOK).body["schedule"].(map[string]any); row["paused"] != true || row["nextAt"] != nil {
		t.Fatalf("row=%v", row)
	}
	if row := admin.post(t, base+"/"+id+"/resume", map[string]any{}).want(t, http.StatusOK).body["schedule"].(map[string]any); row["paused"] != false || row["nextAt"] == nil {
		t.Fatalf("row=%v", row)
	}
	session := admin.post(t, base+"/"+id+"/run", map[string]any{}).want(t, http.StatusOK).str("sessionId")
	wantAuditRow(t, admin, audit.ActionScheduleRun, true)
	e := mustEntry(t, srv, session)
	if e.OwnerID != "admin-1" || e.Goal != "Renamed" {
		t.Fatalf("session=%+v", e)
	}
	shown := c.get(t, "/sessions/"+session).want(t, http.StatusOK)
	if s, _ := shown.body["schedule"].(map[string]any); s["id"] != id {
		t.Fatalf("the session does not name its schedule: %v", shown.body["schedule"])
	}
	runs := c.get(t, base).rows("schedules")[0]["runs"].([]any)
	if len(runs) != 1 || runs[0].(map[string]any)["sessionId"] != session {
		t.Fatalf("runs=%v", runs)
	}
	admin.post(t, base+"/"+id+"/delete", map[string]any{}).want(t, http.StatusOK)
	if len(c.get(t, base).rows("schedules")) != 0 {
		t.Fatal("not deleted")
	}

	// Without the capability to ship there is no schedule, in any mode.
	if err := srv.cfg.SetProjectCapabilityByUser("proj", "member-1", "investigator"); err != nil {
		t.Fatal(err)
	}
	c.post(t, base, body("mode", "investigate")).refused(t, http.StatusBadRequest, "does not include scheduling")
	wantAuditRow(t, c, audit.ActionScheduleSave, false)
}
