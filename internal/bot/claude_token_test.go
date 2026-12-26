package bot

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Both a session's run and its title use the project's Claude account. The title
// is a separate call, so it is the one that could go to the host's account.
func TestProjectClaudeTokenReachesRunAndTitle(t *testing.T) {
	t.Setenv("ANTHROPIC_API_KEY", "host-key")
	b, _ := testFixBot(t)
	dir := t.TempDir()
	bin := filepath.Join(dir, "claude")
	script := `#!/bin/sh
cat > /dev/null
echo "$CLAUDE_CODE_OAUTH_TOKEN|$ANTHROPIC_API_KEY" >> "` + dir + `/calls"
echo '{"type":"result","subtype":"success","result":"A short title","session_id":"s"}'
`
	if err := os.WriteFile(bin, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	b.cfg.ClaudeBin = bin
	b.cfg.Model = "claude-opus-5-high"
	b.cfg.SummarizeThreadTitle = new(true)
	const token = "sk-ant-oat01-project"
	if err := b.cfg.SetProjectClaudeToken("app", token, false); err != nil {
		t.Fatal(err)
	}
	if _, err := b.StartWebTask(StartWebTaskOpts{
		Project: "app", Prompt: "do the thing", Actor: Actor{ID: "u1", DisplayName: "Alice"},
	}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { WaitIdleForTest(b, 10*time.Second) })
	var lines []string
	for range 100 {
		raw, _ := os.ReadFile(filepath.Join(dir, "calls"))
		if lines = strings.Fields(string(raw)); len(lines) >= 2 {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if len(lines) != 2 {
		t.Fatalf("calls=%q, want the run and its title", lines)
	}
	for _, l := range lines {
		if l != token+"|" {
			t.Fatalf("claude ran with %q", l)
		}
	}
}
