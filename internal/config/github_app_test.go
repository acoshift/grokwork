package config

import (
	"os"
	"strings"
	"testing"
)

func TestGitHubAppForProject(t *testing.T) {
	cfg, path := storageTestConfig(t)
	shared, own := GitHubAppConfig{AppID: "1", PrivateKey: "key-1", Name: "Shared"}, GitHubAppConfig{AppID: "2", PrivateKey: "key-2", Name: "Own"}
	uses := func(want string) {
		t.Helper()
		for _, c := range []*Config{cfg, reloadConfig(t, path)} {
			if app, ok := c.GitHubAppFor("app"); app.Name != want || ok != (want != "") {
				t.Fatalf("app=%+v ok=%v, want %q", app, ok, want)
			}
		}
	}
	set := func(mode string, app GitHubAppConfig) {
		t.Helper()
		if err := cfg.SetProjectGitHubApp("app", mode, app); err != nil {
			t.Fatal(err)
		}
	}
	if err := cfg.SetProjectMemory("app", false); err != nil {
		t.Fatal(err)
	}
	uses("")
	if err := cfg.SetGlobalGitHubApp(shared); err != nil {
		t.Fatal(err)
	}
	uses("Shared")
	set(GitHubAppOwn, own)
	// An unrelated save keeps both.
	if err := cfg.SetProjectMemory("app", true); err != nil {
		t.Fatal(err)
	}
	uses("Own")
	cloned := cloneProjectsMap(cfg.Projects)
	cloned["app"].GitHubApp.App.Name = "changed"
	uses("Own")
	set(GitHubAppOff, GitHubAppConfig{})
	uses("")
	if raw, _ := os.ReadFile(path); strings.Contains(string(raw), "key-2") {
		t.Fatal("the key of an app that nobody uses stays")
	}
	set(GitHubAppDefault, GitHubAppConfig{})
	uses("Shared")
	if cfg.SetProjectGitHubApp("app", GitHubAppOwn, GitHubAppConfig{AppID: "3"}) == nil || cfg.SetProjectGitHubApp("app", "typo", own) == nil || cfg.SetProjectGitHubApp("nope", GitHubAppOff, own) == nil {
		t.Fatal("accepted a bad setting")
	}
	uses("Shared")
	if err := cfg.SetGlobalGitHubApp(GitHubAppConfig{}); err != nil {
		t.Fatal(err)
	}
	uses("")
}
