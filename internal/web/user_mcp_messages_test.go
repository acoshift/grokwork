package web

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/acoshift/grokwork/internal/agentauth"
	"github.com/acoshift/grokwork/internal/audit"
	"github.com/acoshift/grokwork/internal/config"
	"github.com/acoshift/grokwork/internal/inbox"
	"github.com/acoshift/grokwork/internal/messages"
	"github.com/acoshift/grokwork/internal/usermcp"
)

// loginTokenFor mints a token through the sign-in of one member.
func loginTokenFor(t *testing.T, srv *Server, id, name string, role config.WebRole) string {
	t.Helper()
	sid, _, err := srv.LoginAs(id, name, role)
	if err != nil {
		t.Fatal(err)
	}
	h := srv.Handler()
	return createLoginToken(t, h, sid, csrfFor(t, h, sid), "")
}

func TestMessagesAPI(t *testing.T) {
	f := projectAgentFixture(t)
	enableUserAPI(t, f.cfg)
	sender := loginTokenFor(t, f.srv, "member-1", "Mia", config.WebRoleMember)
	reader := loginTokenFor(t, f.srv, "allow-user", "Ann", config.WebRoleMember)
	viewer := mintViewerLoginToken(t, f.srv)
	admin := mintUserAPIAdminToken(t, f.srv)
	call := func(token, method, path, body string) (int, map[string]any) {
		t.Helper()
		w := userAPIReq(t, f.srv, method, "/api/user/v1"+path, token, "", body)
		var out map[string]any
		_ = json.Unmarshal(w.Body.Bytes(), &out)
		return w.Code, out
	}
	ok := func(token, method, path, body string) map[string]any {
		t.Helper()
		code, out := call(token, method, path, body)
		if code != http.StatusOK {
			t.Fatalf("%s %s: %d %v", method, path, code, out)
		}
		return out
	}

	people := ok(sender, "GET", "/projects/proj/people", "")
	var ids []string
	for _, p := range people["people"].([]any) {
		ids = append(ids, p.(map[string]any)["id"].(string))
	}
	if slices.Sort(ids); !slices.Equal(ids, []string{"admin-1", "allow-user", "member-1", "viewer-1"}) || people["me"] != "member-1" {
		t.Fatalf("people=%v", people)
	}
	if code, _ := call(reader, "GET", "/projects/other/people", ""); code != http.StatusNotFound {
		t.Errorf("people of a project that is not theirs: %d", code)
	}

	before := f.srv.computeLiveRevs().Messages
	const body = `{"to":["allow-user"],"subject":"SECRET-SUBJECT","text":"SECRET-TEXT","sessionId":"w_here","idempotencyKey":"k1"}`
	id := ok(sender, "POST", "/projects/proj/messages", body)["conversationId"].(string)
	if again := ok(sender, "POST", "/projects/proj/messages", body)["conversationId"]; again != id {
		t.Errorf("a repeated request sent it twice: %v", again)
	}
	if f.srv.computeLiveRevs().Messages == before {
		t.Error("open pages do not hear of it")
	}

	// Outside of it, everybody gets the answer of a conversation that does not exist.
	missing := messages.NewID()
	for name, token := range map[string]string{"viewer": viewer, "admin": admin} {
		for _, c := range []struct{ method, path, body string }{
			{"GET", "/messages/ID", ""},
			{"POST", "/messages/ID/reply", `{"text":"x"}`},
			{"POST", "/messages/ID/update", `{"read":true}`},
			{"POST", "/messages/ID/answer", `{"messageId":"x","answer":"accept"}`},
		} {
			w := userAPIReq(t, f.srv, c.method, "/api/user/v1"+strings.Replace(c.path, "ID", id, 1), token, "", c.body)
			none := userAPIReq(t, f.srv, c.method, "/api/user/v1"+strings.Replace(c.path, "ID", missing, 1), token, "", c.body)
			if w.Code == http.StatusOK || w.Code != none.Code || w.Body.String() != none.Body.String() {
				t.Errorf("%s %s %s: %d %s, missing: %d %s", name, c.method, c.path, w.Code, w.Body, none.Code, none.Body)
			}
		}
		if out := ok(token, "GET", "/messages", ""); len(out["conversations"].([]any)) != 0 {
			t.Errorf("%s is shown it: %v", name, out)
		}
	}

	list := ok(reader, "GET", "/messages", "")
	if list["unread"] != 1.0 || len(list["conversations"].([]any)) != 1 {
		t.Fatalf("list=%v", list)
	}
	c := ok(reader, "GET", "/messages/"+id, "")
	link, _ := c["link"].(map[string]any)
	m := c["messages"].([]any)[0].(map[string]any)
	if link["kind"] != "case" || link["ref"] != "PROJ-1" || link["title"] != "Fix login" || m["name"] != "Mia" || m["via"] != "" || m["mine"] != false || c["canWrite"] != true {
		t.Fatalf("conversation=%v", c)
	}
	if ok(reader, "GET", "/messages", "")["unread"] != 1.0 {
		t.Error("a GET marked it read")
	}
	ok(reader, "POST", "/messages/"+id+"/update", `{"read":true,"archived":true}`)
	if out := ok(reader, "GET", "/messages?box=archived", ""); out["unread"] != 0.0 || len(out["conversations"].([]any)) != 1 {
		t.Errorf("archive=%v", out)
	}
	ok(sender, "POST", "/messages/"+id+"/reply", `{"text":"SECRET-MORE"}`)
	if out := ok(reader, "GET", "/messages", ""); out["unread"] != 1.0 {
		t.Errorf("a new message did not bring it back: %v", out)
	}
	if out := ok(reader, "GET", "/messages?box=sent", ""); len(out["conversations"].([]any)) != 0 {
		t.Errorf("sent=%v", out)
	}

	// Handing over, with the note to start from.
	if out := ok(sender, "GET", "/sessions/w_here/handover", ""); !strings.Contains(out["note"].(string), "Fix login") || out["open"] != nil {
		t.Errorf("handover=%v", out)
	}
	offer := ok(sender, "POST", "/sessions/w_here/handover", `{"to":"allow-user","text":"please"}`)["conversationId"].(string)
	c = ok(reader, "GET", "/messages/"+offer, "")
	m = c["messages"].([]any)[0].(map[string]any)
	if o := m["offer"].(map[string]any); o["canAnswer"] != true || o["canWithdraw"] != false || o["state"] != "open" || c["waitsForYou"] != true {
		t.Fatalf("offer=%v", m)
	}
	if out := ok(admin, "GET", "/sessions/w_here/handover", "")["open"].(map[string]any); out["toName"] != "Ann" || out["url"] != nil {
		t.Errorf("open offer for somebody outside: %v", out)
	}
	c = ok(reader, "POST", "/messages/"+offer+"/answer", `{"messageId":"`+m["id"].(string)+`","answer":"accept"}`)
	if e, _ := f.srv.sessions.Get("w_here"); e.OwnerID != "allow-user" || e.OwnerName != "Ann" || c["waitsForYou"] != false {
		t.Errorf("owner=%s %v", e.OwnerID, c)
	}

	assertAuditDetailOmits(t, f.srv, "SECRET")
	raw, _ := json.Marshal(func() any { items, _ := f.srv.bot.Inbox().List("allow-user"); return items }())
	if strings.Contains(string(raw), "SECRET-TEXT") || !strings.Contains(string(raw), "SECRET-SUBJECT") {
		t.Errorf("notices=%s", raw)
	}

	if got := ok(sender, "GET", "/account/settings", "")["messages"].(map[string]any); got["discord"] != true {
		t.Errorf("settings=%v", got)
	}
	if got := ok(sender, "POST", "/account/settings/message-discord", `{"on":false}`)["messages"].(map[string]any); got["discord"] != false {
		t.Errorf("settings=%v", got)
	}
}

func TestMessageFilesAPI(t *testing.T) {
	f := projectAgentFixture(t)
	enableUserAPI(t, f.cfg)
	sender := loginTokenFor(t, f.srv, "member-1", "Mia", config.WebRoleMember)
	reader := loginTokenFor(t, f.srv, "allow-user", "Ann", config.WebRoleMember)
	do := func(token, method, path, body string) *httptest.ResponseRecorder {
		t.Helper()
		return userAPIReq(t, f.srv, method, "/api/user/v1"+path, token, "", body)
	}
	decode := func(w *httptest.ResponseRecorder) map[string]any {
		t.Helper()
		var out map[string]any
		if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil || w.Code != http.StatusOK {
			t.Fatalf("%d %s", w.Code, w.Body)
		}
		return out
	}
	stored := func() int {
		t.Helper()
		files, err := filepath.Glob(filepath.Join(f.cfg.DataDir, "messages", "*", "*"))
		if err != nil {
			t.Fatal(err)
		}
		return len(files)
	}
	file := func(name string, size int) string {
		return `{"name":"` + name + `","content":"` + base64.StdEncoding.EncodeToString(bytes.Repeat([]byte("x"), size)) + `"}`
	}
	message := func(key string, files ...string) string {
		return `{"to":["allow-user"],"subject":"s","idempotencyKey":"` + key + `","attachments":[` + strings.Join(files, ",") + `]}`
	}

	// More than one over the limit, or too big: nothing is sent or kept.
	for name, body := range map[string]string{
		"too many": message("many", slices.Repeat([]string{file("a.txt", 1)}, messages.MaxFiles+1)...),
		"too big":  message("big", file("a.txt", 25<<20+1)),
		"no file":  message("none"),
	} {
		if w := do(sender, "POST", "/projects/proj/messages", body); w.Code == http.StatusOK {
			t.Errorf("%s: %s", name, w.Body)
		}
	}
	if n := len(decode(do(sender, "GET", "/messages?box=sent", ""))["conversations"].([]any)); n != 0 || stored() != 0 {
		t.Fatalf("%d conversations and %d files left", n, stored())
	}

	page, shot := file(`../../SECRET\u001b\u202egnp.html`, 5), file("shot.png", 3)
	id := decode(do(sender, "POST", "/projects/proj/messages", message("k", page, shot)))["conversationId"].(string)
	if again := decode(do(sender, "POST", "/projects/proj/messages", message("k", page, shot)))["conversationId"]; again != id || stored() != 2 {
		t.Errorf("sent again: %v, %d files", again, stored())
	}
	c := decode(do(reader, "GET", "/messages/"+id, ""))
	got := c["messages"].([]any)[0].(map[string]any)["files"].([]any)
	first, second := got[0].(map[string]any), got[1].(map[string]any)
	if name := first["name"].(string); strings.ContainsAny(name, "/\\\x1b\u202e") || !strings.HasSuffix(name, ".html") || first["contentType"] != "text/html" || second["contentType"] != "image/png" || second["size"] != 3.0 {
		t.Errorf("files=%v", got)
	}
	if row := decode(do(reader, "GET", "/messages", ""))["conversations"].([]any)[0].(map[string]any); row["last"].(map[string]any)["files"] != 2.0 {
		t.Errorf("row=%v", row)
	}

	path := "/messages/" + id + "/files/" + first["id"].(string)
	w := do(reader, "GET", path, "")
	if w.Code != http.StatusOK || w.Body.String() != "xxxxx" || w.Header().Get("X-Content-Type-Options") != "nosniff" || !strings.Contains(w.Header().Get("Cache-Control"), "no-cache") {
		t.Errorf("%d %q %v", w.Code, w.Body, w.Header())
	}
	// On the web app's address, HTML cannot run.
	web := webAPIAs(t, f.srv, "allow-user", config.WebRoleMember)
	w = webAPIReq(t, f.srv, "GET", path, web.sid, "", "")
	if w.Code != http.StatusOK || !strings.HasPrefix(w.Header().Get("Content-Disposition"), "attachment") || !strings.Contains(w.Header().Get("Content-Security-Policy"), "sandbox") {
		t.Errorf("%d %v", w.Code, w.Header())
	}
	// Somebody outside gets what anybody gets for a file that does not exist.
	missing := "/messages/" + messages.NewID() + "/files/" + first["id"].(string)
	outside := map[string]string{"viewer": mintViewerLoginToken(t, f.srv), "admin": mintUserAPIAdminToken(t, f.srv)}
	check := func() {
		t.Helper()
		for name, token := range outside {
			w, none := do(token, "GET", path, ""), do(token, "GET", missing, "")
			if w.Code != http.StatusNotFound || none.Code != w.Code || none.Body.String() != w.Body.String() {
				t.Errorf("%s: %d %s, missing: %d %s", name, w.Code, w.Body, none.Code, none.Body)
			}
		}
	}
	check()
	if w := do(reader, "GET", "/messages/"+id+"/files/f_"+strings.Repeat("0", 32), ""); w.Code != http.StatusNotFound {
		t.Errorf("a file that is not there: %d", w.Code)
	}
	pc := f.cfg.Projects["proj"]
	pc.AllowedUserIDs = slices.DeleteFunc(slices.Clone(pc.AllowedUserIDs), func(id string) bool { return id == "allow-user" })
	f.cfg.Projects["proj"] = pc
	outside = map[string]string{"lost access": reader}
	check()

	assertAuditDetailOmits(t, f.srv, "SECRET")
	// Agents cannot attach.
	args := map[string]any{"project": "proj", "to": []any{"admin-1"}, "subject": "s", "text": "t", "attachments": []any{map[string]any{"name": "a", "content": "eA=="}}}
	mcp := userMCPPrincipal{ActorID: "member-1", Role: config.WebRoleMember}
	if _, err := f.srv.callUserMCPTool(t.Context(), mcp, usermcp.ToolMessageSend, args); err == nil {
		t.Error("the user MCP attached a file")
	}
	if _, err := f.srv.ProjectAgentCall(t.Context(), chatCred("member-1"), usermcp.ToolMessageSend, args); err == nil {
		t.Error("the project agent attached a file")
	}
	if stored() != 2 {
		t.Errorf("%d files", stored())
	}
}

func TestMessageSearchAndReminderAPI(t *testing.T) {
	f := projectAgentFixture(t)
	enableUserAPI(t, f.cfg)
	sender := loginTokenFor(t, f.srv, "member-1", "Mia", config.WebRoleMember)
	reader := loginTokenFor(t, f.srv, "allow-user", "Ann", config.WebRoleMember)
	admin := mintUserAPIAdminToken(t, f.srv)
	ok := func(token, method, path, body string) map[string]any {
		t.Helper()
		w := userAPIReq(t, f.srv, method, "/api/user/v1"+path, token, "", body)
		var out map[string]any
		if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil || w.Code != http.StatusOK {
			t.Fatalf("%s %s: %d %s", method, path, w.Code, w.Body)
		}
		return out
	}
	rows := func(out map[string]any) []any { return out["conversations"].([]any) }
	id := ok(sender, "POST", "/projects/proj/messages", `{"to":["allow-user"],"subject":"Invoices","text":"the SECRETWORD is here","remindAfterDays":2}`)["conversationId"].(string)
	for range shownMessageHits {
		ok(sender, "POST", "/projects/proj/messages", `{"to":["allow-user"],"subject":"Many","text":"filler"}`)
	}

	found := ok(sender, "GET", "/messages?box=archived&query=secretword%20INVOICES", "")
	row := rows(found)[0].(map[string]any)
	if match := row["match"].(map[string]any); found["matched"] != 1.0 || row["id"] != id || match["text"] != "the SECRETWORD is here" || match["name"] != "Mia" {
		t.Errorf("found=%v", found)
	}
	if out := ok(admin, "GET", "/messages?query=secretword", ""); len(rows(out)) != 0 {
		t.Errorf("an admin found a conversation of others: %v", out)
	}
	if out := ok(sender, "GET", "/messages?query=filler", ""); len(rows(out)) != shownMessageHits || out["matched"] != float64(shownMessageHits) {
		t.Errorf("found %d of %v", len(rows(out)), out["matched"])
	}
	if out := ok(reader, "GET", "/messages?query=mia", ""); len(rows(out)) != shownMessageHits || out["matched"] != float64(shownMessageHits+1) {
		t.Errorf("more than one page: %d of %v", len(rows(out)), out["matched"])
	}
	out, err := f.srv.ProjectAgentCall(t.Context(), chatCred("member-1"), usermcp.ToolMessagesList, map[string]any{"query": "secretword"})
	if err != nil || len(out.(map[string]any)["conversations"].([]map[string]any)) != 1 {
		t.Errorf("the project agent: %v %v", out, err)
	}
	assertAuditDetailOmits(t, f.srv, "ecretword")
	assertAuditDetailOmits(t, f.srv, "SECRETWORD")

	// Only the person who set it hears of the reminder.
	if c := ok(sender, "GET", "/messages/"+id, ""); c["reminder"].(map[string]any)["sent"] != false || c["canRemind"] != true {
		t.Errorf("%v", c)
	}
	if c := ok(reader, "GET", "/messages/"+id, ""); c["reminder"] != nil || c["canRemind"] != false {
		t.Errorf("the other person sees it: %v", c)
	}
	for _, days := range []string{"0", "7"} {
		ok(sender, "POST", "/messages/"+id+"/update", `{"remindAfterDays":`+days+`}`)
		if c := ok(sender, "GET", "/messages/"+id, ""); (c["reminder"] != nil) != (days == "7") {
			t.Errorf("after %s days: %v", days, c)
		}
	}
	if w := userAPIReq(t, f.srv, "POST", "/api/user/v1/messages/"+id+"/update", reader, "", `{"remindAfterDays":1}`); w.Code == http.StatusOK {
		t.Error("set by somebody who did not write last")
	}
	offer := ok(sender, "POST", "/sessions/w_here/handover", `{"to":"allow-user","text":"please","remindAfterDays":1}`)["conversationId"].(string)
	if c := ok(sender, "GET", "/messages/"+offer, ""); c["reminder"] == nil {
		t.Errorf("no reminder for an offer: %v", c)
	}
}

func TestMessagesForAgents(t *testing.T) {
	f := projectAgentFixture(t)
	person := userMCPPrincipal{ActorID: "member-1", Role: config.WebRoleMember, Source: webAPISource}
	mcp := userMCPPrincipal{ActorID: "member-1", Role: config.WebRoleMember}
	sent := func(out any, err error) messages.Conversation {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
		c, err := f.srv.bot.Messages().Get(out.(map[string]any)["conversationId"].(string))
		if err != nil {
			t.Fatal(err)
		}
		return c
	}
	args := func(project string) map[string]any {
		return map[string]any{"project": project, "to": []any{"admin-1"}, "subject": "s", "text": "t"}
	}
	elsewhere := sent(f.srv.callUserMCPTool(t.Context(), person, usermcp.ToolMessageSend, args("other")))
	if v := elsewhere.Messages[0].Via; v != messages.ByPerson {
		t.Errorf("the page writes as %q", v)
	}
	if v := sent(f.srv.callUserMCPTool(t.Context(), mcp, usermcp.ToolMessageSend, args("proj"))).Messages[0].Via; v != messages.ByAgent {
		t.Errorf("the user MCP writes as %q", v)
	}

	cred := chatCred("member-1")
	cred.ID = "turn"
	agent := func(name string, args map[string]any) (any, error) {
		return f.srv.ProjectAgentCall(t.Context(), cred, name, args)
	}
	c := sent(agent(usermcp.ToolMessageSend, map[string]any{"to": []any{"allow-user"}, "subject": "s", "text": "t", "caseKey": "PROJ-1", "via": "", "from": "allow-user"}))
	if m := c.Messages[0]; m.Via != messages.ByProjectAgent || m.From != "member-1" || c.Link.SessionID != "w_here" {
		t.Errorf("%+v", c)
	}
	// Only this project, in every way to name another one.
	for name, call := range map[string]func() (any, error){
		"read": func() (any, error) {
			return agent(usermcp.ToolMessageGet, map[string]any{"conversationId": elsewhere.ID})
		},
		"answer": func() (any, error) {
			return agent(usermcp.ToolMessageSend, map[string]any{"conversationId": elsewhere.ID, "text": "x"})
		},
		"project": func() (any, error) { return agent(usermcp.ToolMessageSend, args("other")) },
		"link": func() (any, error) {
			a := args("proj")
			a["sessionId"] = "w_other"
			return agent(usermcp.ToolMessageSend, a)
		},
		"link case": func() (any, error) {
			a := args("proj")
			a["caseKey"] = "OTHER-1"
			return agent(usermcp.ToolMessageSend, a)
		},
		"own chat": func() (any, error) {
			a := args("proj")
			a["sessionId"] = "w_mine"
			return agent(usermcp.ToolMessageSend, a)
		},
		"hand over": func() (any, error) {
			return agent(usermcp.ToolHandOverOffer, map[string]any{"sessionId": "w_other", "to": "admin-1", "text": "x"})
		},
		"give chat": func() (any, error) {
			return agent(usermcp.ToolHandOverOffer, map[string]any{"sessionId": "w_mine", "to": "admin-1", "text": "x"})
		},
	} {
		if out, err := call(); err == nil {
			t.Errorf("%s: %v", name, out)
		}
	}
	out, err := agent(usermcp.ToolMessagesList, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range out.(map[string]any)["conversations"].([]map[string]any) {
		if r["project"] != "proj" {
			t.Errorf("the chat lists %v", r)
		}
	}
	for range 4 {
		sent(agent(usermcp.ToolMessageSend, args("proj")))
	}
	if _, err := agent(usermcp.ToolMessageSend, args("proj")); err == nil || !strings.Contains(err.Error(), "one turn") {
		t.Errorf("sixth message of a turn: %v", err)
	}

	// No agent answers an offer, and a read-only token does not read mail.
	for _, d := range usermcp.ToolDefs() {
		if strings.Contains(d.Name, "answer") && strings.Contains(d.Name, "hand") {
			t.Errorf("%s is a tool", d.Name)
		}
	}
	readOnly := userMCPPrincipal{ActorID: "member-1", Role: config.WebRoleViewer, ReadOnly: true}
	for _, name := range []string{usermcp.ToolMessagesList, usermcp.ToolMessageGet, usermcp.ToolMessageUpdate, usermcp.ToolMessageSend} {
		if _, err := f.srv.callUserMCPTool(t.Context(), readOnly, name, map[string]any{"conversationId": c.ID, "read": true}); err != errUserMCPForbidden {
			t.Errorf("read-only token, %s: %v", name, err)
		}
	}
	if err := f.srv.bot.QueueInbox("member-1", inbox.KindMessage, "Ann: SECRET", "", "/messages/x", "", "proj"); err != nil {
		t.Fatal(err)
	}
	for p, want := range map[*userMCPPrincipal]int{&readOnly: 0, &person: 1} {
		if out, err := f.srv.userMCPInboxList(*p); err != nil || len(out["items"].([]map[string]any)) != want {
			t.Errorf("read-only %v: %v %v", p.ReadOnly, out, err)
		}
	}
	report := agentauth.Cred{ID: "r", ThreadID: "w_mine", Project: "proj", ActorID: "member-1", Caps: agentauth.Caps{ProjectAgent: true, ProjectAgentReadOnly: true}}
	if slices.Contains(toolNames(t, f.srv, report), usermcp.ToolMessageSend) {
		t.Error("a report turn is offered message_send")
	}
	evs, _ := f.srv.audit.ReadDay(time.Now())
	if !slices.ContainsFunc(evs, func(e audit.Event) bool {
		return e.Action == audit.ActionMessageSend && e.OK && e.Detail["via"] == "project-agent" && e.Detail["source"] == projectAgentSource
	}) {
		t.Error("no audit row says that the project agent wrote")
	}
}
