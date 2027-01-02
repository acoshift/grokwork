package config

import (
	"encoding/json"
	"os"
	"testing"
)

// TestExampleConfigParses pins that config.example.json — the file operators
// copy — still round-trips through the real types. A doc example that cannot
// load is worse than no example.
func TestExampleConfigParses(t *testing.T) {
	raw, err := os.ReadFile("../../config.example.json")
	if err != nil {
		t.Fatal(err)
	}
	var cfg Config
	if err := json.Unmarshal(raw, &cfg); err != nil {
		t.Fatalf("config.example.json does not parse: %v", err)
	}
	pc, ok := cfg.Projects["app"]
	if !ok {
		t.Fatal("example lost the app project")
	}
	if pc.Deploy == nil {
		t.Fatal("example deploy block was dropped by normalization")
	}
	prod := pc.Deploy.Environments["prod"]
	if prod == nil || prod.RequireCapability != "approve" {
		t.Fatalf("example prod policy = %+v", prod)
	}
	if len(prod.AllowedRefs) != 1 || prod.AllowedRefs[0] != "main" {
		t.Fatalf("example prod allowedRefs = %v", prod.AllowedRefs)
	}
	// The example marks DB_URL secret with an empty value; normalization keeps
	// the marking (the key exists) but it contributes no redaction target.
	if !prod.IsSecretKey("DB_URL") {
		t.Fatalf("example lost the DB_URL secret marking: %v", prod.SecretKeys)
	}
	if vals := prod.SecretValues(); len(vals) != 0 {
		t.Fatalf("an empty secret value became a redaction target %v; it would match everywhere", vals)
	}
	if cfg.MaxConcurrentDeploys == nil || *cfg.MaxConcurrentDeploys != 4 {
		t.Fatalf("example maxConcurrentDeploys = %v", cfg.MaxConcurrentDeploys)
	}
	if cfg.Model != "grok-4.6-high" {
		t.Fatalf("example model = %q, want grok-4.6-high", cfg.Model)
	}
}

// The file as people copy it, with only what the README tells them to change.
func TestExampleConfigStarts(t *testing.T) {
	raw, err := os.ReadFile("../../config.example.json")
	if err != nil {
		t.Fatal(err)
	}
	var settings map[string]any
	if err := json.Unmarshal(raw, &settings); err != nil {
		t.Fatal(err)
	}
	settings["webPublicBaseURL"] = "http://127.0.0.1:8787"
	login := settings["webAuth"].(map[string]any)
	login["adminDiscordIds"] = []string{"github:1"}
	login["providers"].(map[string]any)["github"] = map[string]string{"clientId": "id", "clientSecret": "secret"}
	writeStartConfig(t, settings)
	cfg, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if !cfg.WebAuthEnabled() || cfg.DiscordEnabled() {
		t.Fatalf("login=%v discord=%v", cfg.WebAuthEnabled(), cfg.DiscordEnabled())
	}
}
