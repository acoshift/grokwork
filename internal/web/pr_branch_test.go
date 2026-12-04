package web

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/acoshift/grokwork/internal/audit"
	"github.com/acoshift/grokwork/internal/bot"
	"github.com/acoshift/grokwork/internal/config"
	"github.com/acoshift/grokwork/internal/ghpr"
	"github.com/acoshift/grokwork/internal/sessionstore"
)

const (
	branchHead = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	branchBase = "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
	branchNode = "PR_kwDOAtest"
)

func TestPRBranchActionsFollowMergeStatus(t *testing.T) {
	srv, _ := addressEnabledServer(t)
	srv.cfg.WebAuth.Features.GitHubWrites = true
	sid, _, err := srv.LoginAs("member-1", "M", config.WebRoleMember)
	if err != nil {
		t.Fatal(err)
	}
	installBranchView(t, srv, "OPEN", "feat")

	rememberBranch(t, srv, "DIRTY", "CONFLICTING")
	body := getPageBody(t, srv, sid, "/prs/acme/app/9?project=proj")
	if !strings.Contains(body, `id="btn-resolve-conflicts"`) {
		t.Fatal("conflicting PR must offer Resolve conflicts")
	}
	if strings.Contains(body, `id="btn-update-branch"`) {
		t.Fatal("conflicting PR must not offer Update branch")
	}
	if !strings.Contains(body, `id="live-pr-branch"`) || !strings.Contains(body, `/partials/prs/acme/app/9/branch?project=proj`) {
		t.Fatal("branch actions must refresh with the merge status")
	}

	part := getPageBody(t, srv, sid, "/partials/prs/acme/app/9/branch?project=proj")
	if !strings.Contains(part, `id="btn-resolve-conflicts"`) {
		t.Fatal("branch partial missing the resolve button")
	}
	for _, banned := range []string{`id="page-pr-detail"`, "<nav", "sse-status"} {
		if strings.Contains(part, banned) {
			t.Fatalf("branch partial contains %q", banned)
		}
	}

	rememberBranch(t, srv, "BEHIND", "MERGEABLE")
	body = getPageBody(t, srv, sid, "/prs/acme/app/9?project=proj")
	if !strings.Contains(body, `id="btn-update-branch"`) || !strings.Contains(body, `id="update-method"`) {
		t.Fatal("behind PR must offer merge or rebase")
	}
	if !strings.Contains(body, `data-confirm-select="method"`) {
		t.Fatal("update confirm must let the user pick merge or rebase")
	}
	if !strings.Contains(body, `value="merge"`) || !strings.Contains(body, `value="rebase"`) {
		t.Fatal("method choices missing")
	}
	if strings.Contains(body, `id="btn-resolve-conflicts"`) {
		t.Fatal("behind PR must not offer Resolve conflicts")
	}

	rememberBranch(t, srv, "CLEAN", "MERGEABLE")
	body = getPageBody(t, srv, sid, "/prs/acme/app/9?project=proj")
	if strings.Contains(body, `id="btn-resolve-conflicts"`) || strings.Contains(body, `id="btn-update-branch"`) {
		t.Fatal("clean PR must not offer branch actions")
	}

	installBranchView(t, srv, "CLOSED", "feat")
	rememberBranch(t, srv, "DIRTY", "CONFLICTING")
	body = getPageBody(t, srv, sid, "/prs/acme/app/9?project=proj")
	if strings.Contains(body, `id="btn-resolve-conflicts"`) || strings.Contains(body, `id="btn-update-branch"`) {
		t.Fatal("closed PR must not offer branch actions")
	}
}

func TestPRBranchUpdateHiddenWithoutGitHubWrites(t *testing.T) {
	srv, cfg, _ := fixEnabledServer(t)
	cfg.WebAuth.Features.GitHubWrites = true
	cfg.WebAuth.Features.StartSessions = true
	if err := cfg.AddProjectAllowedUser("proj", "member-2"); err != nil {
		t.Fatal(err)
	}
	if err := cfg.SetProjectCapabilityByUser("proj", "member-2", "investigator"); err != nil {
		t.Fatal(err)
	}
	installBranchView(t, srv, "OPEN", "feat")
	rememberBranch(t, srv, "BEHIND", "MERGEABLE")
	sid, _, err := srv.LoginAs("member-2", "M2", config.WebRoleMember)
	if err != nil {
		t.Fatal(err)
	}
	body := getPageBody(t, srv, sid, "/prs/acme/app/9?project=proj")
	if strings.Contains(body, `id="btn-update-branch"`) {
		t.Fatal("investigator must not see Update branch")
	}
}

func TestPRResolveConflictsStartsNewSession(t *testing.T) {
	srv, b := addressEnabledServer(t)
	t.Cleanup(func() { bot.WaitIdleForTest(b, 5*time.Second) })
	existing := sessionstore.Entry{Project: "proj", Goal: "older"}
	existing.UpsertPR(sessionstore.TrackedPR{Owner: "acme", Repo: "app", Number: 9, State: "OPEN", HeadRef: "feat"})
	if err := srv.sessions.Set("already", existing); err != nil {
		t.Fatal(err)
	}
	sid, csrf, err := srv.LoginAs("member-1", "M", config.WebRoleMember)
	if err != nil {
		t.Fatal(err)
	}
	w := postFix(t, srv, "/prs/acme/app/9/resolve-conflicts", sid, csrf, mapValues("project", "proj"))
	loc := w.Header().Get("Location")
	if !strings.HasPrefix(loc, "/sessions/w_") {
		t.Fatalf("loc=%q status=%d body=%s", loc, w.Code, w.Body.String())
	}
	if strings.Contains(loc, "already") {
		t.Fatalf("reused existing session: %s", loc)
	}
	id := webUnitFromLocation(t, loc)
	e, ok := srv.sessions.Get(id)
	if !ok || len(e.PRs) != 1 || e.PRs[0].Number != 9 || e.PRs[0].HeadRef != "feat" {
		t.Fatalf("bind=%+v ok=%v", e, ok)
	}
	if !strings.Contains(e.Goal, "Resolve conflicts") {
		t.Fatalf("goal=%q", e.Goal)
	}
	assertAuditAction(t, srv, audit.ActionSessionStart, true)
}

func TestPRResolveConflictsRefusesProtectedHead(t *testing.T) {
	srv, b := addressEnabledServer(t)
	t.Cleanup(func() { bot.WaitIdleForTest(b, 5*time.Second) })
	installBranchView(t, srv, "OPEN", "main")
	sid, csrf, err := srv.LoginAs("member-1", "M", config.WebRoleMember)
	if err != nil {
		t.Fatal(err)
	}
	w := postFix(t, srv, "/prs/acme/app/9/resolve-conflicts", sid, csrf, mapValues("project", "proj"))
	assertRedirectErr(t, w, "/prs/acme/app/9", "protected")
	assertAuditAction(t, srv, audit.ActionSessionStart, false)
}

func TestPRUpdateBranchMerge(t *testing.T) {
	srv, b := addressEnabledServer(t)
	t.Cleanup(func() { bot.WaitIdleForTest(b, 5*time.Second) })
	srv.cfg.WebAuth.Features.GitHubWrites = true
	var mu sync.Mutex
	var calls []string
	installBranchViewCalls(t, srv, "OPEN", "feat", &mu, &calls)
	rememberBranch(t, srv, "BEHIND", "MERGEABLE")
	sid, csrf, err := srv.LoginAs("member-1", "M", config.WebRoleMember)
	if err != nil {
		t.Fatal(err)
	}
	w := postFix(t, srv, "/prs/acme/app/9/update-branch", sid, csrf, mapValues(
		"project", "proj", "method", "rebase", "expected_head", branchHead,
	))
	if w.Code != http.StatusFound && w.Code != http.StatusSeeOther {
		t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
	}
	loc := w.Header().Get("Location")
	u, err := url.Parse(loc)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(u.Query().Get("ok"), "Updated branch (rebase)") {
		t.Fatalf("loc=%s", loc)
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
	assertAuditAction(t, srv, audit.ActionPRUpdateBranch, true)
}

func TestPRUpdateBranchRefusesConflictAndMovedHead(t *testing.T) {
	srv, _ := addressEnabledServer(t)
	srv.cfg.WebAuth.Features.GitHubWrites = true
	var mu sync.Mutex
	var calls []string
	installBranchViewCalls(t, srv, "OPEN", "feat", &mu, &calls)
	rememberBranch(t, srv, "DIRTY", "CONFLICTING")
	sid, csrf, err := srv.LoginAs("member-1", "M", config.WebRoleMember)
	if err != nil {
		t.Fatal(err)
	}
	w := postFix(t, srv, "/prs/acme/app/9/update-branch", sid, csrf, mapValues(
		"project", "proj", "method", "merge", "expected_head", branchHead,
	))
	assertRedirectErr(t, w, "/prs/acme/app/9", "Resolve conflicts")
	mu.Lock()
	for _, c := range calls {
		if strings.Contains(c, "graphql") {
			t.Fatalf("mutation ran on a conflict: %s", c)
		}
	}
	mu.Unlock()

	rememberBranch(t, srv, "BEHIND", "MERGEABLE")
	w = postFix(t, srv, "/prs/acme/app/9/update-branch", sid, csrf, mapValues(
		"project", "proj", "method", "merge", "expected_head", "cccccccccccccccccccccccccccccccccccccccc",
	))
	assertRedirectErr(t, w, "/prs/acme/app/9", "moved")
}

func TestPRUpdateBranchCapabilityAndFeature(t *testing.T) {
	srv, _, _ := authOnServer(t)
	sid, csrf, err := srv.LoginAs("member-1", "M", config.WebRoleMember)
	if err != nil {
		t.Fatal(err)
	}
	w := postFix(t, srv, "/prs/acme/app/9/update-branch", sid, csrf, mapValues("project", "proj", "method", "merge"))
	if w.Code != http.StatusNotFound {
		t.Fatalf("feature off status=%d", w.Code)
	}

	srv, cfg, _ := fixEnabledServer(t)
	cfg.WebAuth.Features.GitHubWrites = true
	if err := cfg.AddProjectAllowedUser("proj", "member-2"); err != nil {
		t.Fatal(err)
	}
	if err := cfg.SetProjectCapabilityByUser("proj", "member-2", "investigator"); err != nil {
		t.Fatal(err)
	}
	installBranchView(t, srv, "OPEN", "feat")
	sid, csrf, err = srv.LoginAs("member-2", "M2", config.WebRoleMember)
	if err != nil {
		t.Fatal(err)
	}
	w = postFix(t, srv, "/prs/acme/app/9/update-branch", sid, csrf, mapValues("project", "proj", "method", "merge"))
	if w.Code != http.StatusForbidden {
		t.Fatalf("investigator status=%d body=%s", w.Code, w.Body.String())
	}
	assertAuditAction(t, srv, audit.ActionPRUpdateBranch, false)

	sid, _, err = srv.LoginAs("member-1", "M", config.WebRoleMember)
	if err != nil {
		t.Fatal(err)
	}
	w = postFix(t, srv, "/prs/acme/app/9/update-branch", sid, "bad", mapValues("project", "proj", "method", "merge"))
	if w.Code != http.StatusForbidden {
		t.Fatalf("csrf status=%d", w.Code)
	}
}

func TestPRResolveConflictsFeatureOff(t *testing.T) {
	srv, _, _ := authOnServer(t)
	sid, csrf, err := srv.LoginAs("member-1", "M", config.WebRoleMember)
	if err != nil {
		t.Fatal(err)
	}
	w := postFix(t, srv, "/prs/acme/app/9/resolve-conflicts", sid, csrf, mapValues("project", "proj"))
	if w.Code != http.StatusNotFound {
		t.Fatalf("status=%d", w.Code)
	}
}

func rememberBranch(t *testing.T, srv *Server, status, mergeable string) {
	t.Helper()
	if !srv.bot.RememberMergeStatus("acme", "app", 9, ghpr.MergeStatus{
		HeadSHA: branchHead, BaseTip: branchBase,
		Mergeable: mergeable, MergeStateStatus: status,
	}, branchHead, branchBase) {
		t.Fatal("remember")
	}
}

func installBranchView(t *testing.T, srv *Server, state, headName string) {
	t.Helper()
	installBranchViewCalls(t, srv, state, headName, nil, nil)
}

func installBranchViewCalls(t *testing.T, srv *Server, state, headName string, mu *sync.Mutex, calls *[]string) {
	t.Helper()
	view := fmt.Sprintf(`{"number":9,"url":"https://github.com/acme/app/pull/9","title":"Ship","state":%q,"isDraft":false,"reviewDecision":"","headRefOid":%q,"headRefName":%q,"baseRefName":"main","baseRefOid":%q,"body":"b","author":{"login":"z"},"additions":1,"deletions":0,"changedFiles":1,"comments":[],"id":%q}`,
		state, branchHead, headName, branchBase, branchNode)
	srv.ghRunner = func(ctx context.Context, dir, name string, args ...string) ([]byte, error) {
		joined := name + " " + strings.Join(args, " ")
		if mu != nil && calls != nil {
			mu.Lock()
			*calls = append(*calls, joined)
			mu.Unlock()
		}
		if strings.Contains(joined, "api graphql") {
			return []byte(`{"data":{"updatePullRequestBranch":{"pullRequest":{"url":"https://github.com/acme/app/pull/9"}}}}`), nil
		}
		if strings.Contains(joined, "pr view") {
			return []byte(view), nil
		}
		return []byte("{}"), nil
	}
}

func mapValues(kv ...string) url.Values {
	if len(kv)%2 != 0 {
		panic("odd mapValues")
	}
	out := url.Values{}
	for i := 0; i < len(kv); i += 2 {
		out.Set(kv[i], kv[i+1])
	}
	return out
}
