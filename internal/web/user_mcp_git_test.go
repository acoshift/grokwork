package web

import (
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/acoshift/grokwork/internal/audit"
	"github.com/acoshift/grokwork/internal/config"
	"github.com/acoshift/grokwork/internal/gitworktree"
	"github.com/acoshift/grokwork/internal/usermcp"
)

type mcpGit struct {
	t     *testing.T
	srv   *Server
	cfg   *config.Config
	token string
	main  string
	sha   string // conflicts with staging
}

func newMCPGit(t *testing.T) mcpGit {
	t.Helper()
	f := newAuthFixture(t, nil)
	enableUserMCP(t, f.cfg)
	_, main, sha := setupWebConflictRepo(t)
	pointProjectAt(t, f.cfg, main)
	return mcpGit{t: t, srv: f.srv, cfg: f.cfg, token: mintMemberLoginToken(t, f.srv), main: main, sha: sha}
}

func (g mcpGit) ok(tool string, args map[string]any) map[string]any {
	g.t.Helper()
	out, isErr, w := mcpTool(g.t, g.srv, g.token, tool, args)
	if isErr || out == nil {
		g.t.Fatalf("%s: %s", tool, w.Body)
	}
	return out
}

func (g mcpGit) refused(tool string, args map[string]any, want string) {
	g.t.Helper()
	out, isErr, w := mcpTool(g.t, g.srv, g.token, tool, args)
	msg, _ := out["error"].(string)
	if !isErr || !strings.Contains(msg, want) {
		g.t.Fatalf("%s: want an error with %q, got %s", tool, want, w.Body)
	}
	if strings.Contains(msg, g.main) || strings.Contains(msg, g.cfg.DataDir) {
		g.t.Fatalf("%s: local path in %q", tool, msg)
	}
}

func (g mcpGit) row(action string, ok bool) audit.Event {
	g.t.Helper()
	ev := wantAuditRow(g.t, webAPIClient{srv: g.srv, actor: "member-1"}, action, ok)
	if ev.Detail["source"] != "user-mcp" {
		g.t.Fatalf("audit=%+v", ev)
	}
	return ev
}

func (g mcpGit) pick(shas ...string) map[string]any {
	g.t.Helper()
	out := g.ok(usermcp.ToolCommitsCherryPick, map[string]any{"project": "proj", "target": "staging", "shas": shas})
	id, _ := out["jobId"].(string)
	if out["conflict"] != true || !strings.Contains(fmt.Sprint(out["next"]), usermcp.ToolCherryPickGet) {
		g.t.Fatalf("pick=%v", out)
	}
	return map[string]any{"project": "proj", "id": id}
}

func with(args map[string]any, kv ...any) map[string]any {
	out := maps.Clone(args)
	for i := 0; i < len(kv); i += 2 {
		out[kv[i].(string)] = kv[i+1]
	}
	return out
}

func TestUserMCPCherryPickThroughTwoConflicts(t *testing.T) {
	g := newMCPGit(t)
	if err := os.WriteFile(filepath.Join(g.main, "README"), []byte("mainline two\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGitWeb(t, g.main, "commit", "-am", "main readme two")
	runGitWeb(t, g.main, "push", "origin", "main")
	second := gitRev(t, g.main, "HEAD")
	before := originSHAWeb(t, g.main, "staging")

	job := g.pick(g.sha, second)
	got := g.ok(usermcp.ToolCherryPickGet, job)
	file := got["files"].([]any)[0].(map[string]any)
	if got["status"] != "conflict" || got["current"] != g.sha || file["path"] != "README" || !strings.Contains(fmt.Sprint(file["content"]), "<<<<<<<") {
		t.Fatalf("get=%v", got)
	}

	for _, tc := range []struct {
		args map[string]any
		want string
	}{
		{with(job, "path", "README"), "exactly one"},
		{with(job, "path", "README", "side", "ours", "content", ""), "exactly one"},
		{with(job, "path", "README", "side", "both"), "ours or theirs"},
		{with(job, "path", "README", "content", 7), "must be a string"},
		{with(job, "path", "README", "content", strings.Repeat("x", cherryPickFileLimit+1)), "512 KiB"},
		{with(job, "path", "../secret", "content", "x"), "unknown conflict path"},
		{with(job, "path", "/etc/passwd", "content", "x"), "unknown conflict path"},
		{with(job, "path", ".git", "content", "x"), "unknown conflict path"},
		{with(job, "path", "b.txt", "side", "ours"), "unknown conflict path"},
	} {
		g.refused(usermcp.ToolCherryPickResolve, tc.args, tc.want)
		g.row(audit.ActionGitCherryPick, false)
	}

	g.refused(usermcp.ToolCherryPickContinue, job, "README")
	g.row(audit.ActionGitCherryPickContinue, false)
	marked := g.ok(usermcp.ToolCherryPickResolve, with(job, "path", "README", "content", "<<<<<<< a\nx\n=======\ny\n>>>>>>> b\n"))
	if fmt.Sprint(marked["unresolved"]) != "[README]" {
		t.Fatalf("resolve with markers=%v", marked)
	}
	g.refused(usermcp.ToolCherryPickContinue, job, usermcp.ToolCherryPickResolve)

	// Empty is a resolution, not a missing argument.
	if out := g.ok(usermcp.ToolCherryPickResolve, with(job, "path", "README", "content", "")); len(out["unresolved"].([]any)) != 0 {
		t.Fatalf("resolve=%v", out)
	}
	if row := g.row(audit.ActionGitCherryPick, true); row.Detail["resolve"] != "content" {
		t.Fatalf("audit=%+v", row.Detail)
	}
	again := g.ok(usermcp.ToolCherryPickContinue, job)
	if again["status"] != "conflict" || again["pushed"] != false || again["current"] != second || fmt.Sprint(again["files"]) != "[README]" || again["jobId"] != job["id"] {
		t.Fatalf("second conflict=%v", again)
	}
	if originSHAWeb(t, g.main, "staging") != before {
		t.Fatal("pushed before the last conflict was resolved")
	}

	g.ok(usermcp.ToolCherryPickResolve, with(job, "path", "README", "side", "theirs"))
	done := g.ok(usermcp.ToolCherryPickContinue, job)
	head := originSHAWeb(t, g.main, "staging")
	if done["status"] != "pushed" || done["pushed"] != true || done["to"] != head || done["from"] != before {
		t.Fatalf("continue=%v staging=%s", done, head)
	}
	g.row(audit.ActionGitCherryPickContinue, true)
	// theirs is the picked commit.
	if body := gitOut(t, g.main, "show", "origin/staging:README"); body != "mainline two" {
		t.Fatalf("README=%q", body)
	}
	if body := gitOut(t, g.main, "show", "origin/staging~1:README"); body != "" {
		t.Fatalf("first README=%q", body)
	}
	g.refused(usermcp.ToolCherryPickContinue, job, "status is pushed")
	g.refused(usermcp.ToolCherryPickAbort, job, "status is pushed")
}

func TestUserMCPCherryPickOursAndAbort(t *testing.T) {
	g := newMCPGit(t)
	before := originSHAWeb(t, g.main, "staging")
	job := g.pick(g.sha)
	// ours is the target branch, so nothing is left to push.
	g.ok(usermcp.ToolCherryPickResolve, with(job, "path", "README", "side", "ours"))
	file := g.ok(usermcp.ToolCherryPickGet, job)["files"].([]any)[0].(map[string]any)
	if file["content"] != "staging\n" {
		t.Fatalf("ours=%v", file)
	}
	if out := g.ok(usermcp.ToolCherryPickContinue, job); out["status"] != "nothing_to_push" || out["pushed"] != false {
		t.Fatalf("continue=%v", out)
	}

	job = g.pick(g.sha)
	if out := g.ok(usermcp.ToolCherryPickAbort, job); out["status"] != gitworktree.JobStatusAborted {
		t.Fatalf("abort=%v", out)
	}
	g.row(audit.ActionGitCherryPickAbort, true)
	g.refused(usermcp.ToolCherryPickResolve, with(job, "path", "README", "side", "ours"), "status is aborted")
	if originSHAWeb(t, g.main, "staging") != before {
		t.Fatal("staging moved")
	}
}

func TestUserMCPGitAccess(t *testing.T) {
	g := newMCPGit(t)
	job := g.pick(g.sha)
	push := map[string]any{"project": "proj", "target": "staging", "sha": g.sha, "expectedTargetSha": originSHAWeb(t, g.main, "staging")}
	writes := map[string]map[string]any{
		usermcp.ToolCherryPickResolve:  with(job, "path", "README", "side", "ours"),
		usermcp.ToolCherryPickContinue: job,
		usermcp.ToolCherryPickAbort:    job,
		usermcp.ToolCommitForcePush:    push,
	}

	// The gate is asked first; the handlers must refuse without it too.
	viewer := userMCPPrincipal{ActorID: "viewer-1", Role: config.WebRoleViewer}
	for tool, args := range writes {
		if usermcp.ToolAllowed(tool, g.srv.userMCPGates(viewer)) {
			t.Errorf("%s is offered to a viewer", tool)
		}
		if _, err := g.srv.callUserMCPGit(t.Context(), viewer, tool, args); err != errUserMCPForbidden {
			t.Errorf("%s as a viewer: %v", tool, err)
		}
	}

	if err := g.cfg.SetProjectSafeTeam("proj", true, "investigator", ""); err != nil {
		t.Fatal(err)
	}
	for tool, action := range map[string]string{
		usermcp.ToolCherryPickResolve:  audit.ActionGitCherryPick,
		usermcp.ToolCherryPickContinue: audit.ActionGitCherryPickContinue,
		usermcp.ToolCherryPickAbort:    audit.ActionGitCherryPickAbort,
		usermcp.ToolCommitForcePush:    audit.ActionGitForcePush,
	} {
		g.refused(tool, writes[tool], "forbidden")
		g.row(action, false)
	}

	pc := g.cfg.Projects["proj"]
	pc.AllowedUserIDs = []string{"allow-user"}
	g.cfg.Projects["proj"] = pc
	writes[usermcp.ToolCherryPickGet] = job
	for tool, args := range writes {
		for _, project := range []string{"proj", "nope"} {
			out, isErr, w := mcpTool(t, g.srv, g.token, tool, with(args, "project", project))
			if !isErr || out["error"] != errUserMCPNotFound.Error() {
				t.Errorf("%s in %s: %s", tool, project, w.Body)
			}
		}
	}
}

func TestUserMCPForcePush(t *testing.T) {
	g := newMCPGit(t)
	old := originSHAWeb(t, g.main, "staging")
	args := map[string]any{"project": "proj", "target": "staging", "sha": g.sha, "expectedTargetSha": old}
	g.refused(usermcp.ToolCommitForcePush, args, usermcp.ToolCommitsCherryPick)
	if err := g.cfg.SetProjectCherryPickConfig("proj", []string{"staging", "preview"}, true); err != nil {
		t.Fatal(err)
	}
	g.refused(usermcp.ToolCommitsCherryPick, map[string]any{"project": "proj", "target": "staging", "shas": []string{g.sha}}, usermcp.ToolCommitForcePush)

	list := g.ok(usermcp.ToolCommitsList, map[string]any{"project": "proj"})
	branches := fmt.Sprint(list["targetBranches"])
	if branches != fmt.Sprintf("[map[branch:staging sha:%s] map[branch:preview]]", old) {
		t.Fatalf("targetBranches=%s", branches)
	}

	missing := with(args)
	delete(missing, "expectedTargetSha")
	for _, tc := range []struct {
		args map[string]any
		want string
	}{
		{missing, "40-character"},
		{with(args, "expectedTargetSha", old[:12]), "40-character"},
		{with(args, "expectedTargetSha", strings.Repeat("z", 40)), "40-character"},
		{with(args, "expectedTargetSha", g.sha), "staging moved: it is at " + old},
		{with(args, "target", "preview"), "does not exist on origin"},
		{with(args, "target", "main"), "not allowlisted"},
	} {
		g.refused(usermcp.ToolCommitForcePush, tc.args, tc.want)
		g.row(audit.ActionGitForcePush, false)
		if got := originSHAWeb(t, g.main, "staging"); got != old {
			t.Fatalf("%v moved staging to %s", tc.args, got)
		}
	}

	out := g.ok(usermcp.ToolCommitForcePush, args)
	if out["forced"] != true || out["from"] != old || out["to"] != g.sha || originSHAWeb(t, g.main, "staging") != g.sha {
		t.Fatalf("push=%v", out)
	}
	if row := g.row(audit.ActionGitForcePush, true); row.Detail["target"] != "staging" || row.Detail["to"] != shortSHA(g.sha) {
		t.Fatalf("audit=%+v", row.Detail)
	}
}

func TestUserMCPForcePushMeetsAnOpenConflict(t *testing.T) {
	g := newMCPGit(t)
	job := g.pick(g.sha)
	if err := g.cfg.SetProjectCherryPickConfig("proj", []string{"staging"}, true); err != nil {
		t.Fatal(err)
	}
	g.refused(usermcp.ToolCommitForcePush, map[string]any{
		"project": "proj", "target": "staging", "sha": g.sha, "expectedTargetSha": originSHAWeb(t, g.main, "staging"),
	}, job["id"].(string))
}

func TestWebAPIForcePushOptionalExpectation(t *testing.T) {
	c, main := promoteServer(t, true)
	head, old := gitRev(t, main, "HEAD"), originSHAWeb(t, main, "staging")
	body := map[string]any{"target": "staging", "sha": head}
	c.post(t, forcePushPath, with(body, "expectedTargetSha", head)).refused(t, 400, old)
	c.post(t, forcePushPath, with(body, "expectedTargetSha", old)).want(t, 200)
	if got := c.get(t, "/projects/proj/commits").want(t, 200); got.body["targetBranches"] != nil {
		t.Fatalf("commits=%s", got.raw)
	}
}

func TestGitToolsStayOffTheProjectAgent(t *testing.T) {
	for _, tool := range []string{
		usermcp.ToolCherryPickGet, usermcp.ToolCherryPickResolve, usermcp.ToolCherryPickContinue,
		usermcp.ToolCherryPickAbort, usermcp.ToolCommitForcePush,
	} {
		if _, ok := projectAgentTools[tool]; ok {
			t.Errorf("%s is offered to the project agent", tool)
		}
		if !slices.ContainsFunc(usermcp.ToolsFor(usermcp.Gates{Role: config.WebRoleMember}), func(d usermcp.ToolDef) bool { return d.Name == tool }) {
			t.Errorf("%s is not in the catalog", tool)
		}
	}
}
