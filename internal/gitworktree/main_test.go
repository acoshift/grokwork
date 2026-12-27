package gitworktree

import (
	"fmt"
	"os"
	"strconv"
	"strings"
	"testing"
)

func TestMain(m *testing.M) {
	setTestGitConfig()
	os.Exit(m.Run())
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
