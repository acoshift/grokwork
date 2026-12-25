package web

import (
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/acoshift/grokwork/internal/audit"
	"github.com/acoshift/grokwork/internal/bot"
	"github.com/acoshift/grokwork/internal/config"
	"github.com/acoshift/grokwork/internal/deploy"
	"github.com/acoshift/grokwork/internal/history"
	"github.com/acoshift/grokwork/internal/inbox"
	"github.com/acoshift/grokwork/internal/sessionstore"
	"github.com/acoshift/grokwork/internal/usermcp"
)

func mcpAs(actor string, role config.WebRole) userMCPPrincipal {
	return userMCPPrincipal{ActorID: actor, DisplayName: actor, Role: role}
}

func mcpCall(t *testing.T, srv *Server, p userMCPPrincipal, tool string, args map[string]any) map[string]any {
	t.Helper()
	out, err := srv.callUserMCPTool(t.Context(), p, tool, args)
	if err != nil {
		t.Fatalf("%s: %v", tool, err)
	}
	return out.(map[string]any)
}

func mcpRefused(t *testing.T, srv *Server, p userMCPPrincipal, tool string, args map[string]any, want string) {
	t.Helper()
	out, err := srv.callUserMCPTool(t.Context(), p, tool, args)
	if err == nil || !strings.Contains(err.Error(), want) {
		t.Fatalf("%s: out=%v err=%v, want %q", tool, out, err, want)
	}
}

func TestUserMCPMoreHidesProjects(t *testing.T) {
	srv := twoProjectAuthServer(t)
	srv.cfg.WebAuth.Features.StartSessions = true
	srv.cfg.WebAuth.Features.ProjectAgent = true
	member := mcpAs("member-1", config.WebRoleMember)
	for _, tool := range []string{
		usermcp.ToolModelsList, usermcp.ToolIssuesBulkFix, usermcp.ToolSpendGet, usermcp.ToolDeploysBoard, usermcp.ToolProjectAgentNew,
	} {
		for _, project := range []string{"secret", "nope"} {
			_, err := srv.callUserMCPTool(t.Context(), member, tool, map[string]any{"project": project, "numbers": []any{1.0}})
			if !errors.Is(err, errUserMCPNotFound) {
				t.Errorf("%s on %s: %v", tool, project, err)
			}
		}
	}
}

func TestUserMCPMoreGates(t *testing.T) {
	srv := twoProjectAuthServer(t)
	member, viewer := mcpAs("member-1", config.WebRoleMember), mcpAs("member-1", config.WebRoleViewer)
	args := map[string]any{"project": "public", "numbers": []any{1.0}}
	for _, tool := range []string{usermcp.ToolIssuesBulkFix, usermcp.ToolProjectAgentNew} {
		mcpRefused(t, srv, member, tool, args, "not found")
	}
	srv.cfg.WebAuth.Features.StartSessions = true
	srv.cfg.WebAuth.Features.ProjectAgent = true
	for _, tool := range []string{usermcp.ToolIssuesBulkFix, usermcp.ToolProjectAgentNew} {
		mcpRefused(t, srv, viewer, tool, args, "forbidden")
	}
	for _, tool := range []string{usermcp.ToolModelsList, usermcp.ToolSpendGet, usermcp.ToolDeploysBoard} {
		mcpCall(t, srv, viewer, tool, args)
	}
}

func TestUserMCPModelsList(t *testing.T) {
	srv, cfg, b := fixEnabledServer(t)
	t.Cleanup(func() { bot.WaitIdleForTest(b, 5*time.Second) })
	member := mcpAs("member-1", config.WebRoleMember)
	args := map[string]any{"project": "proj"}
	groups := func(out map[string]any) []map[string]any { return out["groups"].([]map[string]any) }

	out := mcpCall(t, srv, member, usermcp.ToolModelsList, args)
	if out["canChoose"] != true || out["reason"] != nil || out["defaults"] == nil || len(groups(out)) == 0 {
		t.Fatalf("builder: %v", out)
	}
	var values []string
	for _, g := range groups(out) {
		for _, m := range g["models"].([]map[string]any) {
			value := m["value"].(string)
			values = append(values, value)
			if cli, err := cfg.RequestedAgentCLI(value); err != nil || cli.Model != value {
				t.Errorf("%q is not accepted: %v", value, err)
			}
		}
	}
	started := mcpCall(t, srv, member, usermcp.ToolSessionStart, map[string]any{"project": "proj", "prompt": "hello", "model": values[0]})
	if e := mustSession(t, srv, started["sessionId"].(string)); e.Model != values[0] {
		t.Fatalf("model=%q want %q", e.Model, values[0])
	}

	refused := func(p userMCPPrincipal, reason string) {
		t.Helper()
		out := mcpCall(t, srv, p, usermcp.ToolModelsList, args)
		if out["canChoose"] != false || len(groups(out)) != 0 || !strings.Contains(fmt.Sprint(out["reason"]), reason) {
			t.Fatalf("want %q: %v", reason, out)
		}
	}
	refused(mcpAs("member-1", config.WebRoleViewer), "web role")
	setCapability(t, cfg, "proj", "member-1", "investigator")
	refused(member, "leave model out")
	cfg.WebAuth.Features.StartSessions = false
	refused(member, "turned off")

	cfg.WebAuth.Features.StartSessions = true
	setCapability(t, cfg, "proj", "member-1", "builder")
	cfg.DisabledModels = values
	if out := mcpCall(t, srv, member, usermcp.ToolModelsList, args); out["canChoose"] != true || !strings.Contains(fmt.Sprint(out["reason"]), "disabled") {
		t.Fatalf("all disabled: %v", out)
	}
}

func TestUserMCPInboxRead(t *testing.T) {
	srv := twoProjectAuthServer(t)
	member := mcpAs("member-1", config.WebRoleViewer) // reading needs no more
	for _, q := range [][2]string{{"member-1", "public"}, {"member-1", "public"}, {"member-1", "secret"}, {"admin-1", "public"}} {
		if err := srv.bot.QueueInbox(q[0], inbox.KindRunDone, "run", "body", "/sessions/w_1", "w_1", q[1]); err != nil {
			t.Fatal(err)
		}
	}
	unread := func(actor string, want int) {
		t.Helper()
		if n := srv.bot.Inbox().UnreadCount(actor); n != want {
			t.Fatalf("%s unread=%d want %d", actor, n, want)
		}
	}
	for _, args := range []map[string]any{nil, {"all": false}, {"seq": 1.0, "all": true}} {
		mcpRefused(t, srv, member, usermcp.ToolInboxRead, args, "exactly one")
	}
	mcpRefused(t, srv, member, usermcp.ToolInboxRead, map[string]any{"seq": 99.0}, "no inbox item")
	mcpRefused(t, srv, member, usermcp.ToolInboxRead, map[string]any{"seq": 3.0}, "no inbox item") // in the hidden project
	unread("member-1", 3)
	mcpCall(t, srv, member, usermcp.ToolInboxRead, map[string]any{"seq": 2.0})
	unread("member-1", 2)
	mcpCall(t, srv, member, usermcp.ToolInboxRead, map[string]any{"all": true})
	unread("member-1", 0)
	unread("admin-1", 1)
	if ev := lastAuditRow(t, srv, "inbox.read", true); ev.Detail["source"] != "user-mcp" {
		t.Fatalf("audit=%+v", ev)
	}
}

func TestUserMCPIssuesBulkFix(t *testing.T) {
	srv, cfg, b := fixEnabledServer(t)
	t.Cleanup(func() { bot.WaitIdleForTest(b, 5*time.Second) })
	setIssueBody(t, srv, "body")
	bot.SetThreadAPIForTest(b, &bot.FakeThreadAPI{NextMsg: "m1", NextTh: "bulk"})
	member := mcpAs("member-1", config.WebRoleMember)
	args := func(model string, numbers ...any) map[string]any {
		return map[string]any{"project": "proj", "numbers": numbers, "model": model}
	}
	out := mcpCall(t, srv, member, usermcp.ToolIssuesBulkFix, args("", 1.0, 2.0, 1.0))
	started := out["started"].([]map[string]any)
	if len(started) != 2 || len(out["failed"].([]map[string]any)) != 0 {
		t.Fatalf("out=%v", out)
	}
	for i, row := range started {
		if e := mustSession(t, srv, row["sessionId"].(string)); row["number"] != i+1 || len(e.Issues) != 1 || e.Issues[0].Number != i+1 {
			t.Fatalf("row=%v issues=%+v", row, e.Issues)
		}
	}
	if ev := lastAuditRow(t, srv, audit.ActionSessionStart, true); ev.Detail["source"] != "user-mcp" || ev.Detail["kind"] != "github-bulk" {
		t.Fatalf("audit=%+v", ev)
	}
	n := srv.sessions.Count()
	mcpRefused(t, srv, member, usermcp.ToolIssuesBulkFix, args(""), "at least one")
	mcpRefused(t, srv, member, usermcp.ToolIssuesBulkFix, args("", 1.5), "invalid issue number")
	mcpRefused(t, srv, member, usermcp.ToolIssuesBulkFix, args("", 1.0, 2.0, 3.0, 4.0, 5.0, 6.0, 7.0, 8.0, 9.0, 10.0, 11.0), "max 10")
	mcpRefused(t, srv, member, usermcp.ToolIssuesBulkFix, args("no-such-model", 3.0, 4.0), "#4: ")
	setCapability(t, cfg, "proj", "member-1", "investigator")
	mcpRefused(t, srv, member, usermcp.ToolIssuesBulkFix, args("claude-opus-5-high", 3.0), "ship-class")
	if got := srv.sessions.Count(); got != n {
		t.Fatalf("refusals made %d sessions", got-n)
	}
}

func TestUserMCPSpendGet(t *testing.T) {
	srv := twoProjectAuthServer(t)
	member := mcpAs("member-1", config.WebRoleMember)
	add := func(thread, project, model string, usage history.Usage) {
		t.Helper()
		addTurn(t, srv, thread, "2026-07-20T10:00:00Z", usageTurn(project, "u1", "alice", model, &usage))
	}
	add("th-secret", "secret", "grok-4.5", history.Usage{InputTokens: 9_000_000})
	add("w_priv", "public", "claude-opus-5", history.Usage{InputTokens: 1_000_000})
	if err := srv.sessions.Set("w_priv", sessionstore.Entry{Project: "public", OwnerID: "someone", SessionKind: sessionstore.SessionKindProjectAgent}); err != nil {
		t.Fatal(err)
	}
	total := func(out map[string]any) map[string]any { return out["total"].(map[string]any) }

	out := mcpCall(t, srv, member, usermcp.ToolSpendGet, nil)
	if _, ok := total(out)["dollars"]; ok || total(out)["cost"] != "unknown" || total(out)["tokens"] != 1_000_000 {
		t.Fatalf("no rates: %v", total(out))
	}
	if rows := out["bySession"].([]map[string]any); len(rows) != 1 || rows[0]["label"] != "Private chat" {
		t.Fatalf("sessions=%v", rows)
	}
	if strings.Contains(fmt.Sprint(out), "secret") {
		t.Fatalf("a hidden project shows: %v", out)
	}

	opusRates(t, srv.cfg)
	if out := mcpCall(t, srv, member, usermcp.ToolSpendGet, map[string]any{"project": "public"}); total(out)["cost"] != "exact" || total(out)["dollars"] != 5.0 {
		t.Fatalf("priced: %v", total(out))
	}
	for i := range userMCPSpendSessionCap + 4 {
		add(fmt.Sprintf("t-%d", i), "public", "grok-4.5", history.Usage{InputTokens: 10})
	}
	out = mcpCall(t, srv, member, usermcp.ToolSpendGet, nil)
	rows := out["bySession"].([]map[string]any)
	if total(out)["cost"] != "at_least" || out["sessionCount"] != userMCPSpendSessionCap+5 || len(rows) != userMCPSpendSessionCap {
		t.Fatalf("count=%v rows=%d total=%v", out["sessionCount"], len(rows), total(out))
	}
	if rows[0]["key"] != "w_priv" || rows[0]["cost"] != "exact" || rows[1]["cost"] != "unknown" {
		t.Fatalf("rows=%v", rows[:2])
	}
}

func TestUserMCPDeploysBoard(t *testing.T) {
	srv := twoProjectAuthServer(t)
	seedDeployRun(t, srv, boardRun("public", "api", "pub1234", deploy.StatusSucceeded, "2026-07-01"))
	seedDeployRun(t, srv, boardRun("secret", "vault", "sec9876", deploy.StatusSucceeded, "2026-07-01"))
	services := func(role config.WebRole, actor, project string) []string {
		t.Helper()
		out := mcpCall(t, srv, mcpAs(actor, role), usermcp.ToolDeploysBoard, map[string]any{"project": project})
		var got []string
		for _, lane := range out["lanes"].([]map[string]any) {
			got = append(got, lane["service"].(string))
		}
		if out["live"] != len(got) || out["projects"] != len(got) {
			t.Fatalf("counts do not match the lanes: %v", out)
		}
		slices.Sort(got)
		return got
	}
	if got := services(config.WebRoleMember, "member-1", ""); !slices.Equal(got, []string{"api"}) {
		t.Fatalf("member=%v", got)
	}
	if got := services(config.WebRoleAdmin, "admin-1", ""); !slices.Equal(got, []string{"api", "vault"}) {
		t.Fatalf("admin=%v", got)
	}
	if got := services(config.WebRoleAdmin, "admin-1", "secret"); !slices.Equal(got, []string{"vault"}) {
		t.Fatalf("filtered=%v", got)
	}
	srv.deployScanLimit = 1
	if out := mcpCall(t, srv, mcpAs("admin-1", config.WebRoleAdmin), usermcp.ToolDeploysBoard, nil); out["truncated"] != true || out["scanLimit"] != 1 {
		t.Fatalf("clipped=%v", out)
	}
}

func TestUserMCPProjectAgentNew(t *testing.T) {
	f, hold := agentFixture(t)
	member := mcpAs("member-1", config.WebRoleMember)
	args := map[string]any{"project": "proj", "message": "fix the login bug"}
	if out := mcpCall(t, f.srv, member, usermcp.ToolProjectAgentNew, args); out["started"] != false || f.srv.bot.FindProjectAgent("proj", "member-1") != "" {
		t.Fatalf("no chat yet: %v", out)
	}
	if err := os.WriteFile(hold, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	chat := mcpCall(t, f.srv, member, usermcp.ToolProjectAgentSend, args)["sessionId"].(string)
	mcpRefused(t, f.srv, member, usermcp.ToolProjectAgentNew, args, "still working")
	lastAuditRow(t, f.srv, audit.ActionProjectAgentReset, false)
	if err := os.Remove(hold); err != nil {
		t.Fatal(err)
	}
	bot.WaitIdleForTest(f.srv.bot, 10*time.Second)
	if e := mustSession(t, f.srv, chat); e.SessionID == "" {
		t.Fatal("the turn left no conversation to reset")
	}
	if out := mcpCall(t, f.srv, member, usermcp.ToolProjectAgentNew, args); out["sessionId"] != chat {
		t.Fatalf("out=%v", out)
	}
	if e := mustSession(t, f.srv, chat); e.SessionID != "" {
		t.Fatalf("still in conversation %q", e.SessionID)
	}
	if ev := lastAuditRow(t, f.srv, audit.ActionProjectAgentReset, true); ev.Detail["source"] != "user-mcp" || ev.Detail["threadId"] != chat {
		t.Fatalf("audit=%+v", ev)
	}
}

func TestUserMCPIssuesBulkFixReportsPartialSuccess(t *testing.T) {
	srv, cfg, b := fixEnabledServer(t)
	setIssueBody(t, srv, "body")
	bot.SetThreadAPIForTest(b, &bot.FakeThreadAPI{NextMsg: "m1", NextTh: "bulk"})
	dir := t.TempDir()
	release := dir + "/release"
	cfg.GrokBin = dir + "/grok"
	script := "#!/bin/sh\nwhile [ ! -e '" + release + "' ]; do sleep 0.05; done\n" +
		`printf '%s\n' '{"type":"end","sessionId":"s","stopReason":"EndTurn"}'` + "\n"
	if err := os.WriteFile(cfg.GrokBin, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = os.WriteFile(release, nil, 0o600)
		bot.WaitIdleForTest(b, 5*time.Second)
	})
	cfg.MaxConcurrentRunsUser = new(1)
	out := mcpCall(t, srv, mcpAs("member-1", config.WebRoleMember), usermcp.ToolIssuesBulkFix, map[string]any{"project": "proj", "numbers": []any{1.0, 2.0}})
	started, failed := out["started"].([]map[string]any), out["failed"].([]map[string]any)
	if len(started) != 1 || len(failed) != 1 || started[0]["sessionId"] == "" || failed[0]["error"] == "" || started[0]["number"] == failed[0]["number"] {
		t.Fatalf("out=%v", out)
	}
}
