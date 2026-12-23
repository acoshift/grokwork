package web

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/acoshift/grokwork/internal/audit"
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

func TestFeatureOffRejectsWrites(t *testing.T) {
	srv, _, _ := authOnServer(t) // features default false
	sid, csrf, err := srv.LoginAs("admin-1", "A", config.WebRoleAdmin)
	if err != nil {
		t.Fatal(err)
	}
	form := url.Values{"body": {"x"}, "owner": {"a"}, "repo": {"b"}, "csrf": {csrf}}
	req := httptest.NewRequest(http.MethodPost, "/projects/proj/issues/1/comments", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.AddCookie(&http.Cookie{Name: sessionCookieName, Value: sid})
	w := httptest.NewRecorder()
	srv.Handler().ServeHTTP(w, req)
	if w.Code != http.StatusNotFound {
		t.Fatalf("status=%d want 404 feature off", w.Code)
	}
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

func TestIssueCommentOnBehalfOfLinked(t *testing.T) {
	srv, _, bodies := captureCommentBodies(t)
	linkGitHubIdentity(t, srv, "member-1", "999", "member-gh")
	sid, csrf, err := srv.LoginAs("member-1", "M", config.WebRoleMember)
	if err != nil {
		t.Fatal(err)
	}
	form := url.Values{
		"body": {"hello issue"}, "owner": {"acme"}, "repo": {"app"}, "csrf": {csrf},
	}
	req := httptest.NewRequest(http.MethodPost, "/projects/proj/issues/7/comments", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.AddCookie(&http.Cookie{Name: sessionCookieName, Value: sid})
	w := httptest.NewRecorder()
	srv.Handler().ServeHTTP(w, req)
	if w.Code != http.StatusFound && w.Code != http.StatusSeeOther {
		t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
	}
	if len(*bodies) != 1 {
		t.Fatalf("bodies=%v", *bodies)
	}
	got := (*bodies)[0]
	if !strings.HasPrefix(got, "On behalf of @member-gh (M):\n\n") {
		t.Fatalf("want On behalf of prefix, got:\n%s", got)
	}
	if strings.Contains(got, "Discord") || strings.Contains(got, "member-1") {
		t.Fatalf("must not include Discord id:\n%s", got)
	}
	if !strings.HasSuffix(got, "hello issue") {
		t.Fatalf("body lost:\n%s", got)
	}
}

func TestIssueCommentUnlinkedUnchanged(t *testing.T) {
	srv, _, bodies := captureCommentBodies(t)
	sid, csrf, err := srv.LoginAs("member-1", "M", config.WebRoleMember)
	if err != nil {
		t.Fatal(err)
	}
	form := url.Values{
		"body": {"raw only"}, "owner": {"acme"}, "repo": {"app"}, "csrf": {csrf},
	}
	req := httptest.NewRequest(http.MethodPost, "/projects/proj/issues/7/comments", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.AddCookie(&http.Cookie{Name: sessionCookieName, Value: sid})
	w := httptest.NewRecorder()
	srv.Handler().ServeHTTP(w, req)
	if w.Code != http.StatusFound && w.Code != http.StatusSeeOther {
		t.Fatalf("status=%d", w.Code)
	}
	if len(*bodies) != 1 || (*bodies)[0] != "raw only" {
		t.Fatalf("bodies=%v", *bodies)
	}
	if strings.Contains((*bodies)[0], "On behalf of") {
		t.Fatal("an account with no linked GitHub login must not get an invented prefix")
	}
}

func TestPRCommentOnBehalfOfLinked(t *testing.T) {
	srv, _, bodies := captureCommentBodies(t)
	linkGitHubIdentity(t, srv, "member-1", "4242", "@mem")
	sid, csrf, err := srv.LoginAs("member-1", "Mem", config.WebRoleMember)
	if err != nil {
		t.Fatal(err)
	}
	form := url.Values{
		"body": {"lgtm"}, "project": {"proj"}, "csrf": {csrf},
	}
	req := httptest.NewRequest(http.MethodPost, "/prs/acme/app/9/comments", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.AddCookie(&http.Cookie{Name: sessionCookieName, Value: sid})
	w := httptest.NewRecorder()
	srv.Handler().ServeHTTP(w, req)
	if w.Code != http.StatusFound && w.Code != http.StatusSeeOther {
		t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
	}
	if len(*bodies) != 1 {
		t.Fatalf("bodies=%v", *bodies)
	}
	got := (*bodies)[0]
	if !strings.HasPrefix(got, "On behalf of @mem (Mem):\n\n") {
		t.Fatalf("prefix:\n%s", got)
	}
	if strings.Contains(got, "Discord") || strings.Contains(got, "member-1") {
		t.Fatalf("must not include Discord id:\n%s", got)
	}
	if !strings.HasSuffix(got, "lgtm") {
		t.Fatalf("body:\n%s", got)
	}
}

func TestIssueCloseCommentOnBehalfOfLinked(t *testing.T) {
	srv, _, bodies := captureCommentBodies(t)
	linkGitHubIdentity(t, srv, "member-1", "77", "closer")
	sid, csrf, err := srv.LoginAs("member-1", "M", config.WebRoleMember)
	if err != nil {
		t.Fatal(err)
	}
	form := url.Values{
		"body": {"done here"}, "owner": {"acme"}, "repo": {"app"}, "csrf": {csrf},
	}
	req := httptest.NewRequest(http.MethodPost, "/projects/proj/issues/7/close", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.AddCookie(&http.Cookie{Name: sessionCookieName, Value: sid})
	w := httptest.NewRecorder()
	srv.Handler().ServeHTTP(w, req)
	if w.Code != http.StatusFound && w.Code != http.StatusSeeOther {
		t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
	}
	if len(*bodies) != 1 {
		t.Fatalf("bodies=%v (close posts one comment)", *bodies)
	}
	if !strings.HasPrefix((*bodies)[0], "On behalf of @closer") {
		t.Fatalf("close comment body:\n%s", (*bodies)[0])
	}
}

func TestMemberCommentAndClose(t *testing.T) {
	srv, _, calls := writeEnabledServer(t)
	sid, csrf, err := srv.LoginAs("member-1", "M", config.WebRoleMember)
	if err != nil {
		t.Fatal(err)
	}
	// Issue comment
	form := url.Values{
		"body": {"hello issue"}, "owner": {"acme"}, "repo": {"app"}, "csrf": {csrf},
	}
	req := httptest.NewRequest(http.MethodPost, "/projects/proj/issues/7/comments", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.AddCookie(&http.Cookie{Name: sessionCookieName, Value: sid})
	w := httptest.NewRecorder()
	srv.Handler().ServeHTTP(w, req)
	if w.Code != http.StatusFound && w.Code != http.StatusSeeOther {
		t.Fatalf("comment status=%d body=%s", w.Code, w.Body.String())
	}
	if len(*calls) == 0 || !strings.Contains((*calls)[0], "issue comment") {
		t.Fatalf("calls=%v", *calls)
	}
	// Issue close with comment
	*calls = nil
	form = url.Values{
		"body": {"hello issue"}, "owner": {"acme"}, "repo": {"app"}, "csrf": {csrf},
	}
	req = httptest.NewRequest(http.MethodPost, "/projects/proj/issues/7/close", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.AddCookie(&http.Cookie{Name: sessionCookieName, Value: sid})
	w = httptest.NewRecorder()
	srv.Handler().ServeHTTP(w, req)
	if w.Code != http.StatusFound && w.Code != http.StatusSeeOther {
		t.Fatalf("issue close status=%d body=%s", w.Code, w.Body.String())
	}
	if len(*calls) != 2 ||
		!strings.Contains((*calls)[0], "issue comment") ||
		!strings.Contains((*calls)[1], "issue close") {
		t.Fatalf("issue close calls=%v", *calls)
	}
	// PR close
	form = url.Values{"project": {"proj"}, "csrf": {csrf}}
	req = httptest.NewRequest(http.MethodPost, "/prs/acme/app/9/close", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.AddCookie(&http.Cookie{Name: sessionCookieName, Value: sid})
	w = httptest.NewRecorder()
	srv.Handler().ServeHTTP(w, req)
	if w.Code != http.StatusFound && w.Code != http.StatusSeeOther {
		t.Fatalf("close status=%d", w.Code)
	}
	// Audit
	evs, err := srv.audit.ReadDay(time.Now())
	if err != nil {
		t.Fatal(err)
	}
	var sawComment, sawIssueClose, sawPRClose bool
	for _, ev := range evs {
		if ev.Action == audit.ActionIssueComment && ev.OK && ev.Actor == "member-1" {
			sawComment = true
		}
		if ev.Action == audit.ActionIssueClose && ev.OK && ev.Actor == "member-1" {
			sawIssueClose = true
		}
		if ev.Action == audit.ActionPRClose && ev.OK {
			sawPRClose = true
		}
	}
	if !sawComment || !sawIssueClose || !sawPRClose {
		t.Fatalf("audit missing: %+v", evs)
	}
}

func TestIssueCloseRequiresBody(t *testing.T) {
	srv, _, calls := writeEnabledServer(t)
	sid, csrf, err := srv.LoginAs("member-1", "M", config.WebRoleMember)
	if err != nil {
		t.Fatal(err)
	}
	form := url.Values{
		"body": {"  "}, "owner": {"acme"}, "repo": {"app"}, "csrf": {csrf},
	}
	req := httptest.NewRequest(http.MethodPost, "/projects/proj/issues/7/close", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.AddCookie(&http.Cookie{Name: sessionCookieName, Value: sid})
	w := httptest.NewRecorder()
	srv.Handler().ServeHTTP(w, req)
	if w.Code != http.StatusFound && w.Code != http.StatusSeeOther {
		t.Fatalf("status=%d", w.Code)
	}
	loc := w.Header().Get("Location")
	if !strings.Contains(loc, "err=") {
		t.Fatalf("Location=%q want err", loc)
	}
	if len(*calls) > 0 {
		t.Fatalf("gh should not run: %v", *calls)
	}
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

func TestMemberCanMerge(t *testing.T) {
	srv, _, calls := writeEnabledServer(t)
	sid, csrf, err := srv.LoginAs("member-1", "M", config.WebRoleMember)
	if err != nil {
		t.Fatal(err)
	}
	form := url.Values{"project": {"proj"}, "csrf": {csrf}, "method": {"squash"}}
	req := httptest.NewRequest(http.MethodPost, "/prs/acme/app/9/merge", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.AddCookie(&http.Cookie{Name: sessionCookieName, Value: sid})
	w := httptest.NewRecorder()
	srv.Handler().ServeHTTP(w, req)
	if w.Code != http.StatusFound && w.Code != http.StatusSeeOther {
		t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
	}
	if !strings.Contains(w.Header().Get("Location"), "Merging") {
		t.Fatalf("Location=%q want Merging", w.Header().Get("Location"))
	}
	job := waitMergeJob(t, srv)
	if job.Status != bot.MergeJobMerged {
		t.Fatalf("job=%+v", job)
	}
	joined := strings.Join(*calls, " | ")
	if !isRESTPullMerge(joined) || !strings.Contains(joined, "merge_method=squash") {
		t.Fatalf("calls=%v", *calls)
	}
}

func TestMergeFlashClosesOnSuccess(t *testing.T) {
	srv, _, _ := writeEnabledServer(t)
	sid, csrf, err := srv.LoginAs("admin-1", "A", config.WebRoleAdmin)
	if err != nil {
		t.Fatal(err)
	}
	form := url.Values{"project": {"proj"}, "csrf": {csrf}, "method": {"squash"}}
	req := httptest.NewRequest(http.MethodPost, "/prs/acme/app/9/merge", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.AddCookie(&http.Cookie{Name: sessionCookieName, Value: sid})
	w := httptest.NewRecorder()
	srv.Handler().ServeHTTP(w, req)
	loc := w.Header().Get("Location")
	if !strings.Contains(loc, "Merging") {
		t.Fatalf("Location=%q want Merging flash", loc)
	}
	job := waitMergeJob(t, srv)
	if job.Status != bot.MergeJobMerged {
		t.Fatalf("job=%+v", job)
	}
	flashURL := "/prs/acme/app/9?project=proj&ok=" + url.QueryEscape("Merging — Waiting for checks")
	req = httptest.NewRequest(http.MethodGet, flashURL, nil)
	req.AddCookie(&http.Cookie{Name: sessionCookieName, Value: sid})
	w = httptest.NewRecorder()
	srv.Handler().ServeHTTP(w, req)
	body := w.Body.String()
	if strings.Contains(body, "Merging — Waiting for checks") {
		t.Fatal("success still shows the merging flash")
	}
	req = httptest.NewRequest(http.MethodGet, "/partials/prs/acme/app/9/flash?project=proj&ok="+url.QueryEscape("Merging — Waiting for checks"), nil)
	req.AddCookie(&http.Cookie{Name: sessionCookieName, Value: sid})
	w = httptest.NewRecorder()
	srv.Handler().ServeHTTP(w, req)
	if strings.Contains(w.Body.String(), "Merging") {
		t.Fatalf("flash partial still shows merging: %s", w.Body.String())
	}
}

func TestViewerCannotMerge(t *testing.T) {
	srv, _, _ := writeEnabledServer(t)
	sid, csrf, err := srv.LoginAs("viewer-1", "V", config.WebRoleViewer)
	if err != nil {
		t.Fatal(err)
	}
	form := url.Values{"project": {"proj"}, "csrf": {csrf}, "method": {"squash"}}
	req := httptest.NewRequest(http.MethodPost, "/prs/acme/app/9/merge", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.AddCookie(&http.Cookie{Name: sessionCookieName, Value: sid})
	w := httptest.NewRecorder()
	srv.Handler().ServeHTTP(w, req)
	if w.Code != http.StatusForbidden {
		t.Fatalf("status=%d want 403", w.Code)
	}
}

func TestAdminMergeUpdatesSessions(t *testing.T) {
	srv, _, calls := writeEnabledServer(t)
	// Two sessions tracking the PR
	pr := sessionstore.TrackedPR{
		URL: "https://github.com/acme/app/pull/9", Number: 9, State: "OPEN",
		Owner: "acme", Repo: "app",
	}
	_ = srv.sessions.Set("th-a", sessionstore.Entry{Project: "proj", PRs: []sessionstore.TrackedPR{pr}})
	_ = srv.sessions.Set("th-b", sessionstore.Entry{Project: "proj", PRs: []sessionstore.TrackedPR{pr}})

	sid, csrf, err := srv.LoginAs("admin-1", "A", config.WebRoleAdmin)
	if err != nil {
		t.Fatal(err)
	}
	form := url.Values{"project": {"proj"}, "csrf": {csrf}, "method": {"squash"}}
	req := httptest.NewRequest(http.MethodPost, "/prs/acme/app/9/merge", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.AddCookie(&http.Cookie{Name: sessionCookieName, Value: sid})
	w := httptest.NewRecorder()
	srv.Handler().ServeHTTP(w, req)
	if w.Code != http.StatusFound && w.Code != http.StatusSeeOther {
		t.Fatalf("merge status=%d body=%s", w.Code, w.Body.String())
	}
	job := waitMergeJob(t, srv)
	if job.Status != bot.MergeJobMerged {
		t.Fatalf("job=%+v", job)
	}
	joined := strings.Join(*calls, " | ")
	if !isRESTPullMerge(joined) || !strings.Contains(joined, "merge_method=squash") {
		t.Fatalf("calls=%v", *calls)
	}
	// Sessions updated or cleaned
	for _, id := range []string{"th-a", "th-b"} {
		if e, ok := srv.sessions.Get(id); ok {
			e.NormalizePRs()
			if e.PRs[0].State != "MERGED" {
				t.Fatalf("%s state=%s", id, e.PRs[0].State)
			}
		}
	}
	evs, _ := srv.audit.ReadDay(time.Now())
	found := false
	for _, ev := range evs {
		if ev.Action == audit.ActionPRMerge && ev.OK && ev.Actor == "admin-1" {
			found = true
		}
	}
	if !found {
		t.Fatalf("no merge audit: %+v", evs)
	}
}

func TestMergePreflightConflict(t *testing.T) {
	srv, _, calls := writeEnabledServer(t)
	seedTrackedMerge(t, srv, "DIRTY", "CONFLICTING", "✓ 1", "OPEN", false)
	var (
		mu       sync.Mutex
		conflict int
	)
	bot.SetMergeFixHooksForTest(srv.bot, nil, func(bot.MergeJob) (string, error) {
		mu.Lock()
		conflict++
		mu.Unlock()
		return "w_conflict_fix", nil
	})
	srv.ghRunner = func(ctx context.Context, dir, name string, args ...string) ([]byte, error) {
		joined := strings.Join(args, " ")
		mu.Lock()
		*calls = append(*calls, joined)
		mu.Unlock()
		if strings.Contains(joined, "pr view") {
			return []byte(`{"number":9,"url":"https://github.com/acme/app/pull/9","title":"T","state":"OPEN","isDraft":false,"headRefOid":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","headRefName":"f","baseRefName":"main","body":"","author":{"login":"z"}}`), nil
		}
		if strings.Contains(joined, "pr checks") {
			return []byte(`[{"name":"ci","state":"SUCCESS","bucket":"pass"}]`), nil
		}
		if isRESTPullMerge(joined) {
			t.Errorf("conflicted PR must not merge yet: %s", joined)
		}
		return nil, nil
	}
	sid, csrf, err := srv.LoginAs("admin-1", "A", config.WebRoleAdmin)
	if err != nil {
		t.Fatal(err)
	}
	form := url.Values{"project": {"proj"}, "csrf": {csrf}}
	req := httptest.NewRequest(http.MethodPost, "/prs/acme/app/9/merge", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.AddCookie(&http.Cookie{Name: sessionCookieName, Value: sid})
	w := httptest.NewRecorder()
	srv.Handler().ServeHTTP(w, req)
	if w.Code != http.StatusFound && w.Code != http.StatusSeeOther {
		t.Fatalf("status=%d", w.Code)
	}
	loc := w.Header().Get("Location")
	if strings.Contains(loc, "err=") {
		t.Fatalf("Location=%q want merging, not an immediate refusal", loc)
	}
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		mu.Lock()
		n := conflict
		mu.Unlock()
		if n > 0 {
			job, _ := srv.bot.MergeJobFor("acme", "app", 9)
			if !job.Active() {
				t.Fatalf("job finished while still conflicted: %+v", job)
			}
			return
		}
		time.Sleep(15 * time.Millisecond)
	}
	t.Fatal("conflict did not start a fix session")
}

func TestMergeConflictShowsMergingState(t *testing.T) {
	srv, _, _ := writeEnabledServer(t)
	seedTrackedMerge(t, srv, "DIRTY", "CONFLICTING", "✓ 1", "OPEN", false)
	started := make(chan struct{}, 1)
	bot.SetMergeFixHooksForTest(srv.bot, nil, func(bot.MergeJob) (string, error) {
		select {
		case started <- struct{}{}:
		default:
		}
		return "w_conflict_fix", nil
	})
	srv.ghRunner = func(ctx context.Context, dir, name string, args ...string) ([]byte, error) {
		joined := strings.Join(args, " ")
		if strings.Contains(joined, "pr view") {
			return []byte(`{"number":9,"url":"https://github.com/acme/app/pull/9","title":"T","state":"OPEN","isDraft":false,"headRefOid":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","headRefName":"f","baseRefName":"main","body":"","author":{"login":"z"}}`), nil
		}
		if strings.Contains(joined, "pr checks") {
			return []byte(`[{"name":"ci","state":"SUCCESS","bucket":"pass"}]`), nil
		}
		return nil, nil
	}
	sid, csrf, err := srv.LoginAs("admin-1", "A", config.WebRoleAdmin)
	if err != nil {
		t.Fatal(err)
	}
	form := url.Values{"project": {"proj"}, "csrf": {csrf}}
	req := httptest.NewRequest(http.MethodPost, "/prs/acme/app/9/merge", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.AddCookie(&http.Cookie{Name: sessionCookieName, Value: sid})
	w := httptest.NewRecorder()
	srv.Handler().ServeHTTP(w, req)
	if w.Code != http.StatusFound && w.Code != http.StatusSeeOther {
		t.Fatalf("status=%d", w.Code)
	}
	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("conflict fix session not started")
	}
	req = httptest.NewRequest(http.MethodGet, "/prs/acme/app/9?project=proj", nil)
	req.AddCookie(&http.Cookie{Name: sessionCookieName, Value: sid})
	w = httptest.NewRecorder()
	srv.Handler().ServeHTTP(w, req)
	body := w.Body.String()
	if !strings.Contains(body, "MERGING") {
		t.Fatalf("missing MERGING badge")
	}
	if !strings.Contains(body, "Resolving conflicts") {
		t.Fatalf("missing conflict phase: %s", body)
	}
	req = httptest.NewRequest(http.MethodGet, "/prs/acme/app/9?project=proj&ok="+url.QueryEscape("Merging — Waiting for checks"), nil)
	req.AddCookie(&http.Cookie{Name: sessionCookieName, Value: sid})
	w = httptest.NewRecorder()
	srv.Handler().ServeHTTP(w, req)
	if !strings.Contains(w.Body.String(), `id="pr-merge-flash"`) || !strings.Contains(w.Body.String(), "Merging — Waiting for checks") {
		t.Fatal("in-progress merge should keep the merging flash")
	}
}

func TestMergeBlockedPreflightShowsAlert(t *testing.T) {
	srv, _, calls := writeEnabledServer(t)
	var mu sync.Mutex
	srv.ghRunner = func(ctx context.Context, dir, name string, args ...string) ([]byte, error) {
		joined := strings.Join(args, " ")
		mu.Lock()
		*calls = append(*calls, joined)
		mu.Unlock()
		if strings.Contains(joined, "pr view") {
			return []byte(`{"number":9,"url":"https://github.com/acme/app/pull/9","title":"T","state":"OPEN","isDraft":false,"headRefOid":"a","headRefName":"f","baseRefName":"main","body":"","author":{"login":"z"}}`), nil
		}
		if strings.Contains(joined, "pr checks") {
			return []byte(`[{"name":"ci","state":"SUCCESS","bucket":"pass"}]`), nil
		}
		if isRESTPullMerge(joined) {
			return nil, &mergeGHError{msg: "gh api --method PUT repos/acme/app/pulls/9/merge -f merge_method=squash: HTTP 405: At least 1 approving review is required by reviewers with write access."}
		}
		t.Errorf("unexpected gh: %s", joined)
		return nil, nil
	}
	sid, csrf, err := srv.LoginAs("admin-1", "A", config.WebRoleAdmin)
	if err != nil {
		t.Fatal(err)
	}
	form := url.Values{"project": {"proj"}, "csrf": {csrf}, "method": {"squash"}}

	req := httptest.NewRequest(http.MethodPost, "/prs/acme/app/9/merge", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("HX-Request", "true")
	req.Header.Set("HX-Boosted", "true")
	req.AddCookie(&http.Cookie{Name: sessionCookieName, Value: sid})
	w := httptest.NewRecorder()
	srv.Handler().ServeHTTP(w, req)
	if w.Code != http.StatusFound && w.Code != http.StatusSeeOther && w.Code != http.StatusNoContent {
		t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
	}
	job := waitMergeJob(t, srv)
	if job.Status != bot.MergeJobFailed {
		t.Fatalf("job=%+v", job)
	}
	if !strings.Contains(strings.ToLower(job.Error), "approving review") {
		t.Fatalf("error=%q want review-required reason", job.Error)
	}
	var merged bool
	mu.Lock()
	for _, c := range *calls {
		if isRESTPullMerge(c) {
			merged = true
		}
	}
	mu.Unlock()
	if !merged {
		t.Fatalf("protection is the merge call's answer: %v", *calls)
	}
}

func TestOfflineMergeGate(t *testing.T) {
	cases := []struct {
		name      string
		status    string
		mergeable string
		checks    string
		state     string
		draft     bool
		attempt   bool
		wantMerge bool
		wantFix   bool
		wantErr   string
	}{
		{name: "behind", status: "BEHIND", mergeable: "MERGEABLE", checks: "✓ 2", state: "OPEN", wantMerge: true},
		{name: "failing", status: "CLEAN", mergeable: "MERGEABLE", checks: "✗ 1", state: "OPEN", wantFix: true},
		{name: "draft", status: "CLEAN", mergeable: "MERGEABLE", state: "OPEN", draft: true, wantErr: "draft"},
		{name: "merged", state: "MERGED", wantErr: "merged"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			srv, _, calls := writeEnabledServer(t)
			seedTrackedMerge(t, srv, tc.status, tc.mergeable, tc.checks, tc.state, tc.draft)
			var (
				mu    sync.Mutex
				fixed int
			)
			bot.SetMergeFixHooksForTest(srv.bot, func(bot.MergeJob) (string, error) {
				mu.Lock()
				fixed++
				mu.Unlock()
				return "w_ci_fix", nil
			}, nil)
			srv.ghRunner = func(ctx context.Context, dir, name string, args ...string) ([]byte, error) {
				joined := strings.Join(args, " ")
				mu.Lock()
				*calls = append(*calls, joined)
				mu.Unlock()
				if strings.Contains(joined, "pr view") {
					state := tc.state
					if state == "" {
						state = "OPEN"
					}
					return []byte(fmt.Sprintf(`{"number":9,"url":"https://github.com/acme/app/pull/9","title":"T","state":%q,"isDraft":%v,"headRefOid":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","headRefName":"f","baseRefName":"main","body":"","author":{"login":"z"}}`, state, tc.draft)), nil
				}
				if strings.Contains(joined, "pr checks") {
					if strings.Contains(tc.checks, "✗") {
						return []byte(`[{"name":"ci","state":"FAILURE","bucket":"fail"}]`), nil
					}
					return []byte(`[{"name":"ci","state":"SUCCESS","bucket":"pass"}]`), nil
				}
				if isRESTPullMerge(joined) {
					return []byte(restMergeOK), nil
				}
				t.Errorf("unexpected gh: %s", joined)
				return nil, nil
			}
			sid, csrf, err := srv.LoginAs("admin-1", "A", config.WebRoleAdmin)
			if err != nil {
				t.Fatal(err)
			}
			form := url.Values{"project": {"proj"}, "csrf": {csrf}, "method": {"squash"}}
			req := httptest.NewRequest(http.MethodPost, "/prs/acme/app/9/merge", strings.NewReader(form.Encode()))
			req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
			req.AddCookie(&http.Cookie{Name: sessionCookieName, Value: sid})
			w := httptest.NewRecorder()
			srv.Handler().ServeHTTP(w, req)
			if tc.wantErr != "" {
				loc := w.Header().Get("Location")
				if !strings.Contains(strings.ToLower(loc), strings.ToLower(tc.wantErr)) {
					t.Fatalf("Location=%q want %s", loc, tc.wantErr)
				}
				return
			}
			if tc.wantFix {
				deadline := time.Now().Add(2 * time.Second)
				for time.Now().Before(deadline) {
					mu.Lock()
					n := fixed
					merged := isRESTPullMerge(strings.Join(*calls, " | "))
					mu.Unlock()
					if merged {
						t.Fatal("failing checks merged")
					}
					if n > 0 {
						return
					}
					time.Sleep(15 * time.Millisecond)
				}
				t.Fatal("failing checks did not start a fix session")
			}
			if tc.wantMerge {
				job := waitMergeJob(t, srv)
				if job.Status != bot.MergeJobMerged {
					t.Fatalf("job=%+v", job)
				}
			}
		})
	}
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

func TestMergeGHErrorShowsAlertWhenStatusClean(t *testing.T) {
	// Status can race (CLEAN then policy rejects); still surface gh's reason.
	srv, _, calls := writeEnabledServer(t)
	var mu sync.Mutex
	srv.ghRunner = func(ctx context.Context, dir, name string, args ...string) ([]byte, error) {
		joined := strings.Join(args, " ")
		mu.Lock()
		*calls = append(*calls, joined)
		mu.Unlock()
		if strings.HasPrefix(joined, "pr view") {
			return []byte(`{
				"number":9,"url":"https://github.com/acme/app/pull/9","title":"T","state":"OPEN",
				"isDraft":false,"reviewDecision":"APPROVED","headRefOid":"a","headRefName":"f",
				"baseRefName":"main","body":"","mergeable":"MERGEABLE","mergeStateStatus":"CLEAN","author":{"login":"z"},
				"additions":0,"deletions":0,"changedFiles":0,"comments":[]
			}`), nil
		}
		if strings.HasPrefix(joined, "pr checks") {
			return []byte(`[{"name":"ci","state":"SUCCESS","bucket":"pass"}]`), nil
		}
		if isRESTPullMerge(joined) {
			return nil, &mergeGHError{msg: "gh api --method PUT repos/acme/app/pulls/9/merge -f merge_method=squash: HTTP 405: At least 1 approving review is required by reviewers with write access."}
		}
		return nil, nil
	}
	sid, csrf, err := srv.LoginAs("admin-1", "A", config.WebRoleAdmin)
	if err != nil {
		t.Fatal(err)
	}
	form := url.Values{"project": {"proj"}, "csrf": {csrf}, "method": {"squash"}}
	req := httptest.NewRequest(http.MethodPost, "/prs/acme/app/9/merge", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("HX-Request", "true")
	req.Header.Set("HX-Boosted", "true")
	req.AddCookie(&http.Cookie{Name: sessionCookieName, Value: sid})
	w := httptest.NewRecorder()
	srv.Handler().ServeHTTP(w, req)
	if w.Code != http.StatusFound && w.Code != http.StatusSeeOther && w.Code != http.StatusNoContent {
		t.Fatalf("status=%d", w.Code)
	}
	job := waitMergeJob(t, srv)
	if job.Status != bot.MergeJobFailed {
		t.Fatalf("job=%+v", job)
	}
	if !strings.Contains(job.Error, "approving review") {
		t.Fatalf("error=%q want gh review-required reason", job.Error)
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

func TestPRDetailMergeErrorOpensAlertMarkup(t *testing.T) {
	srv, _, _ := writeEnabledServer(t)
	sid, _, err := srv.LoginAs("admin-1", "A", config.WebRoleAdmin)
	if err != nil {
		t.Fatal(err)
	}
	q := url.Values{
		"project": {"proj"},
		"err":     {"At least 1 approving review is required by reviewers with write access."},
		"alert":   {"Merge failed"},
	}
	req := httptest.NewRequest(http.MethodGet, "/prs/acme/app/9?"+q.Encode(), nil)
	req.AddCookie(&http.Cookie{Name: sessionCookieName, Value: sid})
	w := httptest.NewRecorder()
	srv.Handler().ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("status=%d", w.Code)
	}
	body := w.Body.String()
	for _, want := range []string{
		`data-app-alert`,
		`data-app-alert-title="Merge failed"`,
		`approving review is required`,
		`presentAppAlerts`,
		`app-alert`, // HX-Trigger listener
		`showAppAlert`,
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("missing %q in body", want)
		}
	}
}

func TestOffCatalogWriteRejected(t *testing.T) {
	srv, _, calls := writeEnabledServer(t)
	sid, csrf, err := srv.LoginAs("member-1", "M", config.WebRoleMember)
	if err != nil {
		t.Fatal(err)
	}
	// evil/other is not in proj catalog (acme/app only)
	form := url.Values{
		"body": {"x"}, "owner": {"evil"}, "repo": {"other"}, "csrf": {csrf},
	}
	req := httptest.NewRequest(http.MethodPost, "/projects/proj/issues/1/comments", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.AddCookie(&http.Cookie{Name: sessionCookieName, Value: sid})
	w := httptest.NewRecorder()
	srv.Handler().ServeHTTP(w, req)
	// redirect with err, or 403
	if w.Code == http.StatusOK {
		t.Fatal("should not succeed")
	}
	// Must not call gh for off-catalog
	for _, c := range *calls {
		if strings.Contains(c, "issue comment") {
			t.Fatalf("gh called for off-catalog write: %s", c)
		}
	}
	// PR path
	form = url.Values{"project": {"proj"}, "csrf": {csrf}}
	req = httptest.NewRequest(http.MethodPost, "/prs/evil/other/1/close", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.AddCookie(&http.Cookie{Name: sessionCookieName, Value: sid})
	w = httptest.NewRecorder()
	srv.Handler().ServeHTTP(w, req)
	for _, c := range *calls {
		if strings.Contains(c, "pr close") {
			t.Fatalf("gh close called off-catalog: %s", c)
		}
	}
}

func TestIssueDetailShowsCommentAndClose(t *testing.T) {
	srv, _, _ := writeEnabledServer(t)
	sid, _, err := srv.LoginAs("member-1", "M", config.WebRoleMember)
	if err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodGet, "/projects/proj/issues/7?owner=acme&repo=app", nil)
	req.AddCookie(&http.Cookie{Name: sessionCookieName, Value: sid})
	w := httptest.NewRecorder()
	srv.Handler().ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
	}
	body := w.Body.String()
	for _, want := range []string{
		`id="issue-comment-form"`,
		`id="btn-issue-close"`,
		`formaction="/projects/proj/issues/7/close"`,
		`data-confirm="Post this comment and close the issue?"`,
		"Post comment",
		"Post comment &amp; close",
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("missing %q in %s", want, body)
		}
	}
}

func TestPRDetailShowsWriteFormsForAdmin(t *testing.T) {
	srv, _, _ := writeEnabledServer(t)
	sid, _, err := srv.LoginAs("admin-1", "A", config.WebRoleAdmin)
	if err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodGet, "/prs/acme/app/9?project=proj", nil)
	req.AddCookie(&http.Cookie{Name: sessionCookieName, Value: sid})
	w := httptest.NewRecorder()
	srv.Handler().ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("status=%d", w.Code)
	}
	body := w.Body.String()
	for _, want := range []string{
		`id="pr-comment-form"`,
		`id="pr-close-form"`,
		`id="pr-merge-form"`,
		`data-confirm="Close this pull request?"`,
		`data-confirm="Merge this pull request?`,
		"squash",
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("missing %q", want)
		}
	}
}

func TestPRDetailShowsWriteFormsForMember(t *testing.T) {
	srv, _, _ := writeEnabledServer(t)
	sid, _, err := srv.LoginAs("member-1", "M", config.WebRoleMember)
	if err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodGet, "/prs/acme/app/9?project=proj", nil)
	req.AddCookie(&http.Cookie{Name: sessionCookieName, Value: sid})
	w := httptest.NewRecorder()
	srv.Handler().ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("status=%d", w.Code)
	}
	body := w.Body.String()
	for _, want := range []string{
		`id="pr-comment-form"`,
		`id="pr-close-form"`,
		`id="pr-merge-form"`,
		`data-confirm="Close this pull request?"`,
		`data-confirm="Merge this pull request?`,
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("missing %q", want)
		}
	}
}

func TestPRDetailHidesWriteFormsForViewer(t *testing.T) {
	srv, _, _ := writeEnabledServer(t)
	sid, _, err := srv.LoginAs("viewer-1", "V", config.WebRoleViewer)
	if err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodGet, "/prs/acme/app/9?project=proj", nil)
	req.AddCookie(&http.Cookie{Name: sessionCookieName, Value: sid})
	w := httptest.NewRecorder()
	srv.Handler().ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("status=%d", w.Code)
	}
	body := w.Body.String()
	for _, hide := range []string{`id="pr-close-form"`, `id="pr-merge-form"`, `id="pr-comment-form"`} {
		if strings.Contains(body, hide) {
			t.Fatalf("viewer should not see %q", hide)
		}
	}
}

func TestPRDetailHidesCloseAndMergeWhenMerged(t *testing.T) {
	srv, _, _ := writeEnabledServer(t)
	srv.ghRunner = func(ctx context.Context, dir, name string, args ...string) ([]byte, error) {
		joined := name + " " + strings.Join(args, " ")
		switch {
		case strings.Contains(joined, "pr view"):
			return []byte(`{
				"number":9,"url":"https://github.com/acme/app/pull/9","title":"T","state":"MERGED",
				"isDraft":false,"reviewDecision":"APPROVED","headRefOid":"a","headRefName":"f",
				"baseRefName":"main","body":"b","mergeable":"UNKNOWN","author":{"login":"z"},
				"additions":1,"deletions":0,"changedFiles":1,"comments":[]
			}`), nil
		case strings.Contains(joined, "pr checks"):
			return []byte(`[{"name":"ci","state":"SUCCESS","bucket":"pass"}]`), nil
		default:
			t.Fatalf("unexpected: %s", joined)
			return nil, nil
		}
	}
	sid, _, err := srv.LoginAs("admin-1", "A", config.WebRoleAdmin)
	if err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodGet, "/prs/acme/app/9?project=proj", nil)
	req.AddCookie(&http.Cookie{Name: sessionCookieName, Value: sid})
	w := httptest.NewRecorder()
	srv.Handler().ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
	}
	body := w.Body.String()
	if !strings.Contains(body, `id="pr-comment-form"`) {
		t.Fatal("comment form should still show on merged PR")
	}
	for _, hide := range []string{`id="pr-close-form"`, `id="pr-merge-form"`} {
		if strings.Contains(body, hide) {
			t.Fatalf("merged PR should not show %q", hide)
		}
	}
}
