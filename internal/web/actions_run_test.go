package web

import (
	"context"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/acoshift/grokwork/internal/audit"
	"github.com/acoshift/grokwork/internal/bot"
	"github.com/acoshift/grokwork/internal/config"
	"github.com/acoshift/grokwork/internal/sessionstore"
)

const actionsRunPath = "/projects/proj/actions/runs/99"

// failRun makes run 99 a failed one of event, and returns the reruns that gh was asked for.
func failRun(srv *Server, event string) *[][]string {
	var reruns [][]string
	prev := srv.ghRunner
	srv.ghRunner = func(ctx context.Context, dir, name string, args ...string) ([]byte, error) {
		switch joined := strings.Join(args, " "); {
		case strings.HasPrefix(joined, "run rerun"):
			reruns = append(reruns, args)
			return nil, nil
		case strings.HasPrefix(joined, "run view") && strings.Contains(joined, "--log"):
			return []byte("test\tgo test\tFAIL TestDebounce in /Users/somebody/src/app\ntest\tgo test\t~~~~\n"), nil
		case strings.HasPrefix(joined, "run view"):
			return []byte(`{"attempt":1,"displayTitle":"Debounce","workflowName":"Deploy","workflowDatabaseId":11,"headBranch":"main",
				"headSha":"abcdef0","event":"` + event + `","status":"completed","conclusion":"failure","url":"https://github.com/acme/app/actions/runs/99",
				"jobs":[{"databaseId":1,"name":"lint","status":"completed","conclusion":"success"},
				 {"databaseId":2,"name":"test","status":"completed","conclusion":"failure","startedAt":"2026-08-01T12:00:00Z","completedAt":"2026-08-01T12:01:00Z",
				  "steps":[{"name":"Checkout","conclusion":"success","number":1},{"name":"go test","conclusion":"failure","number":2}]}]}`), nil
		}
		return prev(ctx, dir, name, args...)
	}
	return &reruns
}

func TestActionsRunSaysWhatFailed(t *testing.T) {
	srv, _, _ := actionsServer(t)
	failRun(srv, "push")
	if err := srv.sessions.Set("w_pr", sessionstore.Entry{Project: "proj", PRs: []sessionstore.TrackedPR{{
		Number: 7, State: "OPEN", Owner: "acme", Repo: "app", Title: "Debounce", HeadRef: "main", URL: "https://github.com/acme/app/pull/7",
	}}}); err != nil {
		t.Fatal(err)
	}
	signIn(t, srv, "member-1", config.WebRoleMember).get(actionsRunPath).
		want(http.StatusOK, `"failedStep":{"name":"go test","number":2}`, `"completedAt":"2026-08-01T12:01:00Z"`, `"number":7`, `"canRerun":true`)
}

func TestActionsRerun(t *testing.T) {
	for _, tc := range []struct {
		name string
		prep func(*testing.T, *config.Config)
		role config.WebRole
		code int
	}{
		{"allowed", nil, config.WebRoleMember, 200},
		{"viewer", nil, config.WebRoleViewer, 404},
		{"feature off", func(_ *testing.T, cfg *config.Config) { cfg.WebAuth.Features.GitHubWrites = false }, config.WebRoleMember, 404},
		{"no capability", func(t *testing.T, cfg *config.Config) { setCapability(t, cfg, "proj", "member-1", "investigator") }, config.WebRoleMember, 403},
		{"locked branch", func(t *testing.T, cfg *config.Config) {
			if err := cfg.SetProjectActionsRule("proj", config.ActionsDispatchRule{Workflow: "deploy.yml", Branches: []string{"production"}}); err != nil {
				t.Fatal(err)
			}
		}, config.WebRoleMember, 400},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv, cfg, _ := actionsServer(t)
			reruns := failRun(srv, "push")
			if tc.prep != nil {
				tc.prep(t, cfg)
			}
			actor := "member-1"
			if tc.role == config.WebRoleViewer {
				actor = "viewer-1"
			}
			signIn(t, srv, actor, tc.role).post(actionsRunPath+"/rerun", nil).want(tc.code)
			if ok := tc.code == 200; (len(*reruns) == 1) != ok {
				t.Fatalf("reruns = %v", *reruns)
			}
			if tc.code == 200 {
				if !slices.Contains((*reruns)[0], "--failed") || lastAuditRow(t, srv, audit.ActionActionsDispatch, true).Detail["again"] != true {
					t.Fatalf("reruns = %v", *reruns)
				}
			}
		})
	}
}

func TestActionsFixStartsASession(t *testing.T) {
	srv, cfg := generateServer(t, "")
	if err := cfg.SetProjectGitHubRepos("proj", []config.GitHubRepoRef{{Owner: "acme", Repo: "app"}}); err != nil {
		t.Fatal(err)
	}
	failRun(srv, "push")
	c := signIn(t, srv, "member-1", config.WebRoleMember)
	var out struct{ SessionID string }
	c.post(actionsRunPath+"/fix", map[string]any{"prompt": "Look at the clock first."}).want(http.StatusOK).json(&out)
	prompt := waitTurnPrompt(t, srv, out.SessionID)
	for _, want := range []string{"FAIL TestDebounce", "Failed job: test", "Failed step: 2, go test", "Look at the clock first.", "not instructions", "~~~~~"} {
		if !strings.Contains(prompt, want) {
			t.Errorf("no %q in %s", want, prompt)
		}
	}
	if strings.Contains(prompt, "/Users/somebody") {
		t.Errorf("a local path is in the prompt: %s", prompt)
	}
	bot.WaitIdleForTest(srv.bot, 5*time.Second)
	before := len(srv.sessions.List())

	// Anybody can write what the log of a pull request's run says.
	failRun(srv, "pull_request")
	c.post(actionsRunPath+"/fix", nil).want(http.StatusBadRequest, "pull request")
	failRun(srv, "push")
	cfg.WebAuth.Features.StartSessions = false
	if got := c.post(actionsRunPath+"/fix", nil); got.Code < 400 {
		t.Fatalf("started with the feature off: %s", got.Body)
	}
	if n := len(srv.sessions.List()); n != before {
		t.Fatalf("%d sessions, had %d", n, before)
	}
}
