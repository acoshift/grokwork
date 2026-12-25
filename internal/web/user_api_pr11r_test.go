package web

import (
	"net/http"
	"strings"
	"testing"

	"github.com/acoshift/grokwork/internal/config"
	"github.com/acoshift/grokwork/internal/reviewstore"
	"github.com/acoshift/grokwork/internal/sessionstore"
)

func TestUserAPISessionClaimAndResetRefuseTerminalLabel(t *testing.T) {
	f := newAuthFixture(t, func(cfg *config.Config) {
		cfg.WebAuth.Features.StartSessions = true
	})
	enableUserAPI(t, f.cfg)
	if err := f.srv.sessions.Set("w_done", sessionstore.Entry{
		Project: "proj", OwnerID: "member-1", OwnerName: "Member", Goal: "shipped",
		Label: sessionstore.LabelDone,
	}); err != nil {
		t.Fatal(err)
	}
	token := mintMemberLoginToken(t, f.srv)
	claim := userAPIReq(t, f.srv, http.MethodPost, "/api/user/v1/sessions/w_done/claim", token, "", "")
	if claim.Code == http.StatusOK || !strings.Contains(claim.Body.String(), "cannot claim a done or abandoned session") {
		t.Fatalf("claim status=%d body=%s", claim.Code, claim.Body.String())
	}
	reset := userAPIReq(t, f.srv, http.MethodPost, "/api/user/v1/sessions/w_done/reset", token, "", "")
	if reset.Code == http.StatusOK || !strings.Contains(reset.Body.String(), "already done or abandoned") {
		t.Fatalf("reset status=%d body=%s", reset.Code, reset.Body.String())
	}
	if _, ok := f.srv.sessions.Get("w_done"); !ok {
		t.Fatal("terminal reset must not delete the session")
	}
}

func TestUserAPIPRReviewRequestStoresNote(t *testing.T) {
	f := newAuthFixture(t, func(cfg *config.Config) {
		setProjectRepos(cfg, "proj", config.GitHubRepoRef{Owner: "acme", Repo: "app"})
		cfg.WebAuth.Features.PRReviews = true
	})
	enableUserAPI(t, f.cfg)
	if f.srv.bot.Reviews() == nil {
		t.Fatal("review store missing")
	}
	got := userAPIReq(t, f.srv, http.MethodPost, "/api/user/v1/prs/acme/app/9/review-requests", mintMemberLoginToken(t, f.srv), "", `{"reviewerId":"member-1","note":"please look"}`)
	if got.Code != http.StatusOK {
		t.Fatalf("request status=%d body=%s", got.Code, got.Body.String())
	}
	bucket := f.srv.bot.Reviews().ListForPR("acme", "app", 9)
	if len(bucket.Requests) != 1 || bucket.Requests[0].Note != "please look" {
		t.Fatalf("requests=%+v", bucket.Requests)
	}
}

func TestUserAPIPRTeamReviewAcceptsCommentedAndMirror(t *testing.T) {
	f := newAuthFixture(t, func(cfg *config.Config) {
		setProjectRepos(cfg, "proj", config.GitHubRepoRef{Owner: "acme", Repo: "app"})
		cfg.WebAuth.Features.PRReviews = true
		cfg.WebAuth.Features.GitHubWrites = true
	})
	enableUserAPI(t, f.cfg)
	if f.srv.bot.Reviews() == nil {
		t.Fatal("review store missing")
	}
	got := userAPIReq(t, f.srv, http.MethodPost, "/api/user/v1/prs/acme/app/9/reviews", mintMemberLoginToken(t, f.srv), "", `{"verdict":"commented","body":"looks fine","mirror":true}`)
	if got.Code != http.StatusOK {
		t.Fatalf("review status=%d body=%s", got.Code, got.Body.String())
	}
	out := userAPIDecodeMap(t, got.Body)
	if out["verdict"] != string(reviewstore.VerdictCommented) {
		t.Fatalf("verdict=%v", out["verdict"])
	}
	bucket := f.srv.bot.Reviews().ListForPR("acme", "app", 9)
	if len(bucket.Reviews) != 1 || bucket.Reviews[0].Verdict != reviewstore.VerdictCommented {
		t.Fatalf("stored=%+v", bucket)
	}
}

func TestUserAPICaseGetIncludesReporterIDAndRelatedFields(t *testing.T) {
	f := newAuthFixture(t, nil)
	enableUserAPI(t, f.cfg)
	if err := f.srv.sessions.Set("w_case", sessionstore.Entry{
		Project: "proj", Mode: "case", CaseKey: "PROJ-1", Phase: "intake",
		OwnerID: "member-1", ReporterID: "member-1", Goal: "pay wall",
		CustomerTitle: "Pay wall",
	}); err != nil {
		t.Fatal(err)
	}
	if err := f.srv.sessions.Set("w_other", sessionstore.Entry{
		Project: "proj", Mode: "case", CaseKey: "PROJ-2", Phase: "investigate",
		OwnerID: "member-1", Goal: "retry loop", CustomerTitle: "Retry loop",
		RelatedCases: []string{"PROJ-1"},
	}); err != nil {
		t.Fatal(err)
	}
	got := userAPIReq(t, f.srv, http.MethodGet, "/api/user/v1/cases/PROJ-1", mintMemberLoginToken(t, f.srv), "", "")
	if got.Code != http.StatusOK {
		t.Fatalf("case status=%d body=%s", got.Code, got.Body.String())
	}
	out := userAPIDecodeMap(t, got.Body)
	if out["reporterId"] != "member-1" {
		t.Fatalf("reporterId=%v", out["reporterId"])
	}
	related, _ := out["related"].([]any)
	if len(related) != 1 {
		t.Fatalf("related=%v", out["related"])
	}
	row, _ := related[0].(map[string]any)
	if row["caseKey"] != "PROJ-2" || row["inbound"] != true || row["phase"] != "investigate" || row["title"] != "Retry loop" {
		t.Fatalf("related row=%v", row)
	}
}
