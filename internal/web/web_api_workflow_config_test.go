package web

import (
	"slices"
	"testing"
	"time"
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
