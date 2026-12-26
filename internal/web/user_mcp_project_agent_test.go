package web

import (
	"maps"
	"net/http"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/acoshift/grokwork/internal/audit"
	"github.com/acoshift/grokwork/internal/bot"
	"github.com/acoshift/grokwork/internal/config"
	"github.com/acoshift/grokwork/internal/history"
	"github.com/acoshift/grokwork/internal/sessionstore"
	"github.com/acoshift/grokwork/internal/usermcp"
)

func TestUserMCPProjectAgentSend(t *testing.T) {
	f, hold := agentFixture(t)
	enableUserMCP(t, f.cfg)
	token := mintMemberLoginToken(t, f.srv)
	call := func(name string, args map[string]any) map[string]any {
		t.Helper()
		out, isErr, w := mcpTool(t, f.srv, token, name, args)
		if out == nil || isErr {
			t.Fatalf("%s: %v %s", name, out, w.Body)
		}
		return out
	}
	if _, ok := call(usermcp.ToolProjectGet, map[string]any{"project": "proj"})["agentSessionId"]; ok {
		t.Error("project_get names a chat before there is one")
	}
	if err := os.WriteFile(hold, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	plan := "Start a session for this plan:\n1. secret-step\n2. test it"
	sent := call(usermcp.ToolProjectAgentSend, map[string]any{"project": "proj", "message": plan})
	id, _ := sent["sessionId"].(string)
	if id == "" || id != f.srv.bot.FindProjectAgent("proj", "member-1") || sent["status"] != "started" {
		t.Fatalf("sent=%v", sent)
	}
	if again := call(usermcp.ToolProjectAgentSend, map[string]any{"project": "proj", "message": "and hurry"}); again["sessionId"] != id || again["status"] != "queued" {
		t.Errorf("a message sent while the agent works: %v", again)
	}
	call(usermcp.ToolSessionDequeue, map[string]any{"sessionId": id, "index": 1})
	if st := call(usermcp.ToolSessionStatus, map[string]any{"sessionId": id}); st["idle"] != false {
		t.Errorf("status while working: %v", st)
	}
	if err := os.Remove(hold); err != nil {
		t.Fatal(err)
	}
	bot.WaitIdleForTest(f.srv.bot, 10*time.Second)
	if err := f.srv.history.Append(id, history.Turn{Project: "proj", Status: "done", RunKind: bot.RunKindNotice, Response: "The session finished."}); err != nil {
		t.Fatal(err)
	}

	if st := call(usermcp.ToolSessionStatus, map[string]any{"sessionId": id}); st["idle"] != true {
		t.Errorf("status when finished: %v", st)
	}
	turns, _ := call(usermcp.ToolSessionGet, map[string]any{"sessionId": id})["turns"].([]any)
	if len(turns) != 2 {
		t.Fatalf("turns=%v", turns)
	}
	reply, notice := turns[0].(map[string]any), turns[1].(map[string]any)
	if reply["prompt"] != plan || reply["response"] != "Started **the fix**." || reply["kind"] != "chat" || notice["kind"] != "notice" {
		t.Errorf("reply=%v notice=%v", reply, notice)
	}
	if got := call(usermcp.ToolProjectGet, map[string]any{"project": "proj"}); got["agentSessionId"] != id {
		t.Errorf("project_get: %v", got["agentSessionId"])
	}
	// It is the chat on the person's Agent page, not a second one.
	sid, _ := f.login(t, "member-1", config.WebRoleMember)
	if w := webAPIReq(t, f.srv, http.MethodGet, "/projects/proj/agent", sid, "", ""); !strings.Contains(w.Body.String(), "secret-step") {
		t.Error("the chat does not show the message")
	}
	if ev := lastAudit(t, f, audit.ActionProjectAgentMessage); !ev.OK || ev.Actor != "member-1" || ev.Detail["source"] != "user-mcp" || ev.Detail["threadId"] != id {
		t.Errorf("audit=%+v", ev)
	}
	if auditContains(t, f.srv, "secret-step") {
		t.Error("the audit log holds message text")
	}
}

func TestUserMCPProjectAgentSendRefusals(t *testing.T) {
	f, _ := agentFixture(t)
	enableUserMCP(t, f.cfg)
	token := mintMemberLoginToken(t, f.srv)
	refused := func(name string, args map[string]any, want string) {
		t.Helper()
		out, isErr, _ := mcpTool(t, f.srv, token, usermcp.ToolProjectAgentSend, args)
		if msg, _ := out["error"].(string); !isErr || !strings.Contains(msg, want) {
			t.Errorf("%s: %v, want %q", name, out, want)
		}
		if ev := lastAudit(t, f, audit.ActionProjectAgentMessage); ev.OK {
			t.Errorf("%s: audit=%+v", name, ev)
		}
	}
	hi := map[string]any{"project": "proj", "message": "hi"}
	refused("no such project", map[string]any{"project": "nope", "message": "hi"}, "not found")
	refused("no message", map[string]any{"project": "proj", "message": " "}, "message is required")
	f.srv.startLimiter().AllowN("member-1", startRateMax)
	refused("too many", hi, "rate limit")
	if f.srv.bot.FindProjectAgent("proj", "member-1") != "" {
		t.Error("a refused message created a chat")
	}

	offered := func() bool {
		return slices.ContainsFunc(usermcp.ToolsFor(f.srv.userMCPGates(userMCPPrincipal{ActorID: "member-1", Role: config.WebRoleMember})), func(d usermcp.ToolDef) bool {
			return d.Name == usermcp.ToolProjectAgentSend
		})
	}
	if !offered() {
		t.Error("not offered to a member")
	}
	if usermcp.ToolAllowed(usermcp.ToolProjectAgentSend, f.srv.userMCPGates(userMCPPrincipal{Role: config.WebRoleViewer})) {
		t.Error("offered to a viewer")
	}
	f.cfg.WebAuth.Features.ProjectAgent = false
	if out, isErr, _ := mcpTool(t, f.srv, token, usermcp.ToolProjectAgentSend, hi); offered() || !isErr || out["error"] != "not found" {
		t.Errorf("with the feature off: %v", out)
	}
}

// On grok a chat can reach this server too, so without the refusal the agent could
// send itself messages without end.
func TestUserMCPProjectAgentSendWhileOnGrok(t *testing.T) {
	f, hold := agentFixture(t)
	enableUserMCP(t, f.cfg)
	token := mintMemberLoginToken(t, f.srv)
	if err := os.WriteFile(hold, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	args := map[string]any{"project": "proj", "message": "hi"}
	sent, _, _ := mcpTool(t, f.srv, token, usermcp.ToolProjectAgentSend, args)
	id, _ := sent["sessionId"].(string)
	// A turn stamps the chat's agent as it begins, which would undo the change below.
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(5 * time.Millisecond) {
		if _, err := os.Stat(hold + ".started"); err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the turn did not start")
		}
	}
	if _, ok, err := f.srv.sessions.Patch(id, func(e *sessionstore.Entry) { e.Agent = "grok" }); err != nil || !ok {
		t.Fatal(ok, err)
	}
	if out, isErr, _ := mcpTool(t, f.srv, token, usermcp.ToolProjectAgentSend, args); !isErr || out["error"] != errProjectAgentBusyOnGrok.Error() {
		t.Errorf("while a grok turn runs: %v", out)
	}
	if n := len(f.srv.bot.QueueItems(id)); n != 0 {
		t.Errorf("queue=%d", n)
	}
	if err := os.Remove(hold); err != nil {
		t.Fatal(err)
	}
	bot.WaitIdleForTest(f.srv.bot, 10*time.Second)
	if out, isErr, _ := mcpTool(t, f.srv, token, usermcp.ToolProjectAgentSend, args); isErr || out["status"] != "started" {
		t.Errorf("once it is idle: %v", out)
	}
	bot.WaitIdleForTest(f.srv.bot, 10*time.Second)
}

// Only the listed tools may touch a chat. The rest treat it as a unit of work.
func TestUserMCPToolsLeaveChatsAlone(t *testing.T) {
	f := projectAgentFixture(t)
	enableUserMCP(t, f.cfg)
	token := mintMemberLoginToken(t, f.srv)
	before, _ := f.srv.sessions.Get("w_mine")
	allowed := []string{
		usermcp.ToolSessionCancel, usermcp.ToolSessionDequeue, usermcp.ToolSessionFileGet, usermcp.ToolSessionGet, usermcp.ToolSessionStatus, usermcp.ToolSessionWait,
	}
	if got := slices.Sorted(maps.Keys(userMCPChatTools)); !slices.Equal(got, allowed) {
		t.Errorf("tools that may name a chat: %v", got)
	}
	gates := f.srv.userMCPGates(userMCPPrincipal{ActorID: "member-1", Role: config.WebRoleMember})
	tried := 0
	for _, d := range usermcp.ToolsFor(gates) {
		props, _ := d.InputSchema["properties"].(map[string]any)
		for _, key := range []string{"sessionId", "threadId"} {
			if _, ok := props[key]; !ok {
				continue
			}
			if out, isErr, _ := mcpTool(t, f.srv, token, d.Name, map[string]any{key: "w_theirs"}); !isErr || out["error"] != "not found" {
				t.Errorf("%s on another person's chat: %v", d.Name, out)
			}
			if userMCPChatTools[d.Name] {
				continue
			}
			tried++
			out, isErr, _ := mcpTool(t, f.srv, token, d.Name, map[string]any{key: "w_mine"})
			if msg, _ := out["error"].(string); !isErr || !strings.Contains(msg, usermcp.ToolProjectAgentSend) {
				t.Errorf("%s on the caller's chat: %v", d.Name, out)
			}
		}
	}
	if tried < 10 {
		t.Errorf("only %d tools take a session id", tried)
	}
	if after, ok := f.srv.sessions.Get("w_mine"); !ok || after.UpdatedAt != before.UpdatedAt {
		t.Errorf("the chat changed: %v %+v", ok, after)
	}
}
