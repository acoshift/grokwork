package config

import (
	"errors"
	"slices"
	"testing"

	"github.com/acoshift/grokwork/internal/grokrun"
)

func autoConfig(t *testing.T) *Config {
	t.Helper()
	cfg, err := loadAgentConfig(t, "")
	if err != nil {
		t.Fatal(err)
	}
	if err := cfg.SetAgentSettings(AgentSettings{Model: "Auto", Auto: &AutoModel{
		Light:    []string{"claude-haiku-5-5-high"},
		Standard: []string{"claude-opus-5-6-medium", " grok-4.7-high ", "claude-opus-5-6-medium"},
	}}); err != nil {
		t.Fatal(err)
	}
	return cfg
}

// "auto" is no model, so it must never reach a CLI or a label that names one.
func TestAutoNeverReachesACLI(t *testing.T) {
	cfg := autoConfig(t)
	reloaded, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	const first = "claude-opus-5-6-medium"
	must := func(cli AgentCLI, err error) AgentCLI {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
		return cli
	}
	for _, c := range []*Config{cfg, reloaded} {
		if !c.AutoTaskModel() || !slices.Equal(c.AutoModelSettings().Standard, []string{first, "grok-4.7-high"}) {
			t.Fatalf("settings=%+v", c.AutoModelSettings())
		}
		for name, got := range map[string]AgentCLI{
			"task":          must(c.TaskAgentCLI()),
			"requested":     must(c.RequestedAgentCLI("")),
			"review":        must(c.ReviewAgentCLI("")),
			"ask":           must(c.AskAgentCLI("")),
			"resolve":       c.ResolveAgentCLI(""),
			"project agent": c.ProjectAgentCLI(),
			"title":         c.ResolveSummarizeCLI(""),
			"judge":         must(c.AutoClassifierCLI()),
		} {
			if got.Model != first || got.Agent != grokrun.AgentClaude {
				t.Errorf("%s: %+v", name, got)
			}
		}
		// A session from before agents were recorded runs on grok.
		if got := c.PinnedAgentCLI("", ""); got.Agent != grokrun.AgentGrok || got.Model != "" {
			t.Errorf("unstamped: %+v", got)
		}
		if got := c.PinnedAgentCLI("grok", "auto"); got.Model != "" {
			t.Errorf("stamped auto: %+v", got)
		}
		if c.EffectiveReviewModel() != first || c.EffectiveAskModel() != first || c.DefaultAgent() != grokrun.AgentClaude || !c.UsesAgent(grokrun.AgentGrok) {
			t.Error("labels do not name the first standard model")
		}
		for _, r := range c.Snapshot().ModelRates {
			if r.Model == ModelAuto {
				t.Error("auto has a price")
			}
		}
	}
	if _, err := cfg.RequestedAgentCLI(ModelAuto); err == nil {
		t.Error("a session asked for auto by name")
	}
}

func TestAutoSkipsDisabledModels(t *testing.T) {
	cfg := autoConfig(t)
	if err := cfg.SetDisabledModels([]string{"claude-opus-5-6-medium"}); err != nil {
		t.Fatal(err)
	}
	if cli, err := cfg.TaskAgentCLI(); err != nil || cli.Model != "grok-4.7-high" {
		t.Fatalf("cli=%+v err=%v", cli, err)
	}
	if got := cfg.AutoCandidates()[grokrun.TaskStandard]; len(got) != 1 {
		t.Fatalf("candidates=%+v", got)
	}
	if err := cfg.SetDisabledModels([]string{"claude-opus-5-6-medium", "grok-4.7-high"}); err != nil {
		t.Fatal(err)
	}
	if _, err := cfg.TaskAgentCLI(); !errors.Is(err, ErrNoTaskModel) {
		t.Fatalf("err=%v", err)
	}
}

func TestSetAutoModel(t *testing.T) {
	cfg := autoConfig(t)
	std := []string{"grok-4.7-high"}
	for name, in := range map[string]AgentSettings{
		"no standard model": {Model: ModelAuto, Auto: &AutoModel{Light: std}},
		"unknown model":     {Model: ModelAuto, Auto: &AutoModel{Standard: []string{"grok-4.7-high", "auto"}}},
		"unknown judge":     {Model: ModelAuto, Auto: &AutoModel{Standard: std, ClassifierModel: "nope"}},
		"0 percent":         {Model: ModelAuto, Auto: &AutoModel{Standard: std, MaxUsedPercent: new(0)}},
		"101 percent":       {Model: ModelAuto, Auto: &AutoModel{Standard: std, MaxUsedPercent: new(101)}},
		"auto for reviews":  {Model: ModelAuto, ReviewModel: ModelAuto},
	} {
		if err := cfg.SetAgentSettings(in); err == nil {
			t.Errorf("%s: saved", name)
		}
	}
	// Nil keeps the lists, also while Auto is off.
	for _, model := range []string{ModelAuto, "grok-4.7-high", ModelAuto} {
		if err := cfg.SetAgentSettings(AgentSettings{Model: model}); err != nil {
			t.Fatal(err)
		}
		if len(cfg.AutoModelSettings().Standard) != 2 || cfg.AutoMaxUsedPercent() != 85 {
			t.Fatalf("model %s: settings=%+v", model, cfg.AutoModelSettings())
		}
	}
}
