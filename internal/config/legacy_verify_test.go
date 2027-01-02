package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The setting would otherwise stop without a word, and the next save removes it.
func TestLoadNamesProjectsWithVerifyCommands(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.json")
	load := func(project string) (*Config, string) {
		t.Helper()
		raw := `{"discordToken": "test-token", "projects": {"app": ` + project + `, "plain": "` + dir + `"}, "channels": {"c1": "app"}, "webAuth": {"enabled": false}}`
		if err := os.WriteFile(path, []byte(raw), 0o600); err != nil {
			t.Fatal(err)
		}
		restore := captureStderr(t)
		cfg, err := Load()
		out := restore()
		if err != nil {
			t.Fatal(err)
		}
		return cfg, out
	}
	t.Setenv("GROK_WORK_CONFIG", path)
	t.Setenv("DISCORD_BOT_TOKEN", "")
	t.Setenv("GROK_WORK_BOOTSTRAP_ADMIN_DISCORD_ID", "")

	cfg, out := load(`{"path": "` + dir + `", "verifyCommands": [{"name": "unit", "command": "echo hidden-word"}]}`)
	if !strings.Contains(out, "verifyCommands") || !strings.Contains(out, ": app.") || strings.Contains(out, "hidden-word") {
		t.Fatalf("warning: %s", out)
	}
	if err := cfg.SetProjectMemory("app", false); err != nil {
		t.Fatal(err)
	}
	if raw, err := os.ReadFile(path); err != nil || strings.Contains(string(raw), "verifyCommands") {
		t.Fatalf("saved again: %s %v", raw, err)
	}
	if _, out := load(`{"path": "` + dir + `", "verifyCommands": []}`); strings.Contains(out, "verifyCommands") {
		t.Fatalf("warned about nothing: %s", out)
	}
}
