package web

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/acoshift/grokwork/internal/audit"
	"github.com/acoshift/grokwork/internal/bot"
	"github.com/acoshift/grokwork/internal/config"
	"github.com/acoshift/grokwork/internal/ghpr"
	"github.com/acoshift/grokwork/internal/sessionstore"
)

const issuesAPI = "/projects/proj/issues"

// startReply is what every route that starts a session answers.
type startReply struct {
	SessionID string `json:"sessionId"`
	Created   bool   `json:"created"`
}

func started(r webReply) startReply {
	r.t.Helper()
	var out startReply
	r.want(http.StatusOK).json(&out)
	if out.SessionID == "" {
		r.t.Fatalf("%s: no session id in %s", r.call, r.Body)
	}
	return out
}

func mustSession(t *testing.T, srv *Server, id string) sessionstore.Entry {
	t.Helper()
	e, ok := srv.sessions.Get(id)
	if !ok {
		t.Fatalf("no session %q", id)
	}
	return e
}

func boundIssue(t *testing.T, srv *Server, thread string, number int, label string) {
	t.Helper()
	e := sessionstore.Entry{Project: "proj", Origin: "web", Goal: "work of " + thread, Label: label}
	e.UpsertIssue(sessionstore.TrackedIssue{Owner: "acme", Repo: "app", Number: number, Keyword: sessionstore.IssueKeywordFixes})
	if err := srv.sessions.Set(thread, e); err != nil {
		t.Fatal(err)
	}
}

// setIssueBody makes gh answer every issue view with this body, and returns the
// bodies gh was asked to write back.
func setIssueBody(t *testing.T, srv *Server, body string) *[]string {
	t.Helper()
	var edits []string
	var run ghpr.Runner = func(_ context.Context, _, _ string, args ...string) ([]byte, error) {
		switch joined := strings.Join(args, " "); {
		case strings.Contains(joined, "issue view"):
			number := 0
			for i, a := range args {
				if a == "view" && i+1 < len(args) {
					fmt.Sscan(args[i+1], &number)
				}
			}
			return json.Marshal(map[string]any{
				"number": number, "url": fmt.Sprintf("https://github.com/acme/app/issues/%d", number),
				"title": fmt.Sprintf("Issue %d", number), "state": "OPEN", "body": body,
				"author": map[string]string{"login": "a"}, "labels": []any{}, "comments": []any{},
			})
		case strings.Contains(joined, "issue edit"):
			for i, a := range args {
				if a == "--body-file" && i+1 < len(args) {
					raw, err := os.ReadFile(args[i+1])
					if err != nil {
						return nil, err
					}
					edits = append(edits, string(raw))
				}
			}
		}
		return []byte("{}"), nil
	}
	srv.ghRunner = run
	srv.bot.SetGHRunner(run)
	return &edits
}

func TestIssuesAPIFixStartsASession(t *testing.T) {
	srv, _, b := fixEnabledServer(t)
	c := signIn(t, srv, "member-1", config.WebRoleMember)
	got := started(c.post(issuesAPI+"/42/fix", map[string]any{"owner": "acme", "repo": "app"}))
	if got.SessionID != "th-web-1" || !got.Created {
		t.Fatalf("start = %+v", got)
	}
	bot.WaitIdleForTest(b, 5*time.Second)
	e := mustSession(t, srv, got.SessionID)
	if len(e.Issues) != 1 || e.Issues[0].Number != 42 || e.OwnerID != "member-1" {
		t.Fatalf("session = %+v", e)
	}
	th, err := srv.history.Get(got.SessionID)
	if err != nil || len(th.Turns) == 0 {
		t.Fatalf("no turn: %v", err)
	}
	for _, want := range []string{"acme/app#42", "Do not merge"} {
		if !strings.Contains(th.Turns[0].Prompt, want) {
			t.Fatalf("prompt has no %q: %q", want, th.Turns[0].Prompt)
		}
	}
	if ev := lastAuditRow(t, srv, audit.ActionSessionStart, true); ev.Actor != "member-1" {
		t.Fatalf("audit = %+v", ev)
	}
}

func TestIssuesAPIFixRefusals(t *testing.T) {
	srv, cfg, b := fixEnabledServer(t)
	spy := &bot.FakeThreadAPI{NextTh: "nope"}
	bot.SetThreadAPIForTest(b, spy)
	body := map[string]any{"owner": "acme", "repo": "app", "numbers": []int{42}}
	writes := []string{"/42/fix", "/42/implement", "/42/plan", "/42/items/start", "/fix"}

	viewer := signIn(t, srv, "viewer-1", config.WebRoleViewer)
	member := signIn(t, srv, "member-1", config.WebRoleMember)
	for _, path := range writes {
		viewer.post(issuesAPI+path, body).want(http.StatusForbidden)
		lastAuditRow(t, srv, audit.ActionAccessDeny, false)
		// A repo the project does not list is not a way into it.
		if r := member.post(issuesAPI+path, map[string]any{"owner": "evil", "repo": "other", "numbers": []int{42}}); r.Code == http.StatusOK {
			t.Fatalf("%s accepted another repo", path)
		}
	}
	cfg.WebAuth.Features.StartSessions = false
	for _, path := range writes {
		member.post(issuesAPI+path, body).want(http.StatusNotFound)
	}
	if spy.StartCount() != 0 || srv.sessions.Count() != 0 {
		t.Fatalf("a refused start made %d threads, %d sessions", spy.StartCount(), srv.sessions.Count())
	}
}

func TestIssuesAPIFixReusesOrAsks(t *testing.T) {
	srv, _, b := fixEnabledServer(t)
	t.Cleanup(func() { bot.WaitIdleForTest(b, 5*time.Second) })
	boundIssue(t, srv, "exist-th", 42, "")
	boundIssue(t, srv, "h1", 7, "")
	boundIssue(t, srv, "h2", 7, "")
	spy := &bot.FakeThreadAPI{NextTh: "nope"}
	bot.SetThreadAPIForTest(b, spy)
	c := signIn(t, srv, "member-1", config.WebRoleMember)
	args := map[string]any{"owner": "acme", "repo": "app"}

	if got := started(c.post(issuesAPI+"/42/fix", args)); got.SessionID != "exist-th" || got.Created {
		t.Fatalf("one bound session must be reused: %+v", got)
	}
	// Two sessions fit: the person picks, nothing starts.
	c.post(issuesAPI+"/7/fix", args).want(http.StatusBadRequest, "pick one")
	if spy.StartCount() != 0 {
		t.Fatalf("made %d threads", spy.StartCount())
	}
	if th, err := srv.history.Get("h1"); err == nil && len(th.Turns) > 0 {
		t.Fatal("the picker enqueued a run")
	}
	args["threadId"] = "h2"
	if got := started(c.post(issuesAPI+"/7/fix", args)); got.SessionID != "h2" {
		t.Fatalf("picked h2, got %+v", got)
	}
}

func TestIssuesAPIFixWithoutDiscord(t *testing.T) {
	srv, _, b := fixEnabledServer(t)
	t.Cleanup(func() { bot.WaitIdleForTest(b, 5*time.Second) })
	bot.SetThreadAPIForTest(b, nil)
	got := started(signIn(t, srv, "member-1", config.WebRoleMember).
		post(issuesAPI+"/99/fix", map[string]any{"owner": "acme", "repo": "app"}))
	if !strings.HasPrefix(got.SessionID, "w_") {
		t.Fatalf("session = %q, want a web session", got.SessionID)
	}
}

func TestIssuesAPIFixQueueFull(t *testing.T) {
	srv, _, b := fixEnabledServer(t)
	boundIssue(t, srv, "qf", 3, "")
	if err := bot.FillQueueForTest(b, "qf", "proj"); err != nil {
		t.Fatal(err)
	}
	signIn(t, srv, "member-1", config.WebRoleMember).
		post(issuesAPI+"/3/fix", map[string]any{"owner": "acme", "repo": "app"}).
		want(http.StatusBadRequest, "queue")
	lastAuditRow(t, srv, audit.ActionSessionStart, false)
}

// A bulk fix spends one start per issue, so it cannot get round the limit.
func TestIssuesAPIStartRateLimit(t *testing.T) {
	srv, _, b := fixEnabledServer(t)
	t.Cleanup(func() { bot.WaitIdleForTest(b, 5*time.Second) })
	setIssueBody(t, srv, "body")
	spy := &bot.FakeThreadAPI{NextMsg: "m1", NextTh: "budget-th"}
	bot.SetThreadAPIForTest(b, spy)
	srv.startLimit = newStartRateLimiter(6, time.Minute)
	c := signIn(t, srv, "admin-1", config.WebRoleAdmin)
	args := func(numbers ...int) map[string]any {
		return map[string]any{"owner": "acme", "repo": "app", "numbers": numbers}
	}
	c.post(issuesAPI+"/fix", args(1, 2, 3, 4, 5)).want(http.StatusOK)
	c.post(issuesAPI+"/fix", args(6, 7)).want(http.StatusTooManyRequests, "rate_limited")
	c.post(issuesAPI+"/6/fix", args()).want(http.StatusOK)
	c.post(issuesAPI+"/7/fix", args()).want(http.StatusTooManyRequests, "rate_limited")
	if spy.StartCount() != 6 {
		t.Fatalf("made %d threads, want 6", spy.StartCount())
	}
}

func TestIssuesAPIBulkFix(t *testing.T) {
	srv, cfg, b := fixEnabledServer(t)
	setIssueBody(t, srv, "body")
	setAgentSettingsKeepBins(t, cfg, config.AgentSettings{Model: "grok-4.5-high"})
	boundIssue(t, srv, "exist-bind", 5, "")
	spy := &bot.FakeThreadAPI{NextMsg: "m1", NextTh: "bulk"}
	bot.SetThreadAPIForTest(b, spy)
	c := signIn(t, srv, "member-1", config.WebRoleMember)
	c.post(issuesAPI+"/fix", map[string]any{
		"owner": "acme", "repo": "app", "numbers": []int{1, 2, 3, 4, 5, 6, 7, 8, 9, 10}, "model": "claude-opus-5-high",
	}).want(http.StatusOK)
	if spy.StartCount() != 10 {
		t.Fatalf("made %d threads, want one per issue", spy.StartCount())
	}
	bot.WaitIdleForTest(b, 5*time.Second)
	seen := map[int]bool{}
	for i := range 10 {
		id := "bulk"
		if i > 0 {
			id = fmt.Sprintf("bulk-%d", i+1)
		}
		e := mustSession(t, srv, id)
		if len(e.Issues) != 1 || e.Issues[0].Keyword != sessionstore.IssueKeywordFixes || e.Model != "claude-opus-5-high" || e.Agent != "claude" {
			t.Fatalf("%s = %+v", id, e)
		}
		seen[e.Issues[0].Number] = true
	}
	if len(seen) != 10 {
		t.Fatalf("issues = %v", seen)
	}
}

// Choosing a model costs money, so it needs a builder; the default does not.
func TestIssuesAPIModelChoiceNeedsABuilder(t *testing.T) {
	srv, cfg, b := fixEnabledServer(t)
	setIssueBody(t, srv, "body")
	setAgentSettingsKeepBins(t, cfg, config.AgentSettings{Model: "grok-4.5-high", ReviewModel: "grok-4.5-high"})
	setCapability(t, cfg, "proj", "member-1", "investigator")
	c := signIn(t, srv, "member-1", config.WebRoleMember)
	args := map[string]any{"owner": "acme", "repo": "app", "numbers": []int{42}, "model": "claude-opus-5-high"}
	for _, path := range []string{"/42/plan", "/42/fix", "/fix"} {
		c.post(issuesAPI+path, args).want(http.StatusBadRequest)
		lastAuditRow(t, srv, audit.ActionSessionStart, false)
	}
	if n := srv.sessions.Count(); n != 0 {
		t.Fatalf("%d sessions after refusals", n)
	}

	setCapability(t, cfg, "proj", "member-1", "builder")
	got := started(c.post(issuesAPI+"/42/plan", args))
	bot.WaitIdleForTest(b, 5*time.Second)
	if e := mustSession(t, srv, got.SessionID); e.Model != "claude-opus-5-high" || e.Agent != "claude" {
		t.Fatalf("agent=%q model=%q", e.Agent, e.Model)
	}
}

func TestIssuesAPIPlanDoesNotBindTheIssue(t *testing.T) {
	srv, _, b := fixEnabledServer(t)
	t.Cleanup(func() { bot.WaitIdleForTest(b, 5*time.Second) })
	got := started(signIn(t, srv, "member-1", config.WebRoleMember).
		post(issuesAPI+"/42/plan", map[string]any{"owner": "acme", "repo": "app"}))
	if e := mustSession(t, srv, got.SessionID); !strings.HasPrefix(e.Goal, "Plan ") || len(e.Issues) != 0 {
		t.Fatalf("goal=%q issues=%+v", e.Goal, e.Issues)
	}
	lastAuditRow(t, srv, audit.ActionSessionStart, true)
}

func TestIssuesAPIImplement(t *testing.T) {
	srv, cfg, b := fixEnabledServer(t)
	setAgentSettingsKeepBins(t, cfg, config.AgentSettings{Model: "grok-4.5-high"})
	c := signIn(t, srv, "member-1", config.WebRoleMember)
	args := map[string]any{"owner": "acme", "repo": "app", "forceNew": true, "model": "claude-opus-5-high"}

	setIssueViewLabels(t, srv, `[{"name":"bug"}]`)
	c.post(issuesAPI+"/42/implement", args).want(http.StatusBadRequest, "plan")

	setIssueViewLabels(t, srv, `[{"name":"plan"}]`)
	var opts bot.StartTaskOpts
	bot.SetStartTaskHookForTest(b, func(o bot.StartTaskOpts) { opts = o })
	got := started(c.post(issuesAPI+"/42/implement", args))
	bot.WaitIdleForTest(b, 5*time.Second)
	e := mustSession(t, srv, got.SessionID)
	if e.Model != "claude-opus-5-high" || e.Agent != "claude" || !strings.HasPrefix(e.Goal, "Implement ") {
		t.Fatalf("agent=%q model=%q goal=%q", e.Agent, e.Model, e.Goal)
	}
	if !strings.HasPrefix(strings.TrimSpace(opts.Prompt), "/goal ") {
		t.Fatalf("prompt = %q", opts.Prompt)
	}
}

func TestIssuesAPIStartBreakdownItem(t *testing.T) {
	srv, cfg, b := fixEnabledServer(t)
	t.Cleanup(func() { bot.WaitIdleForTest(b, 5*time.Second) })
	cfg.WebPublicBaseURL = "https://gw.example"
	const raw = "- [ ] Add OIDC callback"
	const linked = "- [ ] already linked — [session](https://gw.example/sessions/w_old)"
	edits := setIssueBody(t, srv, "## Breakdown\n<!-- grokwork:tasklist -->\n"+raw+"\n"+linked+"\n")
	c := signIn(t, srv, "member-1", config.WebRoleMember)
	start := func(line string) webReply {
		return c.post(issuesAPI+"/42/items/start", map[string]any{"owner": "acme", "repo": "app", "rawLine": line})
	}
	for _, line := range []string{"", "- [ ] gone from body", linked} {
		if r := start(line); r.Code == http.StatusOK {
			t.Fatalf("%q started: %s", line, r.Body)
		}
	}
	if srv.sessions.Count() != 0 || len(*edits) != 0 {
		t.Fatalf("a refused item made %d sessions, %d edits", srv.sessions.Count(), len(*edits))
	}

	id := started(start(raw)).SessionID
	e := mustSession(t, srv, id)
	if e.Goal != "Add OIDC callback" || len(e.Issues) != 1 || e.Issues[0].Number != 42 ||
		e.Issues[0].EffectiveKeyword() != sessionstore.IssueKeywordRefs {
		t.Fatalf("goal=%q issues=%+v", e.Goal, e.Issues)
	}
	if want := raw + " — [session](https://gw.example/sessions/" + id; len(*edits) != 1 || !strings.Contains((*edits)[0], want) {
		t.Fatalf("edits = %q", *edits)
	}
	lastAuditRow(t, srv, audit.ActionSessionStart, true)
}

// The issue page is the feature's history, so finished sessions stay on it.
func TestIssuesAPIDetailListsItsSessions(t *testing.T) {
	srv, _, _ := fixEnabledServer(t)
	boundIssue(t, srv, "th-open", 42, sessionstore.LabelInProgress)
	boundIssue(t, srv, "th-done", 42, sessionstore.LabelDone)
	boundIssue(t, srv, "th-other", 99, "")
	signIn(t, srv, "member-1", config.WebRoleMember).
		get(issuesAPI+"/42?owner=acme&repo=app").
		want(http.StatusOK, "th-open", "th-done").wantNot("th-other")
}

func TestIssuesAPICreate(t *testing.T) {
	srv, _, calls := issueCreateServer(t)
	linkGitHubIdentity(t, srv, "member-1", "999", "member-gh")
	c := signIn(t, srv, "member-1", config.WebRoleMember)
	for _, kind := range []string{"feature", "bug"} {
		*calls = nil
		c.post(issuesAPI, map[string]any{
			"kind": kind, "owner": "acme", "repo": "app", "title": "secret title", "body": "customer data in body",
		}).want(http.StatusOK, `"number":7`)
		call, ok := issueCreateArgs(*calls)
		if !ok {
			t.Fatalf("gh never ran: %+v", *calls)
		}
		args := strings.Join(call.args, " ")
		if !strings.Contains(args, "--label "+kind) || !strings.Contains(args, "--body-file") || strings.Contains(args, "customer data") {
			t.Fatalf("args = %v", call.args)
		}
		if !strings.Contains(call.body, "customer data in body") || !strings.Contains(call.body, "On behalf of @member-gh") {
			t.Fatalf("body = %q", call.body)
		}
	}
	assertIssueCreateAudit(t, srv, true)
}

func TestIssuesAPICreateRefusals(t *testing.T) {
	srv, cfg, calls := issueCreateServer(t)
	c := signIn(t, srv, "member-1", config.WebRoleMember)
	valid := map[string]any{"kind": "feature", "owner": "acme", "repo": "app", "title": "secret title", "body": "customer data"}
	for name, change := range map[string]map[string]any{
		"unknown kind": {"kind": "enhancement"}, "blank title": {"title": "   "}, "other repo": {"owner": "evil"},
	} {
		args := map[string]any{}
		for k, v := range valid {
			args[k] = v
		}
		for k, v := range change {
			args[k] = v
		}
		if r := c.post(issuesAPI, args); r.Code == http.StatusOK {
			t.Fatalf("%s accepted", name)
		}
	}
	signIn(t, srv, "viewer-1", config.WebRoleViewer).post(issuesAPI, valid).want(http.StatusForbidden)

	setCapability(t, cfg, "proj", "member-1", "investigator")
	c.post(issuesAPI, valid).want(http.StatusBadRequest, "not allowed")
	assertIssueCreateAudit(t, srv, false)

	cfg.WebAuth.Features.GitHubWrites = false
	c.post(issuesAPI, valid).want(http.StatusNotFound)
	if len(*calls) != 0 {
		t.Fatalf("a refused create ran gh: %+v", *calls)
	}
}

func TestIssuesAPICreateAddsAMissingLabel(t *testing.T) {
	srv, _, _ := issueCreateServer(t)
	var calls []string
	created := false
	srv.ghRunner = func(_ context.Context, _, _ string, args ...string) ([]byte, error) {
		joined := strings.Join(args, " ")
		calls = append(calls, joined)
		switch {
		case strings.Contains(joined, "label create feature") && strings.Contains(joined, "--repo acme/app"):
			created = true
			return []byte("created"), nil
		case strings.Contains(joined, "issue create") && !created:
			return nil, fmt.Errorf("could not add label: 'feature' not found")
		case strings.Contains(joined, "issue create") && strings.Contains(joined, "--label feature"):
			return []byte("https://github.com/acme/app/issues/7\n"), nil
		}
		return nil, fmt.Errorf("unexpected gh call: %s", joined)
	}
	signIn(t, srv, "member-1", config.WebRoleMember).post(issuesAPI, map[string]any{
		"kind": "feature", "owner": "acme", "repo": "app", "title": "secret title",
	}).want(http.StatusOK, `"number":7`)
	if len(calls) != 3 {
		t.Fatalf("calls = %v", calls)
	}
}
