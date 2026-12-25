package web

import (
	"context"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/acoshift/grokwork/internal/audit"
	"github.com/acoshift/grokwork/internal/config"
	"github.com/acoshift/grokwork/internal/reviewstore"
)

type ghReviewCall struct {
	args []string
	body string
}

// githubReviewServer is a githubWrites-enabled server whose gh runner records
// every invocation (and the contents of any --body-file, which is deleted as
// soon as the call returns).
func githubReviewServer(t *testing.T) (*Server, *config.Config, *[]ghReviewCall) {
	t.Helper()
	srv, cfg, _ := authOnServer(t)
	cfg.WebAuth.Features.GitHubWrites = true
	cfg.WebAuth.Features.PRReviews = true
	if err := cfg.SetProjectGitHubRepos("proj", []config.GitHubRepoRef{{Owner: "acme", Repo: "app"}}); err != nil {
		t.Fatal(err)
	}
	if srv.bot.Reviews() == nil {
		rev, err := reviewstore.New(t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		srv.bot.SetReviews(rev)
	}
	calls := make([]ghReviewCall, 0, 4)
	var mu sync.Mutex
	srv.ghRunner = func(ctx context.Context, dir, name string, args ...string) ([]byte, error) {
		call := ghReviewCall{args: append([]string{name}, args...)}
		for i, a := range args {
			if a == "--body-file" && i+1 < len(args) {
				if raw, err := os.ReadFile(args[i+1]); err == nil {
					call.body = string(raw)
				}
			}
		}
		mu.Lock()
		calls = append(calls, call)
		mu.Unlock()
		joined := name + " " + strings.Join(args, " ")
		switch {
		case strings.Contains(joined, "pr review"):
			return []byte("https://github.com/acme/app/pull/9#pullrequestreview-1\n"), nil
		case strings.Contains(joined, "pr view"):
			return []byte(`{
				"number":9,"url":"https://github.com/acme/app/pull/9","title":"T","state":"OPEN",
				"isDraft":false,"reviewDecision":"REVIEW_REQUIRED","headRefOid":"abc1234","headRefName":"f",
				"baseRefName":"main","body":"b","mergeable":"MERGEABLE","author":{"login":"z"},
				"additions":1,"deletions":0,"changedFiles":1,"comments":[]
			}`), nil
		case strings.Contains(joined, "pr checks"):
			return []byte(`[{"name":"ci","state":"SUCCESS","bucket":"pass"}]`), nil
		}
		return []byte("{}"), nil
	}
	return srv, cfg, &calls
}

func ghReviewCallArgs(calls []ghReviewCall) (ghReviewCall, bool) {
	for _, c := range calls {
		if strings.Contains(strings.Join(c.args, " "), "pr review") {
			return c, true
		}
	}
	return ghReviewCall{}, false
}

// assertGHReviewAudit is exact where assertAuditAction is loose: a GitHub review
// and its refusal must both be findable, and a refusal must carry its reason.
func assertGHReviewAudit(t *testing.T, srv *Server, wantOK bool, wantVerdict string) {
	t.Helper()
	// The two reviews must stay separable in the log — an auditor asking "who
	// approved this on GitHub" must not get team verdicts back.
	if audit.ActionPRReviewGitHub == audit.ActionPRReviewSubmit {
		t.Fatal("GitHub review must not reuse the team-review action name")
	}
	evs, err := srv.audit.ReadDay(time.Now())
	if err != nil {
		t.Fatal(err)
	}
	for _, ev := range evs {
		if ev.Action != audit.ActionPRReviewGitHub || ev.OK != wantOK {
			continue
		}
		if wantVerdict != "" && ev.Detail["verdict"] != wantVerdict {
			continue
		}
		if !wantOK && strings.TrimSpace(ev.Error) == "" {
			t.Fatalf("a refused review must record why: %+v", ev)
		}
		return
	}
	t.Fatalf("no %s audit event (ok=%v verdict=%q): %+v", audit.ActionPRReviewGitHub, wantOK, wantVerdict, evs)
}

// The mirrored PR comment is still only a mirror; now that a real review is
// reachable, it has to name what does count instead of leaving a dead end.
func TestReviewMirrorCommentNamesTheRealGate(t *testing.T) {
	out := formatReviewMirrorComment(reviewstore.Review{
		Verdict: reviewstore.VerdictApproved, ReviewerID: "1", ReviewerName: "A", Body: "lgtm",
	})
	if !strings.Contains(out, "not a GitHub review") {
		t.Fatalf("mirror must still disclaim: %s", out)
	}
	if !strings.Contains(out, "branch protection counts only a GitHub review") {
		t.Fatalf("mirror must name the real gate: %s", out)
	}
}
