package config

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/acoshift/grokwork/internal/grokrun"
)

func TestFreshConfigTreatsEveryCuratedModelEnabled(t *testing.T) {
	cfg, err := loadAgentConfig(t, "")
	if err != nil {
		t.Fatal(err)
	}
	for _, opt := range grokrun.DefaultModels() {
		if !cfg.ModelAllowed(opt.Value) {
			t.Errorf("%q disabled on a fresh config", opt.Value)
		}
	}
	if n := len(cfg.DisabledModelNames()); n != 0 {
		t.Fatalf("denylist=%d want empty", n)
	}
}

func disableModel(t *testing.T, cfg *Config, name string) {
	t.Helper()
	if err := cfg.SetDisabledModels(append(cfg.DisabledModelNames(), name)); err != nil {
		t.Fatal(err)
	}
}

func TestDisabledModelsRoundTripThroughLoadAndSave(t *testing.T) {
	cfg, err := loadAgentConfig(t, "")
	if err != nil {
		t.Fatal(err)
	}
	disableModel(t, cfg, "claude-opus-5-high")
	disableModel(t, cfg, "grok-4.5-high")
	if cfg.ModelAllowed("claude-opus-5-high") || cfg.ModelAllowed("grok-4.5-high") {
		t.Fatal("names still allowed after disable")
	}
	if !cfg.ModelAllowed("grok-4.6-high") {
		t.Fatal("unrelated name was disabled")
	}

	reloaded, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if reloaded.ModelAllowed("claude-opus-5-high") || reloaded.ModelAllowed("grok-4.5-high") {
		t.Fatal("disable did not survive reload")
	}
	if !reloaded.ModelAllowed("grok-4.6-high") {
		t.Fatal("unrelated name disabled after reload")
	}
}

// saveLocked must persist the denylist or the next unrelated config write from
// the web UI silently re-enables every model the operator turned off.
func TestSaveLockedPreservesDisabledModels(t *testing.T) {
	cfg, err := loadAgentConfig(t, "")
	if err != nil {
		t.Fatal(err)
	}
	disableModel(t, cfg, "claude-opus-5-high")
	// An unrelated save is the trap: dropping disabledModels from the marshal
	// whitelist would wipe the denylist while leaving rates intact.
	if err := cfg.SetModelRates(map[string]ModelRate{
		"grok-4.5": {InputPerMTok: rate(3), OutputPerMTok: rate(15)},
	}); err != nil {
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
	if !slices.Contains(again.DisabledModels, "claude-opus-5-high") {
		t.Fatalf("denylist lost on unrelated save: %s", raw)
	}
	if _, ok := again.ModelRates["grok-4.5"]; !ok {
		t.Fatal("rates were not saved either")
	}

	if err := cfg.SetDisabledModels(nil); err != nil {
		t.Fatal(err)
	}
	raw2, err := os.ReadFile(cfg.ConfigPath)
	if err != nil {
		t.Fatal(err)
	}
	var probe map[string]json.RawMessage
	if err := json.Unmarshal(raw2, &probe); err != nil {
		t.Fatal(err)
	}
	if _, ok := probe["disabledModels"]; ok {
		t.Fatalf("cleared denylist must be omitted: %s", raw2)
	}
}

func TestPickerModelGroupsOmitsDisabledNames(t *testing.T) {
	cfg, err := loadAgentConfig(t, "")
	if err != nil {
		t.Fatal(err)
	}
	disableModel(t, cfg, "claude-opus-5-high")
	seen := map[string]bool{}
	for _, g := range cfg.PickerModelGroups("") {
		for _, c := range g.Choices {
			seen[c.Value] = true
		}
	}
	if seen["claude-opus-5-high"] {
		t.Fatal("picker still lists a disabled name")
	}
	if !seen["claude-haiku-4-5-high"] || !seen["grok-4.6-high"] {
		t.Fatalf("picker dropped an enabled name: %v", seen)
	}
}

// The disabled name is not offered even when it is the one saved: runs already
// treat it as unset.
func TestPickerModelGroupsOmitsADisabledDefault(t *testing.T) {
	const off, on = "claude-opus-5-high", "claude-haiku-4-5-high"
	cfg, err := loadAgentConfig(t, `, "model": "`+off+`", "disabledModels": ["`+off+`"]`)
	if err != nil {
		t.Fatal(err)
	}
	seen := map[string]bool{}
	for _, g := range cfg.PickerModelGroups(off) {
		for _, c := range g.Choices {
			seen[c.Value] = true
			if c.Selected {
				t.Errorf("%q is selected, want the blank option", c.Value)
			}
		}
	}
	if seen[off] || !seen[on] {
		t.Errorf("offers disabled=%v enabled=%v", seen[off], seen[on])
	}
}

func TestProjectAgentCompactTokens(t *testing.T) {
	cfg, err := loadAgentConfig(t, "")
	if err != nil {
		t.Fatal(err)
	}
	for _, n := range []int{-1, 1, 99_999, 1_000_001} {
		if err := cfg.SetAgentSettings(AgentSettings{ProjectAgentCompact: n}); err == nil {
			t.Errorf("%d was accepted", n)
		}
	}
	for _, n := range []int{300_000, 0} {
		if err := cfg.SetAgentSettings(AgentSettings{ProjectAgentCompact: n}); err != nil || cfg.ProjectAgentCompactAt() != n || cfg.Snapshot().ProjectAgentCompactTokens != n {
			t.Errorf("%d: %v, now %d", n, err, cfg.ProjectAgentCompactAt())
		}
	}
}

func TestSetAgentSettingsRefusesDisabledName(t *testing.T) {
	const off = "claude-opus-5-high"
	cfg, err := loadAgentConfig(t, `, "reviewModel": "`+off+`", "disabledModels": ["`+off+`"]`)
	if err != nil {
		t.Fatal(err)
	}
	for name, in := range map[string]AgentSettings{
		"task": {Model: off}, "title": {SummarizeModel: off}, "ask": {AskModel: off}, "project agent": {ProjectAgentModel: off},
	} {
		if err := cfg.SetAgentSettings(in); err == nil || !strings.Contains(err.Error(), "is disabled") {
			t.Errorf("%s: err=%v", name, err)
		}
	}
	// API clients send back what they read, so the stored name must still save.
	if err := cfg.SetAgentSettings(AgentSettings{ReviewModel: off}); err != nil {
		t.Fatal(err)
	}
}

func TestRequestedAgentCLIRejectsDisabledName(t *testing.T) {
	cfg, err := loadAgentConfig(t, `, "model": "grok-4.5-high"`)
	if err != nil {
		t.Fatal(err)
	}
	disableModel(t, cfg, "claude-opus-5-high")
	if _, err := cfg.RequestedAgentCLI("claude-opus-5-high"); err == nil {
		t.Fatal("disabled curated name must be refused")
	}
	got, err := cfg.RequestedAgentCLI("grok-4.5-high")
	if err != nil || got.Model != "grok-4.5-high" {
		t.Fatalf("enabled name: cli=%+v err=%v", got, err)
	}
}

func TestUnstampedResolutionSkipsDisabledDefault(t *testing.T) {
	cfg, err := loadAgentConfig(t, `, "model": "claude-opus-5-high"`)
	if err != nil {
		t.Fatal(err)
	}
	before := cfg.ResolveAgentCLI("")
	if before.Model != "claude-opus-5-high" || before.Agent != grokrun.AgentClaude {
		t.Fatalf("before disable cli=%+v", before)
	}
	disableModel(t, cfg, "claude-opus-5-high")
	got := cfg.ResolveAgentCLI("")
	if got.Model == "claude-opus-5-high" {
		t.Fatalf("unstamped resolution returned the disabled default: %+v", got)
	}
	if _, err := cfg.RequestedAgentCLI(""); !errors.Is(err, ErrNoTaskModel) {
		t.Fatalf("an empty request must be refused: err=%v", err)
	}
}

func TestPinnedAgentCLIIgnoresDisable(t *testing.T) {
	cfg, err := loadAgentConfig(t, `, "model": "grok-4.5-high"`)
	if err != nil {
		t.Fatal(err)
	}
	disableModel(t, cfg, "claude-opus-5-high")
	got := cfg.PinnedAgentCLI("claude", "claude-opus-5-high")
	if got.Agent != grokrun.AgentClaude || got.Model != "claude-opus-5-high" {
		t.Fatalf("pinned cli=%+v, stamped model must survive a later disable", got)
	}
}

func TestLoadDropsUnknownDisabledNames(t *testing.T) {
	dir := t.TempDir()
	proj := filepath.Join(dir, "p")
	if err := os.MkdirAll(proj, 0o755); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "config.json")
	raw := `{
		"discordToken": "tok",
		"projects": { "p": "` + proj + `" },
		"channels": { "c1": "p" },
		"webAuth": {"enabled": false},
		"disabledModels": ["claude-opus-5-high", "not-a-real-model", "claude-opus-5-high"]
	}`
	if err := os.WriteFile(path, []byte(raw), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GROK_WORK_CONFIG", path)
	t.Setenv("DISCORD_BOT_TOKEN", "")
	t.Setenv("GROK_WORK_HTTP_LISTEN", "")
	cfg, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	got := cfg.DisabledModelNames()
	if len(got) != 1 || got[0] != "claude-opus-5-high" {
		t.Fatalf("normalized denylist=%v", got)
	}
}

func TestEffectiveReviewModelSkipsDisabled(t *testing.T) {
	cfg, err := loadAgentConfig(t, `, "model": "grok-4.5-high", "reviewModel": "claude-opus-5-high"`)
	if err != nil {
		t.Fatal(err)
	}
	disableModel(t, cfg, "claude-opus-5-high")
	if got := cfg.EffectiveReviewModel(); got != "grok-4.5-high" {
		t.Fatalf("effective review=%q want the task model", got)
	}
	disableModel(t, cfg, "grok-4.5-high")
	if got := cfg.EffectiveReviewModel(); got != "" {
		t.Fatalf("both disabled: effective review=%q want empty", got)
	}
}

func TestEffectiveAskModelSkipsDisabled(t *testing.T) {
	cfg, err := loadAgentConfig(t, `, "model": "grok-4.5-high", "reviewModel": "claude-opus-5-high", "askModel": "grok-4.6-high"`)
	if err != nil {
		t.Fatal(err)
	}
	disableModel(t, cfg, "grok-4.6-high")
	if got := cfg.EffectiveAskModel(); got != "claude-opus-5-high" {
		t.Fatalf("effective ask=%q want the review model", got)
	}
	cli, err := cfg.AskAgentCLI("")
	if err != nil {
		t.Fatal(err)
	}
	if cli.Model != "claude-opus-5-high" {
		t.Fatalf("ask cli model=%q want the review model", cli.Model)
	}
	disableModel(t, cfg, "claude-opus-5-high")
	if got := cfg.EffectiveAskModel(); got != "grok-4.5-high" {
		t.Fatalf("effective ask=%q want the task model", got)
	}
	disableModel(t, cfg, "grok-4.5-high")
	if got := cfg.EffectiveAskModel(); got != "" {
		t.Fatalf("all disabled: effective ask=%q want empty", got)
	}
}

func TestRequestedAgentCLIDisabledErrorMatchesUncurated(t *testing.T) {
	cfg, err := loadAgentConfig(t, "")
	if err != nil {
		t.Fatal(err)
	}
	disableModel(t, cfg, "grok-4.6-high")
	_, uncurated := cfg.RequestedAgentCLI("gpt-9")
	_, disabled := cfg.RequestedAgentCLI("grok-4.6-high")
	if uncurated == nil || disabled == nil {
		t.Fatal("both must error")
	}
	if !strings.Contains(uncurated.Error(), "not a known model") ||
		!strings.Contains(disabled.Error(), "not a known model") {
		t.Fatalf("errors must match: uncurated=%v disabled=%v", uncurated, disabled)
	}
}
