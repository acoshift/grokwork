package bot

import (
	"strings"
	"testing"
	"time"

	"github.com/acoshift/grokwork/internal/checks"
	"github.com/acoshift/grokwork/internal/config"
	"github.com/acoshift/grokwork/internal/ghapp/ghapptest"
)

func TestResultsComeFromTheApp(t *testing.T) {
	b, f, push, track := reportingBot(t)
	gh := ghapptest.New(t, "o/r")
	b.ghApps.Base = gh.URL
	if err := b.cfg.SetGlobalGitHubApp(config.GitHubAppConfig{AppID: "42", PrivateKey: gh.Key, Name: "Grok Work"}); err != nil {
		t.Fatal(err)
	}
	push("main", map[string]string{checks.Path: twoChecks})
	check := func(n int, branch, file string) string {
		t.Helper()
		sha := push(branch, map[string]string{file: branch})
		track(n, branch, sha)
		b.startPRChecks(time.Now())
		checksOf(t, b, n)
		return sha
	}
	sha := check(1, "one", "api/x")
	last := func(sha string) (state string) {
		all, _ := gh.Seen()
		for _, s := range all {
			if s.SHA == sha && s.Context == "grokwork" {
				state = s.State
				if !strings.Contains(s.TargetURL, "/checks/c_") || s.Repo != "o/r" {
					t.Fatalf("status=%+v", s)
				}
			}
		}
		return state
	}
	for range 500 {
		if last(sha) == "success" {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if last(sha) != "success" || len(f.posts) != 0 || b.GitHubAppProblem("app") != "" {
		t.Fatalf("app=%q gh=%q problem=%q", last(sha), f.posts, b.GitHubAppProblem("app"))
	}

	// Where the app is not installed, the results still arrive.
	other := ghapptest.New(t)
	b.ghApps.Base = other.URL
	if err := b.cfg.SetProjectGitHubApp("app", config.GitHubAppOwn, config.GitHubAppConfig{AppID: "42", PrivateKey: other.Key, Name: "Own"}); err != nil {
		t.Fatal(err)
	}
	sha = check(2, "two", "api/y")
	waitStatus(t, f, sha, "grokwork", "success")
	if p := b.GitHubAppProblem("app"); !strings.Contains(p, "o/r") || !strings.Contains(p, "not installed") {
		t.Fatalf("problem=%q", p)
	}
	if r := checksOf(t, b, 2); r.ReportError != "" {
		t.Fatalf("GitHub was told: %q", r.ReportError)
	}
	b.drainWG.Wait()
}
