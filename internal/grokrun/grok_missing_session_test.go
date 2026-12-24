package grokrun

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// grok saves no session for a run that is stopped early or cannot start, and then
// refuses to resume its id. The stub reproduces the real CLI: exit 1 with the
// message on stderr and as an error event. Any other failure must run once: a
// turn is not safe to repeat.
func TestGrokRunStartsMissingSession(t *testing.T) {
	for _, tc := range []struct {
		name, stderr, reply string
		runs, code          int
	}{
		{"missing", "No session found with ID: abc. Sessions saved to the session registry weren't searched", "", 2, 0},
		{"another failure", "usage limit reached", "", 1, 1},
		{"only quoted in the reply", "usage limit reached", "The log says: No session found with ID: abc.", 1, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			bin, argvLog := filepath.Join(dir, "grok"), filepath.Join(dir, "argv.log")
			script := `#!/bin/sh
echo "$@" >> "` + argvLog + `"
case "$*" in
  *--resume*)
    echo "Error: ` + tc.stderr + `" >&2
    printf '%s\n' '{"type":"text","data":"` + tc.reply + `"}' '{"type":"error","message":"stopped"}'
    exit 1 ;;
esac
printf '%s\n' '{"type":"text","data":"started ok"}' '{"type":"end","sessionId":"abc"}'
`
			if err := os.WriteFile(bin, []byte(script), 0o755); err != nil {
				t.Fatal(err)
			}
			res := Run(t.Context(), Options{
				Agent: AgentGrok, Bin: bin, Prompt: "continue", Cwd: dir, SessionID: "abc",
				Timeout: 30 * time.Second, OnTextDelta: func(string) {},
			})
			logged, err := os.ReadFile(argvLog)
			if err != nil {
				t.Fatal(err)
			}
			lines := strings.Split(strings.TrimSpace(string(logged)), "\n")
			if len(lines) != tc.runs || res.Code != tc.code || res.SessionID != "abc" {
				t.Fatalf("runs=%d code=%d session=%q:\n%s", len(lines), res.Code, res.SessionID, logged)
			}
			if tc.runs == 2 && (!strings.Contains(lines[1], "-s abc") || strings.Contains(lines[1], "--resume") || res.Text != "started ok") {
				t.Fatalf("retry=%q text=%q", lines[1], res.Text)
			}
		})
	}
}

// The project agent on grok: MCP stays on while every built-in tool goes.
func TestGrokArgsMCPOnly(t *testing.T) {
	args := grokArgs(Options{Tools: new(GrokMCPOnly), DisallowedTools: GrokMCPOnly, AllowMCP: true, NoMemory: true, NoPlan: true, MaxTurns: 1})
	got := strings.Join(args, " ")
	if strings.Contains(got, "--deny") || !strings.HasSuffix(got, "--tools ask_user_question --disallowed-tools ask_user_question --no-plan --no-memory") {
		t.Fatalf("args=%v", args)
	}
	// With no server attached, MCP is denied as well.
	if got := strings.Join(grokArgs(Options{Tools: new(GrokMCPOnly), DisallowedTools: GrokMCPOnly, MaxTurns: 1}), " "); !strings.Contains(got, "--deny MCPTool") {
		t.Fatalf("args=%v", got)
	}
}
