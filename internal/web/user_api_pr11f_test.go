package web

import (
	"encoding/json"
	"net/http"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/acoshift/grokwork/internal/deploy"
	"github.com/acoshift/grokwork/internal/ghpr"
	"github.com/acoshift/grokwork/internal/history"
	"github.com/acoshift/grokwork/internal/identity"
	"github.com/acoshift/grokwork/internal/reviewstore"
	"github.com/acoshift/grokwork/internal/sessionstore"
)

func TestUserAPISessionGetIncludesAgentModelAndLastVerify(t *testing.T) {
	f := newAuthFixture(t, nil)
	enableUserAPI(t, f.cfg)
	if err := f.srv.sessions.Set("w_cli", sessionstore.Entry{
		Project: "proj", OwnerID: "member-1", Goal: "ship it",
		Agent: "grok", Model: "grok-4.6",
		LastVerify: &sessionstore.LastVerify{Name: "unit", OK: true, Summary: "unit pass"},
	}); err != nil {
		t.Fatal(err)
	}
	got := userAPIReq(t, f.srv, http.MethodGet, "/api/user/v1/sessions/w_cli", mintMemberLoginToken(t, f.srv), "", "")
	if got.Code != http.StatusOK {
		t.Fatalf("session get status=%d body=%s", got.Code, got.Body.String())
	}
	var out map[string]any
	if err := json.Unmarshal(got.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	if out["agent"] != "grok" || out["model"] != "grok-4.6" {
		t.Fatalf("cli=%v %v", out["agent"], out["model"])
	}
	verify, _ := out["lastVerify"].(map[string]any)
	if verify["summary"] != "unit pass" || verify["ok"] != true {
		t.Fatalf("lastVerify=%v", out["lastVerify"])
	}
}

func TestUserAPISessionsListIncludesTurnCountLastUserPRsAndPrompt(t *testing.T) {
	f := newAuthFixture(t, nil)
	enableUserAPI(t, f.cfg)
	if err := f.srv.sessions.Set("w_list", sessionstore.Entry{
		Project: "proj", OwnerID: "member-1", Goal: "list fields",
		PRs: []sessionstore.TrackedPR{{Number: 9, State: "OPEN", URL: "https://github.com/acme/app/pull/9"}},
	}); err != nil {
		t.Fatal(err)
	}
	if err := f.srv.history.Append("w_list", history.Turn{
		At: "2026-12-24T00:00:00Z", User: "Member", UserID: "member-1",
		Prompt: "do the list", Response: "done", Status: "done", Project: "proj",
	}); err != nil {
		t.Fatal(err)
	}
	got := userAPIReq(t, f.srv, http.MethodGet, "/api/user/v1/sessions", mintMemberLoginToken(t, f.srv), "", "")
	if got.Code != http.StatusOK {
		t.Fatalf("sessions list status=%d body=%s", got.Code, got.Body.String())
	}
	var out map[string]any
	if err := json.Unmarshal(got.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	rows, _ := out["sessions"].([]any)
	var row map[string]any
	for _, item := range rows {
		m, _ := item.(map[string]any)
		if m["sessionId"] == "w_list" {
			row = m
			break
		}
	}
	if row == nil {
		t.Fatalf("missing w_list: %s", got.Body.String())
	}
	if row["turnCount"] != float64(1) || row["lastUser"] != "Member" || row["lastPrompt"] != "do the list" {
		t.Fatalf("list row=%v", row)
	}
	prs, _ := row["prs"].([]any)
	if len(prs) != 1 {
		t.Fatalf("prs=%v", row["prs"])
	}
}

func TestUserAPIHistoryDetailIncludesTurnCount(t *testing.T) {
	f := newAuthFixture(t, nil)
	enableUserAPI(t, f.cfg)
	if err := f.srv.sessions.Set("w_hist", sessionstore.Entry{
		Project: "proj", OwnerID: "member-1", Goal: "history",
	}); err != nil {
		t.Fatal(err)
	}
	if err := f.srv.history.Append("w_hist", history.Turn{
		At: "2026-12-24T00:00:00Z", User: "Member", Prompt: "hi", Response: "ok", Status: "done", Project: "proj",
	}); err != nil {
		t.Fatal(err)
	}
	got := userAPIReq(t, f.srv, http.MethodGet, "/api/user/v1/history/w_hist", mintMemberLoginToken(t, f.srv), "", "")
	if got.Code != http.StatusOK {
		t.Fatalf("history get status=%d body=%s", got.Code, got.Body.String())
	}
	var out map[string]any
	if err := json.Unmarshal(got.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	if out["project"] != "proj" || out["sessionId"] != "w_hist" || out["turnCount"] != float64(1) {
		t.Fatalf("history=%v", out)
	}
}

func TestUserAPIProjectsListIncludesLauncherStats(t *testing.T) {
	f := newAuthFixture(t, nil)
	enableUserAPI(t, f.cfg)
	got := userAPIReq(t, f.srv, http.MethodGet, "/api/user/v1/projects", mintMemberLoginToken(t, f.srv), "", "")
	if got.Code != http.StatusOK {
		t.Fatalf("projects status=%d body=%s", got.Code, got.Body.String())
	}
	var out map[string]any
	if err := json.Unmarshal(got.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	rows, _ := out["projects"].([]any)
	if len(rows) == 0 {
		t.Fatal("no projects")
	}
	row, _ := rows[0].(map[string]any)
	for _, key := range []string{"name", "running", "queued", "openPRs", "checksFailing"} {
		if _, ok := row[key]; !ok {
			t.Fatalf("missing %s: %v", key, row)
		}
	}
}

func TestUserAPIProjectOverviewRecentIncludesTurnCount(t *testing.T) {
	f := newAuthFixture(t, nil)
	enableUserAPI(t, f.cfg)
	if err := f.srv.sessions.Set("w_recent", sessionstore.Entry{
		Project: "proj", OwnerID: "member-1", Goal: "recent",
	}); err != nil {
		t.Fatal(err)
	}
	if err := f.srv.history.Append("w_recent", history.Turn{
		At: "2026-12-24T00:00:00Z", User: "Member", Prompt: "recent prompt", Response: "ok", Status: "done", Project: "proj",
	}); err != nil {
		t.Fatal(err)
	}
	got := userAPIReq(t, f.srv, http.MethodGet, "/api/user/v1/projects/proj", mintMemberLoginToken(t, f.srv), "", "")
	if got.Code != http.StatusOK {
		t.Fatalf("project get status=%d body=%s", got.Code, got.Body.String())
	}
	var out map[string]any
	if err := json.Unmarshal(got.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	recent, _ := out["recent"].([]any)
	if len(recent) == 0 {
		t.Fatalf("recent empty: %s", got.Body.String())
	}
	row, _ := recent[0].(map[string]any)
	if row["turnCount"] != float64(1) || row["lastUser"] != "Member" {
		t.Fatalf("recent=%v", row)
	}
}

func TestUserAPITodayIncludesDecisionText(t *testing.T) {
	f := newAuthFixture(t, nil)
	enableUserAPI(t, f.cfg)
	if err := f.srv.sessions.Set("w_today", sessionstore.Entry{
		Project: "proj", OwnerID: "member-1", Goal: "decide", Mode: "case", CaseKey: "PROJ-1",
		UpdatedAt:     "2026-12-24T00:00:00Z",
		OpenQuestions: []sessionstore.OpenQuestion{{ID: "q1", Text: "Ship now?", Status: "open"}},
	}); err != nil {
		t.Fatal(err)
	}
	got := userAPIReq(t, f.srv, http.MethodGet, "/api/user/v1/today", mintMemberLoginToken(t, f.srv), "", "")
	if got.Code != http.StatusOK {
		t.Fatalf("today status=%d body=%s", got.Code, got.Body.String())
	}
	var out map[string]any
	if err := json.Unmarshal(got.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	waiting, _ := out["waiting"].([]any)
	if len(waiting) == 0 {
		t.Fatalf("waiting empty: %s", got.Body.String())
	}
	row, _ := waiting[0].(map[string]any)
	if row["decisionText"] != "Ship now?" || row["caseKey"] != "PROJ-1" {
		t.Fatalf("today row=%v", row)
	}
}

func TestUserAPIReviewsIncludeRequesterNameAndCreatedAt(t *testing.T) {
	f := newAuthFixture(t, nil)
	enableUserAPI(t, f.cfg)
	f.cfg.WebAuth.Features.PRReviews = true
	if f.srv.bot.Reviews() == nil {
		t.Fatal("review store missing")
	}
	if _, err := f.srv.bot.Reviews().RequestReview(reviewstore.Request{
		Owner: "acme", Repo: "app", Number: 9, Project: "proj",
		RequesterID: "admin-1", RequesterName: "Admin User", ReviewerID: "member-1",
	}); err != nil {
		t.Fatal(err)
	}
	got := userAPIReq(t, f.srv, http.MethodGet, "/api/user/v1/reviews", mintMemberLoginToken(t, f.srv), "", "")
	if got.Code != http.StatusOK {
		t.Fatalf("reviews status=%d body=%s", got.Code, got.Body.String())
	}
	var out map[string]any
	if err := json.Unmarshal(got.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	rows, _ := out["reviews"].([]any)
	if len(rows) == 0 {
		t.Fatalf("reviews empty: %s", got.Body.String())
	}
	row, _ := rows[0].(map[string]any)
	if row["requesterName"] != "Admin User" {
		t.Fatalf("review=%v", row)
	}
	if created, _ := row["createdAt"].(string); created == "" {
		t.Fatalf("createdAt missing: %v", row)
	}
}

func TestUserAPIIssueListJSONIncludesDatesAndLinkedPRs(t *testing.T) {
	created := time.Date(2026, 12, 24, 0, 0, 0, 0, time.UTC)
	out := userMCPIssueJSON(ghpr.IssueInfo{
		Number: 4, Author: "alice", CreatedAt: created, UpdatedAt: created,
		LinkedPRs: []ghpr.IssueLinkedPR{{Number: 9, Owner: "acme", Repo: "app"}},
	}, false)
	if out["createdAt"] != "2026-12-24T00:00:00Z" || out["updatedAt"] != "2026-12-24T00:00:00Z" {
		t.Fatalf("dates=%v", out)
	}
	linked, _ := out["linkedPRs"].([]map[string]any)
	if len(linked) != 1 || linked[0]["number"] != 9 {
		t.Fatalf("linkedPRs=%v", out["linkedPRs"])
	}
}

func TestUserAPIPRJSONIncludesTruncated(t *testing.T) {
	out := userMCPPRJSON(userMCPPRRef{Project: "proj", Owner: "acme", Repo: "app", Number: 9}, ghpr.PRDetail{
		Truncated: true, Body: "long",
	})
	if out["truncated"] != true {
		t.Fatalf("truncated=%v", out["truncated"])
	}
}

func TestUserAPICaseJSONIncludesIntakeSource(t *testing.T) {
	f := newAuthFixture(t, nil)
	enableUserAPI(t, f.cfg)
	if err := f.srv.sessions.Set("w_case", sessionstore.Entry{
		Project: "proj", OwnerID: "member-1", Goal: "Pay wall", Mode: "case",
		CaseKey: "PROJ-3", IntakeSource: "web",
	}); err != nil {
		t.Fatal(err)
	}
	got := userAPIReq(t, f.srv, http.MethodGet, "/api/user/v1/cases/w_case", mintMemberLoginToken(t, f.srv), "", "")
	if got.Code != http.StatusOK {
		t.Fatalf("case get status=%d body=%s", got.Code, got.Body.String())
	}
	var out map[string]any
	if err := json.Unmarshal(got.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	if out["intakeSource"] != "web" {
		t.Fatalf("intakeSource=%v", out["intakeSource"])
	}
}

func TestUserAPIAccountReturnsLoginTable(t *testing.T) {
	f := newAuthFixture(t, nil)
	enableUserAPI(t, f.cfg)
	st, err := identity.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := st.Link("github:999", "member-1", "alice"); err != nil {
		t.Fatal(err)
	}
	f.srv.identity = st
	got := userAPIReq(t, f.srv, http.MethodGet, "/api/user/v1/account", mintMemberLoginToken(t, f.srv), "", "")
	if got.Code != http.StatusOK {
		t.Fatalf("account status=%d body=%s", got.Code, got.Body.String())
	}
	var account map[string]any
	if err := json.Unmarshal(got.Body.Bytes(), &account); err != nil {
		t.Fatal(err)
	}
	logins, _ := account["logins"].([]any)
	if len(logins) < 2 {
		t.Fatalf("logins=%v", account["logins"])
	}
	var alias map[string]any
	for _, item := range logins {
		row, _ := item.(map[string]any)
		if row["actorId"] == "github:999" {
			alias = row
		}
	}
	if alias == nil || alias["provider"] != "github" || alias["subject"] != "999" || alias["name"] != "alice" {
		t.Fatalf("alias login=%v", alias)
	}
	if linked, _ := alias["linkedAt"].(string); linked == "" {
		t.Fatalf("linkedAt missing: %v", alias)
	}
	if _, ok := alias["handleUnverified"]; !ok {
		t.Fatalf("handleUnverified missing: %v", alias)
	}
}

func TestUserAPIShipListIncludesCreatedMergeTeamAndImported(t *testing.T) {
	f := newAuthFixture(t, nil)
	enableUserAPI(t, f.cfg)
	created := time.Date(2026, 12, 24, 1, 2, 3, 0, time.UTC)
	if err := f.srv.sessions.Set("w_ship", sessionstore.Entry{
		Project: "proj", OwnerID: "member-1", OwnerName: "Member", Goal: "ship",
		PRs: []sessionstore.TrackedPR{{
			Number: 9, State: "OPEN", URL: "https://github.com/acme/app/pull/9",
			CreatedAt: created,
		}},
	}); err != nil {
		t.Fatal(err)
	}
	got := userAPIReq(t, f.srv, http.MethodGet, "/api/user/v1/ship?state=all", mintMemberLoginToken(t, f.srv), "", "")
	if got.Code != http.StatusOK {
		t.Fatalf("ship status=%d body=%s", got.Code, got.Body.String())
	}
	var out map[string]any
	if err := json.Unmarshal(got.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	rows, _ := out["rows"].([]any)
	if len(rows) == 0 {
		t.Fatalf("ship empty: %s", got.Body.String())
	}
	row, _ := rows[0].(map[string]any)
	if row["createdAt"] != "2026-12-24T01:02:03Z" {
		t.Fatalf("ship row=%v", row)
	}
	if _, ok := row["mergeState"]; !ok {
		t.Fatalf("mergeState missing: %v", row)
	}
	if _, ok := row["teamRollup"]; !ok {
		t.Fatalf("teamRollup missing: %v", row)
	}
	if _, ok := row["imported"]; !ok {
		t.Fatalf("imported missing: %v", row)
	}
}

func TestUserAPIDeployRunJSONIncludesRedeployAndRefCheck(t *testing.T) {
	out := userMCPDeployRunJSON(deploy.Run{
		ID: "r1", RedeployOf: "r0", RefCheck: "waived_redeploy",
		Steps: []deploy.StepRecord{{Name: "build", ExitCode: 2}},
	})
	if out["redeployOf"] != "r0" || out["refCheck"] != "waived_redeploy" {
		t.Fatalf("deploy json=%v", out)
	}
	steps, _ := out["steps"].([]map[string]any)
	if len(steps) != 1 || steps[0]["exitCode"] != 2 {
		t.Fatalf("steps=%v", out["steps"])
	}
}

func TestUserAPIActionJobsJSONIncludesSteps(t *testing.T) {
	jobs := userMCPActionJobsJSON([]ghpr.RunJob{{
		ID: 7, Name: "test", URL: "https://github.com/acme/app/actions/runs/2/job/7",
		Steps: []ghpr.RunStep{{Name: "checkout", Status: "completed", Conclusion: "success", Number: 1}},
	}})
	if len(jobs) != 1 || jobs[0]["url"] == "" {
		t.Fatalf("jobs=%v", jobs)
	}
	steps, _ := jobs[0]["steps"].([]map[string]any)
	if len(steps) != 1 || steps[0]["name"] != "checkout" {
		t.Fatalf("steps=%v", jobs[0]["steps"])
	}
}

func TestUserAPICasesListShowsClosedWhenScopeAll(t *testing.T) {
	f := newAuthFixture(t, nil)
	enableUserAPI(t, f.cfg)
	if err := f.srv.sessions.Set("w_demo", sessionstore.Entry{
		Project: "proj", OwnerID: "member-1", Goal: "cookie", Mode: "case",
		CaseKey: "DEMO-1", Phase: sessionstore.PhaseClosed,
	}); err != nil {
		t.Fatal(err)
	}
	tok := mintMemberLoginToken(t, f.srv)
	open := userAPIReq(t, f.srv, http.MethodGet, "/api/user/v1/projects/proj/cases", tok, "", "")
	if open.Code != http.StatusOK {
		t.Fatalf("open scope status=%d body=%s", open.Code, open.Body.String())
	}
	if containsCaseKey(t, open.Body.Bytes(), "DEMO-1") {
		t.Fatalf("default open scope listed closed DEMO-1: %s", open.Body.String())
	}
	all := userAPIReq(t, f.srv, http.MethodGet, "/api/user/v1/projects/proj/cases?scope=all", tok, "", "")
	if all.Code != http.StatusOK || !containsCaseKey(t, all.Body.Bytes(), "DEMO-1") {
		t.Fatalf("scope=all status=%d body=%s", all.Code, all.Body.String())
	}
}

func containsCaseKey(t *testing.T, raw []byte, key string) bool {
	t.Helper()
	var out map[string]any
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatal(err)
	}
	rows, _ := out["cases"].([]any)
	for _, item := range rows {
		row, _ := item.(map[string]any)
		if row["caseKey"] == key {
			return true
		}
	}
	return false
}

func TestUserAPISearchExactCaseKeyRedirects(t *testing.T) {
	f := newAuthFixture(t, nil)
	enableUserAPI(t, f.cfg)
	if err := f.srv.sessions.Set("w_demo", sessionstore.Entry{
		Project: "proj", OwnerID: "member-1", Goal: "cookie", Mode: "case", CaseKey: "DEMO-1",
	}); err != nil {
		t.Fatal(err)
	}
	got := userAPIReq(t, f.srv, http.MethodGet, "/api/user/v1/search?q=DEMO-1", mintMemberLoginToken(t, f.srv), "", "")
	if got.Code != http.StatusOK {
		t.Fatalf("search status=%d body=%s", got.Code, got.Body.String())
	}
	var out map[string]any
	if err := json.Unmarshal(got.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	redirect, _ := out["redirect"].(map[string]any)
	if redirect["caseKey"] != "DEMO-1" || redirect["sessionId"] != "w_demo" {
		t.Fatalf("redirect=%v", out["redirect"])
	}
}

func TestUserAPIDeployGetFillsSubjectAndActorName(t *testing.T) {
	f := newAuthFixture(t, nil)
	enableUserAPI(t, f.cfg)
	root, ok := f.cfg.ProjectPath("proj")
	if !ok {
		t.Fatal("missing proj path")
	}
	sha := gitCommitSubject(t, root, "cookie fix")
	run := seedDeployRun(t, f.srv, deploy.Run{
		ID: deploy.NewRunID(), Project: "proj", SHA: sha, ActorID: "member-1", Status: deploy.StatusRunning,
	})
	got := userAPIReq(t, f.srv, http.MethodGet, "/api/user/v1/projects/proj/deploys/"+run.ID, mintMemberLoginToken(t, f.srv), "", "")
	if got.Code != http.StatusOK {
		t.Fatalf("deploy get status=%d body=%s", got.Code, got.Body.String())
	}
	var out map[string]any
	if err := json.Unmarshal(got.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	if out["subject"] != "cookie fix" || out["actorName"] != "Member" {
		t.Fatalf("deploy display=%v", out)
	}
}

func gitCommitSubject(t *testing.T, dir, subject string) string {
	t.Helper()
	run := func(args ...string) {
		t.Helper()
		cmd := exec.CommandContext(t.Context(), "git", append([]string{"-C", dir}, args...)...)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
	}
	run("init")
	run("config", "user.email", "t@example.com")
	run("config", "user.name", "t")
	run("commit", "--allow-empty", "-m", subject)
	out, err := exec.CommandContext(t.Context(), "git", "-C", dir, "rev-parse", "HEAD").Output()
	if err != nil {
		t.Fatal(err)
	}
	return strings.TrimSpace(string(out))
}
