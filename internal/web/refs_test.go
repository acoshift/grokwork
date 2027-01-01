package web

import (
	"context"
	"errors"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/acoshift/grokwork/internal/checks"
	"github.com/acoshift/grokwork/internal/config"
	"github.com/acoshift/grokwork/internal/sessionstore"
)

// refsServer has the project proj of member-1 with acme/app, and hidden with
// acme/secret, which member-1 cannot see. gh answers for the numbers in answers.
func refsServer(t *testing.T, answers map[string]string) (srv *Server, cfg *config.Config, asked func() []string) {
	t.Helper()
	srv, cfg, _ = actionsServer(t)
	cfg.Projects["hidden"] = config.ProjectConfig{Path: t.TempDir(), AllowedUserIDs: []string{"someone"}}
	if err := cfg.SetProjectGitHubRepos("hidden", []config.GitHubRepoRef{{Owner: "acme", Repo: "secret"}}); err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	var calls []string
	srv.ghRunner = func(_ context.Context, _ string, name string, args ...string) ([]byte, error) {
		line := name + " " + strings.Join(args, " ")
		mu.Lock()
		calls = append(calls, line)
		mu.Unlock()
		if strings.Contains(line, "/actions/runs/") {
			if strings.HasSuffix(line, "/7") {
				return []byte(`{"status":"completed","conclusion":"failure"}`), nil
			}
			return []byte(`{"message":"Not Found","status":"404"}`), nil
		}
		var nodes, errs []string
		for n, body := range answers {
			if !strings.Contains(line, " n"+n+":") {
				continue
			}
			nodes = append(nodes, `"n`+n+`":`+body)
			if body == "null" {
				errs = append(errs, `{"type":"NOT_FOUND","path":["repository","n`+n+`"],"message":"no"}`)
			}
		}
		return []byte(`{"data":{"repository":{` + strings.Join(nodes, ",") + `}},"errors":[` + strings.Join(errs, ",") + `]}`), nil
	}
	return srv, cfg, func() []string {
		mu.Lock()
		defer mu.Unlock()
		return slices.Clone(calls)
	}
}

type refsAnswer struct {
	refs    map[string]map[string]any
	pending []string
}

func askRefs(t *testing.T, c webAPIClient, project string, wait bool, refs ...string) refsAnswer {
	t.Helper()
	got := c.post(t, "/refs", map[string]any{"project": project, "refs": refs, "wait": wait}).want(t, 200)
	out := refsAnswer{refs: map[string]map[string]any{}}
	for k, v := range got.body["refs"].(map[string]any) {
		out.refs[k] = v.(map[string]any)
	}
	for _, v := range got.body["pending"].([]any) {
		out.pending = append(out.pending, v.(string))
	}
	slices.Sort(out.pending)
	return out
}

func (a refsAnswer) status(ref string) string { s, _ := a.refs[ref]["status"].(string); return s }

const (
	openIssue = `{"__typename":"Issue","title":"Slow","issueState":"OPEN"}`
	failingPR = `{"__typename":"PullRequest","title":"Faster","prState":"OPEN","mergeable":"MERGEABLE","commits":{"nodes":[{"commit":{"statusCheckRollup":{"state":"FAILURE"}}}]}}`
	mergedPR  = `{"__typename":"PullRequest","title":"Done","prState":"MERGED","mergeable":"UNKNOWN","commits":{"nodes":[{"commit":{"statusCheckRollup":{"state":"FAILURE"}}}]}}`
)

func TestRefsOfNumbers(t *testing.T) {
	srv, _, asked := refsServer(t, map[string]string{"3": openIssue, "4": failingPR, "5": mergedPR, "6": "null"})
	e := sessionstore.Entry{Project: "proj", OwnerID: "member-1"}
	e.UpsertPR(sessionstore.TrackedPR{Owner: "acme", Repo: "app", Number: 12, State: "OPEN", IsDraft: true, Title: "Draft one"})
	if err := srv.sessions.Set("w_a", e); err != nil {
		t.Fatal(err)
	}
	c := webAPIAs(t, srv, "member-1", config.WebRoleMember)

	// What grokwork tracks is answered at once, in every way to write it.
	got := askRefs(t, c, "proj", false, "#12", "~#12", "app#12", "ACME/app#12", "#3", "~#3", "#6")
	for _, ref := range []string{"#12", "~#12", "app#12", "ACME/app#12"} {
		if got.status(ref) != "Draft" || got.refs[ref]["key"] != "acme/app#12" || got.refs[ref]["href"] != "/prs/acme/app/12" {
			t.Errorf("%s = %v", ref, got.refs[ref])
		}
	}
	// The rest waits, except a number that may be no reference at all.
	if !slices.Equal(got.pending, []string{"#12", "#3", "#6", "ACME/app#12", "app#12", "~#12"}) || got.refs["~#3"] != nil || len(asked()) != 0 {
		t.Fatalf("pending=%v refs=%v asked=%v", got.pending, got.refs, asked())
	}

	got = askRefs(t, c, "proj", true, "#3", "#4", "#5", "#6", "acme/app#4")
	want := map[string]string{"#3": "Open", "#4": "Checks failed", "#5": "Merged", "#6": "Not found", "acme/app#4": "Checks failed"}
	for ref, status := range want {
		if got.status(ref) != status {
			t.Errorf("%s = %v, want %s", ref, got.refs[ref], status)
		}
	}
	if got.refs["#3"]["kind"] != "issue" || got.refs["#3"]["href"] != "/projects/proj/issues/3?repo=acme%2Fapp" || got.refs["#6"]["missing"] != true {
		t.Errorf("issue=%v missing=%v", got.refs["#3"], got.refs["#6"])
	}
	if len(got.pending) != 0 || len(asked()) != 1 {
		t.Fatalf("pending=%v asked=%v", got.pending, asked())
	}
	// Another page does not ask GitHub again.
	if got := askRefs(t, c, "proj", false, "#3", "#4", "#6"); len(got.refs) != 3 || len(asked()) != 1 {
		t.Fatalf("again: refs=%v asked=%d", got.refs, len(asked()))
	}
}

// A chip must not tell anybody that something exists in a project that they cannot see.
func TestRefsHideOtherProjects(t *testing.T) {
	srv, _, asked := refsServer(t, map[string]string{"4": failingPR})
	e := sessionstore.Entry{Project: "hidden", Mode: "case", CaseKey: "HIDDEN-1", Phase: sessionstore.PhaseFixing}
	e.UpsertPR(sessionstore.TrackedPR{Owner: "acme", Repo: "secret", Number: 9, State: "OPEN"})
	if err := srv.sessions.Set("w_hidden", e); err != nil {
		t.Fatal(err)
	}
	if err := srv.sessions.Set("w_private", sessionstore.Entry{Project: "proj", OwnerID: "someone", SessionKind: sessionstore.SessionKindProjectAgent}); err != nil {
		t.Fatal(err)
	}
	refs := []string{"acme/secret#9", "acme/secret#4", "~acme/secret#9", "session:w_hidden", "case:HIDDEN-1", "case:w_hidden", "session:w_private", "session:nobody", "actions:acme/secret/7", "deploy:hidden/x", "checks:hidden/x", "other/lib#4"}
	member := askRefs(t, webAPIAs(t, srv, "member-1", config.WebRoleMember), "proj", true, refs...)
	named := askRefs(t, webAPIAs(t, srv, "member-1", config.WebRoleMember), "hidden", true, append(refs, "#4", "#9")...)
	if len(member.refs)+len(member.pending)+len(named.refs)+len(named.pending) != 0 || len(asked()) != 0 {
		t.Fatalf("member=%v named=%v asked=%v", member, named, asked())
	}
	admin := askRefs(t, webAPIAs(t, srv, "admin-1", config.WebRoleAdmin), "", true, refs...)
	if admin.status("acme/secret#9") != "Open" || admin.status("case:HIDDEN-1") != "Fixing" || admin.status("case:w_hidden") != "Fixing" || admin.status("actions:acme/secret/7") != "Failed" || admin.refs["session:w_private"] != nil {
		t.Fatalf("admin=%v", admin.refs)
	}
}

// With several repositories a number alone could be any of them, and is never guessed.
func TestRefsNeverGuessTheRepository(t *testing.T) {
	srv, cfg, asked := refsServer(t, map[string]string{"4": failingPR})
	if err := cfg.SetProjectGitHubRepos("proj", []config.GitHubRepoRef{{Owner: "acme", Repo: "app"}, {Owner: "acme", Repo: "web"}, {Owner: "other", Repo: "web"}}); err != nil {
		t.Fatal(err)
	}
	c := webAPIAs(t, srv, "member-1", config.WebRoleMember)
	got := askRefs(t, c, "proj", true, "#4", "app#4", "web#4", "other/web#4", "actions:7", "nothing#4")
	if got.refs["#4"] != nil || got.refs["web#4"] != nil || got.refs["actions:7"] != nil || got.refs["nothing#4"] != nil || got.status("app#4") != "Checks failed" || got.status("other/web#4") != "Checks failed" {
		t.Fatalf("refs=%v", got.refs)
	}
	if len(asked()) != 2 {
		t.Fatalf("asked=%v", asked())
	}
	// Without a project, a short name means nothing.
	if got := askRefs(t, c, "", true, "app#4", "#4"); len(got.refs) != 0 {
		t.Fatalf("refs=%v", got.refs)
	}
}

func TestRefsOfPages(t *testing.T) {
	srv, _, _ := refsServer(t, nil)
	c := webAPIAs(t, srv, "member-1", config.WebRoleMember)
	old := time.Now().Add(-48 * time.Hour).UTC().Format(time.RFC3339)
	for id, e := range map[string]sessionstore.Entry{
		"w_done":  {Project: "proj", Label: sessionstore.LabelNeedsReview},
		"w_run":   {Project: "proj"},
		"w_fix":   {Project: "proj", Mode: "case", CaseKey: "PROJ-1", Phase: sessionstore.PhaseInvestigate},
		"w_solve": {Project: "proj", Mode: "case", CaseKey: "PROJ-2", Phase: sessionstore.PhaseClosed, Resolution: "fixed", OpenedAt: old},
		"w_dup":   {Project: "proj", Mode: "case", CaseKey: "PROJ-3", Phase: sessionstore.PhaseClosed, Resolution: "duplicate"},
	} {
		if err := srv.sessions.Set(id, e); err != nil {
			t.Fatal(err)
		}
	}
	cancel, err := srv.bot.InjectActiveRunForTest("w_run", "proj")
	if err != nil {
		t.Fatal(err)
	}
	defer cancel()
	if err := srv.bot.PRChecks().Record(checks.Run{PR: checks.PR{Project: "proj", Owner: "acme", Repo: "app", Number: 1}, SHA: "abc", Status: checks.Passed}); err != nil {
		t.Fatal(err)
	}
	run := srv.bot.PRChecks().Store().List(func(checks.Run) bool { return true })[0]
	want := map[string]string{
		"session:w_done": "Needs review", "session:w_run": "Running",
		"case:PROJ-1": "Investigating", "case:proj-2": "Resolved", "case:PROJ-3": "Closed",
		"checks:proj/" + run.ID: "Passed",
		"actions:acme/app/7":    "Failed", "actions:7": "Failed", "actions:acme/app/8": "Not found",
	}
	refs := []string{"case:w_done", "checks:proj/nope", "nonsense", "session:", "#0", "actions:x", "actions:app/7"}
	for ref := range want {
		refs = append(refs, ref)
	}
	got := askRefs(t, c, "proj", true, refs...)
	for ref, status := range want {
		if got.status(ref) != status {
			t.Errorf("%s = %v, want %s", ref, got.refs[ref], status)
		}
	}
	if len(got.refs) != len(want) {
		t.Errorf("refs=%v", got.refs)
	}
	c.post(t, "/refs", map[string]any{"refs": slices.Repeat([]string{"#1"}, maxRefs+1)}).want(t, 400)
}

// GitHub that does not answer says nothing about a number, above all not that it is
// missing, and the next page asks again.
func TestRefsWhenGitHubIsDown(t *testing.T) {
	srv, _, _ := refsServer(t, nil)
	n := 0
	srv.ghRunner = func(context.Context, string, string, ...string) ([]byte, error) { n++; return nil, errors.New("down") }
	c := webAPIAs(t, srv, "member-1", config.WebRoleMember)
	for range 2 {
		if got := askRefs(t, c, "proj", true, "#4", "actions:7"); len(got.refs) != 0 || len(got.pending) != 0 {
			t.Fatalf("got=%v", got)
		}
	}
	if n != 4 {
		t.Fatalf("asked %d times", n)
	}
}

func TestSessionNamesItsOnlyRepository(t *testing.T) {
	srv, cfg, _ := refsServer(t, nil)
	c := webAPIAs(t, srv, "member-1", config.WebRoleMember)
	repo := func(repos ...sessionstore.SessionRepo) any {
		t.Helper()
		if err := srv.sessions.Set("w_r", sessionstore.Entry{Project: "proj", Repos: repos}); err != nil {
			t.Fatal(err)
		}
		return c.get(t, "/sessions/w_r").want(t, 200).body["repo"]
	}
	app, web := sessionstore.SessionRepo{Name: "app", Branch: "b"}, sessionstore.SessionRepo{Name: "web", Branch: "b"}
	if got := repo(app); got != nil {
		t.Fatalf("one repository in the project: %v", got)
	}
	if err := cfg.SetProjectGitHubRepos("proj", []config.GitHubRepoRef{{Owner: "acme", Repo: "app"}, {Owner: "acme", Repo: "web"}}); err != nil {
		t.Fatal(err)
	}
	if got := repo(app); got != "acme/app" {
		t.Fatalf("repo=%v", got)
	}
	if got := repo(app, web); got != nil {
		t.Fatalf("two repositories: %v", got)
	}
	if got := repo(sessionstore.SessionRepo{Name: "renamed", Branch: "b"}); got != nil {
		t.Fatalf("a folder that is no repository's name: %v", got)
	}
}

// The app opens the pull requests of these repositories itself, so the list may not name
// one of a project that the viewer cannot see.
func TestReposOfVisibleProjects(t *testing.T) {
	srv, cfg, _ := refsServer(t, nil)
	cfg.Projects["twin"] = config.ProjectConfig{Path: t.TempDir(), AllowedUserIDs: []string{"member-1"}}
	if err := cfg.SetProjectGitHubRepos("twin", []config.GitHubRepoRef{{Owner: "Acme", Repo: "App"}, {Owner: "acme", Repo: "web"}}); err != nil {
		t.Fatal(err)
	}
	names := func(c webAPIClient) string {
		t.Helper()
		var out []string
		for _, r := range c.get(t, "/repos").want(t, 200).rows("repos") {
			out = append(out, strings.ToLower(r["owner"].(string)+"/"+r["repo"].(string)))
		}
		slices.Sort(out)
		return strings.Join(out, " ")
	}
	if got := names(webAPIAs(t, srv, "member-1", config.WebRoleMember)); got != "acme/app acme/web" {
		t.Errorf("member: %s", got)
	}
	if got := names(webAPIAs(t, srv, "admin-1", config.WebRoleAdmin)); got != "acme/app acme/secret acme/web" {
		t.Errorf("admin: %s", got)
	}
}

// The poller is up to 90 seconds late, and later while the session works. A chip on an
// open page shows a merge on GitHub before that, and nothing else of what it tracks changes.
func TestRefsSeeAMergeOnGitHub(t *testing.T) {
	answers := map[string]string{"12": failingPR, "13": mergedPR}
	srv, _, asked := refsServer(t, answers)
	e := sessionstore.Entry{Project: "proj", OwnerID: "member-1"}
	for _, n := range []int{12, 13, 14} {
		e.UpsertPR(sessionstore.TrackedPR{Owner: "acme", Repo: "app", Number: n, State: "OPEN", Checks: "✓ 1"})
	}
	e.UpsertPR(sessionstore.TrackedPR{Owner: "acme", Repo: "app", Number: 15, State: "MERGED"})
	if err := srv.sessions.Set("w_a", e); err != nil {
		t.Fatal(err)
	}
	c := webAPIAs(t, srv, "member-1", config.WebRoleMember)
	refs := []string{"#12", "#13", "#14", "#15"}
	status := func(a refsAnswer) string {
		return strings.Join([]string{a.status("#12"), a.status("#13"), a.status("#14"), a.status("#15")}, ", ")
	}
	first := askRefs(t, c, "proj", false, refs...)
	if got := status(first); got != "Open, Open, Open, Merged" || !slices.Equal(first.pending, []string{"#12", "#13", "#14"}) || len(asked()) != 0 {
		t.Fatalf("first: %s pending=%v", got, first.pending)
	}
	// GitHub says nothing of 14, and its answer stays what grokwork knows.
	if got := status(askRefs(t, c, "proj", true, first.pending...)); got != "Open, Merged, Open, " {
		t.Fatalf("with GitHub: %s", got)
	}
	// The record follows, and with it the ship page and everything else.
	merged := false
	for range 200 {
		if e, _ := srv.sessions.Get("w_a"); e.PRs[1].State == "MERGED" && e.PRs[0].State == "OPEN" && e.PRs[2].State == "OPEN" {
			merged = true
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if !merged {
		e, _ := srv.sessions.Get("w_a")
		t.Fatalf("record=%+v", e.PRs)
	}
	if got := askRefs(t, c, "proj", false, "#12", "#13", "#15"); status(got) != "Open, Merged, , Merged" || len(got.pending) != 0 || len(asked()) != 1 {
		t.Fatalf("again: %v asked=%d", got, len(asked()))
	}
}
