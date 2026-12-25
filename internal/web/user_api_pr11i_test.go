package web

import (
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/acoshift/grokwork/internal/history"
	"github.com/acoshift/grokwork/internal/sessionstore"
)

func TestUserAPISessionAndHistoryIncludeTurnArtifacts(t *testing.T) {
	f := newAuthFixture(t, nil)
	enableUserAPI(t, f.cfg)
	if err := f.srv.sessions.Set("w_art", sessionstore.Entry{
		Project: "proj", OwnerID: "member-1", Goal: "artifacts",
	}); err != nil {
		t.Fatal(err)
	}
	if err := f.srv.history.Append("w_art", history.Turn{
		Prompt: "send file", Response: "ok", Status: "done", Project: "proj",
		Artifacts: []history.Attachment{{Name: "report.txt", ContentType: "text/plain", Size: 5}},
	}); err != nil {
		t.Fatal(err)
	}
	member := mintMemberLoginToken(t, f.srv)
	session := userAPIReq(t, f.srv, http.MethodGet, "/api/user/v1/sessions/w_art", member, "", "")
	if session.Code != http.StatusOK {
		t.Fatalf("session status=%d body=%s", session.Code, session.Body.String())
	}
	sout := userAPIDecodeMap(t, session.Body)
	turns, _ := sout["turns"].([]any)
	if len(turns) == 0 {
		t.Fatalf("session turns empty: %s", session.Body.String())
	}
	turn, _ := turns[0].(map[string]any)
	arts, _ := turn["artifacts"].([]any)
	if len(arts) == 0 {
		t.Fatalf("session turn artifacts missing: %v", turn)
	}
	art, _ := arts[0].(map[string]any)
	if art["name"] != "report.txt" {
		t.Fatalf("session turn artifact=%v", art)
	}
	hist := userAPIReq(t, f.srv, http.MethodGet, "/api/user/v1/history/w_art", member, "", "")
	if hist.Code != http.StatusOK {
		t.Fatalf("history status=%d body=%s", hist.Code, hist.Body.String())
	}
	hout := userAPIDecodeMap(t, hist.Body)
	hturns, _ := hout["turns"].([]any)
	if len(hturns) == 0 {
		t.Fatalf("history turns empty: %s", hist.Body.String())
	}
	hturn, _ := hturns[0].(map[string]any)
	harts, _ := hturn["artifacts"].([]any)
	if len(harts) == 0 {
		t.Fatalf("history turn artifacts missing: %v", hturn)
	}
}

func TestUserAPISessionGetIncludesIssuesOriginWorktreePRAndLabelManual(t *testing.T) {
	f := newAuthFixture(t, nil)
	enableUserAPI(t, f.cfg)
	if err := f.srv.sessions.Set("w_open", sessionstore.Entry{
		Project: "proj", OwnerID: "member-1", Goal: "open", Origin: "web",
		Label: sessionstore.LabelDone, LabelManual: true,
		PRs: []sessionstore.TrackedPR{{
			Number: 4, State: "MERGED", URL: "https://github.com/acme/app/pull/4",
			Title: "Fix pay", IsDraft: true, Owner: "acme", Repo: "app", Checks: "1/2 ✗",
		}, {
			Number: 5, State: "OPEN", URL: "https://github.com/acme/app/pull/5",
			Owner: "acme", Repo: "app", Checks: "1/2 ✗",
		}},
		Issues: []sessionstore.TrackedIssue{{
			Number: 12, Owner: "acme", Repo: "app", Keyword: "Fixes",
			URL: "https://github.com/acme/app/issues/12",
		}},
	}); err != nil {
		t.Fatal(err)
	}
	got := userAPIReq(t, f.srv, http.MethodGet, "/api/user/v1/sessions/w_open", mintMemberLoginToken(t, f.srv), "", "")
	if got.Code != http.StatusOK {
		t.Fatalf("session status=%d body=%s", got.Code, got.Body.String())
	}
	out := userAPIDecodeMap(t, got.Body)
	if out["origin"] != "web" || out["labelManual"] != true {
		t.Fatalf("origin/labelManual=%v", out)
	}
	if out["hasWorktree"] != false || out["worktreeCleaned"] != true {
		t.Fatalf("worktree flags=%v", out)
	}
	issues, _ := out["issues"].([]any)
	if len(issues) == 0 {
		t.Fatalf("issues missing: %s", got.Body.String())
	}
	issue, _ := issues[0].(map[string]any)
	if issue["displayRef"] != "acme/app#12" || issue["keyword"] != "Fixes" {
		t.Fatalf("issue=%v", issue)
	}
	prs, _ := out["prs"].([]any)
	if len(prs) == 0 {
		t.Fatalf("prs missing: %s", got.Body.String())
	}
	pr, _ := prs[0].(map[string]any)
	if pr["isDraft"] != true || pr["title"] != "Fix pay" || pr["failing"] != false {
		t.Fatalf("pr=%v", pr)
	}
	if open, _ := prs[1].(map[string]any); open["failing"] != true {
		t.Fatalf("open pr with failing checks=%v", open)
	}
	if out["stored"] != true || out["turnCount"] != float64(0) {
		t.Fatalf("stored/turnCount=%v", out)
	}
	body := got.Body.String()
	for _, leak := range []string{`"cwd"`, `"branch"`, `"LiveText"`, `"liveText"`} {
		if strings.Contains(body, leak) {
			t.Fatalf("session get leaked %s: %s", leak, body)
		}
	}
}

func TestUserAPISessionsListIncludesUnfilteredTotal(t *testing.T) {
	f := newAuthFixture(t, nil)
	enableUserAPI(t, f.cfg)
	now := time.Now().UTC().Format(time.RFC3339)
	if err := f.srv.sessions.Set("w_open", sessionstore.Entry{
		Project: "proj", OwnerID: "member-1", Goal: "open", Label: sessionstore.LabelOpen, UpdatedAt: now,
	}); err != nil {
		t.Fatal(err)
	}
	if err := f.srv.sessions.Set("w_done", sessionstore.Entry{
		Project: "proj", OwnerID: "member-1", Goal: "done", Label: sessionstore.LabelDone, UpdatedAt: now,
	}); err != nil {
		t.Fatal(err)
	}
	got := userAPIReq(t, f.srv, http.MethodGet, "/api/user/v1/sessions?project=proj&state=done", mintMemberLoginToken(t, f.srv), "", "")
	if got.Code != http.StatusOK {
		t.Fatalf("sessions status=%d body=%s", got.Code, got.Body.String())
	}
	out := userAPIDecodeMap(t, got.Body)
	if out["unfilteredTotal"] != float64(2) {
		t.Fatalf("unfilteredTotal=%v body=%s", out["unfilteredTotal"], got.Body.String())
	}
	if out["total"] != float64(1) {
		t.Fatalf("filtered total=%v body=%s", out["total"], got.Body.String())
	}
}

func TestUserAPIShipListIncludesLabelManual(t *testing.T) {
	f := newAuthFixture(t, nil)
	enableUserAPI(t, f.cfg)
	if err := f.srv.sessions.Set("w_ship", sessionstore.Entry{
		Project: "proj", OwnerID: "member-1", Goal: "ship",
		Label: sessionstore.LabelNeedsReview, LabelManual: true,
		PRs: []sessionstore.TrackedPR{{
			Number: 9, State: "OPEN", URL: "https://github.com/acme/app/pull/9", Title: "Fix pay",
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
	if row["labelManual"] != true {
		t.Fatalf("labelManual=%v row=%v", row["labelManual"], row)
	}
}

func TestUserAPICommitsListIncludesOpenCherryPickJob(t *testing.T) {
	f := newAuthFixture(t, nil)
	enableUserAPI(t, f.cfg)
	dir := f.cfg.Projects["proj"].Path
	initUserAPIGitRepo(t, dir)
	id := seedFakeConflictJob(t, f.cfg)
	got := userAPIReq(t, f.srv, http.MethodGet, "/api/user/v1/projects/proj/commits", mintMemberLoginToken(t, f.srv), "", "")
	if got.Code != http.StatusOK {
		t.Fatalf("commits status=%d body=%s", got.Code, got.Body.String())
	}
	out := userAPIDecodeMap(t, got.Body)
	job, _ := out["openCherryPickJob"].(map[string]any)
	if job["id"] != id || job["target"] != "staging" {
		t.Fatalf("openCherryPickJob=%v body=%s", job, got.Body.String())
	}
	if _, ok := job["repoPath"]; ok {
		t.Fatalf("job leaked repoPath: %v", job)
	}
	if _, ok := job["checkout"]; ok {
		t.Fatalf("job leaked checkout: %v", job)
	}
}

func TestUserAPICodeListSearchAndMissingObject(t *testing.T) {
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
	if err := os.Symlink("README", filepath.Join(dir, "link")); err != nil {
		t.Fatal(err)
	}
	run("add", "link")
	run("update-index", "--add", "--cacheinfo", "160000,0123456789abcdef0123456789abcdef01234567,vendor")
	run("commit", "-m", "meta")
	member := mintMemberLoginToken(t, f.srv)
	list := userAPIReq(t, f.srv, http.MethodGet, "/api/user/v1/projects/proj/code?q=READ", member, "", "")
	if list.Code != http.StatusOK {
		t.Fatalf("code list status=%d body=%s", list.Code, list.Body.String())
	}
	out := userAPIDecodeMap(t, list.Body)
	entries, _ := out["entries"].([]any)
	var sawLink, sawVendor bool
	for _, item := range entries {
		row, _ := item.(map[string]any)
		if row["name"] == "link" && row["meta"] == "symlink" {
			sawLink = true
		}
		if row["name"] == "vendor" {
			meta, _ := row["meta"].(string)
			if strings.HasPrefix(meta, "submodule ") {
				sawVendor = true
			}
		}
	}
	if !sawLink || !sawVendor {
		t.Fatalf("list meta missing: %s", list.Body.String())
	}
	if out["query"] != "READ" {
		t.Fatalf("query=%v", out["query"])
	}
	matches, _ := out["matches"].([]any)
	if len(matches) == 0 {
		t.Fatalf("matches empty: %s", list.Body.String())
	}
	oidCmd := exec.Command("git", "rev-parse", "HEAD:README")
	oidCmd.Dir = dir
	oidOut, err := oidCmd.Output()
	if err != nil {
		t.Fatal(err)
	}
	oid := strings.TrimSpace(string(oidOut))
	if err := os.Remove(filepath.Join(dir, ".git", "objects", oid[:2], oid[2:])); err != nil {
		t.Fatal(err)
	}
	file := userAPIReq(t, f.srv, http.MethodGet, "/api/user/v1/projects/proj/code/file?path=README", member, "", "")
	if file.Code != http.StatusOK {
		t.Fatalf("code file status=%d body=%s", file.Code, file.Body.String())
	}
	fout := userAPIDecodeMap(t, file.Body)
	if fout["missingObject"] != true {
		t.Fatalf("missingObject=%v body=%s", fout["missingObject"], file.Body.String())
	}
}

func TestUserAPIProjectOverviewIncludesRecentShown(t *testing.T) {
	f := newAuthFixture(t, nil)
	enableUserAPI(t, f.cfg)
	if err := f.srv.sessions.Set("w_recent", sessionstore.Entry{
		Project: "proj", OwnerID: "member-1", Goal: "recent",
		UpdatedAt: time.Now().UTC().Format(time.RFC3339),
	}); err != nil {
		t.Fatal(err)
	}
	got := userAPIReq(t, f.srv, http.MethodGet, "/api/user/v1/projects/proj", mintMemberLoginToken(t, f.srv), "", "")
	if got.Code != http.StatusOK {
		t.Fatalf("overview status=%d body=%s", got.Code, got.Body.String())
	}
	out := userAPIDecodeMap(t, got.Body)
	recent, _ := out["recent"].([]any)
	if out["recentShown"] != float64(len(recent)) || len(recent) == 0 {
		t.Fatalf("recentShown=%v recent=%d body=%s", out["recentShown"], len(recent), got.Body.String())
	}
}
