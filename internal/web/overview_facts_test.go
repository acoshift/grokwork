package web

import (
	"net/http"
	"testing"
	"time"

	"github.com/acoshift/grokwork/internal/apns"
	"github.com/acoshift/grokwork/internal/config"
	"github.com/acoshift/grokwork/internal/ghpr"
	"github.com/acoshift/grokwork/internal/reviewstore"
	"github.com/acoshift/grokwork/internal/sessionstore"
)

func TestCountsStayInsideVisibleProjects(t *testing.T) {
	srv := twoProjectAuthServer(t)
	for id, project := range map[string]string{"case-a": "public", "case-b": "secret"} {
		if err := srv.sessions.Set(id, sessionstore.Entry{Project: project, Mode: "case", Phase: sessionstore.PhaseIntake, CustomerTitle: id}); err != nil {
			t.Fatal(err)
		}
	}
	for n, project := range []string{"public", "secret"} {
		if _, err := srv.reviewsStore().RequestReview(reviewstore.Request{
			Owner: "acme", Repo: project, Number: n + 1, Project: project, ReviewerID: "member-1", RequesterID: "admin-1",
		}); err != nil {
			t.Fatal(err)
		}
	}
	var got struct{ CasesOpen, ReviewsWaiting int }
	member := signIn(t, srv, "member-1", config.WebRoleMember)
	member.get("/counts").want(http.StatusOK).json(&got)
	if got.CasesOpen != 1 || got.ReviewsWaiting != 1 {
		t.Errorf("member: %+v", got)
	}
	signIn(t, srv, "admin-1", config.WebRoleAdmin).get("/counts").want(http.StatusOK).json(&got)
	if got.CasesOpen != 2 || got.ReviewsWaiting != 0 {
		t.Errorf("admin: %+v", got)
	}
	// The pull request's title, not only its number.
	title := func(e *sessionstore.Entry) { e.PRs[0].Title, e.OwnerName = "ledger rounding", "Mint" }
	if _, _, err := srv.sessions.Patch("th-public", title); err != nil {
		t.Fatal(err)
	}
	member.get("/today").want(http.StatusOK, `"prTitle":"ledger rounding"`, `"title":"ledger rounding"`, `"ownerName":"Mint"`).wantNot("acme/secret")
}

func TestOpenIssuesAreKnownOnlyFromAList(t *testing.T) {
	srv, _, _ := testServer(t)
	path, _ := srv.cfg.ProjectPath("proj")
	runGitWeb(t, path, "init")
	runGitWeb(t, path, "remote", "add", "origin", "https://github.com/acme/app.git")
	if _, ok := srv.overviewCounts("proj")["openIssues"]; ok {
		t.Error("a count before anyone listed the issues")
	}
	ref := config.GitHubRepoRef{Owner: "acme", Repo: "app"}
	srv.noteOpenIssues("proj", ref, make([]ghpr.IssueInfo, 3))
	out := srv.overviewCounts("proj")
	if out["openIssues"] != 3 || out["openIssuesAtLeast"] != nil {
		t.Errorf("after a list: %v", out)
	}
	srv.noteOpenIssues("proj", ref, make([]ghpr.IssueInfo, issueListLimit))
	if out := srv.overviewCounts("proj"); out["openIssuesAtLeast"] != true {
		t.Errorf("a full list: %v", out)
	}
	srv.openIssues[issueListKey("proj", ref, "open")] = openIssueCount{n: 3, at: time.Now().Add(-2 * openIssuesTTL)}
	if _, ok := srv.overviewCounts("proj")["openIssues"]; ok {
		t.Error("an old count")
	}
	srv.noteOpenIssues("proj", ref, nil)
	srv.invalidateIssueListCache("proj", "acme", "app")
	if _, ok := srv.overviewCounts("proj")["openIssues"]; ok {
		t.Error("a count from before a change")
	}
}

func TestPRCheckRunsLeaveOutUnknownTimes(t *testing.T) {
	start := time.Date(2026, 7, 2, 15, 4, 0, 0, time.UTC)
	rows := userMCPCheckRunsJSON([]ghpr.Check{{Name: "ci", State: "IN_PROGRESS", Bucket: "pending", Link: "https://x", StartedAt: start}})
	if len(rows) != 1 || rows[0]["startedAt"] != "2026-07-02T15:04:00Z" || rows[0]["finishedAt"] != nil || rows[0]["result"] != "pending" {
		t.Errorf("rows = %v", rows)
	}
}

// Notices that were stored before the words changed are still read.
func TestReviewSubjectNamesThePullRequest(t *testing.T) {
	for _, subject := range []string{"Ready to merge: acme/app#12", "Ready to merge · acme/app#12", "Deep review: 2 findings (1 high), acme/app#12"} {
		var a apns.Alert
		if parseReviewSubject(&a, subject); a.Owner != "acme" || a.Repo != "app" || a.Number != 12 {
			t.Errorf("%q: %+v", subject, a)
		}
	}
}
