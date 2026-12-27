package bot

import (
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/acoshift/grokwork/internal/agentauth"
	"github.com/acoshift/grokwork/internal/config"
	"github.com/acoshift/grokwork/internal/deploy"
)

func TestOpsDeployReads(t *testing.T) {
	data := t.TempDir()
	cfg := cherryCfg(t.TempDir(), nil, false)
	cfg.DataDir = data
	cfg.WebAuth = &config.WebAuthConfig{Enabled: true, Features: config.WebAuthFeatures{Deploy: true}}
	eng, err := deploy.NewEngine(cfg, data)
	if err != nil {
		t.Fatal(err)
	}
	b := &Bot{cfg: cfg, deploys: eng}
	checkout := filepath.Join(data, "deploys", "checkouts", "x")
	run, err := eng.SeedRunForTest(deploy.Run{
		Project: "app", Service: "web", Env: "prod", Status: deploy.StatusRunning, CurrentStep: 1, CheckoutPath: checkout,
		Steps: []deploy.StepRecord{{Name: "build", Command: "SECRET=1 make", Status: deploy.StatusSucceeded}, {Name: "push", Status: deploy.StatusRunning}},
	}, map[int]string{0: "built\n", 1: "pushing from " + checkout + "/bin\n"})
	if err != nil {
		t.Fatal(err)
	}
	cred := agentauth.Cred{ActorID: "u", Project: "app"}

	got, err := b.OpsDeployGet(t.Context(), cred, run.ID, 0)
	if err != nil || got.Done || got.Status != "running" || len(got.Steps) != 2 {
		t.Fatalf("%+v %v", got, err)
	}
	cur, err := b.OpsDeployLog(t.Context(), cred, run.ID, nil)
	if err != nil || cur.Name != "push" || !strings.Contains(cur.Log, "pushing") || strings.Contains(cur.Log, data) {
		t.Fatalf("%+v %v", cur, err)
	}
	first, err := b.OpsDeployLog(t.Context(), cred, run.ID, new(0))
	if err != nil || first.Name != "build" || first.Log != "built\n" {
		t.Fatalf("%+v %v", first, err)
	}
	if _, err := b.OpsDeployLog(t.Context(), cred, run.ID, new(9)); err == nil {
		t.Fatal("step out of range")
	}

	go func() {
		time.Sleep(50 * time.Millisecond)
		_ = eng.Store().Update(run.ID, func(r *deploy.Run) error { r.Status = deploy.StatusFailed; return nil })
	}()
	if got, err = b.OpsDeployGet(t.Context(), cred, run.ID, 20); err != nil || !got.Done || got.Status != "failed" {
		t.Fatalf("wait: %+v %v", got, err)
	}

	other := agentauth.Cred{ActorID: "u", Project: "other"}
	_, hidden := b.OpsDeployGet(t.Context(), other, run.ID, 0)
	_, missing := b.OpsDeployGet(t.Context(), other, deploy.NewRunID(), 0)
	if hidden == nil || missing == nil || hidden.Error() != missing.Error() {
		t.Fatalf("hidden=%v missing=%v", hidden, missing)
	}
}

func TestAgentGitHubRepo(t *testing.T) {
	cfg := cherryCfg(t.TempDir(), nil, false) // a folder that is not a repository
	pc := cfg.Projects["app"]
	pc.GitHub = &config.ProjectGitHubConfig{Repos: []config.GitHubRepoRef{{Owner: "acme", Repo: "web"}, {Owner: "acme", Repo: "api"}}}
	cfg.Projects["app"] = pc
	b := &Bot{cfg: cfg}
	if _, err := b.agentGitHubRepo(t.Context(), "app", "", ""); err == nil || !strings.Contains(err.Error(), "acme/web, acme/api") {
		t.Fatalf("several repositories need a choice: %v", err)
	}
	for _, in := range [][2]string{{"", "api"}, {"acme", "api"}, {"", "acme/api"}} {
		r, err := b.agentGitHubRepo(t.Context(), "app", in[0], in[1])
		if err != nil || r.Owner != "acme" || r.Repo != "api" {
			t.Fatalf("%v: %+v %v", in, r, err)
		}
	}
	for _, in := range [][2]string{{"evil", "api"}, {"", "nope"}, {"", "../x"}} {
		if _, err := b.agentGitHubRepo(t.Context(), "app", in[0], in[1]); err == nil {
			t.Fatalf("%v must be refused", in)
		}
	}

	pc.Path = initEmptyRepo(t)
	cfg.Projects["app"] = pc
	if r, err := b.agentGitHubRepo(t.Context(), "app", "", ""); err != nil || r.Repo != "web" {
		t.Fatalf("one checkout keeps its default: %+v %v", r, err)
	}
}

func TestOpsLogFetchesNewBranch(t *testing.T) {
	origin := initEmptyRepo(t)
	clone := filepath.Join(t.TempDir(), "clone")
	git := func(dir string, args ...string) {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	git(origin, "clone", "-q", origin, clone)
	git(origin, "branch", "staging")
	b := &Bot{cfg: cherryCfg(clone, nil, false)}
	cred := agentauth.Cred{ActorID: "u", Project: "app"}
	got, err := b.OpsLog(t.Context(), cred, "staging", "", "", 0)
	if err != nil || len(got.Commits) != 1 || got.Ref != "origin/staging" || got.FetchFailed {
		t.Fatalf("%+v %v", got, err)
	}
	git(clone, "remote", "set-url", "origin", filepath.Join(t.TempDir(), "gone"))
	if got, err = b.OpsLog(t.Context(), cred, "staging", "", "", 0); err != nil || !got.FetchFailed || len(got.Commits) != 1 {
		t.Fatalf("a failed fetch must still answer: %+v %v", got, err)
	}
}
