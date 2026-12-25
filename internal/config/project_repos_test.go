package config

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// grokwork usually runs from its own checkout with data/ inside it, so git in
// an empty project folder would answer for that checkout.
func TestEmptyManagedProjectShowsNoOuterRepository(t *testing.T) {
	outer := t.TempDir()
	for _, args := range [][]string{{"init", "-q"}, {"remote", "add", "origin", "https://github.com/acme/outer.git"}} {
		if out, err := exec.Command("git", append([]string{"-C", outer}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("%v: %s", err, out)
		}
	}
	data := filepath.Join(outer, "data")
	managed := filepath.Join(data, "repos", "shop")
	sub := filepath.Join(outer, "packages")
	for _, d := range []string{managed, sub} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	cfg := &Config{DataDir: data, Projects: ProjectsMap{"shop": {Path: managed}, "mono": {Path: sub}}}
	if repos, err := cfg.ProjectRepoCatalog(t.Context(), "shop"); err != nil || len(repos) != 0 {
		t.Fatalf("shop repos=%v err=%v", repos, err)
	}
	// A project that is a folder of a monorepo still finds its repository.
	if repos, err := cfg.ProjectRepoCatalog(t.Context(), "mono"); err != nil || len(repos) != 1 || repos[0].Repo != "outer" {
		t.Fatalf("mono repos=%v err=%v", repos, err)
	}
	if !cfg.ProjectManaged("shop") || cfg.ProjectManaged("mono") || cfg.ProjectManaged("none") {
		t.Fatal("ProjectManaged is wrong")
	}

	cmd := exec.Command("git", "-C", managed, "rev-parse", "--show-toplevel")
	cmd.Env = append(os.Environ(), GitCeilingEnv+"="+cfg.GitCeilingValue(""))
	if out, err := cmd.CombinedOutput(); err == nil {
		t.Fatalf("git found %s", out)
	}
	if v := cfg.GitCeilingValue("/already"); !strings.HasPrefix(v, "/already"+string(filepath.ListSeparator)) {
		t.Fatalf("value=%q", v)
	}
}

// The Grok Origin setting names one repository: it follows the only one in a
// managed folder, and none of several.
func TestGrokOriginSettingsReachTheOnlyRepository(t *testing.T) {
	c := &Config{DataDir: t.TempDir()}
	root := filepath.Join(c.ReposRoot(), "shop")
	api := filepath.Join(root, "api")
	if err := os.MkdirAll(filepath.Join(api, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	c.Projects = ProjectsMap{"shop": {Path: root, PreferGrokOrigin: true, GrokOriginRepo: "o/api"}}
	if got, _ := c.ProjectPath("shop"); got != api {
		t.Fatalf("path=%q", got)
	}
	if got := c.GrokOriginSettingsForPath(api); got.Repo != "o/api" {
		t.Fatalf("one repository: %+v", got)
	}
	if err := os.MkdirAll(filepath.Join(root, "ui", ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	if got := c.GrokOriginSettingsForPath(api); got.Repo != "" {
		t.Fatalf("two repositories: %+v", got)
	}
	if got, _ := c.ProjectPath("shop"); got != root {
		t.Fatalf("path=%q", got)
	}
}
