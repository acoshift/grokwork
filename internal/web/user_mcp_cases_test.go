package web

import (
	"strings"
	"testing"
	"time"

	"github.com/acoshift/grokwork/internal/bot"
	"github.com/acoshift/grokwork/internal/config"
)

func TestUserMCPCaseCreateAndList(t *testing.T) {
	srv, cfg, b := fixEnabledServer(t)
	t.Cleanup(func() { bot.WaitIdleForTest(b, 5*time.Second) })
	enableUserMCP(t, cfg)
	secret := mintMemberLoginToken(t, srv)

	created, isErr, w := mcpTool(t, srv, secret, "case_create", map[string]any{
		"project":     "proj",
		"title":       "Checkout 500s for EU Visa cards",
		"severity":    "critical",
		"customerRef": "ZD-4821",
	})
	if w.Code != 200 || isErr {
		t.Fatalf("case_create status=%d err=%v body=%s out=%v", w.Code, isErr, w.Body.String(), created)
	}
	if created["sessionId"] != "th-web-1" {
		t.Fatalf("sessionId=%v want discord thread th-web-1", created["sessionId"])
	}
	if discord, _ := created["discordUrl"].(string); discord == "" {
		t.Fatalf("discordUrl empty: %v", created)
	}
	if key, _ := created["caseKey"].(string); key == "" {
		t.Fatalf("caseKey empty: %v", created)
	}
	if _, hasCwd := created["cwd"]; hasCwd {
		t.Fatalf("case_create leaked cwd: %v", created)
	}

	listed, isErr, w := mcpTool(t, srv, secret, "cases_list", map[string]any{"project": "proj"})
	if w.Code != 200 || isErr {
		t.Fatalf("cases_list status=%d err=%v body=%s out=%v", w.Code, isErr, w.Body.String(), listed)
	}
	rows, _ := listed["cases"].([]any)
	found := false
	for _, raw := range rows {
		row, _ := raw.(map[string]any)
		if row["sessionId"] == "th-web-1" {
			found = true
			if row["title"] != "Checkout 500s for EU Visa cards" {
				t.Fatalf("listed title=%v", row["title"])
			}
			if _, hasCwd := row["cwd"]; hasCwd {
				t.Fatalf("cases_list leaked cwd: %v", row)
			}
		}
	}
	if !found {
		t.Fatalf("cases_list missing created case: %v", listed)
	}

	got, isErr, w := mcpTool(t, srv, secret, "case_get", map[string]any{"key": created["caseKey"]})
	if w.Code != 200 || isErr {
		t.Fatalf("case_get status=%d err=%v body=%s out=%v", w.Code, isErr, w.Body.String(), got)
	}
	if got["sessionId"] != "th-web-1" {
		t.Fatalf("case_get sessionId=%v", got["sessionId"])
	}
}

func TestUserMCPIssueCreateRequiresKind(t *testing.T) {
	srv, cfg, _ := issueCreateServer(t)
	enableUserMCP(t, cfg)
	secret := mintMemberLoginToken(t, srv)

	out, isErr, w := mcpTool(t, srv, secret, "issue_create", map[string]any{
		"project": "proj",
		"title":   "Add a widget",
		"body":    "please",
	})
	if w.Code != 200 {
		t.Fatalf("issue_create HTTP status=%d body=%s", w.Code, w.Body.String())
	}
	if !isErr {
		t.Fatalf("issue_create without kind succeeded: %v", out)
	}
	msg, _ := out["error"].(string)
	if !strings.Contains(msg, "kind must be feature or bug") {
		t.Fatalf("error=%q want kind required", msg)
	}

	bad, isErr, w := mcpTool(t, srv, secret, "issue_create", map[string]any{
		"project": "proj",
		"title":   "Add a widget",
		"kind":    "task",
	})
	if w.Code != 200 || !isErr {
		t.Fatalf("issue_create kind=task status=%d err=%v out=%v body=%s", w.Code, isErr, bad, w.Body.String())
	}
}

func TestUserMCPHiddenProjectNotFound(t *testing.T) {
	srv := twoProjectAuthServer(t)
	srv.cfg.WebAuth.Features.StartSessions = true
	enableUserMCP(t, srv.cfg)
	secret := mintMemberLoginToken(t, srv)

	for _, call := range []struct {
		tool string
		args map[string]any
	}{
		{"cases_list", map[string]any{"project": "secret"}},
		{"case_create", map[string]any{"project": "secret", "title": "peek"}},
		{"issues_list", map[string]any{"project": "secret"}},
		{"linear_list", map[string]any{"project": "secret"}},
		{"clickup_list", map[string]any{"project": "secret"}},
		{"errors_list", map[string]any{"project": "secret"}},
	} {
		out, isErr, w := mcpTool(t, srv, secret, call.tool, call.args)
		if w.Code != 200 {
			t.Fatalf("%s HTTP status=%d body=%s", call.tool, w.Code, w.Body.String())
		}
		if !isErr {
			t.Fatalf("%s on hidden project succeeded: %v", call.tool, out)
		}
		msg, _ := out["error"].(string)
		if msg != "not found" {
			t.Fatalf("%s hidden project error=%q want not found", call.tool, msg)
		}
	}

	missing, isErr, w := mcpTool(t, srv, secret, "case_get", map[string]any{"key": "SECRET-1"})
	if w.Code != 200 || !isErr {
		t.Fatalf("missing case_get status=%d err=%v out=%v body=%s", w.Code, isErr, missing, w.Body.String())
	}
	if msg, _ := missing["error"].(string); msg != "not found" {
		t.Fatalf("missing case_get error=%q", msg)
	}
}

func TestUserMCPLinearDisabledClearError(t *testing.T) {
	srv, cfg, _ := fixEnabledServer(t)
	enableUserMCP(t, cfg)
	secret := mintMemberLoginToken(t, srv)

	out, isErr, w := mcpTool(t, srv, secret, "linear_list", map[string]any{"project": "proj"})
	if w.Code != 200 || !isErr {
		t.Fatalf("linear_list status=%d err=%v out=%v body=%s", w.Code, isErr, out, w.Body.String())
	}
	msg, _ := out["error"].(string)
	if !strings.Contains(strings.ToLower(msg), "linear is not enabled") {
		t.Fatalf("linear disabled error=%q", msg)
	}
}

func TestUserMCPViewerCannotCreateCase(t *testing.T) {
	srv, cfg, _ := fixEnabledServer(t)
	enableUserMCP(t, cfg)
	sid, _, err := srv.LoginAs("viewer-1", "Viewer", config.WebRoleViewer)
	if err != nil {
		t.Fatal(err)
	}
	h := srv.Handler()
	secret := createLoginToken(t, h, sid, csrfFor(t, h, sid), "")

	out, isErr, w := mcpTool(t, srv, secret, "case_create", map[string]any{
		"project": "proj",
		"title":   "should fail",
	})
	if w.Code != 200 {
		t.Fatalf("viewer case_create HTTP status=%d", w.Code)
	}
	if !isErr {
		t.Fatalf("viewer case_create succeeded: %v", out)
	}
}
