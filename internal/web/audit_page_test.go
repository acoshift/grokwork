package web

import (
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/acoshift/grokwork/internal/audit"
	"github.com/acoshift/grokwork/internal/config"
	"github.com/acoshift/grokwork/internal/identity"
	"github.com/acoshift/grokwork/internal/logintoken"
	"github.com/acoshift/grokwork/internal/sessionstore"
	"github.com/acoshift/grokwork/internal/usermcp"
)

var auditDay = time.Date(2026, 7, 20, 12, 0, 0, 0, time.UTC)

// auditFixture has rows of its own on past days. Requests of the test add rows on
// today, so the tests read up to a time before that.
func auditFixture(t *testing.T) *authFixture {
	t.Helper()
	f := newAuthFixture(t, nil)
	if err := f.srv.sessions.Set("w_1", sessionstore.Entry{Project: "proj", OwnerID: "77", OwnerName: "Poon"}); err != nil {
		t.Fatal(err)
	}
	for i, ev := range []audit.Event{
		{Action: audit.ActionPRMerge, Actor: "77", OK: true, Detail: map[string]any{"project": "proj", "owner": "acme", "repo": "web", "number": 12}},
		{Action: audit.ActionSessionReset, Actor: "77", Error: "forbidden: not thread owner", Detail: map[string]any{"threadId": "w_1"}},
		{Action: "config.set_project_ship", Actor: "google:9", Role: "admin", OK: true, Detail: map[string]any{"name": "other"}},
		{Action: "future.thing", Actor: "unknown-1", Error: "it broke"},
		{Action: audit.ActionSessionStart, Actor: "78", OK: true, Detail: map[string]any{"project": "other", "kind": "address_ci"}},
	} {
		ev.Time = auditDay.AddDate(0, 0, i)
		if err := f.srv.audit.Append(ev); err != nil {
			t.Fatal(err)
		}
	}
	return f
}

const auditBefore = "before=2026-08-01T00:00:00Z"

// auditActions keeps the order of the page, which jsonStrings does not.
func auditActions(r webAPIReply) string {
	var out []string
	for _, row := range r.rows("rows") {
		out = append(out, row["action"].(string))
	}
	return strings.Join(out, " ")
}

func TestAuditPageIsForAdmins(t *testing.T) {
	f := auditFixture(t)
	enableUserAPI(t, f.cfg)
	row := webAPIAs(t, f.srv, "admin-1", config.WebRoleAdmin).get(t, "/audit?"+auditBefore).want(t, http.StatusOK).rows("rows")[0]["id"].(string)
	token := func(owner string, readOnly bool) string {
		wire, _, err := f.srv.loginTokens.Mint(logintoken.MintOpts{OwnerID: owner, ReadOnly: readOnly})
		if err != nil {
			t.Fatal(err)
		}
		return wire
	}
	for _, path := range []string{"/audit", "/audit/" + row} {
		webAPIAs(t, f.srv, "admin-1", config.WebRoleAdmin).get(t, path).want(t, http.StatusOK)
		for actor, role := range map[string]config.WebRole{"member-1": config.WebRoleMember, "viewer-1": config.WebRoleViewer} {
			if r := webAPIAs(t, f.srv, actor, role).get(t, path).want(t, http.StatusForbidden); strings.Contains(r.raw, "rows") {
				t.Errorf("%s got %s", actor, r.raw)
			}
			if ev := lastAuditRow(t, f.srv, audit.ActionAccessDeny, false); ev.Actor != actor || ev.Detail["page"] != "audit" {
				t.Errorf("refusal of %s: %+v", actor, ev)
			}
		}
		if w := webAPIReq(t, f.srv, http.MethodGet, path, "", "", ""); w.Code != http.StatusUnauthorized {
			t.Errorf("signed out: %d", w.Code)
		}
		for _, tt := range []struct {
			name, bearer string
			want         int
		}{
			{"admin", token("admin-1", false), http.StatusOK},
			{"member", token("member-1", false), http.StatusForbidden},
			{"admin, read-only", token("admin-1", true), http.StatusForbidden},
			{"none", "", http.StatusUnauthorized},
		} {
			if w := userAPIReq(t, f.srv, http.MethodGet, "/api/user/v1"+path, tt.bearer, "", ""); w.Code != tt.want {
				t.Errorf("%s token on %s: %d, want %d", tt.name, path, w.Code, tt.want)
			}
		}
		for _, method := range []string{http.MethodPost, http.MethodPut, http.MethodDelete} {
			sid, csrf := webAPISession(t, f.srv, "admin-1", config.WebRoleAdmin)
			if w := webAPIReq(t, f.srv, method, path, sid, csrf, "{}"); w.Code < 400 {
				t.Errorf("%s %s = %d", method, path, w.Code)
			}
		}
	}
}

// Without web auth everyone is an admin here, as on the settings pages.
func TestAuditPageWithAuthOff(t *testing.T) {
	srv, _ := addressEnabledServer(t)
	srv.cfg.WebAuth = nil
	webAPIOpen(srv).get(t, "/config").want(t, http.StatusOK)
	webAPIOpen(srv).get(t, "/audit").want(t, http.StatusOK)
}

// Agents must not read what everyone does. A tool for it would be a deliberate act.
func TestNoToolReadsTheAuditLog(t *testing.T) {
	for _, def := range usermcp.ToolDefs() {
		if strings.Contains(def.Name, "audit") {
			t.Errorf("tool %s", def.Name)
		}
	}
	for name := range projectAgentTools {
		if strings.Contains(name, "audit") {
			t.Errorf("project agent tool %s", name)
		}
	}
}

func TestAuditPageFilters(t *testing.T) {
	f := auditFixture(t)
	links, err := identity.New(f.cfg.DataDir)
	if err != nil {
		t.Fatal(err)
	}
	f.srv.identity = links
	if err := links.Link("google:9", "77", ""); err != nil {
		t.Fatal(err)
	}
	c := webAPIAs(t, f.srv, "admin-1", config.WebRoleAdmin)
	for _, tt := range []struct{ query, want string }{
		{"", "session.start future.thing config.set_project_ship session.reset pr.merge"},
		// The person also signed in with Google, before the two were linked.
		{"person=77", "config.set_project_ship session.reset pr.merge"},
		{"person=discord:77", "config.set_project_ship session.reset pr.merge"},
		{"person=google:9", "config.set_project_ship session.reset pr.merge"},
		{"person=nobody", ""},
		// One row names only its session, and settings call the project name.
		{"project=proj", "session.reset pr.merge"},
		{"project=other", "session.start config.set_project_ship"},
		{"kind=prs", "pr.merge"},
		{"kind=other", "future.thing"},
		{"problems=1", "future.thing session.reset"},
		{"problems=1&project=proj&person=77&kind=sessions", "session.reset"},
		{"since=2026-07-22T00:00:00Z", "session.start future.thing config.set_project_ship"},
		// The same moment, written in Bangkok time.
		{"since=" + url.QueryEscape("2026-07-22T07:00:00+07:00"), "session.start future.thing config.set_project_ship"},
	} {
		r := c.get(t, "/audit?"+auditBefore+"&"+tt.query).want(t, http.StatusOK)
		if got := auditActions(r); got != tt.want {
			t.Errorf("%q: %q, want %q", tt.query, got, tt.want)
		}
		if r.body["limited"] != false || r.str("next") != "" {
			t.Errorf("%q: limited=%v next=%q", tt.query, r.body["limited"], r.str("next"))
		}
	}
	for _, query := range []string{
		"since=2026-07-22", "since=../../config.json", "before=2026-02-30T00:00:00Z", "since=yesterday", "kind=nope", "limit=0", "limit=x",
		"cursor=x", "cursor=../../config.0", "cursor=2026-07-20.-1", "cursor=2026-02-30.0",
	} {
		c.get(t, "/audit?"+query).refused(t, http.StatusBadRequest, "")
	}
	for _, id := range []string{"x", "2026-07-20.7", "2020-01-01.0", "..%2F..%2Fconfig.0", "2026-07-20.0%2F..%2Fx"} {
		c.get(t, "/audit/"+id).want(t, http.StatusNotFound)
	}
}

func TestAuditPageRow(t *testing.T) {
	f := auditFixture(t)
	c := webAPIAs(t, f.srv, "admin-1", config.WebRoleAdmin)
	list := c.get(t, "/audit?"+auditBefore)
	rows := list.rows("rows")
	merge, reset, unknown := rows[4], rows[3], rows[1]
	for key, want := range map[string]any{"label": "Merge a pull request", "about": "acme/web#12", "actor": "77", "actorName": "Poon", "project": "proj", "outcome": "ok"} {
		if merge[key] != want {
			t.Errorf("merge %s = %v, want %v", key, merge[key], want)
		}
	}
	if reset["outcome"] != "refused" || reset["project"] != "proj" {
		t.Errorf("reset: %v", reset)
	}
	if unknown["label"] != "future.thing" || unknown["actorName"] != "" || unknown["outcome"] != "failed" {
		t.Errorf("unknown: %v", unknown)
	}
	if people := list.rows("people"); !slices.ContainsFunc(people, func(p map[string]any) bool { return p["id"] == "discord:77" && p["name"] == "Poon" }) {
		t.Errorf("people: %v", people)
	}
	one := c.get(t, "/audit/"+reset["id"].(string)).want(t, http.StatusOK)
	if one.str("error") != "forbidden: not thread owner" || one.str("sessionId") != "w_1" {
		t.Errorf("row: %s", one.raw)
	}
	one = c.get(t, "/audit/"+merge["id"].(string)).want(t, http.StatusOK)
	if got := strings.Join(jsonStrings(one.rows("details"), "name"), " "); got != "number owner project repo" {
		t.Errorf("details: %s", got)
	}
}

// Old rows can hold what the rules forbid now. Paths go, and a long text is cut.
func TestAuditPageCleansOldRows(t *testing.T) {
	f := auditFixture(t)
	dir := f.cfg.Projects["proj"].Path
	raw := `{"time":"2026-07-26T12:00:00Z","action":"git.fetch","actor":"77","ok":false,"error":"fatal: ` + dir + `/x",` +
		`"detail":{"project":"proj","text":"<img src=x onerror=alert(1)> [a](javascript:b)","deep":{"dir":"/Users/someone/y"},"big":"` + strings.Repeat("b", 9000) + `"}}` + "\n" +
		`{"time":"2026-07-26T12:01`
	if err := os.WriteFile(filepath.Join(f.srv.audit.Dir(), "2026-07-26.jsonl"), []byte(raw), 0o600); err != nil {
		t.Fatal(err)
	}
	c := webAPIAs(t, f.srv, "admin-1", config.WebRoleAdmin)
	list := c.get(t, "/audit?"+auditBefore+"&limit=1").want(t, http.StatusOK)
	if list.body["unreadable"] != 1.0 {
		t.Errorf("unreadable = %v", list.body["unreadable"])
	}
	one := c.get(t, "/audit/"+list.rows("rows")[0]["id"].(string)).want(t, http.StatusOK)
	for _, reply := range []webAPIReply{list, one} {
		if strings.Contains(reply.raw, dir) || strings.Contains(reply.raw, "someone") {
			t.Errorf("a path is in %s", reply.raw)
		}
	}
	details := map[string]string{}
	for _, d := range one.rows("details") {
		details[d["name"].(string)] = d["value"].(string)
	}
	// It stays text. The app shows it as text.
	if details["text"] != "<img src=x onerror=alert(1)> [a](javascript:b)" || details["deep"] != `{"dir":"[path]"}` {
		t.Errorf("details: %v", details)
	}
	if n := len(details["big"]); n < auditDetailRunes || n > auditDetailRunes+100 {
		t.Errorf("a long value has %d bytes", n)
	}
}

func TestAuditPageSaysWhenTheSearchStopped(t *testing.T) {
	f := auditFixture(t)
	line := `{"time":"2026-07-26T12:00:00Z","action":"git.fetch","actor":"1","ok":true,"detail":{"x":"` + strings.Repeat("x", 4000) + `"}}` + "\n"
	big := strings.Repeat(line, audit.DefaultScan/len(line)+100)
	if err := os.WriteFile(filepath.Join(f.srv.audit.Dir(), "2026-07-26.jsonl"), []byte(big), 0o600); err != nil {
		t.Fatal(err)
	}
	c := webAPIAs(t, f.srv, "admin-1", config.WebRoleAdmin)
	r := c.get(t, "/audit?"+auditBefore+"&kind=prs").want(t, http.StatusOK)
	if r.body["limited"] != true || len(r.rows("rows")) != 0 || r.str("next") == "" || r.str("reached") != "2026-07-26T12:00:00Z" {
		t.Fatalf("limited=%v next=%q reached=%q", r.body["limited"], r.str("next"), r.str("reached"))
	}
	r = c.get(t, "/audit?"+auditBefore+"&kind=prs&cursor="+r.str("next")).want(t, http.StatusOK)
	if r.body["limited"] != false || auditActions(r) != "pr.merge" {
		t.Errorf("limited=%v rows=%q", r.body["limited"], auditActions(r))
	}
}

func TestReadingTheAuditLogAddsNoRow(t *testing.T) {
	f := auditFixture(t)
	c := webAPIAs(t, f.srv, "admin-1", config.WebRoleAdmin)
	before := auditBlob(t, f.srv, "")
	id := c.get(t, "/audit").rows("rows")[0]["id"].(string)
	c.get(t, "/audit/"+id).want(t, http.StatusOK)
	if auditBlob(t, f.srv, "") != before {
		t.Error("a page view wrote to the log")
	}
}
