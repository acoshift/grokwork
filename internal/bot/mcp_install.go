package bot

import (
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/acoshift/grokwork/internal/grokrun"
)

// EnsureGrokworkMCPInstall registers the grokwork stdio MCP server in the
// operator's user-scope grok config so grok (no --mcp-config) can attach.
// Env values are ${} interpolations — never the ClickUp key or a minted token.
//
// The CLI takes seconds to answer after a restart, and nothing is served until
// this returns, so it runs only when the entry is not already in place.
func (b *Bot) EnsureGrokworkMCPInstall() {
	if b == nil || b.cfg == nil || !b.cfg.AgentMCPEnabled() {
		return
	}
	exe, err := os.Executable()
	if err != nil || strings.TrimSpace(exe) == "" {
		log.Printf("warn: grok mcp install: executable: %v", err)
		return
	}
	if home := grokrun.GrokHome(); home != "" {
		raw, err := os.ReadFile(filepath.Join(home, "config.toml"))
		if err == nil && grokworkMCPInstalled(string(raw), exe) {
			log.Printf("agent mcp: user-scope grokwork server already installed")
			return
		}
	}
	bin := strings.TrimSpace(b.cfg.GrokBin)
	if bin == "" {
		bin = "grok"
	}
	cmd := exec.Command(bin, "mcp", "add", "grokwork",
		"-e", grokrun.AgentTokenEnv+"=${"+grokrun.AgentTokenEnv+"}",
		"-e", grokrun.AgentSockEnv+"=${"+grokrun.AgentSockEnv+"}",
		"--", exe, "agent-mcp-stdio",
	)
	out, err := cmd.CombinedOutput()
	if err != nil {
		log.Printf("warn: grok mcp add grokwork: %v: %s", err, truncate(string(out), 200))
		return
	}
	log.Printf("agent mcp: ensured user-scope grokwork server")
}

// grokworkMCPInstalled reports whether a grok config.toml already holds exactly
// the entry `grok mcp add` writes for exe. It is not a TOML parser: any other
// spelling, extra key, or changed value reads as not installed, and the CLI
// then writes the entry again.
func grokworkMCPInstalled(config, exe string) bool {
	const table = "mcp_servers.grokwork"
	want := []string{
		"[" + table + "]",
		"command = " + strconv.Quote(exe),
		`args = ["agent-mcp-stdio"]`,
		"enabled = true",
		"[" + table + ".env]",
		grokrun.AgentTokenEnv + ` = "${` + grokrun.AgentTokenEnv + `}"`,
		grokrun.AgentSockEnv + ` = "${` + grokrun.AgentSockEnv + `}"`,
	}
	var got []string
	section, ours := "", false
	for line := range strings.Lines(config) {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if strings.HasPrefix(line, "[") {
			section = line
			ours = strings.Contains(line, table+"]") || strings.Contains(line, table+".")
			if ours {
				got = append(got, line)
			}
			continue
		}
		if ours {
			// A key is only ours in its own table: "enabled" under .env is not
			// the server's switch.
			got = append(got, section+line)
		}
	}
	for i, line := range want {
		if strings.HasPrefix(line, "[") {
			section = line
			continue
		}
		want[i] = section + line
	}
	slices.Sort(got)
	slices.Sort(want)
	return slices.Equal(got, want)
}
