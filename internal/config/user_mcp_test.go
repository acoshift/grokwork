package config

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func TestUserMCPEnabledDefaultOff(t *testing.T) {
	if (*Config)(nil).UserMCPEnabled() {
		t.Fatal("nil config must not enable user MCP")
	}
	if (&Config{}).UserMCPEnabled() {
		t.Fatal("omitted userMCP block must be off")
	}
	if (&Config{UserMCP: &UserMCPConfig{Enabled: false}}).UserMCPEnabled() {
		t.Fatal("explicit false must be off")
	}
	if !(&Config{UserMCP: &UserMCPConfig{Enabled: true}}).UserMCPEnabled() {
		t.Fatal("enabled true must be on")
	}
}

func TestUserMCPIndependentOfAPIAndAgentMCP(t *testing.T) {
	off := false
	cfg := &Config{
		API:      &APIConfig{Enabled: true},
		AgentMCP: &off,
		UserMCP:  &UserMCPConfig{Enabled: false},
	}
	if cfg.UserMCPEnabled() {
		t.Fatal("userMCP must stay off when api is on and agentMCP is off")
	}
	cfg.UserMCP.Enabled = true
	if !cfg.UserMCPEnabled() {
		t.Fatal("userMCP on must not depend on api or agentMCP")
	}
	if !cfg.APIEnabled() {
		t.Fatal("enabling userMCP must not flip api.enabled")
	}
	if cfg.AgentMCPEnabled() {
		t.Fatal("agentMCP kill-switch must stay independent")
	}
}

func TestSaveLockedPreservesUserMCP(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.json")
	cfg := &Config{
		DiscordToken: "test-token",
		ConfigPath:   path,
		Projects:     PathProjects(map[string]string{"app": dir}),
		Channels:     map[string]string{},
		UserMCP:      &UserMCPConfig{Enabled: true},
		DataDir:      dir,
	}
	cfg.mu.Lock()
	err := cfg.saveLocked()
	cfg.mu.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var again Config
	if err := json.Unmarshal(raw, &again); err != nil {
		t.Fatal(err)
	}
	if again.UserMCP == nil || !again.UserMCP.Enabled {
		t.Fatalf("userMCP lost on save: raw=%s", raw)
	}
	if !again.UserMCPEnabled() {
		t.Fatal("UserMCPEnabled must be true after reload")
	}
}

func TestExampleConfigUserMCPDefaultOff(t *testing.T) {
	raw, err := os.ReadFile("../../config.example.json")
	if err != nil {
		t.Fatal(err)
	}
	var cfg Config
	if err := json.Unmarshal(raw, &cfg); err != nil {
		t.Fatal(err)
	}
	if cfg.UserMCP == nil {
		t.Fatal("config.example.json must include userMCP")
	}
	if cfg.UserMCP.Enabled {
		t.Fatal("example userMCP.enabled must be false")
	}
	if cfg.UserMCPEnabled() {
		t.Fatal("example must leave user MCP off")
	}
}
