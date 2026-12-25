package bot

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/acoshift/grokwork/internal/config"
)

// A project folder that holds repositories is fetched one repository at a time,
// and only a folder grokwork made has its files moved.
func TestIdleFetchReadsChildRepositories(t *testing.T) {
	b, _ := testBotSessions(t)
	drainBotOnCleanup(t, b)
	place := func(dir string) (string, string) {
		t.Helper()
		from, tip := checkoutBehindRemote(t)
		if err := os.MkdirAll(filepath.Dir(dir), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.Rename(from, dir); err != nil {
			t.Fatal(err)
		}
		return dir, tip
	}
	shop := filepath.Join(b.cfg.ReposRoot(), "shop")
	byHand := t.TempDir()
	api, apiTip := place(filepath.Join(shop, "api"))
	ui, uiTip := place(filepath.Join(shop, "ui"))
	hand, handTip := place(filepath.Join(byHand, "api"))
	handHead := gitRev(t, hand, "HEAD")
	b.cfg.Projects["shop"] = config.ProjectConfig{Path: shop, RepoFetchIntervalMinutes: new(1)}
	b.cfg.Projects["hand"] = config.ProjectConfig{Path: byHand, RepoFetchIntervalMinutes: new(1)}

	b.runIdleRepoFetchCycle("test")
	for repo, tip := range map[string]string{api: apiTip, ui: uiTip} {
		if got := gitRev(t, repo, "HEAD"); got != tip {
			t.Errorf("%s HEAD=%s want %s", filepath.Base(repo), got, tip)
		}
	}
	if got := gitRev(t, hand, "refs/remotes/origin/main"); got != handTip {
		t.Errorf("hand origin/main=%s want %s", got, handTip)
	}
	if got := gitRev(t, hand, "HEAD"); got != handHead {
		t.Errorf("moved a checkout grokwork did not make: %s", got)
	}
}
