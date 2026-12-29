package web

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/acoshift/grokwork/internal/bot"
	"github.com/acoshift/grokwork/internal/checks"
	"github.com/acoshift/grokwork/internal/config"
	"github.com/acoshift/grokwork/internal/ghapp/ghapptest"
	"github.com/acoshift/grokwork/internal/history"
	"github.com/acoshift/grokwork/internal/projmemory"
	"github.com/acoshift/grokwork/internal/sessionstore"
)

// The phone calls these routes with a gl_ Bearer token. Cookie tests of the
// same handlers do not prove that mount.
func TestUserAPIIOSGapRoutesAnswerBearer(t *testing.T) {
	f := newAuthFixture(t, func(cfg *config.Config) {
		cfg.WebAuth.Features.StartSessions = true
		cfg.WebAuth.Features.ProjectAgent = true
	})
	enableUserAPI(t, f.cfg)
	if err := f.srv.sessions.Set("w_gap", sessionstore.Entry{
		Project: "proj", OwnerID: "member-1", Goal: "ship it",
		LastVerify:  &sessionstore.LastVerify{Name: "unit", OK: true, Summary: "unit pass", RunID: "run-1"},
		ShipBlocked: "checks failed",
	}); err != nil {
		t.Fatal(err)
	}

	member := mintMemberLoginToken(t, f.srv)
	viewer := mintViewerLoginToken(t, f.srv)
	admin := mintUserAPIAdminToken(t, f.srv)

	got := userAPIReq(t, f.srv, http.MethodGet, "/api/user/v1/sessions/w_gap", member, "", "")
	if got.Code != http.StatusOK {
		t.Fatalf("session get status=%d body=%s", got.Code, got.Body.String())
	}
	var session map[string]any
	if err := json.Unmarshal(got.Body.Bytes(), &session); err != nil {
		t.Fatal(err)
	}
	if session["shipBlocked"] != "checks failed" {
		t.Fatalf("shipBlocked=%v", session["shipBlocked"])
	}
	verify, _ := session["lastVerify"].(map[string]any)
	if verify["runId"] != "run-1" {
		t.Fatalf("lastVerify=%v", session["lastVerify"])
	}

	for _, path := range []string{
		"/api/user/v1/projects/proj/checks",
		"/api/user/v1/projects/proj/checks-file",
		"/api/user/v1/projects/proj/memory-suggestions",
		"/api/user/v1/agent-chats",
	} {
		w := userAPIReq(t, f.srv, http.MethodGet, path, member, "", "")
		if w.Code != http.StatusOK {
			t.Fatalf("GET %s status=%d body=%s", path, w.Code, w.Body.String())
		}
	}

	if w := userAPIReq(t, f.srv, http.MethodGet, "/api/user/v1/agent-chats", viewer, "", ""); w.Code != http.StatusForbidden {
		t.Fatalf("viewer agent-chats status=%d body=%s", w.Code, w.Body.String())
	}

	if w := userAPIReq(t, f.srv, http.MethodPost, "/api/user/v1/sessions/missing/verify", member, "", ""); w.Code != http.StatusNotFound {
		t.Fatalf("verify missing status=%d body=%s", w.Code, w.Body.String())
	}
	if w := userAPIReq(t, f.srv, http.MethodPost, "/api/user/v1/sessions/w_gap/verify", viewer, "", ""); w.Code != http.StatusForbidden {
		t.Fatalf("viewer verify status=%d body=%s", w.Code, w.Body.String())
	}
	if w := userAPIReq(t, f.srv, http.MethodPost, "/api/user/v1/sessions/missing/ship", member, "", `{"anyway":false}`); w.Code != http.StatusNotFound {
		t.Fatalf("ship missing status=%d body=%s", w.Code, w.Body.String())
	}
	if w := userAPIReq(t, f.srv, http.MethodPost, "/api/user/v1/sessions/w_gap/ship", viewer, "", `{"anyway":true}`); w.Code != http.StatusForbidden && w.Code != http.StatusNotFound {
		t.Fatalf("viewer ship status=%d body=%s", w.Code, w.Body.String())
	}

	if w := userAPIReq(t, f.srv, http.MethodPost, "/api/user/v1/projects/proj/checks/missing/stop", member, "", ""); w.Code != http.StatusNotFound {
		t.Fatalf("stop missing status=%d body=%s", w.Code, w.Body.String())
	}
	if w := userAPIReq(t, f.srv, http.MethodGet, "/api/user/v1/projects/proj/checks/missing", member, "", ""); w.Code != http.StatusNotFound {
		t.Fatalf("get missing run status=%d body=%s", w.Code, w.Body.String())
	}
	if w := userAPIReq(t, f.srv, http.MethodGet, "/api/user/v1/projects/proj/checks/missing/log?check=a", member, "", ""); w.Code != http.StatusNotFound {
		t.Fatalf("log missing status=%d body=%s", w.Code, w.Body.String())
	}
	if w := userAPIReq(t, f.srv, http.MethodPost, "/api/user/v1/prs/acme/app/1/checks", member, "", ""); w.Code == http.StatusUnauthorized || w.Code >= 500 {
		t.Fatalf("pr checks status=%d body=%s", w.Code, w.Body.String())
	}

	if w := userAPIReq(t, f.srv, http.MethodPost, "/api/user/v1/projects/proj/memory-suggestions/sg_missing/keep", member, "", `{"name":"n","description":"d","body":"b"}`); w.Code != http.StatusNotFound && w.Code != http.StatusForbidden {
		t.Fatalf("keep missing status=%d body=%s", w.Code, w.Body.String())
	}
	if w := userAPIReq(t, f.srv, http.MethodPost, "/api/user/v1/projects/proj/memory-suggestions/sg_missing/reject", member, "", `{}`); w.Code != http.StatusNotFound && w.Code != http.StatusForbidden {
		t.Fatalf("reject missing status=%d body=%s", w.Code, w.Body.String())
	}
	if w := userAPIReq(t, f.srv, http.MethodPost, "/api/user/v1/projects/proj/checks-file", viewer, "", `{"repo":"proj"}`); w.Code != http.StatusForbidden {
		t.Fatalf("viewer checks-file status=%d body=%s", w.Code, w.Body.String())
	}
	if w := userAPIReq(t, f.srv, http.MethodPost, "/api/user/v1/projects/proj/memory-suggestions", viewer, "", `{}`); w.Code != http.StatusForbidden {
		t.Fatalf("viewer memory-suggestions status=%d body=%s", w.Code, w.Body.String())
	}

	work := t.TempDir()
	gitIn(t, work, "init", "-q", "-b", "main")
	gitIn(t, work, "commit", "-q", "--allow-empty", "-m", "first")
	if err := os.MkdirAll(filepath.Join(work, ".grokwork"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(work, checks.Path), []byte("version: 1\nchecks:\n  slow: {run: \"sleep 30\"}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := f.srv.sessions.Set("w_verify", sessionstore.Entry{
		Project: "proj", OwnerID: "member-1", Goal: "check it", Cwd: work, WorktreeBranch: "grokwork/w_verify",
	}); err != nil {
		t.Fatal(err)
	}
	verified := userAPIReq(t, f.srv, http.MethodPost, "/api/user/v1/sessions/w_verify/verify", member, "", "")
	if verified.Code != http.StatusOK || !strings.Contains(verified.Body.String(), `"started"`) {
		t.Fatalf("verify status=%d body=%s", verified.Code, verified.Body.String())
	}
	var runID string
	deadline := time.Now().Add(5 * time.Second)
	for time.Until(deadline) > 0 {
		if id, running := f.srv.bot.Verifying("w_verify"); running && id != "" {
			runID = id
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if runID == "" {
		t.Fatal("verify started no check run")
	}
	gotRun := userAPIReq(t, f.srv, http.MethodGet, "/api/user/v1/projects/proj/checks/"+runID, member, "", "")
	if gotRun.Code != http.StatusOK || !strings.Contains(gotRun.Body.String(), runID) {
		t.Fatalf("get run status=%d body=%s", gotRun.Code, gotRun.Body.String())
	}
	gotLog := userAPIReq(t, f.srv, http.MethodGet, "/api/user/v1/projects/proj/checks/"+runID+"/log?check=slow", member, "", "")
	if gotLog.Code != http.StatusOK || !strings.Contains(gotLog.Body.String(), `"log"`) {
		t.Fatalf("log status=%d body=%s", gotLog.Code, gotLog.Body.String())
	}
	stopped := userAPIReq(t, f.srv, http.MethodPost, "/api/user/v1/projects/proj/checks/"+runID+"/stop", member, "", "")
	if stopped.Code != http.StatusOK || !strings.Contains(stopped.Body.String(), `"ok":true`) {
		t.Fatalf("stop status=%d body=%s", stopped.Code, stopped.Body.String())
	}

	if err := f.srv.sessions.Set("w_ship", sessionstore.Entry{
		Project: "proj", OwnerID: "member-1", Goal: "ship it",
		ShipMode: sessionstore.ShipModeDirect, ShipBlocked: "checks failed",
	}); err != nil {
		t.Fatal(err)
	}
	shipped := userAPIReq(t, f.srv, http.MethodPost, "/api/user/v1/sessions/w_ship/ship", member, "", `{"anyway":true}`)
	if shipped.Code != http.StatusOK || !strings.Contains(shipped.Body.String(), `"ok":true`) {
		t.Fatalf("ship status=%d body=%s", shipped.Code, shipped.Body.String())
	}
	bot.WaitIdleForTest(f.srv.bot, 5*time.Second)

	if err := f.cfg.SetProjectGitHubRepos("proj", []config.GitHubRepoRef{{Owner: "acme", Repo: "app"}}); err != nil {
		t.Fatal(err)
	}
	if err := f.cfg.SetProjectChecks("proj", true, false); err != nil {
		t.Fatal(err)
	}
	projDir, _ := f.cfg.ProjectPath("proj")
	origin := t.TempDir()
	gitIn(t, origin, "init", "-q", "--bare", "-b", "main")
	gitIn(t, projDir, "init", "-q", "-b", "main")
	gitIn(t, projDir, "commit", "-q", "--allow-empty", "-m", "first")
	gitIn(t, projDir, "remote", "add", "origin", origin)
	gitIn(t, projDir, "push", "-q", "origin", "main")
	gitIn(t, projDir, "checkout", "-q", "-b", "feat")
	gitIn(t, projDir, "commit", "-q", "--allow-empty", "-m", "feat")
	gitIn(t, projDir, "push", "-q", "origin", "feat")
	sha, err := exec.CommandContext(t.Context(), "git", "-C", projDir, "rev-parse", "HEAD").Output()
	if err != nil {
		t.Fatal(err)
	}
	head := strings.TrimSpace(string(sha))
	f.srv.ghRunner = func(_ context.Context, _, name string, args ...string) ([]byte, error) {
		joined := name + " " + strings.Join(args, " ")
		if strings.Contains(joined, "pr view") {
			return []byte(`{"number":1,"url":"https://github.com/acme/app/pull/1","title":"CI PR","state":"OPEN","isDraft":false,"headRefOid":"` + head + `","headRefName":"feat","baseRefName":"main","body":"b","author":{"login":"z"},"additions":1,"deletions":0,"changedFiles":1,"comments":[]}`), nil
		}
		return []byte("[]"), nil
	}
	prChecks := userAPIReq(t, f.srv, http.MethodPost, "/api/user/v1/prs/acme/app/1/checks", member, "", `{"project":"proj"}`)
	if prChecks.Code != http.StatusOK || !strings.Contains(prChecks.Body.String(), `"ok":true`) {
		t.Fatalf("pr checks success status=%d body=%s", prChecks.Code, prChecks.Body.String())
	}

	wrote := userAPIReq(t, f.srv, http.MethodPost, "/api/user/v1/projects/proj/checks-file", member, "", `{"repo":"proj"}`)
	if wrote.Code != http.StatusOK || !strings.Contains(wrote.Body.String(), `"sessionId"`) {
		t.Fatalf("checks-file write status=%d body=%s", wrote.Code, wrote.Body.String())
	}
	bot.WaitIdleForTest(f.srv.bot, 5*time.Second)

	mem := f.srv.bot.Memory()
	if _, err := mem.Suggest("proj", []projmemory.Suggestion{
		{Name: "one", Description: "First", Body: "b"},
		{Name: "two", Description: "Second", Body: "b"},
	}, nil); err != nil {
		t.Fatal(err)
	}
	waiting, err := mem.Suggested("proj")
	if err != nil || len(waiting.Waiting) != 2 {
		t.Fatalf("suggestions=%+v err=%v", waiting, err)
	}
	kept := userAPIReq(t, f.srv, http.MethodPost, "/api/user/v1/projects/proj/memory-suggestions/"+waiting.Waiting[0].ID+"/keep", member, "", `{"name":"one","description":"Edited","body":"b"}`)
	if kept.Code != http.StatusOK || !strings.Contains(kept.Body.String(), `"ok":true`) {
		t.Fatalf("keep status=%d body=%s", kept.Code, kept.Body.String())
	}
	rejected := userAPIReq(t, f.srv, http.MethodPost, "/api/user/v1/projects/proj/memory-suggestions/"+waiting.Waiting[1].ID+"/reject", member, "", `{}`)
	if rejected.Code != http.StatusOK || !strings.Contains(rejected.Body.String(), `"ok":true`) {
		t.Fatalf("reject status=%d body=%s", rejected.Code, rejected.Body.String())
	}
	if err := f.srv.history.Append("w_gap", history.Turn{Prompt: "note this", Response: "done", Status: "done", Project: "proj"}); err != nil {
		t.Fatal(err)
	}
	suggested := userAPIReq(t, f.srv, http.MethodPost, "/api/user/v1/projects/proj/memory-suggestions", member, "", `{}`)
	if suggested.Code != http.StatusOK || !strings.Contains(suggested.Body.String(), `"ok":true`) {
		t.Fatalf("suggest status=%d body=%s", suggested.Code, suggested.Body.String())
	}

	if w := userAPIReq(t, f.srv, http.MethodPost, "/api/user/v1/config/project-checks", member, "", `{"project":"proj","enabled":true}`); w.Code != http.StatusForbidden {
		t.Fatalf("member project-checks status=%d body=%s", w.Code, w.Body.String())
	}
	if w := userAPIReq(t, f.srv, http.MethodPost, "/api/user/v1/config/checks", member, "", `{"paused":true}`); w.Code != http.StatusForbidden {
		t.Fatalf("member checks settings status=%d body=%s", w.Code, w.Body.String())
	}
	if w := userAPIReq(t, f.srv, http.MethodPost, "/api/user/v1/config/project-checks", admin, "", `{"project":"proj","enabled":true,"report":true}`); w.Code != http.StatusOK {
		t.Fatalf("admin project-checks status=%d body=%s", w.Code, w.Body.String())
	}
	if w := userAPIReq(t, f.srv, http.MethodPost, "/api/user/v1/config/checks", admin, "", `{"paused":true}`); w.Code != http.StatusOK {
		t.Fatalf("admin checks settings status=%d body=%s", w.Code, w.Body.String())
	}
	cfg := userAPIReq(t, f.srv, http.MethodGet, "/api/user/v1/config?project=proj", admin, "", "")
	if cfg.Code != http.StatusOK {
		t.Fatalf("config get status=%d body=%s", cfg.Code, cfg.Body.String())
	}
	body := cfg.Body.String()
	for _, want := range []string{`"checksEnabled":true`, `"checksReport":true`, `"paused":true`} {
		if !strings.Contains(body, want) {
			t.Fatalf("config GET missing %s: %s", want, body)
		}
	}
}

func TestUserAPIIOSAdminGapRoutesAnswerBearer(t *testing.T) {
	f := newAuthFixture(t, nil)
	enableUserAPI(t, f.cfg)
	member := mintMemberLoginToken(t, f.srv)
	admin := mintUserAPIAdminToken(t, f.srv)

	cfg := userAPIReq(t, f.srv, http.MethodGet, "/api/user/v1/config?project=proj", admin, "", "")
	if cfg.Code != http.StatusOK {
		t.Fatalf("config get status=%d body=%s", cfg.Code, cfg.Body.String())
	}
	body := cfg.Body.String()
	for _, want := range []string{`"githubApp"`, `"memoryEnabled"`, `"claudeTokenSet"`, `"repoFolder"`, `"repoWorktrees"`} {
		if !strings.Contains(body, want) {
			t.Fatalf("config GET missing %s: %s", want, body)
		}
	}

	for _, tc := range []struct {
		action, payload string
	}{
		{"project-create", `{"name":"shop"}`},
		{"github-app", `{"appId":"42"}`},
		{"project-github-app", `{"project":"proj","mode":"off"}`},
		{"github-app-check", `{}`},
		{"project-claude", `{"project":"proj","token":"sk-ant-oat01-SECRET"}`},
		{"project-memory", `{"project":"proj","enabled":false}`},
		{"project-repo-worktrees", `{"project":"proj","enabled":false}`},
	} {
		if w := userAPIReq(t, f.srv, http.MethodPost, "/api/user/v1/config/"+tc.action, member, "", tc.payload); w.Code != http.StatusForbidden {
			t.Fatalf("member %s status=%d body=%s", tc.action, w.Code, w.Body.String())
		}
	}

	created := userAPIReq(t, f.srv, http.MethodPost, "/api/user/v1/config/project-create", admin, "", `{"name":"shop"}`)
	if created.Code != http.StatusOK {
		t.Fatalf("admin project-create status=%d body=%s", created.Code, created.Body.String())
	}
	if _, ok := f.cfg.ProjectRoot("shop"); !ok {
		t.Fatal("project-create did not add the project")
	}

	if w := userAPIReq(t, f.srv, http.MethodPost, "/api/user/v1/config/project-memory", admin, "", `{"project":"proj","enabled":false}`); w.Code != http.StatusOK {
		t.Fatalf("admin project-memory status=%d body=%s", w.Code, w.Body.String())
	}
	if f.cfg.ProjectMemoryEnabled("proj") {
		t.Fatal("project-memory did not turn memory off")
	}

	if w := userAPIReq(t, f.srv, http.MethodPost, "/api/user/v1/config/project-claude", admin, "", `{"project":"proj","token":"sk-ant-oat01-SECRET"}`); w.Code != http.StatusOK {
		t.Fatalf("admin project-claude status=%d body=%s", w.Code, w.Body.String())
	}
	item, ok := f.srv.userMCPProjectConfigItem("proj")
	if !ok || !item.ClaudeTokenSet {
		t.Fatalf("project-claude did not store a token: %+v", item)
	}

	if w := userAPIReq(t, f.srv, http.MethodPost, "/api/user/v1/config/project-repo-worktrees", admin, "", `{"project":"proj","enabled":false}`); w.Code != http.StatusOK {
		t.Fatalf("admin project-repo-worktrees status=%d body=%s", w.Code, w.Body.String())
	}

	if w := userAPIReq(t, f.srv, http.MethodPost, "/api/user/v1/config/project-github-app", admin, "", `{"project":"proj","mode":"off"}`); w.Code != http.StatusOK {
		t.Fatalf("admin project-github-app status=%d body=%s", w.Code, w.Body.String())
	}
	if mode, _ := f.cfg.ProjectGitHubAppMode("proj"); mode != "off" {
		t.Fatalf("project-github-app mode=%s", mode)
	}

	gh := ghapptest.New(t, "acme/app")
	f.srv.bot.GitHubApps().Base = gh.URL
	saved, err := json.Marshal(map[string]any{"appId": "42", "privateKey": gh.Key})
	if err != nil {
		t.Fatal(err)
	}
	if w := userAPIReq(t, f.srv, http.MethodPost, "/api/user/v1/config/github-app", admin, "", string(saved)); w.Code != http.StatusOK {
		t.Fatalf("admin github-app status=%d body=%s", w.Code, w.Body.String())
	}
	if w := userAPIReq(t, f.srv, http.MethodPost, "/api/user/v1/config/github-app-check", admin, "", `{}`); w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"ok":true`) {
		t.Fatalf("admin github-app-check status=%d body=%s", w.Code, w.Body.String())
	}
}

func TestUserAPIProjectRepoAddRemoveAnswerBearer(t *testing.T) {
	f := newAuthFixture(t, nil)
	enableUserAPI(t, f.cfg)
	fail := true
	f.srv.cloneRepo = func(_ context.Context, _, dest, _ string) error {
		if fail {
			return errors.New("no access")
		}
		cmd := exec.Command("git", "init", dest)
		cmd.Env = append(os.Environ(), "GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@t", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@t")
		return cmd.Run()
	}
	member := mintMemberLoginToken(t, f.srv)
	admin := mintUserAPIAdminToken(t, f.srv)

	if w := userAPIReq(t, f.srv, http.MethodPost, "/api/user/v1/config/project-create", admin, "", `{"name":"shop"}`); w.Code != http.StatusOK {
		t.Fatalf("create status=%d body=%s", w.Code, w.Body.String())
	}
	listed := userAPIReq(t, f.srv, http.MethodGet, "/api/user/v1/config?project=shop", admin, "", "")
	if listed.Code != http.StatusOK || !strings.Contains(listed.Body.String(), `"repositories"`) {
		t.Fatalf("config repositories status=%d body=%s", listed.Code, listed.Body.String())
	}
	// A folder Grok Work made lists repositories and is not a person-made repoFolder.
	if strings.Contains(listed.Body.String(), `"repoFolder":true`) {
		t.Fatalf("managed folder reported repoFolder: %s", listed.Body.String())
	}
	plain := userAPIReq(t, f.srv, http.MethodGet, "/api/user/v1/config?project=proj", admin, "", "")
	if plain.Code != http.StatusOK || strings.Contains(plain.Body.String(), `"repositories"`) {
		t.Fatalf("checkout config repositories status=%d body=%s", plain.Code, plain.Body.String())
	}

	add := `{"project":"shop","remote":"acoshift/grokwork","branch":"dev"}`
	if w := userAPIReq(t, f.srv, http.MethodPost, "/api/user/v1/config/project-repo-add", member, "", add); w.Code != http.StatusForbidden {
		t.Fatalf("member add status=%d body=%s", w.Code, w.Body.String())
	}
	if w := userAPIReq(t, f.srv, http.MethodPost, "/api/user/v1/config/project-repo-remove", member, "", `{"project":"shop","repo":"grokwork"}`); w.Code != http.StatusForbidden {
		t.Fatalf("member remove status=%d body=%s", w.Code, w.Body.String())
	}

	if w := userAPIReq(t, f.srv, http.MethodPost, "/api/user/v1/config/project-repo-add", admin, "", add); w.Code != http.StatusOK {
		t.Fatalf("admin add status=%d body=%s", w.Code, w.Body.String())
	}
	f.srv.repoJobs.wg.Wait()
	repos := f.srv.projectReposJSON(t.Context(), "shop")
	if len(repos) != 1 || repos[0]["state"] != repoStateFailed || repos[0]["spec"] != "acoshift/grokwork" {
		t.Fatalf("failed clone repos=%v", repos)
	}

	fail = false
	if w := userAPIReq(t, f.srv, http.MethodPost, "/api/user/v1/config/project-repo-add", admin, "", add); w.Code != http.StatusOK {
		t.Fatalf("retry status=%d body=%s", w.Code, w.Body.String())
	}
	f.srv.repoJobs.wg.Wait()
	repos = f.srv.projectReposJSON(t.Context(), "shop")
	if len(repos) != 1 || repos[0]["state"] != repoStateReady || repos[0]["name"] != "grokwork" {
		t.Fatalf("ready repos=%v", repos)
	}

	if w := userAPIReq(t, f.srv, http.MethodPost, "/api/user/v1/config/project-repo-remove", admin, "", `{"project":"shop","repo":"grokwork"}`); w.Code != http.StatusOK {
		t.Fatalf("admin remove status=%d body=%s", w.Code, w.Body.String())
	}
	if repos := f.srv.projectReposJSON(t.Context(), "shop"); len(repos) != 0 {
		t.Fatalf("after remove repos=%v", repos)
	}
}

func TestUserAPIScheduleCreateSaveDeleteAnswerBearer(t *testing.T) {
	f := newAuthFixture(t, func(cfg *config.Config) {
		cfg.WebAuth.Features.StartSessions = true
	})
	enableUserAPI(t, f.cfg)
	member := mintMemberLoginToken(t, f.srv)
	viewer := mintViewerLoginToken(t, f.srv)
	body := `{"name":"Weekly deps","prompt":"update","every":"week","days":[1],"time":"09:00","timezone":"Asia/Bangkok"}`
	const base = "/api/user/v1/projects/proj/schedules"

	if w := userAPIReq(t, f.srv, http.MethodPost, base, viewer, "", body); w.Code != http.StatusForbidden {
		t.Fatalf("viewer create status=%d body=%s", w.Code, w.Body.String())
	}
	created := userAPIReq(t, f.srv, http.MethodPost, base, member, "", body)
	if created.Code != http.StatusOK {
		t.Fatalf("create status=%d body=%s", created.Code, created.Body.String())
	}
	var got struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(created.Body.Bytes(), &got); err != nil || got.ID == "" {
		t.Fatalf("create body=%s err=%v", created.Body.String(), err)
	}

	list := userAPIReq(t, f.srv, http.MethodGet, base, member, "", "")
	if list.Code != http.StatusOK || !strings.Contains(list.Body.String(), got.ID) || !strings.Contains(list.Body.String(), `"canCreate":true`) {
		t.Fatalf("list status=%d body=%s", list.Code, list.Body.String())
	}

	edit := `{"name":"Renamed","prompt":"update","every":"week","days":[1],"time":"09:00","timezone":"Asia/Bangkok"}`
	if w := userAPIReq(t, f.srv, http.MethodPost, base+"/"+got.ID, viewer, "", edit); w.Code != http.StatusForbidden {
		t.Fatalf("viewer save status=%d body=%s", w.Code, w.Body.String())
	}
	saved := userAPIReq(t, f.srv, http.MethodPost, base+"/"+got.ID, member, "", edit)
	if saved.Code != http.StatusOK || !strings.Contains(saved.Body.String(), `"name":"Renamed"`) {
		t.Fatalf("save status=%d body=%s", saved.Code, saved.Body.String())
	}

	if w := userAPIReq(t, f.srv, http.MethodPost, base+"/"+got.ID+"/delete", viewer, "", `{}`); w.Code != http.StatusForbidden {
		t.Fatalf("viewer delete status=%d body=%s", w.Code, w.Body.String())
	}
	if w := userAPIReq(t, f.srv, http.MethodPost, base+"/"+got.ID+"/delete", member, "", `{}`); w.Code != http.StatusOK {
		t.Fatalf("delete status=%d body=%s", w.Code, w.Body.String())
	}
	after := userAPIReq(t, f.srv, http.MethodGet, base, member, "", "")
	if after.Code != http.StatusOK || strings.Contains(after.Body.String(), got.ID) {
		t.Fatalf("after delete status=%d body=%s", after.Code, after.Body.String())
	}

	off := newAuthFixture(t, nil)
	enableUserAPI(t, off.cfg)
	if w := userAPIReq(t, off.srv, http.MethodPost, base, mintMemberLoginToken(t, off.srv), "", body); w.Code != http.StatusNotFound {
		t.Fatalf("startSessions off create status=%d body=%s", w.Code, w.Body.String())
	}
}

func TestUserAPIAgentChatsOffIs404(t *testing.T) {
	f := newAuthFixture(t, nil)
	enableUserAPI(t, f.cfg)
	w := userAPIReq(t, f.srv, http.MethodGet, "/api/user/v1/agent-chats", mintMemberLoginToken(t, f.srv), "", "")
	if w.Code != http.StatusNotFound {
		t.Fatalf("feature off status=%d body=%s", w.Code, w.Body.String())
	}
}
