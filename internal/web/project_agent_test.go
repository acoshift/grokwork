package web

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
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

// agentFixture is projectAgentFixture without its seeded sessions, with a fake
// claude that answers while no hold file exists.
func agentFixture(t *testing.T) (f *authFixture, hold string) {
	t.Helper()
	f = projectAgentFixture(t)
	for _, l := range f.srv.sessions.List() {
		if err := f.srv.sessions.Delete(l.ThreadID); err != nil {
			t.Fatal(err)
		}
	}
	dir := t.TempDir()
	hold = filepath.Join(dir, "hold")
	bin := filepath.Join(dir, "claude")
	script := "#!/bin/sh\ncat >/dev/null\nwhile [ -e '" + hold + "' ]; do sleep 0.02; done\n" +
		`printf '%s\n' '{"type":"system","subtype":"init","session_id":"sess-a"}'` + "\n" +
		`printf '%s\n' '{"type":"result","subtype":"success","session_id":"sess-a","result":"Started **the fix**.","num_turns":1,"usage":{"input_tokens":3,"output_tokens":3}}'` + "\n"
	if err := os.WriteFile(bin, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	f.cfg.ClaudeBin = bin
	// A chat follows the task model, and these want its own default CLI.
	f.cfg.Model = ""
	f.cfg.GrokBin = writeWebFakeGrok(t)
	f.cfg.TimeoutMs = 5000
	f.cfg.WorktreeIsolation = new(false)
	f.cfg.SummarizeThreadTitle = new(false)
	t.Cleanup(func() { _ = os.Remove(hold) })
	return f, hold
}

func (f *authFixture) login(t *testing.T, actor string, role config.WebRole) (sid, csrf string) {
	t.Helper()
	sid, csrf, err := f.srv.LoginAs(actor, actor, role)
	if err != nil {
		t.Fatal(err)
	}
	return sid, csrf
}

func (f *authFixture) do(method, path, sid string, form url.Values) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, strings.NewReader(form.Encode()))
	if form != nil {
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	req.AddCookie(sessCookie(sid))
	w := httptest.NewRecorder()
	f.srv.Handler().ServeHTTP(w, req)
	return w
}

func TestAgentPageAccess(t *testing.T) {
	f, _ := agentFixture(t)
	member, csrf := f.login(t, "member-1", config.WebRoleMember)
	viewer, viewerCSRF := f.login(t, "viewer-1", config.WebRoleViewer)
	const nav = `href="/projects/proj/agent"`
	const reviews = `href="/projects/proj/reviews"`
	browse := func(body string) string {
		t.Helper()
		_, after, ok := strings.Cut(body, `id="m-workspace-browse"`)
		if !ok {
			t.Fatal("overview missing the phone's Browse list")
		}
		list, _, _ := strings.Cut(after, "<h2>Recent sessions")
		return list
	}
	// Sidebar, the overview button, and the phone's tab bar, where the agent
	// takes the Reviews slot. Reviews then needs a Browse row: a phone has no
	// sidebar to reach it from.
	overview := getPageBody(t, f.srv, member, "/projects/proj")
	if n := strings.Count(overview, nav); n != 3 {
		t.Fatalf("overview links to the agent %d times, want 3", n)
	}
	if tab := tabBarChunk(t, overview); !strings.Contains(tab, nav+` data-icon="agent" class="">`) || strings.Contains(tab, reviews) || strings.Count(tab, "<a ") != 5 {
		t.Fatalf("phone tab bar should swap Reviews for Agent: %s", tab)
	}
	if list := browse(overview); !strings.Contains(list, reviews) || strings.Contains(list, nav) {
		t.Fatal("phone Browse should list Reviews, and not the agent that has a tab")
	}
	if tab := tabBarChunk(t, getPageBody(t, f.srv, member, "/today")); !strings.Contains(tab, `href="/reviews"`) || strings.Contains(tab, `data-icon="agent"`) {
		t.Fatal("the bar outside a project keeps Reviews: there is no agent across projects")
	}
	keepsReviews := func(who, sid string) {
		t.Helper()
		body := getPageBody(t, f.srv, sid, "/projects/proj")
		if tab := tabBarChunk(t, body); !strings.Contains(tab, reviews) || strings.Contains(tab, nav) || strings.Count(tab, "<a ") != 5 {
			t.Fatalf("%s: phone tab bar should keep Reviews", who)
		}
		if strings.Contains(browse(body), reviews) {
			t.Fatalf("%s: Browse repeats the Reviews tab", who)
		}
	}
	keepsReviews("viewer", viewer)

	if body := getPageBody(t, f.srv, member, "/projects/proj/agent"); !strings.Contains(body, `id="page-agent"`) ||
		!strings.Contains(body, `class="active">`) || !strings.Contains(body, `id="agent-empty"`) || strings.Contains(body, `id="btn-agent-new"`) {
		t.Fatal("first visit should show the empty chat")
	}
	if w := f.do("GET", "/projects/proj/agent", viewer, nil); w.Code != http.StatusForbidden {
		t.Fatalf("viewer GET=%d", w.Code)
	}
	if body := getPageBody(t, f.srv, viewer, "/projects/proj"); strings.Contains(body, nav) {
		t.Fatal("a viewer is offered a page they cannot open")
	}
	if w := f.do("POST", "/projects/proj/agent", viewer, url.Values{"csrf": {viewerCSRF}, "prompt": {"hi"}}); w.Code != http.StatusForbidden {
		t.Fatalf("viewer POST=%d", w.Code)
	}
	if w := f.do("POST", "/projects/proj/agent", member, url.Values{"prompt": {"hi"}}); w.Code != http.StatusForbidden {
		t.Fatalf("POST without a CSRF token=%d", w.Code)
	}
	allow, _ := f.login(t, "allow-user", config.WebRoleMember)
	if w := f.do("GET", "/projects/other/agent", allow, nil); w.Code != http.StatusForbidden {
		t.Fatalf("another project=%d", w.Code)
	}

	f.cfg.AgentMCP = new(false)
	if body := getPageBody(t, f.srv, member, "/projects/proj/agent"); !strings.Contains(body, `id="agent-off"`) || strings.Contains(body, `id="continue-prompt"`) {
		t.Fatal("with agent tools off the page must say so and offer no composer")
	}

	f.cfg.WebAuth.Features.ProjectAgent = false
	for _, w := range []*httptest.ResponseRecorder{
		f.do("GET", "/projects/proj/agent", member, nil),
		f.do("GET", "/partials/projects/proj/agent", member, nil),
		f.do("POST", "/projects/proj/agent", member, url.Values{"csrf": {csrf}, "prompt": {"hi"}}),
	} {
		if w.Code != http.StatusNotFound {
			t.Fatalf("flag off: status=%d", w.Code)
		}
	}
	if body := getPageBody(t, f.srv, member, "/projects/proj"); strings.Contains(body, nav) {
		t.Fatal("flag off still links to the page")
	}
	keepsReviews("flag off", member)
}

func TestAgentPageConversation(t *testing.T) {
	f, hold := agentFixture(t)
	sid, csrf := f.login(t, "member-1", config.WebRoleMember)
	post := func(path, prompt string) *httptest.ResponseRecorder {
		t.Helper()
		return f.do("POST", "/projects/proj/agent"+path, sid, url.Values{"csrf": {csrf}, "prompt": {prompt}})
	}
	if err := os.WriteFile(hold, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if w := post("", "fix the login bug"); w.Code/100 != 3 || w.Header().Get("Location") != "/projects/proj/agent" {
		t.Fatalf("status=%d loc=%q body=%s", w.Code, w.Header().Get("Location"), w.Body)
	}
	if w := post("", "and the upload bug"); w.Code/100 != 3 {
		t.Fatalf("second message: %d", w.Code)
	}
	id := f.srv.bot.FindProjectAgent("proj", "member-1")
	run := getPageBody(t, f.srv, sid, "/partials/projects/proj/agent/run")
	for _, want := range []string{"fix the login bug", `id="btn-agent-cancel"`, `id="agent-queue"`, "and the upload bug"} {
		if !strings.Contains(run, want) {
			t.Errorf("run region is missing %q", want)
		}
	}
	if w := post("/new", ""); !strings.Contains(w.Header().Get("Location"), "err=") {
		t.Error("a new conversation while a turn runs must be refused")
	}
	taskID := f.srv.bot.QueueItems(id)[0].TaskID
	f.do("POST", "/projects/proj/agent/queue/remove", sid, url.Values{"csrf": {csrf}, "task_id": {taskID}})
	if n := len(f.srv.bot.QueueItems(id)); n != 0 {
		t.Errorf("queue=%d after Remove", n)
	}
	if err := os.Remove(hold); err != nil {
		t.Fatal(err)
	}
	bot.WaitIdleForTest(f.srv.bot, 10*time.Second)

	body := getPageBody(t, f.srv, sid, "/projects/proj/agent")
	for _, want := range []string{"<strong>the fix</strong>", "fix the login bug", `id="btn-agent-new"`} {
		if !strings.Contains(body, want) {
			t.Errorf("page is missing %q", want)
		}
	}
	// The chat has its own page; the session page would offer Continue and Abandon.
	if w := f.do("GET", "/sessions/"+id, sid, nil); w.Header().Get("Location") != "/projects/proj/agent" {
		t.Errorf("session page: %d %q", w.Code, w.Header().Get("Location"))
	}
	if w := f.do("GET", "/partials/sessions/"+id, sid, nil); w.Code != http.StatusNotFound {
		t.Errorf("session partial=%d", w.Code)
	}

	// Someone else on the project sees their own empty chat and cannot stop this one.
	other, otherCSRF := f.login(t, "allow-user", config.WebRoleMember)
	if body := getPageBody(t, f.srv, other, "/projects/proj/agent"); strings.Contains(body, "login bug") || !strings.Contains(body, `id="agent-empty"`) {
		t.Error("another person's chat is visible")
	}
	if w := f.do("POST", "/projects/proj/agent/cancel", other, url.Values{"csrf": {otherCSRF}}); !strings.Contains(w.Header().Get("Location"), "err=") {
		t.Error("nothing of theirs is running to cancel")
	}

	if w := post("/new", ""); strings.Contains(w.Header().Get("Location"), "err=") {
		t.Fatalf("new conversation: %q", w.Header().Get("Location"))
	}
	body = getPageBody(t, f.srv, sid, "/projects/proj/agent")
	if !strings.Contains(body, `class="agent-notice"`) || !strings.Contains(body, "fix the login bug") {
		t.Error("the transcript must stay, with a marker where memory restarts")
	}
	assertAuditAction(t, f.srv, audit.ActionProjectAgentMessage, true)
	assertAuditAction(t, f.srv, audit.ActionProjectAgentReset, true)
	if auditContains(t, f.srv, "login bug") {
		t.Error("the audit log holds message text")
	}
}

// A refused message comes back in the composer instead of being lost.
func TestAgentPageKeepsRefusedMessage(t *testing.T) {
	f, _ := agentFixture(t)
	sid, csrf := f.login(t, "member-1", config.WebRoleMember)
	f.srv.startLimiter().AllowN("member-1", startRateMax)
	w := f.do("POST", "/projects/proj/agent", sid, url.Values{"csrf": {csrf}, "prompt": {"a long <careful> message"}})
	body := w.Body.String()
	if w.Code != http.StatusOK || !strings.Contains(body, "rate limit") || !strings.Contains(body, "a long &lt;careful&gt; message</textarea>") {
		t.Fatalf("status=%d body=%s", w.Code, body)
	}
	if f.srv.bot.FindProjectAgent("proj", "member-1") != "" {
		t.Fatal("a refused message created a chat")
	}
}

func TestAgentPageShowsNewestTurnsFirst(t *testing.T) {
	f, _ := agentFixture(t)
	sid, _ := f.login(t, "member-1", config.WebRoleMember)
	if err := f.srv.sessions.Set("w_chat", sessionstore.Entry{Project: "proj", OwnerID: "member-1", SessionKind: sessionstore.SessionKindProjectAgent}); err != nil {
		t.Fatal(err)
	}
	for i := range agentTurnsShown + 5 {
		if err := f.srv.history.Append("w_chat", history.Turn{Project: "proj", Prompt: fmt.Sprintf("message-%02d.", i), Response: "ok"}); err != nil {
			t.Fatal(err)
		}
	}
	body := getPageBody(t, f.srv, sid, "/projects/proj/agent")
	if strings.Contains(body, "message-04.") || !strings.Contains(body, "Show 5 older") {
		t.Fatal("the page must stop at the newest turns and say how many it left out")
	}
	if a, b := strings.Index(body, "message-34."), strings.Index(body, "message-05."); a < 0 || b < a {
		t.Fatalf("order: newest at %d, oldest shown at %d", a, b)
	}
	all := getPageBody(t, f.srv, sid, "/projects/proj/agent?all=1")
	if !strings.Contains(all, "message-00.") || !strings.Contains(all, `hx-get="/partials/projects/proj/agent?all=1"`) {
		t.Fatal("all=1 must show everything and keep showing it after a refresh")
	}
}

// A session the agent starts becomes a task of that chat, stays one after its run
// rewrites the entry, and belongs to every chat that worked on it.
func TestAgentTasksFollowStartedSessions(t *testing.T) {
	f, _ := agentFixture(t)
	f.cfg.Model = "grok-4.5"
	chats := map[string]string{"member-1": "w_a", "allow-user": "w_b"}
	for actor, id := range chats {
		if err := f.srv.sessions.Set(id, sessionstore.Entry{Project: "proj", OwnerID: actor, SessionKind: sessionstore.SessionKindProjectAgent}); err != nil {
			t.Fatal(err)
		}
	}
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
	before := f.srv.fpHistory()
	task := call("member-1", usermcp.ToolSessionStart, map[string]any{"prompt": "Fix the login bug", "mode": "investigate"})["sessionId"].(string)
	call("member-1", usermcp.ToolSessionGet, map[string]any{"sessionId": task})
	bot.WaitIdleForTest(f.srv.bot, 10*time.Second)
	if f.srv.fpHistory() == before {
		t.Error("a new task must refresh the page")
	}
	call("allow-user", usermcp.ToolSessionGet, map[string]any{"sessionId": task})
	if n := len(f.srv.bot.ProjectAgentTasks("w_b")); n != 0 {
		t.Fatalf("reading a session made it a task: %d", n)
	}
	call("allow-user", usermcp.ToolSessionContinue, map[string]any{"sessionId": task, "prompt": "add tests"})
	bot.WaitIdleForTest(f.srv.bot, 10*time.Second)

	for actor, id := range chats {
		tasks := f.srv.bot.ProjectAgentTasks(id)
		if len(tasks) != 1 || tasks[0].ThreadID != task {
			t.Errorf("%s: tasks=%+v", actor, tasks)
		}
		sid, _ := f.login(t, actor, config.WebRoleMember)
		if body := getPageBody(t, f.srv, sid, "/partials/projects/proj/agent/tasks"); !strings.Contains(body, "Fix the login bug") ||
			!strings.Contains(body, "/sessions/"+task+"?project=proj&amp;back=%2Fprojects%2Fproj%2Fagent") {
			t.Errorf("%s: task card missing: %s", actor, body)
		}
	}
	for name := range projectAgentStarts {
		if _, ok := projectAgentTools[name]; !ok {
			t.Errorf("%s starts tasks but is not offered", name)
		}
	}
	if _, label, ok := resolveBackLink("/projects/proj/agent"); !ok || label != "Agent" {
		t.Errorf("back link: %q %v", label, ok)
	}
}

func TestAgentPageReportIsNotAMessage(t *testing.T) {
	f := projectAgentFixture(t)
	sid, _ := f.login(t, "member-1", config.WebRoleMember)
	if err := f.srv.history.Append("w_mine", history.Turn{Project: "proj", Status: "done", RunKind: bot.RunKindReport, Prompt: "Session w_here finished", Response: "Login works again."}); err != nil {
		t.Fatal(err)
	}
	body := f.do("GET", "/projects/proj/agent", sid, nil).Body.String()
	if !strings.Contains(body, "Login works again.") || strings.Contains(body, "Session w_here finished") {
		t.Errorf("the report is missing, or its prompt is shown as a message")
	}
}
