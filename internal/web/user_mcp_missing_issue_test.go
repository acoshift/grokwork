package web

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/acoshift/grokwork/internal/audit"
	"github.com/acoshift/grokwork/internal/bot"
	"github.com/acoshift/grokwork/internal/config"
	"github.com/acoshift/grokwork/internal/usermcp"
)

func TestUserMCPMissingIssueStartsNothing(t *testing.T) {
	srv, _, b := fixEnabledServer(t)
	t.Cleanup(func() { bot.WaitIdleForTest(b, 5*time.Second) })
	setIssueBody(t, srv, "body")
	bot.SetThreadAPIForTest(b, &bot.FakeThreadAPI{NextMsg: "m1", NextTh: "th"})
	inner := srv.ghRunner
	srv.ghRunner = func(ctx context.Context, dir, name string, args ...string) ([]byte, error) {
		if strings.Contains(strings.Join(args, " "), "issue view 999") {
			return nil, errors.New("GraphQL: Could not resolve to an issue or pull request with the number of 999.")
		}
		return inner(ctx, dir, name, args...)
	}
	member := mcpAs("member-1", config.WebRoleMember)
	n := srv.sessions.Count()
	for _, tool := range []string{usermcp.ToolIssueFix, usermcp.ToolIssuePlan, usermcp.ToolIssueImplement} {
		mcpRefused(t, srv, member, tool, map[string]any{"project": "proj", "number": 999.0}, "could not read issue #999")
		if ev := lastAuditRow(t, srv, audit.ActionSessionStart, false); ev.Detail["number"] != 999.0 {
			t.Errorf("%s: audit=%+v", tool, ev)
		}
	}
	if got := srv.sessions.Count(); got != n {
		t.Fatalf("made %d sessions", got-n)
	}
	out := mcpCall(t, srv, member, usermcp.ToolIssuesBulkFix, map[string]any{"project": "proj", "numbers": []any{1.0, 999.0}})
	started, failed := out["started"].([]map[string]any), out["failed"].([]map[string]any)
	if len(started) != 1 || len(failed) != 1 || failed[0]["number"] != 999 {
		t.Fatalf("out=%v", out)
	}
}
