package bot

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// grokMCPEntry is what `grok mcp add` wrote for the command in
// EnsureGrokworkMCPInstall, copied from its output.
func grokMCPEntry(exe string) string {
	return `[mcp_servers.grokwork]
command = "` + exe + `"
args = ["agent-mcp-stdio"]
enabled = true

[mcp_servers.grokwork.env]
GROKWORK_AGENT_TOKEN = "${GROKWORK_AGENT_TOKEN}"
GROKWORK_AGENT_SOCK = "${GROKWORK_AGENT_SOCK}"
`
}

func TestGrokworkMCPInstalled(t *testing.T) {
	const exe = "/srv/grokwork"
	entry := grokMCPEntry(exe)
	swap := func(from, to string) string {
		t.Helper()
		if !strings.Contains(entry, from) {
			t.Fatalf("entry has no %q", from)
		}
		return strings.Replace(entry, from, to, 1)
	}
	for name, tc := range map[string]struct {
		config string
		want   bool
	}{
		"exact":             {entry, true},
		"among others":      {"[ui]\ntheme = \"x\"\n\n[mcp_servers.other]\ncommand = \"y\"\nenabled = false\n\n" + entry + "\n[models]\ndefault = \"z\"\n", true},
		"empty":             {"", false},
		"other binary":      {grokMCPEntry("/old/grokwork"), false},
		"disabled":          {swap("enabled = true", "enabled = false"), false},
		"extra argument":    {swap(`"agent-mcp-stdio"`, `"agent-mcp-stdio", "x"`), false},
		"extra key":         {swap("enabled = true", "enabled = true\ncwd = \"/x\""), false},
		"token written out": {swap(`"${GROKWORK_AGENT_TOKEN}"`, `"secret"`), false},
		"no socket":         {swap("GROKWORK_AGENT_SOCK = \"${GROKWORK_AGENT_SOCK}\"\n", ""), false},
		"switch under env":  {swap("enabled = true\n\n[mcp_servers.grokwork.env]", "\n[mcp_servers.grokwork.env]\nenabled = true"), false},
		"extra table":       {entry + "\n[mcp_servers.grokwork.tools]\nx = 1\n", false},
		"commented out":     {"# " + strings.ReplaceAll(entry, "\n", "\n# "), false},
	} {
		if got := grokworkMCPInstalled(tc.config, exe); got != tc.want {
			t.Errorf("%s: got %v want %v", name, got, tc.want)
		}
	}
}

// The CLI is slow to start and boot waits for it, so it must run when the entry
// is missing or stale and must not run when the entry is in place.
func TestEnsureGrokworkMCPInstallSkipsWhenInPlace(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	home := t.TempDir()
	t.Setenv("GROK_HOME", home)
	calls := filepath.Join(home, "calls")
	bin := filepath.Join(home, "grok")
	if err := os.WriteFile(bin, []byte("#!/bin/sh\necho \"$@\" >> '"+calls+"'\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	b, _ := testBotSessions(t)
	b.cfg.GrokBin = bin
	ran := func(config string) bool {
		t.Helper()
		_ = os.Remove(calls)
		if config != "" {
			if err := os.WriteFile(filepath.Join(home, "config.toml"), []byte(config), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		b.EnsureGrokworkMCPInstall()
		raw, err := os.ReadFile(calls)
		return err == nil && strings.Contains(string(raw), "mcp add grokwork") && strings.Contains(string(raw), exe)
	}
	if !ran("") {
		t.Fatal("no config: the server was not registered")
	}
	if !ran(grokMCPEntry("/old/grokwork")) {
		t.Fatal("moved binary: the server was not registered again")
	}
	if ran(grokMCPEntry(exe)) {
		t.Fatal("the CLI ran although the entry was already in place")
	}
}
