package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestChecksSettingsSurvive(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.json")
	t.Setenv("GROK_WORK_CONFIG", path)
	c := &Config{
		DiscordToken: "tok", Model: "grok-4.5-high", ConfigPath: path, DataDir: dir, GrokBin: "grok",
		Projects: PathProjects(map[string]string{"app": dir}), Channels: map[string]string{"1": "app"}, WebAuth: &WebAuthConfig{},
	}
	def := c.ChecksSettings()
	if c.ProjectChecks("app") || def.Paused || def.MaxParallel != DefaultChecksParallel || def.CPUs < 1 {
		t.Fatalf("defaults: %+v", def)
	}
	in := def
	in.MaxParallel, in.Paused = 4, true
	if err := c.SetChecksSettings(in); err != nil {
		t.Fatal(err)
	}
	if err := c.SetProjectChecks("app", true, true); err != nil {
		t.Fatal(err)
	}
	// What follows the default is not written down.
	if raw, _ := os.ReadFile(path); strings.Contains(string(raw), "cacheMaxGB") {
		t.Error("a default is stored")
	}
	c = reload(t)
	if c.ChecksSettings() != in || !c.ProjectChecks("app") || !c.ProjectChecksReport("app") {
		t.Fatalf("got=%+v", c.ChecksSettings())
	}
	in.CPUs = 0
	if err := c.SetChecksSettings(in); err == nil {
		t.Fatal("no cores at all")
	}
	if err := c.SetProjectChecks("app", false, true); err != nil {
		t.Fatal(err)
	}
	if c = reload(t); c.ProjectChecks("app") || c.ProjectChecksReport("app") {
		t.Fatal("it came back on")
	}
}
