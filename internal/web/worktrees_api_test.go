package web

import (
	"context"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/acoshift/grokwork/internal/audit"
	"github.com/acoshift/grokwork/internal/config"
	"github.com/acoshift/grokwork/internal/gitworktree"
	"github.com/acoshift/grokwork/internal/sessionstore"
)

func seedWorktree(t *testing.T, srv *Server, project, thread string) string {
	t.Helper()
	repo, _ := srv.cfg.ProjectPath(project)
	for _, args := range [][]string{
		{"init"},
		{"-c", "user.name=test", "-c", "user.email=test@example.com", "commit", "--allow-empty", "-m", "init"},
	} {
		if out, err := exec.Command("git", append([]string{"-C", repo}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	tr, err := gitworktree.Ensure(context.Background(), repo, srv.cfg.WorktreesRoot(), project, thread)
	if err != nil {
		t.Fatal(err)
	}
	if err := srv.sessions.Set(thread, sessionstore.Entry{
		SessionID: "sw", Project: project, Cwd: tr.Path, MainCwd: repo, WorktreeBranch: tr.Branch,
	}); err != nil {
		t.Fatal(err)
	}
	return tr.Path
}

// Pruning deletes a checkout that may hold work, so only an admin may.
func TestWorktreesAPIPrune(t *testing.T) {
	srv, _, _ := authOnServer(t)
	path := seedWorktree(t, srv, "proj", "wt-1")
	args := map[string]any{"threadId": "wt-1", "project": "proj"}
	exists := func() bool { _, err := os.Stat(path); return err == nil }

	for actor, role := range map[string]config.WebRole{"member-1": config.WebRoleMember, "viewer-1": config.WebRoleViewer} {
		c := signIn(t, srv, actor, role)
		c.get("/worktrees").want(http.StatusOK, "wt-1").wantNot(filepath.Dir(path))
		c.post("/worktrees/prune", args).want(http.StatusForbidden)
		c.post("/worktrees/prune-idle", nil).want(http.StatusForbidden)
	}
	if !exists() {
		t.Fatal("a refused prune removed the worktree")
	}

	admin := signIn(t, srv, "admin-1", config.WebRoleAdmin)
	admin.post("/worktrees/prune", map[string]any{"threadId": "wt-1", "project": "other"}).want(http.StatusNotFound)
	lastAuditRow(t, srv, audit.ActionWorktreePrune, false)
	if !exists() {
		t.Fatal("pruned under another project's name")
	}
	admin.post("/worktrees/prune", args).want(http.StatusOK)
	if exists() {
		t.Fatal("worktree still on disk")
	}
	if ev := lastAuditRow(t, srv, audit.ActionWorktreePrune, true); ev.Actor != "admin-1" || ev.Detail["threadId"] != "wt-1" {
		t.Fatalf("audit = %+v", ev)
	}
	admin.post("/worktrees/prune-idle", nil).want(http.StatusOK, `"count":0`)
	lastAuditRow(t, srv, audit.ActionWorktreePruneIdle, true)
}

func TestWorktreesAPIHidesOtherProjects(t *testing.T) {
	srv := twoProjectAuthServer(t)
	seedWorktree(t, srv, "secret", "wt-secret")
	c := signIn(t, srv, "member-1", config.WebRoleMember)
	c.get("/worktrees").want(http.StatusOK).wantNot("wt-secret")
	c.get("/projects/secret/worktrees").want(http.StatusNotFound)
}
