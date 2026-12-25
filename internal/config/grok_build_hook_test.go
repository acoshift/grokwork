package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestGrokBuildHookAllowed(t *testing.T) {
	t.Setenv("GROK_WORK_CURSOR_API_KEY", "")
	on := func() *GrokBuildHookConfig {
		return &GrokBuildHookConfig{Enabled: true, APIKey: "k", UserIDs: []string{"discord:42"}}
	}
	if (&Config{}).GrokBuildHookAllowed("42") {
		t.Fatal("on by default")
	}
	c := &Config{GrokBuildHook: on()}
	if !c.GrokBuildHookAllowed("42") || c.GrokBuildHookAllowed("43") || c.GrokBuildHookAllowed("") {
		t.Fatal("userIds not honoured")
	}
	c.GrokBuildHook.APIKey = ""
	if c.GrokBuildHookAllowed("42") {
		t.Fatal("allowed with no key")
	}
	t.Setenv("GROK_WORK_CURSOR_API_KEY", "env-key")
	if !c.GrokBuildHookAllowed("42") || c.GrokBuildAPIKey() != "env-key" {
		t.Fatal("env key not used")
	}
	c.GrokBuildHook.UserIDs = nil
	if c.GrokBuildHookAllowed("42") {
		t.Fatal("empty list must allow nobody")
	}
}

// A save rewrites the whole file, so it must keep the block and must not copy
// the env key into it. Linking a login moves the grant.
func TestGrokBuildHookSurvivesSave(t *testing.T) {
	t.Setenv("GROK_WORK_CURSOR_API_KEY", "env-key")
	c := &Config{
		ConfigPath:    filepath.Join(t.TempDir(), "config.json"),
		GrokBuildHook: &GrokBuildHookConfig{Enabled: true, UserIDs: []string{"github:999"}},
	}
	if n, err := c.RewriteActorID("github:999", "42"); err != nil || n != 1 {
		t.Fatalf("n=%d err=%v", n, err)
	}
	raw, err := os.ReadFile(c.ConfigPath)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), `"grokBuildHook"`) || strings.Contains(string(raw), "env-key") {
		t.Fatalf("saved: %s", raw)
	}
	if !c.GrokBuildHookAllowed("42") || c.GrokBuildHookAllowed("github:999") {
		t.Fatal("grant did not move to the account")
	}
}
