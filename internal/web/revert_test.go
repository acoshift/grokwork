package web

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"os/exec"
	"strings"
	"testing"

	"github.com/acoshift/grokwork/internal/audit"
	"github.com/acoshift/grokwork/internal/config"
)

// revertServer serves a project whose newest commit is on main and not on
// staging. gh pr create answers with acme/app#9.
func revertServer(t *testing.T) (srv *Server, cfg *config.Config, sha string) {
	t.Helper()
	srv, cfg, _ = authOnServer(t)
	_, main := setupWebCherryPickRepo(t)
	pc := cfg.Projects["proj"]
	pc.Path = main
	cfg.Projects["proj"] = pc
	cfg.WebAuth.Features.GitHubWrites = true
	if err := cfg.SetProjectGitHubRepos("proj", []config.GitHubRepoRef{{Owner: "acme", Repo: "app"}}); err != nil {
		t.Fatal(err)
	}
	if err := cfg.SetProjectCherryPickTargets("proj", []string{"staging"}); err != nil {
		t.Fatal(err)
	}
	sha, err := gitworktreeOutput(t, main, "rev-parse", "HEAD")
	if err != nil {
		t.Fatal(err)
	}
	srv.ghRunner = func(ctx context.Context, dir, name string, args ...string) ([]byte, error) {
		if name == "gh" && len(args) > 1 && args[0] == "pr" && args[1] == "create" {
			return []byte("https://github.com/acme/app/pull/9\n"), nil
		}
		if name != "git" {
			return nil, errors.New("unexpected command")
		}
		cmd := exec.CommandContext(ctx, name, args...)
		cmd.Dir = dir
		return cmd.Output()
	}
	return srv, cfg, sha
}

func TestCommitRevertButton(t *testing.T) {
	srv, cfg, sha := revertServer(t)
	sid, csrf, err := srv.LoginAs("member-1", "M", config.WebRoleMember)
	if err != nil {
		t.Fatal(err)
	}
	page := "/projects/proj/commits/" + sha
	body := getAuthed(t, srv, page+"?owner=acme&repo=app", sid)
	for _, want := range []string{
		`id="commit-revert-actions"`,
		`action="` + page + `/revert"`,
		`<option value="main">main (opens a pull request)</option>`,
		`<option value="staging">staging (pushes directly)</option>`,
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("missing %q", want)
		}
	}

	post := func(target string) string {
		t.Helper()
		w := postFix(t, srv, page+"/revert", sid, csrf, url.Values{"owner": {"acme"}, "repo": {"app"}, "target": {target}})
		if w.Code != http.StatusSeeOther {
			t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
		}
		return w.Header().Get("Location")
	}
	// The commit is on main only.
	if loc := post("staging"); !strings.HasPrefix(loc, page) || !strings.Contains(loc, "is+not+on+staging") {
		t.Fatalf("loc=%s", loc)
	}
	assertAuditAction(t, srv, audit.ActionGitRevert, false)
	if loc := post("main"); !strings.HasPrefix(loc, "/prs/acme/app/9?") || !strings.Contains(loc, "ok=") {
		t.Fatalf("loc=%s", loc)
	}
	assertAuditAction(t, srv, audit.ActionGitRevert, true)

	if err := cfg.SetProjectSafeTeam("proj", true, "investigator", ""); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(getAuthed(t, srv, page+"?owner=acme&repo=app", sid), `id="commit-revert-actions"`) {
		t.Fatal("button offered without ship caps")
	}
	w := postFix(t, srv, page+"/revert", sid, csrf, url.Values{"owner": {"acme"}, "repo": {"app"}, "target": {"main"}})
	if w.Code != http.StatusForbidden {
		t.Fatalf("status=%d", w.Code)
	}
}

func TestUserAPIAndMCPCommitRevert(t *testing.T) {
	srv, cfg, sha := revertServer(t)
	enableUserAPI(t, cfg)
	if err := cfg.SetUserMCPEnabled(true); err != nil {
		t.Fatal(err)
	}
	tok := mintMemberLoginToken(t, srv)
	page := "/api/user/v1/projects/proj/commits/" + sha

	get := userAPIReq(t, srv, http.MethodGet, page, tok, "", "")
	if want := `"revertTargets":[{"branch":"main","pullRequest":true},{"branch":"staging","pullRequest":false}]`; !strings.Contains(get.Body.String(), want) {
		t.Fatalf("status=%d body=%s", get.Code, get.Body.String())
	}
	bad := userAPIReq(t, srv, http.MethodPost, page+"/revert", tok, "", `{"target":"staging"}`)
	if bad.Code != http.StatusBadRequest || !strings.Contains(bad.Body.String(), "is not on staging") {
		t.Fatalf("status=%d body=%s", bad.Code, bad.Body.String())
	}
	assertAuditAction(t, srv, audit.ActionGitRevert, false)
	ok := userAPIReq(t, srv, http.MethodPost, page+"/revert", tok, "", "")
	out := userAPIDecodeMap(t, ok.Body)
	if ok.Code != http.StatusOK || out["status"] != "pr_opened" || out["target"] != "main" || out["url"] != "/prs/acme/app/9" ||
		out["pullRequest"] != "https://github.com/acme/app/pull/9" {
		t.Fatalf("status=%d out=%v", ok.Code, out)
	}
	assertAuditAction(t, srv, audit.ActionGitRevert, true)

	call := func(args map[string]any) string {
		t.Helper()
		args["project"], args["sha"] = "proj", sha
		return mcpRPC(t, srv, tok, "tools/call", map[string]any{"name": "commit_revert", "arguments": args}).Body.String()
	}
	if body := call(map[string]any{"target": "other"}); !strings.Contains(body, "not allowlisted") {
		t.Fatalf("body=%s", body)
	}
	if err := cfg.SetProjectDirectToPrimary("proj", true); err != nil {
		t.Fatal(err)
	}
	if body := call(map[string]any{}); !strings.Contains(body, "pushed") {
		t.Fatalf("body=%s", body)
	}

	if err := cfg.SetProjectSafeTeam("proj", true, "investigator", ""); err != nil {
		t.Fatal(err)
	}
	if got := userAPIReq(t, srv, http.MethodGet, page, tok, "", "").Body.String(); !strings.Contains(got, `"revertTargets":[]`) {
		t.Fatalf("body=%s", got)
	}
	if got := userAPIReq(t, srv, http.MethodPost, page+"/revert", tok, "", ""); got.Code != http.StatusForbidden {
		t.Fatalf("status=%d", got.Code)
	}
}
