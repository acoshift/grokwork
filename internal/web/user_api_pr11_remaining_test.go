package web

import (
	"encoding/json"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/acoshift/grokwork/internal/bot"
	"github.com/acoshift/grokwork/internal/config"
	"github.com/acoshift/grokwork/internal/ghpr"
	"github.com/acoshift/grokwork/internal/history"
	"github.com/acoshift/grokwork/internal/sessionstore"
)

func TestUserAPIErrorGetForwardsDeploysLocator(t *testing.T) {
	f := newAuthFixture(t, nil)
	enableUserAPI(t, f.cfg)
	if err := f.cfg.SetProjectErrorsDeploys("proj", true, "app", "asia", "api", "", false); err != nil {
		t.Fatal(err)
	}
	member := mintMemberLoginToken(t, f.srv)

	missing := userAPIReq(t, f.srv, http.MethodGet, "/api/user/v1/projects/proj/errors/deploys/err-1", member, "", "")
	if missing.Code == http.StatusOK {
		t.Fatalf("deploys get without locator must fail: %s", missing.Body.String())
	}
	if !strings.Contains(missing.Body.String(), "location and name are required") {
		t.Fatalf("missing locator error=%s", missing.Body.String())
	}

	located := userAPIReq(t, f.srv, http.MethodGet, "/api/user/v1/projects/proj/errors/deploys/err-1?location=asia&name=api", member, "", "")
	if strings.Contains(located.Body.String(), "location and name are required") {
		t.Fatalf("query locator was dropped: %s", located.Body.String())
	}
}

func TestUserAPIWhoamiIncludesSafeOpsAndStorageFlags(t *testing.T) {
	f := newAuthFixture(t, nil)
	enableUserAPI(t, f.cfg)
	if err := f.cfg.SetProjectCapabilityByUser("proj", "member-1", "investigator"); err != nil {
		t.Fatal(err)
	}
	member := mintMemberLoginToken(t, f.srv)
	w := userAPIReq(t, f.srv, http.MethodGet, "/api/user/v1/whoami", member, "", "")
	if w.Code != http.StatusOK {
		t.Fatalf("whoami status=%d body=%s", w.Code, w.Body.String())
	}
	var out map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	caps, _ := out["capabilities"].(map[string]any)
	proj, _ := caps["proj"].(map[string]any)
	if proj["fileEscalation"] != true {
		t.Fatalf("investigator fileEscalation=%v", proj["fileEscalation"])
	}
	if _, ok := proj["safeOps"]; !ok {
		t.Fatalf("whoami missing safeOps: %s", w.Body.String())
	}
	if proj["canShip"] == true {
		t.Fatalf("investigator must not ship: %s", w.Body.String())
	}
}

func TestUserAPIErrorFixAndResolveRequireShip(t *testing.T) {
	f := newAuthFixture(t, func(cfg *config.Config) {
		cfg.WebAuth.Features.StartSessions = true
	})
	enableUserAPI(t, f.cfg)
	if err := f.cfg.SetProjectErrorsDeploys("proj", true, "app", "asia", "api", "", false); err != nil {
		t.Fatal(err)
	}
	if err := f.cfg.SetProjectCapabilityByUser("proj", "member-1", "investigator"); err != nil {
		t.Fatal(err)
	}
	member := mintMemberLoginToken(t, f.srv)
	body := `{"location":"asia","name":"api"}`
	fix := userAPIReq(t, f.srv, http.MethodPost, "/api/user/v1/projects/proj/errors/deploys/err-1/fix", member, "", body)
	if fix.Code == http.StatusOK {
		t.Fatalf("investigator error fix must fail: %s", fix.Body.String())
	}
	resolve := userAPIReq(t, f.srv, http.MethodPost, "/api/user/v1/projects/proj/errors/deploys/err-1/resolve", member, "", body)
	if resolve.Code == http.StatusOK {
		t.Fatalf("investigator error resolve must fail: %s", resolve.Body.String())
	}
}

func TestUserAPISessionGetIncludesSpend(t *testing.T) {
	f := newAuthFixture(t, nil)
	enableUserAPI(t, f.cfg)
	if err := f.srv.sessions.Set("w_spend", sessionstore.Entry{
		Project: "proj", OwnerID: "member-1", Goal: "priced work",
	}); err != nil {
		t.Fatal(err)
	}
	if err := f.srv.history.Append("w_spend", history.Turn{
		At: "2026-12-24T00:00:00Z", User: "Member", UserID: "member-1",
		Prompt: "do it", Response: "done", Status: "done", Project: "proj",
		Model: "grok-4.6", Usage: &history.Usage{InputTokens: 10, OutputTokens: 5, TotalTokens: 15},
	}); err != nil {
		t.Fatal(err)
	}
	member := mintMemberLoginToken(t, f.srv)
	w := userAPIReq(t, f.srv, http.MethodGet, "/api/user/v1/sessions/w_spend", member, "", "")
	if w.Code != http.StatusOK {
		t.Fatalf("session get status=%d body=%s", w.Code, w.Body.String())
	}
	var out map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	spend, _ := out["spend"].(map[string]any)
	if spend == nil {
		t.Fatalf("session get missing spend: %s", w.Body.String())
	}
	if spend["turns"] != float64(1) {
		t.Fatalf("spend turns=%v", spend["turns"])
	}
	if spend["tokens"] != float64(15) {
		t.Fatalf("spend tokens=%v", spend["tokens"])
	}
}

func TestUserAPIBoundSessionsJSONListsLinearAndClickUpHits(t *testing.T) {
	f := newAuthFixture(t, nil)
	linear := sessionstore.Entry{Project: "proj", OwnerID: "member-1", Goal: "linear bind"}
	linear.UpsertIssue(sessionstore.TrackedIssue{
		Provider: sessionstore.ProviderLinear, Identifier: "ENG-9", Keyword: sessionstore.IssueKeywordFixes,
	})
	if err := f.srv.sessions.Set("w_linear", linear); err != nil {
		t.Fatal(err)
	}
	click := sessionstore.Entry{Project: "proj", OwnerID: "member-1", Goal: "clickup bind"}
	click.UpsertIssue(sessionstore.TrackedIssue{
		Provider: sessionstore.ProviderClickUp, CustomID: "DEV-3", Keyword: sessionstore.IssueKeywordFixes,
	})
	if err := f.srv.sessions.Set("w_click", click); err != nil {
		t.Fatal(err)
	}
	linearRows := f.srv.userMCPBoundSessionsJSON(f.srv.bot.FindByLinearIssue("proj", "ENG-9", true))
	if len(linearRows) != 1 || linearRows[0]["sessionId"] != "w_linear" {
		t.Fatalf("linear sessions=%v", linearRows)
	}
	clickRows := f.srv.userMCPBoundSessionsJSON(f.srv.bot.FindByClickUpIssue("proj", "", "DEV-3", "DEV-3", true))
	if len(clickRows) != 1 || clickRows[0]["sessionId"] != "w_click" {
		t.Fatalf("clickup sessions=%v", clickRows)
	}
}

func TestUserAPIDispatchInputsJSONAndCommitsCodePickers(t *testing.T) {
	rows := userMCPDispatchInputsJSON([]ghpr.DispatchInput{{
		Name: "env", Description: "target", Required: true, Default: "staging", Type: "choice", Options: []string{"staging", "prod"},
	}})
	if len(rows) != 1 || rows[0]["name"] != "env" || rows[0]["required"] != true {
		t.Fatalf("dispatch inputs=%v", rows)
	}

	f := newAuthFixture(t, nil)
	enableUserAPI(t, f.cfg)
	initUserAPIGitRepo(t, f.cfg.Projects["proj"].Path)
	member := mintMemberLoginToken(t, f.srv)

	commits := userAPIReq(t, f.srv, http.MethodGet, "/api/user/v1/projects/proj/commits?page=1", member, "", "")
	if commits.Code != http.StatusOK {
		t.Fatalf("commits status=%d body=%s", commits.Code, commits.Body.String())
	}
	var commitOut map[string]any
	if err := json.Unmarshal(commits.Body.Bytes(), &commitOut); err != nil {
		t.Fatal(err)
	}
	if _, ok := commitOut["refs"]; !ok {
		t.Fatalf("commits missing refs: %s", commits.Body.String())
	}
	if commitOut["page"] != float64(1) {
		t.Fatalf("commits page=%v", commitOut["page"])
	}

	code := userAPIReq(t, f.srv, http.MethodGet, "/api/user/v1/projects/proj/code", member, "", "")
	if code.Code != http.StatusOK {
		t.Fatalf("code status=%d body=%s", code.Code, code.Body.String())
	}
	var codeOut map[string]any
	if err := json.Unmarshal(code.Body.Bytes(), &codeOut); err != nil {
		t.Fatal(err)
	}
	if _, ok := codeOut["branches"]; !ok {
		t.Fatalf("code missing branches: %s", code.Body.String())
	}
	if _, ok := codeOut["commits"]; !ok {
		t.Fatalf("code missing commits: %s", code.Body.String())
	}
}

func TestUserAPISessionsListBoardLabelAndAuthorDequeue(t *testing.T) {
	f := newAuthFixture(t, func(cfg *config.Config) {
		cfg.WebAuth.Features.StartSessions = true
	})
	enableUserAPI(t, f.cfg)
	if err := f.srv.sessions.Set("w_open", sessionstore.Entry{
		Project: "proj", OwnerID: "member-1", Goal: "open-board-session", Label: sessionstore.LabelOpen,
	}); err != nil {
		t.Fatal(err)
	}
	if err := f.srv.sessions.Set("w_done", sessionstore.Entry{
		Project: "proj", OwnerID: "member-1", Goal: "done-board-session", Label: sessionstore.LabelDone,
	}); err != nil {
		t.Fatal(err)
	}
	member := mintMemberLoginToken(t, f.srv)
	open := userAPIReq(t, f.srv, http.MethodGet, "/api/user/v1/sessions?state=open&q=board-session", member, "", "")
	if open.Code != http.StatusOK {
		t.Fatalf("open list status=%d body=%s", open.Code, open.Body.String())
	}
	if !strings.Contains(open.Body.String(), "w_open") || strings.Contains(open.Body.String(), "w_done") {
		t.Fatalf("board label filter leaked: %s", open.Body.String())
	}

	if err := f.srv.sessions.Set("w_foreign", sessionstore.Entry{
		Project: "proj", OwnerID: "member-1", Goal: "owned by member",
	}); err != nil {
		t.Fatal(err)
	}
	if err := bot.SeedQueuedFollowupForTest(f.srv.bot, "w_foreign", "proj", "task-author", "allow-user", "Allow", "my follow-up"); err != nil {
		t.Fatal(err)
	}
	sid, _, err := f.srv.LoginAs("allow-user", "Allow", config.WebRoleMember)
	if err != nil {
		t.Fatal(err)
	}
	author := createLoginToken(t, f.srv.Handler(), sid, csrfFor(t, f.srv.Handler(), sid), "")
	rm := userAPIReq(t, f.srv, http.MethodPost, "/api/user/v1/sessions/w_foreign/dequeue", author, "", `{"taskId":"task-author"}`)
	if rm.Code != http.StatusOK {
		t.Fatalf("author dequeue status=%d body=%s", rm.Code, rm.Body.String())
	}
	if left := f.srv.bot.QueueItems("w_foreign"); len(left) != 0 {
		t.Fatalf("queue still=%v", left)
	}
}

func initUserAPIGitRepo(t *testing.T, dir string) {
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
	run("init")
	if err := os.WriteFile(filepath.Join(dir, "README"), []byte("hi\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	run("add", "README")
	run("commit", "-m", "init")
}
