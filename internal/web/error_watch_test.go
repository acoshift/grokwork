package web

import (
	"net/http"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/acoshift/grokwork/internal/config"
	"github.com/acoshift/grokwork/internal/deploy"
	"github.com/acoshift/grokwork/internal/errsrc"
	"github.com/acoshift/grokwork/internal/errwatch"
	"github.com/acoshift/grokwork/internal/sessionstore"
)

func TestPRInSubject(t *testing.T) {
	for in, want := range map[string]int{
		"fix: a cart (#12)": 12, `Revert "x (#12)" (#13)`: 13, "Merge pull request #7 from o/branch": 7,
		"fix #12 again": 0, "see (#12) later": 0, "": 0,
	} {
		if got := prInSubject(in); got != want {
			t.Errorf("%q = %d, want %d", in, got, want)
		}
	}
}

func TestNoteDeployFindsThePullRequests(t *testing.T) {
	srv, cfg, _ := authOnServer(t)
	repo := filepath.Join(t.TempDir(), "repo")
	runGitWeb(t, ".", "init", "-q", "-b", "main", repo)
	runGitWeb(t, repo, "remote", "add", "origin", "https://github.com/acme/app.git")
	commit := func(subject string) string {
		runGitWeb(t, repo, "commit", "-q", "--allow-empty", "-m", subject)
		sha, err := gitworktreeOutput(t, repo, "rev-parse", "HEAD")
		if err != nil {
			t.Fatal(err)
		}
		return sha
	}
	first := commit("one (#1)")
	commit("two (#2)")
	commit("straight to main")
	last := commit("three (#3)")
	pc := cfg.Projects["proj"]
	pc.Path = repo
	cfg.Projects["proj"] = pc
	newErrorProvider(t, srv, "proj")
	now := time.Now().UTC().Truncate(time.Second)
	run := func(sha, env string, status deploy.Status, ago time.Duration) deploy.Run {
		at := now.Add(-ago).Format(time.RFC3339)
		r, err := srv.Deploys().SeedRunForTest(deploy.Run{
			Project: "proj", Service: "api", Env: env, SHA: sha, ShortSHA: sha[:7], Status: status, QueuedAt: at, StartedAt: at, EndedAt: at,
		}, nil)
		if err != nil {
			t.Fatal(err)
		}
		return r
	}
	run(first, "prod", deploy.StatusSucceeded, 3*time.Hour)
	run(last, "prod", deploy.StatusFailed, 2*time.Hour) // never went live
	run(last, "dev", deploy.StatusSucceeded, 2*time.Hour)
	newest := run(last, "prod", deploy.StatusSucceeded, time.Minute)

	srv.noteDeploy(newest)
	if got := srv.bot.ErrorWatch().Get("proj").Deploys; len(got) != 0 {
		t.Fatalf("noted with the watch off: %+v", got)
	}
	if err := cfg.SetProjectErrorWatch("proj", true, 5, "admin-1", "Admin", now); err != nil {
		t.Fatal(err)
	}
	srv.noteDeploy(newest)
	srv.noteDeploy(run(first, "prod", deploy.StatusSucceeded, 0)) // a rollback brings nothing new
	got := srv.bot.ErrorWatch().Get("proj").Deploys
	if len(got) != 2 || !slices.Equal(got[0].PRs, []errwatch.PR{{Owner: "acme", Repo: "app", Number: 3}, {Owner: "acme", Repo: "app", Number: 2}}) || len(got[1].PRs) != 0 {
		t.Fatalf("deploys=%+v", got)
	}
}

func TestErrorsAPIShowsWhatTheWatchFound(t *testing.T) {
	srv, cfg, _ := authOnServer(t)
	newErrorProvider(t, srv, "proj")
	c := signIn(t, srv, "member-1", config.WebRoleMember)
	c.get("/projects/proj/errors").want(http.StatusOK).wantNot(`"watch"`)
	now := time.Now().UTC()
	if err := cfg.SetProjectErrorWatch("proj", true, 5, "admin-1", "Admin", now); err != nil {
		t.Fatal(err)
	}
	if err := srv.bot.ErrorWatch().Update("proj", func(p *errwatch.Project) error {
		p.Found = []errwatch.Found{{
			Error: sessionstore.TrackedError{Provider: errsrc.ProviderDeploys, ID: "iss1", Location: "loc", Resource: "api"},
			Cause: "THE-CAUSE", Reported: true, StartedAt: now, SessionID: "w_1",
			Deploy: &errwatch.Deploy{RunID: "d_1", PRs: []errwatch.PR{{Owner: "acme", Repo: "app", Number: 3}}},
		}}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	c.get("/projects/proj/errors").want(http.StatusOK, "THE-CAUSE", `"started":1`, `"limit":5`)
	c.get(errorIss1+"?location=loc&name=api").want(http.StatusOK, "THE-CAUSE", `"number":3`)
	if got := srv.errorsAfterPR("proj", errwatch.PR{Owner: "Acme", Repo: "app", Number: 3}); len(got) != 1 {
		t.Fatalf("got=%v", got)
	}
	if got := srv.errorsAfterPR("proj", errwatch.PR{Owner: "acme", Repo: "app", Number: 4}); got != nil {
		t.Fatalf("got=%v", got)
	}
}

func TestErrorWatchSetting(t *testing.T) {
	srv, cfg, _ := authOnServer(t)
	cfg.WebAuth.Features.StartSessions = true
	c := signIn(t, srv, "admin-1", config.WebRoleAdmin)
	on := map[string]any{"name": "proj", "enabled": true, "dailyLimit": 2}
	c.post("/config/project-errors-watch", on).want(http.StatusBadRequest, "error source")
	newErrorProvider(t, srv, "proj")
	c.post("/config/project-errors-watch", on).want(http.StatusOK)
	w := cfg.ProjectErrorWatch("proj")
	if !w.Enabled || w.Limit() != 2 || w.OwnerID != "admin-1" || w.Since.IsZero() {
		t.Fatalf("watch=%+v", w)
	}
	// Changing the limit is not a new start, and an omitted field stays.
	c.post("/config/project-errors-watch", map[string]any{"name": "proj", "dailyLimit": 3}).want(http.StatusOK)
	if got := cfg.ProjectErrorWatch("proj"); !got.Enabled || got.Limit() != 3 || !got.Since.Equal(w.Since) {
		t.Fatalf("watch=%+v", got)
	}
	c.post("/config/project-errors-watch", map[string]any{"name": "proj", "dailyLimit": 0}).want(http.StatusBadRequest)
	c.get("/config?project=proj").want(http.StatusOK, `"errorWatchEnabled":true`, `"errorWatchLimit":3`)
	cfg.WebAuth.Features.StartSessions = false
	c.post("/config/project-errors-watch", on).want(http.StatusBadRequest, "start sessions")
}
