package web

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/acoshift/grokwork/internal/audit"
	"github.com/acoshift/grokwork/internal/config"
)

const dispatchPath = "/projects/proj/actions/dispatch"

func TestWebAPIActionsDispatch(t *testing.T) {
	srv, _, calls := actionsServer(t)
	c := webAPIAs(t, srv, "member-1", config.WebRoleMember)
	c.post(t, dispatchPath, map[string]any{
		"workflow": ".github/workflows/deploy.yml", "ref": "main", "inputs": map[string]any{"env": "prod"},
	}).want(t, 200)
	call, ok := actionsDispatchCall(*calls)
	if !ok {
		t.Fatalf("no dispatch in %v", *calls)
	}
	args := strings.Join(call.args, " ")
	for _, want := range []string{"deploy.yml", "--ref main", "-f env=prod", "--repo acme/app"} {
		if !strings.Contains(args, want) {
			t.Errorf("gh %s: no %q", args, want)
		}
	}
	row := wantAuditRow(t, c, audit.ActionActionsDispatch, true)
	if row.Detail["ref"] != "main" || strings.Contains(fmt.Sprint(row.Detail), "prod") {
		t.Fatalf("audit=%+v", row.Detail)
	}
}

func TestWebAPIActionsDispatchRefusals(t *testing.T) {
	deploy := map[string]any{"workflow": ".github/workflows/deploy.yml", "ref": "main", "inputs": map[string]any{"env": "prod"}}
	for _, tc := range []struct {
		name string
		prep func(t *testing.T, cfg *config.Config)
		body map[string]any
		code int
		text string
	}{
		{"locked branch", func(t *testing.T, cfg *config.Config) {
			if err := cfg.SetProjectActionsRule("proj", config.ActionsDispatchRule{Workflow: "deploy.yml", Branches: []string{"production"}}); err != nil {
				t.Fatal(err)
			}
		}, deploy, 400, "not allowed for this workflow"},
		{"no capability", func(t *testing.T, cfg *config.Config) {
			if err := cfg.SetProjectSafeTeam("proj", true, "investigator", ""); err != nil {
				t.Fatal(err)
			}
		}, deploy, 403, ""},
		{"push-only workflow", nil, map[string]any{"workflow": ".github/workflows/ci.yml", "ref": "main"}, 400, "not dispatchable"},
		{"unknown workflow", nil, map[string]any{"workflow": "nope.yml", "ref": "main"}, 404, "not found"},
		{"no branch", nil, map[string]any{"workflow": "deploy.yml"}, 400, "branch"},
		{"other repo", nil, map[string]any{"owner": "acme", "repo": "secret", "workflow": "deploy.yml", "ref": "main"}, 400, "catalog"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv, cfg, calls := actionsServer(t)
			if tc.prep != nil {
				tc.prep(t, cfg)
			}
			c := webAPIAs(t, srv, "member-1", config.WebRoleMember)
			c.post(t, dispatchPath, tc.body).refused(t, tc.code, tc.text)
			if call, ok := actionsDispatchCall(*calls); ok {
				t.Fatalf("dispatched %v", call.args)
			}
			if row := wantAuditRow(t, c, audit.ActionActionsDispatch, false); row.Error == "" {
				t.Fatalf("audit without a reason: %+v", row)
			}
		})
	}
}

// The list offers exactly the branches that the dispatch takes.
func TestWebAPIActionsListBranches(t *testing.T) {
	srv, cfg, _ := actionsServer(t)
	c := webAPIAs(t, srv, "member-1", config.WebRoleMember)
	deploy := func() map[string]any {
		t.Helper()
		for _, w := range c.get(t, "/projects/proj/actions").want(t, 200).rows("workflows") {
			if w["name"] == "Deploy" {
				return w
			}
			if w["dispatchable"] != false {
				t.Errorf("push-only workflow is offered: %v", w)
			}
		}
		t.Fatal("no Deploy workflow")
		return nil
	}
	if w := deploy(); w["dispatchable"] != true || w["locked"] != false || !strings.Contains(fmt.Sprint(w["branches"]), "feature") {
		t.Fatalf("deploy=%v", w)
	}
	if err := cfg.SetProjectActionsRule("proj", config.ActionsDispatchRule{Workflow: "deploy.yml", Branches: []string{"production"}}); err != nil {
		t.Fatal(err)
	}
	if w := deploy(); w["locked"] != true || fmt.Sprint(w["branches"]) != "[production]" {
		t.Fatalf("locked deploy=%v", w)
	}
}

// The workflow file comes from the project's primary branch, not from
// whatever origin/HEAD points at.
func TestWebAPIActionsDispatchReadsThePrimaryBranch(t *testing.T) {
	srv, cfg, _ := actionsServer(t)
	if err := cfg.SetProjectPrimaryBranch("proj", "prod"); err != nil {
		t.Fatal(err)
	}
	inner := srv.ghRunner
	var blobs []string
	srv.ghRunner = func(ctx context.Context, dir, name string, args ...string) ([]byte, error) {
		last := args[len(args)-1]
		switch {
		case name == "git" && slices.Contains(args, "--verify"):
			if last == "origin/prod" {
				return []byte("sha-prod\n"), nil
			}
			return []byte("sha-main\n"), nil
		case name == "git" && slices.Contains(args, "cat-file"):
			blobs = append(blobs, last)
			if strings.HasPrefix(last, "sha-prod:") {
				return []byte(testDispatchWorkflowYAML), nil
			}
			return []byte(testPushOnlyWorkflowYAML), nil
		}
		return inner(ctx, dir, name, args...)
	}
	c := webAPIAs(t, srv, "member-1", config.WebRoleMember)
	c.post(t, dispatchPath, map[string]any{"workflow": "deploy.yml", "ref": "prod", "inputs": map[string]any{"env": "dev"}}).want(t, 200)
	if len(blobs) != 1 || !strings.HasPrefix(blobs[0], "sha-prod:") {
		t.Fatalf("read %v", blobs)
	}
}
