package web

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/acoshift/grokwork/internal/audit"
	"github.com/acoshift/grokwork/internal/bot"
	"github.com/acoshift/grokwork/internal/config"
	"github.com/acoshift/grokwork/internal/quickreview"
	"github.com/acoshift/grokwork/internal/sessionstore"
)

const apiPR = "/prs/acme/app/9"

func prServer(t *testing.T) (*Server, *bot.Bot, webAPIClient) {
	t.Helper()
	srv, b := addressEnabledServer(t)
	t.Cleanup(func() { bot.WaitIdleForTest(b, 5*time.Second) })
	return srv, b, webAPIAs(t, srv, "member-1", config.WebRoleMember)
}

func seedPRSession(t *testing.T, srv *Server, id string) {
	t.Helper()
	e := sessionstore.Entry{Project: "proj", Goal: "work on the PR"}
	e.UpsertPR(sessionstore.TrackedPR{Owner: "acme", Repo: "app", Number: 9, State: "OPEN", HeadRef: "feat"})
	if err := srv.sessions.Set(id, e); err != nil {
		t.Fatal(err)
	}
}

// wantWebUnit returns a session that was just made. Work from a pull request
// streams on its own page and never opens a Discord thread.
func wantWebUnit(t *testing.T, srv *Server, got webAPIReply) (string, sessionstore.Entry) {
	t.Helper()
	got.want(t, http.StatusOK)
	id := got.str("sessionId")
	if !strings.HasPrefix(id, "w_") || got.body["created"] != true {
		t.Fatalf("body=%s", got.raw)
	}
	e := mustEntry(t, srv, id)
	e.NormalizePRs()
	return id, e
}

func TestWebAPIPRDispatchStartsAWebUnit(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		path, audit, kind, goal string
		reuses, review          bool
	}{
		{"/address-ci", audit.ActionSessionStart, "address_ci", "acme/app#9", true, false},
		{"/address-review", audit.ActionSessionStart, "address_review", "acme/app#9", true, false},
		{"/resolve-conflicts", audit.ActionSessionStart, "resolve_conflicts", "Resolve conflicts", false, false},
		{"/agent-review", audit.ActionPRReviewStart, "", "acme/app#9", false, true},
	} {
		t.Run(tc.path, func(t *testing.T) {
			t.Parallel()
			srv, b, c := prServer(t)
			threads := &bot.FakeThreadAPI{NextTh: "no-thread"}
			bot.SetThreadAPIForTest(b, threads)
			id, e := wantWebUnit(t, srv, c.post(t, apiPR+tc.path, map[string]any{"project": "proj"}))
			// A review does not track the pull request.
			if tracks := len(e.PRs) == 1 && e.PRs[0].Number == 9; tracks == tc.review || !strings.Contains(e.Goal, tc.goal) || e.IsPRReview() != tc.review {
				t.Fatalf("entry=%+v", e)
			}
			if threads.StartCount() != 0 {
				t.Fatal("opened a Discord thread")
			}
			ev := wantAuditRow(t, c, tc.audit, true)
			if ev.Detail["threadId"] != id || (tc.kind != "" && ev.Detail["kind"] != tc.kind) {
				t.Fatalf("detail=%v", ev.Detail)
			}
			bot.WaitIdleForTest(b, 5*time.Second)

			// A session of its own must not take over a later Address.
			if !tc.reuses {
				if tc.review {
					if hits := b.FindByPR("proj", "acme", "app", 9, true); len(hits) != 1 || hits[0].SessionKind != sessionstore.SessionKindImportedPR {
						t.Fatalf("offered for reuse: %+v", hits)
					}
				}
				seedPRSession(t, srv, "bound-1")
				if again, _ := wantWebUnit(t, srv, c.post(t, apiPR+tc.path, map[string]any{"project": "proj"})); again == "bound-1" {
					t.Fatal("reused the session that owns the PR")
				}
			}
		})
	}
}

// The findings go to the session that opened the pull request, though it is done and
// another one tracks it too.
func TestWebAPIReviewNeed(t *testing.T) {
	t.Parallel()
	srv, b, c := prServer(t)
	seedPRSession(t, srv, "work")
	detail := c.get(t, apiPR+"?project=proj").want(t, http.StatusOK).body
	if q := detail["quickReview"].(map[string]any); q["need"] != nil {
		t.Fatalf("an answer without a review: %v", q)
	}
	head, _ := detail["headSha"].(string)
	pr := quickreview.PR{Project: "proj", Owner: "acme", Repo: "app", Number: 9}
	if err := b.QuickReviews().Update(pr, time.Now(), func(r *quickreview.Record) {
		r.HeadSHA, r.At, r.Review = head, time.Now(), quickreview.Review{Summary: "s", Person: quickreview.NeedNone}
		r.Rules = quickreview.Rate(quickreview.Change{Files: []quickreview.File{{Path: "pay/a.go", Patch: "@@ -1 +1 @@\n+b"}}}, quickreview.RuleInput{})
	}); err != nil {
		t.Fatal(err)
	}
	q := c.get(t, apiPR+"?project=proj").want(t, http.StatusOK).body["quickReview"].(map[string]any)
	reasons, _ := q["reasons"].([]any)
	if q["need"] != quickreview.NeedFull || len(reasons) < 2 {
		t.Fatalf("quickReview=%v", q)
	}
	if first := reasons[len(reasons)-1].(map[string]any); first["text"] == "" || first["need"] != quickreview.NeedLook {
		t.Fatalf("reasons=%v", reasons)
	}
}

func TestWebAPIFixFindings(t *testing.T) {
	t.Parallel()
	srv, b, c := prServer(t)
	body := map[string]any{"project": "proj"}
	c.post(t, apiPR+"/fix-findings", body).refused(t, http.StatusBadRequest, "no findings")
	wantAuditRow(t, c, audit.ActionSessionStart, false)

	head, _ := c.get(t, apiPR+"?project=proj").want(t, http.StatusOK).body["headSha"].(string)
	pr := quickreview.PR{Project: "proj", Owner: "acme", Repo: "app", Number: 9}
	review := func(head string) {
		if err := b.QuickReviews().Update(pr, time.Now(), func(r *quickreview.Record) {
			*r = quickreview.Record{PR: pr, HeadSHA: head, At: time.Now(), Review: quickreview.Review{
				Summary: "s", Findings: []quickreview.Finding{{Severity: quickreview.High, File: "pay.go", Line: 12, Title: "Pays twice", Detail: "On a retry."}},
			}}
		}); err != nil {
			t.Fatal(err)
		}
	}
	review("older")
	c.post(t, apiPR+"/fix-findings", body).refused(t, http.StatusBadRequest, "earlier commit")

	review(head)
	seedPRSession(t, srv, "other")
	seedPRSession(t, srv, "author")
	if _, _, err := srv.sessions.Patch("author", func(e *sessionstore.Entry) {
		e.WorktreeBranch, e.Label, e.LabelManual = "feat", sessionstore.LabelDone, true
		e.UpdatedAt = "2020-01-01T00:00:00Z"
	}); err != nil {
		t.Fatal(err)
	}
	got := c.post(t, apiPR+"/fix-findings", body).want(t, http.StatusOK)
	if got.str("sessionId") != "author" || got.body["created"] != false {
		t.Fatalf("body=%s", got.raw)
	}
	if ev := wantAuditRow(t, c, audit.ActionSessionStart, true); ev.Detail["kind"] != "fix_findings" {
		t.Fatalf("detail=%v", ev.Detail)
	}
	// What is known of the pull request stays, or it would drop off the ready list
	// and the next send would not find this session by its branch.
	if e := mustEntry(t, srv, "author"); e.PRs[0].HeadSHA != head || e.PRs[0].HeadRef == "" {
		t.Fatalf("pr=%+v", e.PRs[0])
	}
	prompt := waitTurnPrompt(t, srv, "author")
	for _, want := range []string{"`pay.go`:12", "Pays twice", "On a retry.", "Check each finding", "Do not merge"} {
		if !strings.Contains(prompt, want) {
			t.Errorf("prompt lacks %q", want)
		}
	}
	if q, _ := c.get(t, apiPR+"?project=proj").want(t, http.StatusOK).body["quickReview"].(map[string]any); q["fixSession"] != "author" {
		t.Fatalf("quickReview=%v", q)
	}
	bot.WaitIdleForTest(b, 5*time.Second)

	// Without a session that can take it, there is a new one.
	for _, id := range []string{"author", "other"} {
		if _, _, err := srv.sessions.Patch(id, func(e *sessionstore.Entry) { e.Label, e.LabelManual = sessionstore.LabelAbandoned, true }); err != nil {
			t.Fatal(err)
		}
	}
	if _, e := wantWebUnit(t, srv, c.post(t, apiPR+"/fix-findings", body)); !strings.HasPrefix(e.Goal, "Fix findings acme/app#9") {
		t.Fatalf("goal=%q", e.Goal)
	}
}

func TestWebAPIPRAddressTarget(t *testing.T) {
	t.Parallel()
	srv, b, c := prServer(t)
	seedPRSession(t, srv, "bound-1")
	got := c.post(t, apiPR+"/address-ci", map[string]any{"project": "proj"}).want(t, http.StatusOK)
	if got.str("sessionId") != "bound-1" || got.body["created"] != false {
		t.Fatalf("one bound session is not reused: %s", got.raw)
	}
	bot.WaitIdleForTest(b, 5*time.Second)
	wantWebUnit(t, srv, c.post(t, apiPR+"/address-ci", map[string]any{"project": "proj", "forceNew": true}))
	bot.WaitIdleForTest(b, 5*time.Second)
	// Two sessions now own the PR, so the person has to say which.
	c.post(t, apiPR+"/address-ci", map[string]any{"project": "proj"}).refused(t, http.StatusBadRequest, "multiple sessions")
	wantAuditRow(t, c, audit.ActionSessionStart, false)
	got = c.post(t, apiPR+"/address-ci", map[string]any{"project": "proj", "threadId": "bound-1"}).want(t, http.StatusOK)
	if got.str("sessionId") != "bound-1" {
		t.Fatalf("body=%s", got.raw)
	}
}

func TestWebAPIPRAddressQueueFull(t *testing.T) {
	srv, b, c := prServer(t)
	seedPRSession(t, srv, "full")
	for _, id := range []string{"a", "b", "c", "d", "e"} {
		if err := bot.SeedQueuedFollowupForTest(b, "full", "proj", id, "member-1", "M", "more"); err != nil {
			t.Fatal(err)
		}
	}
	t.Cleanup(func() { bot.FinishRunForTest(b, "full") })
	c.post(t, apiPR+"/address-ci", map[string]any{"project": "proj"}).refused(t, http.StatusBadRequest, "queue")
	wantAuditRow(t, c, audit.ActionSessionStart, false)
}

// Picking a model costs money, so it needs a builder. The default does not.
func TestWebAPIPRDispatchModelGate(t *testing.T) {
	t.Parallel()
	for _, path := range []string{"/address-ci", "/address-review", "/agent-review", "/ask", "/resolve-conflicts"} {
		t.Run(path, func(t *testing.T) {
			t.Parallel()
			srv, _, _ := prServer(t)
			if err := srv.cfg.AddProjectAllowedUser("proj", "member-2"); err != nil {
				t.Fatal(err)
			}
			if err := srv.cfg.SetProjectCapabilityByUser("proj", "member-2", "investigator"); err != nil {
				t.Fatal(err)
			}
			c := webAPIAs(t, srv, "member-2", config.WebRoleMember)
			before := srv.sessions.Count()
			body := map[string]any{"project": "proj", "prompt": "why?", "model": "claude-opus-5-high"}
			c.post(t, apiPR+path, body).refused(t, http.StatusBadRequest, "not allowed to pick a model")
			if srv.sessions.Count() != before {
				t.Fatal("a refused start made a session")
			}
			delete(body, "model")
			c.post(t, apiPR+path, body).want(t, http.StatusOK)
		})
	}
}

func TestWebAPIPRAddressReviewReadsTheComments(t *testing.T) {
	t.Parallel()
	const noThreads = `{"data":{"repository":{"pullRequest":{"reviewThreads":{"nodes":[]}}}}}`
	for _, tc := range []struct {
		name, view string
		graphql    func(string) ([]byte, error)
		want       []string
		refusal    string
	}{
		{name: "inline", want: []string{"please handle nil", "Do not merge"}},
		{
			name: "conversation only",
			view: `{"number":9,"url":"https://github.com/acme/app/pull/9","title":"CI PR","state":"OPEN",
				"comments":[{"author":{"login":"beam"},"body":"please rework the retry logic","url":"https://gh/c1","createdAt":"2026-07-21T09:00:00Z"}]}`,
			graphql: func(string) ([]byte, error) { return []byte(noThreads), nil },
			want:    []string{"No unresolved inline review threads.", "PR conversation", "beam", "please rework the retry logic"},
		},
		{
			name: "nothing to do", view: "{}",
			graphql: func(string) ([]byte, error) { return []byte(noThreads), nil },
			refusal: "no unresolved",
		},
		{
			name: "GitHub fails", view: "{}",
			graphql: func(string) ([]byte, error) { return nil, context.DeadlineExceeded },
			refusal: "could not list review comments",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			srv, _, c := prServer(t)
			inner := srv.ghRunner
			srv.ghRunner = func(ctx context.Context, dir, name string, args ...string) ([]byte, error) {
				joined := strings.Join(args, " ")
				if tc.graphql != nil && strings.Contains(joined, "graphql") {
					return tc.graphql(joined)
				}
				if tc.view != "" && strings.Contains(joined, "pr view") {
					return []byte(tc.view), nil
				}
				return inner(ctx, dir, name, args...)
			}
			before := srv.sessions.Count()
			got := c.post(t, apiPR+"/address-review", map[string]any{"project": "proj"})
			if tc.refusal != "" {
				got.refused(t, http.StatusBadRequest, tc.refusal)
				wantAuditRow(t, c, audit.ActionSessionStart, false)
				if srv.sessions.Count() != before {
					t.Fatal("a refused start made a session")
				}
				return
			}
			id, _ := wantWebUnit(t, srv, got)
			prompt := waitTurnPrompt(t, srv, id)
			for _, want := range tc.want {
				if !strings.Contains(prompt, want) {
					t.Errorf("prompt misses %q:\n%s", want, prompt)
				}
			}
		})
	}
}

func TestWebAPIPRResolveConflictsRefusals(t *testing.T) {
	for _, tc := range []struct{ name, state, head, message string }{
		{"protected head", "OPEN", "main", "protected"},
		{"closed", "CLOSED", "feat", "closed"},
		{"merged", "MERGED", "feat", "merged"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv, _, c := prServer(t)
			installBranchView(t, srv, tc.state, tc.head)
			before := srv.sessions.Count()
			c.post(t, apiPR+"/resolve-conflicts", map[string]any{"project": "proj"}).refused(t, http.StatusBadRequest, tc.message)
			wantAuditRow(t, c, audit.ActionSessionStart, false)
			if srv.sessions.Count() != before {
				t.Fatal("a refused start made a session")
			}
		})
	}
}

func TestWebAPIPRUpdateBranch(t *testing.T) {
	const moved = "cccccccccccccccccccccccccccccccccccccccc"
	for _, tc := range []struct {
		name, head, status, mergeable, method, expected, template, message string
	}{
		{"rebase", "feat", "BEHIND", "MERGEABLE", "rebase", branchHead, "builder", ""},
		{"conflict", "feat", "DIRTY", "CONFLICTING", "merge", branchHead, "builder", "Resolve conflicts"},
		{"up to date", "feat", "CLEAN", "MERGEABLE", "merge", branchHead, "builder", "up to date"},
		{"head moved", "feat", "BEHIND", "MERGEABLE", "merge", moved, "builder", "moved"},
		{"protected", "main", "BEHIND", "MERGEABLE", "merge", branchHead, "builder", "protected"},
		{"unknown method", "feat", "BEHIND", "MERGEABLE", "squash", branchHead, "builder", "merge or rebase"},
		{"no capability", "feat", "BEHIND", "MERGEABLE", "merge", branchHead, "investigator", "not allowed"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv, _, c := prServer(t)
			srv.cfg.WebAuth.Features.GitHubWrites = true
			if err := srv.cfg.SetProjectCapabilityByUser("proj", "member-1", tc.template); err != nil {
				t.Fatal(err)
			}
			var (
				mu    sync.Mutex
				calls []string
			)
			installBranchViewCalls(t, srv, "OPEN", tc.head, &mu, &calls)
			rememberBranch(t, srv, tc.status, tc.mergeable)
			got := c.post(t, apiPR+"/update-branch", map[string]any{"project": "proj", "method": tc.method, "expectedHead": tc.expected})
			mu.Lock()
			mutation := slices.IndexFunc(calls, func(s string) bool { return strings.Contains(s, "graphql") })
			mu.Unlock()
			wantAuditRow(t, c, audit.ActionPRUpdateBranch, tc.message == "")
			if tc.message != "" {
				got.refused(t, http.StatusBadRequest, tc.message)
				if mutation >= 0 {
					t.Fatal("a refused update reached GitHub")
				}
				return
			}
			got.want(t, http.StatusOK)
			if mutation < 0 || !strings.Contains(calls[mutation], "-f method=REBASE") || !strings.Contains(calls[mutation], "-f oid="+branchHead) {
				t.Fatalf("calls=%v", calls)
			}
		})
	}
}

// The page lists every session of the pull request, but only offers the ones
// that may go on with it.
func TestWebAPIPRSessionLists(t *testing.T) {
	t.Parallel()
	srv, _, c := prServer(t)
	seedPRSession(t, srv, "work-pr-9")
	seedPRSession(t, srv, "imported")
	if _, _, err := srv.sessions.Patch("imported", func(e *sessionstore.Entry) {
		e.SessionKind = sessionstore.SessionKindImportedPR
	}); err != nil {
		t.Fatal(err)
	}
	review, _ := wantWebUnit(t, srv, c.post(t, apiPR+"/agent-review", map[string]any{"project": "proj"}))
	ask := c.post(t, apiPR+"/ask", map[string]any{"project": "proj", "prompt": "why?"}).want(t, http.StatusOK).str("sessionId")
	got := c.get(t, apiPR+"?project=proj").want(t, http.StatusOK)
	want := []string{"work-pr-9"}
	if ids := jsonStrings(got.rows("sessions"), "sessionId"); !slices.Equal(ids, want) {
		t.Fatalf("sessions=%v want %v (ask %s)", ids, want, ask)
	}
	if ids := jsonStrings(got.rows("fixHits"), "sessionId"); !slices.Equal(ids, []string{"work-pr-9"}) {
		t.Fatalf("fixHits=%v", ids)
	}
	if run := got.body["deepReview"].(map[string]any)["run"].(map[string]any); run["sessionId"] != review {
		t.Fatalf("deepReview run=%v", run)
	}
}

// A question about a pull request belongs to the person who asked. It is not a
// session anyone works in.
func TestWebAPIPRAsk(t *testing.T) {
	t.Parallel()
	srv, b, c := prServer(t)
	c.post(t, apiPR+"/ask", map[string]any{"project": "proj", "prompt": " "}).refused(t, http.StatusBadRequest, "prompt is required")
	const question = "Does retry cover 429s?"
	id := c.post(t, apiPR+"/ask", map[string]any{"project": "proj", "prompt": question}).want(t, http.StatusOK).str("sessionId")
	e := mustEntry(t, srv, id)
	e.NormalizePRs()
	if !e.IsPRAsk() || len(e.PRs) != 0 || e.WorktreeBranch != "" {
		t.Fatalf("entry=%+v", e)
	}
	wantAuditRow(t, c, audit.ActionPRAskStart, true)
	if auditContains(t, srv, question) {
		t.Fatal("the audit log holds the question")
	}
	bot.WaitIdleForTest(b, 5*time.Second)
	for _, path := range []string{"/sessions?state=all", "/projects/proj/sessions?state=all", "/search?q=" + url.QueryEscape("retry cover"), apiPR + "?project=proj"} {
		if raw := c.get(t, path).want(t, http.StatusOK).raw; strings.Contains(raw, id) {
			t.Errorf("%s shows the question's session", path)
		}
	}
	if hits := b.FindByPR("proj", "acme", "app", 9, true); len(hits) != 0 {
		t.Fatalf("offered for reuse: %+v", hits)
	}
	if got := c.post(t, "/sessions/"+id+"/continue", map[string]any{"prompt": "ship it"}); got.code == http.StatusOK {
		t.Fatal("a question was continued as a session")
	}

	if again := c.post(t, apiPR+"/ask", map[string]any{"project": "proj", "prompt": "and 503s?"}).want(t, http.StatusOK); again.str("sessionId") != id {
		t.Fatalf("a second question opened %s", again.str("sessionId"))
	}
	bot.WaitIdleForTest(b, 5*time.Second)
	// A question can be a screenshot alone, and only the one who asked gets it back.
	shot := []any{attached("private-shot.png", realPNG(t))}
	c.post(t, apiPR+"/ask", map[string]any{"project": "proj", "prompt": "", "attachments": shot}).want(t, http.StatusOK)
	bot.WaitIdleForTest(b, 5*time.Second)
	turns := c.get(t, apiPR+"/ask?project=proj").want(t, http.StatusOK).rows("turns")
	if files := jsonRows(turns[len(turns)-1]["files"]); len(turns) != 3 || len(files) != 1 || files[0]["name"] != "private-shot.png" {
		t.Fatalf("turns=%v", turns)
	}
	file := "/sessions/" + id + "/turns/3/files/private-shot.png"
	c.get(t, file).want(t, http.StatusOK)
	if auditContains(t, srv, "private-shot") {
		t.Fatal("the name of a file reached the audit log")
	}
	if err := srv.cfg.AddProjectAllowedUser("proj", "member-2"); err != nil {
		t.Fatal(err)
	}
	other := webAPIAs(t, srv, "member-2", config.WebRoleMember)
	other.get(t, file).want(t, http.StatusNotFound)
	if raw := other.get(t, apiPR+"/ask?project=proj").want(t, http.StatusOK).raw; strings.Contains(raw, "429s") {
		t.Fatal("someone else's question is shown")
	}
	if got := other.post(t, apiPR+"/ask", map[string]any{"project": "proj", "prompt": "mine"}).want(t, http.StatusOK); got.str("sessionId") == id {
		t.Fatal("two people share one question thread")
	}
}

// The ask thread is polled during a run, so it never asks GitHub.
func TestWebAPIPRAskGetIsLocal(t *testing.T) {
	t.Parallel()
	srv, b, c := prServer(t)
	if raw := c.get(t, apiPR+"/ask?project=proj").want(t, http.StatusOK); len(raw.rows("turns")) != 0 || raw.body["running"] != false {
		t.Fatalf("body=%s", raw.raw)
	}
	id := c.post(t, apiPR+"/ask", map[string]any{"project": "proj", "prompt": "q1"}).want(t, http.StatusOK).str("sessionId")
	bot.WaitIdleForTest(b, 5*time.Second)
	srv.ghRunner = func(_ context.Context, _, name string, args ...string) ([]byte, error) {
		t.Errorf("ask read ran %s %v", name, args)
		return nil, errors.New("no")
	}
	if err := bot.SeedActiveRunForTest(b, id, "proj", "q2", "ask-live-text-xyz"); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { bot.FinishRunForTest(b, id) })
	got := c.get(t, apiPR+"/ask?project=proj").want(t, http.StatusOK)
	if got.body["running"] != true || len(got.rows("turns")) != 1 || !strings.Contains(got.raw, "ask-live-text-xyz") {
		t.Fatalf("body=%s", got.raw)
	}
}
