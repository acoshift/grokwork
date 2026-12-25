package web

import (
	"context"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/acoshift/grokwork/internal/bot"
	"github.com/acoshift/grokwork/internal/config"
	"github.com/acoshift/grokwork/internal/ghpr"
	"github.com/acoshift/grokwork/internal/identity"
	"github.com/acoshift/grokwork/internal/sessionstore"
)

func writeEnabledServer(t *testing.T) (*Server, *config.Config, *[]string) {
	t.Helper()
	srv, cfg, _ := authOnServer(t)
	// Enable write features
	cfg.WebAuth.Features.GitHubWrites = true
	cfg.WebAuth.Features.Merge = true
	cfg.WebMergeMethod = "squash"
	bot.SetMergeJobTickForTest(srv.bot, 20*time.Millisecond)
	bot.SetMergeFixHooksForTest(srv.bot,
		func(bot.MergeJob) (string, error) { return "w_ci_fix", nil },
		func(bot.MergeJob) (string, error) { return "w_conflict_fix", nil },
	)
	if err := cfg.SetProjectGitHubRepos("proj", []config.GitHubRepoRef{{Owner: "acme", Repo: "app"}}); err != nil {
		t.Fatal(err)
	}
	var (
		mu    sync.Mutex
		calls []string
	)
	srv.ghRunner = func(ctx context.Context, dir, name string, args ...string) ([]byte, error) {
		joined := name + " " + strings.Join(args, " ")
		mu.Lock()
		calls = append(calls, joined)
		mu.Unlock()
		switch {
		case strings.Contains(joined, "issue comment"):
			// verify body-file
			for i, a := range args {
				if a == "--body-file" && i+1 < len(args) {
					b, err := os.ReadFile(args[i+1])
					if err != nil {
						t.Fatal(err)
					}
					if !strings.Contains(string(b), "hello issue") {
						t.Fatalf("body=%q", b)
					}
				}
			}
			return []byte("ok"), nil
		case strings.Contains(joined, "issue close"):
			return []byte("ok"), nil
		case strings.Contains(joined, "issue view"):
			return []byte(`{
				"number":7,"url":"https://github.com/acme/app/issues/7","title":"Open bug",
				"state":"OPEN","author":{"login":"alice"},"labels":[],
				"body":"steps","comments":[]
			}`), nil
		case strings.Contains(joined, "pr comment"):
			return []byte("ok"), nil
		case strings.Contains(joined, "pr close"):
			return []byte("ok"), nil
		case strings.Contains(joined, "pr view"):
			return []byte(`{
				"number":9,"url":"https://github.com/acme/app/pull/9","title":"T","state":"OPEN",
				"isDraft":false,"reviewDecision":"APPROVED","headRefOid":"a","headRefName":"f",
				"baseRefName":"main","body":"b","mergeable":"MERGEABLE","mergeStateStatus":"CLEAN","author":{"login":"z"},
				"additions":1,"deletions":0,"changedFiles":1,"comments":[]
			}`), nil
		case strings.Contains(joined, "pr checks"):
			return []byte(`[{"name":"ci","state":"SUCCESS","bucket":"pass"}]`), nil
		case isRESTPullMerge(joined):
			if strings.Contains(joined, "--admin") {
				t.Fatal("admin flag")
			}
			if !strings.Contains(joined, "merge_method=squash") {
				t.Fatalf("want squash: %s", joined)
			}
			return []byte(restMergeOK), nil
		default:
			t.Fatalf("unexpected: %s", joined)
			return nil, nil
		}
	}
	return srv, cfg, &calls
}

// captureCommentBodies returns a write-enabled server whose gh runner records
// issue/PR comment body-file contents (real path used by ghpr.Comment*).
func captureCommentBodies(t *testing.T) (*Server, *config.Config, *[]string) {
	t.Helper()
	srv, cfg, _ := writeEnabledServer(t)
	var bodies []string
	srv.ghRunner = func(ctx context.Context, dir, name string, args ...string) ([]byte, error) {
		joined := name + " " + strings.Join(args, " ")
		switch {
		case strings.Contains(joined, "issue comment"), strings.Contains(joined, "pr comment"):
			for i, a := range args {
				if a == "--body-file" && i+1 < len(args) {
					b, err := os.ReadFile(args[i+1])
					if err != nil {
						t.Fatal(err)
					}
					bodies = append(bodies, string(b))
				}
			}
			return []byte("ok"), nil
		case strings.Contains(joined, "issue close"):
			return []byte("ok"), nil
		case strings.Contains(joined, "issue view"):
			return []byte(`{
				"number":7,"url":"https://github.com/acme/app/issues/7","title":"Open bug",
				"state":"OPEN","author":{"login":"alice"},"labels":[],
				"body":"steps","comments":[]
			}`), nil
		case strings.Contains(joined, "pr view"):
			return []byte(`{
				"number":9,"url":"https://github.com/acme/app/pull/9","title":"T","state":"OPEN",
				"isDraft":false,"reviewDecision":"APPROVED","headRefOid":"a","headRefName":"f",
				"baseRefName":"main","body":"b","mergeable":"MERGEABLE","mergeStateStatus":"CLEAN","author":{"login":"z"},
				"additions":1,"deletions":0,"changedFiles":1,"comments":[]
			}`), nil
		default:
			t.Fatalf("unexpected: %s", joined)
			return nil, nil
		}
	}
	return srv, cfg, &bodies
}

// linkGitHubIdentity attaches a proven GitHub login to an account, which is the
// only source of "On behalf of @login" now that the admin-maintained
// discordUserGitHub map is gone.
func linkGitHubIdentity(t *testing.T, srv *Server, account, numericID, handle string) {
	t.Helper()
	st, err := identity.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := st.Link("github:"+numericID, account, handle); err != nil {
		t.Fatal(err)
	}
	srv.identity = st
}

const restMergeOK = `{"sha":"abc","merged":true,"message":"Pull Request successfully merged"}`

func waitMergeJob(t *testing.T, srv *Server) bot.MergeJob {
	t.Helper()
	job, ok := bot.WaitMergeJobForTest(srv.bot, "acme", "app", 9, 3*time.Second)
	if !ok {
		t.Fatalf("merge job did not finish: %+v", job)
	}
	return job
}

func isRESTPullMerge(joined string) bool {
	return strings.Contains(joined, "--method PUT") &&
		strings.Contains(joined, "repos/acme/app/pulls/9/merge") &&
		strings.Contains(joined, "merge_method=") &&
		!strings.Contains(joined, "graphql") &&
		!strings.Contains(joined, "merge-async") &&
		!strings.Contains(joined, "bypass")
}

func seedTrackedMerge(t *testing.T, srv *Server, status, mergeable, checks, state string, draft bool) {
	t.Helper()
	const (
		head = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
		base = "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
	)
	if state == "" {
		state = "OPEN"
	}
	pr := sessionstore.TrackedPR{
		URL: "https://github.com/acme/app/pull/9", Number: 9, State: state,
		Owner: "acme", Repo: "app", HeadSHA: head, BaseSHA: base, BaseRef: "main",
		Checks: checks, IsDraft: draft,
	}
	if err := srv.sessions.Set("merge-pr", sessionstore.Entry{Project: "proj", PRs: []sessionstore.TrackedPR{pr}}); err != nil {
		t.Fatal(err)
	}
	if status == "" && mergeable == "" {
		return
	}
	if !srv.bot.RememberMergeStatus("acme", "app", 9, ghpr.MergeStatus{
		HeadSHA: head, BaseTip: base, Mergeable: mergeable, MergeStateStatus: status,
	}, head, base) {
		t.Fatal("remember merge status")
	}
}

type mergeGHError struct{ msg string }

func (e *mergeGHError) Error() string { return e.msg }

func TestUserFacingErrStripsGHPrefix(t *testing.T) {
	got := userFacingErr(&mergeGHError{msg: "gh pr merge 9 --squash --repo o/r: GraphQL: Review required"})
	if got != "GraphQL: Review required" {
		t.Fatalf("got %q", got)
	}
	got = userFacingErr(&mergeGHError{msg: "gh api --method PUT repos/o/r/pulls/4/merge -f merge_method=squash: HTTP 405: Review required"})
	if got != "HTTP 405: Review required" {
		t.Fatalf("got %q", got)
	}
	if userFacingErr(nil) != "" {
		t.Fatal("nil")
	}
	if userFacingErr(&mergeGHError{msg: "PR has merge conflicts"}) != "PR has merge conflicts" {
		t.Fatal("passthrough")
	}
}
