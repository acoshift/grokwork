package bot

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/acoshift/grokwork/internal/grokrun"
)

// Grok runs its commands in a shell that reads the settings of the host's user again, so
// a variable that those set wins over the project's secret of the same name. Claude Code
// and Antigravity keep what they were given. That was tried with the real programs.

const (
	hostShellTimeout = 8 * time.Second
	hostShellKeep    = 10 * time.Minute
	hostShellProbe   = "grokwork-probe"
	hostShellMark    = "GROKWORK-SET:"
)

type hostShellCache struct {
	mu    sync.Mutex
	names string
	at    time.Time
	set   []string
}

// SecretsSetByHost returns the names of the project's secrets that the host's shell
// settings set to something else. It never reads what that is. It starts a shell, which
// can take a second, so only the settings page asks.
func (b *Bot) SecretsSetByHost(ctx context.Context, project string) []string {
	names := b.cfg.ProjectSecrets(project).Names()
	if len(names) == 0 {
		return nil
	}
	key := strings.Join(names, " ")
	c := &b.hostShell
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.names == key && time.Since(c.at) < hostShellKeep {
		return slices.Clone(c.set)
	}
	set, ok := namesSetByShell(ctx, hostShellPath(), names)
	if !ok {
		return nil
	}
	c.names, c.at, c.set = key, time.Now(), set
	return slices.Clone(set)
}

func hostShellPath() string {
	if sh := os.Getenv("SHELL"); filepath.IsAbs(sh) {
		return sh
	}
	for _, sh := range []string{"/bin/zsh", "/bin/bash"} {
		if _, err := os.Stat(sh); err == nil {
			return sh
		}
	}
	return "/bin/sh"
}

// namesSetByShell gives each name a known value and asks a login shell which ones it
// still has. The names have passed config.ValidateSecretName, so they are safe in a
// script.
func namesSetByShell(ctx context.Context, shell string, names []string) ([]string, bool) {
	ctx, cancel := context.WithTimeout(ctx, hostShellTimeout)
	defer cancel()
	var script strings.Builder
	for _, name := range names {
		script.WriteString(`[ "$` + name + `" = ` + hostShellProbe + ` ] || echo ` + hostShellMark + name + "\n")
	}
	script.WriteString("echo " + hostShellMark + "end\n")
	cmd := exec.CommandContext(ctx, shell, "-l", "-i", "-c", script.String())
	cmd.Dir = os.TempDir()
	env, _ := grokrun.FilterChildEnv(os.Environ(), grokrun.ChildEnvPolicy{})
	for _, name := range names {
		env = append(env, name+"="+hostShellProbe)
	}
	cmd.Env = append(env, "TERM=dumb")
	cmd.WaitDelay = time.Second
	out, _ := cmd.Output() // a shell without a terminal can end with an error
	var set []string
	ended := false
	for line := range strings.Lines(string(out)) {
		switch name, ok := strings.CutPrefix(strings.TrimSpace(line), hostShellMark); {
		case ok && name == "end":
			ended = true
		case ok && slices.Contains(names, name):
			set = append(set, name)
		}
	}
	return set, ended
}
