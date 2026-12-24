package web

import (
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/acoshift/grokwork/internal/config"
)

func TestUserAPIDeployListIncludesDirPlannedStepsAndNotConfigured(t *testing.T) {
	f := newAuthFixture(t, func(cfg *config.Config) {
		cfg.WebAuth.Features.Deploy = true
	})
	enableUserAPI(t, f.cfg)
	dir := f.cfg.Projects["proj"].Path
	initUserAPIGitRepo(t, dir)
	member := mintMemberLoginToken(t, f.srv)

	missing := userAPIReq(t, f.srv, http.MethodGet, "/api/user/v1/projects/proj/deploys", member, "", "")
	if missing.Code != http.StatusOK {
		t.Fatalf("missing manifest status=%d body=%s", missing.Code, missing.Body.String())
	}
	mout := userAPIDecodeMap(t, missing.Body)
	if mout["notConfigured"] != true {
		t.Fatalf("notConfigured=%v body=%s", mout["notConfigured"], missing.Body.String())
	}

	if err := os.MkdirAll(filepath.Join(dir, ".grokwork"), 0o755); err != nil {
		t.Fatal(err)
	}
	manifest := `version: 1
environments: [dev, prod]
services:
  api:
    dir: services/api
    steps:
      - { name: build, run: "docker build .", timeout: 20m }
      - { name: rollout, run: "kubectl apply", timeout: 1m }
`
	if err := os.WriteFile(filepath.Join(dir, ".grokwork", "deploy.yaml"), []byte(manifest), 0o644); err != nil {
		t.Fatal(err)
	}
	commitUserAPIGit(t, dir, "pipeline")
	if err := f.cfg.SetProjectDeployEnabled("proj", true); err != nil {
		t.Fatal(err)
	}

	got := userAPIReq(t, f.srv, http.MethodGet, "/api/user/v1/projects/proj/deploys", member, "", "")
	if got.Code != http.StatusOK {
		t.Fatalf("deploy list status=%d body=%s", got.Code, got.Body.String())
	}
	if strings.Contains(got.Body.String(), dir) {
		t.Fatalf("deploy list leaked path: %s", got.Body.String())
	}
	out := userAPIDecodeMap(t, got.Body)
	if out["notConfigured"] != false || out["deployEnabled"] != true {
		t.Fatalf("flags=%v", out)
	}
	rows, _ := out["rows"].([]any)
	if len(rows) != 1 {
		t.Fatalf("rows=%v", out["rows"])
	}
	row, _ := rows[0].(map[string]any)
	if row["service"] != "api" || row["dir"] != "services/api" {
		t.Fatalf("row=%v", row)
	}
	cells, _ := row["cells"].([]any)
	if len(cells) != 2 {
		t.Fatalf("cells=%v", row["cells"])
	}
	cell, _ := cells[0].(map[string]any)
	if cell["env"] != "dev" || cell["deployable"] != true || cell["steps"] != float64(2) {
		t.Fatalf("cell=%v", cell)
	}
	planned, _ := cell["planned"].([]any)
	if len(planned) != 2 {
		t.Fatalf("planned=%v", cell["planned"])
	}
	first, _ := planned[0].(map[string]any)
	if first["name"] != "build" || first["command"] != "docker build ." || first["timeoutMs"] != float64(20*60*1000) {
		t.Fatalf("planned step=%v", first)
	}

	if err := f.cfg.SetProjectDeployEnabled("proj", false); err != nil {
		t.Fatal(err)
	}
	off := userAPIReq(t, f.srv, http.MethodGet, "/api/user/v1/projects/proj/deploys", member, "", "")
	if off.Code != http.StatusOK {
		t.Fatalf("disabled list status=%d body=%s", off.Code, off.Body.String())
	}
	oout := userAPIDecodeMap(t, off.Body)
	if oout["deployEnabled"] != false {
		t.Fatalf("deployEnabled=%v", oout["deployEnabled"])
	}
}

func commitUserAPIGit(t *testing.T, dir, msg string) {
	t.Helper()
	run := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		cmd.Env = append(os.Environ(), "GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@example.com", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@example.com")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %s: %v\n%s", strings.Join(args, " "), err, out)
		}
	}
	run("add", ".")
	run("commit", "-m", msg)
}
