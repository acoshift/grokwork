package web

import (
	"context"
	"errors"
	"net/http"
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
