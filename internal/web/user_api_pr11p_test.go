package web

import (
	"net/http"
	"strings"
	"testing"

	"github.com/acoshift/grokwork/internal/bot"
	"github.com/acoshift/grokwork/internal/config"
	"github.com/acoshift/grokwork/internal/reviewstore"
)

func TestUserAPIPendingReviewJSONIncludesRequesterName(t *testing.T) {
	out := userMCPPendingReviewJSON(reviewstore.Request{
		ID: "q1", ReviewerID: "member-1", ReviewerName: "Kim",
		RequesterID: "admin-1", RequesterName: "Admin User", Note: "please look",
	})
	if out["requesterName"] != "Admin User" || out["requesterId"] != "admin-1" {
		t.Fatalf("from=%v", out)
	}
	if out["note"] != "please look" || out["reviewerName"] != "Kim" {
		t.Fatalf("request=%v", out)
	}
}

func TestUserAPIIssueTasklistCountsMatchCheckedItems(t *testing.T) {
	done, total := userMCPTasklistCounts(bot.ParseTasklist("- [x] one\n- [ ] two\n- [x] three"))
	if done != 2 || total != 3 {
		t.Fatalf("counts=%d/%d", done, total)
	}
}

func TestUserAPIMergeJobJSONIncludesFixThreadID(t *testing.T) {
	out := (&Server{}).userMCPMergeJobJSON(bot.MergeJob{Status: "running", Phase: "fixing", FixThreadID: "w_fix"})
	if out["fixThreadId"] != "w_fix" {
		t.Fatalf("mergeJob=%v", out)
	}
}

func TestUserAPIPRReviewCancelRequiresRequestID(t *testing.T) {
	f := newAuthFixture(t, func(cfg *config.Config) {
		setProjectRepos(cfg, "proj", config.GitHubRepoRef{Owner: "acme", Repo: "app"})
		cfg.WebAuth.Features.PRReviews = true
	})
	enableUserAPI(t, f.cfg)
	if f.srv.bot.Reviews() == nil {
		t.Fatal("review store missing")
	}
	req, err := f.srv.bot.Reviews().RequestReview(reviewstore.Request{
		Owner: "acme", Repo: "app", Number: 9, Project: "proj",
		RequesterID: "admin-1", RequesterName: "Admin User", ReviewerID: "member-1",
		Note: "please look",
	})
	if err != nil {
		t.Fatal(err)
	}
	member := mintMemberLoginToken(t, f.srv)
	empty := userAPIReq(t, f.srv, http.MethodPost, "/api/user/v1/prs/acme/app/9/review-requests/cancel", member, "", `{}`)
	if empty.Code == http.StatusOK || !strings.Contains(empty.Body.String(), "requestId is required") {
		t.Fatalf("empty cancel status=%d body=%s", empty.Code, empty.Body.String())
	}
	ok := userAPIReq(t, f.srv, http.MethodPost, "/api/user/v1/prs/acme/app/9/review-requests/cancel", member, "", `{"requestId":"`+req.ID+`"}`)
	if ok.Code != http.StatusOK {
		t.Fatalf("cancel status=%d body=%s", ok.Code, ok.Body.String())
	}
}
