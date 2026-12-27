package web

import (
	"strings"
	"testing"

	"github.com/acoshift/grokwork/internal/config"
	"github.com/acoshift/grokwork/internal/usermcp"
)

// The user MCP, the web app, and the project agent share the start handlers, but
// only a user MCP start is labelled as one on Discord.
func TestStarterMessageNamesTheCaller(t *testing.T) {
	for _, tt := range []struct{ source, want string }{
		{"", "(mcp)"},
		{webAPISource, "(web)"},
		{userAPISource, "(web)"},
		{projectAgentSource, "(web)"},
	} {
		t.Run(tt.source, func(t *testing.T) {
			srv, _, threads := startServer(t)
			setIssueBody(t, srv, "body")
			p := mcpAs("member-1", config.WebRoleMember)
			p.Source = tt.source
			mcpCall(t, srv, p, usermcp.ToolSessionStart, map[string]any{"project": "proj", "prompt": "look into the flake"})
			mcpCall(t, srv, p, usermcp.ToolCaseCreate, map[string]any{"project": "proj", "title": "Login broken"})
			mcpCall(t, srv, p, usermcp.ToolIssuesBulkFix, map[string]any{"project": "proj", "numbers": []any{1.0}})
			if len(threads.Sends) != 3 {
				t.Fatalf("sends=%q", threads.Sends)
			}
			for _, s := range threads.Sends {
				if first, _, _ := strings.Cut(s, "\n"); !strings.HasSuffix(first, tt.want) {
					t.Errorf("starter = %q, want suffix %q", first, tt.want)
				}
			}
		})
	}
}
