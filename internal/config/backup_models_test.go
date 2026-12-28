package config

import (
	"slices"
	"testing"
)

func TestBackupModelOrder(t *testing.T) {
	const opus, sonnet, haiku, grok, gemini = "claude-opus-5-6-high", "claude-sonnet-5-6-high", "claude-haiku-5-5-high", "grok-4.7-high", "gemini-helium-low"
	c := &Config{
		Model: "auto", AutoModel: &AutoModel{Standard: []string{sonnet, grok, gemini}},
		ReviewModel: opus, ReviewBackupModels: []string{grok, opus},
		AskBackupModels: []string{haiku}, SummarizeModel: haiku, SummarizeBackupModels: []string{gemini},
		DisabledModels: []string{"grok-4.6-high"},
	}
	check := func(name string, cli AgentCLI, err error, model string, backups ...string) {
		t.Helper()
		if err != nil || cli.Model != model || !slices.Equal(cli.Backups, backups) {
			t.Errorf("%s: model=%q backups=%v err=%v", name, cli.Model, cli.Backups, err)
		}
	}
	cli, err := c.ReviewAgentCLI("")
	check("review", cli, err, opus, grok, sonnet, gemini)
	cli, err = c.AskAgentCLI("")
	check("ask", cli, err, opus, haiku, grok, sonnet, gemini)
	check("title", c.ResolveSummarizeCLI("claude"), nil, haiku, gemini, sonnet, grok)
	cli, err = c.AutoClassifierCLI()
	check("judge", cli, err, haiku, gemini, sonnet, grok)
	cli, err = c.TaskAgentCLI()
	check("one-off task", cli, err, sonnet, grok, gemini)
	// A person who names a model gets that one or an error.
	cli, err = c.ReviewAgentCLI(haiku)
	check("named", cli, err, haiku)

	c.DisabledModels = []string{grok}
	cli, err = c.ReviewAgentCLI("")
	check("disabled", cli, err, opus, sonnet, gemini)
	if _, ok := c.BackupCLI(grok); ok {
		t.Error("a disabled model is still a backup")
	}
	// Without Auto there is only the task model to fall back to.
	c.Model, c.ReviewBackupModels = sonnet, nil
	cli, err = c.ReviewAgentCLI("")
	check("one task model", cli, err, opus, sonnet)
	cli, err = c.TaskAgentCLI()
	check("task", cli, err, sonnet)
}

func TestBackupModelSettings(t *testing.T) {
	c, err := loadAgentConfig(t, `, "model": "claude-opus-5-6-high", "reviewBackupModels": ["my-own-grok"]`)
	if err != nil {
		t.Fatal(err)
	}
	in := AgentSettings{Model: "claude-opus-5-6-high", ReviewBackups: []string{"my-own-grok", "grok-4.7-high", " grok-4.7-high ", ""}, SummarizeBackups: []string{"gemini-helium-low"}, AskBackups: []string{"claude-haiku-5-5-high"}}
	if err := c.SetAgentSettings(in); err != nil {
		t.Fatal(err)
	}
	again, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	s := again.Snapshot()
	if !slices.Equal(s.ReviewBackupModels, []string{"my-own-grok", "grok-4.7-high"}) || !slices.Equal(s.SummarizeBackupModels, in.SummarizeBackups) || !slices.Equal(s.AskBackupModels, in.AskBackups) {
		t.Errorf("review=%v title=%v ask=%v", s.ReviewBackupModels, s.SummarizeBackupModels, s.AskBackupModels)
	}
	if !again.UsesAgent("antigravity") {
		t.Error("the limits of a backup's account are not read")
	}
	in.ReviewBackups = []string{"not-a-model"}
	if err := c.SetAgentSettings(in); err == nil || !slices.Equal(c.ReviewBackupModels, s.ReviewBackupModels) {
		t.Errorf("err=%v stored=%v", err, c.ReviewBackupModels)
	}
}
