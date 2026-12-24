package config

import (
	"slices"
	"testing"

	"github.com/acoshift/grokwork/internal/grokrun"
)

// The chat is claude-only, and the config page must name the model that runs.
func TestProjectAgentModel(t *testing.T) {
	for _, tc := range []struct{ name, extra, want string }{
		{"nothing set", ``, ""},
		{"follows a claude task model", `, "model": "claude-opus-5-6-medium"`, "claude-opus-5-6-medium"},
		{"ignores a grok task model", `, "model": "grok-4.6-high"`, ""},
		{"beats the task model", `, "model": "claude-opus-5-6-medium", "projectAgentModel": "claude-sonnet-5-6-low"`, "claude-sonnet-5-6-low"},
		{"works beside a grok task model", `, "model": "grok-4.6-high", "projectAgentModel": "claude-sonnet-5-6-low"`, "claude-sonnet-5-6-low"},
		{"grok by hand", `, "model": "claude-opus-5-6-medium", "projectAgentModel": "grok-4.6-high"`, "claude-opus-5-6-medium"},
		{"claude alias by hand", `, "model": "claude-opus-5-6-medium", "projectAgentModel": "sonnet"`, "sonnet"},
		{"disabled", `, "model": "claude-opus-5-6-medium", "projectAgentModel": "claude-sonnet-5-6-low", "disabledModels": ["claude-sonnet-5-6-low"]`, "claude-opus-5-6-medium"},
		{"both disabled", `, "model": "claude-opus-5-6-medium", "projectAgentModel": "claude-sonnet-5-6-low", "disabledModels": ["claude-sonnet-5-6-low", "claude-opus-5-6-medium"]`, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg, err := loadAgentConfig(t, tc.extra)
			if err != nil {
				t.Fatal(err)
			}
			if got := cfg.ProjectAgentCLI(); got.Agent != grokrun.AgentClaude || got.Model != tc.want {
				t.Errorf("runs %s/%q, want claude/%q", got.Agent, got.Model, tc.want)
			}
			if got := cfg.Snapshot().ProjectAgentRuns; got != tc.want {
				t.Errorf("the page says %q, want %q", got, tc.want)
			}
		})
	}
}

func TestSetProjectAgentModel(t *testing.T) {
	cfg, err := loadAgentConfig(t, `, "model": "grok-4.6-high"`)
	if err != nil {
		t.Fatal(err)
	}
	set := func(c *Config, model string) error {
		return c.SetAgentSettings(AgentSettings{Agent: "grok", Model: "grok-4.6-high", ProjectAgentModel: model})
	}
	if err := set(cfg, "claude-sonnet-5-6-low"); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{"grok-4.6-high", "claude-invented"} {
		if err := set(cfg, bad); err == nil {
			t.Errorf("accepted %q", bad)
		}
	}
	// An unrelated save rewrites the whole file and must keep the setting.
	if err := cfg.SetGrokRunLimits(40, DefaultTimeoutMs); err != nil {
		t.Fatal(err)
	}
	reloaded, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if got := reloaded.Snapshot().ProjectAgentModel; got != "claude-sonnet-5-6-low" {
		t.Fatalf("after reload: %q", got)
	}
	if err := set(reloaded, ""); err != nil || reloaded.ProjectAgentCLI().Model != "" {
		t.Fatalf("clearing: err=%v model=%q", err, reloaded.ProjectAgentCLI().Model)
	}
}

// A name written into config.json by hand survives a save of the form, and the
// form offers nothing the chat cannot run on.
func TestProjectAgentModelByHand(t *testing.T) {
	cfg, err := loadAgentConfig(t, `, "projectAgentModel": "sonnet"`)
	if err != nil {
		t.Fatal(err)
	}
	if err := cfg.SetAgentSettings(AgentSettings{Agent: "grok", ProjectAgentModel: "sonnet"}); err != nil {
		t.Fatal(err)
	}
	groups := cfg.Snapshot().ProjectAgentModelGroups
	if len(groups) != 1 || groups[0].Agent != "claude" {
		t.Fatalf("groups=%+v", groups)
	}
	if !slices.ContainsFunc(groups[0].Choices, func(c ModelChoice) bool { return c.Value == "sonnet" && c.Selected }) {
		t.Fatal("the stored name is not offered")
	}
}
