package web

import (
	"net/http"
	"slices"
	"testing"
	"time"

	"github.com/acoshift/grokwork/internal/bot"
	"github.com/acoshift/grokwork/internal/checks"
	"github.com/acoshift/grokwork/internal/config"
	"github.com/acoshift/grokwork/internal/history"
	"github.com/acoshift/grokwork/internal/projmemory"
	"github.com/acoshift/grokwork/internal/sessionstore"
	"github.com/acoshift/grokwork/internal/usermcp"
)

func TestConfigSaysWhatModelsAreUsedFor(t *testing.T) {
	srv, cfg, _ := authOnServer(t)
	cfg.Model, cfg.QuickReviewModel = "claude-opus-5", "claude-haiku-4-5"
	if err := srv.history.Append("w_used", history.Turn{Project: "proj", Agent: "claude", Model: "claude-sonnet-5", Status: "done", Usage: &history.Usage{InputTokens: 5}}); err != nil {
		t.Fatal(err)
	}
	var got struct {
		ModelRateItems []struct {
			Model string
			Uses  []string
		}
		ModelsUsed           map[string]time.Time
		MaxConcurrentDeploys int
		DiscordConnected     *bool
	}
	signIn(t, srv, "admin-1", config.WebRoleAdmin).get("/config").want(http.StatusOK).json(&got)
	uses := map[string][]string{}
	for _, m := range got.ModelRateItems {
		uses[m.Model] = m.Uses
	}
	if !slices.Contains(uses["claude-opus-5"], "Tasks") || !slices.Contains(uses["claude-haiku-4-5"], "Quick reviews") || len(uses["claude-sonnet-5"]) != 0 {
		t.Errorf("uses = %v", uses)
	}
	if got.ModelsUsed["claude-sonnet-5"].IsZero() || len(got.ModelsUsed) != 1 {
		t.Errorf("used = %v", got.ModelsUsed)
	}
	if got.MaxConcurrentDeploys != config.DefaultMaxConcurrentDeploys || got.DiscordConnected == nil || *got.DiscordConnected {
		t.Errorf("config = %+v", got)
	}
	signIn(t, srv, "member-1", config.WebRoleMember).get("/config").want(http.StatusForbidden)
}

func TestSecretSaysWhoChangedIt(t *testing.T) {
	srv, _, _ := authOnServer(t)
	c := signIn(t, srv, "admin-1", config.WebRoleAdmin)
	c.post("/config/project-secret", map[string]any{"project": "proj", "key": "TEST_DB_URL", "value": "hunter2-hunter2"}).want(http.StatusOK)
	c.get("/config?project=proj").want(http.StatusOK, `"changedBy":"admin-1"`).wantNot("hunter2")
}

func TestCheckRunSaysWhetherGitHubWasTold(t *testing.T) {
	srv, _, _ := testServer(t)
	e := srv.bot.PRChecks()
	for _, r := range []checks.Run{
		{PR: checks.PR{Project: "proj", Owner: "acme", Repo: "app", Number: 1}, SHA: "aaa", Status: checks.Failed, Checks: []checks.Check{{Name: "api"}}, Reported: map[string]string{"api": "failure"}},
		{PR: checks.PR{Project: "proj", Owner: "acme", Repo: "app", Number: 2}, SHA: "bbb", Status: checks.Passed, Checks: []checks.Check{{Name: "api"}}},
		{PR: checks.PR{Project: "proj", Owner: "acme", Repo: "app"}, Session: "w_1", SHA: "ccc", Status: checks.Passed, Checks: []checks.Check{{Name: "api"}}},
	} {
		if err := e.Record(r); err != nil {
			t.Fatal(err)
		}
	}
	var got struct {
		Runs []struct {
			SHA           string
			Told, Reports *bool
		}
	}
	signInOpen(t, srv).get("/projects/proj/checks").want(http.StatusOK).json(&got)
	if len(got.Runs) != 3 {
		t.Fatalf("runs = %+v", got.Runs)
	}
	for _, r := range got.Runs {
		if r.SHA == "ccc" {
			if r.Told != nil {
				t.Error("a session's own checks are not for GitHub")
			}
		} else if r.Told == nil || *r.Told != (r.SHA == "aaa") || *r.Reports {
			t.Errorf("%+v", r)
		}
	}
}

func TestWorktreeRowsSayWhatTheyHold(t *testing.T) {
	srv, _, _ := authOnServer(t)
	seedWorktree(t, srv, "proj", "wt-1")
	seedWorktree(t, srv, "proj", "wt-chat")
	for id, e := range map[string]func(*sessionstore.Entry){
		"wt-1": func(e *sessionstore.Entry) { e.Goal = "Fix the checkout" },
		"wt-chat": func(e *sessionstore.Entry) {
			e.Goal, e.OwnerID, e.SessionKind = "PRIVATE-GOAL", "admin-1", sessionstore.SessionKindProjectAgent
		},
	} {
		if _, _, err := srv.sessions.Patch(id, e); err != nil {
			t.Fatal(err)
		}
	}
	c := signIn(t, srv, "member-1", config.WebRoleMember)
	before := srv.computeLiveRevs().Worktrees
	first := c.get("/worktrees").want(http.StatusOK, `"title":"Fix the checkout"`).wantNot("PRIVATE-GOAL")
	type row struct {
		ThreadID  string
		SizeBytes *int64
		Unsaved   *bool
	}
	var got struct{ Worktrees []row }
	first.json(&got)
	deadline := time.Now().Add(10 * time.Second)
	for slices.ContainsFunc(got.Worktrees, func(r row) bool { return r.SizeBytes == nil || r.Unsaved == nil }) {
		if time.Now().After(deadline) {
			t.Fatalf("never measured: %+v", got.Worktrees)
		}
		time.Sleep(20 * time.Millisecond)
		got.Worktrees = nil
		c.get("/worktrees").want(http.StatusOK).json(&got)
	}
	if len(got.Worktrees) != 2 || *got.Worktrees[0].Unsaved {
		t.Fatalf("rows = %+v", got.Worktrees)
	}
	if srv.computeLiveRevs().Worktrees == before {
		t.Error("open pages do not learn of the sizes")
	}
}

func TestMemoryCountsOnlyWhatAgentsRead(t *testing.T) {
	f := projectAgentFixture(t)
	n, err := f.srv.bot.Memory().Write("proj", "tests", "how to test", "b", 0, projmemory.By{})
	if err != nil {
		t.Fatal(err)
	}
	c := signIn(t, f.srv, "member-1", config.WebRoleMember)
	c.get(memoryAPI + "/tests").want(http.StatusOK).wantNot(`"reads"`)
	cred := chatCred("member-1")
	if _, err := f.srv.ProjectAgentCall(t.Context(), cred, usermcp.ToolMemoryRead, map[string]any{"name": "tests"}); err != nil {
		t.Fatal(err)
	}
	c.get(memoryAPI+"/tests").want(http.StatusOK, `"reads":1`, `"lastReadAt"`)
	c.get(memoryAPI).want(http.StatusOK, `"reads":1`, `"readsSince"`)
	if again, err := f.srv.bot.Memory().Get("proj", "tests"); err != nil || again.Revision != n.Revision {
		t.Fatalf("a read changed the revision: %+v %v", again, err)
	}
	bot.WaitIdleForTest(f.srv.bot, time.Second)
}
