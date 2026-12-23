package gitworktree

import (
	"fmt"
	"os"
	"strconv"
	"strings"
	"testing"
)

func TestMain(m *testing.M) {
	disableGitCommitSigning()
	os.Exit(m.Run())
}

func disableGitCommitSigning() {
	n := 0
	if v := strings.TrimSpace(os.Getenv("GIT_CONFIG_COUNT")); v != "" {
		n, _ = strconv.Atoi(v)
	}
	_ = os.Setenv(fmt.Sprintf("GIT_CONFIG_KEY_%d", n), "commit.gpgsign")
	_ = os.Setenv(fmt.Sprintf("GIT_CONFIG_VALUE_%d", n), "false")
	_ = os.Setenv("GIT_CONFIG_COUNT", strconv.Itoa(n+1))
}
