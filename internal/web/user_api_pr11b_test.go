package web

import (
	"strings"
	"testing"
	"time"

	"github.com/acoshift/grokwork/internal/config"
	"github.com/acoshift/grokwork/internal/errsrc"
	"github.com/acoshift/grokwork/internal/ghpr"
	"github.com/acoshift/grokwork/internal/sessionstore"
)

func TestUserAPIErrorRecentJSONAndResolveStatus(t *testing.T) {
	when := time.Date(2026, 12, 24, 1, 2, 3, 0, time.UTC)
	rows := userMCPErrorRecentJSON([]errsrc.Event{{
		Timestamp: when, Message: "boom", Culprit: "pod-a", Extra: "asia",
	}})
	if len(rows) != 1 || rows[0]["culprit"] != "pod-a" || rows[0]["extra"] != "asia" {
		t.Fatalf("recent=%v", rows)
	}
	if rows[0]["timestamp"] != "2026-12-24T01:02:03Z" {
		t.Fatalf("timestamp=%v", rows[0]["timestamp"])
	}
	empty := userMCPErrorRecentJSON(nil)
	if empty == nil || len(empty) != 0 {
		t.Fatalf("empty recent=%v", empty)
	}

	f := newAuthFixture(t, func(cfg *config.Config) {
		cfg.WebAuth.Features.StartSessions = true
	})
	enableUserAPI(t, f.cfg)
	if err := f.cfg.SetProjectErrorsDeploys("proj", true, "app", "asia", "api", "", false); err != nil {
		t.Fatal(err)
	}
	member := mintMemberLoginToken(t, f.srv)
	bad := userAPIReq(t, f.srv, "POST", "/api/user/v1/projects/proj/errors/deploys/err-1/resolve", member, "", `{"location":"asia","name":"api","status":"nope"}`)
	if !strings.Contains(bad.Body.String(), "status must be resolved or open") {
		t.Fatalf("invalid status=%s", bad.Body.String())
	}
	reopen := userAPIReq(t, f.srv, "POST", "/api/user/v1/projects/proj/errors/deploys/err-1/resolve", member, "", `{"location":"asia","name":"api","status":"open"}`)
	if strings.Contains(reopen.Body.String(), "status must be resolved or open") {
		t.Fatalf("status=open was rejected: %s", reopen.Body.String())
	}
}

func TestUserAPIFixHitsOmitTerminalAndPRReview(t *testing.T) {
	f := newAuthFixture(t, nil)

	openIssue := sessionstore.Entry{Project: "proj", OwnerID: "member-1", Goal: "open issue", Label: sessionstore.LabelOpen}
	openIssue.UpsertIssue(sessionstore.TrackedIssue{
		Owner: "acme", Repo: "app", Number: 4, Keyword: sessionstore.IssueKeywordFixes,
	})
	if err := f.srv.sessions.Set("w_issue_open", openIssue); err != nil {
		t.Fatal(err)
	}
	doneIssue := sessionstore.Entry{Project: "proj", OwnerID: "member-1", Goal: "done issue", Label: sessionstore.LabelDone}
	doneIssue.UpsertIssue(sessionstore.TrackedIssue{
		Owner: "acme", Repo: "app", Number: 4, Keyword: sessionstore.IssueKeywordFixes,
	})
	if err := f.srv.sessions.Set("w_issue_done", doneIssue); err != nil {
		t.Fatal(err)
	}
	history := f.srv.userMCPBoundSessionsJSON(f.srv.bot.FindByIssue("proj", "acme", "app", 4, true))
	fixHits := f.srv.userMCPBoundSessionsJSON(f.srv.bot.FindByIssue("proj", "acme", "app", 4, false))
	if len(history) != 2 {
		t.Fatalf("issue history=%v", history)
	}
	if len(fixHits) != 1 || fixHits[0]["sessionId"] != "w_issue_open" {
		t.Fatalf("issue fixHits=%v", fixHits)
	}

	openLinear := sessionstore.Entry{Project: "proj", OwnerID: "member-1", Goal: "open linear", Label: sessionstore.LabelOpen}
	openLinear.UpsertIssue(sessionstore.TrackedIssue{
		Provider: sessionstore.ProviderLinear, Identifier: "ENG-9", Keyword: sessionstore.IssueKeywordFixes,
	})
	if err := f.srv.sessions.Set("w_linear_open", openLinear); err != nil {
		t.Fatal(err)
	}
	doneLinear := sessionstore.Entry{Project: "proj", OwnerID: "member-1", Goal: "done linear", Label: sessionstore.LabelAbandoned}
	doneLinear.UpsertIssue(sessionstore.TrackedIssue{
		Provider: sessionstore.ProviderLinear, Identifier: "ENG-9", Keyword: sessionstore.IssueKeywordFixes,
	})
	if err := f.srv.sessions.Set("w_linear_done", doneLinear); err != nil {
		t.Fatal(err)
	}
	if got := f.srv.botFindLinear("proj", "ENG-9", true); len(got) != 2 {
		t.Fatalf("linear history=%v", got)
	}
	linearFix := f.srv.userMCPBoundSessionsJSON(f.srv.botFindLinear("proj", "ENG-9", false))
	if len(linearFix) != 1 || linearFix[0]["sessionId"] != "w_linear_open" {
		t.Fatalf("linear fixHits=%v", linearFix)
	}

	openClick := sessionstore.Entry{Project: "proj", OwnerID: "member-1", Goal: "open click", Label: sessionstore.LabelOpen}
	openClick.UpsertIssue(sessionstore.TrackedIssue{
		Provider: sessionstore.ProviderClickUp, CustomID: "DEV-3", Keyword: sessionstore.IssueKeywordFixes,
	})
	if err := f.srv.sessions.Set("w_click_open", openClick); err != nil {
		t.Fatal(err)
	}
	doneClick := sessionstore.Entry{Project: "proj", OwnerID: "member-1", Goal: "done click", Label: sessionstore.LabelDone}
	doneClick.UpsertIssue(sessionstore.TrackedIssue{
		Provider: sessionstore.ProviderClickUp, CustomID: "DEV-3", Keyword: sessionstore.IssueKeywordFixes,
	})
	if err := f.srv.sessions.Set("w_click_done", doneClick); err != nil {
		t.Fatal(err)
	}
	clickFix := f.srv.userMCPBoundSessionsJSON(f.srv.bot.FindByClickUpIssue("proj", "", "DEV-3", "DEV-3", false))
	if len(clickFix) != 1 || clickFix[0]["sessionId"] != "w_click_open" {
		t.Fatalf("clickup fixHits=%v", clickFix)
	}

	work := sessionstore.Entry{Project: "proj", OwnerID: "member-1", Goal: "address work", Label: sessionstore.LabelOpen}
	work.UpsertPR(sessionstore.TrackedPR{Owner: "acme", Repo: "app", Number: 9, State: "OPEN"})
	if err := f.srv.sessions.Set("w_pr_work", work); err != nil {
		t.Fatal(err)
	}
	review := sessionstore.Entry{
		Project: "proj", OwnerID: "member-1", Goal: "pr review", Label: sessionstore.LabelOpen,
		SessionKind: sessionstore.SessionKindPRReview,
	}
	review.UpsertPR(sessionstore.TrackedPR{Owner: "acme", Repo: "app", Number: 9, State: "OPEN"})
	if err := f.srv.sessions.Set("w_pr_review", review); err != nil {
		t.Fatal(err)
	}
	donePR := sessionstore.Entry{Project: "proj", OwnerID: "member-1", Goal: "done pr", Label: sessionstore.LabelDone}
	donePR.UpsertPR(sessionstore.TrackedPR{Owner: "acme", Repo: "app", Number: 9, State: "OPEN"})
	if err := f.srv.sessions.Set("w_pr_done", donePR); err != nil {
		t.Fatal(err)
	}
	prHistory := f.srv.bot.FindPRSessions("proj", "acme", "app", 9)
	if len(prHistory) != 3 {
		t.Fatalf("pr history=%v", prHistory)
	}
	prFix := f.srv.userMCPBoundSessionsJSON(f.srv.bot.FindByPR("proj", "acme", "app", 9, false))
	if len(prFix) != 1 || prFix[0]["sessionId"] != "w_pr_work" {
		t.Fatalf("pr fixHits=%v", prFix)
	}
}

func TestUserAPIActionsWorkflowBranchesAndLock(t *testing.T) {
	if got := userMCPActionsWorkflowBranches(true, []string{"main"}, []string{"main", "dev"}); len(got) != 1 || got[0] != "main" {
		t.Fatalf("locked branches=%v", got)
	}
	if got := userMCPActionsWorkflowBranches(false, []string{"main"}, []string{"main", "dev"}); len(got) != 2 {
		t.Fatalf("unlocked branches=%v", got)
	}
	if got := userMCPActionsWorkflowBranches(true, nil, []string{"main"}); got == nil || len(got) != 0 {
		t.Fatalf("locked empty=%v", got)
	}

	f := newAuthFixture(t, nil)
	if err := f.cfg.SetProjectActionsRule("proj", config.ActionsDispatchRule{
		Repo: "acme/app", Workflow: "ci.yml", Branches: []string{"main", "release"},
	}); err != nil {
		t.Fatal(err)
	}
	branches, locked := f.cfg.ActionsDispatchBranches("proj", "acme", "app", ".github/workflows/ci.yml")
	if !locked || len(branches) != 2 || branches[0] != "main" {
		t.Fatalf("lock=%v branches=%v", locked, branches)
	}
	if _, locked := f.cfg.ActionsDispatchBranches("proj", "acme", "app", "other.yml"); locked {
		t.Fatal("unruled workflow must stay unlocked")
	}
	id := userMCPActionsWorkflowID([]ghpr.WorkflowInfo{{ID: 7, Name: "CI", Path: ".github/workflows/ci.yml"}}, "ci.yml")
	if id != 7 {
		t.Fatalf("workflow id=%d", id)
	}
}
