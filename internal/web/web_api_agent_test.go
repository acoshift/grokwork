package web

import (
	"os"
	"slices"
	"testing"
	"time"

	"github.com/acoshift/grokwork/internal/audit"
	"github.com/acoshift/grokwork/internal/bot"
	"github.com/acoshift/grokwork/internal/config"
	"github.com/acoshift/grokwork/internal/history"
	"github.com/acoshift/grokwork/internal/usermcp"
)

const agentPath = "/projects/proj/agent"

func TestWebAPIAgentConversation(t *testing.T) {
	f, hold := agentFixture(t)
	c := webAPIAs(t, f.srv, "member-1", config.WebRoleMember)
	other := webAPIAs(t, f.srv, "allow-user", config.WebRoleMember)
	if err := os.WriteFile(hold, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	c.post(t, agentPath, map[string]any{"prompt": "fix the login bug"}).want(t, 200)
	c.post(t, agentPath, map[string]any{"prompt": "and the upload bug"}).want(t, 200)
	chat := f.srv.bot.FindProjectAgent("proj", "member-1")

	got := c.get(t, agentPath).want(t, 200)
	queue := got.rows("queue")
	if got.body["busy"] != true || got.str("prompt") != "fix the login bug" || len(queue) != 1 || queue[0]["intent"] != "and the upload bug" {
		t.Fatalf("chat=%s", got.raw)
	}
	c.post(t, agentPath+"/new", nil).want(t, 400)
	wantAuditRow(t, c, audit.ActionProjectAgentReset, false)

	// Another person has their own chat: they see, stop, and remove nothing here.
	if mine := other.get(t, agentPath).want(t, 200); mine.body["started"] != false {
		t.Fatalf("other=%s", mine.raw)
	}
	other.post(t, agentPath+"/cancel", nil).want(t, 404)
	wantAuditRow(t, other, audit.ActionSessionCancel, false)
	other.post(t, agentPath+"/queue/remove", map[string]any{"taskId": queue[0]["taskId"]}).want(t, 404)
	for _, path := range []string{"", "/live", "/status", "/diff"} {
		other.get(t, "/sessions/"+chat+path).want(t, 404)
	}
	if n := len(f.srv.bot.QueueItems(chat)); n != 1 {
		t.Fatalf("queue=%d", n)
	}

	c.post(t, agentPath+"/queue/remove", map[string]any{"taskId": queue[0]["taskId"]}).want(t, 200)
	if n := len(f.srv.bot.QueueItems(chat)); n != 0 {
		t.Fatalf("queue=%d", n)
	}
	if err := os.Remove(hold); err != nil {
		t.Fatal(err)
	}
	bot.WaitIdleForTest(f.srv.bot, 10*time.Second)
	c.post(t, agentPath+"/new", nil).want(t, 200)
	turns := c.get(t, agentPath).want(t, 200).rows("turns")
	if len(turns) != 2 || turns[0]["prompt"] != "fix the login bug" || turns[0]["response"] != "Started **the fix**." || turns[1]["runKind"] != bot.RunKindNotice {
		t.Fatalf("turns=%v", turns)
	}
	wantAuditRow(t, c, audit.ActionProjectAgentMessage, true)
	wantAuditRow(t, c, audit.ActionProjectAgentReset, true)
	if auditContains(t, f.srv, "login bug") || auditContains(t, f.srv, "upload bug") {
		t.Fatal("a message reached the audit log")
	}
}

func TestWebAPIAgentRefusals(t *testing.T) {
	f, _ := agentFixture(t)
	c := webAPIAs(t, f.srv, "member-1", config.WebRoleMember)
	f.srv.startLimiter().AllowN("member-1", startRateMax)
	c.post(t, agentPath, map[string]any{"prompt": "a long message"}).refused(t, 429, "rate limit")
	if f.srv.bot.FindProjectAgent("proj", "member-1") != "" {
		t.Fatal("a refused message made a chat")
	}
	f.cfg.AgentMCP = new(false)
	if got := c.get(t, agentPath).want(t, 200); got.str("off") == "" {
		t.Fatalf("without tools the page must say so: %s", got.raw)
	}
	allow := webAPIAs(t, f.srv, "allow-user", config.WebRoleMember)
	if got := allow.post(t, agentPath, map[string]any{"prompt": "hi"}); got.code == 200 {
		t.Fatalf("a chat without tools started: %s", got.raw)
	}
	allow.get(t, "/projects/other/agent").want(t, 404)
}

// A session belongs to every chat that started or continued it, and to no
// chat that only read it.
func TestWebAPIAgentTasks(t *testing.T) {
	f, _ := agentFixture(t)
	f.cfg.Model = "grok-4.5"
	chats := map[string]string{}
	for _, actor := range []string{"member-1", "allow-user"} {
		webAPIAs(t, f.srv, actor, config.WebRoleMember).post(t, agentPath, map[string]any{"prompt": "hello"}).want(t, 200)
		chats[actor] = f.srv.bot.FindProjectAgent("proj", actor)
	}
	bot.WaitIdleForTest(f.srv.bot, 10*time.Second)
	call := func(actor, tool string, args map[string]any) map[string]any {
		t.Helper()
		cred := chatCred(actor)
		cred.ThreadID = chats[actor]
		out, err := f.srv.ProjectAgentCall(t.Context(), cred, tool, args)
		if err != nil {
			t.Fatal(err)
		}
		return out.(map[string]any)
	}
	tasks := func(actor string) []string {
		t.Helper()
		got := webAPIAs(t, f.srv, actor, config.WebRoleMember).get(t, agentPath).want(t, 200)
		for _, row := range got.rows("tasks") {
			if row["goal"] != "Fix the login bug" {
				t.Errorf("task=%v", row)
			}
		}
		return jsonStrings(got.rows("tasks"), "sessionId")
	}
	id := call("member-1", usermcp.ToolSessionStart, map[string]any{"prompt": "Fix the login bug", "mode": "investigate"})["sessionId"].(string)
	bot.WaitIdleForTest(f.srv.bot, 10*time.Second)
	call("allow-user", usermcp.ToolSessionGet, map[string]any{"sessionId": id})
	if a, b := tasks("member-1"), tasks("allow-user"); !slices.Equal(a, []string{id}) || len(b) != 0 {
		t.Fatalf("after start: %v and %v", a, b)
	}
	call("allow-user", usermcp.ToolSessionContinue, map[string]any{"sessionId": id, "prompt": "add tests"})
	bot.WaitIdleForTest(f.srv.bot, 10*time.Second)
	if a, b := tasks("member-1"), tasks("allow-user"); !slices.Equal(a, []string{id}) || !slices.Equal(b, []string{id}) {
		t.Fatalf("after continue: %v and %v", a, b)
	}
}

// The page leaves out the prompt of a report turn, which nobody typed. It
// tells one by its kind.
func TestWebAPIAgentReportIsMarked(t *testing.T) {
	f := projectAgentFixture(t)
	if err := f.srv.history.Append("w_mine", history.Turn{Project: "proj", Status: "done", RunKind: bot.RunKindReport, Prompt: "Session w_here finished", Response: "Login works again."}); err != nil {
		t.Fatal(err)
	}
	turns := webAPIAs(t, f.srv, "member-1", config.WebRoleMember).get(t, agentPath).want(t, 200).rows("turns")
	if last := turns[len(turns)-1]; last["runKind"] != bot.RunKindReport || last["response"] != "Login works again." {
		t.Fatalf("report=%v", last)
	}
}
