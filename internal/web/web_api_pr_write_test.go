package web

import (
	"context"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/acoshift/grokwork/internal/audit"
	"github.com/acoshift/grokwork/internal/bot"
	"github.com/acoshift/grokwork/internal/config"
	"github.com/acoshift/grokwork/internal/identity"
	"github.com/acoshift/grokwork/internal/reviewstore"
	"github.com/acoshift/grokwork/internal/sessionstore"
)

// Comments carry the GitHub login the person proved, and nothing that only
// means something inside the workspace.
func TestWebAPICommentsNameTheLinkedLogin(t *testing.T) {
	for _, tc := range []struct{ path, audit string }{
		{"/projects/proj/issues/7/comments", audit.ActionIssueComment},
		{"/projects/proj/issues/7/close", audit.ActionIssueClose},
		{apiPR + "/comments", audit.ActionPRComment},
	} {
		for _, linked := range []bool{true, false} {
			t.Run(fmt.Sprintf("%s linked=%v", tc.path, linked), func(t *testing.T) {
				srv, _, bodies := captureCommentBodies(t)
				if linked {
					linkGitHubIdentity(t, srv, "member-1", "999", "member-gh")
				}
				sid, _, err := srv.LoginAs("member-1", "Mem", config.WebRoleMember)
				if err != nil {
					t.Fatal(err)
				}
				c := webAPIClient{srv: srv, actor: "member-1", sid: sid, csrf: csrfOf(t, srv, sid)}
				c.post(t, tc.path, map[string]any{"project": "proj", "owner": "acme", "repo": "app", "body": "hello issue"}).want(t, http.StatusOK)
				want := "hello issue"
				if linked {
					want = "On behalf of @member-gh (Mem):\n\nhello issue"
				}
				if !slices.Equal(*bodies, []string{want}) {
					t.Fatalf("bodies=%q", *bodies)
				}
				wantAuditRow(t, c, tc.audit, true)
				if auditContains(t, srv, "hello issue") {
					t.Fatal("the audit log holds the comment")
				}
			})
		}
	}
}

func csrfOf(t *testing.T, srv *Server, sid string) string {
	t.Helper()
	return webAPIClient{srv: srv, sid: sid}.get(t, "/whoami").want(t, http.StatusOK).str("csrf")
}

func TestWebAPICloses(t *testing.T) {
	srv, _, calls := writeEnabledServer(t)
	c := webAPIAs(t, srv, "member-1", config.WebRoleMember)
	c.post(t, "/projects/proj/issues/7/close", map[string]any{"body": "  "}).refused(t, http.StatusBadRequest, "required")
	if len(*calls) != 0 {
		t.Fatalf("calls=%v", *calls)
	}
	c.post(t, "/projects/proj/issues/7/close", map[string]any{"owner": "acme", "repo": "app", "body": "hello issue"}).want(t, http.StatusOK)
	if len(*calls) != 2 || !strings.Contains((*calls)[0], "issue comment") || !strings.Contains((*calls)[1], "issue close") {
		t.Fatalf("calls=%v", *calls)
	}
	c.post(t, apiPR+"/close", map[string]any{"project": "proj"}).want(t, http.StatusOK)
	if !strings.Contains((*calls)[len(*calls)-1], "pr close") {
		t.Fatalf("calls=%v", *calls)
	}
	wantAuditRow(t, c, audit.ActionPRClose, true)
}

// The credential reaches many repositories. Only those of the project count.
func TestWebAPIWritesStayInTheCatalog(t *testing.T) {
	srv, _, _ := writeEnabledServer(t)
	srv.cfg.WebAuth.Features = allWebFeatures(true)
	mu, calls := stubGH(srv)
	c := webAPIAs(t, srv, "admin-1", config.WebRoleAdmin)
	for _, wr := range webAPIWrites("proj", "none", "/prs/evil/other/1") {
		if strings.HasPrefix(wr.path, "/sessions/") || !strings.HasPrefix(wr.path, "/prs/") && wr.feature != "githubWrites" {
			continue
		}
		wr.body["owner"], wr.body["repo"] = "evil", "other"
		if got := c.post(t, wr.path, wr.body); got.code == http.StatusOK {
			t.Errorf("%s status=200 body=%s", wr.path, got.raw)
		}
	}
	mu.Lock()
	defer mu.Unlock()
	if len(*calls) != 0 {
		t.Fatalf("calls=%v", *calls)
	}
}

func TestWebAPIMerge(t *testing.T) {
	for _, tc := range []struct {
		name, status, mergeable, checks, state string
		draft                                  bool
		fixes                                  string
		refusal, ghError, jobError             string
	}{
		{name: "clean", status: "CLEAN", mergeable: "MERGEABLE", checks: "✓ 1", state: "OPEN"},
		{name: "behind", status: "BEHIND", mergeable: "MERGEABLE", checks: "✓ 2", state: "OPEN"},
		{name: "failing", status: "CLEAN", mergeable: "MERGEABLE", checks: "✗ 1", state: "OPEN", fixes: "ci"},
		{name: "conflict", status: "DIRTY", mergeable: "CONFLICTING", checks: "✓ 1", state: "OPEN", fixes: "conflict"},
		{name: "draft", status: "CLEAN", mergeable: "MERGEABLE", state: "OPEN", draft: true, refusal: "draft"},
		{name: "merged", state: "MERGED", refusal: "state=MERGED"},
		{
			name: "GitHub refuses", status: "CLEAN", mergeable: "MERGEABLE", checks: "✓ 1", state: "OPEN",
			ghError:  "gh api --method PUT repos/acme/app/pulls/9/merge -f merge_method=squash: HTTP 405: At least 1 approving review is required.",
			jobError: "approving review",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv, _, _ := writeEnabledServer(t)
			seedTrackedMerge(t, srv, tc.status, tc.mergeable, tc.checks, tc.state, tc.draft)
			var (
				mu    sync.Mutex
				calls []string
			)
			fixed := make(chan string, 8)
			bot.SetMergeFixHooksForTest(srv.bot,
				func(bot.MergeJob) (string, error) { fixed <- "ci"; return "w_ci_fix", nil },
				func(bot.MergeJob) (string, error) { fixed <- "conflict"; return "w_conflict_fix", nil },
			)
			srv.ghRunner = func(_ context.Context, _, _ string, args ...string) ([]byte, error) {
				joined := strings.Join(args, " ")
				mu.Lock()
				calls = append(calls, joined)
				mu.Unlock()
				switch {
				case strings.Contains(joined, "pr view"):
					return fmt.Appendf(nil, `{"number":9,"url":"https://github.com/acme/app/pull/9","title":"T","state":%q,"isDraft":%v,"headRefOid":%q,"headRefName":"f","baseRefName":"main","body":"","author":{"login":"z"}}`, tc.state, tc.draft, strings.Repeat("a", 40)), nil
				case strings.Contains(joined, "pr checks") && tc.fixes == "ci":
					return []byte(`[{"name":"ci","state":"FAILURE","bucket":"fail"}]`), nil
				case strings.Contains(joined, "pr checks"):
					return []byte(`[{"name":"ci","state":"SUCCESS","bucket":"pass"}]`), nil
				case isRESTPullMerge(joined) && tc.ghError != "":
					return nil, &mergeGHError{msg: tc.ghError}
				case isRESTPullMerge(joined):
					return []byte(restMergeOK), nil
				}
				return nil, nil
			}
			put := func() string {
				mu.Lock()
				defer mu.Unlock()
				if i := slices.IndexFunc(calls, isRESTPullMerge); i >= 0 {
					return calls[i]
				}
				return ""
			}
			c := webAPIAs(t, srv, "member-1", config.WebRoleMember)
			got := c.post(t, apiPR+"/merge", map[string]any{"project": "proj", "method": "squash"})
			if tc.refusal != "" {
				got.refused(t, http.StatusBadRequest, tc.refusal)
				wantAuditRow(t, c, audit.ActionPRMerge, false)
				if put() != "" {
					t.Fatal("a refused merge reached GitHub")
				}
				return
			}
			got.want(t, http.StatusOK)
			if ev := wantAuditRow(t, c, audit.ActionPRMerge, true); ev.Detail["method"] != "squash" {
				t.Fatalf("detail=%v", ev.Detail)
			}
			if tc.fixes != "" {
				select {
				case kind := <-fixed:
					if kind != tc.fixes {
						t.Fatalf("started a %s fix", kind)
					}
				case <-time.After(3 * time.Second):
					t.Fatal("no fix session")
				}
				// The merge goes on after the fix, and the page can show it.
				job, _ := c.get(t, apiPR+"?project=proj").want(t, http.StatusOK).body["mergeJob"].(map[string]any)
				if !mergeJobOf(t, srv).Active() || job == nil || put() != "" {
					t.Fatalf("job=%v put=%q", job, put())
				}
				return
			}
			job := waitMergeJob(t, srv)
			if tc.jobError != "" {
				if job.Status != bot.MergeJobFailed || !strings.Contains(job.Error, tc.jobError) {
					t.Fatalf("job=%+v", job)
				}
				return
			}
			if job.Status != bot.MergeJobMerged || !strings.Contains(put(), "merge_method=squash") {
				t.Fatalf("job=%+v put=%q", job, put())
			}
		})
	}
}

func mergeJobOf(t *testing.T, srv *Server) bot.MergeJob {
	t.Helper()
	job, ok := srv.bot.MergeJobFor("acme", "app", 9)
	if !ok {
		t.Fatal("no merge job")
	}
	return job
}

func TestWebAPIMergeCancel(t *testing.T) {
	srv, _, _ := writeEnabledServer(t)
	seedPRSession(t, srv, "th-a")
	c := webAPIAs(t, srv, "member-1", config.WebRoleMember)
	c.post(t, apiPR+"/merge/cancel", map[string]any{"project": "proj"}).refused(t, http.StatusBadRequest, "not in the merge queue")
	wantAuditRow(t, c, audit.ActionPRMergeCancel, false)

	gh := srv.ghRunner
	srv.ghRunner = func(ctx context.Context, dir, name string, args ...string) ([]byte, error) {
		if strings.Contains(strings.Join(args, " "), "pr checks") {
			return []byte(`[{"name":"ci","state":"PENDING","bucket":"pending"}]`), nil
		}
		return gh(ctx, dir, name, args...)
	}
	c.post(t, apiPR+"/merge", map[string]any{"project": "proj"}).want(t, http.StatusOK)
	got := c.post(t, apiPR+"/merge/cancel", map[string]any{"project": "proj"}).want(t, http.StatusOK)
	if got.body["status"] != bot.MergeJobCancelled || got.body["active"] != false || mergeJobOf(t, srv).Active() {
		t.Fatalf("job=%s", got.raw)
	}
	wantAuditRow(t, c, audit.ActionPRMergeCancel, true)

	srv.cfg.WebAuth.Features.Merge = false
	if got := c.post(t, apiPR+"/merge/cancel", map[string]any{"project": "proj"}); got.code == http.StatusOK {
		t.Fatal("cancelled with merging switched off")
	}
}

func TestWebAPIQuickReview(t *testing.T) {
	srv, cfg, _ := writeEnabledServer(t)
	cfg.WebAuth.Features.StartSessions = true
	seedPRSession(t, srv, "th-a")
	c := webAPIAs(t, srv, "member-1", config.WebRoleMember)
	c.post(t, apiPR+"/quick-review", map[string]any{"project": "proj"}).refused(t, http.StatusBadRequest, "no model is set for quick reviews")
	wantAuditRow(t, c, audit.ActionPRQuickReviewStart, false)

	cfg.QuickReviewModel = "claude-haiku-5-5-high"
	gh := srv.ghRunner
	srv.ghRunner = func(ctx context.Context, dir, name string, args ...string) ([]byte, error) {
		if strings.Contains(strings.Join(args, " "), "pr diff") {
			return []byte("diff --git a/pay.go b/pay.go\n--- a/pay.go\n+++ b/pay.go\n@@ -1 +1 @@\n-a\n+b\n"), nil
		}
		return gh(ctx, dir, name, args...)
	}
	bot.SetQuickAnswerForTest(srv.bot, func(string) (string, error) {
		return `{"summary":"Pays once.","findings":[{"severity":"high","file":"pay.go","line":1,"title":"Pays twice"}]}`, nil
	})
	c.post(t, apiPR+"/quick-review", map[string]any{"project": "proj"}).want(t, http.StatusOK)
	wantAuditRow(t, c, audit.ActionPRQuickReviewStart, true)
	var q map[string]any
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		got := c.get(t, apiPR+"?project=proj").want(t, http.StatusOK)
		if q, _ = got.body["quickReview"].(map[string]any); q["running"] == false && q["summary"] != nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("no result: %s", got.raw)
		}
	}
	if q["summary"] != "Pays once." || q["high"] != 1.0 || q["old"] != false || q["model"] != "claude-haiku-5-5-high" {
		t.Fatalf("quickReview=%v", q)
	}
	// What it used is part of the project's spend, and of no session's.
	spent := c.get(t, "/projects/proj/spend").want(t, http.StatusOK)
	if total, _ := spent.body["total"].(map[string]any); total["turns"] != 1.0 || len(spent.rows("bySession")) != 0 || len(spent.rows("byActor")) != 1 {
		t.Fatalf("spend=%s", spent.raw)
	}

	cfg.WebAuth.Features.StartSessions = false
	if got := c.post(t, apiPR+"/quick-review", map[string]any{"project": "proj"}); got.code == http.StatusOK {
		t.Fatal("ran with sessions switched off")
	}
}

func TestWebAPIMergeUpdatesEverySession(t *testing.T) {
	srv, _, _ := writeEnabledServer(t)
	for _, id := range []string{"th-a", "th-b"} {
		seedPRSession(t, srv, id)
	}
	c := webAPIAs(t, srv, "admin-1", config.WebRoleAdmin)
	c.post(t, apiPR+"/merge", map[string]any{"project": "proj", "method": "squash"}).want(t, http.StatusOK)
	if job := waitMergeJob(t, srv); job.Status != bot.MergeJobMerged {
		t.Fatalf("job=%+v", job)
	}
	for _, id := range []string{"th-a", "th-b"} {
		e, ok := srv.sessions.Get(id)
		if !ok {
			continue
		}
		if e.NormalizePRs(); e.PRs[0].State != "MERGED" {
			t.Errorf("%s state=%q", id, e.PRs[0].State)
		}
	}
	wantAuditRow(t, c, audit.ActionPRMerge, true)
}

// A GitHub review is the one that branch protection counts, so the verdict must
// arrive as given.
func TestWebAPIGitHubReviewVerdict(t *testing.T) {
	for verdict, flag := range map[string]string{
		"approve": "--approve", "request-changes": "--request-changes", "comment": "--comment", "lgtm-ish": "",
	} {
		t.Run(verdict, func(t *testing.T) {
			srv, _, calls := githubReviewServer(t)
			c := webAPIAs(t, srv, "admin-1", config.WebRoleAdmin)
			got := c.post(t, apiPR+"/github-reviews", map[string]any{"project": "proj", "verdict": verdict, "body": "careful here"})
			call, sent := ghReviewCallArgs(*calls)
			if flag == "" {
				got.refused(t, http.StatusBadRequest, "invalid review verdict")
				if sent {
					t.Fatalf("sent %v", call.args)
				}
				assertGHReviewAudit(t, srv, false, "")
				return
			}
			got.want(t, http.StatusOK)
			var flags []string
			for _, a := range call.args {
				if a == "--approve" || a == "--request-changes" || a == "--comment" {
					flags = append(flags, a)
				}
			}
			// The text goes in a file, where the process list cannot show it.
			if !slices.Equal(flags, []string{flag}) || !strings.Contains(call.body, "careful here") ||
				strings.Contains(strings.Join(call.args, " "), "careful here") {
				t.Fatalf("args=%v body=%q", call.args, call.body)
			}
			assertGHReviewAudit(t, srv, true, strings.TrimPrefix(flag, "--"))
		})
	}
}

func TestWebAPIGitHubReviewRefusals(t *testing.T) {
	t.Run("capability", func(t *testing.T) {
		srv, cfg, calls := githubReviewServer(t)
		if err := cfg.SetProjectCapabilityByUser("proj", "member-1", "investigator"); err != nil {
			t.Fatal(err)
		}
		c := webAPIAs(t, srv, "member-1", config.WebRoleMember)
		c.post(t, apiPR+"/github-reviews", map[string]any{"project": "proj", "verdict": "approve", "body": "lgtm"}).refused(t, http.StatusBadRequest, "not allowed")
		if _, sent := ghReviewCallArgs(*calls); sent {
			t.Fatal("the review was sent")
		}
		assertGHReviewAudit(t, srv, false, "")
	})
	t.Run("GitHub refuses", func(t *testing.T) {
		srv, _, _ := githubReviewServer(t)
		const reason = "can not approve your own pull request"
		srv.ghRunner = func(_ context.Context, _, _ string, args ...string) ([]byte, error) {
			if strings.Contains(strings.Join(args, " "), "pr review") {
				return nil, fmt.Errorf("gh pr review 9 --approve: %s", reason)
			}
			return []byte("{}"), nil
		}
		c := webAPIAs(t, srv, "admin-1", config.WebRoleAdmin)
		c.post(t, apiPR+"/github-reviews", map[string]any{"project": "proj", "verdict": "approve", "body": "lgtm"}).refused(t, http.StatusBadRequest, reason)
		assertGHReviewAudit(t, srv, false, "")
	})
}

func TestWebAPITeamReviewIsMirrored(t *testing.T) {
	srv, _ := reviewEnabledServer(t)
	c := webAPIAs(t, srv, "member-1", config.WebRoleMember)
	c.post(t, apiPR+"/reviews", map[string]any{
		"project": "proj", "verdict": "approved", "body": "lgtm", "headSha": "abc1234", "mirror": true,
	}).want(t, http.StatusOK)
	wantAuditRow(t, c, audit.ActionPRReviewSubmit, true)
	deadline := time.Now().Add(3 * time.Second)
	for {
		reviews := srv.bot.Reviews().ListForPR("acme", "app", 9).Reviews
		if len(reviews) != 1 || reviews[0].ReviewerID != "member-1" || reviews[0].HeadSHA != "abc1234" {
			t.Fatalf("reviews=%+v", reviews)
		}
		if reviews[0].GHCommentURL != "" {
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("the comment was not recorded")
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// Someone who may not comment on GitHub still gives a team verdict, which stays here.
func TestWebAPITeamReviewWithoutGitHubWritesStaysLocal(t *testing.T) {
	srv, cfg := reviewEnabledServer(t)
	if err := cfg.SetProjectCapabilityByUser("proj", "member-1", "investigator"); err != nil {
		t.Fatal(err)
	}
	run := srv.ghRunner
	srv.ghRunner = func(ctx context.Context, dir, name string, args ...string) ([]byte, error) {
		if strings.Contains(strings.Join(args, " "), "pr comment") {
			t.Error("commented on GitHub")
		}
		return run(ctx, dir, name, args...)
	}
	c := webAPIAs(t, srv, "member-1", config.WebRoleMember)
	got := c.post(t, apiPR+"/reviews", map[string]any{
		"project": "proj", "verdict": "approved", "body": "lgtm", "headSha": "abc1234", "mirror": true,
	}).want(t, http.StatusOK)
	if !strings.Contains(got.raw, `"mirrored":false`) {
		t.Errorf("body=%s", got.raw)
	}
	if reviews := srv.bot.Reviews().ListForPR("acme", "app", 9).Reviews; len(reviews) != 1 {
		t.Errorf("reviews=%+v", reviews)
	}
}

func TestWebAPIReviewRequests(t *testing.T) {
	srv, cfg := reviewEnabledServer(t)
	if err := cfg.AddProjectAllowedUser("proj", "google:alice"); err != nil {
		t.Fatal(err)
	}
	for id, template := range map[string]string{"google:alice": "builder", "viewer-1": "investigator"} {
		if err := cfg.SetProjectCapabilityByUser("proj", id, template); err != nil {
			t.Fatal(err)
		}
	}
	c := webAPIAs(t, srv, "member-1", config.WebRoleMember)
	ask := func(reviewer string) webAPIReply {
		return c.post(t, apiPR+"/review-requests", map[string]any{"project": "proj", "reviewerId": reviewer, "note": "please", "headSha": "abc1234"})
	}
	ask("viewer-1").refused(t, http.StatusBadRequest, "builder-class")
	if reqs := srv.bot.Reviews().ListForPR("acme", "app", 9).Requests; len(reqs) != 0 {
		t.Fatalf("requests=%+v", reqs)
	}
	id := ask("google:alice").want(t, http.StatusOK).str("requestId")
	wantAuditRow(t, c, audit.ActionPRReviewRequest, true)
	reqs := srv.bot.Reviews().ListForPR("acme", "app", 9).Requests
	if len(reqs) != 1 || reqs[0].ReviewerID != "google:alice" || reqs[0].ID != id {
		t.Fatalf("requests=%+v", reqs)
	}
	items, err := srv.bot.Inbox().List("google:alice")
	if err != nil || len(items) != 1 || items[0].Kind != "review.requested" {
		t.Fatalf("inbox=%+v err=%v", items, err)
	}
	// Only the person who asked, or an admin, may take it back.
	if err := cfg.AddProjectAllowedUser("proj", "allow-user"); err != nil {
		t.Fatal(err)
	}
	cancel := func(c webAPIClient) webAPIReply {
		return c.post(t, apiPR+"/review-requests/cancel", map[string]any{"project": "proj", "requestId": id})
	}
	if got := cancel(webAPIAs(t, srv, "allow-user", config.WebRoleMember)); got.code == http.StatusOK {
		t.Fatal("someone else cancelled the request")
	}
	cancel(c).want(t, http.StatusOK)
	wantAuditRow(t, c, audit.ActionPRReviewCancel, true)
}

// A request made before the reviewer linked their logins names the old one.
func TestWebAPIReviewsUnderALinkedLogin(t *testing.T) {
	srv, cfg := reviewEnabledServer(t)
	const account, snowflake = "google:alice", "999888777666555444"
	if err := cfg.AddProjectAllowedUser("proj", account); err != nil {
		t.Fatal(err)
	}
	cfg.WebAuth.MemberDiscordIDs = append(cfg.WebAuth.MemberDiscordIDs, account)
	if srv.identity == nil {
		ids, err := identity.New(t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		srv.identity = ids
		srv.bot.SetIdentity(ids)
	}
	if err := srv.identity.Link(snowflake, account, ""); err != nil {
		t.Fatal(err)
	}
	if _, err := srv.bot.Reviews().RequestReview(reviewstore.Request{
		Owner: "acme", Repo: "app", Number: 9, Project: "proj", RequesterID: "member-1", ReviewerID: snowflake,
	}); err != nil {
		t.Fatal(err)
	}
	got := webAPIAs(t, srv, account, config.WebRoleMember).get(t, "/reviews").want(t, http.StatusOK)
	if len(got.rows("reviews")) != 1 || got.body["pending"] != float64(1) {
		t.Fatalf("body=%s", got.raw)
	}
}

// The merge state comes from the background check, and only while the pull
// request still has the commits it was made for.
func TestWebAPIPRMergeStatusIsCached(t *testing.T) {
	srv, _, c := prServer(t)
	var (
		mu    sync.Mutex
		calls []string
	)
	installBranchViewCalls(t, srv, "OPEN", "feat", &mu, &calls)
	state := func() (any, any) {
		got := c.get(t, apiPR+"?project=proj").want(t, http.StatusOK)
		return got.body["mergeStateStatus"], got.body["mergeable"]
	}
	rememberBranch(t, srv, "DIRTY", "CONFLICTING")
	if status, mergeable := state(); status != "DIRTY" || mergeable != "CONFLICTING" {
		t.Fatalf("status=%v mergeable=%v", status, mergeable)
	}
	if err := srv.cfg.SetProjectDisabled("proj", true); err != nil {
		t.Fatal(err)
	}
	// Nothing refreshes the state of an inactive project.
	if status, _ := state(); status == "DIRTY" {
		t.Fatal("an inactive project shows an old state")
	}
	if err := srv.cfg.SetProjectDisabled("proj", false); err != nil {
		t.Fatal(err)
	}
	inner := srv.ghRunner
	srv.ghRunner = func(ctx context.Context, dir, name string, args ...string) ([]byte, error) {
		out, err := inner(ctx, dir, name, args...)
		return []byte(strings.ReplaceAll(string(out), branchHead, strings.Repeat("c", 40))), err
	}
	if status, _ := state(); status == "DIRTY" {
		t.Fatal("the state of an older commit is shown")
	}
	mu.Lock()
	defer mu.Unlock()
	for _, call := range calls {
		if strings.Contains(call, "pr view") && strings.Contains(call, "mergeable") {
			t.Fatalf("the page waits for GitHub's merge check: %s", call)
		}
	}
}

func TestWebAPIShipMergeState(t *testing.T) {
	srv, _, c := prServer(t)
	rememberBranch(t, srv, "CLEAN", "MERGEABLE")
	pr := func(n int, state string) []sessionstore.TrackedPR {
		return []sessionstore.TrackedPR{{
			URL: fmt.Sprintf("https://github.com/acme/app/pull/%d", n), Number: n, State: state,
			Owner: "acme", Repo: "app", HeadSHA: branchHead, BaseSHA: branchBase, BaseRef: "main",
		}}
	}
	seedSessions(t, srv, map[string]sessionstore.Entry{
		"known":   {Project: "proj", PRs: pr(9, "OPEN")},
		"pending": {Project: "proj", PRs: pr(10, "OPEN")},
		"merged":  {Project: "proj", PRs: pr(11, "MERGED")},
	})
	got := map[string]any{}
	for _, r := range c.get(t, "/ship?state=all").want(t, http.StatusOK).rows("rows") {
		got[r["sessionId"].(string)] = r["mergeState"]
	}
	if got["known"] != "CLEAN" || got["pending"] == "CLEAN" || got["merged"] != "" {
		t.Fatalf("merge states=%v", got)
	}
}
