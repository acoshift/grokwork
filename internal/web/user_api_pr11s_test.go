package web

import (
	"net/http"
	"testing"

	"github.com/acoshift/grokwork/internal/config"
	"github.com/acoshift/grokwork/internal/ghpr"
	"github.com/acoshift/grokwork/internal/reviewstore"
	"github.com/acoshift/grokwork/internal/sessionstore"
)

func TestUserAPICaseCloseStoresResolution(t *testing.T) {
	f := newAuthFixture(t, func(cfg *config.Config) {
		cfg.WebAuth.Features.StartSessions = true
	})
	enableUserAPI(t, f.cfg)
	if err := f.srv.sessions.Set("w_case", sessionstore.Entry{
		Project: "proj", Mode: "case", CaseKey: "PROJ-1", Phase: "investigate",
		OwnerID: "member-1", Goal: "pay wall",
	}); err != nil {
		t.Fatal(err)
	}
	got := userAPIReq(t, f.srv, http.MethodPost, "/api/user/v1/sessions/w_case/case/close", mintMemberLoginToken(t, f.srv), "", `{"note":"shipped","resolution":"fixed"}`)
	if got.Code != http.StatusOK {
		t.Fatalf("close status=%d body=%s", got.Code, got.Body.String())
	}
	ent, ok := f.srv.sessions.Get("w_case")
	if !ok || ent.Resolution != "fixed" || !ent.IsCaseClosed() {
		t.Fatalf("closed=%+v ok=%v", ent, ok)
	}
}

func TestUserAPIPRTeamReviewAndRequestStoreHeadSHA(t *testing.T) {
	f := newAuthFixture(t, func(cfg *config.Config) {
		setProjectRepos(cfg, "proj", config.GitHubRepoRef{Owner: "acme", Repo: "app"})
		cfg.WebAuth.Features.PRReviews = true
	})
	enableUserAPI(t, f.cfg)
	if f.srv.bot.Reviews() == nil {
		t.Fatal("review store missing")
	}
	token := mintMemberLoginToken(t, f.srv)
	review := userAPIReq(t, f.srv, http.MethodPost, "/api/user/v1/prs/acme/app/9/reviews", token, "", `{"verdict":"approved","body":"ship it","headSha":"abcdef0"}`)
	if review.Code != http.StatusOK {
		t.Fatalf("review status=%d body=%s", review.Code, review.Body.String())
	}
	req := userAPIReq(t, f.srv, http.MethodPost, "/api/user/v1/prs/acme/app/9/review-requests", token, "", `{"reviewerId":"member-1","note":"please look","headSha":"abcdef0"}`)
	if req.Code != http.StatusOK {
		t.Fatalf("request status=%d body=%s", req.Code, req.Body.String())
	}
	bucket := f.srv.bot.Reviews().ListForPR("acme", "app", 9)
	if len(bucket.Reviews) != 1 || bucket.Reviews[0].HeadSHA != "abcdef0" {
		t.Fatalf("reviews=%+v", bucket.Reviews)
	}
	if len(bucket.Requests) != 1 || bucket.Requests[0].HeadSHA != "abcdef0" {
		t.Fatalf("requests=%+v", bucket.Requests)
	}
}

func TestUserMCPTeamReviewJSONIncludesReviewerID(t *testing.T) {
	out := userMCPTeamReviewJSON(reviewstore.Review{
		ID: "r1", Verdict: reviewstore.VerdictApproved, ReviewerID: "member-1", ReviewerName: "Ada",
	})
	if out["reviewerId"] != "member-1" || out["reviewerName"] != "Ada" {
		t.Fatalf("review=%v", out)
	}
}

func TestUserAPIMergePreflightRefusesNonOpenPR(t *testing.T) {
	pre := ghpr.CheckMergeEnqueuePreflight(ghpr.PRDetail{State: "MERGED"})
	if pre.Allow || pre.Reason == "" {
		t.Fatalf("merged preflight=%+v", pre)
	}
	open := ghpr.CheckMergeEnqueuePreflight(ghpr.PRDetail{State: "OPEN"})
	if !open.Allow {
		t.Fatalf("open preflight=%+v", open)
	}
}
