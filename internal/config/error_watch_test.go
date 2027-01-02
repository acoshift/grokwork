package config

import (
	"path/filepath"
	"testing"
	"time"
)

func TestErrorWatchSettingSurvives(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.json")
	t.Setenv("GROK_WORK_CONFIG", path)
	c := &Config{
		DiscordToken: "tok", Model: "grok-4.5-high", ConfigPath: path, DataDir: dir, GrokBin: "grok",
		Projects: PathProjects(map[string]string{"app": dir}), Channels: map[string]string{"1": "app"}, WebAuth: &WebAuthConfig{},
	}
	at := time.Date(2026, 12, 29, 8, 0, 0, 0, time.UTC)
	if err := c.SetProjectErrorWatch("app", true, 5, "u1", "One", at); err == nil {
		t.Fatal("there is no error source to watch")
	}
	if err := c.SetProjectErrorsGCP("app", true, "acme", "", "", ""); err != nil {
		t.Fatal(err)
	}
	if err := c.SetProjectErrorWatch("app", true, 7, "github:1", "One", at); err != nil {
		t.Fatal(err)
	}
	// Linking the owner's login moves the watch to the account.
	if n, err := c.RewriteActorID("github:1", "u9"); err != nil || n != 1 {
		t.Fatalf("n=%d err=%v", n, err)
	}
	c = reload(t)
	w := c.ProjectErrorWatch("app")
	if !w.Enabled || w.Limit() != 7 || w.OwnerID != "u9" || !w.Since.Equal(at) {
		t.Fatalf("watch=%+v", w)
	}
	if err := c.StopProjectErrorWatch("app", "no access"); err != nil {
		t.Fatal(err)
	}
	c = reload(t)
	if w := c.ProjectErrorWatch("app"); w.Enabled || w.Stopped != "no access" {
		t.Fatalf("watch=%+v", w)
	}
	if err := c.SetProjectErrorWatch("app", true, 5, "u1", "One", at.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	if w := c.ProjectErrorWatch("app"); !w.Since.Equal(at.Add(time.Hour)) || w.Stopped != "" || w.Limit() != DefaultErrorWatchLimit {
		t.Fatalf("turned on again: %+v", w)
	}
	// With its source off there is nothing to watch.
	if err := c.SetProjectErrorsGCP("app", false, "acme", "", "", ""); err != nil {
		t.Fatal(err)
	}
	if c.ProjectErrorWatch("app").Enabled {
		t.Fatal("on without a source")
	}
}

func TestActionsDeploySetting(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.json")
	t.Setenv("GROK_WORK_CONFIG", path)
	c := &Config{
		DiscordToken: "tok", Model: "grok-4.5-high", ConfigPath: path, DataDir: dir, GrokBin: "grok",
		Projects: PathProjects(map[string]string{"app": dir}), Channels: map[string]string{"1": "app"}, WebAuth: &WebAuthConfig{},
	}
	good := ActionsDeploy{Repo: "acme/app", Workflow: "deploy.yml", Env: "production", Branches: []string{" main ", ""}}
	for name, bad := range map[string]ActionsDeploy{
		"no owner":       {Repo: "app", Workflow: "deploy.yml", Env: "production"},
		"an option":      {Repo: "acme/app", Workflow: "--repo=x.yml", Env: "production"},
		"another folder": {Repo: "acme/app", Workflow: "../x.yml", Env: "production"},
		"not a file":     {Repo: "acme/app", Workflow: "Deploy", Env: "production"},
		"no environment": {Repo: "acme/app", Workflow: "deploy.yml"},
		"two lines":      {Repo: "acme/app", Workflow: "deploy.yml", Env: "a\nb"},
	} {
		if err := c.SetActionsDeploy("app", bad); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	if err := c.SetActionsDeploy("app", good); err != nil {
		t.Fatal(err)
	}
	good.Env = "staging"
	if err := c.SetActionsDeploy("app", good); err != nil {
		t.Fatal(err)
	}
	// The same workflow and environment is the same entry.
	good.Workflow, good.Title = ".github/workflows/deploy.yml", "staging"
	if err := c.SetActionsDeploy("app", good); err != nil {
		t.Fatal(err)
	}
	// It stays when the watch is turned on, off, and stopped.
	if err := c.SetProjectErrorsGCP("app", true, "acme", "", "", ""); err != nil {
		t.Fatal(err)
	}
	if err := c.SetProjectErrorWatch("app", true, 5, "u1", "One", time.Now()); err != nil {
		t.Fatal(err)
	}
	if err := c.StopProjectErrorWatch("app", "no access"); err != nil {
		t.Fatal(err)
	}
	c = reload(t)
	got := c.ProjectErrorWatch("app").ActionsDeploys
	if len(got) != 2 || got[0].Env != "production" || len(got[0].Branches) != 1 || got[0].Branches[0] != "main" || got[1].Title != "staging" {
		t.Fatalf("got=%+v", got)
	}
	got[0].Branches[0] = "changed"
	if c.ProjectErrorWatch("app").ActionsDeploys[0].Branches[0] != "main" {
		t.Fatal("a reader can change the settings")
	}
	for i := range maxActionsDeploys + 1 {
		good.Env = string(rune('a' + i))
		if err := c.SetActionsDeploy("app", good); (err != nil) != (i+2 >= maxActionsDeploys) {
			t.Fatalf("entry %d: %v", i+3, err)
		}
	}
	for _, d := range c.ProjectErrorWatch("app").ActionsDeploys {
		if err := c.RemoveActionsDeploy("app", d); err != nil {
			t.Fatal(err)
		}
	}
	if got := c.ProjectErrorWatch("app").ActionsDeploys; len(got) != 0 {
		t.Fatalf("got=%+v", got)
	}
	// A file that somebody changed by hand is checked as well.
	if _, err := normalizeErrorWatch(&ProjectErrorWatchConfig{ActionsDeploys: []ActionsDeploy{{Repo: "acme/app", Workflow: "x"}}}); err == nil {
		t.Fatal("loaded a workflow that is no file")
	}
}
