package web

import (
	"net/http"
	"slices"
	"testing"

	"github.com/acoshift/grokwork/internal/bot"
	"github.com/acoshift/grokwork/internal/config"
	"github.com/acoshift/grokwork/internal/sessionstore"
)

func TestPRFactsLeaveOutWhatIsNotKnown(t *testing.T) {
	srv, _, _ := testServer(t)
	for name, tc := range map[string]struct {
		row  bot.ShipPRRow
		want map[string]any
		not  []string
	}{
		"just found": {
			bot.ShipPRRow{State: "OPEN"},
			map[string]any{"state": "open", "ready": false}, []string{"checks", "review", "conflicts", "teamReview", "merging"},
		},
		"passed and approved": {
			bot.ShipPRRow{State: "OPEN", Checks: "✓ 3", Review: "APPROVED", MergeState: "CLEAN", Ready: true},
			map[string]any{"checks": "passed", "checksPassed": 3, "review": "approved", "conflicts": false, "ready": true}, nil,
		},
		"failed": {
			bot.ShipPRRow{State: "OPEN", Checks: "✓ 3 · ✗ 1 · … 2", Review: "REVIEW_REQUIRED", MergeState: "DIRTY"},
			map[string]any{"checks": "failed", "checksFailed": 1, "checksRunning": 2, "review": "waiting", "conflicts": true}, nil,
		},
		"merge state is being worked out": {
			bot.ShipPRRow{State: "OPEN", Checks: "… 2", MergeState: "calculating"},
			map[string]any{"checks": "running", "review": "none"}, []string{"conflicts"},
		},
		"nobody has checks": {
			bot.ShipPRRow{State: "OPEN", Checks: "none", ServerChecks: bot.ServerChecksNone},
			map[string]any{"checks": "none"}, nil,
		},
		"this server has not checked the commit": {
			bot.ShipPRRow{State: "OPEN", Checks: "✓ 3", ServerChecks: bot.ServerChecksMissing}, nil, []string{"checks"},
		},
		"this server's check failed": {
			bot.ShipPRRow{State: "OPEN", Checks: "✓ 3", ServerChecks: bot.ServerChecksFailed}, map[string]any{"checks": "failed"}, nil,
		},
		"the team asked for changes": {
			bot.ShipPRRow{State: "OPEN", Checks: "✓ 1", Review: "APPROVED", ChangesRequested: true, TeamRollup: "changes_requested"},
			map[string]any{"review": "changes", "teamReview": "changes_requested"}, nil,
		},
		"draft":  {bot.ShipPRRow{State: "DRAFT"}, map[string]any{"state": "draft"}, nil},
		"merged": {bot.ShipPRRow{State: "MERGED"}, map[string]any{"state": "merged"}, []string{"need", "findings"}},
	} {
		t.Run(name, func(t *testing.T) {
			got := srv.prFactsJSON(tc.row)
			for k, v := range tc.want {
				if got[k] != v {
					t.Errorf("%s = %v, want %v", k, got[k], v)
				}
			}
			for _, k := range tc.not {
				if v, ok := got[k]; ok {
					t.Errorf("%s = %v, and nobody knows it", k, v)
				}
			}
		})
	}
}

func factsPR(n int, checks string) sessionstore.TrackedPR {
	return sessionstore.TrackedPR{
		URL: "https://github.com/acme/app/pull/" + string(rune('0'+n)), Number: n, State: "OPEN", Title: "ledger rounding",
		Owner: "acme", Repo: "app", Checks: checks,
	}
}

func TestListsCarryPRFacts(t *testing.T) {
	srv, _, _ := testServer(t)
	seedSessions(t, srv, map[string]sessionstore.Entry{"w_facts": {
		Project: "proj", Goal: "ledger", OwnerID: "u", OwnerName: "Mint", PRs: []sessionstore.TrackedPR{factsPR(7, "✗ 1")},
		OpenQuestions: []sessionstore.OpenQuestion{{ID: "a", Status: "open"}, {ID: "b", Status: "answered"}},
	}})
	cancel, err := srv.bot.InjectActiveRunForTest("w_facts", "proj")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(cancel)
	c := signInOpen(t, srv)
	for _, path := range []string{
		"/projects/proj", "/projects/proj/ship", "/sessions", "/projects/proj/sessions", "/sessions/w_facts", "/search?q=ledger", "/running",
	} {
		c.get(path).want(http.StatusOK, `"facts":`, `"checks":"failed"`)
	}
	c.get("/running").want(http.StatusOK, `"sessionId":"w_facts"`)
	c.get("/sessions").want(http.StatusOK, `"openQuestionCount":1`, `"ownerName":"Mint"`)
}

func TestTodayRowsCarryPRFacts(t *testing.T) {
	srv, _, _ := authOnServer(t)
	seedSessions(t, srv, map[string]sessionstore.Entry{"w_facts": {
		Project: "proj", Goal: "ledger", OwnerID: "member-1", Label: sessionstore.LabelNeedsReview, PRs: []sessionstore.TrackedPR{factsPR(7, "✗ 1")},
	}})
	signIn(t, srv, "member-1", config.WebRoleMember).get("/projects/proj/today").want(http.StatusOK, `"sessionId":"w_facts"`, `"facts":`, `"checks":"failed"`)
}

// A pull request of a hidden project gives no facts, also where a visible session
// names it.
func TestPRFactsStayInsideVisibleProjects(t *testing.T) {
	srv := twoProjectAuthServer(t)
	member := userMCPPrincipal{ActorID: "member-1", Role: config.WebRoleMember}
	f := srv.prFactsFor(member, "")
	if _, ok := f.row("public", "acme", "public", 1); !ok {
		t.Error("the visible pull request has no facts")
	}
	if _, ok := f.row("secret", "acme", "secret", 2); ok || len(f.rows) != 1 {
		t.Errorf("rows = %v", f.rows)
	}
	if f := srv.prFactsFor(userMCPPrincipal{ActorID: "stranger", Role: config.WebRoleMember}, ""); len(f.rows) != 0 {
		t.Errorf("someone without a project sees %v", f.rows)
	}
	if f := srv.prFactsFor(userMCPPrincipal{ActorID: "admin-1", Role: config.WebRoleAdmin}, ""); len(f.rows) != 2 {
		t.Errorf("admin: %v", f.rows)
	}
}

func TestRunningShowsOnlyWhatTheViewerMaySee(t *testing.T) {
	srv := twoProjectAuthServer(t)
	if err := srv.sessions.Set("other-chat", sessionstore.Entry{Project: "public", OwnerID: "member-2", SessionKind: sessionstore.SessionKindProjectAgent}); err != nil {
		t.Fatal(err)
	}
	for id, project := range map[string]string{"th-public": "public", "other-chat": "public", "th-secret": "secret"} {
		cancel, err := srv.bot.InjectActiveRunForTest(id, project)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(cancel)
	}
	for _, project := range []string{"public", "secret"} {
		seedDeployRun(t, srv, boardRun(project, project+"-api", "abc1234", "running", "2026-07-01"))
		seedDeployRun(t, srv, boardRun(project, project+"-old", "abc1234", "succeeded", "2026-07-01"))
	}
	type reply struct {
		Runs    []struct{ SessionID string }
		Deploys []struct{ Service string }
	}
	var got reply
	signIn(t, srv, "member-1", config.WebRoleMember).get("/running").want(http.StatusOK).wantNot("secret", "other-chat").json(&got)
	if len(got.Runs) != 1 || got.Runs[0].SessionID != "th-public" || len(got.Deploys) != 1 || got.Deploys[0].Service != "public-api" {
		t.Fatalf("member: %+v", got)
	}
	signIn(t, srv, "admin-1", config.WebRoleAdmin).get("/running").want(http.StatusOK).wantNot("other-chat").json(&got)
	if len(got.Runs) != 2 || !slices.ContainsFunc(got.Runs, func(r struct{ SessionID string }) bool { return r.SessionID == "th-secret" }) || len(got.Deploys) != 2 {
		t.Fatalf("admin: %+v", got)
	}
}
