package web

import (
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/acoshift/grokwork/internal/config"
)

// TestMain poisons `grok`, `claude`, and `agy` on PATH for the whole package — see the
// same guard in internal/bot. A web test that starts a session and forgets to fake
// a binary would otherwise exec the operator's real CLI with permissions bypassed,
// and (on the default 30-minute timeout) orphan it when the test binary exits.
func TestMain(m *testing.M) {
	// Bot start/stop logs from hundreds of fixture servers dominate the package
	// runtime and push `go test ./internal/web` past a 300s timeout.
	log.SetOutput(io.Discard)
	setTestGitConfig()
	avatarTransport = noPictures{}
	dir, err := os.MkdirTemp("", "gw-poison-bin-")
	if err != nil {
		fmt.Fprintln(os.Stderr, "poison bin:", err)
		os.Exit(1)
	}
	for _, name := range []string{"grok", "claude", "agy"} {
		script := "#!/bin/sh\n" +
			"echo 'TEST BUG: execed the real " + name + " CLI. Point GrokBin/ClaudeBin at a fake" +
			" (writeWebFakeGrok / writeWebFakeClaude); note SetAgentSettings rewrites bins.' >&2\n" +
			"exit 97\n"
		if err := os.WriteFile(filepath.Join(dir, name), []byte(script), 0o755); err != nil {
			fmt.Fprintln(os.Stderr, "poison bin:", err)
			os.Exit(1)
		}
	}
	// Deploy steps exec whatever a manifest names. A test that forgets a fake
	// would otherwise reach the operator's real cluster or registry, which is
	// silent and irreversible — so make it impossible rather than remembered.
	// git and sh stay real: the deploy tests need both.
	for _, name := range []string{"docker", "kubectl", "helm", "gcloud", "gsutil", "aws"} {
		script := "#!/bin/sh\n" +
			"echo 'TEST BUG: execed the real " + name + ". A deploy test must point its" +
			" manifest at a fake script in t.TempDir().' >&2\n" +
			"exit 97\n"
		if err := os.WriteFile(filepath.Join(dir, name), []byte(script), 0o755); err != nil {
			fmt.Fprintln(os.Stderr, "poison bin:", err)
			os.Exit(1)
		}
	}
	os.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	code := m.Run()
	_ = os.RemoveAll(dir)
	os.Exit(code)
}

// setTestGitConfig sets git config for the git processes the tests start, but
// not for the receiving side of a push: git clears this environment there.
// Signing would stall fixture commits on the host's SSH signer. Maintenance
// detaches from git fetch and commit, so it can still be writing in .git/objects
// after git has returned, while a test removes its TempDir.
func setTestGitConfig() {
	n := 0
	if v := strings.TrimSpace(os.Getenv("GIT_CONFIG_COUNT")); v != "" {
		n, _ = strconv.Atoi(v)
	}
	for _, key := range []string{"commit.gpgsign", "maintenance.auto"} {
		_ = os.Setenv(fmt.Sprintf("GIT_CONFIG_KEY_%d", n), key)
		_ = os.Setenv(fmt.Sprintf("GIT_CONFIG_VALUE_%d", n), "false")
		n++
	}
	_ = os.Setenv("GIT_CONFIG_COUNT", strconv.Itoa(n))
}

// setAgentSettingsKeepBins applies model settings while keeping the fake binaries:
// SetAgentSettings persists the whole config form, so omitting GrokBin/ClaudeBin
// resets them to the bare names.
func setAgentSettingsKeepBins(t *testing.T, cfg *config.Config, in config.AgentSettings) {
	t.Helper()
	snap := cfg.Snapshot()
	in.GrokBin, in.ClaudeBin, in.AgyBin = snap.GrokBin, snap.ClaudeBin, snap.AgyBin
	if err := cfg.SetAgentSettings(in); err != nil {
		t.Fatal(err)
	}
}
