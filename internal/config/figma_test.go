package config

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf8"
)

func TestProjectFigmaAccessorsAndEnv(t *testing.T) {
	dir := t.TempDir()
	cfg := &Config{
		Projects: ProjectsMap{
			"homeconnect": {
				Path: filepath.Join(dir, "hc"),
				Figma: &ProjectFigmaConfig{
					Enabled:      true,
					AccountLabel: "  Acme   org  ",
				},
			},
			"plain": {Path: filepath.Join(dir, "p")},
		},
		ConfigPath: filepath.Join(dir, "config.json"),
	}
	if err := os.MkdirAll(filepath.Join(dir, "hc"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(dir, "p"), 0o755); err != nil {
		t.Fatal(err)
	}

	if !cfg.ProjectFigmaEnabled("homeconnect") {
		t.Fatal("expected enabled")
	}
	if cfg.ProjectFigmaEnabled("plain") {
		t.Fatal("plain should be off")
	}
	if cfg.ProjectFigmaAccountLabel("homeconnect") != "Acme org" {
		t.Fatalf("label=%q", cfg.ProjectFigmaAccountLabel("homeconnect"))
	}
	if cfg.ProjectFigmaAPIKey("homeconnect") != "" {
		t.Fatal("no token yet")
	}
	t.Setenv("FIGMA_TOKEN_HOMECONNECT", "from-env")
	if got := cfg.ProjectFigmaAPIKey("homeconnect"); got != "from-env" {
		t.Fatalf("env token=%q", got)
	}
	if !cfg.ProjectFigmaCanResolve("homeconnect") {
		t.Fatal("can resolve with env")
	}
	if cfg.ProjectFigmaCanResolve("plain") {
		t.Fatal("plain has no token and is not enabled")
	}

	if err := cfg.SetProjectFigma("homeconnect", true, "alice", "from-config", false); err != nil {
		t.Fatal(err)
	}
	if got := cfg.ProjectFigmaAPIKey("homeconnect"); got != "from-config" {
		t.Fatalf("config wins over env: %q", got)
	}
	if cfg.ProjectFigmaAccountLabel("homeconnect") != "alice" {
		t.Fatal(cfg.ProjectFigmaAccountLabel("homeconnect"))
	}

	// Empty apiKey on set leaves the token unchanged.
	if err := cfg.SetProjectFigma("homeconnect", true, "bob", "", false); err != nil {
		t.Fatal(err)
	}
	if cfg.ProjectFigmaAPIKey("homeconnect") != "from-config" {
		t.Fatal("token cleared unexpectedly")
	}
	if cfg.ProjectFigmaAccountLabel("homeconnect") != "bob" {
		t.Fatal(cfg.ProjectFigmaAccountLabel("homeconnect"))
	}

	if err := cfg.SetProjectFigma("homeconnect", true, "bob", "", true); err != nil {
		t.Fatal(err)
	}
	if cfg.ProjectFigmaAPIKey("homeconnect") != "from-env" {
		t.Fatalf("cleared config token should fall through to env, got %q", cfg.ProjectFigmaAPIKey("homeconnect"))
	}

	if err := cfg.SetProjectFigma("homeconnect", true, strings.Repeat("a", 81), "k", false); err == nil {
		t.Fatal("expected long label to be refused")
	}
	if err := cfg.SetProjectFigma("homeconnect", true, "figd_secret", "k", false); err == nil {
		t.Fatal("expected token-shaped label to be refused")
	}
	if err := cfg.SetProjectFigma("homeconnect", true, "same", "same", false); err == nil {
		t.Fatal("expected label equal to the token to be refused")
	}
}

func TestProjectFigmaLoadCapsAccountLabel(t *testing.T) {
	raw := []byte(`{
		"app": {
			"path": "/tmp/app",
			"figma": {"enabled": true, "apiKey": "k", "accountLabel": "` + strings.Repeat("a", 200) + `"}
		}
	}`)
	var m ProjectsMap
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatal(err)
	}
	fg := m["app"].Figma
	if fg == nil || utf8.RuneCountInString(fg.AccountLabel) != figmaAccountLabelMax || fg.APIKey != "k" {
		t.Fatalf("%+v", fg)
	}
}

func TestProjectFigmaRoundTripSurvivesUnrelatedSave(t *testing.T) {
	cfg, path := actionsTestConfig(t)
	if err := cfg.SetProjectFigma("app", true, "Acme org", "figd_secret_token", false); err != nil {
		t.Fatal(err)
	}
	// An unrelated save goes through cloneProjectsMap and MarshalJSON's outObj.
	// A field missing from either is dropped here.
	if err := cfg.SetProjectLinear("app", true, "ENG", "lin-key", false); err != nil {
		t.Fatal(err)
	}
	again := reloadConfig(t, path)
	fg := again.Projects["app"].Figma
	if fg == nil || !fg.Enabled || fg.APIKey != "figd_secret_token" || fg.AccountLabel != "Acme org" {
		t.Fatalf("figma lost on unrelated save: %+v", again.Projects["app"])
	}
	lin := again.Projects["app"].Linear
	if lin == nil || lin.TeamKey != "ENG" || lin.APIKey != "lin-key" {
		t.Fatalf("linear lost: %+v", lin)
	}

	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !json.Valid(raw) {
		t.Fatal("config is not json")
	}
	// The on-disk file holds the secret; the snapshot the UI reads must not.
	again.ConfigPath = path
	item := projectItemFor(again, "app")
	if !item.FigmaAPIKeySet || item.FigmaAccountLabel != "Acme org" || !item.FigmaEnabled {
		t.Fatalf("snapshot=%+v", item)
	}
	if item.FigmaEnvHint != "FIGMA_TOKEN_APP" {
		t.Fatalf("hint=%q", item.FigmaEnvHint)
	}
}

func projectItemFor(cfg *Config, name string) ProjectItem {
	for _, item := range cfg.Snapshot().Projects {
		if item.Name == name {
			return item
		}
	}
	return ProjectItem{}
}
