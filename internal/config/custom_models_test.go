package config

import (
	"slices"
	"strings"
	"testing"

	"github.com/acoshift/grokwork/internal/grokrun"
)

func TestAddedModelCanBeUsedEverywhere(t *testing.T) {
	cfg, err := loadAgentConfig(t, `, "model": "grok-4.5-high"`)
	if err != nil {
		t.Fatal(err)
	}
	const added = "grok/gpt-6.2-sol-low"
	if _, err := cfg.RequestedAgentCLI(added); err == nil {
		t.Fatal("a model that nobody added was accepted")
	}
	if err := cfg.AddModels([]string{added, "claude-opus-9-high"}); err != nil {
		t.Fatal(err)
	}
	if cfg, err = Load(); err != nil { // it is stored
		t.Fatal(err)
	}
	cli, err := cfg.RequestedAgentCLI(added)
	if err != nil || cli.Agent != grokrun.AgentGrok || cli.Model != added {
		t.Fatalf("cli=%+v err=%v", cli, err)
	}
	offered := func() bool {
		return slices.ContainsFunc(cfg.PickerModelGroups(""), func(g ModelGroup) bool {
			return g.Agent == "grok" && slices.ContainsFunc(g.Choices, func(c ModelChoice) bool { return c.Value == added })
		})
	}
	if !offered() {
		t.Fatal("the picker does not offer it")
	}
	if !slices.ContainsFunc(cfg.ModelRateItems(), func(r ModelRateItem) bool { return r.Model == "grok/gpt-6.2-sol" && r.Curated }) {
		t.Fatal("it has no row for a price")
	}
	if err := cfg.SetAgentSettings(AgentSettings{Model: added, ReviewModel: added, AskModel: "claude-opus-9-high", ReviewBackups: []string{"claude-opus-9-high"}}); err != nil {
		t.Fatal(err)
	}
	if cfg.EffectiveReviewModel() != added || cfg.EffectiveAskModel() != "claude-opus-9-high" {
		t.Fatalf("review=%q ask=%q", cfg.EffectiveReviewModel(), cfg.EffectiveAskModel())
	}
	if cli, err := cfg.ReviewAgentCLI(""); err != nil || cli.Model != added || !slices.Equal(cli.Backups, []string{"claude-opus-9-high"}) {
		t.Fatalf("review cli=%+v err=%v", cli, err)
	}

	if err := cfg.SetDisabledModels([]string{added}); err != nil {
		t.Fatal(err)
	}
	if cfg, err = Load(); err != nil {
		t.Fatal(err)
	}
	if cfg.ModelAllowed(added) || offered() {
		t.Fatal("turning it off was lost")
	}
}

func TestAddModelsRefuses(t *testing.T) {
	cfg, err := loadAgentConfig(t, "")
	if err != nil {
		t.Fatal(err)
	}
	disableModel(t, cfg, "grok-4.6-low")
	for _, c := range []struct {
		names []string
		want  string
	}{
		{nil, "enter a model"},
		{[]string{"something"}, "does not identify"},
		{[]string{"claude-opus-5-6-low"}, "already in the list"},
		{[]string{"grok/claude-opus-5-6-low"}, "grok-claude-opus-5-6-low is already in the list"},
		{[]string{"grok-4.6-low"}, "turned off"},
		{[]string{"grok-5-low", "grok-5-low"}, "twice"},
	} {
		if err := cfg.AddModels(c.names); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("AddModels(%q)=%v, want %q", c.names, err, c.want)
		}
	}
	if got := cfg.CustomModelNames(); len(got) != 0 {
		t.Errorf("added %q", got)
	}
}

func TestRemoveModel(t *testing.T) {
	cfg, err := loadAgentConfig(t, `, "model": "grok-4.5-high"`)
	if err != nil {
		t.Fatal(err)
	}
	const name = "grok-9-low"
	if err := cfg.AddModels([]string{name}); err != nil {
		t.Fatal(err)
	}
	base := AgentSettings{Model: "grok-4.5-high"}
	for label, set := range map[string]func(*AgentSettings){
		"Tasks":                       func(s *AgentSettings) { s.Model = name },
		"Deep reviews":                func(s *AgentSettings) { s.ReviewBackups = []string{name} },
		"Quick reviews":               func(s *AgentSettings) { s.QuickReviewModel = name },
		"Questions on a pull request": func(s *AgentSettings) { s.AskModel = name },
		"Session titles":              func(s *AgentSettings) { s.SummarizeBackups = []string{name} },
		"Project agent":               func(s *AgentSettings) { s.ProjectAgentModel = name },
		"Auto: hard tasks":            func(s *AgentSettings) { s.Auto = &AutoModel{Hard: []string{name}} },
	} {
		in := base
		in.Auto = &AutoModel{}
		set(&in)
		if err := cfg.SetAgentSettings(in); err != nil {
			t.Fatal(label, err)
		}
		if err := cfg.RemoveModel(name); err == nil || !strings.Contains(err.Error(), "used by "+label+":") {
			t.Errorf("%s: %v", label, err)
		}
	}
	base.Auto = &AutoModel{}
	if err := cfg.SetAgentSettings(base); err != nil {
		t.Fatal(err)
	}
	disableModel(t, cfg, name)
	if err := cfg.RemoveModel(name); err != nil {
		t.Fatal(err)
	}
	if cfg.KnownModel(name) || len(cfg.DisabledModelNames()) != 0 {
		t.Fatalf("left behind: known=%v off=%q", cfg.KnownModel(name), cfg.DisabledModelNames())
	}
	// A session that began with it goes on.
	if cli := cfg.PinnedAgentCLI("grok", name); cli.Model != name {
		t.Fatalf("pinned=%+v", cli)
	}
	if err := cfg.RemoveModel("grok-4.6-low"); err == nil || !strings.Contains(err.Error(), "turn it off") {
		t.Fatalf("curated: %v", err)
	}
}

func TestLoadCleansCustomModels(t *testing.T) {
	cfg, err := loadAgentConfig(t, `, "customModels": [" grok-9-low ", "grok-9-low", "", "nonsense", "grok-4.6-low"]`)
	if err != nil {
		t.Fatal(err)
	}
	if got := cfg.CustomModelNames(); !slices.Equal(got, []string{"grok-9-low"}) {
		t.Fatalf("got %q", got)
	}
}
