package config

import (
	"encoding/json"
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
	for _, opt := range grokrun.ModelOptions() {
		if !cfg.ModelAllowed(opt.Value) {
			t.Errorf("%q disabled on a fresh config", opt.Value)
		}
	}
	if n := len(cfg.DisabledModelNames()); n != 0 {
		t.Fatalf("denylist=%d want empty", n)
	}
	if cfg.Snapshot().DisabledModelCount != 0 {
		t.Fatalf("snapshot count=%d", cfg.Snapshot().DisabledModelCount)
	}
}

func TestDisabledModelsRoundTripThroughLoadAndSave(t *testing.T) {
	cfg, err := loadAgentConfig(t, "")
	if err != nil {
		t.Fatal(err)
	}
	if err := cfg.SetModelDisabled("claude-opus-5-high", true); err != nil {
		t.Fatal(err)
	}
	if err := cfg.SetModelDisabled("grok-4.5-high", true); err != nil {
		t.Fatal(err)
	}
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
	if err := cfg.SetModelDisabled("claude-opus-5-high", true); err != nil {
		t.Fatal(err)
	}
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

func TestDisableAllClaudeAgentModels(t *testing.T) {
	cfg, err := loadAgentConfig(t, "")
	if err != nil {
		t.Fatal(err)
	}
	if err := cfg.SetAgentModelsDisabled("claude", true); err != nil {
		t.Fatal(err)
	}
	for _, opt := range grokrun.ModelOptions() {
		allowed := cfg.ModelAllowed(opt.Value)
		if opt.Agent == grokrun.AgentClaude && allowed {
			t.Errorf("claude %q still allowed", opt.Value)
		}
		if opt.Agent != grokrun.AgentClaude && !allowed {
			t.Errorf("%s %q was disabled with Claude", opt.Agent, opt.Value)
		}
	}

	// Individual re-enable of one Claude model after "disable all" works because
	// the store is the expanded list, not a parallel agent flag.
	if err := cfg.SetModelDisabled("claude-haiku-4-5-high", false); err != nil {
		t.Fatal(err)
	}
	if !cfg.ModelAllowed("claude-haiku-4-5-high") {
		t.Fatal("re-enable of one Claude model failed")
	}
	if cfg.ModelAllowed("claude-opus-5-high") {
		t.Fatal("sibling Claude model was re-enabled")
	}
}

func TestDisableGrokFamilyLeavesClaude(t *testing.T) {
	cfg, err := loadAgentConfig(t, "")
	if err != nil {
		t.Fatal(err)
	}
	if err := cfg.SetFamilyModelsDisabled("grok", "grok", true); err != nil {
		t.Fatal(err)
	}
	var grok, claude int
	for _, opt := range grokrun.ModelOptions() {
		allowed := cfg.ModelAllowed(opt.Value)
		switch opt.Agent {
		case grokrun.AgentGrok:
			grok++
			if allowed {
				t.Errorf("grok %q still allowed", opt.Value)
			}
		case grokrun.AgentClaude:
			claude++
			if !allowed {
				t.Errorf("claude %q was disabled with grok", opt.Value)
			}
		default:
			t.Errorf("unexpected agent %q on %q", opt.Agent, opt.Value)
		}
	}
	if grok == 0 || claude == 0 {
		t.Fatalf("catalog grok=%d claude=%d", grok, claude)
	}
	if err := cfg.SetFamilyModelsDisabled("cursor", "gpt", true); err == nil {
		t.Fatal("retired cursor agent must be refused")
	}
}

func TestPickerModelGroupsOmitsDisabledNames(t *testing.T) {
	cfg, err := loadAgentConfig(t, "")
	if err != nil {
		t.Fatal(err)
	}
	if err := cfg.SetModelDisabled("claude-opus-5-high", true); err != nil {
		t.Fatal(err)
	}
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

// The config page's defaults offer the same enabled set, even when the disabled
// name is the one saved: runs already treat it as unset.
func TestDefaultModelDropdownsOmitDisabledNames(t *testing.T) {
	const off, on = "claude-opus-5-high", "claude-haiku-4-5-high"
	cfg, err := loadAgentConfig(t, `, "agent": "grok", "model": "`+off+`", "summarizeModel": "`+off+`", "reviewModel": "`+off+`",
		"askModel": "`+off+`", "projectAgentModel": "`+off+`", "disabledModels": ["`+off+`"]`)
	if err != nil {
		t.Fatal(err)
	}
	snap := cfg.Snapshot()
	for name, groups := range map[string][]ModelGroup{
		"task": snap.ModelGroups, "title": snap.SummarizeModelGroups, "review": snap.ReviewModelGroups,
		"ask": snap.AskModelGroups, "project agent": snap.ProjectAgentModelGroups,
	} {
		seen := map[string]bool{}
		for _, g := range groups {
			for _, c := range g.Choices {
				seen[c.Value] = true
				if c.Selected {
					t.Errorf("%s: %q is selected, want the blank option", name, c.Value)
				}
			}
		}
		if seen[off] || !seen[on] {
			t.Errorf("%s: offers disabled=%v enabled=%v", name, seen[off], seen[on])
		}
	}
	if !snap.ModelDisabled(snap.Model) || snap.ModelDisabled(on) || snap.ModelDisabled("") {
		t.Error("ModelDisabled is wrong")
	}
	if snap.ModelAgentKnown || snap.SummarizeAgentKnown || snap.ReviewAgentKnown || snap.AskAgentKnown || snap.ModelAgent != "grok" {
		t.Errorf("the page names the CLI of a model that does not run: %+v", snap.ModelAgent)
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
		in.Agent = "grok"
		if err := cfg.SetAgentSettings(in); err == nil || !strings.Contains(err.Error(), "is disabled") {
			t.Errorf("%s: err=%v", name, err)
		}
	}
	// API clients send back what they read, so the stored name must still save.
	if err := cfg.SetAgentSettings(AgentSettings{Agent: "grok", ReviewModel: off}); err != nil {
		t.Fatal(err)
	}
}

func TestRequestedAgentCLIRejectsDisabledName(t *testing.T) {
	cfg, err := loadAgentConfig(t, `, "model": "grok-4.5-high"`)
	if err != nil {
		t.Fatal(err)
	}
	if err := cfg.SetModelDisabled("claude-opus-5-high", true); err != nil {
		t.Fatal(err)
	}
	if _, err := cfg.RequestedAgentCLI("claude-opus-5-high"); err == nil {
		t.Fatal("disabled curated name must be refused")
	}
	got, err := cfg.RequestedAgentCLI("grok-4.5-high")
	if err != nil || got.Model != "grok-4.5-high" {
		t.Fatalf("enabled name: cli=%+v err=%v", got, err)
	}
}

func TestUnstampedResolutionSkipsDisabledDefault(t *testing.T) {
	cfg, err := loadAgentConfig(t, `, "agent": "grok", "model": "claude-opus-5-high"`)
	if err != nil {
		t.Fatal(err)
	}
	before := cfg.ResolveAgentCLI("")
	if before.Model != "claude-opus-5-high" || before.Agent != grokrun.AgentClaude {
		t.Fatalf("before disable cli=%+v", before)
	}
	if err := cfg.SetModelDisabled("claude-opus-5-high", true); err != nil {
		t.Fatal(err)
	}
	got := cfg.ResolveAgentCLI("")
	if got.Model == "claude-opus-5-high" {
		t.Fatalf("unstamped resolution returned the disabled default: %+v", got)
	}
	empty, err := cfg.RequestedAgentCLI("")
	if err != nil {
		t.Fatal(err)
	}
	if empty.Model == "claude-opus-5-high" {
		t.Fatalf("empty request returned the disabled default: %+v", empty)
	}
}

func TestPinnedAgentCLIIgnoresDisable(t *testing.T) {
	cfg, err := loadAgentConfig(t, `, "model": "grok-4.5-high"`)
	if err != nil {
		t.Fatal(err)
	}
	if err := cfg.SetModelDisabled("claude-opus-5-high", true); err != nil {
		t.Fatal(err)
	}
	got := cfg.PinnedAgentCLI("claude", "claude-opus-5-high")
	if got.Agent != grokrun.AgentClaude || got.Model != "claude-opus-5-high" {
		t.Fatalf("pinned cli=%+v, stamped model must survive a later disable", got)
	}
}

func TestModelAvailabilityIsFlatPerAgent(t *testing.T) {
	cfg, err := loadAgentConfig(t, "")
	if err != nil {
		t.Fatal(err)
	}
	var sawGrok, sawClaude bool
	for _, g := range cfg.ModelAvailability() {
		if g.Agent == "cursor" {
			t.Fatal("cursor must not be an availability group")
		}
		if g.ShowFamilies {
			t.Fatalf("%s is one family; the page must not extra-group it", g.Agent)
		}
		if len(g.Families) == 0 || len(g.Families[0].Choices) == 0 {
			t.Fatalf("%s block is empty", g.Agent)
		}
		switch g.Agent {
		case "grok":
			sawGrok = true
		case "claude":
			sawClaude = true
		}
	}
	if !sawGrok || !sawClaude {
		t.Fatalf("availability grok=%v claude=%v", sawGrok, sawClaude)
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

func TestDisableRejectsUnknownNameAndEmptyAgent(t *testing.T) {
	cfg, err := loadAgentConfig(t, "")
	if err != nil {
		t.Fatal(err)
	}
	if err := cfg.SetModelDisabled("gpt-9", true); err == nil {
		t.Fatal("unknown name must be refused")
	}
	if err := cfg.SetAgentModelsDisabled("", true); err == nil {
		t.Fatal("empty agent must be refused (ParseAgent treats empty as grok)")
	}
	if err := cfg.SetFamilyModelsDisabled("grok", "", true); err == nil {
		t.Fatal("empty family must be refused")
	}
}

func TestEffectiveReviewModelSkipsDisabled(t *testing.T) {
	cfg, err := loadAgentConfig(t, `, "model": "grok-4.5-high", "reviewModel": "claude-opus-5-high"`)
	if err != nil {
		t.Fatal(err)
	}
	if err := cfg.SetModelDisabled("claude-opus-5-high", true); err != nil {
		t.Fatal(err)
	}
	if got := cfg.EffectiveReviewModel(); got != "grok-4.5-high" {
		t.Fatalf("effective review=%q want the task model", got)
	}
	if err := cfg.SetModelDisabled("grok-4.5-high", true); err != nil {
		t.Fatal(err)
	}
	if got := cfg.EffectiveReviewModel(); got != "" {
		t.Fatalf("both disabled: effective review=%q want empty", got)
	}
}

func TestEffectiveAskModelSkipsDisabled(t *testing.T) {
	cfg, err := loadAgentConfig(t, `, "model": "grok-4.5-high", "reviewModel": "claude-opus-5-high", "askModel": "grok-4.6-high"`)
	if err != nil {
		t.Fatal(err)
	}
	if err := cfg.SetModelDisabled("grok-4.6-high", true); err != nil {
		t.Fatal(err)
	}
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
	if err := cfg.SetModelDisabled("claude-opus-5-high", true); err != nil {
		t.Fatal(err)
	}
	if got := cfg.EffectiveAskModel(); got != "grok-4.5-high" {
		t.Fatalf("effective ask=%q want the task model", got)
	}
	if err := cfg.SetModelDisabled("grok-4.5-high", true); err != nil {
		t.Fatal(err)
	}
	if got := cfg.EffectiveAskModel(); got != "" {
		t.Fatalf("all disabled: effective ask=%q want empty", got)
	}
}

func TestSnapshotCarriesModelAvailability(t *testing.T) {
	cfg, err := loadAgentConfig(t, "")
	if err != nil {
		t.Fatal(err)
	}
	if err := cfg.SetModelDisabled("grok-4.5-high", true); err != nil {
		t.Fatal(err)
	}
	snap := cfg.Snapshot()
	if snap.DisabledModelCount != 1 {
		t.Fatalf("count=%d", snap.DisabledModelCount)
	}
	if len(snap.ModelAvailability) == 0 {
		t.Fatal("snapshot missing availability groups")
	}
	found := false
	for _, g := range snap.ModelAvailability {
		for _, f := range g.Families {
			for _, c := range f.Choices {
				if c.Value == "grok-4.5-high" {
					found = true
					if c.Enabled {
						t.Fatal("snapshot still marks grok-4.5 enabled")
					}
				}
			}
		}
	}
	if !found {
		t.Fatal("snapshot availability missing grok-4.5")
	}
}

func TestRequestedAgentCLIDisabledErrorMatchesUncurated(t *testing.T) {
	cfg, err := loadAgentConfig(t, "")
	if err != nil {
		t.Fatal(err)
	}
	if err := cfg.SetModelDisabled("grok-4.6-high", true); err != nil {
		t.Fatal(err)
	}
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
