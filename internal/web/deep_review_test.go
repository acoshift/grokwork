package web

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/acoshift/grokwork/internal/agentauth"
	"github.com/acoshift/grokwork/internal/audit"
	"github.com/acoshift/grokwork/internal/bot"
	"github.com/acoshift/grokwork/internal/config"
	"github.com/acoshift/grokwork/internal/sessionstore"
	"github.com/acoshift/grokwork/internal/usermcp"
)

const deepHead = "1111111111111111111111111111111111111111"

type deepFixture struct {
	*authFixture
	hold, reply string
	// head is the newest commit as GitHub tells it.
	head string
	// comments are what went to GitHub.
	comments chan string
}

func (d *deepFixture) replies(t *testing.T, text string) {
	t.Helper()
	raw, err := json.Marshal(map[string]any{"type": "result", "subtype": "success", "session_id": "sess-a", "result": text, "num_turns": 1, "usage": map[string]int{"input_tokens": 3, "output_tokens": 3}})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(d.reply, append(raw, '\n'), 0o600); err != nil {
		t.Fatal(err)
	}
}

func (d *deepFixture) holdAgent(t *testing.T) {
	t.Helper()
	if err := os.WriteFile(d.hold, nil, 0o600); err != nil {
		t.Fatal(err)
	}
}

func deepReviewFixture(t *testing.T) *deepFixture {
	t.Helper()
	f, hold := agentFixture(t)
	enableUserMCP(t, f.cfg)
	d := &deepFixture{authFixture: f, hold: hold, head: deepHead, comments: make(chan string, 10)}
	dir := t.TempDir()
	d.reply = filepath.Join(dir, "reply")
	script := "#!/bin/sh\ncat >/dev/null\nwhile [ -e '" + hold + "' ]; do sleep 0.02; done\n" +
		`echo '{"type":"system","subtype":"init","session_id":"sess-a"}'` + "\ncat '" + d.reply + "'\n"
	f.cfg.ClaudeBin = filepath.Join(dir, "claude")
	if err := os.WriteFile(f.cfg.ClaudeBin, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	f.cfg.Model = "claude-opus-5-6"
	f.srv.ghRunner = func(_ context.Context, _, _ string, args ...string) ([]byte, error) {
		if strings.Contains(strings.Join(args, " "), "pr view") {
			return []byte(`{"number":9,"url":"https://github.com/acme/app/pull/9","title":"Refund once","state":"OPEN","headRefOid":"` + d.head + `","headRefName":"feat","baseRefName":"main"}`), nil
		}
		return []byte("{}"), nil
	}
	f.srv.bot.SetGHRunner(func(_ context.Context, _, _ string, args ...string) ([]byte, error) {
		if joined := strings.Join(args, " "); strings.Contains(joined, "comment") {
			d.comments <- joined
			return []byte("https://github.com/acme/app/pull/9#issuecomment-5\n"), nil
		}
		return []byte("{}"), nil
	})
	d.replies(t, "I read it.\n\n```review-findings\n"+`{"summary":"Refunds can repeat.","findings":[{"severity":"critical","file":"pay/refund.go","line":3,"title":"Pays twice","detail":"No lock."}],"notCovered":"The worker."}`+"\n```")
	t.Cleanup(func() { _ = os.Remove(hold); bot.WaitIdleForTest(f.srv.bot, 5*time.Second) })
	return d
}

// An agent starts a deep review, waits for it, and has the findings with that one answer.
func TestUserMCPDeepReview(t *testing.T) {
	d := deepReviewFixture(t)
	token := mintMemberLoginToken(t, d.srv)
	reader := readOnlyToken(t, d.srv, "member-1")
	call := func(bearer, name string, args map[string]any) map[string]any {
		t.Helper()
		out, isErr, _ := mcpTool(t, d.srv, bearer, name, args)
		if isErr {
			t.Fatalf("%s: %v", name, out)
		}
		return out
	}
	pr := map[string]any{"owner": "acme", "repo": "app", "number": 9, "project": "proj"}
	m := func(v any) map[string]any { out, _ := v.(map[string]any); return out }

	d.holdAgent(t)
	started := call(token, usermcp.ToolPRAgentReview, pr)
	id, _ := started["sessionId"].(string)
	if id == "" || started["alreadyRunning"] != false || m(started["deepReview"])["state"] != "running" {
		t.Fatalf("start: %v", started)
	}
	if again := call(token, usermcp.ToolPRAgentReview, pr); again["sessionId"] != id || again["alreadyRunning"] != true {
		t.Fatalf("second start: %v", again)
	}
	out := call(token, usermcp.ToolSessionWait, map[string]any{"sessionId": id, "timeoutSeconds": 0})
	if got := m(out["deepReview"]); out["reason"] != "timeout" || got["state"] != "running" || got["findings"] != nil {
		t.Fatalf("early: %v", out)
	}
	time.AfterFunc(50*time.Millisecond, func() { _ = os.Remove(d.hold) })
	out = call(token, usermcp.ToolSessionWait, map[string]any{"sessionId": id, "timeoutSeconds": 20})
	check := func(where string, got map[string]any) {
		t.Helper()
		findings, _ := got["findings"].([]any)
		if got["state"] != "done" || got["headSha"] != deepHead || got["old"] != false || got["summary"] != "Refunds can repeat." || len(findings) != 1 || got["notCovered"] != "The worker." ||
			got["commentUrl"] != "https://github.com/acme/app/pull/9#issuecomment-5" {
			t.Fatalf("%s: %v", where, got)
		}
		if f := m(findings[0]); f["severity"] != "critical" || f["file"] != "pay/refund.go" || f["line"] != 3.0 || f["title"] != "Pays twice" || f["detail"] != "No lock." {
			t.Fatalf("%s: %v", where, f)
		}
	}
	if out["reason"] != "idle" {
		t.Fatalf("wait: %v", out)
	}
	check("session_wait", m(out["deepReview"]))
	if len(d.comments) != 1 {
		t.Fatalf("%d comments", len(d.comments))
	}

	// Everything that reads has it, with a token that may only read too.
	check("session_get", m(call(reader, usermcp.ToolSessionGet, map[string]any{"sessionId": id})["deepReview"]))
	check("session_status", m(call(reader, usermcp.ToolSessionStatus, map[string]any{"sessionId": id})["deepReview"]))
	check("pr_get", m(m(call(reader, usermcp.ToolPRGet, pr)["deepReview"])["result"]))
	if out, isErr, _ := mcpTool(t, d.srv, reader, usermcp.ToolPRAgentReview, pr); !isErr {
		t.Fatalf("a read-only token started one: %v", out)
	}

	// The next one fails. The result before it stays, and says that it is old.
	d.head = strings.Repeat("2", 40)
	d.replies(t, "All good.")
	d.holdAgent(t)
	second := call(token, usermcp.ToolPRAgentReview, pr)["sessionId"]
	now := m(call(reader, usermcp.ToolPRGet, pr)["deepReview"])
	if m(now["run"])["state"] != "running" || m(now["run"])["old"] != false || m(now["result"])["old"] != true || m(now["result"])["sessionId"] != id {
		t.Fatalf("while the second runs: %v", now)
	}
	_ = os.Remove(d.hold)
	out = call(token, usermcp.ToolSessionWait, map[string]any{"sessionId": second, "timeoutSeconds": 20})
	if got := m(out["deepReview"]); got["state"] != "failed" || got["error"] != "the review ended without a result" || got["findings"] != nil {
		t.Fatalf("failed: %v", got)
	}
	now = m(call(reader, usermcp.ToolPRGet, pr)["deepReview"])
	if m(now["run"])["state"] != "failed" || m(now["result"])["sessionId"] != id {
		t.Fatalf("after the second: %v", now)
	}

	// Stopped, which says by whom.
	d.holdAgent(t)
	third := call(token, usermcp.ToolPRAgentReview, pr)["sessionId"]
	call(token, usermcp.ToolSessionCancel, map[string]any{"sessionId": third})
	out = call(token, usermcp.ToolSessionWait, map[string]any{"sessionId": third, "timeoutSeconds": 20})
	if got := m(out["deepReview"]); got["state"] != "stopped" || got["stoppedBy"] == "" {
		t.Fatalf("stopped: %v", got)
	}

	// Findings about an older commit are not sent to anybody.
	fix := map[string]any{"owner": "acme", "repo": "app", "number": 9, "project": "proj", "review": "deep"}
	if out, isErr, _ := mcpTool(t, d.srv, token, usermcp.ToolPRFixFindings, fix); !isErr || !strings.Contains(out["error"].(string), "earlier commit") {
		t.Fatalf("fix: %v", out)
	}
	d.head = deepHead
	fixed := call(token, usermcp.ToolPRFixFindings, fix)["sessionId"]
	if got := m(m(call(reader, usermcp.ToolPRGet, pr)["deepReview"])["result"]); got["fixSession"] != fixed || fixed == "" {
		t.Fatalf("fix session: %v", got)
	}
	fix["review"] = "both"
	if _, isErr, _ := mcpTool(t, d.srv, token, usermcp.ToolPRFixFindings, fix); !isErr {
		t.Fatal("took an unknown review")
	}
}

// People see a review on its pull request and in no list of sessions, but whoever has its
// id can open it.
func TestDeepReviewIsInNoList(t *testing.T) {
	d := deepReviewFixture(t)
	c := webAPIAs(t, d.srv, "member-1", config.WebRoleMember)
	d.holdAgent(t)
	id := c.post(t, apiPR+"/agent-review", map[string]any{"project": "proj"}).want(t, http.StatusOK).str("sessionId")
	absent := func(when string) {
		t.Helper()
		for _, path := range []string{"/sessions?project=proj", "/projects/proj/dashboard", "/projects", "/today", "/search?q=Refund", "/projects/proj/mentions", "/projects/proj"} {
			got := c.get(t, path)
			if got.code != http.StatusOK {
				if got.code == http.StatusNotFound {
					continue
				}
				t.Fatalf("%s: %d", path, got.code)
			}
			if strings.Contains(got.raw, id) {
				t.Errorf("%s: %s shows the review", when, path)
			}
		}
	}
	absent("running")
	row := c.get(t, "/ship?project=proj").want(t, http.StatusOK).rows("rows")
	if len(row) != 1 || row[0]["imported"] != true || row[0]["running"] != false || row[0]["deepReview"] == nil || row[0]["sessionId"] == id {
		t.Fatalf("ship: %v", row)
	}
	_ = os.Remove(d.hold)
	bot.WaitIdleForTest(d.srv.bot, 5*time.Second)
	absent("done")
	if got := c.get(t, "/sessions/"+id).want(t, http.StatusOK); got.body["deepReview"] == nil {
		t.Fatalf("session: %s", got.raw)
	}
	spent := c.get(t, "/spend").want(t, http.StatusOK).rows("bySession")
	if i := slices.IndexFunc(spent, func(r map[string]any) bool { return r["key"] == id }); i < 0 || spent[i]["label"] != "Deep review of acme/app#9" || spent[i]["url"] != "/prs/acme/app/9?project=proj" {
		t.Fatalf("spend: %v", spent)
	}
	wantAuditRow(t, c, audit.ActionPRReviewStart, true)

	// Somebody outside the project gets the answer of one that does not exist.
	d.cfg.WebAuth.MemberDiscordIDs = append(d.cfg.WebAuth.MemberDiscordIDs, "outsider")
	out := webAPIAs(t, d.srv, "outsider", config.WebRoleMember)
	if got := out.get(t, "/sessions/"+id); got.code != http.StatusNotFound {
		t.Fatalf("outside: %d %s", got.code, got.raw)
	}
}

// A chat reads results in every mode, and starts one only when its person may.
func TestProjectAgentReadsDeepReviews(t *testing.T) {
	d := deepReviewFixture(t)
	token := mintMemberLoginToken(t, d.srv)
	pr := map[string]any{"owner": "acme", "repo": "app", "number": 9}
	id := ""
	if out, isErr, _ := mcpTool(t, d.srv, token, usermcp.ToolPRAgentReview, map[string]any{"owner": "acme", "repo": "app", "number": 9, "project": "proj"}); isErr {
		t.Fatal(out)
	} else {
		id = out["sessionId"].(string)
	}
	bot.WaitIdleForTest(d.srv.bot, 5*time.Second)
	for actor, cred := range map[string]agentauth.Cred{
		"viewer-1": chatCred("viewer-1"), // an operator, who only asks questions
		"member-1": {ThreadID: "w_mine", Project: "proj", ActorID: "member-1", Caps: agentauth.Caps{ProjectAgent: true, ProjectAgentReadOnly: true}},
	} {
		if err := d.srv.sessions.Set("w_mine", sessionstore.Entry{Project: "proj", OwnerID: actor, SessionKind: sessionstore.SessionKindProjectAgent}); err != nil {
			t.Fatal(err)
		}
		for name, args := range map[string]map[string]any{usermcp.ToolPRGet: pr, usermcp.ToolSessionGet: {"sessionId": id}} {
			out, err := d.srv.ProjectAgentCall(t.Context(), cred, name, args)
			if err != nil {
				t.Fatalf("%s %s: %v", actor, name, err)
			}
			if raw, _ := json.Marshal(out); !strings.Contains(string(raw), "Refunds can repeat.") {
				t.Errorf("%s %s: %s", actor, name, raw)
			}
		}
		if _, err := d.srv.ProjectAgentCall(t.Context(), cred, usermcp.ToolPRAgentReview, pr); err == nil {
			t.Errorf("%s started one", actor)
		}
	}
}
