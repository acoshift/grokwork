package config

import (
	"slices"
	"strings"
	"testing"

	"github.com/acoshift/grokwork/internal/grokrun"
)

// Only a named model puts the chat on grok, never the fallback agent, and the
// config page must name the model that runs.
func TestProjectAgentModel(t *testing.T) {
	for _, tc := range []struct{ name, extra, want string }{
		{"nothing set", ``, ""},
		{"grok as the fallback agent only", `, "agent": "grok"`, ""},
		{"a name neither CLI owns", `, "agent": "grok", "model": "my-custom-model"`, ""},
		{"follows a claude task model", `, "model": "claude-opus-5-6-medium"`, "claude-opus-5-6-medium"},
		{"follows a grok task model", `, "model": "grok-4.6-high"`, "grok-4.6-high"},
		{"beats the task model", `, "model": "claude-opus-5-6-medium", "projectAgentModel": "claude-sonnet-5-6-low"`, "claude-sonnet-5-6-low"},
		{"works beside a grok task model", `, "model": "grok-4.6-high", "projectAgentModel": "claude-sonnet-5-6-low"`, "claude-sonnet-5-6-low"},
		{"grok beside a claude task model", `, "model": "claude-opus-5-6-medium", "projectAgentModel": "grok-4.6-high"`, "grok-4.6-high"},
		{"grok disabled", `, "model": "claude-opus-5-6-medium", "projectAgentModel": "grok-4.6-high", "disabledModels": ["grok-4.6-high"]`, "claude-opus-5-6-medium"},
		{"claude alias by hand", `, "model": "claude-opus-5-6-medium", "projectAgentModel": "sonnet"`, "sonnet"},
		{"disabled", `, "model": "claude-opus-5-6-medium", "projectAgentModel": "claude-sonnet-5-6-low", "disabledModels": ["claude-sonnet-5-6-low"]`, "claude-opus-5-6-medium"},
		{"both disabled", `, "model": "claude-opus-5-6-medium", "projectAgentModel": "claude-sonnet-5-6-low", "disabledModels": ["claude-sonnet-5-6-low", "claude-opus-5-6-medium"]`, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg, err := loadAgentConfig(t, tc.extra)
			if err != nil {
				t.Fatal(err)
			}
			agent := grokrun.AgentClaude
			if strings.HasPrefix(tc.want, "grok") {
				agent = grokrun.AgentGrok
			}
			if got := cfg.ProjectAgentCLI(); got.Agent != agent || got.Model != tc.want {
				t.Errorf("runs %s/%q, want %s/%q", got.Agent, got.Model, agent, tc.want)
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
	if err := set(cfg, "grok-4.6-high"); err != nil {
		t.Fatal(err)
	}
	if err := set(cfg, "claude-sonnet-5-6-low"); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{"my-custom-model", "claude-invented"} {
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
	if err := set(reloaded, ""); err != nil || reloaded.ProjectAgentCLI().Model != "grok-4.6-high" {
		t.Fatalf("clearing: err=%v model=%q", err, reloaded.ProjectAgentCLI().Model)
	}
}

// A name written into config.json by hand survives a save of the form.
func TestProjectAgentModelByHand(t *testing.T) {
	cfg, err := loadAgentConfig(t, `, "projectAgentModel": "sonnet"`)
	if err != nil {
		t.Fatal(err)
	}
	if err := cfg.SetAgentSettings(AgentSettings{Agent: "grok", ProjectAgentModel: "sonnet"}); err != nil {
		t.Fatal(err)
	}
	groups := cfg.Snapshot().ProjectAgentModelGroups
	i := slices.IndexFunc(groups, func(g ModelGroup) bool { return g.Agent == "claude" })
	if i < 0 || len(groups) != 2 {
		t.Fatalf("groups=%+v", groups)
	}
	if !slices.ContainsFunc(groups[i].Choices, func(c ModelChoice) bool { return c.Value == "sonnet" && c.Selected }) {
		t.Fatal("the stored name is not offered")
	}
}
