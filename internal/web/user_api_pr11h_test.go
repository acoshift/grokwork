package web

import (
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/acoshift/grokwork/internal/bot"
	"github.com/acoshift/grokwork/internal/config"
	"github.com/acoshift/grokwork/internal/history"
	"github.com/acoshift/grokwork/internal/sessionstore"
	"github.com/acoshift/grokwork/internal/timeline"
)

func TestUserAPIProjectsListIncludesSessionsActivityAndInactive(t *testing.T) {
	f := newAuthFixture(t, nil)
	enableUserAPI(t, f.cfg)
	if err := f.srv.sessions.Set("w_home", sessionstore.Entry{
		Project: "proj", OwnerID: "member-1", Goal: "home",
		UpdatedAt: time.Now().UTC().Format(time.RFC3339),
	}); err != nil {
		t.Fatal(err)
	}
	member := mintMemberLoginToken(t, f.srv)
	got := userAPIReq(t, f.srv, http.MethodGet, "/api/user/v1/projects", member, "", "")
	if got.Code != http.StatusOK {
		t.Fatalf("projects status=%d body=%s", got.Code, got.Body.String())
	}
	out := userAPIDecodeMap(t, got.Body)
	rows, _ := out["projects"].([]any)
	if len(rows) == 0 {
		t.Fatalf("projects empty: %s", got.Body.String())
	}
	row, _ := rows[0].(map[string]any)
	if row["sessions"] != float64(1) {
		t.Fatalf("sessions=%v", row["sessions"])
	}
	if activity, _ := row["lastActivity"].(string); activity == "" {
		t.Fatalf("lastActivity missing: %v", row)
	}
	if row["inactive"] != false {
		t.Fatalf("inactive=%v", row["inactive"])
	}
	if err := f.cfg.SetProjectDisabled("proj", true); err != nil {
		t.Fatal(err)
	}
	disabled := userAPIReq(t, f.srv, http.MethodGet, "/api/user/v1/projects", member, "", "")
	if disabled.Code != http.StatusOK {
		t.Fatalf("disabled status=%d body=%s", disabled.Code, disabled.Body.String())
	}
	off := userAPIDecodeMap(t, disabled.Body)
	offRows, _ := off["projects"].([]any)
	offRow, _ := offRows[0].(map[string]any)
	if offRow["inactive"] != true {
		t.Fatalf("disabled inactive=%v", offRow["inactive"])
	}
}

func TestUserAPICasesListIncludesSLAHeldDetailAndPRChip(t *testing.T) {
	f := newAuthFixture(t, nil)
	enableUserAPI(t, f.cfg)
	if err := f.cfg.SetProjectSLA("proj", map[string]config.SLATarget{
		"critical": {FirstResponseMinutes: new(60), ResolutionMinutes: new(240)},
	}); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	if err := f.srv.sessions.Set("w_case", sessionstore.Entry{
		Project: "proj", OwnerID: "member-1", Goal: "held", Mode: "case",
		CaseKey: "PROJ-8", Phase: sessionstore.PhaseAnswered, Severity: "critical",
		OpenedAt:        now.Add(-2 * time.Hour).Format(time.RFC3339),
		FirstResponseAt: now.Add(-90 * time.Minute).Format(time.RFC3339),
		AnsweredAt:      now.Add(-30 * time.Minute).Format(time.RFC3339),
		PRs: []sessionstore.TrackedPR{{
			Number: 9, State: "OPEN", URL: "https://github.com/acme/app/pull/9",
			Checks: "✓ 1 · ✗ 2", Owner: "acme", Repo: "app",
		}},
	}); err != nil {
		t.Fatal(err)
	}
	got := userAPIReq(t, f.srv, http.MethodGet, "/api/user/v1/projects/proj/cases?scope=all", mintMemberLoginToken(t, f.srv), "", "")
	if got.Code != http.StatusOK {
		t.Fatalf("cases status=%d body=%s", got.Code, got.Body.String())
	}
	out := userAPIDecodeMap(t, got.Body)
	rows, _ := out["cases"].([]any)
	if len(rows) == 0 {
		t.Fatalf("cases empty: %s", got.Body.String())
	}
	row, _ := rows[0].(map[string]any)
	if row["project"] != "proj" {
		t.Fatalf("project=%v", row["project"])
	}
	if row["slaHeld"] != true {
		t.Fatalf("slaHeld=%v row=%v", row["slaHeld"], row)
	}
	if detail, _ := row["slaDetail"].(string); detail == "" {
		t.Fatalf("slaDetail missing: %v", row)
	}
	if row["prNumber"] != float64(9) || row["prState"] == "" || row["prChecksFailing"] != true {
		t.Fatalf("pr chip=%v", row)
	}
}

func TestUserAPIShipListIncludesChecksLabelQueueReviewAndCase(t *testing.T) {
	f := newAuthFixture(t, nil)
	enableUserAPI(t, f.cfg)
	if err := f.srv.sessions.Set("w_ship", sessionstore.Entry{
		Project: "proj", OwnerID: "member-1", Goal: "ship", Mode: "case",
		CaseKey: "PROJ-9", Phase: sessionstore.PhaseShipping, CustomerTitle: "Pay wall",
		Label: "needs_review",
		PRs: []sessionstore.TrackedPR{{
			Number: 9, State: "OPEN", URL: "https://github.com/acme/app/pull/9",
			Checks: "✓ 2 · ✗ 1", Title: "Fix pay",
		}},
	}); err != nil {
		t.Fatal(err)
	}
	got := userAPIReq(t, f.srv, http.MethodGet, "/api/user/v1/ship?state=all", mintMemberLoginToken(t, f.srv), "", "")
	if got.Code != http.StatusOK {
		t.Fatalf("ship status=%d body=%s", got.Code, got.Body.String())
	}
	out := userAPIDecodeMap(t, got.Body)
	rows, _ := out["rows"].([]any)
	if len(rows) == 0 {
		t.Fatalf("ship empty: %s", got.Body.String())
	}
	row, _ := rows[0].(map[string]any)
	for _, key := range []string{"checks", "label", "queue", "teamReviewSummary", "caseTitle", "casePhase"} {
		if _, ok := row[key]; !ok {
			t.Fatalf("ship missing %s: %v", key, row)
		}
	}
	if row["checks"] != "✓ 2 · ✗ 1" || row["caseTitle"] != "Pay wall" || row["casePhase"] != sessionstore.PhaseShipping {
		t.Fatalf("ship row=%v", row)
	}
}

func TestUserAPISessionsListIncludesTotalAndPRFailing(t *testing.T) {
	f := newAuthFixture(t, nil)
	enableUserAPI(t, f.cfg)
	if err := f.srv.sessions.Set("w_pr", sessionstore.Entry{
		Project: "proj", OwnerID: "member-1", Goal: "pr",
		PRs: []sessionstore.TrackedPR{{
			Number: 4, State: "OPEN", URL: "https://github.com/acme/app/pull/4",
			Checks: "failing", Owner: "acme", Repo: "app",
		}},
	}); err != nil {
		t.Fatal(err)
	}
	got := userAPIReq(t, f.srv, http.MethodGet, "/api/user/v1/sessions?state=all", mintMemberLoginToken(t, f.srv), "", "")
	if got.Code != http.StatusOK {
		t.Fatalf("sessions status=%d body=%s", got.Code, got.Body.String())
	}
	out := userAPIDecodeMap(t, got.Body)
	if _, ok := out["total"]; !ok {
		t.Fatalf("total missing: %s", got.Body.String())
	}
	rows, _ := out["sessions"].([]any)
	row := userAPIFindSession(t, rows, "w_pr")
	prs, _ := row["prs"].([]any)
	if len(prs) == 0 {
		t.Fatalf("prs empty: %v", row)
	}
	pr, _ := prs[0].(map[string]any)
	if pr["failing"] != true {
		t.Fatalf("failing=%v pr=%v", pr["failing"], pr)
	}
}

func TestUserAPITodayIncludesWaitingShown(t *testing.T) {
	f := newAuthFixture(t, nil)
	enableUserAPI(t, f.cfg)
	if err := f.srv.sessions.Set("w_today", sessionstore.Entry{
		Project: "proj", OwnerID: "member-1", Goal: "decide", Mode: "case", CaseKey: "PROJ-1",
		UpdatedAt:     time.Now().UTC().Format(time.RFC3339),
		OpenQuestions: []sessionstore.OpenQuestion{{ID: "q1", Text: "Ship now?", Status: "open"}},
		Phase:         sessionstore.PhaseAnswered, Resolution: "answered",
	}); err != nil {
		t.Fatal(err)
	}
	got := userAPIReq(t, f.srv, http.MethodGet, "/api/user/v1/today", mintMemberLoginToken(t, f.srv), "", "")
	if got.Code != http.StatusOK {
		t.Fatalf("today status=%d body=%s", got.Code, got.Body.String())
	}
	out := userAPIDecodeMap(t, got.Body)
	if _, ok := out["waitingShown"]; !ok {
		t.Fatalf("waitingShown missing: %s", got.Body.String())
	}
	if _, ok := out["waitingMatched"]; !ok {
		t.Fatalf("waitingMatched missing: %s", got.Body.String())
	}
}

func TestUserAPISessionGetIncludesCompletionWithoutCwdBranchOrLiveText(t *testing.T) {
	f := newAuthFixture(t, nil)
	enableUserAPI(t, f.cfg)
	if err := f.srv.sessions.Set("w_done", sessionstore.Entry{
		Project: "proj", OwnerID: "member-1", Goal: "done",
	}); err != nil {
		t.Fatal(err)
	}
	events := f.srv.bot.Events()
	if events == nil {
		t.Fatal("timeline store missing")
	}
	if _, err := events.Append("w_done", timeline.KindCompletion, bot.CompletionCardInput{
		Status:  "Done",
		Project: "proj",
		Branch:  "grokwork/w_done",
		Diff: bot.DiffSummary{
			FileCount:  3,
			Insertions: 42,
			Deletions:  7,
			Risky:      []string{"internal/config/config.go"},
			HasCommits: true,
		},
	}); err != nil {
		t.Fatal(err)
	}
	got := userAPIReq(t, f.srv, http.MethodGet, "/api/user/v1/sessions/w_done", mintMemberLoginToken(t, f.srv), "", "")
	if got.Code != http.StatusOK {
		t.Fatalf("session get status=%d body=%s", got.Code, got.Body.String())
	}
	out := userAPIDecodeMap(t, got.Body)
	completion, _ := out["completion"].(map[string]any)
	if completion["status"] != "Done" || completion["fileCount"] != float64(3) ||
		completion["insertions"] != float64(42) || completion["deletions"] != float64(7) {
		t.Fatalf("completion=%v", completion)
	}
	if completion["uncommitted"] != false {
		t.Fatalf("uncommitted=%v", completion["uncommitted"])
	}
	risky, _ := completion["risky"].([]any)
	if len(risky) != 1 || risky[0] != "internal/config/config.go" {
		t.Fatalf("risky=%v", completion["risky"])
	}
	body := got.Body.String()
	for _, leak := range []string{`"cwd"`, `"branch"`, `"LiveText"`, `"liveText"`} {
		if strings.Contains(body, leak) {
			t.Fatalf("session get leaked %s: %s", leak, body)
		}
	}
	if _, ok := completion["branch"]; ok {
		t.Fatalf("completion copied branch: %v", completion)
	}
}

func TestUserAPIHistoryDetailIncludesTurnFilesAndArtifacts(t *testing.T) {
	f := newAuthFixture(t, nil)
	enableUserAPI(t, f.cfg)
	if err := f.srv.sessions.Set("w_hist", sessionstore.Entry{
		Project: "proj", OwnerID: "member-1", Goal: "history",
	}); err != nil {
		t.Fatal(err)
	}
	src := filepath.Join(t.TempDir(), "note.txt")
	if err := os.WriteFile(src, []byte("hello"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := f.srv.history.AppendFiles("w_hist", history.Turn{
		Prompt: "see file", Response: "ok", Status: "done", Project: "proj",
	}, []history.File{{Path: src, Name: "note.txt", ContentType: "text/plain"}}); err != nil {
		t.Fatal(err)
	}
	if _, err := f.srv.history.PutArtifact("w_hist", history.File{
		Path: src, Name: "out.txt", ContentType: "text/plain",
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
	files, _ := turn["files"].([]any)
	if len(files) == 0 {
		t.Fatalf("turn files missing: %v", turn)
	}
	file, _ := files[0].(map[string]any)
	if file["name"] != "note.txt" {
		t.Fatalf("turn file=%v", file)
	}
	arts, _ := out["artifacts"].([]any)
	if len(arts) == 0 {
		t.Fatalf("artifacts missing: %s", got.Body.String())
	}
	art, _ := arts[0].(map[string]any)
	if art["name"] != "out.txt" {
		t.Fatalf("artifact=%v", art)
	}
}

func TestUserAPICodeReadIncludesSymlinkSubmoduleLFSAndEmpty(t *testing.T) {
	f := newAuthFixture(t, nil)
	enableUserAPI(t, f.cfg)
	dir := f.cfg.Projects["proj"].Path
	initUserAPIGitRepo(t, dir)
	run := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		cmd.Env = append(os.Environ(), "GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@example.com", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@example.com")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %s: %v\n%s", strings.Join(args, " "), err, out)
		}
	}
	if err := os.WriteFile(filepath.Join(dir, "empty.txt"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("README", filepath.Join(dir, "link")); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "blob.bin"), []byte("version https://git-lfs.github.com/spec/v1\noid sha256:abc\nsize 1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	run("add", "empty.txt", "link", "blob.bin")
	run("update-index", "--add", "--cacheinfo", "160000,0123456789abcdef0123456789abcdef01234567,vendor")
	run("commit", "-m", "notices")
	member := mintMemberLoginToken(t, f.srv)
	read := func(path string) map[string]any {
		t.Helper()
		got := userAPIReq(t, f.srv, http.MethodGet, "/api/user/v1/projects/proj/code/file?path="+path, member, "", "")
		if got.Code != http.StatusOK {
			t.Fatalf("code %s status=%d body=%s", path, got.Code, got.Body.String())
		}
		return userAPIDecodeMap(t, got.Body)
	}
	if empty := read("empty.txt"); empty["empty"] != true {
		t.Fatalf("empty=%v", empty)
	}
	link := read("link")
	if link["symlink"] != true || link["linkText"] != "README" {
		t.Fatalf("symlink=%v", link)
	}
	if lfs := read("blob.bin"); lfs["lfs"] != true {
		t.Fatalf("lfs=%v", lfs)
	}
	if sub := read("vendor"); sub["submodule"] != true {
		t.Fatalf("submodule=%v", sub)
	}
}
