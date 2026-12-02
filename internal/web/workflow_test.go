package web

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/acoshift/grokwork/internal/bot"
	"github.com/acoshift/grokwork/internal/clickup"
	"github.com/acoshift/grokwork/internal/config"
	"github.com/acoshift/grokwork/internal/ghpr"
	"github.com/acoshift/grokwork/internal/gitworktree"
	"github.com/acoshift/grokwork/internal/linear"
	"github.com/acoshift/grokwork/internal/reviewstore"
	"github.com/acoshift/grokwork/internal/sessionstore"
)

// assertNavActive checks the top-nav item with the given label has class active
// (server-rendered Is* flag). Layout also has navActiveFor() for hx-boost path sync.
func assertNavActive(t *testing.T, body, label string) {
	t.Helper()
	// class="active">[optional navIcon svg]Label</a>
	needle := `class="active">`
	rest := body
	for {
		i := strings.Index(rest, needle)
		if i < 0 {
			t.Fatalf("nav %q not active", label)
		}
		rest = rest[i+len(needle):]
		j := strings.Index(rest, `</a>`)
		if j < 0 {
			t.Fatalf("nav %q not active", label)
		}
		if strings.HasSuffix(rest[:j], label) {
			return
		}
		rest = rest[j:]
	}
}

func workflowServer(t *testing.T) *Server {
	t.Helper()
	srv, cfg, _ := testServer(t)
	// Project path must be a git root so commits browser / ResolveLocalRepo work
	// (multi-repo folder layouts use child checkouts; single-checkout projects
	// use the project path itself — tests use the latter).
	projPath, ok := cfg.ProjectPath("proj")
	if !ok {
		t.Fatal("proj path missing")
	}
	if err := execGitInit(t, projPath); err != nil {
		t.Fatal(err)
	}
	// Multi-repo catalog for proj
	if err := cfg.SetProjectGitHubRepos("proj", []config.GitHubRepoRef{
		{Owner: "acme", Repo: "app"},
		{Owner: "acme", Repo: "api"},
	}); err != nil {
		t.Fatal(err)
	}
	// Linear on
	if err := cfg.SetProjectLinear("proj", true, "ENG", "lin-key", false); err != nil {
		t.Fatal(err)
	}
	if err := cfg.SetProjectDiscordChannel("proj", "ch"); err != nil {
		t.Fatal(err)
	}
	srv.ghRunner = func(ctx context.Context, dir, name string, args ...string) ([]byte, error) {
		joined := strings.Join(args, " ")
		switch {
		case strings.Contains(joined, "api graphql") && strings.Contains(joined, "closedByPullRequestsReferences"):
			return []byte(`{
				"data":{"repository":{"issue":{"closedByPullRequestsReferences":{"nodes":[
					{"number":9,"title":"Fix fixture bug","url":"https://github.com/acme/app/pull/9","state":"OPEN","isDraft":false,
					 "repository":{"name":"app","owner":{"login":"acme"}}}
				]}}}}
			}`), nil
		case strings.HasPrefix(joined, "issue list"):
			if !strings.Contains(joined, "--repo acme/api") && !strings.Contains(joined, "--repo acme/app") {
				t.Fatalf("issue list missing --repo: %v", args)
			}
			repo := "app"
			if strings.Contains(joined, "acme/api") {
				repo = "api"
			}
			return []byte(`[
				{"number":7,"url":"https://github.com/acme/` + repo + `/issues/7","title":"Fixture bug ` + repo + `","state":"OPEN","author":{"login":"alice"},"labels":[],"body":"body",
				 "closedByPullRequestsReferences":[{"number":9,"url":"https://github.com/acme/` + repo + `/pull/9","repository":{"name":"` + repo + `","owner":{"login":"acme"}}}]}
			]`), nil
		case strings.Contains(joined, "issue view 7"):
			return []byte(`{
				"number":7,"url":"https://github.com/acme/app/issues/7","title":"Fixture bug app",
				"state":"OPEN","author":{"login":"alice"},"labels":[{"name":"bug"}],
				"body":"detail body","comments":[{"author":{"login":"bob"},"body":"note","url":"u"}],
				"closedByPullRequestsReferences":[{"number":9,"url":"https://github.com/acme/app/pull/9","repository":{"name":"app","owner":{"login":"acme"}}}]
			}`), nil
		case strings.HasPrefix(joined, "pr view"):
			return []byte(`{
				"number":9,"url":"https://github.com/acme/app/pull/9","title":"Ship feature",
				"state":"OPEN","isDraft":false,"reviewDecision":"APPROVED","headRefOid":"abc",
				"headRefName":"feat","baseRefName":"main","baseRefOid":"baseabc","body":"pr body",
				"mergeable":"MERGEABLE","mergeStateStatus":"CLEAN","author":{"login":"zoe"},
				"additions":1,"deletions":0,"changedFiles":1,
				"comments":[
					{"author":{"login":"kai"},"body":"needs a changelog entry","url":"https://github.com/acme/app/pull/9#issuecomment-1","createdAt":"2026-07-21T09:30:00Z"},
					{"author":{"login":"zoe"},"body":"added, thanks","url":"https://github.com/acme/app/pull/9#issuecomment-2","createdAt":"2026-07-21T10:00:00Z"}
				]
			}`), nil
		case strings.HasPrefix(joined, "pr checks"):
			return []byte(`[{"name":"ci","state":"SUCCESS","bucket":"pass"}]`), nil
		case strings.HasPrefix(joined, "pr diff"):
			return []byte("diff --git a/foo.go b/foo.go\n--- a/foo.go\n+++ b/foo.go\n@@ -1 +1 @@\n-old\n+new\n"), nil
		case name == "git" && len(args) > 0 && args[0] == "diff" && strings.Contains(joined, "--numstat"):
			return []byte("1\t1\twt.go\x00"), nil
		case name == "git" && len(args) > 0 && args[0] == "diff" && strings.Contains(joined, "--name-status"):
			return []byte("M\x00wt.go\x00"), nil
		case name == "git" && len(args) > 0 && args[0] == "diff":
			return []byte("diff --git a/wt.go b/wt.go\n--- a/wt.go\n+++ b/wt.go\n@@ -1 +1 @@\n-a\n+b\n"), nil
		case name == "git" && len(args) > 0 && args[0] == "merge-base":
			// Session worktree diff resolves merge-base(base, HEAD) before diff.
			return []byte("aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa\n"), nil
		case name == "git" && len(args) > 0 && args[0] == "rev-list":
			// DetectClosestBaseRef scores candidates by ahead-count.
			return []byte("1\n"), nil
		case name == "git" && len(args) > 0 && args[0] == "log":
			return []byte("abcdef0123456789\x1fFixture commit\x1fAlice\x1fa@ex.com\x1f2026-07-20T12:00:00Z\n"), nil
		case name == "git" && len(args) > 0 && args[0] == "rev-parse":
			// DetectClosestBaseRef / PreferOriginRef use --verify --quiet.
			// Only claim origin/main exists so default session base stays stable.
			// Other rev-parse (--verify SHA, etc.) still succeeds for commit pages.
			if strings.Contains(joined, "--verify") && strings.Contains(joined, "--quiet") {
				ref := args[len(args)-1]
				if ref == "origin/main" {
					return []byte(ref + "\n"), nil
				}
				return nil, fmt.Errorf("unknown ref %s", ref)
			}
			return []byte("abcdef0123456789abcdef0123456789abcdef01\n"), nil
		case name == "git" && len(args) > 0 && args[0] == "show" && strings.Contains(joined, "--numstat"):
			return []byte("1\t1\tfoo.go\x00"), nil
		case name == "git" && len(args) > 0 && args[0] == "show" && strings.Contains(joined, "--name-status"):
			return []byte("M\x00foo.go\x00"), nil
		case name == "git" && len(args) > 0 && args[0] == "show":
			// Metadata (-s), stat, or patch.
			for _, a := range args {
				if a == "-s" {
					return []byte("abcdef0123456789abcdef0123456789abcdef01\x1fFixture commit\x1fAlice\x1fa@ex.com\x1f2026-07-20T12:00:00Z\x1fbody note\n"), nil
				}
				if a == "--stat" {
					return []byte(" foo.go | 1 +\n 1 file changed\n"), nil
				}
				if a == "-p" {
					return []byte("diff --git a/foo.go b/foo.go\n--- a/foo.go\n+++ b/foo.go\n@@ -1 +1 @@\n-old\n+new\n"), nil
				}
			}
			return nil, nil
		default:
			t.Fatalf("unexpected gh/git %s %v", name, args)
			return nil, nil
		}
	}
	srv.linearNew = func(apiKey string) *linear.Client {
		c := linear.New(apiKey)
		// RoundTripper mock via custom HTTP client
		c.HTTP = &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
			var body map[string]any
			_ = json.NewDecoder(req.Body).Decode(&body)
			q, _ := body["query"].(string)
			var payload any
			if strings.Contains(q, "TeamIssues") {
				payload = map[string]any{
					"data": map[string]any{
						"issues": map[string]any{
							"nodes": []map[string]any{{
								"id": "1", "identifier": "ENG-1", "title": "Lin fixture",
								"url": "https://linear.app/x/issue/ENG-1", "description": "d",
								"state": map[string]string{"name": "Todo"},
								"team":  map[string]string{"key": "ENG"},
							}},
						},
					},
				}
			} else {
				payload = map[string]any{
					"data": map[string]any{
						"issues": map[string]any{
							"nodes": []map[string]any{{
								"id": "1", "identifier": "ENG-1", "title": "Lin fixture",
								"url": "https://linear.app/x/issue/ENG-1", "description": "detail desc",
								"state": map[string]string{"name": "Todo"},
								"team":  map[string]string{"key": "ENG"},
							}},
						},
					},
				}
			}
			b, _ := json.Marshal(payload)
			return &http.Response{
				StatusCode: 200,
				Body:       ioNopCloser(strings.NewReader(string(b))),
				Header:     make(http.Header),
			}, nil
		})}
		return c
	}
	// The detail page shows merge status only from the background cache, keyed
	// to the head and base tip the fixture view returns.
	srv.bot.RememberMergeStatus("acme", "app", 9, ghpr.MergeStatus{
		HeadSHA: "abc", BaseTip: "baseabc",
		Mergeable: "MERGEABLE", MergeStateStatus: "CLEAN",
	}, "abc", "baseabc")
	return srv
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

type nopCloser struct{ *strings.Reader }

func (nopCloser) Close() error { return nil }

func ioNopCloser(r *strings.Reader) *nopCloser { return &nopCloser{r} }

func TestIssuesListAndDetail(t *testing.T) {
	srv := workflowServer(t)
	if err := srv.cfg.SetProjectClickUp("proj", true, "123", "155", "DEV", "cu-key", false); err != nil {
		t.Fatal(err)
	}
	h := srv.Handler()

	req := httptest.NewRequest(http.MethodGet, "/projects/proj/issues?owner=acme&repo=api", nil)
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("list status=%d body=%s", w.Code, w.Body.String())
	}
	body := w.Body.String()
	// Shell paints without waiting on gh; table loads via partial.
	for _, want := range []string{
		`id="page-issues-list"`,
		"acme/api",
		`name="repo_full"`,
		`hx-trigger="load"`,
		`/partials/issues/table`,
		"Loading issues…",
		`value="active"`,
		`state=active`,
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("list shell missing %q in %s", want, body)
		}
	}
	for _, extra := range []string{
		` · <a href="/projects/proj/linear">Linear</a>`,
		` · <a href="/projects/proj/clickup">ClickUp</a>`,
	} {
		if strings.Contains(body, extra) {
			t.Fatalf("issues title must not include %q", extra)
		}
	}
	req = httptest.NewRequest(http.MethodGet, "/partials/issues/table?project=proj&owner=acme&repo=api", nil)
	w = httptest.NewRecorder()
	h.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("partial status=%d body=%s", w.Code, w.Body.String())
	}
	body = w.Body.String()
	for _, want := range []string{
		"Fixture bug api",
		"#7",
		`class="badge status-done" title="Pull requests that reference this issue">PR</span>`,
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("list partial missing %q in %s", want, body)
		}
	}
	if strings.Contains(body, ">PRs</th>") {
		t.Fatal("PRs column must be gone; linked PRs belong in the State badge")
	}

	req = httptest.NewRequest(http.MethodGet, "/projects/proj/issues/7?owner=acme&repo=app", nil)
	w = httptest.NewRecorder()
	h.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("detail status=%d", w.Code)
	}
	body = w.Body.String()
	for _, want := range []string{
		`id="page-issue-detail"`, "Fixture bug app", "detail body", "bob", "note",
		`id="issue-linked-prs"`, "Related PRs", "Fix fixture bug",
		`/prs/acme/app/9`,
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("detail missing %q", want)
		}
	}
	assertNavActive(t, body, "Issues")
	// History-restore sync must re-derive the workspace scope from the URL.
	if !strings.Contains(body, "function navActiveFor") || !strings.Contains(body, "function navScopeOf") {
		t.Fatal("layout missing navActiveFor/navScopeOf for workspace URLs")
	}
}

func TestIssueDetailRendersBodyImages(t *testing.T) {
	srv := workflowServer(t)
	inner := srv.ghRunner
	srv.ghRunner = func(ctx context.Context, dir, name string, args ...string) ([]byte, error) {
		joined := strings.Join(args, " ")
		if strings.Contains(joined, "issue view 7") {
			return []byte(`{
				"number":7,"url":"https://github.com/acme/app/issues/7","title":"Screenshot bug",
				"state":"OPEN","author":{"login":"alice"},"labels":[],
				"body":"see\n\n<img width=\"800\" height=\"600\" alt=\"repro\" src=\"https://github.com/user-attachments/assets/aaaaaaaa-bbbb-cccc-dddd-eeeeeeeeeeee\" />\n",
				"comments":[{"author":{"login":"bob"},"body":"![also](https://example.com/c.png)","url":"u"}]
			}`), nil
		}
		return inner(ctx, dir, name, args...)
	}
	req := httptest.NewRequest(http.MethodGet, "/projects/proj/issues/7?owner=acme&repo=app", nil)
	w := httptest.NewRecorder()
	srv.Handler().ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
	}
	body := w.Body.String()
	for _, want := range []string{
		`id="page-issue-detail"`,
		`src="/projects/proj/github-images?u=https%3A%2F%2Fgithub.com%2Fuser-attachments%2Fassets%2Faaaaaaaa-bbbb-cccc-dddd-eeeeeeeeeeee"`,
		`alt="repro"`,
		`src="https://example.com/c.png"`,
		`alt="also"`,
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("missing %q in %s", want, body)
		}
	}
}

func TestIssuesListShowsFixingWorkState(t *testing.T) {
	srv := workflowServer(t)
	inner := srv.ghRunner
	srv.ghRunner = func(ctx context.Context, dir, name string, args ...string) ([]byte, error) {
		joined := strings.Join(args, " ")
		if strings.HasPrefix(joined, "issue list") && strings.Contains(joined, "--repo acme/api") {
			return []byte(`[
				{"number":7,"url":"https://github.com/acme/api/issues/7","title":"Fixture bug api","state":"OPEN","author":{"login":"alice"},"labels":[],"body":"body","closedByPullRequestsReferences":[]},
				{"number":8,"url":"https://github.com/acme/api/issues/8","title":"Idle open bug","state":"OPEN","author":{"login":"bob"},"labels":[],"body":"body","closedByPullRequestsReferences":[]}
			]`), nil
		}
		return inner(ctx, dir, name, args...)
	}
	// Active Fixes session for acme/api#7 → list should show FIXING, not bare OPEN.
	e := sessionstore.Entry{Project: "proj", Label: sessionstore.LabelInProgress}
	e.UpsertIssue(sessionstore.TrackedIssue{
		Owner: "acme", Repo: "api", Number: 7, Keyword: sessionstore.IssueKeywordFixes,
	})
	if err := srv.sessions.Set("th-fixing", e); err != nil {
		t.Fatal(err)
	}
	h := srv.Handler()

	req := httptest.NewRequest(http.MethodGet, "/projects/proj/issues?owner=acme&repo=api", nil)
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
	}
	body := w.Body.String()
	if !strings.Contains(body, `value="active"`) || !strings.Contains(body, `value="fixing"`) {
		t.Fatal("expected Active and Fixing filter options on shell")
	}
	if !strings.Contains(body, `option value="active" selected`) {
		t.Fatalf("Active must be the default filter: %s", body)
	}

	// Default (and state=active) is GitHub-open: idle Open + Fixing.
	for _, q := range []string{"", "&state=active"} {
		req = httptest.NewRequest(http.MethodGet, "/partials/issues/table?project=proj&owner=acme&repo=api"+q, nil)
		w = httptest.NewRecorder()
		h.ServeHTTP(w, req)
		body = w.Body.String()
		if !strings.Contains(body, "#7") || !strings.Contains(body, "FIXING") || !strings.Contains(body, "#8") {
			t.Fatalf("active filter must include open and fixing issues (q=%q): %s", q, body)
		}
		if strings.Contains(body, `title="Pull requests that reference this issue"`) {
			t.Fatalf("issues without linked PRs must not show a PR badge (q=%q)", q)
		}
	}

	// Filter state=open partitions out issues with an active Fixes session.
	req = httptest.NewRequest(http.MethodGet, "/partials/issues/table?project=proj&owner=acme&repo=api&state=open", nil)
	w = httptest.NewRecorder()
	h.ServeHTTP(w, req)
	body = w.Body.String()
	if strings.Contains(body, "#7") || strings.Contains(body, "FIXING") {
		t.Fatalf("open filter must exclude fixing issues: %s", body)
	}
	if !strings.Contains(body, "#8") {
		t.Fatalf("open filter must keep idle open issues: %s", body)
	}

	// Filter state=fixing keeps the issue with FIXING badge
	req = httptest.NewRequest(http.MethodGet, "/partials/issues/table?project=proj&owner=acme&repo=api&state=fixing", nil)
	w = httptest.NewRecorder()
	h.ServeHTTP(w, req)
	body = w.Body.String()
	if !strings.Contains(body, "#7") || !strings.Contains(body, `class="badge status-fixing"`) || !strings.Contains(body, "FIXING") {
		t.Fatalf("fixing filter: %s", body)
	}
	if strings.Contains(body, "#8") {
		t.Fatalf("fixing filter must exclude idle open issues: %s", body)
	}

	// state=all still shows the FIXING overlay on open GitHub issues
	req = httptest.NewRequest(http.MethodGet, "/partials/issues/table?project=proj&owner=acme&repo=api&state=all", nil)
	w = httptest.NewRecorder()
	h.ServeHTTP(w, req)
	body = w.Body.String()
	if !strings.Contains(body, "#7") || !strings.Contains(body, "FIXING") || !strings.Contains(body, "#8") {
		t.Fatalf("all filter should keep fixing overlay: %s", body)
	}

	// Detail for app#7 without session stays OPEN; bind app#7 and check detail.
	e2 := sessionstore.Entry{Project: "proj", Label: sessionstore.LabelInProgress}
	e2.UpsertIssue(sessionstore.TrackedIssue{
		Owner: "acme", Repo: "app", Number: 7, Keyword: sessionstore.IssueKeywordFixes,
	})
	if err := srv.sessions.Set("th-app-fix", e2); err != nil {
		t.Fatal(err)
	}
	req = httptest.NewRequest(http.MethodGet, "/projects/proj/issues/7?owner=acme&repo=app", nil)
	w = httptest.NewRecorder()
	h.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("detail status=%d", w.Code)
	}
	if !strings.Contains(w.Body.String(), "FIXING") {
		t.Fatalf("detail missing FIXING: %s", w.Body.String())
	}
}

func TestLinearListShowsFixingWorkState(t *testing.T) {
	srv := workflowServer(t)
	e := sessionstore.Entry{Project: "proj", Label: sessionstore.LabelOpen}
	e.UpsertIssue(sessionstore.TrackedIssue{
		Provider: sessionstore.ProviderLinear, Identifier: "ENG-1", Keyword: sessionstore.IssueKeywordFixes,
	})
	if err := srv.sessions.Set("th-lin-fix", e); err != nil {
		t.Fatal(err)
	}
	h := srv.Handler()
	req := httptest.NewRequest(http.MethodGet, "/projects/proj/linear", nil)
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("status=%d", w.Code)
	}
	if !strings.Contains(w.Body.String(), "FIXING") {
		t.Fatalf("linear list missing FIXING: %s", w.Body.String())
	}
	req = httptest.NewRequest(http.MethodGet, "/projects/proj/linear/ENG-1", nil)
	w = httptest.NewRecorder()
	h.ServeHTTP(w, req)
	if !strings.Contains(w.Body.String(), "FIXING") {
		t.Fatalf("linear detail missing FIXING: %s", w.Body.String())
	}
}

func TestLinearListAndDetail(t *testing.T) {
	srv := workflowServer(t)
	h := srv.Handler()
	req := httptest.NewRequest(http.MethodGet, "/projects/proj/linear", nil)
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
	}
	body := w.Body.String()
	if !strings.Contains(body, "ENG-1") || !strings.Contains(body, "Lin fixture") {
		t.Fatalf("body=%s", body)
	}
	for _, extra := range []string{
		` · <a href="/projects/proj/issues">GitHub issues</a>`,
		` · <a href="/projects/proj">Overview</a>`,
	} {
		if strings.Contains(body, extra) {
			t.Fatalf("linear title must not include %q", extra)
		}
	}
	// Workspace nav gives Linear its own tab when enabled for the project.
	assertNavActive(t, body, "Linear")
	req = httptest.NewRequest(http.MethodGet, "/projects/proj/linear/ENG-1", nil)
	w = httptest.NewRecorder()
	h.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("detail status=%d", w.Code)
	}
	body = w.Body.String()
	if !strings.Contains(body, "detail desc") {
		t.Fatalf("body=%s", body)
	}
	assertNavActive(t, body, "Linear")
}

func TestBuildPRGates(t *testing.T) {
	green := ghpr.PRDetail{
		Info:             ghpr.Info{State: "OPEN", ReviewDecision: "APPROVED", Checks: "✓ 5"},
		Mergeable:        "MERGEABLE",
		MergeStateStatus: "CLEAN",
	}
	gates, ready := buildPRGates(green, reviewstore.RollupApproved)
	if !ready {
		t.Fatalf("green PR not ready: %+v", gates)
	}
	if len(gates) != 4 {
		t.Fatalf("gates=%d", len(gates))
	}
	for _, g := range gates {
		if g.Class != "ok" {
			t.Fatalf("gate %s class=%q want ok", g.Label, g.Class)
		}
	}
	if gates[3].Label != "Merge status" || gates[3].Value != "CLEAN" {
		t.Fatalf("merge gate=%+v", gates[3])
	}

	failing := green
	failing.Checks = "✓ 4 · ✗ 1"
	gates, ready = buildPRGates(failing, reviewstore.RollupChangesRequested)
	if ready {
		t.Fatal("failing checks must not be ready")
	}
	if gates[0].Class != "err" || gates[1].Class != "warn" {
		t.Fatalf("gates=%+v", gates)
	}

	// No CI configured: checks gate neutral but merge still reachable.
	noCI := green
	noCI.Checks = ""
	gates, ready = buildPRGates(noCI, reviewstore.RollupNone)
	if !ready {
		t.Fatal("no-CI approved PR should be ready")
	}
	if gates[0].Value != "—" {
		t.Fatalf("checks value=%q", gates[0].Value)
	}

	draft := green
	draft.IsDraft = true
	if _, ready = buildPRGates(draft, reviewstore.RollupApproved); ready {
		t.Fatal("draft must not be ready")
	}
	conflicting := green
	conflicting.Mergeable = "CONFLICTING"
	conflicting.MergeStateStatus = "DIRTY"
	gates, ready = buildPRGates(conflicting, reviewstore.RollupApproved)
	if ready || gates[3].Class != "err" {
		t.Fatalf("conflicting ready=%v gates=%+v", ready, gates)
	}

	// Team-approved but GitHub branch protection still blocks.
	blocked := green
	blocked.MergeStateStatus = "BLOCKED"
	gates, ready = buildPRGates(blocked, reviewstore.RollupApproved)
	if ready {
		t.Fatal("BLOCKED must not be ship-ready even with team approval")
	}
	if gates[3].Class != "err" || gates[3].Value != "BLOCKED" {
		t.Fatalf("blocked gate=%+v", gates[3])
	}

	// Status still computing: not ship-ready.
	unknown := green
	unknown.MergeStateStatus = "UNKNOWN"
	gates, ready = buildPRGates(unknown, reviewstore.RollupApproved)
	if ready {
		t.Fatal("UNKNOWN must not be ship-ready")
	}
	if gates[3].Class != "warn" {
		t.Fatalf("unknown gate=%+v", gates[3])
	}

	hooks := green
	hooks.MergeStateStatus = "HAS_HOOKS"
	gates, ready = buildPRGates(hooks, reviewstore.RollupApproved)
	if ready || gates[3].Class != "err" {
		t.Fatalf("HAS_HOOKS ready=%v gate=%+v", ready, gates[3])
	}

	// No current cache for an open PR: still calculating, not ship-ready.
	pending := green
	pending.Mergeable = ""
	pending.MergeStateStatus = mergeStatusCalculating
	gates, ready = buildPRGates(pending, reviewstore.RollupApproved)
	if ready {
		t.Fatal("calculating must not be ship-ready")
	}
	if gates[3].Label != "Merge status" || gates[3].Value != "calculating" || gates[3].Class != "pending" {
		t.Fatalf("calculating gate=%+v", gates[3])
	}

	// Legacy fixture without mergeStateStatus still uses mergeable.
	legacy := ghpr.PRDetail{
		Info:      ghpr.Info{State: "OPEN", ReviewDecision: "APPROVED", Checks: "✓ 1"},
		Mergeable: "MERGEABLE",
	}
	gates, ready = buildPRGates(legacy, reviewstore.RollupApproved)
	if !ready {
		t.Fatal("legacy MERGEABLE without status should be ready")
	}
	if gates[3].Label != "Mergeable" {
		t.Fatalf("legacy gate label=%q", gates[3].Label)
	}
}

func TestPRDetailAndDiff(t *testing.T) {
	srv := workflowServer(t)
	var prDiffCalls int
	orig := srv.ghRunner
	srv.ghRunner = func(ctx context.Context, dir, name string, args ...string) ([]byte, error) {
		if name == "gh" && len(args) >= 2 && args[0] == "pr" && args[1] == "diff" {
			prDiffCalls++
		}
		return orig(ctx, dir, name, args...)
	}
	h := srv.Handler()
	req := httptest.NewRequest(http.MethodGet, "/prs/acme/app/9?project=proj", nil)
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("pr status=%d body=%s", w.Code, w.Body.String())
	}
	body := w.Body.String()
	for _, want := range []string{
		`id="page-pr-detail"`,
		"Ship feature",
		"pr body",
		`class="md"`,
		"APPROVED",
		"CLEAN",
		// Checks strip is an SSE live-region (sse:ship → partial re-view).
		`id="live-pr-gates"`,
		`hx-trigger="sse:ship"`,
		`hx-get="/partials/prs/acme/app/9/gates?project=proj"`,
		`hx-target="this"`,
		`hx-select="unset"`,
		`class="pr-gates"`,
		"Checks",
		"Merge status",
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("pr missing %q", want)
		}
	}
	// No session binds this PR in the base fixture, so no jump target.
	if strings.Contains(body, "Go to session") {
		t.Fatal("unbound PR must not offer a session jump")
	}
	// PR conversation, distinct from the team-review card below it.
	for _, want := range []string{
		`id="pr-comments"`,
		"needs a changelog entry",
		"added, thanks",
		"kai",
		"2026-07-21 09:30",
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("pr comments missing %q in %s", want, body)
		}
	}
	assertNavActive(t, body, "Ship")

	// Gates partial: content-only fragment with live gh checks, no layout chrome.
	req = httptest.NewRequest(http.MethodGet, "/partials/prs/acme/app/9/gates?project=proj", nil)
	req.Header.Set("HX-Request", "true")
	w = httptest.NewRecorder()
	h.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("gates partial status=%d body=%s", w.Code, w.Body.String())
	}
	partial := w.Body.String()
	for _, want := range []string{`class="pr-gates"`, "Checks", "Team review", "GitHub review", "Merge status", "CLEAN", "✓ 1"} {
		if !strings.Contains(partial, want) {
			t.Fatalf("gates partial missing %q body=%s", want, partial)
		}
	}
	if cc := w.Header().Get("Cache-Control"); !strings.Contains(cc, "no-store") {
		t.Fatalf("gates partial Cache-Control=%q want no-store", cc)
	}
	for _, ban := range []string{`id="page-pr-detail"`, `id="sse-status"`, "<nav", "/static/htmx.min.js"} {
		if strings.Contains(partial, ban) {
			t.Fatalf("gates partial should not include %q (got full page?)", ban)
		}
	}

	req = httptest.NewRequest(http.MethodGet, "/prs/acme/app/9/diff?project=proj", nil)
	w = httptest.NewRecorder()
	h.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("diff status=%d", w.Code)
	}
	body = w.Body.String()
	// Index-only page: files listed as lazy cards, hunks live in fragments.
	for _, want := range []string{
		`id="page-diff"`,
		`id="diff-review"`,
		`data-review-key="pr:acme/app#9"`,
		`data-path="foo.go"`,
		`hx-get="/prs/acme/app/9/diff/file?path=foo.go&amp;project=proj"`,
		`hx-trigger="intersect once"`,
		"1 files changed",
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("diff missing %q in %s", want, body)
		}
	}
	if strings.Contains(body, "@@") {
		t.Fatal("diff page must not inline hunks (fragments only)")
	}

	// Per-file fragment carries the hunks with line numbers.
	req = httptest.NewRequest(http.MethodGet, "/prs/acme/app/9/diff/file?path=foo.go&project=proj", nil)
	w = httptest.NewRecorder()
	h.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("frag status=%d body=%s", w.Code, w.Body.String())
	}
	body = w.Body.String()
	for _, want := range []string{`class="dpatch"`, "@@ -1 &#43;1 @@", `class="dl del"`, `class="dl add"`, "-old", "&#43;new"} {
		if !strings.Contains(body, want) {
			t.Fatalf("frag missing %q in %s", want, body)
		}
	}
	if strings.Contains(body, "<nav") || strings.Contains(body, "id=\"live-root\"") {
		t.Fatal("fragment must not contain layout chrome")
	}

	// Path traversal is rejected.
	req = httptest.NewRequest(http.MethodGet, "/prs/acme/app/9/diff/file?path=../secrets&project=proj", nil)
	w = httptest.NewRecorder()
	h.ServeHTTP(w, req)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("traversal status=%d want 400", w.Code)
	}

	// Page + fragment share one cached gh pr diff fetch.
	if prDiffCalls != 1 {
		t.Fatalf("gh pr diff calls = %d, want 1 (patch cache)", prDiffCalls)
	}
}

// TestPRDetailSessionLink pins the "Go to session" head link — the jump the
// ship board's Thread column used to carry. It must survive a terminal label
// (a merged PR still leads back to the work) and must name how many units
// bind the PR when more than one does, since it can only link to one.
func TestPRDetailSessionLink(t *testing.T) {
	srv := workflowServer(t)
	pr := sessionstore.TrackedPR{
		URL: "https://github.com/acme/app/pull/9", Number: 9,
		Owner: "acme", Repo: "app", State: "OPEN",
	}
	// Terminal (done) on purpose: the dispatch picker skips these, the link must not.
	if err := srv.sessions.Set("thread-shipped", sessionstore.Entry{
		SessionID: "sess-shipped", Project: "proj", Label: sessionstore.LabelDone,
		UpdatedAt: "2026-07-20T00:00:00Z", PRs: []sessionstore.TrackedPR{pr},
	}); err != nil {
		t.Fatal(err)
	}
	h := srv.Handler()
	get := func() string {
		req := httptest.NewRequest(http.MethodGet, "/prs/acme/app/9?project=proj", nil)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		if w.Code != http.StatusOK {
			t.Fatalf("pr status=%d body=%s", w.Code, w.Body.String())
		}
		return w.Body.String()
	}

	body := get()
	if !strings.Contains(body, `href="/sessions/thread-shipped?project=proj">Go to session</a>`) {
		t.Fatalf("missing session jump in %s", body)
	}

	// A second binder with a live worktree: FindByPR ranks by activity
	// (busy → has worktree → recency), so the link follows that, not recency
	// alone — the tooltip must not promise something the sort does not give.
	if err := srv.sessions.Set("thread-active", sessionstore.Entry{
		SessionID: "sess-active", Project: "proj", WorktreeBranch: "grokwork/thread-active",
		UpdatedAt: "2026-07-01T00:00:00Z", PRs: []sessionstore.TrackedPR{pr},
	}); err != nil {
		t.Fatal(err)
	}
	body = get()
	for _, want := range []string{
		`href="/sessions/thread-active?project=proj"`,
		`title="2 sessions bind this PR — opens the most active"`,
		"Go to session (2)",
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("multi-session link missing %q in %s", want, body)
		}
	}
}

func TestPRDetailOmitsShadowImportedSession(t *testing.T) {
	srv := workflowServer(t)
	pr := sessionstore.TrackedPR{
		URL: "https://github.com/acme/app/pull/9", Number: 9,
		Owner: "acme", Repo: "app", State: "OPEN",
	}
	if err := srv.sessions.Set("thread-creator", sessionstore.Entry{
		SessionID: "sess-creator", Project: "proj", Goal: "Implement customer broadcast",
		WorktreeBranch: "grokwork/thread-creator",
		PRs:            []sessionstore.TrackedPR{pr},
	}); err != nil {
		t.Fatal(err)
	}
	if err := srv.sessions.Set("w_shadow_pr", sessionstore.Entry{
		Project: "proj", SessionKind: sessionstore.SessionKindImportedPR,
		Goal: "feat: broadcast a chat text", OwnerName: "zoe",
		PRs: []sessionstore.TrackedPR{pr},
	}); err != nil {
		t.Fatal(err)
	}
	if err := srv.sessions.Set("thread-review", sessionstore.Entry{
		Project: "proj", SessionKind: sessionstore.SessionKindPRReview,
		Goal: "Review the broadcast PR",
		PRs:  []sessionstore.TrackedPR{pr},
	}); err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodGet, "/prs/acme/app/9?project=proj", nil)
	w := httptest.NewRecorder()
	srv.Handler().ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
	}
	body := w.Body.String()
	for _, want := range []string{
		"Implement customer broadcast",
		"Review the broadcast PR",
		"Sessions (2)",
		`href="/sessions/thread-creator?project=proj"`,
		"Go to session (2)",
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("missing %q", want)
		}
	}
	for _, absent := range []string{
		"w_shadow_pr",
		"feat: broadcast a chat text",
		`<span class="badge">imported</span>`,
		"Sessions (3)",
	} {
		if strings.Contains(body, absent) {
			t.Fatalf("shadow session leaked %q", absent)
		}
	}
}

func TestSessionDiff(t *testing.T) {
	srv := workflowServer(t)
	projPath, ok := srv.cfg.ProjectPath("proj")
	if !ok {
		t.Fatal("proj path missing")
	}
	if err := execGitInit(t, projPath); err != nil {
		t.Fatal(err)
	}
	wt := filepath.Join(srv.cfg.DataDir, "worktrees", "proj", "thread-99")
	if err := os.MkdirAll(filepath.Dir(wt), 0o755); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("git", "-C", projPath, "worktree", "add", "-b", "grok/discord/thread-99", wt)
	cmd.Env = append(os.Environ(),
		"GIT_AUTHOR_NAME=test", "GIT_AUTHOR_EMAIL=t@e.com",
		"GIT_COMMITTER_NAME=test", "GIT_COMMITTER_EMAIL=t@e.com",
	)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("worktree add: %v\n%s", err, out)
	}
	if err := srv.sessions.Set("thread-99", sessionstore.Entry{
		SessionID: "s", Project: "proj", Cwd: wt, MainCwd: projPath,
		WorktreeBranch: "grok/discord/thread-99",
	}); err != nil {
		t.Fatal(err)
	}
	var sawDir string
	orig := srv.ghRunner
	srv.ghRunner = func(ctx context.Context, dir, name string, args ...string) ([]byte, error) {
		if name == "git" && len(args) > 0 && args[0] == "diff" {
			sawDir = dir
		}
		return orig(ctx, dir, name, args...)
	}
	req := httptest.NewRequest(http.MethodGet, "/sessions/thread-99/diff", nil)
	w := httptest.NewRecorder()
	srv.Handler().ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
	}
	body := w.Body.String()
	if !strings.Contains(body, "wt.go") || !strings.Contains(body, `id="diff-review"`) {
		t.Fatalf("body=%s", body)
	}
	if !strings.Contains(body, `hx-get="/sessions/thread-99/diff/file?base=origin%2Fmain&amp;path=wt.go&amp;project=proj"`) {
		t.Fatalf("missing per-file fragment URL in %s", body)
	}
	if sawDir != wt {
		t.Fatalf("diff cwd=%q want worktree %q", sawDir, wt)
	}

	// Fragment endpoint renders the hunks for one file.
	req = httptest.NewRequest(http.MethodGet, "/sessions/thread-99/diff/file?base=origin%2Fmain&path=wt.go", nil)
	w = httptest.NewRecorder()
	srv.Handler().ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("frag status=%d body=%s", w.Code, w.Body.String())
	}
	body = w.Body.String()
	if !strings.Contains(body, `class="dpatch"`) || !strings.Contains(body, "&#43;b") {
		t.Fatalf("frag body=%s", body)
	}
}

func TestSessionDiffMissingWorktreeShowsError(t *testing.T) {
	// Session still tracked, but worktree was pruned — must not fall back to main checkout.
	srv := workflowServer(t)
	projPath, ok := srv.cfg.ProjectPath("proj")
	if !ok {
		t.Fatal("proj path")
	}
	if err := execGitInit(t, projPath); err != nil {
		t.Fatal(err)
	}
	if err := srv.sessions.Set("gone-wt", sessionstore.Entry{
		SessionID: "s", Project: "proj",
		Cwd:            filepath.Join(srv.cfg.DataDir, "worktrees", "proj", "gone-wt"),
		MainCwd:        projPath,
		WorktreeBranch: "grok/discord/gone-wt",
	}); err != nil {
		t.Fatal(err)
	}
	srv.ghRunner = func(ctx context.Context, dir, name string, args ...string) ([]byte, error) {
		t.Fatalf("git must not run when worktree is gone; dir=%q args=%v", dir, args)
		return nil, nil
	}
	req := httptest.NewRequest(http.MethodGet, "/sessions/gone-wt/diff", nil)
	w := httptest.NewRecorder()
	srv.Handler().ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("status=%d", w.Code)
	}
	body := w.Body.String()
	if !strings.Contains(body, "worktree no longer on disk") {
		t.Fatalf("want missing-worktree error, got %s", body)
	}
	if strings.Contains(body, `id="diff-review"`) && strings.Contains(body, "wt.go") {
		t.Fatal("must not render a main-checkout diff when worktree is gone")
	}

	// Session page: Worktree diff link is present but marked disabled/muted.
	req = httptest.NewRequest(http.MethodGet, "/sessions/gone-wt", nil)
	w = httptest.NewRecorder()
	srv.Handler().ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("session status=%d", w.Code)
	}
	sess := w.Body.String()
	// Match the anchor itself (layout CSS also mentions aria-disabled).
	if !strings.Contains(sess, `class="btn btn-compact" href="/sessions/gone-wt/diff?project=proj" aria-disabled="true" title="Worktree no longer on disk">Worktree diff</a>`) {
		t.Fatalf("want disabled Worktree diff link, got %s", sess)
	}
}

func TestSessionDiffIsolationOffUsesMainCwd(t *testing.T) {
	// worktreeIsolation=false: session cwd is the main checkout — still a valid diff root.
	srv := workflowServer(t)
	projPath, ok := srv.cfg.ProjectPath("proj")
	if !ok {
		t.Fatal("proj path")
	}
	if err := execGitInit(t, projPath); err != nil {
		t.Fatal(err)
	}
	if err := srv.sessions.Set("main-cwd", sessionstore.Entry{
		SessionID: "s", Project: "proj", Cwd: projPath, MainCwd: projPath,
	}); err != nil {
		t.Fatal(err)
	}
	var sawDir string
	orig := srv.ghRunner
	srv.ghRunner = func(ctx context.Context, dir, name string, args ...string) ([]byte, error) {
		if name == "git" && len(args) > 0 && args[0] == "diff" {
			sawDir = dir
		}
		return orig(ctx, dir, name, args...)
	}
	req := httptest.NewRequest(http.MethodGet, "/sessions/main-cwd/diff", nil)
	w := httptest.NewRecorder()
	srv.Handler().ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
	}
	if sawDir != projPath {
		t.Fatalf("diff cwd=%q want main checkout %q", sawDir, projPath)
	}
	body := w.Body.String()
	if strings.Contains(body, "worktree no longer on disk") {
		t.Fatal("isolation-off main cwd must not be treated as missing worktree")
	}

	req = httptest.NewRequest(http.MethodGet, "/sessions/main-cwd", nil)
	w = httptest.NewRecorder()
	srv.Handler().ServeHTTP(w, req)
	sess := w.Body.String()
	if !strings.Contains(sess, `href="/sessions/main-cwd/diff?project=proj">Worktree diff</a>`) {
		t.Fatalf("want enabled Worktree diff link, got %s", sess)
	}
	if strings.Contains(sess, `href="/sessions/main-cwd/diff?project=proj" class="muted"`) {
		t.Fatal("Worktree diff must not be muted when session cwd is the live main checkout")
	}
}

func TestSessionDiffMultiRepoUsesChildCheckout(t *testing.T) {
	srv := workflowServer(t)
	projPath, ok := srv.cfg.ProjectPath("proj")
	if !ok {
		t.Fatal("proj path")
	}
	// Parent is a folder of checkouts, not a git repo.
	if err := os.RemoveAll(filepath.Join(projPath, ".git")); err != nil {
		t.Fatal(err)
	}
	landing := filepath.Join(projPath, "hah-landing")
	other := filepath.Join(projPath, "other")
	if err := execGitInit(t, landing); err != nil {
		t.Fatal(err)
	}
	if err := execGitInit(t, other); err != nil {
		t.Fatal(err)
	}
	git := func(dir string, args ...string) {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
		cmd.Env = append(os.Environ(),
			"GIT_AUTHOR_NAME=test", "GIT_AUTHOR_EMAIL=t@e.com",
			"GIT_COMMITTER_NAME=test", "GIT_COMMITTER_EMAIL=t@e.com",
		)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	primaryCmd := exec.Command("git", "-C", landing, "rev-parse", "--abbrev-ref", "HEAD")
	primaryOut, err := primaryCmd.Output()
	if err != nil {
		t.Fatal(err)
	}
	primary := strings.TrimSpace(string(primaryOut))
	git(landing, "checkout", "-b", "blog/author-mdx-format")
	git(other, "checkout", "-b", "unrelated")

	if err := srv.sessions.Set("multi-1", sessionstore.Entry{
		SessionID: "s", Project: "proj", Cwd: projPath, MainCwd: projPath,
		PRs: []sessionstore.TrackedPR{{
			URL: "https://github.com/healthathome/hah-landing/pull/75", Number: 75, State: "OPEN",
			Owner: "healthathome", Repo: "hah-landing", HeadRef: "blog/author-mdx-format",
		}},
	}); err != nil {
		t.Fatal(err)
	}

	var sawDir string
	orig := srv.ghRunner
	srv.ghRunner = func(ctx context.Context, dir, name string, args ...string) ([]byte, error) {
		if name == "git" && len(args) > 0 && args[0] == "diff" {
			sawDir = dir
		}
		return orig(ctx, dir, name, args...)
	}

	req := httptest.NewRequest(http.MethodGet, "/sessions/multi-1/diff", nil)
	w := httptest.NewRecorder()
	srv.Handler().ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
	}
	body := w.Body.String()
	if strings.Contains(body, "worktree no longer on disk") {
		t.Fatalf("child checkout must be the diff root: %s", body)
	}
	if sawDir != landing {
		t.Fatalf("diff cwd=%q want %q", sawDir, landing)
	}
	if !strings.Contains(body, "wt.go") {
		t.Fatalf("missing diff index: %s", body)
	}

	sawDir = ""
	req = httptest.NewRequest(http.MethodGet, "/sessions/multi-1/diff/file?path=wt.go", nil)
	w = httptest.NewRecorder()
	srv.Handler().ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("frag status=%d body=%s", w.Code, w.Body.String())
	}
	if sawDir != landing {
		t.Fatalf("file diff cwd=%q want %q", sawDir, landing)
	}

	req = httptest.NewRequest(http.MethodGet, "/sessions/multi-1", nil)
	w = httptest.NewRecorder()
	srv.Handler().ServeHTTP(w, req)
	sess := w.Body.String()
	if !strings.Contains(sess, `href="/sessions/multi-1/diff?project=proj">Worktree diff</a>`) {
		t.Fatalf("want enabled Worktree diff link, got %s", sess)
	}

	// The sibling is on a different branch. Once the PR branch is not checked
	// out, the button must not diff that sibling or the parent folder.
	git(landing, "checkout", primary)
	sawDir = ""
	req = httptest.NewRequest(http.MethodGet, "/sessions/multi-1/diff", nil)
	w = httptest.NewRecorder()
	srv.Handler().ServeHTTP(w, req)
	body = w.Body.String()
	if !strings.Contains(body, "worktree no longer on disk") {
		t.Fatalf("want missing-worktree error when no child has the PR branch, got %s", body)
	}
	if sawDir != "" {
		t.Fatalf("git diff ran in %q", sawDir)
	}
	req = httptest.NewRequest(http.MethodGet, "/sessions/multi-1", nil)
	w = httptest.NewRecorder()
	srv.Handler().ServeHTTP(w, req)
	sess = w.Body.String()
	if !strings.Contains(sess, `href="/sessions/multi-1/diff?project=proj" aria-disabled="true" title="Worktree no longer on disk">Worktree diff</a>`) {
		t.Fatalf("want disabled Worktree diff link, got %s", sess)
	}
}

func TestSessionDiffDiscoversWorktreeWhenSessionMetadataEmpty(t *testing.T) {
	srv := workflowServer(t)
	// Corrupted/minimal session (issues only) — no project/cwd. Real bug path:
	// empty cwd used to make git run in the bot process directory.
	if err := srv.sessions.Set("1524411722717335604", sessionstore.Entry{
		Issues: []sessionstore.TrackedIssue{{Number: 514}},
	}); err != nil {
		t.Fatal(err)
	}
	projPath, ok := srv.cfg.ProjectPath("proj")
	if !ok {
		t.Fatal("proj path")
	}
	if err := execGitInit(t, projPath); err != nil {
		t.Fatal(err)
	}
	// Plant a real worktree under dataDir for this thread id under project "proj".
	wt := filepath.Join(srv.cfg.DataDir, "worktrees", "proj", "1524411722717335604")
	if err := os.MkdirAll(filepath.Dir(wt), 0o755); err != nil {
		t.Fatal(err)
	}
	// Linked worktree from proj checkout.
	cmd := exec.Command("git", "-C", projPath, "worktree", "add", "-b", "grok/discord/1524411722717335604", wt)
	cmd.Env = append(os.Environ(),
		"GIT_AUTHOR_NAME=test", "GIT_AUTHOR_EMAIL=t@e.com",
		"GIT_COMMITTER_NAME=test", "GIT_COMMITTER_EMAIL=t@e.com",
	)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("worktree add: %v\n%s", err, out)
	}
	var sawDir string
	orig := srv.ghRunner
	srv.ghRunner = func(ctx context.Context, dir, name string, args ...string) ([]byte, error) {
		if name == "git" && len(args) > 0 && args[0] == "diff" {
			sawDir = dir
			joined := strings.Join(args, " ")
			if strings.Contains(joined, "--numstat") {
				return []byte("1\t1\tproj-only.go\x00"), nil
			}
			if strings.Contains(joined, "--name-status") {
				return []byte("M\x00proj-only.go\x00"), nil
			}
			return []byte("diff --git a/proj-only.go b/proj-only.go\n--- a/proj-only.go\n+++ b/proj-only.go\n@@ -1 +1 @@\n-a\n+b\n"), nil
		}
		return orig(ctx, dir, name, args...)
	}
	req := httptest.NewRequest(http.MethodGet, "/sessions/1524411722717335604/diff", nil)
	w := httptest.NewRecorder()
	srv.Handler().ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
	}
	body := w.Body.String()
	if !strings.Contains(body, "proj-only.go") {
		t.Fatalf("want project diff body, got %s", body)
	}
	if sawDir != wt {
		t.Fatalf("diff cwd=%q want worktree %q", sawDir, wt)
	}
	if !strings.Contains(body, "proj") {
		t.Fatalf("want recovered project name in page: %s", body)
	}
}

func TestSessionDiffEmptyCwdDoesNotUseProcessDir(t *testing.T) {
	srv := workflowServer(t)
	if err := srv.sessions.Set("orphan", sessionstore.Entry{}); err != nil {
		t.Fatal(err)
	}
	srv.ghRunner = func(ctx context.Context, dir, name string, args ...string) ([]byte, error) {
		t.Fatalf("git must not run with empty/missing worktree; dir=%q args=%v", dir, args)
		return nil, nil
	}
	req := httptest.NewRequest(http.MethodGet, "/sessions/orphan/diff", nil)
	w := httptest.NewRecorder()
	srv.Handler().ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("status=%d", w.Code)
	}
	body := w.Body.String()
	if !strings.Contains(body, "worktree no longer on disk") {
		t.Fatalf("want error about missing worktree, got %s", body)
	}
}

func TestSessionDiffUsesPRBaseNotMain(t *testing.T) {
	// Backport-to-prod session: diff must use origin/prod, not origin/main.
	srv := workflowServer(t)
	projPath, ok := srv.cfg.ProjectPath("proj")
	if !ok {
		t.Fatal("proj path")
	}
	if err := execGitInit(t, projPath); err != nil {
		t.Fatal(err)
	}
	wt := filepath.Join(srv.cfg.DataDir, "worktrees", "proj", "bp-thread")
	if err := os.MkdirAll(filepath.Dir(wt), 0o755); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("git", "-C", projPath, "worktree", "add", "-b", "grok/discord/bp-thread", wt)
	cmd.Env = append(os.Environ(),
		"GIT_AUTHOR_NAME=test", "GIT_AUTHOR_EMAIL=t@e.com",
		"GIT_COMMITTER_NAME=test", "GIT_COMMITTER_EMAIL=t@e.com",
	)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("worktree add: %v\n%s", err, out)
	}
	if err := srv.sessions.Set("bp-thread", sessionstore.Entry{
		SessionID: "s", Project: "proj", Cwd: wt, MainCwd: projPath,
		WorktreeBranch: "grok/discord/bp-thread",
		PRs: []sessionstore.TrackedPR{{
			URL: "https://github.com/acme/app/pull/529", Number: 529, State: "OPEN",
			Owner: "acme", Repo: "app", Title: "[backport→prod] feature",
		}},
	}); err != nil {
		t.Fatal(err)
	}

	var mergeBaseLeft string
	var sawPRBaseJSON bool
	orig := srv.ghRunner
	srv.ghRunner = func(ctx context.Context, dir, name string, args ...string) ([]byte, error) {
		joined := strings.Join(args, " ")
		if name == "gh" && strings.HasPrefix(joined, "pr view") && strings.Contains(joined, "baseRefName") {
			sawPRBaseJSON = true
			// Lightweight PRBaseRefWith call (and full view if ever used).
			if strings.Contains(joined, "number,url") {
				return []byte(`{
					"number":529,"url":"https://github.com/acme/app/pull/529","title":"bp",
					"state":"OPEN","isDraft":false,"reviewDecision":"","headRefOid":"abc",
					"headRefName":"grok/discord/bp-thread","baseRefName":"prod","body":"",
					"mergeable":"MERGEABLE","author":{"login":"z"},
					"additions":1,"deletions":0,"changedFiles":1
				}`), nil
			}
			return []byte(`{"baseRefName":"prod"}`), nil
		}
		if name == "git" && len(args) > 0 && args[0] == "rev-parse" && strings.Contains(joined, "--verify") {
			ref := args[len(args)-1]
			if ref == "origin/prod" || ref == "origin/main" {
				return []byte(ref + "\n"), nil
			}
			return nil, fmt.Errorf("unknown ref %s", ref)
		}
		if name == "git" && len(args) > 0 && args[0] == "merge-base" {
			// Record which base the worktree diff resolved (left of merge-base is the base ref).
			if len(args) >= 2 && args[1] != "HEAD" {
				// PreferOrigin / Resolve may merge-base origin/prod HEAD first.
				if args[1] == "origin/prod" || args[1] == "origin/main" {
					// fall through after note
				}
			}
			if len(args) >= 3 && args[2] == "HEAD" {
				// base is args[1]
				_ = args[1]
			}
			// Distinct merge-bases so we can see which base was chosen for the actual diff.
			if len(args) >= 2 && args[1] == "origin/prod" {
				return []byte("cccccccccccccccccccccccccccccccccccccccc\n"), nil
			}
			if len(args) >= 2 && args[1] == "origin/main" {
				return []byte("dddddddddddddddddddddddddddddddddddddddd\n"), nil
			}
			return []byte("aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa\n"), nil
		}
		if name == "git" && len(args) > 0 && args[0] == "rev-list" {
			if strings.Contains(joined, "cccc") {
				return []byte("2\n"), nil
			}
			if strings.Contains(joined, "dddd") {
				return []byte("100\n"), nil
			}
			return []byte("1\n"), nil
		}
		if name == "git" && len(args) > 0 && args[0] == "diff" {
			// The left side of the worktree diff is the merge-base sha.
			if len(args) >= 2 {
				mergeBaseLeft = args[1]
				if args[1] == "--numstat" || args[1] == "--name-status" {
					// git diff --numstat -z LEFT
					for _, a := range args {
						if len(a) == 40 && a[0] == 'c' {
							mergeBaseLeft = a
						}
						if len(a) == 40 && (a[0] == 'c' || a[0] == 'd' || a[0] == 'a') {
							mergeBaseLeft = a
						}
					}
					// args like: diff --numstat -z cccc...
					for i, a := range args {
						if a == "-z" && i+1 < len(args) {
							mergeBaseLeft = args[i+1]
						}
					}
				}
			}
			if strings.Contains(joined, "--numstat") {
				return []byte("1\t0\timagine.go\x00"), nil
			}
			if strings.Contains(joined, "--name-status") {
				return []byte("A\x00imagine.go\x00"), nil
			}
			return []byte("diff --git a/imagine.go b/imagine.go\n--- /dev/null\n+++ b/imagine.go\n@@ -0,0 +1 @@\n+x\n"), nil
		}
		return orig(ctx, dir, name, args...)
	}

	req := httptest.NewRequest(http.MethodGet, "/sessions/bp-thread/diff", nil)
	w := httptest.NewRecorder()
	srv.Handler().ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
	}
	body := w.Body.String()
	if !sawPRBaseJSON {
		t.Fatal("expected gh pr view for baseRefName")
	}
	if !strings.Contains(body, "origin/prod") {
		t.Fatalf("page should show origin/prod base, body=%s", body)
	}
	if strings.Contains(body, "origin/main") {
		t.Fatalf("must not use origin/main for prod backport, body=%s", body)
	}
	if mergeBaseLeft != "cccccccccccccccccccccccccccccccccccccccc" {
		t.Fatalf("diff left merge-base=%q want prod's mb", mergeBaseLeft)
	}
	if !strings.Contains(body, "imagine.go") {
		t.Fatalf("want imagine.go in index: %s", body)
	}
}

func execGitInit(t *testing.T, dir string) error {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	run := func(args ...string) error {
		cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
		cmd.Env = append(os.Environ(),
			"GIT_AUTHOR_NAME=test", "GIT_AUTHOR_EMAIL=t@e.com",
			"GIT_COMMITTER_NAME=test", "GIT_COMMITTER_EMAIL=t@e.com",
		)
		out, err := cmd.CombinedOutput()
		if err != nil {
			return fmt.Errorf("git %v: %v\n%s", args, err, out)
		}
		return nil
	}
	// Idempotent: workflowServer and individual tests may both call this.
	if gitworktree.IsRepo(dir) {
		if err := run("rev-parse", "--verify", "HEAD"); err == nil {
			return nil
		}
	} else if err := run("init"); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(dir, "README"), []byte("hi\n"), 0o644); err != nil {
		return err
	}
	if err := run("add", "README"); err != nil {
		return err
	}
	return run("commit", "-m", "init")
}

func TestShipBoardLinksToPRDetail(t *testing.T) {
	srv, _, _ := testServer(t)
	_ = srv.sessions.Set("thread-99", sessionstore.Entry{
		SessionID: "s", Project: "proj",
		PRs: []sessionstore.TrackedPR{{
			URL: "https://github.com/acme/app/pull/3", Number: 3, State: "OPEN",
			Title: "t", Owner: "acme", Repo: "app",
		}},
	})
	req := httptest.NewRequest(http.MethodGet, "/ship", nil)
	w := httptest.NewRecorder()
	srv.Handler().ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("status=%d", w.Code)
	}
	body := w.Body.String()
	if !strings.Contains(body, `/prs/acme/app/3`) {
		t.Fatalf("ship missing in-app PR link: %s", body)
	}
}

func TestCommitsListAndDetail(t *testing.T) {
	srv := workflowServer(t)
	h := srv.Handler()

	req := httptest.NewRequest(http.MethodGet, "/projects/proj/commits?owner=acme&repo=app", nil)
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("list status=%d body=%s", w.Code, w.Body.String())
	}
	body := w.Body.String()
	for _, want := range []string{
		`id="page-commits-list"`,
		"acme/app",
		"Fixture commit",
		"abcdef0",
		`name="repo_full"`,
		`class="active">`,
		`action="/projects/proj/commits/fetch"`,
		`>Fetch</button>`,
		// No origin in fixture repo → default ref falls back to HEAD.
		`<select id="ref" name="ref" class="mono" data-autosubmit>`,
		`<option value="HEAD" selected>HEAD</option>`,
		`type="hidden" name="ref" value="HEAD"`,
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("list missing %q in %s", want, body)
		}
	}
	if strings.Contains(body, `type="text" name="ref"`) || strings.Contains(body, `placeholder="origin/main"`) {
		t.Fatal("ref filter must be a branch dropdown, not a text input")
	}
	if strings.Contains(body, `>Apply</button>`) {
		t.Fatal("commits filter must not render an Apply button; ref autosubmits")
	}
	// Limit filter removed; fixed page size + pagination instead.
	if strings.Contains(body, `name="n"`) || strings.Contains(body, `for="n"`) {
		t.Fatal("limit filter must be gone from commits list")
	}
	if strings.Contains(body, `id="commits-cherrypick"`) {
		t.Fatal("cherry-pick must be off when targets are empty")
	}
	// Single fixture commit → no pager (page 1 only, no next).
	if strings.Contains(body, `aria-label="Commits pagination"`) {
		t.Fatal("pager should not show when only one page of commits")
	}

	req = httptest.NewRequest(http.MethodGet, "/projects/proj/commits/abcdef0?owner=acme&repo=app", nil)
	w = httptest.NewRecorder()
	h.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("detail status=%d body=%s", w.Code, w.Body.String())
	}
	body = w.Body.String()
	for _, want := range []string{
		`id="page-commit-detail"`,
		"Fixture commit",
		"body note",
		"foo.go",
		`id="diff-review"`,
		`hx-get="/projects/proj/commits/abcdef0123456789abcdef0123456789abcdef01/file?`,
		`path=foo.go`,
		`owner=acme`,
		`repo=app`,
		"function navScopeOf",
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("detail missing %q", want)
		}
	}
	// Auth off → review gated (no job card from the old auto-file path).
	if strings.Contains(body, `id="review-job"`) {
		t.Fatal("old review-job card must be gone")
	}
	if !strings.Contains(body, "startSessions") {
		t.Fatal("expected startSessions gate copy when sessions feature is off")
	}
	assertNavActive(t, body, "Commits")

	// Per-file fragment for the commit.
	req = httptest.NewRequest(http.MethodGet, "/projects/proj/commits/abcdef0/file?path=foo.go", nil)
	w = httptest.NewRecorder()
	h.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("frag status=%d body=%s", w.Code, w.Body.String())
	}
	body = w.Body.String()
	if !strings.Contains(body, `class="dpatch"`) || !strings.Contains(body, "&#43;new") {
		t.Fatalf("frag body=%s", body)
	}
	if !strings.Contains(body, `<span class="ln">1</span>`) {
		t.Fatalf("frag missing line numbers: %s", body)
	}
}

// The dispatch card feeds the shared confirm modal: a hidden select the modal
// clones its options from, and data-confirm-select naming that field so the pick is
// written back before the submit is replayed. Without the hidden select the modal
// would open with an empty dropdown.
func TestCommitDetailModelConfirmWiring(t *testing.T) {
	srv, cfg, _ := authOnServer(t)
	cfg.WebAuth.Features.StartSessions = true
	if err := cfg.SetProjectGitHubRepos("proj", []config.GitHubRepoRef{{Owner: "acme", Repo: "app"}}); err != nil {
		t.Fatal(err)
	}
	if err := cfg.SetProjectCapabilityByUser("proj", "member-1", "builder"); err != nil {
		t.Fatal(err)
	}
	setAgentSettingsKeepBins(t, cfg, config.AgentSettings{
		Agent: "grok", Model: "grok-4.5-high", ReviewModel: "claude-opus-5-high",
	})
	const sha = "abcdef0123456789abcdef0123456789abcdef01"
	srv.ghRunner = func(ctx context.Context, dir, name string, args ...string) ([]byte, error) {
		joined := strings.Join(args, " ")
		if name == "git" && len(args) > 0 && args[0] == "show" && strings.Contains(joined, "-s") {
			return []byte(sha + "\x1fFixture commit\x1fAlice\x1fa@ex.com\x1f2026-07-20T12:00:00Z\x1fbody note\n"), nil
		}
		if name == "git" && len(args) > 0 && args[0] == "rev-parse" {
			return []byte(sha + "\n"), nil
		}
		return []byte(""), nil
	}
	sid, _, err := srv.LoginAs("member-1", "M", config.WebRoleMember)
	if err != nil {
		t.Fatal(err)
	}
	body := getPageBody(t, srv, sid, "/projects/proj/commits/"+sha+"?owner=acme&repo=app")
	for _, want := range []string{
		`<select name="model" hidden>`,
		`data-confirm-select="model"`,
		`data-confirm-title="Review commit"`,
		// Default names the review model, not the task model.
		`>Default (claude-opus-5-high)</option>`,
		`value="grok-4.5-high"`,
		// Vendor-neutral card: the agent may be claude.
		`<div class="rail-group-title">Agent</div>`,
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("commit detail missing %q", want)
		}
	}
	if strings.Contains(body, "Discord thread (or web session)") {
		t.Fatal("stale Discord copy: commit review is session-only")
	}
}

// TestCommitReviewStartsSession posts review and redirects into a new session
// (always web-native — a review never opens a Discord thread).
func TestCommitReviewStartsSession(t *testing.T) {
	srv, cfg, _ := authOnServer(t)
	cfg.WebAuth.Features.StartSessions = true
	cfg.DiscordGuildID = "guild-review"
	if err := cfg.SetProjectGitHubRepos("proj", []config.GitHubRepoRef{{Owner: "acme", Repo: "app"}}); err != nil {
		t.Fatal(err)
	}
	cfg.Channels = map[string]string{"ch-proj": "proj"}
	_ = cfg.SetProjectDiscordChannel("proj", "ch-proj")
	fakeGrok := writeWebFakeGrok(t)
	cfg.GrokBin = fakeGrok
	cfg.WorktreeIsolation = new(false)
	bot.SetThreadAPIForTest(srv.bot, &bot.FakeThreadAPI{NextMsg: "m1", NextTh: "th-commit-review"})
	const sha = "abcdef0123456789abcdef0123456789abcdef01"
	srv.ghRunner = func(ctx context.Context, dir, name string, args ...string) ([]byte, error) {
		joined := strings.Join(args, " ")
		if name == "git" && len(args) > 0 && args[0] == "show" && strings.Contains(joined, "-s") {
			return []byte(sha + "\x1fFixture commit\x1fAlice\x1fa@ex.com\x1f2026-07-20T12:00:00Z\x1fbody note\n"), nil
		}
		if name == "git" && len(args) > 0 && args[0] == "rev-parse" {
			return []byte(sha + "\n"), nil
		}
		return []byte(""), nil
	}
	t.Cleanup(func() { bot.WaitIdleForTest(srv.bot, 5*time.Second) })

	sid, csrf, err := srv.LoginAs("member-1", "M", config.WebRoleMember)
	if err != nil {
		t.Fatal(err)
	}
	form := url.Values{"csrf": {csrf}, "owner": {"acme"}, "repo": {"app"}}
	req := httptest.NewRequest(http.MethodPost, "/projects/proj/commits/"+sha+"/review", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.AddCookie(&http.Cookie{Name: sessionCookieName, Value: sid})
	w := httptest.NewRecorder()
	srv.Handler().ServeHTTP(w, req)
	if w.Code != http.StatusFound && w.Code != http.StatusSeeOther {
		t.Fatalf("status=%d body=%s loc=%s", w.Code, w.Body.String(), w.Header().Get("Location"))
	}
	tid := webUnitFromLocation(t, w.Header().Get("Location"))
	e, ok := srv.sessions.Get(tid)
	if !ok || e.Project != "proj" {
		t.Fatalf("session missing: ok=%v %+v", ok, e)
	}
	if e.Goal == "" || (!strings.Contains(e.Goal, "Fixture") && !strings.Contains(e.Goal, "abcdef0")) {
		t.Fatalf("goal=%q", e.Goal)
	}
}

func TestCommitReviewFeatureOff404(t *testing.T) {
	srv, _, _ := authOnServer(t) // startSessions false
	sid, csrf, err := srv.LoginAs("member-1", "M", config.WebRoleMember)
	if err != nil {
		t.Fatal(err)
	}
	form := url.Values{"csrf": {csrf}, "owner": {"acme"}, "repo": {"app"}}
	req := httptest.NewRequest(http.MethodPost, "/projects/proj/commits/abcdef0/review", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.AddCookie(&http.Cookie{Name: sessionCookieName, Value: sid})
	w := httptest.NewRecorder()
	srv.Handler().ServeHTTP(w, req)
	if w.Code != http.StatusNotFound {
		t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
	}
}

func TestCommitDetailReviewButton(t *testing.T) {
	srv, cfg, _ := authOnServer(t)
	cfg.WebAuth.Features.StartSessions = true
	if err := cfg.SetProjectGitHubRepos("proj", []config.GitHubRepoRef{{Owner: "acme", Repo: "app"}}); err != nil {
		t.Fatal(err)
	}
	// Admins see all projects; members need project allowlist (not set for member-1).
	ws := workflowServer(t)
	srv.ghRunner = ws.ghRunner
	const sha = "abcdef0123456789abcdef0123456789abcdef01"
	sid, _, err := srv.LoginAs("admin-1", "Admin", config.WebRoleAdmin)
	if err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodGet, "/projects/proj/commits/"+sha+"?owner=acme&repo=app", nil)
	req.AddCookie(&http.Cookie{Name: sessionCookieName, Value: sid})
	w := httptest.NewRecorder()
	srv.Handler().ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
	}
	body := w.Body.String()
	if !strings.Contains(body, "Review in new session") {
		t.Fatalf("missing review button: %s", body)
	}
	if strings.Contains(body, "Requires member role") {
		t.Fatal("should show review button when startSessions on")
	}
}

func TestCommitsListPagination(t *testing.T) {
	srv := workflowServer(t)
	orig := srv.ghRunner
	// Page size is 50; return 51 lines so page 1 shows Next.
	makeLog := func(start, n int) []byte {
		var b strings.Builder
		for i := range n {
			sha := fmt.Sprintf("%040x", start+i)
			fmt.Fprintf(&b, "%s\x1fCommit %d\x1fAlice\x1fa@ex.com\x1f2026-07-20T12:00:00Z\n", sha, start+i)
		}
		return []byte(b.String())
	}
	var lastSkip, lastN string
	srv.ghRunner = func(ctx context.Context, dir, name string, args ...string) ([]byte, error) {
		if name == "git" && len(args) > 0 && args[0] == "log" {
			lastSkip, lastN = "0", ""
			for i, a := range args {
				if a == "-n" && i+1 < len(args) {
					lastN = args[i+1]
				}
				if a == "--skip" && i+1 < len(args) {
					lastSkip = args[i+1]
				}
			}
			// Simulate enough history for two pages: total 60 commits.
			limit, _ := strconv.Atoi(lastN)
			skip, _ := strconv.Atoi(lastSkip)
			remain := 60 - skip
			if remain < 0 {
				remain = 0
			}
			if limit > remain {
				limit = remain
			}
			return makeLog(skip, limit), nil
		}
		return orig(ctx, dir, name, args...)
	}

	req := httptest.NewRequest(http.MethodGet, "/projects/proj/commits?owner=acme&repo=app", nil)
	w := httptest.NewRecorder()
	srv.Handler().ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
	}
	body := w.Body.String()
	if lastN != "51" { // pageSize+1 for has-next probe
		t.Fatalf("want -n 51 got %q", lastN)
	}
	if lastSkip != "0" {
		t.Fatalf("want skip 0 got %q", lastSkip)
	}
	if !strings.Contains(body, `aria-label="Commits pagination"`) {
		t.Fatal("expected pager on multi-page list")
	}
	if !strings.Contains(body, `commits <span class="pager-num mono">1–50</span>`) ||
		!strings.Contains(body, `page <span class="pager-num mono">1</span>`) {
		t.Fatalf("missing range readout: %s", body)
	}
	if !strings.Contains(body, `page=2`) || !strings.Contains(body, `data-pager-next rel="next"`) {
		t.Fatalf("missing next (Older) link: %s", body)
	}
	// Resolved ref stays on the pager. This fixture has no origin branch, so HEAD.
	if !strings.Contains(body, `ref=HEAD`) {
		t.Fatalf("pager missing resolved ref: %s", body)
	}
	if strings.Contains(body, `data-pager-prev rel="prev"`) { // page 1: Newer renders disabled
		t.Fatal("page 1 must not link a newer page")
	}
	if strings.Contains(body, "Commit 50") { // 0-based index 50 is page 2
		t.Fatal("page 1 must not include commit 50")
	}
	if !strings.Contains(body, "Commit 0") || !strings.Contains(body, "Commit 49") {
		t.Fatalf("page 1 should include commits 0..49: %s", body)
	}

	req = httptest.NewRequest(http.MethodGet, "/projects/proj/commits?owner=acme&repo=app&page=2", nil)
	w = httptest.NewRecorder()
	srv.Handler().ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("page2 status=%d", w.Code)
	}
	body = w.Body.String()
	if lastSkip != "50" {
		t.Fatalf("page 2 want skip 50 got %q", lastSkip)
	}
	if !strings.Contains(body, `commits <span class="pager-num mono">51–60</span>`) ||
		!strings.Contains(body, `page <span class="pager-num mono">2</span>`) {
		t.Fatalf("page 2 missing range readout: %s", body)
	}
	if !strings.Contains(body, `page=1`) || !strings.Contains(body, `data-pager-prev rel="prev"`) {
		t.Fatalf("page 2 missing prev (Newer) link: %s", body)
	}
	if !strings.Contains(body, "Commit 50") {
		t.Fatalf("page 2 missing later commits: %s", body)
	}
	// 60 total → page 2 has 10 rows, no third page; Older renders disabled.
	if strings.Contains(body, `page=3`) || strings.Contains(body, `data-pager-next rel="next"`) {
		t.Fatal("should not offer page 3 when history ends")
	}
}

func TestCommitsDefaultRefPrimary(t *testing.T) {
	srv := workflowServer(t)
	projPath, ok := srv.cfg.ProjectPath("proj")
	if !ok {
		t.Fatal("proj path")
	}
	// Same as worktree create: prefer origin/main when the tracking ref exists.
	cmd := exec.Command("git", "-C", projPath, "update-ref", "refs/remotes/origin/main", "HEAD")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("update-ref origin/main: %v\n%s", err, out)
	}

	var logRef string
	orig := srv.ghRunner
	srv.ghRunner = func(ctx context.Context, dir, name string, args ...string) ([]byte, error) {
		if name == "git" && len(args) > 0 && args[0] == "log" {
			if len(args) > 0 {
				logRef = args[len(args)-1]
			}
		}
		return orig(ctx, dir, name, args...)
	}

	req := httptest.NewRequest(http.MethodGet, "/projects/proj/commits?owner=acme&repo=app", nil)
	w := httptest.NewRecorder()
	srv.Handler().ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
	}
	body := w.Body.String()
	if !strings.Contains(body, `<option value="origin/main" selected>origin/main</option>`) {
		t.Fatalf("default ref dropdown want origin/main selected: %s", body)
	}
	if !strings.Contains(body, `· ref <span class="mono">origin/main</span>`) {
		t.Fatalf("default ref banner want origin/main: %s", body)
	}
	if logRef != "origin/main" {
		t.Fatalf("git log ref=%q want origin/main", logRef)
	}

	// Explicit ref still wins.
	req = httptest.NewRequest(http.MethodGet, "/projects/proj/commits?owner=acme&repo=app&ref=HEAD", nil)
	w = httptest.NewRecorder()
	srv.Handler().ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("explicit status=%d", w.Code)
	}
	if !strings.Contains(w.Body.String(), `<option value="HEAD" selected>HEAD</option>`) {
		t.Fatalf("explicit ref=HEAD not honored: %s", w.Body.String())
	}
	if logRef != "HEAD" {
		t.Fatalf("git log ref=%q want HEAD", logRef)
	}
}

func TestCommitsFetch(t *testing.T) {
	srv := workflowServer(t)
	var fetched bool
	orig := srv.ghRunner
	srv.ghRunner = func(ctx context.Context, dir, name string, args ...string) ([]byte, error) {
		if name == "git" && len(args) > 0 && args[0] == "fetch" {
			fetched = true
			if strings.Join(args, " ") != "fetch --all --prune" {
				t.Fatalf("fetch args %v", args)
			}
			return []byte(""), nil
		}
		return orig(ctx, dir, name, args...)
	}
	form := url.Values{
		"owner": {"acme"},
		"repo":  {"app"},
		"ref":   {"origin/main"},
	}
	req := httptest.NewRequest(http.MethodPost, "/projects/proj/commits/fetch", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	w := httptest.NewRecorder()
	srv.Handler().ServeHTTP(w, req)
	if w.Code != http.StatusFound && w.Code != http.StatusSeeOther {
		t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
	}
	if !fetched {
		t.Fatal("expected git fetch")
	}
	loc := w.Header().Get("Location")
	if !strings.Contains(loc, "/projects/proj/commits?") {
		t.Fatalf("Location=%q", loc)
	}
	if !strings.Contains(loc, "ok=") || !strings.Contains(loc, "owner=acme") || !strings.Contains(loc, "repo=app") {
		t.Fatalf("Location missing flash/repo params: %q", loc)
	}
	if !strings.Contains(loc, "ref=origin") { // origin%2Fmain or origin/main
		t.Fatalf("Location missing ref: %q", loc)
	}

	// Flash lands on the list page.
	req = httptest.NewRequest(http.MethodGet, loc, nil)
	w = httptest.NewRecorder()
	srv.Handler().ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("list status=%d", w.Code)
	}
	if !strings.Contains(w.Body.String(), "Fetched remotes") {
		t.Fatalf("missing flash: %s", w.Body.String())
	}
}

// Multi-repo folder layout: project path is not a git root; each catalog entry
// is a child checkout named after the GitHub repo.
func TestCommitsMultiRepoFolder(t *testing.T) {
	srv, cfg, _ := testServer(t)
	root, ok := cfg.ProjectPath("proj")
	if !ok {
		t.Fatal("proj path")
	}
	// Parent is not a git repo.
	if gitworktree.IsRepo(root) {
		t.Fatal("parent must not be a git root")
	}
	appDir := filepath.Join(root, "app")
	apiDir := filepath.Join(root, "api")
	if err := execGitInit(t, appDir); err != nil {
		t.Fatal(err)
	}
	if err := execGitInit(t, apiDir); err != nil {
		t.Fatal(err)
	}
	if err := cfg.SetProjectGitHubRepos("proj", []config.GitHubRepoRef{
		{Owner: "acme", Repo: "app"},
		{Owner: "acme", Repo: "api"},
	}); err != nil {
		t.Fatal(err)
	}

	var logDirs []string
	srv.ghRunner = func(ctx context.Context, dir, name string, args ...string) ([]byte, error) {
		if name == "git" && len(args) > 0 && args[0] == "log" {
			logDirs = append(logDirs, dir)
			return []byte("abcdef0123456789\x1fFrom " + filepath.Base(dir) + "\x1fAlice\x1fa@ex.com\x1f2026-07-20T12:00:00Z\n"), nil
		}
		if name == "git" && len(args) > 0 && args[0] == "fetch" {
			return []byte(""), nil
		}
		return []byte(""), nil
	}

	h := srv.Handler()
	// Default catalog entry → app child.
	req := httptest.NewRequest(http.MethodGet, "/projects/proj/commits", nil)
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("default status=%d body=%s", w.Code, w.Body.String())
	}
	body := w.Body.String()
	if !strings.Contains(body, "From app") {
		t.Fatalf("default list want app commits: %s", body)
	}
	if !strings.Contains(body, "acme/app") {
		t.Fatalf("missing active repo banner: %s", body)
	}

	// Explicit api selection → api child.
	req = httptest.NewRequest(http.MethodGet, "/projects/proj/commits?owner=acme&repo=api", nil)
	w = httptest.NewRecorder()
	h.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("api status=%d body=%s", w.Code, w.Body.String())
	}
	body = w.Body.String()
	if !strings.Contains(body, "From api") {
		t.Fatalf("api list want api commits: %s", body)
	}
	if len(logDirs) < 2 {
		t.Fatalf("expected git log in both children, dirs=%v", logDirs)
	}
	if filepath.Base(logDirs[0]) != "app" || filepath.Base(logDirs[1]) != "api" {
		t.Fatalf("log dirs=%v", logDirs)
	}

	// Missing child → error flash, not 500.
	req = httptest.NewRequest(http.MethodGet, "/projects/proj/commits?owner=acme&repo=missing", nil)
	// not in catalog
	w = httptest.NewRecorder()
	h.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("missing catalog status=%d", w.Code)
	}
	if !strings.Contains(w.Body.String(), "not in project catalog") && !strings.Contains(w.Body.String(), "not in project") {
		// ResolveRepoPicker error message
		if !strings.Contains(w.Body.String(), "catalog") {
			t.Fatalf("want catalog error: %s", w.Body.String())
		}
	}
}

// Feature-first hubs are retired: /commits and /issues redirect to the
// project launcher (projects are picked first, then the feature).
func TestCommitsIndex(t *testing.T) {
	srv := workflowServer(t)
	h := srv.Handler()
	req := httptest.NewRequest(http.MethodGet, "/commits", nil)
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	if w.Code != http.StatusFound && w.Code != http.StatusSeeOther {
		t.Fatalf("status=%d want redirect", w.Code)
	}
	if loc := w.Header().Get("Location"); loc != "/" {
		t.Fatalf("Location=%q want /", loc)
	}
}

func TestIssuesIndexNav(t *testing.T) {
	srv, _, _ := testServer(t)
	req := httptest.NewRequest(http.MethodGet, "/issues", nil)
	w := httptest.NewRecorder()
	srv.Handler().ServeHTTP(w, req)
	if w.Code != http.StatusFound && w.Code != http.StatusSeeOther {
		t.Fatalf("status=%d want redirect", w.Code)
	}
	if loc := w.Header().Get("Location"); loc != "/" {
		t.Fatalf("Location=%q want /", loc)
	}
}

func TestClickUpListAndDetail(t *testing.T) {
	srv := workflowServer(t)
	if err := srv.cfg.SetProjectClickUp("proj", true, "123", "155", "DEV", "cu-key", false); err != nil {
		t.Fatal(err)
	}
	srv.clickupNew = func(apiKey string) *clickup.Client {
		c := clickup.New(apiKey)
		// Use httptest via override - inject via Base on first call is hard;
		// instead stub with a real httptest in the client factory.
		mux := http.NewServeMux()
		mux.HandleFunc("/api/v2/list/155/task", func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Query().Get("order_by") != "updated" {
				t.Errorf("order_by=%s", r.URL.Query().Get("order_by"))
			}
			if r.URL.Query().Get("include_closed") != "true" {
				t.Errorf("include_closed=%s", r.URL.Query().Get("include_closed"))
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"tasks": []map[string]any{
					{"id": "abc", "custom_id": "DEV-1", "name": "One", "status": map[string]string{"status": "open"}, "url": "https://app.clickup.com/t/abc"},
				},
			})
		})
		mux.HandleFunc("/api/v2/task/DEV-1", func(w http.ResponseWriter, r *http.Request) {
			_ = json.NewEncoder(w).Encode(map[string]any{
				"id": "abc", "custom_id": "DEV-1", "name": "One",
				"status":               map[string]string{"status": "open"},
				"url":                  "https://app.clickup.com/t/abc",
				"markdown_description": "hello",
			})
		})
		ts := httptest.NewServer(mux)
		t.Cleanup(ts.Close)
		c.Base = ts.URL
		c.HTTP = ts.Client()
		return c
	}
	sid, _, err := srv.LoginAs("member-1", "M", config.WebRoleMember)
	if err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodGet, "/projects/proj/clickup", nil)
	req.AddCookie(&http.Cookie{Name: "gw_session", Value: sid})
	w := httptest.NewRecorder()
	srv.Handler().ServeHTTP(w, req)
	if w.Code != 200 {
		t.Fatalf("list status=%d body=%s", w.Code, w.Body.String())
	}
	body := w.Body.String()
	if !strings.Contains(body, "DEV-1") || !strings.Contains(body, "page-clickup-list") {
		t.Fatalf("list body missing task: %s", body[:min(400, len(body))])
	}
	for _, extra := range []string{
		` · <a href="/projects/proj/issues">GitHub issues</a>`,
		` · <a href="/projects/proj">Overview</a>`,
	} {
		if strings.Contains(body, extra) {
			t.Fatalf("clickup title must not include %q", extra)
		}
	}
	assertNavActive(t, body, "ClickUp")
	if !strings.Contains(body, `data-icon="clickup" class="active">`) {
		t.Fatal("ClickUp nav missing data-icon")
	}
	if !strings.Contains(body, `M2 18.439l3.69-2.828`) {
		t.Fatal("ClickUp nav reused the issues icon")
	}
	req = httptest.NewRequest(http.MethodGet, "/projects/proj/clickup/DEV-1", nil)
	req.AddCookie(&http.Cookie{Name: "gw_session", Value: sid})
	w = httptest.NewRecorder()
	srv.Handler().ServeHTTP(w, req)
	if w.Code != 200 {
		t.Fatalf("detail status=%d", w.Code)
	}
	if !strings.Contains(w.Body.String(), "page-clickup-detail") {
		t.Fatalf("detail missing marker")
	}
}
