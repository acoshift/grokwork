package web

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"regexp"
	"strings"
	"testing"

	"github.com/acoshift/grokwork/internal/bot"
	"github.com/acoshift/grokwork/internal/usermcp"
)

func TestUserMCPCallLog(t *testing.T) {
	f := newAuthFixture(t, nil)
	enableUserMCP(t, f.cfg)
	bearer := mintMemberLoginToken(t, f.srv)
	var logs bytes.Buffer
	log.SetOutput(&logs)
	t.Cleanup(func() { log.SetOutput(io.Discard) })

	mcpTool(t, f.srv, bearer, usermcp.ToolWhoami, nil)
	mcpTool(t, f.srv, bearer, usermcp.ToolProjectGet, map[string]any{"project": "customer-secret"})
	mcpTool(t, f.srv, bearer, "customer-secret", nil)

	for _, want := range []string{
		`tool=whoami actor="[^"]+" duration=\S+ bytes=[1-9]\d* result=ok\n`,
		`tool=project_get actor="[^"]+" duration=\S+ bytes=\d+ result=not_found\n`,
		`tool=unknown actor="[^"]+" duration=\S+ bytes=\d+ result=unknown_tool\n`,
	} {
		if !regexp.MustCompile("user-mcp call: " + want).Match(logs.Bytes()) {
			t.Errorf("no line matches %s in:\n%s", want, logs.String())
		}
	}
	if strings.Contains(logs.String(), "customer-secret") {
		t.Errorf("caller's text in the log:\n%s", logs.String())
	}
}

func TestUserMCPErrorClass(t *testing.T) {
	for want, err := range map[string]error{
		"ok":           nil,
		"forbidden":    errControlForbidden,
		"rate_limited": errRateLimited,
		"needs_choice": fmt.Errorf("x: %w", bot.ErrPickerRequired),
		"canceled":     context.Canceled,
		"error":        errors.New("anything else"),
	} {
		if got := userMCPErrorClass(usermcp.CallStats{Tool: usermcp.ToolPRGet, Err: err}); got != want {
			t.Errorf("%v: %s, want %s", err, got, want)
		}
	}
}

func TestUserMCPPickerErrorNamesTheChoice(t *testing.T) {
	hits := []bot.IssueSessionHit{{ThreadID: "w_1"}, {ThreadID: "w_2"}}
	for _, base := range []error{bot.ErrPickerRequired, errPRPickerRequired} {
		err := userMCPPickerError(userMCPPrincipal{}, base, hits)
		for _, want := range []string{base.Error(), "w_1, w_2", "threadId", "forceNew"} {
			if !strings.Contains(err.Error(), want) {
				t.Errorf("%q does not name %q", err, want)
			}
		}
		if !errors.Is(err, bot.ErrPickerRequired) {
			t.Errorf("%q lost its cause", err)
		}
		// The apps show the text to a person.
		if got := userMCPPickerError(userMCPPrincipal{Source: webAPISource}, base, hits); got != base {
			t.Errorf("web app gets %q", got)
		}
	}
}

// What the project agent treats as a read and what the MCP marks as one must agree.
// Messages are apart: a turn that nobody asked for may not even read them.
func TestProjectAgentReadsMatchAnnotations(t *testing.T) {
	for _, d := range usermcp.ToolDefs() {
		need, ok := projectAgentTools[d.Name]
		if ok && need != writesPeople && (need == readsOnly) != d.Annotations.ReadOnlyHint {
			t.Errorf("%s: readsOnly is %v, readOnlyHint is %v", d.Name, need == readsOnly, d.Annotations.ReadOnlyHint)
		}
	}
}
