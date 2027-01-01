package config

import (
	"encoding/json"
	"os"
	"slices"
	"strings"
	"testing"
)

func TestProjectSecrets(t *testing.T) {
	cfg, err := loadAgentConfig(t, "")
	if err != nil {
		t.Fatal(err)
	}
	var project string
	for project = range cfg.Projects {
	}
	const value = "postgres://app:hunter2hunter2@db/test"
	for name, bad := range map[string][2]string{
		"empty name": {"", value}, "a digit first": {"1A", value}, "a dash": {"A-B", value}, "shell in the name": {"A;rm", value},
		"PATH": {"PATH", value}, "lower case": {"path", value}, "of grokwork": {"GW_SHA", value}, "of gh": {"GH_TOKEN", value},
		"of git": {"GIT_DIR", value}, "of claude": {"CLAUDE_CONFIG_DIR", value}, "a library": {"DYLD_INSERT_LIBRARIES", value},
		"empty value": {"A", " \n"}, "short value": {"A", "hunter2"}, "NUL": {"A", "hunter2\x00hunter2"}, "not text": {"A", "hunter2\xff\xfehunter2"},
		"too large": {"A", strings.Repeat("hunter2", 10_000)},
	} {
		if err := cfg.SetProjectSecret(project, bad[0], bad[1]); err == nil || strings.Contains(err.Error(), "hunter2") {
			t.Errorf("%s: err=%v", name, err)
		}
	}
	if cfg.ProjectSecrets(project) != nil || cfg.SetProjectSecret("missing", "A", value) == nil {
		t.Fatal("a refused secret left something")
	}
	key := "-----BEGIN KEY-----\nabc\n-----END KEY-----\n"
	for _, x := range [][2]string{{"TEST_DB_URL", value + "\n"}, {"AWS_SECRET_ACCESS_KEY", "first-value"}, {"KEY", key}, {"AWS_SECRET_ACCESS_KEY", "  second value"}} {
		if err := cfg.SetProjectSecret(project, x[0], x[1]); err != nil {
			t.Fatal(err)
		}
	}
	// Saving another setting, and a restart, keep them.
	if err := cfg.SetProjectQuickReview(project, false, []string{"pay/**"}); err != nil {
		t.Fatal(err)
	}
	reloaded, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []*Config{cfg, reloaded} {
		s := c.ProjectSecrets(project)
		if want := []string{"AWS_SECRET_ACCESS_KEY=  second value", "KEY=" + key, "TEST_DB_URL=" + value}; !slices.Equal(s.Env(), want) || s.Rev != 4 {
			t.Fatalf("env=%q rev=%d", s.Env(), s.Rev)
		}
		raw, err := json.Marshal(c.Snapshot())
		if err != nil || strings.Contains(string(raw), "hunter2") || strings.Contains(string(raw), "second value") || !strings.Contains(string(raw), "TEST_DB_URL") {
			t.Fatalf("snapshot: %v %s", err, raw)
		}
	}
	// What a caller gets is a copy.
	cfg.ProjectSecrets(project).Items["X"] = ProjectSecret{}
	if err := cfg.RemoveProjectSecret(project, "TEST_DB_URL"); err != nil {
		t.Fatal(err)
	}
	if cfg.RemoveProjectSecret(project, "TEST_DB_URL") == nil {
		t.Fatal("removed it twice")
	}
	if s := cfg.ProjectSecrets(project); !slices.Equal(s.Names(), []string{"AWS_SECRET_ACCESS_KEY", "KEY"}) || s.Rev != 5 {
		t.Fatalf("names=%q rev=%d", s.Names(), s.Rev)
	}
	if st, err := os.Stat(cfg.ConfigPath); err != nil || st.Mode().Perm() != 0o600 {
		t.Fatalf("config.json: %v %v", st.Mode(), err)
	}
	for i := range maxSecrets {
		err := cfg.SetProjectSecret(project, "N"+strings.Repeat("x", i), value)
		if full := i >= maxSecrets-2; full != (err != nil) {
			t.Fatalf("secret %d: %v", i, err)
		}
	}
}
