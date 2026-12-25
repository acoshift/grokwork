package web

import (
	"context"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/acoshift/grokwork/internal/audit"
	"github.com/acoshift/grokwork/internal/config"
	"github.com/acoshift/grokwork/internal/gitworktree"
	"github.com/acoshift/grokwork/internal/grokrun"
)

// promoteServer is an open server on a real clone whose staging branch takes
// picks, or moves when force is set.
func promoteServer(t *testing.T, force bool) (webAPIClient, string) {
	t.Helper()
	srv, cfg, _ := testServer(t)
	_, main := setupWebCherryPickRepo(t)
	pointProjectAt(t, cfg, main)
	if err := cfg.SetProjectCherryPickConfig("proj", []string{"staging"}, force); err != nil {
		t.Fatal(err)
	}
	return webAPIOpen(srv), main
}

func gitRev(t *testing.T, dir, rev string) string {
	t.Helper()
	sha, err := gitworktreeOutput(t, dir, "rev-parse", "--verify", rev)
	if err != nil {
		t.Fatal(err)
	}
	return strings.TrimSpace(sha)
}

const (
	pickPath      = "/projects/proj/commits/cherrypick"
	forcePushPath = "/projects/proj/commits/force-push"
)

func TestWebAPIForcePush(t *testing.T) {
	c, main := promoteServer(t, true)
	head, old := gitRev(t, main, "HEAD"), gitRev(t, main, "origin/staging")
	push := func(target, sha string) webAPIReply {
		t.Helper()
		return c.post(t, forcePushPath, map[string]any{"owner": "acme", "repo": "app", "target": target, "sha": sha}).want(t, 200)
	}

	fwd := push("staging", head)
	if fwd.body["forced"] != false || fwd.body["noop"] != false || fwd.body["created"] != false {
		t.Fatalf("fast-forward reported as %s", fwd.raw)
	}
	if got := originSHAWeb(t, main, "staging"); got != head {
		t.Fatalf("staging=%s want %s", got, head)
	}
	if again := push("staging", head); again.body["noop"] != true {
		t.Fatalf("second push=%s", again.raw)
	}
	back := push("staging", old)
	if back.body["forced"] != true {
		t.Fatalf("a rewind must say it was forced: %s", back.raw)
	}
	if got := originSHAWeb(t, main, "staging"); got != old {
		t.Fatalf("staging=%s want %s", got, old)
	}
	row := wantAuditRow(t, c, audit.ActionGitForcePush, true)
	if row.Detail["target"] != "staging" || row.Detail["from"] != shortSHA(head) || row.Detail["to"] != shortSHA(old) || row.Detail["forced"] != true {
		t.Fatalf("audit=%+v", row.Detail)
	}

	if err := c.srv.cfg.SetProjectCherryPickConfig("proj", []string{"preview"}, true); err != nil {
		t.Fatal(err)
	}
	if made := push("preview", head); made.body["created"] != true {
		t.Fatalf("new branch=%s", made.raw)
	}
	if got := originSHAWeb(t, main, "preview"); got != head {
		t.Fatalf("preview=%s want %s", got, head)
	}
	if got := gitRev(t, main, "HEAD"); got != head {
		t.Fatalf("the shared checkout moved to %s", got)
	}
	if out, err := gitworktreeOutput(t, main, "status", "--porcelain"); err != nil || out != "" {
		t.Fatalf("the shared checkout is dirty: %q %v", out, err)
	}
}

func TestWebAPICherryPickPushes(t *testing.T) {
	c, main := promoteServer(t, false)
	head := gitRev(t, main, "HEAD")
	before := originSHAWeb(t, main, "staging")
	body := map[string]any{"owner": "acme", "repo": "app", "target": "staging", "shas": []string{head}}
	res := c.post(t, pickPath, body).want(t, 200)
	if res.body["ok"] != true || res.body["noop"] != false {
		t.Fatalf("pick=%s", res.raw)
	}
	if originSHAWeb(t, main, "staging") == before {
		t.Fatal("staging did not move")
	}
	if got := gitRev(t, main, "origin/staging^{tree}"); got != gitRev(t, main, "HEAD^{tree}") {
		t.Fatal("staging does not hold the picked change")
	}
	if row := wantAuditRow(t, c, audit.ActionGitCherryPick, true); row.Detail["target"] != "staging" {
		t.Fatalf("audit=%+v", row.Detail)
	}
	if again := c.post(t, pickPath, body).want(t, 200); again.body["noop"] != true {
		t.Fatalf("second pick=%s", again.raw)
	}
}

func TestWebAPIPromoteRefusals(t *testing.T) {
	pick, main := promoteServer(t, false)
	head := gitRev(t, main, "HEAD")
	forced, forcedMain := promoteServer(t, true)
	forcedHead := gitRev(t, forcedMain, "HEAD")

	for _, tc := range []struct {
		name   string
		c      webAPIClient
		path   string
		body   map[string]any
		reason string
		audit  string // empty when no row is written
	}{
		{"pick a branch that is not listed", pick, pickPath, map[string]any{"target": "main", "shas": []string{head}}, "not allowlisted", audit.ActionGitCherryPick},
		{"pick with no target", pick, pickPath, map[string]any{"shas": []string{head}}, "not allowlisted", audit.ActionGitCherryPick},
		{"pick in a project that force-pushes", forced, pickPath, map[string]any{"target": "staging", "shas": []string{forcedHead}}, "use Force-push", audit.ActionGitCherryPick},
		{"pick in another folder", pick, pickPath, map[string]any{"owner": "acme", "repo": "../secret", "target": "staging", "shas": []string{head}}, "", audit.ActionGitCherryPick},
		{"push in a project that cherry-picks", pick, forcePushPath, map[string]any{"target": "staging", "sha": head}, "use Cherry-pick", audit.ActionGitForcePush},
		{"push a branch that is not listed", forced, forcePushPath, map[string]any{"target": "main", "sha": forcedHead}, "not allowlisted", audit.ActionGitForcePush},
		{"push two commits", forced, forcePushPath, map[string]any{"target": "staging", "shas": []string{forcedHead, forcedHead + "^"}}, "exactly one commit", audit.ActionGitForcePush},
		{"push no commit", forced, forcePushPath, map[string]any{"target": "staging"}, "exactly one commit", audit.ActionGitForcePush},
		{"push in another folder", forced, forcePushPath, map[string]any{"owner": "acme", "repo": "../secret", "target": "staging", "sha": forcedHead}, "", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := tc.c.srv.cfg.Projects["proj"].Path
			staging, primary := originSHAWeb(t, dir, "staging"), originSHAWeb(t, dir, "main")
			tc.c.post(t, tc.path, tc.body).refused(t, 400, tc.reason)
			if originSHAWeb(t, dir, "staging") != staging || originSHAWeb(t, dir, "main") != primary {
				t.Fatal("a refused request moved a branch")
			}
			if tc.audit != "" {
				if row := wantAuditRow(t, tc.c, tc.audit, false); !strings.Contains(row.Error, tc.reason) {
					t.Fatalf("audit=%+v", row)
				}
			}
		})
	}
}

func TestWebAPIPromoteNeedsShip(t *testing.T) {
	srv, cfg, _ := authOnServer(t)
	_, main := setupWebCherryPickRepo(t)
	pointProjectAt(t, cfg, main)
	if err := cfg.SetProjectSafeTeam("proj", true, "investigator", ""); err != nil {
		t.Fatal(err)
	}
	c := webAPIAs(t, srv, "member-1", config.WebRoleMember)
	for path, action := range map[string]string{pickPath: audit.ActionGitCherryPick, forcePushPath: audit.ActionGitForcePush} {
		c.post(t, path, map[string]any{"target": "staging", "sha": "HEAD", "shas": []string{"HEAD"}}).want(t, 403)
		wantAuditRow(t, c, action, false)
	}
}

// One open conflict owns its target branch: a pick leads to it, a push waits.
func TestWebAPIPromoteMeetsAnOpenConflict(t *testing.T) {
	srv, cfg, _ := testServer(t)
	_, main, sha := setupWebConflictRepo(t)
	pointProjectAt(t, cfg, main)
	c := webAPIOpen(srv)
	body := map[string]any{"owner": "acme", "repo": "app", "target": "staging", "shas": []string{sha}}
	first := c.post(t, pickPath, body).want(t, 200)
	id := first.str("jobId")
	if id == "" || first.body["conflict"] != true {
		t.Fatalf("pick=%s", first.raw)
	}
	staging := originSHAWeb(t, main, "staging")
	if again := c.post(t, pickPath, body).want(t, 200); again.str("jobId") != id {
		t.Fatalf("second pick=%s want job %s", again.raw, id)
	}
	if err := cfg.SetProjectCherryPickConfig("proj", []string{"staging"}, true); err != nil {
		t.Fatal(err)
	}
	c.post(t, forcePushPath, body).refused(t, 409, "unresolved cherry-pick")
	if row := wantAuditRow(t, c, audit.ActionGitForcePush, false); row.Detail["job"] != id {
		t.Fatalf("audit=%+v", row.Detail)
	}
	if originSHAWeb(t, main, "staging") != staging {
		t.Fatal("the branch moved under an open conflict")
	}
}

func TestWebAPICherryPickSuggest(t *testing.T) {
	srv, cfg, _ := testServer(t)
	_, main, sha := setupWebConflictRepo(t)
	pointProjectAt(t, cfg, main)
	c := webAPIOpen(srv)
	id := c.post(t, pickPath, map[string]any{"target": "staging", "shas": []string{sha}}).want(t, 200).str("jobId")
	base := "/projects/proj/cherrypick/" + id
	sessions, remote := srv.sessions.Count(), originSHAWeb(t, main, "staging")
	history, err := srv.history.List()
	if err != nil {
		t.Fatal(err)
	}

	srv.suggestConflict = func(_ context.Context, _ grokrun.CLI, cwd string, timeout time.Duration, files []string, _, _ string, _ *grokrun.SuggestStreamHooks) (string, error) {
		if timeout != 3*time.Minute || !slices.Contains(files, "README") {
			t.Errorf("timeout=%s files=%v", timeout, files)
		}
		return "kept the picked change", gitworktree.WriteWorkingFile(cwd, "README", []byte("mainline\n"))
	}
	if out := c.post(t, base+"/suggest", nil).want(t, 200); out.str("text") != "kept the picked change" {
		t.Fatalf("suggest=%s", out.raw)
	}
	wantAuditRow(t, c, audit.ActionGitCherryPickSuggest, true)
	if srv.sessions.Count() != sessions {
		t.Fatal("a suggestion made a session")
	}
	if list, err := srv.history.List(); err != nil || len(list) != len(history) {
		t.Fatalf("a suggestion wrote history: %v %v", list, err)
	}
	if originSHAWeb(t, main, "staging") != remote {
		t.Fatal("a suggestion pushed")
	}
	job, err := gitworktree.LoadJob(cfg.DataDir, id)
	if err != nil {
		t.Fatal(err)
	}
	got, err := gitworktree.ReadWorkingFile(job.Checkout, "README", 4096)
	if err != nil || string(got) != "mainline\n" || !gitworktree.SequencerLive(t.Context(), job.Checkout) {
		t.Fatalf("file=%q err=%v", got, err)
	}

	for _, path := range []string{"../secret", "/etc/passwd", ".git/config", "b.txt", ""} {
		c.post(t, base+"/file", map[string]any{"path": path, "content": "nope"}).refused(t, 400, "unknown conflict path")
	}
}

func TestWebAPICommitsRef(t *testing.T) {
	srv, cfg, _ := testServer(t)
	root, _ := cfg.ProjectPath("proj")
	repos := make([]config.GitHubRepoRef, 0, 3)
	for name, refs := range map[string][]string{"app": {"main"}, "api": {"master"}, "both": {"main", "master"}} {
		dir := filepath.Join(root, name)
		if err := execGitInit(t, dir); err != nil {
			t.Fatal(err)
		}
		for _, ref := range refs {
			gitIn(t, dir, "update-ref", "refs/remotes/origin/"+ref, "HEAD")
		}
		gitIn(t, dir, "symbolic-ref", "refs/remotes/origin/HEAD", "refs/remotes/origin/"+refs[len(refs)-1])
		repos = append(repos, config.GitHubRepoRef{Owner: "acme", Repo: name})
	}
	slices.SortFunc(repos, func(a, b config.GitHubRepoRef) int { return strings.Compare(b.Repo, a.Repo) })
	if err := cfg.SetProjectGitHubRepos("proj", repos); err != nil {
		t.Fatal(err)
	}
	c := webAPIOpen(srv)
	var dir string
	var logged []string
	rows := 1
	srv.ghRunner = func(_ context.Context, cwd, name string, args ...string) ([]byte, error) {
		if name != "git" || args[0] != "log" {
			return nil, fmt.Errorf("unexpected %s %v", name, args)
		}
		dir, logged = filepath.Base(cwd), args
		var b strings.Builder
		for i := range rows {
			fmt.Fprintf(&b, "%040x\x1fCommit %d\x1fAlice\x1fa@ex.com\x1f2026-07-20T12:00:00Z\n", i+1, i)
		}
		return []byte(b.String()), nil
	}
	for _, primary := range []string{"", "main"} {
		if primary != "" {
			if err := cfg.SetProjectPrimaryBranch("proj", primary); err != nil {
				t.Fatal(err)
			}
		}
		for _, tc := range []struct{ repo, ask, want string }{
			{"app", "", "origin/main"},
			{"api", "", "origin/master"},
			{"api", "origin/main", "origin/master"}, // carried over from another repo
			{"api", "HEAD", "HEAD"},
			{"both", "", "origin/master"},
			{"both", "origin/does-not-exist", "origin/master"},
			{"both", "origin/main", "origin/main"},
		} {
			got := c.get(t, "/projects/proj/commits?owner=acme&repo="+tc.repo+"&ref="+tc.ask).want(t, 200)
			if got.str("ref") != tc.want || logged[len(logged)-1] != tc.want || dir != tc.repo || got.str("error") != "" {
				t.Fatalf("primary=%q %+v: ref=%q log=%v in %s error=%q", primary, tc, got.str("ref"), logged, dir, got.str("error"))
			}
			refs := fmt.Sprint(got.body["refs"])
			if !strings.Contains(refs, tc.want) || (tc.repo == "api" && strings.Contains(refs, "origin/main")) {
				t.Fatalf("%+v offers %s", tc, refs)
			}
		}
	}
	if first := c.get(t, "/projects/proj/commits").want(t, 200); first.str("repo") != repos[0].Repo {
		t.Fatalf("no repo named shows %q, want the first of the catalog", first.str("repo"))
	}

	rows = 51
	if page := c.get(t, "/projects/proj/commits?repo=api&owner=acme").want(t, 200); page.body["hasNext"] != true || len(page.rows("commits")) != 50 {
		t.Fatalf("page 1: next=%v rows=%d", page.body["hasNext"], len(page.rows("commits")))
	}
	rows = 50
	page := c.get(t, "/projects/proj/commits?repo=api&owner=acme&page=2").want(t, 200)
	if page.body["hasNext"] != false || !strings.Contains(strings.Join(logged, " "), "--skip 50") {
		t.Fatalf("page 2: next=%v log=%v", page.body["hasNext"], logged)
	}

	logged = nil
	c.get(t, "/projects/proj/commits?owner=acme&repo=missing").refused(t, 400, "catalog")
	for _, repo := range []string{"../secret", "..", "a/b"} {
		c.get(t, "/projects/proj/commits?owner=acme&repo="+url.QueryEscape(repo)).want(t, 400)
	}
	if logged != nil {
		t.Fatalf("git ran for a refused repo: %v", logged)
	}
}

func TestWebAPIFetch(t *testing.T) {
	srv, cfg, _ := testServer(t)
	root, _ := cfg.ProjectPath("proj")
	if err := execGitInit(t, root); err != nil {
		t.Fatal(err)
	}
	if err := cfg.SetProjectGitHubRepos("proj", []config.GitHubRepoRef{{Owner: "acme", Repo: "app"}}); err != nil {
		t.Fatal(err)
	}
	c := webAPIOpen(srv)
	for _, kind := range []string{"commits", "code"} {
		var fetched []string
		var fail error
		srv.ghRunner = func(_ context.Context, _, name string, args ...string) ([]byte, error) {
			if name == "git" && args[0] == "fetch" {
				fetched = append(fetched, strings.Join(args, " "))
				return []byte("fatal: no route"), fail
			}
			return []byte("false\n"), nil
		}
		c.post(t, "/projects/proj/"+kind+"/fetch", nil).want(t, 200)
		if len(fetched) != 1 || fetched[0] != "fetch --all --prune" {
			t.Fatalf("%s fetch ran %v", kind, fetched)
		}
		if row := wantAuditRow(t, c, audit.ActionGitFetch, true); row.Detail["kind"] != kind || row.Detail["project"] != "proj" {
			t.Fatalf("audit=%+v", row.Detail)
		}
		fail = exec.ErrNotFound
		if out := c.post(t, "/projects/proj/"+kind+"/fetch", nil); out.code == 200 {
			t.Fatalf("a failed %s fetch answered %s", kind, out.raw)
		}
		wantAuditRow(t, c, audit.ActionGitFetch, false)
	}
}

func TestWebAPICommitReviewStartsAWebUnit(t *testing.T) {
	srv, cfg, _ := startServer(t)
	root, _ := cfg.ProjectPath("proj")
	if err := execGitInit(t, root); err != nil {
		t.Fatal(err)
	}
	const sha = "abcdef0123456789abcdef0123456789abcdef01"
	srv.ghRunner = func(_ context.Context, _, name string, args ...string) ([]byte, error) {
		switch {
		case name == "git" && args[0] == "show":
			return []byte(sha + "\x1fFixture commit\x1fAlice\x1fa@ex.com\x1f2026-07-20T12:00:00Z\x1fbody note\n"), nil
		case name == "git" && args[0] == "rev-parse":
			return []byte(sha + "\n"), nil
		}
		return nil, nil
	}
	if err := cfg.SetProjectGitHubRepos("proj", []config.GitHubRepoRef{{Owner: "acme", Repo: "app"}}); err != nil {
		t.Fatal(err)
	}
	c := webAPIAs(t, srv, "member-1", config.WebRoleMember)
	const extra = "Look at the locking first."
	out := c.post(t, "/projects/proj/commits/"+sha+"/review", map[string]any{"owner": "acme", "repo": "app", "extra": extra}).want(t, 200)
	id := out.str("sessionId")
	ent, ok := srv.sessions.Get(id)
	if !ok || ent.Project != "proj" || ent.OwnerID != "member-1" || !strings.Contains(ent.Goal, "Fixture commit") {
		t.Fatalf("reply=%s session=%+v", out.raw, ent)
	}
	prompt := waitTurnPrompt(t, srv, id)
	if !strings.Contains(prompt, sha) || !strings.Contains(prompt, extra) {
		t.Fatalf("prompt=%q", prompt)
	}
	if strings.Contains(ent.Goal, extra) {
		t.Fatalf("the note became the title: %q", ent.Goal)
	}
	wantAuditRow(t, c, audit.ActionCommitReviewStart, true)
	raw, err := os.ReadFile(auditFile(t, cfg.DataDir))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), extra) {
		t.Fatal("the note reached the audit log")
	}
}
