package config

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func TestUserAPIEnabledDefaultOff(t *testing.T) {
	if (*Config)(nil).UserAPIEnabled() {
		t.Fatal("nil config must be off")
	}
	if (&Config{}).UserAPIEnabled() {
		t.Fatal("omitted userAPI must be off")
	}
	if (&Config{UserAPI: &UserAPIConfig{Enabled: false}}).UserAPIEnabled() {
		t.Fatal("explicit false must be off")
	}
	if !(&Config{UserAPI: &UserAPIConfig{Enabled: true}}).UserAPIEnabled() {
		t.Fatal("enabled true")
	}
}

func TestUserAPIIndependentOfUserMCPAndAPI(t *testing.T) {
	cfg := &Config{
		API:     &APIConfig{Enabled: true},
		UserMCP: &UserMCPConfig{Enabled: true},
		UserAPI: &UserAPIConfig{Enabled: false},
	}
	if cfg.UserAPIEnabled() {
		t.Fatal("user API must stay off when only MCP/API are on")
	}
	cfg.UserAPI.Enabled = true
	if !cfg.UserAPIEnabled() {
		t.Fatal("user API on")
	}
	if !cfg.UserMCPEnabled() || !cfg.APIEnabled() {
		t.Fatal("siblings must stay on")
	}
}

func TestSaveLockedPreservesUserAPIAndAPNs(t *testing.T) {
	dir := t.TempDir()
	cfg := &Config{
		ConfigPath: filepath.Join(dir, "config.json"),
		DataDir:    filepath.Join(dir, "data"),
		UserAPI:    &UserAPIConfig{Enabled: true},
		APNs: &APNsConfig{
			Enabled: true, TeamID: "TEAM", KeyID: "KEY", BundleID: "app.grok.ios",
			KeyFile: "/etc/grokwork/AuthKey.p8", Sandbox: true,
		},
	}
	cfg.mu.Lock()
	err := cfg.saveLocked()
	cfg.mu.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(cfg.ConfigPath)
	if err != nil {
		t.Fatal(err)
	}
	var again Config
	if err := json.Unmarshal(raw, &again); err != nil {
		t.Fatal(err)
	}
	if again.UserAPI == nil || !again.UserAPI.Enabled {
		t.Fatalf("userAPI lost: %+v", again.UserAPI)
	}
	if again.APNs == nil || !again.APNs.Enabled || again.APNs.KeyFile != "/etc/grokwork/AuthKey.p8" {
		t.Fatalf("apns lost: %+v", again.APNs)
	}
}

func TestAPNsEnabledRequiresCredentials(t *testing.T) {
	if (*Config)(nil).APNsEnabled() {
		t.Fatal("nil")
	}
	cfg := &Config{APNs: &APNsConfig{Enabled: true, TeamID: "T", KeyID: "K", BundleID: "b"}}
	if cfg.APNsEnabled() {
		t.Fatal("missing keyFile must count as off")
	}
	cfg.APNs.KeyFile = "/k.p8"
	if !cfg.APNsEnabled() {
		t.Fatal("complete block should be on")
	}
}

func TestExampleConfigUserAPIAndAPNsDefaultOff(t *testing.T) {
	raw, err := os.ReadFile("../../config.example.json")
	if err != nil {
		t.Fatal(err)
	}
	var cfg Config
	if err := json.Unmarshal(raw, &cfg); err != nil {
		t.Fatal(err)
	}
	if cfg.UserAPI == nil {
		t.Fatal("example must name userAPI")
	}
	if cfg.UserAPI.Enabled || cfg.UserAPIEnabled() {
		t.Fatal("example userAPI must be off")
	}
	if cfg.APNs != nil && cfg.APNs.Enabled {
		t.Fatal("example APNs must be off")
	}
	if cfg.APNsEnabled() {
		t.Fatal("APNsEnabled")
	}
}
