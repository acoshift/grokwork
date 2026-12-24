package web

import (
	"net/http"
	"testing"

	"github.com/acoshift/grokwork/internal/bot"
	"github.com/acoshift/grokwork/internal/config"
	"github.com/acoshift/grokwork/internal/deploy"
	"github.com/acoshift/grokwork/internal/sessionstore"
)

func TestUserAPIBoundSessionsJSONIncludesOwnerBusyAndQueue(t *testing.T) {
	f := newAuthFixture(t, nil)
	openIssue := sessionstore.Entry{
		Project: "proj", OwnerID: "member-1", OwnerName: "Member",
		Goal: "open issue", Label: sessionstore.LabelOpen,
	}
	openIssue.UpsertIssue(sessionstore.TrackedIssue{
		Owner: "acme", Repo: "app", Number: 4, Keyword: sessionstore.IssueKeywordFixes,
	})
	if err := f.srv.sessions.Set("w_issue_open", openIssue); err != nil {
		t.Fatal(err)
	}
	history := f.srv.userMCPBoundSessionsJSON(f.srv.bot.FindByIssue("proj", "acme", "app", 4, true))
	if len(history) != 1 {
		t.Fatalf("history=%v", history)
	}
	if history[0]["ownerId"] != "member-1" || history[0]["ownerName"] != "Member" {
		t.Fatalf("owner=%v", history[0])
	}
	if _, ok := history[0]["busy"]; !ok {
		t.Fatalf("busy missing: %v", history[0])
	}
	if _, ok := history[0]["queueLen"]; !ok {
		t.Fatalf("queueLen missing: %v", history[0])
	}

	rows := f.srv.userMCPBoundSessionsJSON([]bot.IssueSessionHit{{
		ThreadID: "w_busy", Goal: "fix api", Label: "open",
		OwnerID: "member-1", OwnerName: "Member",
		Busy: true, QueueLen: 2, SessionKind: sessionstore.SessionKindPRReview,
	}})
	if len(rows) != 1 {
		t.Fatalf("rows=%v", rows)
	}
	if rows[0]["busy"] != true || rows[0]["queueLen"] != 2 {
		t.Fatalf("busy/queue=%v", rows[0])
	}
	if rows[0]["sessionKind"] != sessionstore.SessionKindPRReview {
		t.Fatalf("sessionKind=%v", rows[0]["sessionKind"])
	}
	if rows[0]["ownerName"] != "Member" {
		t.Fatalf("ownerName=%v", rows[0]["ownerName"])
	}
}

func TestUserAPIDeploysBoardIncludesScanLimit(t *testing.T) {
	f := newAuthFixture(t, func(cfg *config.Config) {
		cfg.WebAuth.Features.Deploy = true
	})
	enableUserAPI(t, f.cfg)
	got := userAPIReq(t, f.srv, http.MethodGet, "/api/user/v1/deploys", mintMemberLoginToken(t, f.srv), "", "")
	if got.Code != http.StatusOK {
		t.Fatalf("board status=%d body=%s", got.Code, got.Body.String())
	}
	out := userAPIDecodeMap(t, got.Body)
	if out["scanLimit"] != float64(deploy.DefaultLaneScanLimit) {
		t.Fatalf("scanLimit=%v", out["scanLimit"])
	}

	f.srv.deployScanLimit = 1
	clipped := userAPIReq(t, f.srv, http.MethodGet, "/api/user/v1/deploys", mintMemberLoginToken(t, f.srv), "", "")
	cout := userAPIDecodeMap(t, clipped.Body)
	if cout["scanLimit"] != float64(1) {
		t.Fatalf("clipped scanLimit=%v", cout["scanLimit"])
	}
}
