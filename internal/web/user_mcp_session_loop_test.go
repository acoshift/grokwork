package web

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/acoshift/grokwork/internal/audit"
	"github.com/acoshift/grokwork/internal/bot"
	"github.com/acoshift/grokwork/internal/config"
	"github.com/acoshift/grokwork/internal/history"
	"github.com/acoshift/grokwork/internal/sessionstore"
	"github.com/acoshift/grokwork/internal/usermcp"
)

var waitMember = userMCPPrincipal{ActorID: "member-1", DisplayName: "Member", Role: config.WebRoleMember}

type waitResult struct {
	out  map[string]any
	err  error
	took time.Duration
}

// waitAsync starts a wait in the current synctest bubble.
func waitAsync(ctx context.Context, srv *Server, args map[string]any) <-chan waitResult {
	ch := make(chan waitResult, 1)
	start := time.Now()
	go func() {
		out, err := srv.userMCPSessionWait(ctx, waitMember, args)
		ch <- waitResult{out, err, time.Since(start)}
	}()
	return ch
}

func waitFixture(t *testing.T) *authFixture {
	t.Helper()
	f := projectAgentFixture(t)
	enableUserMCP(t, f.cfg)
	return f
}

func seedWaitRun(t *testing.T, srv *Server, id string) {
	t.Helper()
	if err := bot.SeedActiveRunForTest(srv.bot, id, "proj", "go", ""); err != nil {
		t.Fatal(err)
	}
}

func ask(t *testing.T, srv *Server, id string, q sessionstore.OpenQuestion) {
	t.Helper()
	if _, ok, err := srv.sessions.Patch(id, func(e *sessionstore.Entry) { e.OpenQuestions = []sessionstore.OpenQuestion{q} }); err != nil || !ok {
		t.Fatal(ok, err)
	}
}

func TestSessionWaitReasons(t *testing.T) {
	f := waitFixture(t)
	synctest.Test(t, func(t *testing.T) {
		args := map[string]any{"sessionId": "w_here"}
		q := sessionstore.OpenQuestion{ID: "q1", Text: "Ship?", Status: "open", AskedAt: "a", Options: []string{"Yes", "No"}}

		if r := <-waitAsync(t.Context(), f.srv, args); r.err != nil || r.out["reason"] != "idle" || r.took != 0 {
			t.Errorf("already idle: %+v", r)
		}

		seedWaitRun(t, f.srv, "w_here")
		if r := <-waitAsync(t.Context(), f.srv, args); r.err != nil || r.out["reason"] != "timeout" || r.out["running"] != true || r.took != 45*time.Second {
			t.Errorf("default timeout: %+v", r)
		}
		if r := <-waitAsync(t.Context(), f.srv, map[string]any{"sessionId": "w_here", "timeoutSeconds": 9999.0}); r.out["reason"] != "timeout" || r.took != 300*time.Second {
			t.Errorf("capped timeout: %+v", r)
		}
		if r := <-waitAsync(t.Context(), f.srv, map[string]any{"sessionId": "w_here", "timeoutSeconds": 0.0}); r.out["reason"] != "timeout" || r.took != 0 {
			t.Errorf("zero timeout: %+v", r)
		}

		ch := waitAsync(t.Context(), f.srv, args)
		time.Sleep(5500 * time.Millisecond)
		ask(t, f.srv, "w_here", q)
		if r := <-ch; r.err != nil || r.out["reason"] != "question" || r.out["openQuestionCount"] != 1 || r.took != 6*time.Second {
			t.Errorf("new question: %+v", r)
		}
		// The same question does not end the next wait, or the caller would spin.
		if r := <-waitAsync(t.Context(), f.srv, args); r.out["reason"] != "timeout" {
			t.Errorf("known question: %+v", r)
		}
		// The agent asks again under the same id.
		ch = waitAsync(t.Context(), f.srv, args)
		synctest.Wait()
		q.AskedAt = "b"
		ask(t, f.srv, "w_here", q)
		if r := <-ch; r.out["reason"] != "question" {
			t.Errorf("asked again: %+v", r)
		}

		ch = waitAsync(t.Context(), f.srv, args)
		time.Sleep(2500 * time.Millisecond)
		if err := f.srv.history.Append("w_here", history.Turn{Project: "proj", Status: "error", Error: "boom"}); err != nil {
			t.Fatal(err)
		}
		bot.FinishRunForTest(f.srv.bot, "w_here")
		r := <-ch
		last, _ := r.out["lastRun"].(map[string]any)
		if r.err != nil || r.out["reason"] != "idle" || r.out["idle"] != true || r.took != 3*time.Second || last["status"] != "error" || last["error"] != "boom" {
			t.Errorf("run ended: %+v", r)
		}
		// Idle with an unanswered question left: do not block, nothing is coming.
		if r := <-waitAsync(t.Context(), f.srv, args); r.out["reason"] != "idle" || r.out["openQuestionCount"] != 1 {
			t.Errorf("idle with a question: %+v", r)
		}
	})
}

func TestSessionWaitEndsEarly(t *testing.T) {
	for name, tc := range map[string]struct {
		do   func(f *authFixture, cancel context.CancelFunc) error
		want string
	}{
		"client gone":     {func(_ *authFixture, cancel context.CancelFunc) error { cancel(); return nil }, "context canceled"},
		"session deleted": {func(f *authFixture, _ context.CancelFunc) error { return f.srv.sessions.Delete("w_here") }, "not found"},
		"project access": {func(f *authFixture, _ context.CancelFunc) error {
			return f.cfg.RemoveProjectAllowedUser("proj", "member-1")
		}, "not found"},
		"feature off":      {func(f *authFixture, _ context.CancelFunc) error { return f.cfg.SetUserMCPEnabled(false) }, "forbidden"},
		"grokwork stopped": {func(f *authFixture, _ context.CancelFunc) error { f.srv.stopping.Store(true); return nil }, "restarting"},
	} {
		t.Run(name, func(t *testing.T) {
			f := waitFixture(t)
			seedWaitRun(t, f.srv, "w_here")
			synctest.Test(t, func(t *testing.T) {
				ctx, cancel := context.WithCancel(t.Context())
				defer cancel()
				ch := waitAsync(ctx, f.srv, map[string]any{"sessionId": "w_here"})
				synctest.Wait()
				if err := tc.do(f, cancel); err != nil {
					t.Fatal(err)
				}
				if r := <-ch; r.err == nil || !strings.Contains(r.err.Error(), tc.want) || r.took > time.Second {
					t.Errorf("%+v, want %q", r, tc.want)
				}
			})
			if n := len(f.srv.mcpWaits.n); n != 0 {
				t.Errorf("%d waits still counted", n)
			}
		})
	}
}

func waitEntry(t *testing.T, srv *Server, id string) sessionstore.Entry {
	t.Helper()
	e, ok := srv.sessions.Get(id)
	if !ok {
		t.Fatalf("no session %s", id)
	}
	return e
}

func TestSessionWaitTokenRevoked(t *testing.T) {
	f := waitFixture(t)
	mintMemberLoginToken(t, f.srv)
	rec := f.srv.loginTokens.ListByOwner("member-1")[0]
	p := waitMember
	p.TokenID = rec.ID
	if _, err := f.srv.userMCPStillAllowed(p); err != nil {
		t.Fatal(err)
	}
	if err := f.srv.loginTokens.Revoke("member-1", rec.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := f.srv.userMCPSessionWait(t.Context(), p, map[string]any{"sessionId": "w_here"}); err != errUserMCPForbidden {
		t.Fatalf("err=%v", err)
	}
}

func TestSessionWaitCapPerActor(t *testing.T) {
	f := waitFixture(t)
	seedWaitRun(t, f.srv, "w_here")
	args := map[string]any{"sessionId": "w_here"}
	synctest.Test(t, func(t *testing.T) {
		var open []<-chan waitResult
		for range userMCPWaitMaxOpen {
			open = append(open, waitAsync(t.Context(), f.srv, args))
		}
		synctest.Wait()
		if r := <-waitAsync(t.Context(), f.srv, args); r.err == nil || !strings.Contains(r.err.Error(), "20 session_wait calls open") {
			t.Errorf("over the cap: %+v", r)
		}
		other := userMCPPrincipal{ActorID: "allow-user", Role: config.WebRoleMember}
		if out, err := f.srv.userMCPSessionWait(t.Context(), other, map[string]any{"sessionId": "w_here", "timeoutSeconds": 1}); err != nil || out["reason"] != "timeout" {
			t.Errorf("another person: %v %v", out, err)
		}
		for _, ch := range open {
			<-ch
		}
		if r := <-waitAsync(t.Context(), f.srv, args); r.err != nil {
			t.Errorf("after they returned: %v", r.err)
		}
	})
	bot.FinishRunForTest(f.srv.bot, "w_here")
}

// While runs are being recovered at startup, one that goes on looks idle.
func TestSessionWaitDuringRecovery(t *testing.T) {
	f := waitFixture(t)
	f.srv.bot.EnableReadyGate()
	synctest.Test(t, func(t *testing.T) {
		if r := <-waitAsync(t.Context(), f.srv, map[string]any{"sessionId": "w_here", "timeoutSeconds": 2}); r.out["reason"] != "timeout" || r.out["idle"] != false {
			t.Errorf("not ready: %+v", r)
		}
		ch := waitAsync(t.Context(), f.srv, map[string]any{"sessionId": "w_here"})
		synctest.Wait()
		f.srv.bot.SetReady(true)
		if r := <-ch; r.out["reason"] != "idle" {
			t.Errorf("ready: %+v", r)
		}
	})
}

func TestSessionWaitArgsAndChats(t *testing.T) {
	f := waitFixture(t)
	token := mintMemberLoginToken(t, f.srv)
	for _, tc := range []struct {
		args map[string]any
		want string
	}{
		{map[string]any{"sessionId": "w_here", "timeoutSeconds": -1}, "timeoutSeconds must be 0 or more"},
		{map[string]any{"sessionId": "w_here", "timeoutSeconds": "soon"}, "timeoutSeconds must be 0 or more"},
		{map[string]any{"sessionId": "w_nope"}, "not found"},
		{map[string]any{}, "not found"},
		{map[string]any{"sessionId": "w_theirs"}, "not found"},
	} {
		if out, isErr, _ := mcpTool(t, f.srv, token, usermcp.ToolSessionWait, tc.args); !isErr || out["error"] != tc.want {
			t.Errorf("%v: %v", tc.args, out)
		}
	}
	if out, isErr, _ := mcpTool(t, f.srv, token, usermcp.ToolSessionWait, map[string]any{"sessionId": "w_mine"}); isErr || out["reason"] != "idle" {
		t.Errorf("own chat: %v", out)
	}
}

// A session is busy from the moment session_start returns until its last queued
// follow-up is done, and that run is in the reply.
func TestSessionWaitThroughQueuedRuns(t *testing.T) {
	f, hold := agentFixture(t)
	enableUserMCP(t, f.cfg)
	f.cfg.Model = "claude-opus-5-6"
	token := mintMemberLoginToken(t, f.srv)
	call := func(name string, args map[string]any) map[string]any {
		t.Helper()
		out, isErr, _ := mcpTool(t, f.srv, token, name, args)
		if isErr {
			t.Fatalf("%s: %v", name, out)
		}
		return out
	}
	if err := os.WriteFile(hold, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	id := call(usermcp.ToolSessionStart, map[string]any{"project": "proj", "prompt": "look", "mode": "investigate"})["sessionId"]
	if out := call(usermcp.ToolSessionWait, map[string]any{"sessionId": id, "timeoutSeconds": 0}); out["reason"] != "timeout" || out["running"] != true || out["lastRun"] != nil {
		t.Fatalf("right after the start: %v", out)
	}
	call(usermcp.ToolSessionContinue, map[string]any{"sessionId": id, "prompt": "more"})
	call(usermcp.ToolSessionContinue, map[string]any{"sessionId": id, "prompt": "and more"})
	time.AfterFunc(50*time.Millisecond, func() { _ = os.Remove(hold) })
	out := call(usermcp.ToolSessionWait, map[string]any{"sessionId": id, "timeoutSeconds": 20})
	last, _ := out["lastRun"].(map[string]any)
	if out["reason"] != "idle" || last["turn"] != 3.0 || last["status"] != "done" {
		t.Fatalf("after the queue: %v", out)
	}
	bot.WaitIdleForTest(f.srv.bot, 5*time.Second)
}

// A read deadline that passed while the handler runs would cancel its context.
// net/http lifts ReadTimeout's once the body is read, and waits depend on that.
func TestSessionWaitOutlivesReadTimeout(t *testing.T) {
	f := waitFixture(t)
	token := mintMemberLoginToken(t, f.srv)
	seedWaitRun(t, f.srv, "w_here")
	defer bot.FinishRunForTest(f.srv.bot, "w_here")
	f.srv.App().Server().ReadTimeout = 200 * time.Millisecond
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	served := make(chan struct{})
	go func() { defer close(served); _ = f.srv.App().Serve(ln) }()
	post := func(body io.Reader) (int, string, error) {
		req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, "http://"+ln.Addr().String()+"/mcp/user", body)
		if err != nil {
			return 0, "", err
		}
		req.Header.Set("Authorization", "Bearer "+token)
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			return 0, "", err
		}
		defer res.Body.Close()
		raw, err := io.ReadAll(res.Body)
		return res.StatusCode, string(raw), err
	}
	wait := func(seconds int) string {
		return fmt.Sprintf(`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"session_wait","arguments":{"sessionId":"w_here","timeoutSeconds":%d}}}`, seconds)
	}
	// Twice, so the second runs on the kept-alive connection.
	for range 2 {
		if code, body, err := post(strings.NewReader(wait(1))); err != nil || code != http.StatusOK || !strings.Contains(body, `\"reason\":\"timeout\"`) {
			t.Fatalf("status=%d err=%v body=%s", code, err, body)
		}
	}
	// A body that never ends is still cut off.
	pr, pw := io.Pipe()
	defer pw.Close()
	go func() { _, _ = pw.Write([]byte(`{"jsonrpc"`)) }()
	start := time.Now()
	if code, body, err := post(pr); err == nil && code == http.StatusOK {
		t.Errorf("slow body: %s", body)
	}
	if took := time.Since(start); took > 5*time.Second {
		t.Errorf("a slow body held the request for %v", took)
	}

	// Shutdown does not wait for an open session_wait.
	done := make(chan string, 1)
	go func() { _, body, _ := post(strings.NewReader(wait(60))); done <- body }()
	for {
		f.srv.mcpWaits.mu.Lock()
		n := len(f.srv.mcpWaits.n)
		f.srv.mcpWaits.mu.Unlock()
		if n > 0 {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	start = time.Now()
	_ = f.srv.Shutdown()
	if took := time.Since(start); took > time.Second {
		t.Errorf("shutdown took %v", took)
	}
	select {
	case body := <-done:
		if !strings.Contains(body, "restarting") {
			t.Errorf("wait during shutdown: %s", body)
		}
	case <-time.After(10 * time.Second):
		t.Error("the wait went on after shutdown")
	}
	<-served
}

func TestSessionAnswer(t *testing.T) {
	f, hold := agentFixture(t)
	enableUserMCP(t, f.cfg)
	enableUserAPI(t, f.cfg)
	f.cfg.Model = "claude-opus-5-6"
	_ = hold
	token := mintMemberLoginToken(t, f.srv)
	q := sessionstore.OpenQuestion{ID: "q1", Text: "Ship?", Status: "open", AskedAt: "a", Options: []string{"Yes", "No"}}
	if err := f.srv.sessions.Set("w_q", sessionstore.Entry{Project: "proj", OwnerID: "member-1", Mode: "investigate", OpenQuestions: []sessionstore.OpenQuestion{q}}); err != nil {
		t.Fatal(err)
	}
	if err := f.srv.sessions.Set("w_mine", sessionstore.Entry{Project: "proj", OwnerID: "member-1", SessionKind: sessionstore.SessionKindProjectAgent}); err != nil {
		t.Fatal(err)
	}
	state := func() sessionstore.OpenQuestion { return waitEntry(t, f.srv, "w_q").OpenQuestions[0] }
	refused := func(name string, args map[string]any, want string) {
		t.Helper()
		args["sessionId"], args["questionId"] = "w_q", "q1"
		if out, isErr, _ := mcpTool(t, f.srv, token, usermcp.ToolSessionAnswer, args); !isErr || !strings.Contains(fmt.Sprint(out["error"]), want) {
			t.Errorf("%s: %v", name, out)
		}
		if got := state(); got.Status != "open" || got.Answer != "" {
			t.Errorf("%s: question=%+v", name, got)
		}
	}
	refused("nothing", map[string]any{}, "answer is required")
	refused("not an option", map[string]any{"answer": "Maybe"}, "unknown option")
	refused("two answers", map[string]any{"answer": "Yes", "optionIndex": 1}, "different options")

	// A start that is refused leaves the question open, for every caller.
	if err := bot.FillQueueForTest(f.srv.bot, "w_q", "proj"); err != nil {
		t.Fatal(err)
	}
	refused("queue full", map[string]any{"answer": "Yes"}, "queue")
	if ev := lastAudit(t, f, audit.ActionSessionStart); ev.OK || ev.Detail["origin"] != "user-mcp-decision" || ev.Detail["source"] != "user-mcp" {
		t.Errorf("audit=%+v", ev)
	}
	if w := userAPIReq(t, f.srv, http.MethodPost, "/api/user/v1/sessions/w_q/questions/q1/answer", token, "", `{"optionIndex":0}`); w.Code == http.StatusOK || state().Status != "open" {
		t.Errorf("user API: status=%d question=%+v", w.Code, state())
	}
	if ev := lastAudit(t, f, audit.ActionSessionStart); ev.OK || ev.Detail["origin"] != "user-api-decision" {
		t.Errorf("audit=%+v", ev)
	}
	bot.FinishRunForTest(f.srv.bot, "w_q")

	args := map[string]any{"sessionId": "w_q", "questionId": "q1", "optionIndex": 1}
	out, err := f.srv.ProjectAgentCall(t.Context(), chatCred("member-1"), usermcp.ToolSessionAnswer, args)
	if res, _ := out.(map[string]any); err != nil || res["answer"] != "No" || res["sessionId"] != "w_q" {
		t.Fatalf("from the chat: %v %v", out, err)
	}
	if got := state(); got.Status != "answered" || got.Answer != "No" {
		t.Errorf("question=%+v", got)
	}
	if ev := lastAudit(t, f, audit.ActionSessionStart); !ev.OK || ev.Detail["origin"] != "project-agent-decision" {
		t.Errorf("audit=%+v", ev)
	}
	if out, isErr, _ := mcpTool(t, f.srv, token, usermcp.ToolSessionAnswer, args); !isErr || out["error"] != "already answered" {
		t.Errorf("twice: %v", out)
	}
	bot.WaitIdleForTest(f.srv.bot, 10*time.Second)
}

func TestSessionGetPagesTurns(t *testing.T) {
	f := waitFixture(t)
	token := mintMemberLoginToken(t, f.srv)
	long := strings.Repeat("ก", 600)
	for i := range 130 {
		turn := history.Turn{Project: "proj", Prompt: fmt.Sprintf("p%d", i+1), Response: "ok"}
		if i == 128 {
			turn.Response = long
		}
		if i == 129 {
			turn.Response, turn.Status = "", "cancelled"
		}
		if err := f.srv.history.Append("w_here", turn); err != nil {
			t.Fatal(err)
		}
	}
	if _, _, err := f.srv.sessions.Patch("w_here", func(e *sessionstore.Entry) {
		e.LastVerify = &sessionstore.LastVerify{Name: "test", LogTail: "log"}
	}); err != nil {
		t.Fatal(err)
	}
	get := func(args map[string]any) (map[string]any, []map[string]any) {
		t.Helper()
		args["sessionId"] = "w_here"
		out, isErr, _ := mcpTool(t, f.srv, token, usermcp.ToolSessionGet, args)
		if isErr {
			t.Fatalf("%v: %v", args, out)
		}
		var turns []map[string]any
		for _, v := range out["turns"].([]any) {
			turns = append(turns, v.(map[string]any))
		}
		if out["turnCount"] != 130.0 {
			t.Errorf("%v: turnCount=%v", args, out["turnCount"])
		}
		return out, turns
	}
	for _, tc := range []struct {
		args        map[string]any
		first, last float64
		n           int
		more        bool
	}{
		{map[string]any{}, 111, 130, 20, true},
		{map[string]any{"turns": 3}, 128, 130, 3, true},
		{map[string]any{"turns": 500}, 31, 130, 100, true},
		{map[string]any{"turns": 0}, 0, 0, 0, true},
		{map[string]any{"turns": 5, "beforeTurn": 11}, 6, 10, 5, true},
		{map[string]any{"beforeTurn": 11}, 1, 10, 10, false},
		{map[string]any{"beforeTurn": 1}, 0, 0, 0, false},
		{map[string]any{"turns": 2, "beforeTurn": 999}, 129, 130, 2, true},
	} {
		out, turns := get(tc.args)
		if len(turns) != tc.n || out["hasMore"] != tc.more || tc.n > 0 && (turns[0]["n"] != tc.first || turns[tc.n-1]["n"] != tc.last) {
			t.Errorf("%v: %d turns, hasMore=%v", tc.args, len(turns), out["hasMore"])
		}
		// The transcript belongs to the newest turn only.
		if _, ok := out["transcript"]; ok != (tc.last == 130) {
			t.Errorf("%v: transcript present=%v", tc.args, ok)
		}
	}
	out, turns := get(map[string]any{})
	if _, ok := turns[18]["truncated"]; ok || turns[18]["response"] != long || out["lastVerify"].(map[string]any)["logTail"] != "log" {
		t.Error("the default reply was cut")
	}
	out, turns = get(map[string]any{"turns": 2, "compact": true})
	if got := turns[0]["response"].(string); turns[0]["truncated"] != true || turns[1]["truncated"] != false || len([]rune(got)) > 520 || !strings.HasPrefix(long, got[:500*3]) {
		t.Errorf("compact turns=%v", turns)
	}
	if _, ok := out["transcript"]; ok || out["lastVerify"].(map[string]any)["logTail"] != nil {
		t.Errorf("compact kept a log: %v", out["lastVerify"])
	}
	for _, bad := range []map[string]any{{"turns": -1}, {"turns": "x"}, {"beforeTurn": 0}, {"beforeTurn": -3}} {
		bad["sessionId"] = "w_here"
		if out, isErr, _ := mcpTool(t, f.srv, token, usermcp.ToolSessionGet, bad); !isErr {
			t.Errorf("%v: accepted", bad)
		} else if !strings.Contains(fmt.Sprint(out["error"]), "or more") {
			t.Errorf("%v: %v", bad, out)
		}
	}
}

func TestSessionStatusLastRun(t *testing.T) {
	f := waitFixture(t)
	token := mintMemberLoginToken(t, f.srv)
	status := func() map[string]any {
		t.Helper()
		out, isErr, _ := mcpTool(t, f.srv, token, usermcp.ToolSessionStatus, map[string]any{"sessionId": "w_mine"})
		if isErr {
			t.Fatal(out)
		}
		return out
	}
	if out := status(); out["lastRun"] != nil {
		t.Errorf("before the first run: %v", out)
	}
	for _, turn := range []history.Turn{
		{RunKind: "chat", Status: "done"},
		{RunKind: "chat", Status: "error", Error: "Reached max turns before a final reply", Elapsed: "12s", At: "2026-01-02T03:04:05Z"},
		{RunKind: bot.RunKindNotice, Response: "A session finished."},
	} {
		turn.Project = "proj"
		if err := f.srv.history.Append("w_mine", turn); err != nil {
			t.Fatal(err)
		}
	}
	reads := f.srv.history.GetCalls()
	got, _ := json.Marshal(status()["lastRun"])
	if want := []byte(`{"at":"2026-01-02T03:04:05Z","elapsed":"12s","error":"Reached max turns before a final reply","kind":"chat","status":"error","turn":2}`); !bytes.Equal(got, want) {
		t.Errorf("lastRun=%s", got)
	}
	if n := f.srv.history.GetCalls() - reads; n != 1 {
		t.Errorf("one status read the history %d times", n)
	}
	seedWaitRun(t, f.srv, "w_mine")
	if out := status(); out["running"] != true || out["lastRun"].(map[string]any)["turn"] != 2.0 {
		t.Errorf("while the next run goes: %v", out)
	}
	bot.FinishRunForTest(f.srv.bot, "w_mine")
}
