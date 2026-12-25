package web

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/acoshift/grokwork/internal/audit"
	"github.com/acoshift/grokwork/internal/config"
	"github.com/acoshift/grokwork/internal/gitworktree"
)

func postConflictJob(t *testing.T, srv *Server, sha string) string {
	t.Helper()
	w := webAPIReq(t, srv, http.MethodPost, "/projects/proj/commits/cherrypick", "", webAPIOpenCSRF,
		`{"owner":"acme","repo":"app","target":"staging","shas":["`+sha+`"]}`)
	var out struct {
		JobID string `json:"jobId"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &out)
	id := out.JobID
	if id == "" {
		t.Fatalf("want a conflict job, got status=%d body=%s", w.Code, w.Body)
	}
	if !gitworktree.ValidJobID(id) {
		t.Fatalf("job id %q", id)
	}
	return id
}

func seedFakeConflictJob(t *testing.T, cfg *config.Config) string {
	t.Helper()
	id := "cp_" + "dddddddddddddddddddddddddddddddd"
	j := gitworktree.Job{
		ID:       id,
		Project:  "proj",
		RepoPath: cfg.Projects["proj"].Path,
		Checkout: filepath.Join(t.TempDir(), "co"),
		Target:   "staging",
		Files:    []string{"README"},
		Status:   gitworktree.JobStatusConflict,
		Current:  "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
	}
	if err := gitworktree.SaveJob(cfg.DataDir, j); err != nil {
		t.Fatal(err)
	}
	return id
}

func pointProjectAt(t *testing.T, cfg *config.Config, main string) {
	t.Helper()
	pc := cfg.Projects["proj"]
	pc.Path = main
	cfg.Projects["proj"] = pc
	if err := cfg.SetProjectGitHubRepos("proj", []config.GitHubRepoRef{{Owner: "acme", Repo: "app"}}); err != nil {
		t.Fatal(err)
	}
	if err := cfg.SetProjectCherryPickTargets("proj", []string{"staging"}); err != nil {
		t.Fatal(err)
	}
}

func setupWebConflictRepo(t *testing.T) (remote, main, conflictSHA string) {
	t.Helper()
	remote, main = setupWebCherryPickRepo(t)
	side := filepath.Join(t.TempDir(), "side")
	runGitWeb(t, t.TempDir(), "clone", remote, side)
	runGitWeb(t, side, "config", "user.name", "test")
	runGitWeb(t, side, "config", "user.email", "test@example.com")
	runGitWeb(t, side, "checkout", "staging")
	if err := os.WriteFile(filepath.Join(side, "README"), []byte("staging\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGitWeb(t, side, "add", "README")
	runGitWeb(t, side, "commit", "-m", "staging readme")
	runGitWeb(t, side, "push", "origin", "staging")
	runGitWeb(t, main, "fetch", "origin")
	runGitWeb(t, main, "config", "commit.gpgsign", "false")
	if err := os.WriteFile(filepath.Join(main, "README"), []byte("mainline\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGitWeb(t, main, "add", "README")
	runGitWeb(t, main, "commit", "-m", "main readme")
	runGitWeb(t, main, "push", "origin", "main")
	var err error
	conflictSHA, err = gitworktreeOutput(t, main, "rev-parse", "HEAD")
	if err != nil {
		t.Fatal(err)
	}
	return remote, main, conflictSHA
}

func originSHAWeb(t *testing.T, repo, branch string) string {
	t.Helper()
	runGitWeb(t, repo, "fetch", "origin")
	sha, err := gitworktreeOutput(t, repo, "rev-parse", "--verify", "origin/"+branch+"^{commit}")
	if err != nil {
		t.Fatal(err)
	}
	return sha
}

func runGitWeb(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
	cmd.Env = append(os.Environ(),
		"GIT_AUTHOR_NAME=test", "GIT_AUTHOR_EMAIL=test@example.com",
		"GIT_COMMITTER_NAME=test", "GIT_COMMITTER_EMAIL=test@example.com",
	)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
}

func TestWebAPICherryPickResolve(t *testing.T) {
	srv, cfg, _ := testServer(t)
	_, main, conflictSHA := setupWebConflictRepo(t)
	pointProjectAt(t, cfg, main)
	before := originSHAWeb(t, main, "staging")
	post := func(path, body string) *httptest.ResponseRecorder {
		t.Helper()
		return webAPIReq(t, srv, http.MethodPost, "/projects/proj"+path, "", webAPIOpenCSRF, body)
	}
	pick := func(sha string) string {
		t.Helper()
		w := post("/commits/cherrypick", `{"owner":"acme","repo":"app","target":"staging","shas":["`+sha+`"]}`)
		id, _ := userAPIDecodeMap(t, w.Body)["jobId"].(string)
		if !gitworktree.ValidJobID(id) {
			t.Fatalf("status=%d, want a conflict job", w.Code)
		}
		return id
	}

	id := pick(conflictSHA)
	base := "/cherrypick/" + id
	// Continuing too early must leave the job to resolve, not end it.
	if w := post(base+"/continue", `{}`); w.Code != http.StatusBadRequest {
		t.Fatalf("unresolved continue: status=%d body=%s", w.Code, w.Body)
	}
	assertAuditAction(t, srv, audit.ActionGitCherryPickContinue, false)
	got := userAPIDecodeMap(t, webAPIReq(t, srv, http.MethodGet, "/projects/proj"+base, "", "", "").Body)
	if got["status"] != gitworktree.JobStatusConflict || got["picked"] != float64(0) {
		t.Fatalf("job after an early continue: %v", got)
	}
	if w := post(base+"/file", `{"path":"README","content":"mainline\n"}`); w.Code != http.StatusOK {
		t.Fatalf("save: status=%d body=%s", w.Code, w.Body)
	}
	if w := post(base+"/continue", `{}`); w.Code != http.StatusOK {
		t.Fatalf("continue: status=%d body=%s", w.Code, w.Body)
	}
	assertAuditAction(t, srv, audit.ActionGitCherryPickContinue, true)
	if originSHAWeb(t, main, "staging") == before {
		t.Fatal("continue must push")
	}
	if w := post(base+"/abort", `{}`); w.Code != http.StatusConflict {
		t.Fatalf("abort of a pushed job: status=%d", w.Code)
	}
}

func TestWebAPICherryPickAbort(t *testing.T) {
	srv, cfg, _ := testServer(t)
	_, main, conflictSHA := setupWebConflictRepo(t)
	pointProjectAt(t, cfg, main)
	before := originSHAWeb(t, main, "staging")
	id := postConflictJob(t, srv, conflictSHA)
	j, err := gitworktree.LoadJob(cfg.DataDir, id)
	if err != nil {
		t.Fatal(err)
	}
	// A failed job keeps its checkout until someone aborts it.
	j.Status = gitworktree.JobStatusFailed
	if err := gitworktree.SaveJob(cfg.DataDir, j); err != nil {
		t.Fatal(err)
	}
	w := webAPIReq(t, srv, http.MethodPost, "/projects/proj/cherrypick/"+id+"/abort", "", webAPIOpenCSRF, `{}`)
	if w.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", w.Code, w.Body)
	}
	assertAuditAction(t, srv, audit.ActionGitCherryPickAbort, true)
	if _, err := os.Stat(j.Checkout); !os.IsNotExist(err) {
		t.Fatalf("checkout still there: %v", err)
	}
	if originSHAWeb(t, main, "staging") != before {
		t.Fatal("abort moved the remote")
	}
}

func TestWebAPICherryPickNeedsCanShip(t *testing.T) {
	srv, cfg, _ := authOnServer(t)
	if err := cfg.SetProjectSafeTeam("proj", true, "investigator", ""); err != nil {
		t.Fatal(err)
	}
	id := seedFakeConflictJob(t, cfg)
	sid, csrf := webAPISession(t, srv, "member-1", config.WebRoleMember)
	for action, name := range map[string]string{
		"continue": audit.ActionGitCherryPickContinue,
		"abort":    audit.ActionGitCherryPickAbort,
		"suggest":  audit.ActionGitCherryPickSuggest,
		"file":     audit.ActionGitCherryPick,
		"ours":     audit.ActionGitCherryPick,
	} {
		w := webAPIReq(t, srv, http.MethodPost, "/projects/proj/cherrypick/"+id+"/"+action, sid, csrf, `{"path":"README"}`)
		if w.Code != http.StatusForbidden {
			t.Errorf("%s: status=%d body=%s", action, w.Code, w.Body)
		}
		assertAuditAction(t, srv, name, false)
	}
	w := webAPIReq(t, srv, http.MethodPost, "/projects/proj/commits/force-push", sid, csrf, `{"target":"staging","sha":"abc"}`)
	if w.Code != http.StatusForbidden {
		t.Errorf("force-push: status=%d body=%s", w.Code, w.Body)
	}
	assertAuditAction(t, srv, audit.ActionGitForcePush, false)
}
