package deploy

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// TestMain poisons the deploy tools on PATH for this package.
//
// A deploy step execs whatever the manifest names. A test whose manifest says
// "kubectl apply" and forgets to point at a fake would reach the operator's real
// cluster: silent, irreversible, and exactly the kind of mistake that must be
// impossible rather than remembered. git and sh stay real — the runner and the
// manifest loader genuinely need them.
func TestMain(m *testing.M) {
	setTestGitConfig()
	dir, err := os.MkdirTemp("", "gw-deploy-poison-bin-")
	if err != nil {
		fmt.Fprintln(os.Stderr, "poison bin:", err)
		os.Exit(1)
	}
	for _, name := range []string{"docker", "kubectl", "helm", "gcloud", "gsutil", "aws", "terraform"} {
		script := "#!/bin/sh\n" +
			"echo 'TEST BUG: execed the real " + name + ". Point the test manifest at a" +
			" fake script in t.TempDir().' >&2\n" +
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
