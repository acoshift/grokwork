package bot

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/acoshift/grokwork/internal/agentapi"
	"github.com/acoshift/grokwork/internal/agentauth"
	"github.com/acoshift/grokwork/internal/config"
)

type revertFixture struct {
	*Bot
	t    *testing.T
	dir  string
	sha  string
	cred agentauth.Cred
	gh   [][]string
	// open is the JSON of gh pr list. createErr fails gh pr create.
	open      string
	createErr error
}

func newRevertFixture(t *testing.T, targets []string, force bool) *revertFixture {
	t.Helper()
	f := &revertFixture{t: t, dir: initEmptyRepo(t), open: "[]", cred: agentauth.Cred{ActorID: "u", Project: "app"}}
	remote := t.TempDir()
	f.git("init", "--bare", "-b", "main", remote)
	f.git("remote", "add", "origin", remote)
	f.git("config", "user.email", "t@example.com")
	f.git("config", "user.name", "t")
	if err := os.WriteFile(filepath.Join(f.dir, "b.txt"), []byte("b\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	f.git("add", "b.txt")
	f.git("commit", "-m", "add b")
	f.sha = f.git("rev-parse", "HEAD")
	f.git("push", "origin", "main", "main:staging")
	f.Bot = &Bot{cfg: cherryCfg(f.dir, targets, force)}
	f.cfg.DataDir = t.TempDir()
	f.cfg.WebAuth = &config.WebAuthConfig{Enabled: true, Features: config.WebAuthFeatures{GitHubWrites: true}}
	f.ghRunner = func(_ context.Context, _, _ string, args ...string) ([]byte, error) {
		f.gh = append(f.gh, args)
		if len(args) > 1 && args[0] == "pr" && args[1] == "list" {
			return []byte(f.open), nil
		}
		if len(args) > 1 && args[0] == "pr" && args[1] == "create" {
			return []byte("https://github.com/acme/app/pull/7\n"), f.createErr
		}
		return nil, errors.New("unexpected gh call")
	}
	return f
}

func (f *revertFixture) git(args ...string) string {
	f.t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = f.dir
	out, err := cmd.CombinedOutput()
	if err != nil {
		f.t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func (f *revertFixture) remote(branch string) string {
	sha, _, _ := strings.Cut(f.git("ls-remote", "origin", "refs/heads/"+branch), "\t")
	return sha
}

func TestOpsRevertOpensPullRequestOnPrimary(t *testing.T) {
	f := newRevertFixture(t, []string{"staging"}, false)
	res, err := f.OpsRevert(t.Context(), f.cred, agentapi.OpsRevertRequest{SHA: f.sha})
	if err != nil {
		t.Fatal(err)
	}
	if res.Status != RevertStatusPROpened || res.Target != "main" || res.PullRequest != "https://github.com/acme/app/pull/7" {
		t.Fatalf("%+v", res)
	}
	if f.remote("main") != f.sha || f.remote(res.Branch) != res.To {
		t.Fatal("a pull request revert must leave the primary alone and push its own branch")
	}
	create := f.gh[len(f.gh)-1]
	for _, want := range []string{res.Branch, "main", `Revert "add b"`} {
		if !slices.Contains(create, want) {
			t.Fatalf("gh %v missing %q", create, want)
		}
	}

	f.open = `[{"url":"https://github.com/acme/app/pull/7"}]`
	again, err := f.OpsRevert(t.Context(), f.cred, agentapi.OpsRevertRequest{SHA: f.sha})
	if err != nil || again.Status != RevertStatusPRExists || again.PullRequest != res.PullRequest {
		t.Fatalf("%+v %v", again, err)
	}
}

func TestOpsRevertRemovesBranchWhenPullRequestFails(t *testing.T) {
	f := newRevertFixture(t, nil, false)
	f.createErr = errors.New("gh: boom in " + f.dir)
	_, err := f.OpsRevert(t.Context(), f.cred, agentapi.OpsRevertRequest{SHA: f.sha})
	if err == nil || !strings.Contains(err.Error(), "boom") || strings.Contains(err.Error(), f.dir) {
		t.Fatalf("%v", err)
	}
	if got := f.remote("revert-" + f.sha[:12]); got != "" {
		t.Fatalf("branch kept at %s", got)
	}
}

func TestOpsRevertPushes(t *testing.T) {
	f := newRevertFixture(t, []string{"staging"}, false)
	res, err := f.OpsRevert(t.Context(), f.cred, agentapi.OpsRevertRequest{SHA: f.sha, Target: "staging"})
	if err != nil || res.Status != RevertStatusPushed || f.remote("staging") != res.To || f.remote("main") != f.sha {
		t.Fatalf("%+v %v", res, err)
	}
	pc := f.cfg.Projects["app"]
	pc.DirectToPrimary = new(true)
	f.cfg.Projects["app"] = pc
	res, err = f.OpsRevert(t.Context(), f.cred, agentapi.OpsRevertRequest{SHA: f.sha})
	if err != nil || res.Status != RevertStatusPushed || f.remote("main") != res.To {
		t.Fatalf("%+v %v", res, err)
	}
	if len(f.gh) != 0 {
		t.Fatalf("a pushed revert needs no gh: %v", f.gh)
	}
}

func TestOpsRevertGates(t *testing.T) {
	for _, tc := range []struct {
		name, target, sha, want string
		force                   bool
		change                  func(*config.Config)
	}{
		{name: "unlisted", target: "other", want: "allowlisted"},
		{name: "force-push project", target: "staging", force: true, want: "then move staging"},
		{name: "ref name", sha: "main", want: "sha is required"},
		{name: "feature off", want: "github writes", change: func(c *config.Config) { c.WebAuth.Features.GitHubWrites = false }},
		{name: "caps", want: "not allowed", change: func(c *config.Config) {
			pc := c.Projects["app"]
			pc.SafeTeamMode, pc.SafeTeamDefaultTemplate = new(true), "investigator"
			c.Projects["app"] = pc
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newRevertFixture(t, []string{"staging"}, tc.force)
			if tc.change != nil {
				tc.change(f.cfg)
			}
			sha := tc.sha
			if sha == "" {
				sha = f.sha
			}
			_, err := f.OpsRevert(t.Context(), f.cred, agentapi.OpsRevertRequest{SHA: sha, Target: tc.target})
			if err == nil || !strings.Contains(err.Error(), tc.want) || strings.Contains(err.Error(), f.dir) {
				t.Fatalf("%v", err)
			}
			if f.remote("main") != f.sha || f.remote("staging") != f.sha || len(f.gh) != 0 {
				t.Fatal("a refusal must change nothing")
			}
		})
	}
}
