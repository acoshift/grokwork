package web

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/acoshift/grokwork/internal/audit"
	"github.com/acoshift/grokwork/internal/bot"
	"github.com/acoshift/grokwork/internal/config"
	"github.com/acoshift/grokwork/internal/gitworktree"
)

func userMCPListToolNames(t *testing.T, srv *Server, bearer string) []string {
	t.Helper()
	w := mcpRPC(t, srv, bearer, "tools/list", nil)
	if w.Code != http.StatusOK {
		t.Fatalf("tools/list status=%d body=%s", w.Code, w.Body.String())
	}
	var resp struct {
		Result struct {
			Tools []struct {
				Name string `json:"name"`
			} `json:"tools"`
		} `json:"result"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode tools/list: %v body=%s", err, w.Body.String())
	}
	names := make([]string, 0, len(resp.Result.Tools))
	for _, tool := range resp.Result.Tools {
		names = append(names, tool.Name)
	}
	return names
}

func userMCPHasTool(names []string, want string) bool {
	for _, n := range names {
		if n == want {
			return true
		}
	}
	return false
}

func userMCPWriteServer(t *testing.T) (*Server, *config.Config, *[]string) {
	t.Helper()
	srv, cfg, calls := writeEnabledServer(t)
	enableUserMCP(t, cfg)
	cfg.WebAuth.Features.PRReviews = true
	cfg.WebAuth.Features.StartSessions = true
	return srv, cfg, calls
}

func TestUserMCPToolsListHidesPRMergeWhenFeatureOff(t *testing.T) {
	srv, cfg, _ := authOnServer(t)
	enableUserMCP(t, cfg)
	if cfg.FeatureMerge() {
		t.Fatal("merge feature must start off")
	}
	secret := mintMemberLoginToken(t, srv)
	names := userMCPListToolNames(t, srv, secret)
	if userMCPHasTool(names, "pr_merge") {
		t.Fatalf("tools/list leaked pr_merge with merge feature off: %v", names)
	}
	if !userMCPHasTool(names, "pr_get") {
		t.Fatalf("tools/list missing pr_get: %v", names)
	}
}

func TestUserMCPTeamReviewAndGitHubReviewAreDistinct(t *testing.T) {
	srv, cfg, _ := authOnServer(t)
	enableUserMCP(t, cfg)
	cfg.WebAuth.Features.PRReviews = true
	cfg.WebAuth.Features.GitHubWrites = true
	secret := mintMemberLoginToken(t, srv)
	names := userMCPListToolNames(t, srv, secret)
	if !userMCPHasTool(names, "pr_team_review") {
		t.Fatalf("tools/list missing pr_team_review: %v", names)
	}
	if !userMCPHasTool(names, "pr_github_review") {
		t.Fatalf("tools/list missing pr_github_review: %v", names)
	}
	if userMCPHasTool(names, "pr_review") {
		t.Fatalf("collapsed review tool must not exist: %v", names)
	}
}

func TestUserMCPMergeFeatureOffCallError(t *testing.T) {
	srv, cfg, _ := authOnServer(t)
	enableUserMCP(t, cfg)
	if err := cfg.SetProjectGitHubRepos("proj", []config.GitHubRepoRef{{Owner: "acme", Repo: "app"}}); err != nil {
		t.Fatal(err)
	}
	secret := mintMemberLoginToken(t, srv)
	out, isErr, w := mcpTool(t, srv, secret, "pr_merge", map[string]any{
		"owner": "acme", "repo": "app", "number": 9, "project": "proj",
	})
	if w.Code != http.StatusOK {
		t.Fatalf("pr_merge HTTP status=%d body=%s", w.Code, w.Body.String())
	}
	if !isErr {
		t.Fatalf("pr_merge succeeded with merge feature off: %v", out)
	}
}

func TestUserMCPPRGet(t *testing.T) {
	srv, _, _ := userMCPWriteServer(t)
	srv.ghRunner = func(ctx context.Context, dir, name string, args ...string) ([]byte, error) {
		joined := name + " " + strings.Join(args, " ")
		switch {
		case strings.Contains(joined, "pr view"):
			return []byte(`{
				"number":9,"url":"https://github.com/acme/app/pull/9","title":"Ship it","state":"OPEN",
				"isDraft":false,"reviewDecision":"APPROVED","headRefOid":"abc","headRefName":"feat",
				"baseRefName":"main","body":"please merge","author":{"login":"z"},
				"additions":1,"deletions":0,"changedFiles":1,"comments":[]
			}`), nil
		case strings.Contains(joined, "pr checks"):
			return []byte(`[{"name":"ci","state":"SUCCESS","bucket":"pass"}]`), nil
		default:
			return []byte("{}"), nil
		}
	}
	secret := mintMemberLoginToken(t, srv)
	out, isErr, w := mcpTool(t, srv, secret, "pr_get", map[string]any{
		"owner": "acme", "repo": "app", "number": 9, "project": "proj",
	})
	if w.Code != http.StatusOK || isErr {
		t.Fatalf("pr_get status=%d err=%v body=%s out=%v", w.Code, isErr, w.Body.String(), out)
	}
	if out["title"] != "Ship it" {
		t.Fatalf("title=%v", out["title"])
	}
	raw, _ := json.Marshal(out)
	if strings.Contains(string(raw), srv.cfg.Projects["proj"].Path) {
		t.Fatalf("pr_get leaked a local path: %s", raw)
	}
}

func TestUserMCPPRHiddenProjectLooksMissing(t *testing.T) {
	srv := twoProjectAuthServer(t)
	enableUserMCP(t, srv.cfg)
	if err := srv.cfg.SetProjectGitHubRepos("public", []config.GitHubRepoRef{{Owner: "acme", Repo: "public"}}); err != nil {
		t.Fatal(err)
	}
	if err := srv.cfg.SetProjectGitHubRepos("secret", []config.GitHubRepoRef{{Owner: "acme", Repo: "secret"}}); err != nil {
		t.Fatal(err)
	}
	sid, _, err := srv.LoginAs("member-1", "Member", config.WebRoleMember)
	if err != nil {
		t.Fatal(err)
	}
	h := srv.Handler()
	secret := createLoginToken(t, h, sid, csrfFor(t, h, sid), "")
	out, isErr, w := mcpTool(t, srv, secret, "pr_get", map[string]any{
		"owner": "acme", "repo": "secret", "number": 2, "project": "secret",
	})
	if w.Code != http.StatusOK {
		t.Fatalf("hidden pr_get HTTP status=%d", w.Code)
	}
	if !isErr {
		t.Fatalf("hidden project pr_get succeeded: %v", out)
	}
	errText, _ := out["error"].(string)
	if strings.Contains(strings.ToLower(errText), "secret") || strings.Contains(strings.ToLower(errText), "forbidden") {
		t.Fatalf("hidden project leaked in error: %q", errText)
	}
}

func TestUserMCPPRCommentOnBehalfOf(t *testing.T) {
	srv, _, _ := userMCPWriteServer(t)
	linkGitHubIdentity(t, srv, "member-1", "4242", "mem")
	var bodies []string
	var mu sync.Mutex
	srv.ghRunner = func(ctx context.Context, dir, name string, args ...string) ([]byte, error) {
		joined := name + " " + strings.Join(args, " ")
		if strings.Contains(joined, "pr comment") {
			for i, a := range args {
				if a == "--body-file" && i+1 < len(args) {
					b, err := os.ReadFile(args[i+1])
					if err != nil {
						t.Fatal(err)
					}
					mu.Lock()
					bodies = append(bodies, string(b))
					mu.Unlock()
				}
			}
			return []byte("ok"), nil
		}
		return []byte("{}"), nil
	}
	secret := mintMemberLoginToken(t, srv)
	out, isErr, w := mcpTool(t, srv, secret, "pr_comment", map[string]any{
		"owner": "acme", "repo": "app", "number": 9, "project": "proj", "body": "lgtm",
	})
	if w.Code != http.StatusOK || isErr {
		t.Fatalf("pr_comment status=%d err=%v body=%s out=%v", w.Code, isErr, w.Body.String(), out)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(bodies) != 1 {
		t.Fatalf("bodies=%v", bodies)
	}
	if !strings.HasPrefix(bodies[0], "On behalf of @mem (") {
		t.Fatalf("want On behalf of prefix, got:\n%s", bodies[0])
	}
	if !strings.HasSuffix(bodies[0], "lgtm") {
		t.Fatalf("body:\n%s", bodies[0])
	}
}

func TestUserMCPGitHubReviewRequiresCapability(t *testing.T) {
	srv, cfg, calls := githubReviewServer(t)
	enableUserMCP(t, cfg)
	if err := cfg.SetProjectCapabilityByUser("proj", "member-1", "investigator"); err != nil {
		t.Fatal(err)
	}
	secret := mintMemberLoginToken(t, srv)
	out, isErr, w := mcpTool(t, srv, secret, "pr_github_review", map[string]any{
		"owner": "acme", "repo": "app", "number": 9, "project": "proj",
		"verdict": "approve", "body": "lgtm",
	})
	if w.Code != http.StatusOK {
		t.Fatalf("HTTP status=%d", w.Code)
	}
	if !isErr {
		t.Fatalf("investigator github review succeeded: %v", out)
	}
	if _, ok := ghReviewCallArgs(*calls); ok {
		t.Fatalf("gh pr review must not run: %+v", *calls)
	}
}

func TestUserMCPTeamReviewDoesNotCallGHReview(t *testing.T) {
	srv, cfg, calls := githubReviewServer(t)
	enableUserMCP(t, cfg)
	secret := mintMemberLoginToken(t, srv)
	out, isErr, w := mcpTool(t, srv, secret, "pr_team_review", map[string]any{
		"owner": "acme", "repo": "app", "number": 9, "project": "proj",
		"verdict": "approved", "body": "lgtm", "headSha": "abc1234",
	})
	if w.Code != http.StatusOK || isErr {
		t.Fatalf("pr_team_review status=%d err=%v body=%s out=%v", w.Code, isErr, w.Body.String(), out)
	}
	if _, ok := ghReviewCallArgs(*calls); ok {
		t.Fatalf("team review must not run gh pr review: %+v", *calls)
	}
	if srv.bot.Reviews() == nil {
		t.Fatal("review store missing")
	}
	bucket := srv.bot.Reviews().ListForPR("acme", "app", 9)
	if len(bucket.Reviews) != 1 || bucket.Reviews[0].Verdict != "approved" {
		t.Fatalf("team review not stored: %+v", bucket.Reviews)
	}
}

func TestUserMCPPRMergeQueuesJob(t *testing.T) {
	srv, _, calls := userMCPWriteServer(t)
	bot.SetMergeJobTickForTest(srv.bot, 20*time.Millisecond)
	secret := mintMemberLoginToken(t, srv)
	out, isErr, w := mcpTool(t, srv, secret, "pr_merge", map[string]any{
		"owner": "acme", "repo": "app", "number": 9, "project": "proj", "method": "squash",
	})
	if w.Code != http.StatusOK || isErr {
		t.Fatalf("pr_merge status=%d err=%v body=%s out=%v", w.Code, isErr, w.Body.String(), out)
	}
	if _, hasCWD := out["cwd"]; hasCWD {
		t.Fatalf("merge result leaked cwd: %v", out)
	}
	job := waitMergeJob(t, srv)
	if job.Status != bot.MergeJobMerged {
		t.Fatalf("job=%+v", job)
	}
	joined := strings.Join(*calls, " | ")
	if !isRESTPullMerge(joined) {
		t.Fatalf("merge path did not use ghpr merge: %v", *calls)
	}
}

// Operators and investigators do not merge: the page, the API, and the MCP tool all
// refuse, and nothing reaches GitHub. A builder has no merge flag and may merge.
func TestMergeFollowsRoleOnProject(t *testing.T) {
	for role, may := range map[string]bool{"operator": false, "investigator": false, "builder": true} {
		t.Run(role, func(t *testing.T) {
			srv, cfg, calls := userMCPWriteServer(t)
			if err := cfg.SetProjectCapabilityByUser("proj", "member-1", role); err != nil {
				t.Fatal(err)
			}
			web := webAPIAs(t, srv, "member-1", config.WebRoleMember)
			who := web.get(t, "/whoami").want(t, 200)
			caps, _ := who.body["capabilities"].(map[string]any)
			proj, _ := caps["proj"].(map[string]any)
			if proj["canMergePRs"] != may {
				t.Fatalf("canMergePRs=%v want %v", proj["canMergePRs"], may)
			}
			pr := map[string]any{"project": "proj"}
			if may {
				web.post(t, "/prs/acme/app/9/merge", pr).want(t, 200)
				if job := waitMergeJob(t, srv); job.Status != bot.MergeJobMerged {
					t.Fatalf("job=%+v", job)
				}
				return
			}
			for _, path := range []string{"/prs/acme/app/9/merge", "/prs/acme/app/9/merge/cancel"} {
				got := web.post(t, path, pr)
				if got.code < 400 || !strings.Contains(got.raw, "not allowed to merge") {
					t.Fatalf("%s: status=%d body=%s", path, got.code, got.raw)
				}
				// Without a project, the server picks one the person can open.
				if got := web.post(t, path, nil); got.code < 400 {
					t.Fatalf("%s without a project: status=%d", path, got.code)
				}
			}
			secret := mintMemberLoginToken(t, srv)
			args := map[string]any{"owner": "acme", "repo": "app", "number": 9, "project": "proj"}
			for _, tool := range []string{"pr_merge", "pr_merge_cancel"} {
				if out, isErr, _ := mcpTool(t, srv, secret, tool, args); !isErr {
					t.Fatalf("%s: %v", tool, out)
				}
			}
			if _, ok := srv.bot.MergeJobFor("acme", "app", 9); ok {
				t.Fatal("a refused merge was queued")
			}
			if joined := strings.Join(*calls, " | "); isRESTPullMerge(joined) {
				t.Fatalf("a refused merge reached GitHub: %s", joined)
			}
			evs, err := srv.audit.ReadDay(time.Now())
			if err != nil {
				t.Fatal(err)
			}
			refused := map[string]bool{}
			for _, ev := range evs {
				if !ev.OK {
					refused[ev.Action] = true
				}
			}
			if !refused[audit.ActionPRMerge] || !refused[audit.ActionPRMergeCancel] {
				t.Fatalf("refusals are not in the audit log: %v", refused)
			}
		})
	}
}

// Closing follows the role in the same way, also through the issue tool, because
// `gh issue close` closes a pull request when it gets the number of one.
func TestClosePRFollowsRoleOnProject(t *testing.T) {
	for role, may := range map[string]bool{"operator": false, "investigator": false, "builder": true} {
		t.Run(role, func(t *testing.T) {
			srv, cfg, calls := userMCPWriteServer(t)
			if err := cfg.SetProjectCapabilityByUser("proj", "member-1", role); err != nil {
				t.Fatal(err)
			}
			run := srv.ghRunner
			srv.ghRunner = func(ctx context.Context, dir, name string, args ...string) ([]byte, error) {
				switch joined := strings.Join(args, " "); {
				case strings.HasPrefix(joined, "issue view 9 "):
					return []byte(`{"number":9,"url":"https://github.com/acme/app/pull/9","title":"T","state":"OPEN"}`), nil
				case strings.HasPrefix(joined, "issue view 8 "):
					return nil, errors.New("no answer")
				}
				return run(ctx, dir, name, args...)
			}
			web := webAPIAs(t, srv, "member-1", config.WebRoleMember)
			secret := mintMemberLoginToken(t, srv)
			issue := map[string]any{"owner": "acme", "repo": "app", "body": "hello issue"}
			if may {
				web.post(t, "/prs/acme/app/9/close", map[string]any{"project": "proj"}).want(t, 200)
				if joined := strings.Join(*calls, " | "); !strings.Contains(joined, "pr close 9") {
					t.Fatalf("calls=%s", joined)
				}
				return
			}
			for path, body := range map[string]map[string]any{
				"/prs/acme/app/9/close":         {"project": "proj"},
				"/projects/proj/issues/9/close": issue,
			} {
				got := web.post(t, path, body)
				if got.code < 400 || !strings.Contains(got.raw, "not allowed to close pull requests") {
					t.Fatalf("%s: status=%d body=%s", path, got.code, got.raw)
				}
			}
			// An issue that cannot be read could be a pull request.
			if got := web.post(t, "/projects/proj/issues/8/close", issue); got.code < 400 {
				t.Fatalf("unread issue: status=%d", got.code)
			}
			for tool, args := range map[string]map[string]any{
				"pr_close":    {"owner": "acme", "repo": "app", "number": 9, "project": "proj"},
				"issue_close": {"owner": "acme", "repo": "app", "number": 9, "project": "proj", "body": "hello issue"},
			} {
				if out, isErr, _ := mcpTool(t, srv, secret, tool, args); !isErr {
					t.Fatalf("%s: %v", tool, out)
				}
			}
			joined := strings.Join(*calls, " | ")
			for _, write := range []string{"pr close", "issue close", "issue comment"} {
				if strings.Contains(joined, write) {
					t.Fatalf("a refused close reached GitHub: %s", joined)
				}
			}
			evs, err := srv.audit.ReadDay(time.Now())
			if err != nil {
				t.Fatal(err)
			}
			refused := map[string]bool{}
			for _, ev := range evs {
				if !ev.OK {
					refused[ev.Action] = true
				}
			}
			if !refused[audit.ActionPRClose] || !refused[audit.ActionIssueClose] {
				t.Fatalf("refusals are not in the audit log: %v", refused)
			}
			// A real issue still closes.
			web.post(t, "/projects/proj/issues/7/close", issue).want(t, 200)
		})
	}
}

func TestUserMCPAddressCIStartsWebNative(t *testing.T) {
	srv, b := addressEnabledServer(t)
	t.Cleanup(func() { bot.WaitIdleForTest(b, 5*time.Second) })
	enableUserMCP(t, srv.cfg)
	secret := mintMemberLoginToken(t, srv)
	out, isErr, w := mcpTool(t, srv, secret, "pr_address_ci", map[string]any{
		"owner": "acme", "repo": "app", "number": 9, "project": "proj",
	})
	if w.Code != http.StatusOK || isErr {
		t.Fatalf("pr_address_ci status=%d err=%v body=%s out=%v", w.Code, isErr, w.Body.String(), out)
	}
	id, _ := out["sessionId"].(string)
	if !gitworktree.IsWebUnitID(id) {
		t.Fatalf("sessionId=%q want web-native w_*", id)
	}
}

func TestUserMCPPRAuditSource(t *testing.T) {
	srv, _, _ := userMCPWriteServer(t)
	secret := mintMemberLoginToken(t, srv)
	_, isErr, w := mcpTool(t, srv, secret, "pr_close", map[string]any{
		"owner": "acme", "repo": "app", "number": 9, "project": "proj",
	})
	if w.Code != http.StatusOK || isErr {
		t.Fatalf("pr_close status=%d err=%v body=%s", w.Code, isErr, w.Body.String())
	}
	evs, err := srv.audit.ReadDay(time.Now())
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, ev := range evs {
		if ev.Action != audit.ActionPRClose || !ev.OK {
			continue
		}
		if ev.Detail["source"] != "user-mcp" {
			t.Fatalf("audit source=%v", ev.Detail["source"])
		}
		found = true
		break
	}
	if !found {
		t.Fatalf("missing pr.close audit: %+v", evs)
	}
}
