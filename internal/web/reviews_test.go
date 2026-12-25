package web

import (
	"context"
	"strings"
	"testing"

	"github.com/acoshift/grokwork/internal/config"
	"github.com/acoshift/grokwork/internal/reviewstore"
)

func reviewEnabledServer(t *testing.T) (*Server, *config.Config) {
	t.Helper()
	srv, cfg, _ := authOnServer(t)
	cfg.WebAuth.Features.PRReviews = true
	cfg.WebAuth.Features.GitHubWrites = true
	if err := cfg.SetProjectGitHubRepos("proj", []config.GitHubRepoRef{{Owner: "acme", Repo: "app"}}); err != nil {
		t.Fatal(err)
	}
	// Ensure bot has a review store (bot.New may have created one under temp dataDir).
	if srv.bot.Reviews() == nil {
		rev, err := reviewstore.New(t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		srv.bot.SetReviews(rev)
	}
	srv.ghRunner = func(ctx context.Context, dir, name string, args ...string) ([]byte, error) {
		joined := name + " " + strings.Join(args, " ")
		switch {
		case strings.Contains(joined, "pr comment"):
			return []byte("https://github.com/acme/app/pull/9#issuecomment-1\n"), nil
		case strings.Contains(joined, "pr view"):
			return []byte(`{
				"number":9,"url":"https://github.com/acme/app/pull/9","title":"T","state":"OPEN",
				"isDraft":false,"reviewDecision":"REVIEW_REQUIRED","headRefOid":"abc1234","headRefName":"f",
				"baseRefName":"main","body":"b","mergeable":"MERGEABLE","author":{"login":"z"},
				"additions":1,"deletions":0,"changedFiles":1,"comments":[]
			}`), nil
		case strings.Contains(joined, "pr checks"):
			return []byte(`[{"name":"ci","state":"SUCCESS","bucket":"pass"}]`), nil
		default:
			return []byte("{}"), nil
		}
	}
	return srv, cfg
}

func TestReviewerOptionsBuilderClassOnly(t *testing.T) {
	srv, cfg := reviewEnabledServer(t)
	if err := cfg.SetProjectSafeTeam("proj", true, "investigator", ""); err != nil {
		t.Fatal(err)
	}
	// allow-user stays unmapped → investigator default under safe team.
	// member-1 explicitly builder; viewer-1 investigator.
	if err := cfg.SetProjectCapabilityByUser("proj", "member-1", "builder"); err != nil {
		t.Fatal(err)
	}
	if err := cfg.SetProjectCapabilityByUser("proj", "viewer-1", "investigator"); err != nil {
		t.Fatal(err)
	}
	if err := cfg.SetProjectCapabilityByUser("proj", "approver-1", "approver"); err != nil {
		t.Fatal(err)
	}
	if err := cfg.AddProjectAllowedUser("proj", "approver-1"); err != nil {
		t.Fatal(err)
	}

	opts := srv.reviewerOptions("proj")
	got := map[string]bool{}
	for _, o := range opts {
		got[o.ID] = true
	}
	if !got["member-1"] {
		t.Fatalf("builder missing from options: %+v", opts)
	}
	if !got["approver-1"] {
		t.Fatalf("approver missing from options: %+v", opts)
	}
	if got["viewer-1"] {
		t.Fatal("investigator viewer-1 must not appear in reviewer options")
	}
	if got["allow-user"] {
		t.Fatal("unmapped safe-team user (investigator default) must not appear")
	}

	if !srv.canRequestReviewer("proj", "member-1") {
		t.Fatal("builder should be requestable")
	}
	if !srv.canRequestReviewer("proj", "approver-1") {
		t.Fatal("approver should be requestable")
	}
	if srv.canRequestReviewer("proj", "viewer-1") {
		t.Fatal("investigator must not be requestable")
	}
	if srv.canRequestReviewer("proj", "allow-user") {
		t.Fatal("unmapped investigator default must not be requestable")
	}
}

func TestReviewerOptionsIncludesGoogleBuilder(t *testing.T) {
	srv, cfg := reviewEnabledServer(t)
	if err := cfg.AddProjectAllowedUser("proj", "google:alice"); err != nil {
		t.Fatal(err)
	}
	if err := cfg.SetProjectCapabilityByUser("proj", "google:alice", "builder"); err != nil {
		t.Fatal(err)
	}
	opts := srv.reviewerOptions("proj")
	got := map[string]bool{}
	for _, o := range opts {
		got[o.ID] = true
	}
	if !got["google:alice"] {
		t.Fatalf("google-only builder missing: %+v", opts)
	}
}
