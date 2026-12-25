package web

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/acoshift/grokwork/internal/config"
	"github.com/acoshift/grokwork/internal/grokrun"
)

func TestWebAPISLAConfig(t *testing.T) {
	srv, cfg, _ := testServer(t)
	c := webAPIOpen(srv)
	save := func(sla map[string]any) webAPIReply {
		t.Helper()
		return c.post(t, "/config/project-sla", map[string]any{"project": "proj", "sla": sla})
	}
	want := func(severity string, first, resolution time.Duration) {
		t.Helper()
		if f, r := cfg.ProjectSLA("proj", severity); f != first || r != resolution {
			t.Fatalf("%s=%v/%v want %v/%v", severity, f, r, first, resolution)
		}
	}
	save(map[string]any{
		"critical": map[string]any{"firstResponseMinutes": 60, "resolutionMinutes": 480},
		"high":     map[string]any{"firstResponseMinutes": 240},
	}).want(t, 200)
	want("critical", time.Hour, 8*time.Hour)
	want("high", 4*time.Hour, 0)

	// A refused save leaves the targets as they were.
	for _, bad := range []any{"soon", -5, true, "1h"} {
		save(map[string]any{"critical": map[string]any{"firstResponseMinutes": bad}}).want(t, 400)
		want("critical", time.Hour, 8*time.Hour)
	}
	save(map[string]any{"sev1": map[string]any{"firstResponseMinutes": 5}}).want(t, 400)
	want("critical", time.Hour, 8*time.Hour)

	save(map[string]any{"critical": map[string]any{}}).want(t, 200)
	want("critical", 0, 0)
	want("high", 0, 0)
}

func TestWebAPIPromoteConfig(t *testing.T) {
	srv, cfg, _ := testServer(t)
	c := webAPIOpen(srv)
	for _, force := range []bool{true, false} {
		c.post(t, "/config/project-cherry-pick-targets", map[string]any{"project": "proj", "targets": []string{"staging", "production"}, "forcePush": force}).want(t, 200)
		if got := cfg.ProjectCherryPickTargets("proj"); !slices.Equal(got, []string{"staging", "production"}) || cfg.ProjectForcePushTargets("proj") != force {
			t.Fatalf("targets=%v force=%v", got, cfg.ProjectForcePushTargets("proj"))
		}
	}
}

func TestWebAPIActionsRuleConfig(t *testing.T) {
	srv, cfg, _ := testServer(t)
	c := webAPIOpen(srv)
	const workflow = ".github/workflows/deploy.yml"
	rule := map[string]any{"project": "proj", "workflow": "deploy.yml", "repo": "app"}
	// A lock on no branch would let nothing, or everything, through.
	c.post(t, "/config/project-actions-rule", map[string]any{"project": "proj", "workflow": "deploy.yml", "repo": "app", "branches": []string{" ", ""}}).want(t, 400)
	if _, locked := cfg.ActionsDispatchBranches("proj", "acme", "app", workflow); locked {
		t.Fatal("a refused rule was saved")
	}
	rule["branches"] = []string{"production", "staging"}
	c.post(t, "/config/project-actions-rule", rule).want(t, 200)
	if got, locked := cfg.ActionsDispatchBranches("proj", "acme", "app", workflow); !locked || !slices.Equal(got, []string{"production", "staging"}) {
		t.Fatalf("branches=%v locked=%v", got, locked)
	}
	c.post(t, "/config/project-actions-rule-remove", rule).want(t, 200)
	if _, locked := cfg.ActionsDispatchBranches("proj", "acme", "app", workflow); locked {
		t.Fatal("still locked")
	}
}

func TestWebAPIVerifyDraft(t *testing.T) {
	srv, cfg, _ := testServer(t)
	if err := cfg.SetProjectVerifyCommands("proj", []config.VerifyCommand{{Name: "old", Command: "echo old"}}); err != nil {
		t.Fatal(err)
	}
	reply, fail := "Here you go:\n\n```\nunit | go test ./...\nlint | make lint | 120000\n```\n", error(nil)
	srv.suggestVerify = func(_ context.Context, _ grokrun.CLI, cwd string, _ time.Duration, _ *grokrun.SuggestStreamHooks) (string, error) {
		if want, _ := cfg.ProjectPath("proj"); cwd != want {
			t.Errorf("looked in %s", cwd)
		}
		return reply, fail
	}
	c := webAPIOpen(srv)
	draft := func() webAPIReply {
		t.Helper()
		return c.post(t, "/config/project-verify-generate", map[string]any{"project": "proj"})
	}
	if got := draft().want(t, 200); got.str("text") != "unit | go test ./...\nlint | make lint | 120000" || got.body["count"] != float64(2) {
		t.Fatalf("draft=%s", got.raw)
	}
	fail = context.DeadlineExceeded
	draft().refused(t, 400, "deadline")
	// A draft is only shown.
	if got := cfg.ProjectVerifyCommands("proj"); len(got) != 1 || got[0].Name != "old" {
		t.Fatalf("saved=%v", got)
	}
}
