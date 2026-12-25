package grokrun

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// A claude usage limit arrives as an assistant message and again on the result
// event, with exit code 1.
func TestRunReportsClaudeUsageLimit(t *testing.T) {
	const limit = "You've hit your 5-hour limit · resets 9pm (Asia/Bangkok)"
	assistant := `{"type":"assistant","session_id":"s1","message":{"content":[{"type":"text","text":"` + limit + `"}]}}`
	result := `{"type":"result","subtype":"success","is_error":true,"session_id":"s1","result":"` + limit + `"}`

	for _, stream := range []bool{true, false} {
		events := result + "\n"
		if stream {
			events = assistant + "\n" + events
		}
		dir := t.TempDir()
		bin := filepath.Join(dir, "claude")
		script := "#!/bin/sh\ncat >/dev/null\ncat <<'EOF'\n" + events + "EOF\nexit 1\n"
		if err := os.WriteFile(bin, []byte(script), 0o755); err != nil {
			t.Fatal(err)
		}
		opt := Options{Agent: AgentClaude, Bin: bin, Cwd: dir, Prompt: "hi"}
		if stream {
			opt.OnTextDelta = func(string) {}
		}
		res := Run(t.Context(), opt)
		if res.Code != 1 || res.Agent != AgentClaude || res.Error != limit {
			t.Errorf("stream=%v: code=%d agent=%q error=%q", stream, res.Code, res.Agent, res.Error)
		}
		if n := strings.Count(res.Text, limit); n != 1 {
			t.Errorf("stream=%v: limit appears %d times in %q", stream, n, res.Text)
		}
	}
}
