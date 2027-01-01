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
	if cfg.Models != nil {
		t.Errorf("a refusal stored %q", cfg.Models)
	}
}

// remove takes one model out and returns why it stayed, if it did.
func remove(t *testing.T, cfg *Config, name string) string {
	t.Helper()
	removed, kept, err := cfg.RemoveModels([]string{name})
	if err != nil || len(removed)+len(kept) != 1 {
		t.Fatalf("remove %s: removed=%q kept=%q err=%v", name, removed, kept, err)
	}
	return strings.Join(kept, "")
}

func TestRemoveModels(t *testing.T) {
	cfg, err := loadAgentConfig(t, `, "model": "grok-4.5-high"`)
	if err != nil {
		t.Fatal(err)
	}
	const name = "grok-4.6-low" // one that Grok Work comes with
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
		if why := remove(t, cfg, name); !strings.Contains(why, "used by "+label+":") {
			t.Errorf("%s: %q", label, why)
		}
	}
	base.Auto = &AutoModel{}
	if err := cfg.SetAgentSettings(base); err != nil {
		t.Fatal(err)
	}
	disableModel(t, cfg, name)
	if why := remove(t, cfg, name); why != "" {
		t.Fatal(why)
	}
	if cfg, err = Load(); err != nil {
		t.Fatal(err)
	}
	if cfg.KnownModel(name) || len(cfg.DisabledModelNames()) != 0 || !cfg.KnownModel("grok-4.6-high") {
		t.Fatalf("list=%q off=%q", cfg.ModelNames(), cfg.DisabledModelNames())
	}
	if _, err := cfg.RequestedAgentCLI(name); err == nil {
		t.Fatal("a removed model can still be chosen")
	}
	// A session that began with it goes on.
	if cli := cfg.PinnedAgentCLI("grok", name); cli.Model != name {
		t.Fatalf("pinned=%+v", cli)
	}
	if _, _, err := cfg.RemoveModels([]string{name}); err == nil {
		t.Fatal("removed twice")
	}
	if err := cfg.AddModels([]string{name}); err != nil || !cfg.KnownModel(name) {
		t.Fatalf("it cannot come back: %v", err)
	}

	removed, kept, err := cfg.RemoveModels([]string{"grok-4.6-high", "grok-4.5-high"})
	if err != nil || !slices.Equal(removed, []string{"grok-4.6-high"}) || len(kept) != 1 || !strings.Contains(kept[0], "grok-4.5-high is still used by Tasks") {
		t.Fatalf("several: removed=%q kept=%q err=%v", removed, kept, err)
	}
}

// An empty list is a choice, and must not bring back the one that Grok Work comes with.
func TestAllModelsCanBeRemoved(t *testing.T) {
	cfg, err := loadAgentConfig(t, `, "model": ""`)
	if err != nil {
		t.Fatal(err)
	}
	if _, kept, err := cfg.RemoveModels(cfg.ModelNames()); err != nil || len(kept) != 0 {
		t.Fatalf("kept=%q err=%v", kept, err)
	}
	if cfg, err = Load(); err != nil {
		t.Fatal(err)
	}
	if got := cfg.ModelNames(); len(got) != 0 {
		t.Fatalf("came back: %q", got)
	}
}

func TestUnchangedListFollowsGrokWork(t *testing.T) {
	cfg, err := loadAgentConfig(t, "")
	if err != nil {
		t.Fatal(err)
	}
	if err := cfg.SetDisabledModels([]string{"grok-4.6-low"}); err != nil { // any save
		t.Fatal(err)
	}
	if cfg, err = Load(); err != nil {
		t.Fatal(err)
	}
	if cfg.Models != nil || !slices.Equal(cfg.ModelNames(), defaultModelNames()) {
		t.Fatalf("a save stored the list: %q", cfg.Models)
	}
}

func TestAddedModelsComeFirst(t *testing.T) {
	cfg, err := loadAgentConfig(t, "")
	if err != nil {
		t.Fatal(err)
	}
	if err := cfg.AddModels([]string{"grok-9-low", "grok-9-high"}); err != nil {
		t.Fatal(err)
	}
	if got := cfg.ModelNames()[:3]; !slices.Equal(got, []string{"grok-9-high", "grok-9-low", defaultModelNames()[0]}) {
		t.Errorf("top=%q", got)
	}
	if err := cfg.AddModels([]string{"grok-claude-opus-5-6-high"}); err != nil {
		t.Fatal(err)
	}
	list := cfg.ModelNames()
	if i := slices.Index(list, "grok-claude-opus-5-6-high"); list[i+1] != "grok-claude-opus-5-6-medium" {
		t.Errorf("not with its other efforts: %q", list)
	}
}

func TestLoadCleansModels(t *testing.T) {
	cfg, err := loadAgentConfig(t, `, "models": [" grok-9-low ", "grok-9-low", "", "nonsense", "grok-4.6-low"]`)
	if err != nil {
		t.Fatal(err)
	}
	if got := cfg.ModelNames(); !slices.Equal(got, []string{"grok-9-low", "grok-4.6-low"}) {
		t.Fatalf("got %q", got)
	}
	cfg, err = loadAgentConfig(t, `, "customModels": ["grok-9-low"]`)
	if err != nil {
		t.Fatal(err)
	}
	if !cfg.KnownModel("grok-9-low") || !cfg.KnownModel("grok-4.6-low") || cfg.CustomModels != nil {
		t.Fatalf("an older setting was lost: %q", cfg.ModelNames())
	}
}
