package config

import (
	"slices"
	"strings"
	"testing"

	"github.com/acoshift/grokwork/internal/grokrun"
)

func TestProjectClaudeToken(t *testing.T) {
	t.Setenv("ANTHROPIC_API_KEY", "host-key")
	t.Setenv("CLAUDE_CODE_OAUTH_TOKEN", "host-token")
	cfg, err := loadAgentConfig(t, "")
	if err != nil {
		t.Fatal(err)
	}
	var name string
	for name = range cfg.Projects {
	}
	const token = "sk-ant-oat01-abc_DEF-123"
	for _, bad := range []string{"sk-ant-api03-abc", "nonsense", "sk-ant-oat01-ab\ncd"} {
		err := cfg.SetProjectClaudeToken(name, bad, false)
		if err == nil || strings.Contains(err.Error(), bad) {
			t.Fatalf("token %q: err=%v", bad, err)
		}
	}
	if err := cfg.SetProjectClaudeToken("missing", token, false); err == nil {
		t.Fatal("stored a token for no project")
	}
	if err := cfg.SetProjectClaudeToken(name, " "+token+"\n", false); err != nil {
		t.Fatal(err)
	}
	if err := cfg.SetProjectClaudeToken(name, "", false); err != nil { // empty keeps it
		t.Fatal(err)
	}
	reloaded, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	// creds is every Claude credential a one-off call would see.
	creds := func(c *Config, project string, a grokrun.Agent) (out []string) {
		for _, kv := range c.ProjectCLI(project, AgentCLI{Agent: a}).Env {
			if strings.HasPrefix(kv, "ANTHROPIC_") || strings.HasPrefix(kv, "CLAUDE_CODE_OAUTH_TOKEN=") {
				out = append(out, kv)
			}
		}
		return out
	}
	want := []string{"CLAUDE_CODE_OAUTH_TOKEN=" + token}
	for _, c := range []*Config{cfg, reloaded} {
		if got := creds(c, name, grokrun.AgentClaude); !slices.Equal(got, want) {
			t.Fatalf("claude env=%v want %v", got, want)
		}
		if got := creds(c, name, grokrun.AgentGrok); got != nil {
			t.Fatalf("grok got %v", got)
		}
		if got := creds(c, "other", grokrun.AgentClaude); got != nil {
			t.Fatalf("another project got %v", got)
		}
	}
	if err := cfg.SetProjectClaudeToken(name, "", true); err != nil {
		t.Fatal(err)
	}
	if got := creds(cfg, name, grokrun.AgentClaude); got != nil {
		t.Fatalf("after clearing: %v", got)
	}
}
