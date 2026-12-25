package web

import (
	"net/http"
	"strings"
	"sync"
	"testing"

	"github.com/acoshift/grokwork/internal/config"
	"github.com/acoshift/grokwork/internal/reviewstore"
)

func TestUserAPIPRTeamReviewRefusesRequestChangesHyphen(t *testing.T) {
	f := newAuthFixture(t, func(cfg *config.Config) {
		setProjectRepos(cfg, "proj", config.GitHubRepoRef{Owner: "acme", Repo: "app"})
		cfg.WebAuth.Features.PRReviews = true
	})
	enableUserAPI(t, f.cfg)
	if f.srv.bot.Reviews() == nil {
		t.Fatal("review store missing")
	}
	token := mintMemberLoginToken(t, f.srv)
	bad := userAPIReq(t, f.srv, http.MethodPost, "/api/user/v1/prs/acme/app/9/reviews", token, "", `{"verdict":"request-changes","body":"needs work"}`)
	if bad.Code == http.StatusOK || !strings.Contains(bad.Body.String(), "invalid verdict") {
		t.Fatalf("hyphen verdict status=%d body=%s", bad.Code, bad.Body.String())
	}
	ok := userAPIReq(t, f.srv, http.MethodPost, "/api/user/v1/prs/acme/app/9/reviews", token, "", `{"verdict":"changes_requested","body":"needs work"}`)
	if ok.Code != http.StatusOK {
		t.Fatalf("changes_requested status=%d body=%s", ok.Code, ok.Body.String())
	}
	bucket := f.srv.bot.Reviews().ListForPR("acme", "app", 9)
	if len(bucket.Reviews) != 1 || bucket.Reviews[0].Verdict != reviewstore.VerdictChangesRequested {
		t.Fatalf("stored=%+v", bucket.Reviews)
	}
}

func TestReviewstoreNormalizeVerdictRejectsRequestChangesHyphen(t *testing.T) {
	if got := reviewstore.NormalizeVerdict("request-changes"); got != "" {
		t.Fatalf("request-changes normalized to %q", got)
	}
	if got := reviewstore.NormalizeVerdict("changes_requested"); got != reviewstore.VerdictChangesRequested {
		t.Fatalf("changes_requested normalized to %q", got)
	}
}

func TestUserAPIUpdateBranchRefusesMovedExpectedHead(t *testing.T) {
	f := newAuthFixture(t, func(cfg *config.Config) {
		setProjectRepos(cfg, "proj", config.GitHubRepoRef{Owner: "acme", Repo: "app"})
		cfg.WebAuth.Features.GitHubWrites = true
	})
	enableUserAPI(t, f.cfg)
	var mu sync.Mutex
	var calls []string
	installBranchViewCalls(t, f.srv, "OPEN", "feat", &mu, &calls)
	token := mintMemberLoginToken(t, f.srv)
	moved := userAPIReq(t, f.srv, http.MethodPost, "/api/user/v1/prs/acme/app/9/update-branch", token, "", `{"method":"merge","expectedHead":"cccccccccccccccccccccccccccccccccccccccc"}`)
	if moved.Code == http.StatusOK || !strings.Contains(moved.Body.String(), "moved") {
		t.Fatalf("moved status=%d body=%s", moved.Code, moved.Body.String())
	}
	mu.Lock()
	for _, c := range calls {
		if strings.Contains(c, "graphql") {
			mu.Unlock()
			t.Fatalf("mutation ran after a moved head: %s", c)
		}
	}
	mu.Unlock()
	ok := userAPIReq(t, f.srv, http.MethodPost, "/api/user/v1/prs/acme/app/9/update-branch", token, "", `{"method":"rebase","expectedHead":"`+branchHead+`"}`)
	if ok.Code != http.StatusOK {
		t.Fatalf("matching head status=%d body=%s", ok.Code, ok.Body.String())
	}
	mu.Lock()
	defer mu.Unlock()
	var saw bool
	for _, c := range calls {
		if strings.Contains(c, "api graphql") && strings.Contains(c, "-f method=REBASE") && strings.Contains(c, "-f oid="+branchHead) {
			saw = true
		}
	}
	if !saw {
		t.Fatalf("calls=%v", calls)
	}
}

func TestUserAPIUpdateBranchFeatureOff(t *testing.T) {
	f := newAuthFixture(t, func(cfg *config.Config) {
		cfg.WebAuth.Features.GitHubWrites = false
	})
	enableUserAPI(t, f.cfg)
	got := userAPIReq(t, f.srv, http.MethodPost, "/api/user/v1/prs/acme/app/9/update-branch", mintMemberLoginToken(t, f.srv), "", `{"method":"merge","expectedHead":"`+branchHead+`"}`)
	if got.Code != http.StatusNotFound {
		t.Fatalf("githubWrites off status=%d body=%s", got.Code, got.Body.String())
	}
}
