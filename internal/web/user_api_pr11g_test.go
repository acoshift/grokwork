package web

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/acoshift/grokwork/internal/bot"
	"github.com/acoshift/grokwork/internal/config"
	"github.com/acoshift/grokwork/internal/deploy"
	"github.com/acoshift/grokwork/internal/history"
	"github.com/acoshift/grokwork/internal/identity"
	"github.com/acoshift/grokwork/internal/reviewstore"
	"github.com/acoshift/grokwork/internal/sessionstore"
)

func userAPIDecodeMap(t *testing.T, rec interface{ Bytes() []byte }) map[string]any {
	t.Helper()
	var out map[string]any
	if err := json.Unmarshal(rec.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	return out
}

func userAPIFindSession(t *testing.T, rows []any, id string) map[string]any {
	t.Helper()
	for _, item := range rows {
		row, _ := item.(map[string]any)
		if row["sessionId"] == id {
			return row
		}
	}
	t.Fatalf("missing session %s in %v", id, rows)
	return nil
}

func TestUserAPIProjectsListIncludesNowRunning(t *testing.T) {
	f := newAuthFixture(t, nil)
	enableUserAPI(t, f.cfg)
	if err := f.srv.sessions.Set("w_run", sessionstore.Entry{
		Project: "proj", OwnerID: "member-1", Goal: "live",
	}); err != nil {
		t.Fatal(err)
	}
	if err := bot.SeedActiveRunForTest(f.srv.bot, "w_run", "proj", "live", "working"); err != nil {
		t.Fatal(err)
	}
	got := userAPIReq(t, f.srv, http.MethodGet, "/api/user/v1/projects", mintMemberLoginToken(t, f.srv), "", "")
	if got.Code != http.StatusOK {
		t.Fatalf("projects status=%d body=%s", got.Code, got.Body.String())
	}
	out := userAPIDecodeMap(t, got.Body)
	runs, _ := out["runs"].([]any)
	if len(runs) == 0 {
		t.Fatalf("runs missing: %s", got.Body.String())
	}
	row, _ := runs[0].(map[string]any)
	if row["sessionId"] != "w_run" || row["project"] != "proj" {
		t.Fatalf("run=%v", row)
	}
	for _, key := range []string{"elapsed", "queueLen", "activity"} {
		if _, ok := row[key]; !ok {
			t.Fatalf("run missing %s: %v", key, row)
		}
	}
}

func TestUserAPIProjectOverviewIncludesPulseAndRunTable(t *testing.T) {
	f := newAuthFixture(t, nil)
	enableUserAPI(t, f.cfg)
	if err := f.srv.sessions.Set("w_case", sessionstore.Entry{
		Project: "proj", OwnerID: "member-1", Goal: "look", Mode: "case",
		CaseKey: "PROJ-1", Phase: sessionstore.PhaseInvestigate,
	}); err != nil {
		t.Fatal(err)
	}
	if err := f.srv.sessions.Set("w_run", sessionstore.Entry{
		Project: "proj", OwnerID: "member-1", Goal: "live", Label: "done",
		Resolution: "fixed", SessionKind: "imported_pr",
	}); err != nil {
		t.Fatal(err)
	}
	if err := bot.SeedActiveRunForTest(f.srv.bot, "w_run", "proj", "live", "working"); err != nil {
		t.Fatal(err)
	}
	got := userAPIReq(t, f.srv, http.MethodGet, "/api/user/v1/projects/proj", mintMemberLoginToken(t, f.srv), "", "")
	if got.Code != http.StatusOK {
		t.Fatalf("project get status=%d body=%s", got.Code, got.Body.String())
	}
	out := userAPIDecodeMap(t, got.Body)
	for _, key := range []string{"investigate", "engineering", "draft", "closed", "answered", "fixing", "shipping", "runs"} {
		if _, ok := out[key]; !ok {
			t.Fatalf("overview missing %s: %s", key, got.Body.String())
		}
	}
	runs, _ := out["runs"].([]any)
	if len(runs) == 0 {
		t.Fatalf("overview runs empty: %s", got.Body.String())
	}
	recent, _ := out["recent"].([]any)
	row := userAPIFindSession(t, recent, "w_run")
	if row["resolution"] != "fixed" || row["sessionKind"] != "imported_pr" {
		t.Fatalf("recent state=%v", row)
	}
}

func TestUserAPISessionGetIncludesLastVerifyExitAndLogTail(t *testing.T) {
	f := newAuthFixture(t, nil)
	enableUserAPI(t, f.cfg)
	if err := f.srv.sessions.Set("w_verify", sessionstore.Entry{
		Project: "proj", OwnerID: "member-1", Goal: "verify",
		LastVerify: &sessionstore.LastVerify{Name: "unit", OK: false, ExitCode: 2, Summary: "fail", LogTail: "boom"},
	}); err != nil {
		t.Fatal(err)
	}
	got := userAPIReq(t, f.srv, http.MethodGet, "/api/user/v1/sessions/w_verify", mintMemberLoginToken(t, f.srv), "", "")
	if got.Code != http.StatusOK {
		t.Fatalf("session get status=%d body=%s", got.Code, got.Body.String())
	}
	out := userAPIDecodeMap(t, got.Body)
	verify, _ := out["lastVerify"].(map[string]any)
	if verify["exitCode"] != float64(2) || verify["logTail"] != "boom" {
		t.Fatalf("lastVerify=%v", out["lastVerify"])
	}
}

func TestUserAPISessionsListIncludesPhaseResolutionAndKind(t *testing.T) {
	f := newAuthFixture(t, nil)
	enableUserAPI(t, f.cfg)
	if err := f.srv.sessions.Set("w_closed", sessionstore.Entry{
		Project: "proj", OwnerID: "member-1", Goal: "closed case", Mode: "case",
		CaseKey: "PROJ-2", Phase: sessionstore.PhaseClosed, Resolution: "fixed",
		SessionKind: "imported_pr", Label: "done",
	}); err != nil {
		t.Fatal(err)
	}
	got := userAPIReq(t, f.srv, http.MethodGet, "/api/user/v1/sessions?state=all", mintMemberLoginToken(t, f.srv), "", "")
	if got.Code != http.StatusOK {
		t.Fatalf("sessions status=%d body=%s", got.Code, got.Body.String())
	}
	out := userAPIDecodeMap(t, got.Body)
	rows, _ := out["sessions"].([]any)
	row := userAPIFindSession(t, rows, "w_closed")
	if row["phase"] != "closed" || row["resolution"] != "fixed" || row["sessionKind"] != "imported_pr" {
		t.Fatalf("session row=%v", row)
	}
}

func TestUserAPIHistoryTurnsIncludeElapsedExitAndSessionID(t *testing.T) {
	f := newAuthFixture(t, nil)
	enableUserAPI(t, f.cfg)
	if err := f.srv.sessions.Set("w_hist", sessionstore.Entry{
		Project: "proj", OwnerID: "member-1", Goal: "history",
	}); err != nil {
		t.Fatal(err)
	}
	if err := f.srv.history.Append("w_hist", history.Turn{
		At: "2026-12-24T00:00:00Z", User: "Member", Prompt: "hi", Response: "ok",
		Status: "error", Elapsed: "1m 2s", ExitCode: 7, SessionID: "cli-1", Project: "proj",
	}); err != nil {
		t.Fatal(err)
	}
	got := userAPIReq(t, f.srv, http.MethodGet, "/api/user/v1/history/w_hist", mintMemberLoginToken(t, f.srv), "", "")
	if got.Code != http.StatusOK {
		t.Fatalf("history status=%d body=%s", got.Code, got.Body.String())
	}
	out := userAPIDecodeMap(t, got.Body)
	turns, _ := out["turns"].([]any)
	if len(turns) == 0 {
		t.Fatalf("turns empty: %s", got.Body.String())
	}
	turn, _ := turns[0].(map[string]any)
	if turn["elapsed"] != "1m 2s" || turn["exitCode"] != float64(7) || turn["sessionId"] != "cli-1" {
		t.Fatalf("turn=%v", turn)
	}
	if turn["status"] != "error" || turn["at"] != "2026-12-24T00:00:00Z" {
		t.Fatalf("turn meta=%v", turn)
	}
}

func TestUserAPITodayIncludesWaitingProjectPRAndShownMatched(t *testing.T) {
	f := newAuthFixture(t, nil)
	enableUserAPI(t, f.cfg)
	if err := f.srv.sessions.Set("w_today", sessionstore.Entry{
		Project: "proj", OwnerID: "member-1", Goal: "decide", Mode: "case", CaseKey: "PROJ-1",
		UpdatedAt:     time.Now().UTC().Format(time.RFC3339),
		OpenQuestions: []sessionstore.OpenQuestion{{ID: "q1", Text: "Ship now?", Status: "open"}},
		PRs:           []sessionstore.TrackedPR{{Number: 9, URL: "https://github.com/acme/app/pull/9", State: "OPEN"}},
		Phase:         sessionstore.PhaseAnswered, Resolution: "answered",
	}); err != nil {
		t.Fatal(err)
	}
	got := userAPIReq(t, f.srv, http.MethodGet, "/api/user/v1/today", mintMemberLoginToken(t, f.srv), "", "")
	if got.Code != http.StatusOK {
		t.Fatalf("today status=%d body=%s", got.Code, got.Body.String())
	}
	out := userAPIDecodeMap(t, got.Body)
	for _, key := range []string{"waitingMatched", "sessionMatched", "sessionShown"} {
		if _, ok := out[key]; !ok {
			t.Fatalf("today missing %s: %s", key, got.Body.String())
		}
	}
	waiting, _ := out["waiting"].([]any)
	if len(waiting) == 0 {
		t.Fatalf("waiting empty: %s", got.Body.String())
	}
	row, _ := waiting[0].(map[string]any)
	if row["project"] != "proj" {
		t.Fatalf("waiting project=%v", row)
	}
	sessions, _ := out["sessions"].([]any)
	if len(sessions) == 0 {
		t.Fatalf("today sessions empty: %s", got.Body.String())
	}
	sess := userAPIFindSession(t, sessions, "w_today")
	if sess["phase"] != "answered" || sess["resolution"] != "answered" {
		t.Fatalf("today session=%v", sess)
	}
}

func TestUserAPISearchIncludesKindCapAndCommitScan(t *testing.T) {
	f := newAuthFixture(t, nil)
	enableUserAPI(t, f.cfg)
	got := userAPIReq(t, f.srv, http.MethodGet, "/api/user/v1/search?q=login", mintMemberLoginToken(t, f.srv), "", "")
	if got.Code != http.StatusOK {
		t.Fatalf("search status=%d body=%s", got.Code, got.Body.String())
	}
	out := userAPIDecodeMap(t, got.Body)
	if _, ok := out["kindCap"]; !ok {
		t.Fatalf("kindCap missing: %s", got.Body.String())
	}
	if _, ok := out["commitScan"]; !ok {
		t.Fatalf("commitScan missing: %s", got.Body.String())
	}
}

func TestUserAPIReviewsIncludeHeadStateProjectAndPending(t *testing.T) {
	f := newAuthFixture(t, nil)
	enableUserAPI(t, f.cfg)
	f.cfg.WebAuth.Features.PRReviews = true
	if f.srv.bot.Reviews() == nil {
		t.Fatal("review store missing")
	}
	if _, err := f.srv.bot.Reviews().RequestReview(reviewstore.Request{
		Owner: "acme", Repo: "app", Number: 9, Project: "proj",
		RequesterID: "admin-1", RequesterName: "Admin User", ReviewerID: "member-1",
		HeadSHA: "abcdef0123456789",
	}); err != nil {
		t.Fatal(err)
	}
	got := userAPIReq(t, f.srv, http.MethodGet, "/api/user/v1/reviews?project=proj", mintMemberLoginToken(t, f.srv), "", "")
	if got.Code != http.StatusOK {
		t.Fatalf("reviews status=%d body=%s", got.Code, got.Body.String())
	}
	out := userAPIDecodeMap(t, got.Body)
	if out["project"] != "proj" {
		t.Fatalf("project=%v", out["project"])
	}
	if _, ok := out["pending"]; !ok {
		t.Fatalf("pending missing: %s", got.Body.String())
	}
	rows, _ := out["reviews"].([]any)
	if len(rows) == 0 {
		t.Fatalf("reviews empty: %s", got.Body.String())
	}
	row, _ := rows[0].(map[string]any)
	if row["headSha"] != "abcdef0123456789" {
		t.Fatalf("headSha=%v", row["headSha"])
	}
	if _, ok := row["state"]; !ok {
		t.Fatalf("state missing: %v", row)
	}
}

func TestUserAPICasesListIncludesUpdateDossierResolutionAndCounts(t *testing.T) {
	f := newAuthFixture(t, nil)
	enableUserAPI(t, f.cfg)
	if err := f.srv.sessions.Set("w_case", sessionstore.Entry{
		Project: "proj", OwnerID: "member-1", Goal: "cookie", Mode: "case",
		CaseKey: "PROJ-3", Phase: sessionstore.PhaseAnswered,
		CustomerUpdate: "We shipped the cookie fix.",
		Dossier:        &sessionstore.Dossier{Summary: "pay wall"},
		Resolution:     "fixed",
	}); err != nil {
		t.Fatal(err)
	}
	got := userAPIReq(t, f.srv, http.MethodGet, "/api/user/v1/projects/proj/cases?scope=all", mintMemberLoginToken(t, f.srv), "", "")
	if got.Code != http.StatusOK {
		t.Fatalf("cases status=%d body=%s", got.Code, got.Body.String())
	}
	out := userAPIDecodeMap(t, got.Body)
	for _, key := range []string{"intake", "investigate", "answered", "fixing", "shipping", "closed"} {
		if _, ok := out[key]; !ok {
			t.Fatalf("cases missing %s: %s", key, got.Body.String())
		}
	}
	rows, _ := out["cases"].([]any)
	if len(rows) == 0 {
		t.Fatalf("cases empty: %s", got.Body.String())
	}
	row, _ := rows[0].(map[string]any)
	if row["customerUpdate"] != "We shipped the cookie fix." || row["dossierSummary"] != "pay wall" || row["resolution"] != "fixed" {
		t.Fatalf("case row=%v", row)
	}
	if _, ok := row["running"]; !ok {
		t.Fatalf("running missing: %v", row)
	}
	if _, ok := row["queue"]; !ok {
		t.Fatalf("queue missing: %v", row)
	}
}

func TestUserAPIShipListIncludesStatsSessionCountAndRunning(t *testing.T) {
	f := newAuthFixture(t, nil)
	enableUserAPI(t, f.cfg)
	if err := f.srv.sessions.Set("w_ship", sessionstore.Entry{
		Project: "proj", OwnerID: "member-1", Goal: "ship",
		PRs: []sessionstore.TrackedPR{{Number: 9, State: "OPEN", URL: "https://github.com/acme/app/pull/9"}},
	}); err != nil {
		t.Fatal(err)
	}
	got := userAPIReq(t, f.srv, http.MethodGet, "/api/user/v1/ship?state=all", mintMemberLoginToken(t, f.srv), "", "")
	if got.Code != http.StatusOK {
		t.Fatalf("ship status=%d body=%s", got.Code, got.Body.String())
	}
	out := userAPIDecodeMap(t, got.Body)
	for _, key := range []string{"open", "draft", "checksFailing", "changesRequested", "approved", "merged", "closed", "total"} {
		if _, ok := out[key]; !ok {
			t.Fatalf("ship missing %s: %s", key, got.Body.String())
		}
	}
	rows, _ := out["rows"].([]any)
	if len(rows) == 0 {
		t.Fatalf("ship empty: %s", got.Body.String())
	}
	row, _ := rows[0].(map[string]any)
	if _, ok := row["sessionCount"]; !ok {
		t.Fatalf("sessionCount missing: %v", row)
	}
	if _, ok := row["running"]; !ok {
		t.Fatalf("running missing: %v", row)
	}
}

func TestUserMCPTeamReviewJSONIncludesWhenCommitNoteAndGH(t *testing.T) {
	at := time.Date(2026, 12, 24, 1, 2, 3, 0, time.UTC)
	out := userMCPTeamReviewJSON(reviewstore.Review{
		ID: "r1", Verdict: reviewstore.VerdictApproved, Body: "ship it",
		ReviewerName: "Ada", HeadSHA: "abcdef0", At: at,
		GHCommentURL: "https://github.com/acme/app/pull/9#issuecomment-1",
	})
	atJSON, _ := out["at"].(time.Time)
	if atJSON.IsZero() || out["headSha"] != "abcdef0" || out["body"] != "ship it" {
		t.Fatalf("review=%v", out)
	}
	if out["ghCommentUrl"] != "https://github.com/acme/app/pull/9#issuecomment-1" {
		t.Fatalf("ghCommentUrl=%v", out["ghCommentUrl"])
	}
}

func TestUserAPIAccountLoginIncludesActorAndCanonical(t *testing.T) {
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
	out := userAPIDecodeMap(t, got.Body)
	logins, _ := out["logins"].([]any)
	var sawCanonical, sawAlias bool
	for _, item := range logins {
		row, _ := item.(map[string]any)
		if row["actorId"] == "member-1" && row["canonical"] == true {
			sawCanonical = true
		}
		if row["actorId"] == "github:999" && row["canonical"] == false {
			sawAlias = true
		}
	}
	if !sawCanonical || !sawAlias {
		t.Fatalf("logins=%v", out["logins"])
	}
}

func TestUserAPIDeployListIncludesWhenServiceCommitByAndSuperseded(t *testing.T) {
	f := newAuthFixture(t, func(cfg *config.Config) {
		cfg.WebAuth.Features.Deploy = true
	})
	enableUserAPI(t, f.cfg)
	run := seedDeployRun(t, f.srv, deploy.Run{
		ID: deploy.NewRunID(), Project: "proj", Service: "web", Env: "dev",
		SHA: "abcdef0123456789", ActorID: "member-1", ActorName: "Member",
		Status: deploy.StatusSucceeded, QueuedAt: "2026-12-24T01:02:03Z",
		SupersededBy: "d_later",
	})
	got := userAPIReq(t, f.srv, http.MethodGet, "/api/user/v1/projects/proj/deploys", mintMemberLoginToken(t, f.srv), "", "")
	if got.Code != http.StatusOK {
		t.Fatalf("deploy list status=%d body=%s", got.Code, got.Body.String())
	}
	out := userAPIDecodeMap(t, got.Body)
	runs, _ := out["runs"].([]any)
	var row map[string]any
	for _, item := range runs {
		m, _ := item.(map[string]any)
		if m["id"] == run.ID {
			row = m
			break
		}
	}
	if row == nil {
		t.Fatalf("missing run: %s", got.Body.String())
	}
	if row["queuedAt"] != "2026-12-24T01:02:03Z" || row["service"] != "web" || row["supersededBy"] != "d_later" {
		t.Fatalf("deploy row=%v", row)
	}
	if row["actorName"] != "Member" {
		t.Fatalf("actor=%v", row)
	}
	if sha, _ := row["sha"].(string); sha == "" {
		t.Fatalf("sha missing: %v", row)
	}
}

func TestUserAPIActionsListIncludesSHAAndGitHub(t *testing.T) {
	f := newAuthFixture(t, nil)
	enableUserAPI(t, f.cfg)
	if err := f.cfg.SetProjectGitHubRepos("proj", []config.GitHubRepoRef{{Owner: "acme", Repo: "app"}}); err != nil {
		t.Fatal(err)
	}
	initUserAPIGitRepo(t, f.cfg.Projects["proj"].Path)
	f.srv.ghRunner = func(_ context.Context, _, name string, args ...string) ([]byte, error) {
		joined := strings.Join(args, " ")
		switch {
		case name == "gh" && strings.HasPrefix(joined, "workflow list"):
			return []byte(`[{"id":12,"name":"CI","path":".github/workflows/ci.yml","state":"active"}]`), nil
		case name == "gh" && strings.HasPrefix(joined, "run list"):
			return []byte(`[{"databaseId":99,"number":3,"attempt":1,"displayTitle":"CI","workflowName":"CI","workflowDatabaseId":12,"headBranch":"main","headSha":"abcdef0123456789","event":"push","status":"completed","conclusion":"success","url":"https://github.com/acme/app/actions/runs/99","createdAt":"2026-08-01T12:00:00Z","updatedAt":"2026-08-01T12:05:00Z"}]`), nil
		default:
			return []byte("[]"), nil
		}
	}
	got := userAPIReq(t, f.srv, http.MethodGet, "/api/user/v1/projects/proj/actions?owner=acme&repo=app", mintMemberLoginToken(t, f.srv), "", "")
	if got.Code != http.StatusOK {
		t.Fatalf("actions status=%d body=%s", got.Code, got.Body.String())
	}
	out := userAPIDecodeMap(t, got.Body)
	runs, _ := out["runs"].([]any)
	if len(runs) == 0 {
		t.Fatalf("actions empty: %s", got.Body.String())
	}
	row, _ := runs[0].(map[string]any)
	if row["headSha"] != "abcdef0123456789" || row["url"] != "https://github.com/acme/app/actions/runs/99" {
		t.Fatalf("action run=%v", row)
	}
}

func TestUserAPIWorktreesListIncludesLastActiveAndSession(t *testing.T) {
	f := newAuthFixture(t, nil)
	enableUserAPI(t, f.cfg)
	got := userAPIReq(t, f.srv, http.MethodGet, "/api/user/v1/worktrees", mintMemberLoginToken(t, f.srv), "", "")
	if got.Code != http.StatusOK {
		t.Fatalf("worktrees status=%d body=%s", got.Code, got.Body.String())
	}
	out := userAPIDecodeMap(t, got.Body)
	if _, ok := out["worktrees"]; !ok {
		t.Fatalf("worktrees missing: %s", got.Body.String())
	}
}

func TestUserAPISpendIncludesTokenClassesAndPriced(t *testing.T) {
	f := newAuthFixture(t, nil)
	enableUserAPI(t, f.cfg)
	if err := f.srv.sessions.Set("w_spend", sessionstore.Entry{
		Project: "proj", OwnerID: "member-1", Goal: "spend",
	}); err != nil {
		t.Fatal(err)
	}
	if err := f.srv.history.Append("w_spend", history.Turn{
		At: "2026-12-24T00:00:00Z", User: "Member", UserID: "member-1",
		Prompt: "spend", Response: "ok", Status: "done", Project: "proj",
		Model: "grok-4.6",
		Usage: &history.Usage{InputTokens: 10, CacheReadTokens: 3, CacheCreationTokens: 2, OutputTokens: 4, TotalTokens: 19},
	}); err != nil {
		t.Fatal(err)
	}
	got := userAPIReq(t, f.srv, http.MethodGet, "/api/user/v1/spend", mintMemberLoginToken(t, f.srv), "", "")
	if got.Code != http.StatusOK {
		t.Fatalf("spend status=%d body=%s", got.Code, got.Body.String())
	}
	out := userAPIDecodeMap(t, got.Body)
	total, _ := out["total"].(map[string]any)
	if total["input"] != float64(10) || total["cacheRead"] != float64(3) || total["cacheCreation"] != float64(2) || total["output"] != float64(4) {
		t.Fatalf("spend total=%v", total)
	}
	if _, ok := total["priced"]; !ok {
		t.Fatalf("priced missing: %v", total)
	}
}

func TestUserAPICodeListAndFileIncludeSizeBlobAndClipped(t *testing.T) {
	f := newAuthFixture(t, nil)
	enableUserAPI(t, f.cfg)
	initUserAPIGitRepo(t, f.cfg.Projects["proj"].Path)
	member := mintMemberLoginToken(t, f.srv)
	list := userAPIReq(t, f.srv, http.MethodGet, "/api/user/v1/projects/proj/code", member, "", "")
	if list.Code != http.StatusOK {
		t.Fatalf("code list status=%d body=%s", list.Code, list.Body.String())
	}
	out := userAPIDecodeMap(t, list.Body)
	if _, ok := out["total"]; !ok {
		t.Fatalf("code total missing: %s", list.Body.String())
	}
	if _, ok := out["clipped"]; !ok {
		t.Fatalf("code clipped missing: %s", list.Body.String())
	}
	entries, _ := out["entries"].([]any)
	if len(entries) == 0 {
		t.Fatalf("code entries empty: %s", list.Body.String())
	}
	file := userAPIReq(t, f.srv, http.MethodGet, "/api/user/v1/projects/proj/code/file?path=README", member, "", "")
	if file.Code != http.StatusOK {
		t.Fatalf("code file status=%d body=%s", file.Code, file.Body.String())
	}
	got := userAPIDecodeMap(t, file.Body)
	if _, ok := got["size"]; !ok {
		t.Fatalf("size missing: %v", got)
	}
	if blob, _ := got["blob"].(string); blob == "" {
		t.Fatalf("blob missing: %v", got)
	}
	if commit, _ := got["commit"].(string); commit == "" {
		t.Fatalf("commit missing: %v", got)
	}
}

func TestUserAPIFilesListIncludesSizeUpdatedAndClipped(t *testing.T) {
	f := newAuthFixture(t, func(cfg *config.Config) {
		cfg.WebAuth.Features.Storage = true
	})
	enableUserAPI(t, f.cfg)
	if err := f.cfg.SetProjectStorageGCS("proj", "test-bucket", "pre", "/etc/keys/svc.json"); err != nil {
		t.Fatal(err)
	}
	f.srv.gcsRunner = func(_ context.Context, _ string, _ []string, _ string, args ...string) ([]byte, error) {
		joined := strings.Join(args, " ")
		if strings.HasPrefix(joined, "storage ls --json") {
			return []byte(`[
				{"url":"gs://test-bucket/pre/report.pdf","type":"cloud_object","metadata":{"name":"pre/report.pdf","size":"2048","updated":"2026-08-01T10:00:00Z","contentType":"application/pdf"}}
			]`), nil
		}
		return []byte("[]"), nil
	}
	got := userAPIReq(t, f.srv, http.MethodGet, "/api/user/v1/projects/proj/files", mintMemberLoginToken(t, f.srv), "", "")
	if got.Code != http.StatusOK {
		t.Fatalf("files status=%d body=%s", got.Code, got.Body.String())
	}
	out := userAPIDecodeMap(t, got.Body)
	if _, ok := out["total"]; !ok {
		t.Fatalf("total missing: %s", got.Body.String())
	}
	if _, ok := out["clipped"]; !ok {
		t.Fatalf("clipped missing: %s", got.Body.String())
	}
	files, _ := out["files"].([]any)
	if len(files) == 0 {
		t.Fatalf("files empty: %s", got.Body.String())
	}
	row, _ := files[0].(map[string]any)
	if row["size"] != float64(2048) {
		t.Fatalf("size=%v", row["size"])
	}
	if updated, _ := row["updated"].(string); updated == "" {
		t.Fatalf("updated missing: %v", row)
	}
}

func TestUserAPISessionsActiveMatchesWebRecency(t *testing.T) {
	f := newAuthFixture(t, nil)
	enableUserAPI(t, f.cfg)
	stale := time.Now().UTC().Add(-48 * time.Hour).Format(time.RFC3339)
	fresh := time.Now().UTC().Add(-2 * time.Hour).Format(time.RFC3339)
	if err := f.srv.sessions.Set("w_open", sessionstore.Entry{
		Project: "proj", OwnerID: "member-1", Goal: "still open", Label: "open", UpdatedAt: stale,
	}); err != nil {
		t.Fatal(err)
	}
	if err := f.srv.sessions.Set("w_done_stale", sessionstore.Entry{
		Project: "proj", OwnerID: "member-1", Goal: "old done", Label: "done", UpdatedAt: stale,
	}); err != nil {
		t.Fatal(err)
	}
	if err := f.srv.sessions.Set("w_done_fresh", sessionstore.Entry{
		Project: "proj", OwnerID: "member-1", Goal: "just done", Label: "done", UpdatedAt: fresh,
	}); err != nil {
		t.Fatal(err)
	}
	member := mintMemberLoginToken(t, f.srv)
	active := userAPIReq(t, f.srv, http.MethodGet, "/api/user/v1/sessions?project=proj&state=active", member, "", "")
	if active.Code != http.StatusOK {
		t.Fatalf("active status=%d body=%s", active.Code, active.Body.String())
	}
	body := active.Body.String()
	if !strings.Contains(body, "w_open") {
		t.Fatalf("active hid open: %s", body)
	}
	if strings.Contains(body, "w_done_stale") {
		t.Fatalf("active listed stale done: %s", body)
	}
	if !strings.Contains(body, "w_done_fresh") {
		t.Fatalf("active hid recent done: %s", body)
	}
	all := userAPIReq(t, f.srv, http.MethodGet, "/api/user/v1/sessions?project=proj&state=all", member, "", "")
	if !strings.Contains(all.Body.String(), "w_done_stale") {
		t.Fatalf("all hid stale done: %s", all.Body.String())
	}
}
