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
		Projects: PathProjects(map[string]string{"app": dir}), Channels: map[string]string{"1": "app"},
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
