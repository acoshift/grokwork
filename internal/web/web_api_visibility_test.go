package web

import (
	"fmt"
	"net/http"
	"os"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/acoshift/grokwork/internal/audit"
	"github.com/acoshift/grokwork/internal/config"
	"github.com/acoshift/grokwork/internal/ghpr"
	"github.com/acoshift/grokwork/internal/gitworktree"
	"github.com/acoshift/grokwork/internal/history"
	"github.com/acoshift/grokwork/internal/messages"
	"github.com/acoshift/grokwork/internal/sessionstore"
)

// hiddenReads names one address in the project "secret" for every route that
// reads something of one project. TestWebAPIHiddenReadsListIsComplete checks
// it against the routes themselves.
var hiddenReads = map[string]string{
	"/projects/{project}":                              "/projects/secret",
	"/projects/{project}/models":                       "/projects/secret/models",
	"/projects/{project}/mentions":                     "/projects/secret/mentions",
	"/projects/{project}/skills":                       "/projects/secret/skills",
	"/projects/{project}/mention-files":                "/projects/secret/mention-files",
	"/projects/{project}/today":                        "/projects/secret/today",
	"/projects/{project}/spend":                        "/projects/secret/spend",
	"/projects/{project}/sessions":                     "/projects/secret/sessions",
	"/projects/{project}/cases":                        "/projects/secret/cases",
	"/projects/{project}/agent":                        "/projects/secret/agent",
	"/projects/{project}/agent/turns/{n}/files/{name}": "/projects/secret/agent/turns/1/files/shot.png",
	"/projects/{project}/agent/run/files/{name}":       "/projects/secret/agent/run/files/shot.png",
	"/projects/{project}/github-images":                "/projects/secret/github-images?u=https://github.com/user-attachments/assets/abcd",
	"/projects/{project}/issues":                       "/projects/secret/issues",
	"/projects/{project}/issues/{n}":                   "/projects/secret/issues/2",
	"/projects/{project}/linear":                       "/projects/secret/linear",
	"/projects/{project}/linear/{identifier}":          "/projects/secret/linear/ENG-1",
	"/projects/{project}/clickup":                      "/projects/secret/clickup",
	"/projects/{project}/clickup/{id}":                 "/projects/secret/clickup/abc",
	"/projects/{project}/errors":                       "/projects/secret/errors",
	"/projects/{project}/errors/{src}/{id}":            "/projects/secret/errors/gcp/x",
	"/projects/{project}/ship":                         "/projects/secret/ship",
	"/projects/{project}/ready-notices":                "/projects/secret/ready-notices",
	"/projects/{project}/reviews":                      "/projects/secret/reviews",
	"/projects/{project}/commits":                      "/projects/secret/commits",
	"/projects/{project}/commits/{sha}":                "/projects/secret/commits/abcdef1",
	"/projects/{project}/commits/{sha}/diff":           "/projects/secret/commits/abcdef1/diff?path=a.go",
	"/projects/{project}/cherrypick/{id}":              "/projects/secret/cherrypick/" + hiddenJob,
	"/projects/{project}/code":                         "/projects/secret/code",
	"/projects/{project}/code/file":                    "/projects/secret/code/file?path=README",
	"/projects/{project}/code/raw":                     "/projects/secret/code/raw?path=README",
	"/projects/{project}/deploys":                      "/projects/secret/deploys",
	"/projects/{project}/deploys/preview":              "/projects/secret/deploys/preview?env=dev",
	"/projects/{project}/deploys/{runId}":              "/projects/secret/deploys/d1",
	"/projects/{project}/deploys/{runId}/log":          "/projects/secret/deploys/d1/log?step=0",
	"/projects/{project}/actions":                      "/projects/secret/actions",
	"/projects/{project}/actions/runs/{runId}":         "/projects/secret/actions/runs/9",
	"/projects/{project}/actions/runs/{runId}/job":     "/projects/secret/actions/runs/9/job?job=1",
	"/projects/{project}/files":                        "/projects/secret/files",
	"/projects/{project}/files/download":               "/projects/secret/files/download?key=a",
	"/projects/{project}/files/preview":                "/projects/secret/files/preview?key=a",
	"/projects/{project}/schedules":                    "/projects/secret/schedules",
	"/projects/{project}/memory":                       "/projects/secret/memory",
	"/projects/{project}/checks":                       "/projects/secret/checks",
	"/projects/{project}/checks-file":                  "/projects/secret/checks-file",
	"/projects/{project}/checks/{id}":                  "/projects/secret/checks/c_0123456789abcdef",
	"/projects/{project}/checks/{id}/log":              "/projects/secret/checks/c_0123456789abcdef/log?check=a",
	"/projects/{project}/memory-suggestions":           "/projects/secret/memory-suggestions",
	"/projects/{project}/memory/{name}":                "/projects/secret/memory/tests",
	"/projects/{project}/worktrees":                    "/projects/secret/worktrees",
	"/history/{sessionId}":                             "/history/th-secret",
	"/sessions/{sessionId}":                            "/sessions/th-secret",
	"/sessions/{sessionId}/status":                     "/sessions/th-secret/status",
	"/sessions/{sessionId}/live":                       "/sessions/th-secret/live",
	"/sessions/{sessionId}/diff":                       "/sessions/th-secret/diff",
	"/sessions/{sessionId}/turns/{n}/files/{name}":     "/sessions/th-secret/turns/1/files/shot.png",
	"/sessions/{sessionId}/run/files/{name}":           "/sessions/th-secret/run/files/shot.png",
	"/sessions/{sessionId}/artifacts/{name}":           "/sessions/th-secret/artifacts/out.xlsx",
	"/cases/{key}":                                     "/cases/SECRET-1",
	"/projects/{project}/people":                       "/projects/secret/people",
	"/people/{id}/picture":                             "/people/other-user/picture",
	"/messages/{id}":                                   "/messages/" + hiddenConversation,
	"/messages/{id}/files/{file}":                      "/messages/" + hiddenConversation + "/files/" + hiddenFile,
	"/sessions/{sessionId}/handover":                   "/sessions/th-secret/handover",
	"/prs/{owner}/{repo}/{n}":                          "/prs/acme/secret/2?project=secret",
	"/prs/{owner}/{repo}/{n}/diff":                     "/prs/acme/secret/2/diff?project=secret",
	"/prs/{owner}/{repo}/{n}/ask":                      "/prs/acme/secret/2/ask?project=secret",
}

const (
	hiddenConversation = "m_eeeeeeeeeeeeeeeeeeeeeeeeeeeeeeee"
	hiddenFile         = "f_eeeeeeeeeeeeeeeeeeeeeeeeeeeeeeee"
)

const hiddenJob = "cp_eeeeeeeeeeeeeeeeeeeeeeeeeeeeeeee"

func TestWebAPIHiddenReadsListIsComplete(t *testing.T) {
	src, err := os.ReadFile("user_api.go")
	if err != nil {
		t.Fatal(err)
	}
	seen := 0
	for _, m := range regexp.MustCompile(`"GET (/[^"]*\{[^"]*)"`).FindAllStringSubmatch(string(src), -1) {
		if strings.HasPrefix(m[1], "/config/") || strings.HasPrefix(m[1], "/audit/") { // admin only
			continue
		}
		seen++
		if hiddenReads[m[1]] == "" {
			t.Errorf("%s has no hidden-project case", m[1])
		}
	}
	if seen < len(hiddenReads) {
		t.Fatalf("found %d routes, the list has %d", seen, len(hiddenReads))
	}
}

// Knowing the id of a session, PR, or case opens nothing outside the caller's
// projects, and the refusal is the one that a missing project gets.
func TestWebAPIReadsHideOtherProjects(t *testing.T) {
	srv := twoProjectAuthServer(t)
	srv.cfg.WebAuth.Features = allWebFeatures(true)
	for _, name := range []string{"public", "secret"} {
		if err := srv.cfg.SetProjectGitHubRepos(name, []config.GitHubRepoRef{{Owner: "acme", Repo: name}}); err != nil {
			t.Fatal(err)
		}
	}
	if err := srv.sessions.Set("case-secret", sessionstore.Entry{
		Project: "secret", Mode: "case", Phase: sessionstore.PhaseIntake, CaseKey: "SECRET-1", CustomerTitle: "work on secret",
	}); err != nil {
		t.Fatal(err)
	}
	if err := gitworktree.SaveJob(srv.cfg.DataDir, gitworktree.Job{
		ID: hiddenJob, Project: "secret", Target: "secret pr", Status: gitworktree.JobStatusConflict,
	}); err != nil {
		t.Fatal(err)
	}
	// The caller is in this one, and has no access to its project.
	talk := messages.Conversation{ID: hiddenConversation, Project: "secret", Subject: "work on secret", People: []string{"admin-1", "member-1"}}
	if err := talk.Add(messages.Message{ID: messages.NewID(), From: "admin-1", Text: "work on secret", Files: []messages.File{{ID: hiddenFile, Name: "work on secret"}}}); err != nil {
		t.Fatal(err)
	}
	if err := srv.bot.Messages().Create(talk, nil); err != nil {
		t.Fatal(err)
	}
	mu, calls := stubGH(srv)
	member := webAPIAs(t, srv, "member-1", config.WebRoleMember)
	for route, path := range hiddenReads {
		got := member.get(t, path)
		if got.code != http.StatusNotFound {
			t.Errorf("%s: status=%d body=%s", route, got.code, got.raw)
		}
		for _, leak := range []string{"work on secret", "secret pr", srv.cfg.Projects["secret"].Path} {
			if strings.Contains(got.raw, leak) {
				t.Errorf("%s leaked %q: %s", route, leak, got.raw)
			}
		}
		if strings.HasPrefix(path, "/projects/secret") {
			if missing := member.get(t, strings.Replace(path, "/projects/secret", "/projects/no-such", 1)); missing.raw != got.raw || missing.code != got.code {
				t.Errorf("%s: hidden=%s missing=%s", route, got.raw, missing.raw)
			}
		}
	}
	mu.Lock()
	if len(*calls) != 0 {
		t.Errorf("hidden reads ran %v", *calls)
	}
	mu.Unlock()
	// Without ?project= the PR must not be found by its number either.
	member.get(t, "/prs/acme/secret/2").want(t, 404)

	member.get(t, "/sessions/th-public").want(t, 200)
	member.get(t, "/history/th-public").want(t, 200)
	member.get(t, "/projects/public").want(t, 200)
	admin := webAPIAs(t, srv, "admin-1", config.WebRoleAdmin)
	for _, path := range []string{"/sessions/th-secret", "/history/th-secret", "/projects/secret", "/cases/SECRET-1", "/messages/" + hiddenConversation} {
		admin.get(t, path).want(t, 200)
	}
}

// The pages across projects are built from the caller's projects only: rows,
// counts and filters.
func TestWebAPIBoardsHideOtherProjects(t *testing.T) {
	srv := twoProjectAuthServer(t)
	now := time.Now().UTC().Format(time.RFC3339)
	for project, id := range map[string]string{"public": "w_public", "secret": "w_secret"} {
		if err := srv.sessions.Set(id, sessionstore.Entry{
			Project: project, Mode: "case", Phase: sessionstore.PhaseIntake, OwnerID: "member-1", Goal: "task in " + project,
			CustomerTitle: "case in " + project, UpdatedAt: now, Label: sessionstore.LabelInProgress,
			OpenQuestions: []sessionstore.OpenQuestion{{ID: "q", Text: "question in " + project}},
		}); err != nil {
			t.Fatal(err)
		}
		cancel, err := srv.bot.InjectActiveRunForTest(id, project)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(cancel)
	}
	member := webAPIAs(t, srv, "member-1", config.WebRoleMember)
	admin := webAPIAs(t, srv, "admin-1", config.WebRoleAdmin)
	for _, tc := range []struct {
		path, rows string
		member     int
		admin      int // -1: the page is about the caller, not the projects
	}{
		{"/projects", "projects", 1, 2},
		{"/projects", "runs", 1, 2},
		{"/sessions", "sessions", 2, 4},
		{"/history", "sessions", 2, 4},
		{"/ship?state=all", "rows", 1, 2},
		{"/cases", "cases", 1, 2},
		{"/today", "sessions", 1, -1},
		{"/today", "waiting", 1, -1},
	} {
		got := member.get(t, tc.path).want(t, 200)
		if strings.Contains(got.raw, "secret") {
			t.Errorf("%s shows the hidden project: %s", tc.path, got.raw)
		}
		if n := len(got.rows(tc.rows)); n != tc.member {
			t.Errorf("%s: member has %d %s, want %d: %s", tc.path, n, tc.rows, tc.member, got.raw)
		}
		if tc.admin < 0 {
			continue
		}
		if n := len(admin.get(t, tc.path).want(t, 200).rows(tc.rows)); n != tc.admin {
			t.Errorf("%s: admin has %d %s, want %d", tc.path, n, tc.rows, tc.admin)
		}
	}
	for path, key := range map[string]string{"/cases": "intake", "/ship?state=all": "total", "/sessions": "unfilteredTotal", "/today": "waitingMatched"} {
		want := float64(1)
		if key == "unfilteredTotal" {
			want = 2
		}
		if got := member.get(t, path); got.body[key] != want {
			t.Errorf("%s %s=%v want %v", path, key, got.body[key], want)
		}
	}
	for _, path := range []string{"/ship?project=secret", "/sessions?project=secret", "/cases?project=secret", "/today?project=secret", "/weekly?project=secret"} {
		if got := member.get(t, path); got.code == 200 && strings.Contains(got.raw, "in secret") {
			t.Errorf("%s: %s", path, got.raw)
		}
	}
}

// Today's ready list is every ready pull request of the caller's projects, whoever
// started it, and none of any other project.
func TestWebAPITodayReadyIsForTheWholeProject(t *testing.T) {
	srv := twoProjectAuthServer(t)
	now := time.Now().UTC()
	for project, n := range map[string]int{"public": 71, "secret": 72} {
		if err := srv.sessions.Set("w_ready_"+project, sessionstore.Entry{
			Project: project, OwnerID: "someone-else", UpdatedAt: now.Format(time.RFC3339),
			PRs: []sessionstore.TrackedPR{{
				Number: n, State: "OPEN", Title: "ready in " + project, Owner: "acme", Repo: "app",
				URL:    fmt.Sprintf("https://github.com/acme/app/pull/%d", n),
				Checks: "✓ 1", HeadSHA: "head", BaseSHA: "base", CreatedAt: now,
			}},
		}); err != nil {
			t.Fatal(err)
		}
		if !srv.bot.RememberMergeStatus("acme", "app", n, ghpr.MergeStatus{HeadSHA: "head", BaseTip: "base", MergeStateStatus: "CLEAN"}, "head", "base") {
			t.Fatal("remember")
		}
	}
	member := webAPIAs(t, srv, "member-1", config.WebRoleMember)
	got := member.get(t, "/today").want(t, 200)
	if rows := got.rows("ready"); len(rows) != 1 || got.body["readyMatched"] != float64(1) || strings.Contains(got.raw, "secret") {
		t.Fatalf("member: %s", got.raw)
	}
	admin := webAPIAs(t, srv, "admin-1", config.WebRoleAdmin)
	if rows := admin.get(t, "/today").want(t, 200).rows("ready"); len(rows) != 2 {
		t.Fatalf("admin has %d ready", len(rows))
	}
	if rows := admin.get(t, "/today?project=secret").want(t, 200).rows("ready"); len(rows) != 1 {
		t.Fatalf("one project has %d ready", len(rows))
	}
}

// Access to the project is not enough for a private session.
func TestWebAPIPrivateSessionIsForItsOwner(t *testing.T) {
	f := newAuthFixture(t, nil)
	seedPrivateUnit(t, f.srv, "w_private")
	if err := f.srv.sessions.Set("w_shared", sessionstore.Entry{Project: "proj", OwnerID: "member-1", Goal: "shared"}); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		actor string
		role  config.WebRole
		open  bool
	}{
		{"member-1", config.WebRoleMember, true},
		{"allow-user", config.WebRoleMember, false},
		{"admin-1", config.WebRoleAdmin, false},
	} {
		t.Run(tc.actor, func(t *testing.T) {
			c := webAPIAs(t, f.srv, tc.actor, tc.role)
			for _, path := range []string{"/sessions/w_private", "/sessions/w_private/status", "/sessions/w_private/live", "/history/w_private", "/sessions/w_private/diff", "/sessions/w_private/turns/1/files/a.png", "/sessions/w_private/artifacts/a.png"} {
				got := c.get(t, path)
				if !tc.open && (got.code != 404 || strings.Contains(got.raw, privateText)) {
					t.Errorf("%s: %d %s", path, got.code, got.raw)
				}
			}
			if tc.open {
				if got := c.get(t, "/sessions/w_private").want(t, 200); !strings.Contains(got.raw, privateText) {
					t.Errorf("the owner cannot read it: %s", got.raw)
				}
			}
			for _, path := range []string{"/sessions", "/history", "/today", "/search?q=retry", "/projects/proj/ship", "/weekly"} {
				if got := c.get(t, path).want(t, 200); strings.Contains(got.raw, "w_private") {
					t.Errorf("%s lists it: %s", path, got.raw)
				}
			}
			// Its cost counts for everyone; its words do not.
			spend := c.get(t, "/projects/proj/spend").want(t, 200)
			if strings.Contains(spend.raw, privateText) != tc.open || !strings.Contains(spend.raw, "w_private") {
				t.Errorf("spend=%s", spend.raw)
			}
			c.get(t, "/sessions/w_shared").want(t, 200)
		})
	}
}

// Without web auth everyone is the same unnamed viewer.
func TestWebAPIOpenServer(t *testing.T) {
	srv, _, _ := testServer(t)
	for id, e := range map[string]sessionstore.Entry{
		"w_anon":  {Project: "proj", SessionKind: sessionstore.SessionKindPRAsk, AskPRKey: "acme/app#9"},
		"w_owned": {Project: "proj", OwnerID: "u0", Label: sessionstore.LabelInProgress, UpdatedAt: time.Now().UTC().Format(time.RFC3339)},
	} {
		if err := srv.sessions.Set(id, e); err != nil {
			t.Fatal(err)
		}
	}
	if err := srv.history.Append("w_anon", history.Turn{Prompt: "p", Response: "r", Status: "done", Project: "proj"}); err != nil {
		t.Fatal(err)
	}
	c := webAPIOpen(srv)
	c.get(t, "/sessions/w_anon").want(t, 200)
	// Nobody to have a queue for.
	if got := c.get(t, "/today").want(t, 200); len(got.rows("sessions")) != 0 || len(got.rows("waiting")) != 0 {
		t.Fatalf("today=%s", got.raw)
	}
}

func TestWebAPIDeniedReadIsAudited(t *testing.T) {
	srv := twoProjectAuthServer(t)
	c := webAPIAs(t, srv, "member-1", config.WebRoleMember)
	c.get(t, "/config").want(t, 403)
	if row := wantAuditRow(t, c, audit.ActionAccessDeny, false); row.Error == "" {
		t.Fatalf("audit=%+v", row)
	}
}
