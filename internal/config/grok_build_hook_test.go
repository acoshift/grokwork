package config

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestGrokBuildHookEnabled(t *testing.T) {
	for _, tc := range []struct {
		hook *GrokBuildHookConfig
		want bool
	}{
		{nil, true},
		{&GrokBuildHookConfig{}, true},
		{&GrokBuildHookConfig{Enabled: new(true)}, true},
		{&GrokBuildHookConfig{Enabled: new(false)}, false},
	} {
		if got := (&Config{GrokBuildHook: tc.hook}).GrokBuildHookEnabled(); got != tc.want {
			t.Errorf("hook=%+v enabled=%v want %v", tc.hook, got, tc.want)
		}
	}
}

// A save rewrites the whole file. Losing "enabled": false would turn the hook on.
func TestGrokBuildHookOffSurvivesSave(t *testing.T) {
	c := &Config{
		ConfigPath:    filepath.Join(t.TempDir(), "config.json"),
		GrokBuildHook: &GrokBuildHookConfig{Enabled: new(false)},
		WebAuth:       &WebAuthConfig{MemberDiscordIDs: []string{"github:999"}},
	}
	if n, err := c.RewriteActorID("github:999", "42"); err != nil || n != 1 {
		t.Fatalf("n=%d err=%v", n, err)
	}
	raw, err := os.ReadFile(c.ConfigPath)
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(strings.Fields(string(raw)), ""); !strings.Contains(got, `"grokBuildHook":{"enabled":false}`) {
		t.Fatalf("saved: %s", raw)
	}
}

func TestLegacyGrokBuildHookSettings(t *testing.T) {
	t.Setenv("GROK_WORK_CURSOR_API_KEY", "")
	for _, raw := range []string{`{}`, `{"grokBuildHook":null}`, `{"grokBuildHook":{"enabled":true,"apiKey":"","userIds":[]}}`} {
		if got := legacyGrokBuildHookSettings([]byte(raw)); len(got) != 0 {
			t.Errorf("%s: %q", raw, got)
		}
	}
	t.Setenv("GROK_WORK_CURSOR_API_KEY", "k")
	got := legacyGrokBuildHookSettings([]byte(`{"model":"x","grokBuildHook":{"enabled":true,"apiKey":"k","userIds":["1"]}}`))
	if !slices.Equal(got, []string{"grokBuildHook.apiKey", "grokBuildHook.userIds", "GROK_WORK_CURSOR_API_KEY"}) {
		t.Fatalf("got %q", got)
	}
}
