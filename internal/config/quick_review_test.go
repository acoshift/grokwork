package config

import (
	"path/filepath"
	"slices"
	"testing"
)

func reload(t *testing.T) *Config {
	t.Helper()
	c, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func TestQuickReviewSettingsSurviveAndClear(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.json")
	t.Setenv("GROK_WORK_CONFIG", path)
	c := &Config{
		DiscordToken: "tok", Model: "grok-4.5-high", ConfigPath: path, DataDir: dir, GrokBin: "grok",
		Projects: PathProjects(map[string]string{"app": dir}), Channels: map[string]string{"1": "app"}, WebAuth: &WebAuthConfig{},
	}
	if _, ok := c.QuickReviewCLI(); ok {
		t.Fatal("no model is set, and the task model must not stand in")
	}
	if err := c.SetAgentSettings(AgentSettings{Model: c.Model, QuickReviewModel: "claude-haiku-5-5-high", QuickReviewBackups: []string{"grok-4.5-low"}}); err != nil {
		t.Fatal(err)
	}
	if err := c.SetProjectQuickReview("app", true, []string{"**/pay/**"}); err != nil {
		t.Fatal(err)
	}
	c = reload(t)
	cli, ok := c.QuickReviewCLI()
	if !ok || cli.Model != "claude-haiku-5-5-high" || !slices.Equal(cli.Backups, []string{"grok-4.5-low"}) {
		t.Fatalf("cli=%+v ok=%v", cli, ok)
	}
	if !c.ProjectQuickReview("app") || !slices.Equal(c.ProjectSensitivePaths("app"), []string{"**/pay/**"}) {
		t.Fatal("the project's settings are gone after a restart")
	}
	if err := c.SetDisabledModels([]string{"claude-haiku-5-5-high"}); err != nil {
		t.Fatal(err)
	}
	if cli, ok := c.QuickReviewCLI(); !ok || cli.Model != "grok-4.5-low" {
		t.Fatalf("with the model disabled: %+v %v", cli, ok)
	}
	if err := c.SetAgentSettings(AgentSettings{Model: c.Model}); err != nil {
		t.Fatal(err)
	}
	if err := c.SetProjectQuickReview("app", false, nil); err != nil {
		t.Fatal(err)
	}
	c = reload(t)
	if _, ok := c.QuickReviewCLI(); ok || c.ProjectQuickReview("app") || len(c.ProjectSensitivePaths("app")) != 0 || len(c.QuickReviewBackupModels) != 0 {
		t.Fatal("cleared settings came back")
	}
}
