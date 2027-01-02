package web

import (
	"context"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/acoshift/grokwork/internal/config"
	"github.com/acoshift/grokwork/internal/deploy"
)

// previewServer is deployFeatureServer on a real repository with three commits.
func previewServer(t *testing.T) (*Server, *config.Config, []string) {
	t.Helper()
	srv, cfg := deployFeatureServer(t)
	srv.ghRunner = func(ctx context.Context, dir, name string, args ...string) ([]byte, error) {
		cmd := exec.CommandContext(ctx, name, args...)
		cmd.Dir = dir
		return cmd.Output()
	}
	dir, _ := cfg.ProjectPath("proj")
	var shas []string
	for _, subject := range []string{"one", "two", "three"} {
		if err := os.MkdirAll(filepath.Join(dir, ".grokwork"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, deploy.DefaultManifestPath), []byte(testDeployManifest+"# "+subject+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		gitRun(t, dir, "add", "-A")
		gitRun(t, dir, "-c", "user.name=t", "-c", "user.email=t@example.com", "commit", "-m", subject)
		shas = append(shas, strings.TrimSpace(gitOut(t, dir, "rev-parse", "HEAD")))
	}
	return srv, cfg, shas
}

type previewReply struct {
	SHA       string
	CanDeploy bool
	Services  []struct {
		Service       string
		Deployable    bool
		Ahead, Behind *int
		Live          *struct{ SHA string }
		Latest        *struct{ Status string }
	}
	Commits []struct {
		Subject  string
		Services []string
	}
}

func TestDeployPreview(t *testing.T) {
	srv, cfg, shas := previewServer(t)
	cfg.WebAuth.MemberDiscordIDs = append(cfg.WebAuth.MemberDiscordIDs, "stranger")
	live := seedDeployRun(t, srv, deploy.Run{Project: "proj", Service: "api", Env: "dev", SHA: shas[0], Status: deploy.StatusSucceeded, QueuedAt: "2026-07-01T00:00:00Z", EndedAt: "2026-07-01T00:01:00Z"})
	// The lane of a run has the repository in it, so use the one the preview asks for.
	_, slug, err := srv.userMCPDeployRepo(userMCPPrincipal{ActorID: "admin-1", Role: config.WebRoleAdmin}, "proj", "", "")
	if err != nil {
		t.Fatal(err)
	}
	live.ID, live.Repo = deploy.NewRunID(), slug
	if err := srv.Deploys().Store().Create(live); err != nil {
		t.Fatal(err)
	}
	c := signIn(t, srv, "member-1", config.WebRoleMember)
	var got previewReply
	c.get(deploysAPI + "/preview?env=dev&ref=HEAD").want(http.StatusOK).json(&got)
	if got.SHA != shas[2] || !got.CanDeploy || len(got.Services) != 2 || len(got.Commits) != 2 || got.Commits[0].Services[0] != "api" {
		t.Fatalf("preview = %+v", got)
	}
	for _, s := range got.Services {
		switch s.Service {
		case "api":
			if s.Live == nil || s.Live.SHA != shas[0] || *s.Ahead != 2 || *s.Behind != 0 {
				t.Errorf("api = %+v", s)
			}
		case "web": // never deployed, so there is nothing to count from
			if s.Live != nil || s.Ahead != nil || !s.Deployable {
				t.Errorf("web = %+v", s)
			}
		}
	}
	// An older commit takes the newer ones away.
	got = previewReply{}
	c.get(deploysAPI + "/preview?env=dev&ref=" + shas[0]).want(http.StatusOK).json(&got)
	if *got.Services[0].Ahead != 0 || len(got.Commits) != 0 {
		t.Fatalf("same commit = %+v", got)
	}
	c.get(deploysAPI + "/preview?ref=HEAD").want(http.StatusBadRequest)
	c.get(deploysAPI + "/preview?env=dev&ref=--output=/tmp/x").want(http.StatusBadRequest)
	signIn(t, srv, "stranger", config.WebRoleMember).get(deploysAPI + "/preview?env=dev").want(http.StatusNotFound)
	dir, _ := cfg.ProjectPath("proj")
	c.get(deploysAPI + "/preview?env=dev&ref=nope").want(http.StatusBadRequest).wantNot(dir)
}

func TestDeployAskStartsAnInvestigation(t *testing.T) {
	srv, cfg := deployFeatureServer(t)
	cfg.WebAuth.MemberDiscordIDs = append(cfg.WebAuth.MemberDiscordIDs, "stranger")
	if err := cfg.SetProjectDeployEnvVar("proj", "prod", "DB_PASSWORD", "hunter2-hunter2", true); err != nil {
		t.Fatal(err)
	}
	run := seedRun(t, srv, deploy.StatusFailed, "connect with hunter2-hunter2 from /Users/somebody/x: refused\n")
	c := signIn(t, srv, "member-1", config.WebRoleMember)
	path := deploysAPI + "/" + run.ID
	c.get(path).want(http.StatusOK)
	var out struct{ SessionID string }
	c.post(path+"/ask", map[string]any{"prompt": "Is it the network?"}).want(http.StatusOK).json(&out)
	prompt := waitTurnPrompt(t, srv, out.SessionID)
	if !strings.Contains(prompt, "Is it the network?") || !strings.Contains(prompt, "Do not deploy") {
		t.Fatalf("prompt = %s", prompt)
	}
	if strings.Contains(prompt, "hunter2") || strings.Contains(prompt, "/Users/somebody") {
		t.Fatalf("the prompt has what it must not: %s", prompt)
	}
	if e, _ := srv.sessions.Get(out.SessionID); e.Mode != "investigate" {
		t.Fatalf("mode = %q", e.Mode)
	}
	good := seedRun(t, srv, deploy.StatusSucceeded, "")
	c.post(deploysAPI+"/"+good.ID+"/ask", nil).want(http.StatusBadRequest)
	signIn(t, srv, "stranger", config.WebRoleMember).post(path+"/ask", nil).want(http.StatusNotFound)
	if got := signIn(t, srv, "viewer-1", config.WebRoleViewer).post(path+"/ask", nil); got.Code < 400 {
		t.Fatalf("a viewer started it: %s", got.Body)
	}
}
