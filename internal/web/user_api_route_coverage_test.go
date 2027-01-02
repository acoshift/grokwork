package web

import (
	"cmp"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/acoshift/grokwork/internal/bot"
	"github.com/acoshift/grokwork/internal/checks"
	"github.com/acoshift/grokwork/internal/clickup"
	"github.com/acoshift/grokwork/internal/config"
	"github.com/acoshift/grokwork/internal/deploy"
	sentrycli "github.com/acoshift/grokwork/internal/errsrc/sentry"
	"github.com/acoshift/grokwork/internal/grokrun"
	"github.com/acoshift/grokwork/internal/history"
	"github.com/acoshift/grokwork/internal/linear"
	"github.com/acoshift/grokwork/internal/nextstep"
	"github.com/acoshift/grokwork/internal/projmemory"
	"github.com/acoshift/grokwork/internal/sessionstore"
)

const (
	userAPICoverOK   = "ok"
	userAPICoverGate = "gate"
)

// userAPIUncoveredRoutes are the /api/user/v1 routes that had no Bearer test
// on 3411e5e, plus POST /sessions/{sessionId}/cancel. Each call uses a gl_ token.
// want is ok (2xx) or gate (403/404). Placeholders are filled from the fixture.
var userAPIUncoveredRoutes = []struct {
	method, path, body, token, want string
}{
	{http.MethodDelete, "/devices/phone-cover/live-activity", "", "member", userAPICoverOK},
	{http.MethodGet, "/projects/proj/today", "", "member", userAPICoverOK},
	{http.MethodGet, "/history", "", "member", userAPICoverOK},
	{http.MethodGet, "/projects/proj/spend", "", "member", userAPICoverOK},
	{http.MethodGet, "/weekly", "", "member", userAPICoverOK},
	{http.MethodPost, "/weekly/notice", `{"on":true}`, "member", userAPICoverOK},
	{http.MethodGet, "/projects/proj/sessions", "", "member", userAPICoverOK},
	{http.MethodPost, "/sessions/w_cover/verify", `{}`, "member", userAPICoverOK},
	{http.MethodPost, "/sessions/w_ship/ship", `{"anyway":true}`, "member", userAPICoverOK},
	{http.MethodPost, "/sessions/w_cover/goal", `{"goal":"cover"}`, "member", userAPICoverOK},
	{http.MethodPost, "/sessions/w_cover/watch", `{}`, "member", userAPICoverOK},
	{http.MethodPost, "/sessions/w_cover/unwatch", `{}`, "member", userAPICoverOK},
	{http.MethodGet, "/sessions/w_cover/turns/1/files/note.txt", "", "member", userAPICoverOK},
	{http.MethodGet, "/sessions/w_cover/run/files/live.txt", "", "member", userAPICoverOK},
	{http.MethodGet, "/sessions/w_cover/artifacts/report.xlsx", "", "member", userAPICoverOK},
	{http.MethodGet, "/cases", "", "member", userAPICoverOK},
	{http.MethodPost, "/sessions/w_closed/case/reopen", `{}`, "member", userAPICoverOK},
	{http.MethodPost, "/sessions/w_case/case/link", `{"key":"PROJ-9"}`, "member", userAPICoverOK},
	{http.MethodPost, "/sessions/w_case/case/unlink", `{"key":"PROJ-9"}`, "member", userAPICoverOK},
	{http.MethodGet, "/agent-chats", "", "member", userAPICoverOK},
	{http.MethodGet, "/projects/proj/mentions", "", "member", userAPICoverOK},
	{http.MethodGet, "/projects/proj/skills", "", "member", userAPICoverOK},
	{http.MethodGet, "/projects/proj/mention-files", "", "member", userAPICoverOK},
	{http.MethodGet, "/repos", "", "member", userAPICoverOK},
	{http.MethodPost, "/refs", `{"project":"proj","refs":["#1","session:w_cover"]}`, "member", userAPICoverOK},
	{http.MethodPost, "/projects/proj/agent/queue/edit", `{"taskId":"TASK","prompt":"other words"}`, "member", userAPICoverOK},
	{http.MethodPost, "/projects/proj/agent/queue/remove", `{"taskId":"TASK"}`, "member", userAPICoverOK},
	{http.MethodPost, "/projects/proj/agent/read", `{"turn":1}`, "member", userAPICoverOK},
	{http.MethodPost, "/projects/proj/agent/steps/STEPRUN/start", `{}`, "member", userAPICoverOK},
	{http.MethodPost, "/projects/proj/agent/steps/STEPGONE/cancel", `{}`, "member", userAPICoverOK},
	{http.MethodPost, "/projects/proj/agent/steps/clear", `{}`, "member", userAPICoverOK},
	{http.MethodPost, "/projects/proj/agent/cancel", `{}`, "member", userAPICoverOK},
	{http.MethodGet, "/projects/proj/issues", "", "member", userAPICoverOK},
	{http.MethodGet, "/projects/proj/issues/1", "", "member", userAPICoverOK},
	{http.MethodPost, "/projects/proj/issues", `{"kind":"bug","title":"t","body":"b"}`, "member", userAPICoverOK},
	{http.MethodPost, "/projects/proj/issues/1/comments", `{"body":"b"}`, "member", userAPICoverOK},
	{http.MethodPost, "/projects/proj/issues/1/close", `{"body":"done"}`, "member", userAPICoverOK},
	{http.MethodPost, "/projects/proj/issues/1/fix", `{}`, "member", userAPICoverOK},
	{http.MethodPost, "/projects/proj/issues/1/implement", `{}`, "member", userAPICoverOK},
	{http.MethodPost, "/projects/proj/issues/1/plan", `{}`, "member", userAPICoverOK},
	{http.MethodPost, "/projects/proj/issues/1/items/start", `{"rawLine":"- [ ] Add OIDC callback"}`, "member", userAPICoverOK},
	{http.MethodGet, "/projects/proj/linear", "", "member", userAPICoverOK},
	{http.MethodGet, "/projects/proj/linear/ENG-1", "", "member", userAPICoverOK},
	{http.MethodPost, "/projects/proj/linear/ENG-1/fix", `{}`, "member", userAPICoverOK},
	{http.MethodGet, "/projects/proj/clickup", "", "member", userAPICoverOK},
	{http.MethodGet, "/projects/proj/clickup/abc", "", "member", userAPICoverOK},
	{http.MethodPost, "/projects/proj/clickup/abc/fix", `{}`, "member", userAPICoverOK},
	{http.MethodPost, "/projects/proj/errors/sentry/9/investigate", `{}`, "member", userAPICoverOK},
	{http.MethodGet, "/projects/proj/ship", "", "member", userAPICoverOK},
	{http.MethodGet, "/projects/proj/reviews", "", "member", userAPICoverOK},
	{http.MethodGet, "/prs/acme/app/1", "", "member", userAPICoverOK},
	{http.MethodPost, "/prs/acme/app/1/comments", `{"project":"proj","body":"b"}`, "member", userAPICoverOK},
	{http.MethodPost, "/prs/acme/app/1/close", `{"project":"proj"}`, "member", userAPICoverOK},
	{http.MethodPost, "/prs/acme/app/1/agent-review", `{"project":"proj"}`, "member", userAPICoverOK},
	{http.MethodPost, "/prs/acme/app/1/quick-review", `{"project":"proj"}`, "member", userAPICoverOK},
	{http.MethodPost, "/prs/acme/app/1/fix-findings", `{"project":"proj"}`, "member", userAPICoverOK},
	{http.MethodPost, "/prs/acme/app/1/address-ci", `{"project":"proj"}`, "member", userAPICoverOK},
	{http.MethodPost, "/prs/acme/app/1/address-review", `{"project":"proj"}`, "member", userAPICoverOK},
	{http.MethodPost, "/prs/acme/app/1/ask", `{"project":"proj","prompt":"why?"}`, "member", userAPICoverOK},
	{http.MethodPost, "/prs/acme/app/1/resolve-conflicts", `{"project":"proj"}`, "member", userAPICoverOK},
	{http.MethodPost, "/prs/acme/app/1/merge/cancel", `{"project":"proj"}`, "member", userAPICoverOK},
	{http.MethodGet, "/projects/proj/commits/SHA/diff", "", "member", userAPICoverOK},
	{http.MethodPost, "/projects/proj/commits/fetch", `{}`, "member", userAPICoverOK},
	{http.MethodPost, "/projects/proj/commits/SHA/review", `{}`, "member", userAPICoverOK},
	{http.MethodPost, "/projects/proj/commits/cherrypick", `{"target":"staging","shas":["CLEAN"]}`, "member", userAPICoverOK},
	{http.MethodGet, "/projects/proj/cherrypick/JOB", "", "member", userAPICoverOK},
	{http.MethodPost, "/projects/proj/cherrypick/JOB/file", `{"path":"README","content":"mainline\n"}`, "member", userAPICoverOK},
	{http.MethodPost, "/projects/proj/cherrypick/JOB/ours", `{"path":"README"}`, "member", userAPICoverOK},
	{http.MethodPost, "/projects/proj/cherrypick/JOB/theirs", `{"path":"README"}`, "member", userAPICoverOK},
	{http.MethodPost, "/projects/proj/cherrypick/JOB/suggest", `{}`, "member", userAPICoverOK},
	{http.MethodPost, "/projects/proj/cherrypick/JOB/abort", `{}`, "member", userAPICoverOK},
	{http.MethodPost, "/projects/proj/cherrypick/JOB/continue", `{}`, "member", userAPICoverOK},
	{http.MethodPost, "/projects/proj/commits/force-push", `{"target":"staging","sha":"SHA","expectedTargetSha":"STAGING"}`, "member", userAPICoverOK},
	{http.MethodPost, "/projects/proj/code/fetch", `{}`, "member", userAPICoverOK},
	{http.MethodGet, "/projects/proj/deploys/DEPLOG/log", "", "member", userAPICoverOK},
	{http.MethodPost, "/projects/proj/deploys", `{"service":"api","env":"dev","ref":"main"}`, "member", userAPICoverOK},
	{http.MethodPost, "/projects/proj/deploys/DEPCANCEL/cancel", `{}`, "member", userAPICoverOK},
	{http.MethodPost, "/projects/proj/deploys/DEPRE/redeploy", `{}`, "member", userAPICoverOK},
	{http.MethodGet, "/projects/proj/actions/runs/1", "", "member", userAPICoverOK},
	{http.MethodPost, "/projects/proj/actions/dispatch", `{"workflow":"ci.yml","ref":"main"}`, "member", userAPICoverOK},
	{http.MethodGet, "/projects/proj/checks", "", "member", userAPICoverOK},
	{http.MethodGet, "/projects/proj/checks-file", "", "member", userAPICoverOK},
	{http.MethodPost, "/projects/proj/checks-file", `{"repo":"main"}`, "member", userAPICoverOK},
	{http.MethodGet, "/projects/proj/checks/CHK", "", "member", userAPICoverOK},
	{http.MethodGet, "/projects/proj/checks/CHK/log?check=api", "", "member", userAPICoverOK},
	{http.MethodPost, "/projects/proj/checks/CHKSTOP/stop", `{}`, "member", userAPICoverOK},
	{http.MethodPost, "/prs/acme/app/1/checks", `{"project":"proj"}`, "member", userAPICoverOK},
	{http.MethodGet, "/projects/proj/schedules", "", "member", userAPICoverOK},
	{http.MethodPost, "/projects/proj/schedules", `{"name":"Weekly deps","prompt":"update","every":"week","days":[1],"time":"09:00","timezone":"Asia/Bangkok"}`, "member", userAPICoverOK},
	{http.MethodPost, "/projects/proj/schedules/SCH", `{"name":"Renamed","prompt":"update","every":"week","days":[1],"time":"09:00","timezone":"Asia/Bangkok"}`, "member", userAPICoverOK},
	{http.MethodPost, "/projects/proj/schedules/SCH/pause", `{}`, "member", userAPICoverOK},
	{http.MethodPost, "/projects/proj/schedules/SCH/resume", `{}`, "member", userAPICoverOK},
	{http.MethodPost, "/projects/proj/schedules/SCH/run", `{}`, "member", userAPICoverOK},
	{http.MethodPost, "/projects/proj/schedules/SCH/delete", `{}`, "member", userAPICoverOK},
	{http.MethodGet, "/projects/proj/memory", "", "member", userAPICoverOK},
	{http.MethodGet, "/projects/proj/memory/note", "", "member", userAPICoverOK},
	{http.MethodGet, "/projects/proj/memory-suggestions", "", "member", userAPICoverOK},
	{http.MethodPost, "/projects/proj/memory-suggestions", `{}`, "member", userAPICoverOK},
	{http.MethodPost, "/projects/proj/memory-suggestions/SGKEEP/keep", `{"name":"kept","description":"d","body":"b"}`, "member", userAPICoverOK},
	{http.MethodPost, "/projects/proj/memory-suggestions/SGREJECT/reject", `{}`, "member", userAPICoverOK},
	{http.MethodPost, "/projects/proj/memory/note", `{"description":"d","body":"b","revision":1}`, "member", userAPICoverOK},
	{http.MethodPost, "/projects/proj/memory/note/delete", `{"revision":MEMREV}`, "member", userAPICoverOK},
	{http.MethodPost, "/projects/proj/memory/note/restore", `{"revision":TRASHREV}`, "member", userAPICoverOK},
	{http.MethodGet, "/projects/proj/files/download?key=report.pdf", "", "member", userAPICoverOK},
	{http.MethodPost, "/projects/proj/files/delete", `{"key":"gone.txt"}`, "member", userAPICoverOK},
	{http.MethodGet, "/projects/proj/worktrees", "", "member", userAPICoverOK},
	{http.MethodPost, "/worktrees/prune", `{"project":"proj","threadId":"w_cover"}`, "member", userAPICoverGate},
	{http.MethodPost, "/worktrees/prune-idle", `{}`, "member", userAPICoverGate},
	{http.MethodGet, "/config/api-tokens", "", "admin", userAPICoverOK},
	{http.MethodPost, "/config/api-tokens", `{"label":"cover"}`, "admin", userAPICoverOK},
	{http.MethodPost, "/config/api-tokens/revoke", `{"id":"TOKEN"}`, "admin", userAPICoverOK},
	{http.MethodGet, "/projects/shop/folder", "", "member", userAPICoverOK},
	{http.MethodGet, "/projects/shop/folder/file?path=note.txt", "", "member", userAPICoverOK},
	{http.MethodGet, "/projects/shop/folder/history", "", "member", userAPICoverOK},
	{http.MethodGet, "/projects/shop/folder/diff?path=note.txt&id=FID", "", "member", userAPICoverOK},
	{http.MethodPost, "/projects/shop/folder/upload", `{"path":"note.txt","content":"Yg==","overwrite":true}`, "admin", userAPICoverOK},
	{http.MethodPost, "/projects/shop/folder/delete", `{"path":"note.txt"}`, "admin", userAPICoverOK},
	{http.MethodPost, "/projects/shop/folder/restore", `{"path":"note.txt","id":"FID"}`, "admin", userAPICoverOK},
	{http.MethodPost, "/sessions/w_cancel/cancel", `{}`, "member", userAPICoverOK},
}

func TestUserAPIUncoveredRoutesAnswerBearer(t *testing.T) {
	if len(userAPIUncoveredRoutes) != 119 {
		t.Fatalf("route table has %d entries, want 119", len(userAPIUncoveredRoutes))
	}
	fx := setupUserAPICoverFixture(t)
	member := mintMemberLoginToken(t, fx.srv)
	admin := mintAdminLoginToken(t, fx.srv)
	tok := strings.Repeat("22", 32)
	if w := userAPIReq(t, fx.srv, http.MethodPut, "/api/user/v1/devices/phone-cover", member, "", `{"apnsToken":"`+tok+`"}`); w.Code != http.StatusOK {
		t.Fatalf("register device status=%d body=%s", w.Code, w.Body.String())
	}
	fx.startAgentChat(t, member)
	fx.enqueueMerge(t, member)
	fx.startHangCheck(t, member)

	repl := map[string]string{
		"SHA": fx.sha, "CLEAN": fx.cleanSHA, "STAGING": fx.stagingSHA,
		"CHK": fx.checkID, "CHKSTOP": fx.hangCheckID,
		"DEPLOG": fx.deployLogID, "DEPCANCEL": fx.deployCancelID, "DEPRE": fx.deployRedeployID,
		"SGKEEP": fx.suggestKeep, "SGREJECT": fx.suggestReject,
		"TASK": fx.agentTaskID, "FID": fx.folderChangeID,
		"STEPRUN": fx.addStep(t), "STEPGONE": fx.addStep(t),
	}
	seen := map[string]bool{}
	job := ""
	for _, rt := range userAPIUncoveredRoutes {
		path, body := rt.path, rt.body
		path, body = userAPICoverFill(path, body, repl)
		if strings.Contains(path, "/cherrypick/JOB") {
			if job == "" {
				job = fx.startConflictJob(t, member)
			}
			if strings.HasSuffix(rt.path, "/continue") {
				resolved := userAPIReq(t, fx.srv, http.MethodPost, "/api/user/v1/projects/proj/cherrypick/"+job+"/file", member, "", `{"path":"README","content":"mainline\n"}`)
				if resolved.Code != http.StatusOK {
					t.Fatalf("resolve before continue status=%d body=%s", resolved.Code, resolved.Body.String())
				}
			}
			path = strings.ReplaceAll(path, "JOB", job)
		}
		if rt.path == "/projects/proj/commits/force-push" {
			if err := fx.cfg.SetProjectCherryPickConfig("proj", []string{"staging"}, true); err != nil {
				t.Fatal(err)
			}
			repl["STAGING"] = originSHAWeb(t, fx.cfg.Projects["proj"].Path, "staging")
			path, body = userAPICoverFill(rt.path, rt.body, repl)
		}
		full := "/api/user/v1" + path
		key := rt.method + " " + rt.path
		if seen[key] {
			t.Fatalf("duplicate route %s", key)
		}
		seen[key] = true

		bearer := member
		if rt.token == "admin" {
			bearer = admin
		}
		if strings.Contains(path, "/run/files/") {
			if err := bot.SeedActiveRunForTest(fx.srv.bot, "w_cover", "proj", "p", ""); err != nil {
				t.Fatal(err)
			}
			bot.PublishRunAttachmentsForTest(fx.srv.bot, "w_cover", []string{fx.liveFile})
		}
		w := userAPIReq(t, fx.srv, rt.method, full, bearer, "", body)
		assertUserAPICovered(t, w, key, rt.want)

		switch {
		case rt.method == http.MethodPost && rt.path == "/projects/proj/schedules":
			repl["SCH"] = userAPICoverField(t, w, "id")
		case rt.method == http.MethodPost && rt.path == "/config/api-tokens":
			repl["TOKEN"] = userAPICoverField(t, w, "id")
		case rt.method == http.MethodPost && rt.path == "/projects/proj/memory/note":
			repl["MEMREV"] = userAPICoverRev(t, fx, "note")
		case rt.method == http.MethodPost && rt.path == "/projects/proj/memory/note/delete":
			repl["TRASHREV"] = userAPICoverRev(t, fx, "note")
		case strings.HasSuffix(rt.path, "/continue") || strings.HasSuffix(rt.path, "/abort"):
			job = ""
		case rt.path == "/prs/acme/app/1/quick-review":
			fx.waitQuickReview(t)
		}
	}
	_ = os.Remove(fx.hold)
	// The fixture stops the runs that are still going.
}

type userAPICoverFixture struct {
	srv                                                     *Server
	cfg                                                     *config.Config
	sha, cleanSHA, conflictSHA, stagingSHA                  string
	checkID, hangCheckID                                    string
	deployLogID, deployCancelID, deployRedeployID           string
	suggestKeep, suggestReject, agentTaskID, folderChangeID string
	hold, liveFile                                          string
}

func setupUserAPICoverFixture(t *testing.T) *userAPICoverFixture {
	t.Helper()
	_, main, conflictSHA := setupWebConflictRepo(t)
	cleanSHA, err := gitworktreeOutput(t, main, "rev-parse", "HEAD~1")
	if err != nil {
		t.Fatal(err)
	}
	hold := filepath.Join(t.TempDir(), "hold")
	if err := os.WriteFile(hold, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	f := newAuthFixture(t, func(cfg *config.Config) {
		cfg.WebAuth.Features = config.WebAuthFeatures{
			GitHubWrites: true, Merge: true, StartSessions: true, PRReviews: true,
			Deploy: true, Storage: true, ProjectAgent: true,
		}
		cfg.QuickReviewModel = "grok-4.5"
		cfg.GrokBin = writeUserAPICoverGrok(t, hold)
		cfg.ClaudeBin = writeWebFakeClaude(t)
		cfg.TimeoutMs = 8000
		cfg.WorktreeIsolation = new(false)
		cfg.SummarizeThreadTitle = new(false)
		pc := cfg.Projects["proj"]
		pc.Path = main
		pc.GitHub = &config.ProjectGitHubConfig{Repos: []config.GitHubRepoRef{{Owner: "acme", Repo: "app"}}}
		cfg.Projects["proj"] = pc
	})
	enableUserAPI(t, f.cfg)
	f.srv.startLimit = newStartRateLimiter(1000, time.Minute)
	pointProjectAt(t, f.cfg, main)
	if err := f.cfg.SetProjectLinear("proj", true, "ENG", "lin-key", false); err != nil {
		t.Fatal(err)
	}
	if err := f.cfg.SetProjectClickUp("proj", true, "123", "155", "DEV", "cu-key", false); err != nil {
		t.Fatal(err)
	}
	if err := f.cfg.SetProjectErrorsSentry("proj", true, "acme", "web", "tok", "", false); err != nil {
		t.Fatal(err)
	}
	if err := f.cfg.SetProjectDeployEnabled("proj", true); err != nil {
		t.Fatal(err)
	}
	if err := f.cfg.SetProjectDeployEnvPolicy("proj", "dev", config.DeployEnvPolicy{AllowedRefs: []string{"*"}}); err != nil {
		t.Fatal(err)
	}
	if err := f.cfg.SetProjectStorageGCS("proj", "test-bucket", "pre", "/etc/keys/svc.json"); err != nil {
		t.Fatal(err)
	}
	if err := f.cfg.SetProjectChecks("proj", true, false); err != nil {
		t.Fatal(err)
	}
	fx := &userAPICoverFixture{
		srv: f.srv, cfg: f.cfg, conflictSHA: conflictSHA, cleanSHA: strings.TrimSpace(cleanSHA), hold: hold,
	}
	fx.seedRepoFiles(t, main)
	fx.sha, err = gitworktreeOutput(t, main, "rev-parse", "HEAD")
	if err != nil {
		t.Fatal(err)
	}
	fx.sha = strings.TrimSpace(fx.sha)
	fx.stagingSHA = originSHAWeb(t, main, "staging")
	stubUserAPICoverTickets(t, f.srv)
	stubUserAPICoverSentry(t, f.srv)
	stubUserAPICoverGH(t, f.srv, main, fx.sha)
	f.srv.gcsRunner = userAPICoverGCS
	f.srv.suggestConflict = func(context.Context, grokrun.CLI, string, time.Duration, []string, string, string, *grokrun.SuggestStreamHooks) (string, error) {
		return "keep mainline", nil
	}
	fx.seedProject(t)
	fx.seedSessions(t, main)
	fx.seedChecks(t)
	fx.seedDeploys(t)
	fx.seedMemory(t)
	fx.seedFolder(t)
	return fx
}

func (fx *userAPICoverFixture) seedRepoFiles(t *testing.T, main string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Join(main, ".grokwork"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(main, checks.Path), []byte("version: 1\nchecks:\n  api:\n    run: sleep 300\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	manifest := "version: 1\nenvironments: [dev]\nservices:\n  api:\n    dir: .\n    steps:\n      - { name: ok, run: \"true\" }\n"
	if err := os.WriteFile(filepath.Join(main, deploy.DefaultManifestPath), []byte(manifest), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(main, ".github", "workflows"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(main, ".github", "workflows", "ci.yml"), []byte(testDispatchWorkflowYAML), 0o644); err != nil {
		t.Fatal(err)
	}
	runGitWeb(t, main, "add", "-A")
	runGitWeb(t, main, "commit", "-m", "cover files")
	runGitWeb(t, main, "push", "origin", "main")
	runGitWeb(t, main, "branch", "feat")
	runGitWeb(t, main, "push", "origin", "feat")
}

func (fx *userAPICoverFixture) seedSessions(t *testing.T, main string) {
	t.Helper()
	set := func(id string, e sessionstore.Entry) {
		t.Helper()
		e.Project = "proj"
		if e.OwnerID == "" {
			e.OwnerID = "member-1"
		}
		if err := fx.srv.sessions.Set(id, e); err != nil {
			t.Fatal(err)
		}
	}
	set("w_cover", sessionstore.Entry{Goal: "cover routes", Cwd: main})
	set("w_ship", sessionstore.Entry{Goal: "ship", ShipMode: sessionstore.ShipModeDirect, ShipBlocked: "checks failed"})
	set("w_cancel", sessionstore.Entry{Goal: "cancel me"})
	set("w_closed", sessionstore.Entry{Mode: "case", Phase: sessionstore.PhaseClosed, CaseKey: "PROJ-8", Resolution: "fixed", CustomerTitle: "closed"})
	set("w_case", sessionstore.Entry{Mode: "case", Phase: sessionstore.PhaseIntake, CaseKey: "PROJ-14", CustomerTitle: "open"})
	set("thread-old", sessionstore.Entry{Mode: "case", Phase: sessionstore.PhaseClosed, CaseKey: "PROJ-9", CustomerTitle: "Retry storm", Resolution: "fixed"})
	file := func(name, body string) string {
		t.Helper()
		path := filepath.Join(t.TempDir(), name)
		if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		return path
	}
	if err := fx.srv.history.AppendFiles("w_cover", history.Turn{Prompt: "look", Response: "ok", Status: "done", Project: "proj"}, []history.File{
		{Path: file("note.txt", "note-bytes"), Name: "note.txt", ContentType: "text/plain"},
	}); err != nil {
		t.Fatal(err)
	}
	art, err := fx.srv.history.PutArtifact("w_cover", history.File{Path: file("report.xlsx", "sheet-bytes"), Name: "report.xlsx", ContentType: "application/vnd.ms-excel"})
	if err != nil {
		t.Fatal(err)
	}
	if err := fx.srv.history.Append("w_cover", history.Turn{Prompt: "export", Status: "done", Project: "proj", Artifacts: []history.Attachment{art}}); err != nil {
		t.Fatal(err)
	}
	if err := bot.SeedActiveRunForTest(fx.srv.bot, "w_cancel", "proj", "p", "live"); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		bot.FinishRunForTest(fx.srv.bot, "w_cover")
		bot.FinishRunForTest(fx.srv.bot, "w_cancel")
	})
	fx.liveFile = file("live.txt", "live-file")
}

func (fx *userAPICoverFixture) seedChecks(t *testing.T) {
	t.Helper()
	e := fx.srv.bot.PRChecks()
	if err := e.Record(checks.Run{
		PR: checks.PR{Project: "proj", Owner: "acme", Repo: "app", Number: 1}, SHA: fx.sha, Title: "cover",
		Status: checks.Failed, Checks: []checks.Check{{Name: "api", Status: checks.Failed}},
	}); err != nil {
		t.Fatal(err)
	}
	fx.checkID = e.Store().List(func(r checks.Run) bool { return r.Project == "proj" })[0].ID
	dir := filepath.Join(fx.cfg.DataDir, "checks", fx.checkID)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "api.log"), []byte("cover-log\n"), 0o600); err != nil {
		t.Fatal(err)
	}
}

func (fx *userAPICoverFixture) seedDeploys(t *testing.T) {
	t.Helper()
	seed := func(status deploy.Status, log string) string {
		t.Helper()
		run, err := fx.srv.Deploys().SeedRunForTest(deploy.Run{
			Project: "proj", Service: "api", Env: "dev", Repo: "acme/app", Status: status,
			SHA: fx.sha, Steps: []deploy.StepRecord{{Name: "ok", Status: status}},
		}, map[int]string{0: log})
		if err != nil {
			t.Fatal(err)
		}
		return run.ID
	}
	fx.deployLogID = seed(deploy.StatusSucceeded, "DEPLOY-LOG\n")
	fx.deployCancelID = seed(deploy.StatusRunning, "RUNNING\n")
	fx.deployRedeployID = seed(deploy.StatusSucceeded, "OLD\n")
}

func (fx *userAPICoverFixture) seedMemory(t *testing.T) {
	t.Helper()
	mem := fx.srv.bot.Memory()
	if _, err := mem.Write("proj", "note", "d", "b", 0, projmemory.By{ActorID: "member-1"}); err != nil {
		t.Fatal(err)
	}
	if _, err := mem.Suggest("proj", []projmemory.Suggestion{
		{Name: "one", Description: "First", Body: "b"},
		{Name: "two", Description: "Second", Body: "b"},
	}, nil); err != nil {
		t.Fatal(err)
	}
	got, err := mem.Suggested("proj")
	if err != nil || len(got.Waiting) < 2 {
		t.Fatalf("suggestions=%v err=%v", got, err)
	}
	fx.suggestKeep, fx.suggestReject = got.Waiting[0].ID, got.Waiting[1].ID
}

func (fx *userAPICoverFixture) seedFolder(t *testing.T) {
	t.Helper()
	shop := filepath.Join(fx.cfg.DataDir, "repos", "shop")
	if err := os.MkdirAll(filepath.Join(shop, "api", ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := fx.cfg.AddProject("shop", shop, "admin-1"); err != nil {
		t.Fatal(err)
	}
	if err := fx.cfg.AddProjectAllowedUser("shop", "member-1"); err != nil {
		t.Fatal(err)
	}
	admin := mintAdminLoginToken(t, fx.srv)
	w := userAPIReq(t, fx.srv, http.MethodPost, "/api/user/v1/projects/shop/folder/upload", admin, "", `{"path":"note.txt","content":"YQ=="}`)
	if w.Code != http.StatusOK {
		t.Fatalf("seed folder upload status=%d body=%s", w.Code, w.Body.String())
	}
	hist := userAPIReq(t, fx.srv, http.MethodGet, "/api/user/v1/projects/shop/folder/history?path=note.txt", admin, "", "")
	if hist.Code != http.StatusOK {
		t.Fatalf("seed folder history status=%d body=%s", hist.Code, hist.Body.String())
	}
	var h struct {
		Changes []struct{ ID string }
	}
	if err := json.Unmarshal(hist.Body.Bytes(), &h); err != nil || len(h.Changes) == 0 {
		t.Fatalf("folder history=%s err=%v", hist.Body.String(), err)
	}
	fx.folderChangeID = h.Changes[0].ID
}

func (fx *userAPICoverFixture) seedProject(t *testing.T) {
	t.Helper()
	if err := fx.cfg.SetProjectCapabilityByUser("proj", "member-1", "admin"); err != nil {
		t.Fatal(err)
	}
}

func (fx *userAPICoverFixture) startAgentChat(t *testing.T, member string) {
	t.Helper()
	if w := userAPIReq(t, fx.srv, http.MethodPost, "/api/user/v1/projects/proj/agent", member, "", `{"prompt":"hold"}`); w.Code != http.StatusOK {
		t.Fatalf("agent start status=%d body=%s", w.Code, w.Body.String())
	}
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if _, err := os.Stat(fx.hold + ".started"); err == nil {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if w := userAPIReq(t, fx.srv, http.MethodPost, "/api/user/v1/projects/proj/agent", member, "", `{"prompt":"queued"}`); w.Code != http.StatusOK {
		t.Fatalf("agent queue status=%d body=%s", w.Code, w.Body.String())
	}
	got := userAPIReq(t, fx.srv, http.MethodGet, "/api/user/v1/projects/proj/agent", member, "", "")
	if got.Code != http.StatusOK {
		t.Fatalf("agent get status=%d body=%s", got.Code, got.Body.String())
	}
	var body struct {
		Queue []struct {
			TaskID string `json:"taskId"`
		} `json:"queue"`
	}
	if err := json.Unmarshal(got.Body.Bytes(), &body); err != nil || len(body.Queue) == 0 {
		t.Fatalf("agent queue=%s err=%v", got.Body.String(), err)
	}
	fx.agentTaskID = body.Queue[0].TaskID
}

// addStep writes down a next step in the member's chat.
func (fx *userAPICoverFixture) addStep(t *testing.T) string {
	t.Helper()
	step, err := fx.srv.bot.NextSteps().Add(nextstep.Step{
		Project: "proj", OwnerID: "member-1", After: nextstep.After{Session: "w_cover"}, Do: nextstep.Do{Tool: nextstep.StartSession, Prompt: "go on"},
	}, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	return step.ID
}

func (fx *userAPICoverFixture) enqueueMerge(t *testing.T, member string) {
	t.Helper()
	gh := fx.srv.ghRunner
	fx.srv.ghRunner = func(ctx context.Context, dir, name string, args ...string) ([]byte, error) {
		if name == "gh" && strings.Contains(strings.Join(args, " "), "pr checks") {
			return []byte(`[{"name":"ci","state":"PENDING","bucket":"pending"}]`), nil
		}
		return gh(ctx, dir, name, args...)
	}
	w := userAPIReq(t, fx.srv, http.MethodPost, "/api/user/v1/prs/acme/app/1/merge", member, "", `{"project":"proj"}`)
	fx.srv.ghRunner = gh
	if w.Code != http.StatusOK {
		t.Fatalf("merge enqueue status=%d body=%s", w.Code, w.Body.String())
	}
}

func (fx *userAPICoverFixture) startHangCheck(t *testing.T, member string) {
	t.Helper()
	w := userAPIReq(t, fx.srv, http.MethodPost, "/api/user/v1/prs/acme/app/1/checks", member, "", `{"project":"proj"}`)
	if w.Code != http.StatusOK {
		t.Fatalf("hang check start status=%d body=%s", w.Code, w.Body.String())
	}
	fx.hangCheckID = userAPICoverField(t, w, "id")
	if fx.hangCheckID == "" {
		var run struct {
			ID string `json:"id"`
		}
		_ = json.Unmarshal(w.Body.Bytes(), &run)
		fx.hangCheckID = run.ID
	}
	if fx.hangCheckID == "" {
		list := fx.srv.bot.PRChecks().Store().List(func(r checks.Run) bool { return r.Project == "proj" && !r.Status.Ended() })
		if len(list) == 0 {
			t.Fatalf("no running check after start: %s", w.Body.String())
		}
		fx.hangCheckID = list[0].ID
	}
}

func (fx *userAPICoverFixture) startConflictJob(t *testing.T, member string) string {
	t.Helper()
	w := userAPIReq(t, fx.srv, http.MethodPost, "/api/user/v1/projects/proj/commits/cherrypick", member, "",
		`{"target":"staging","shas":["`+fx.conflictSHA+`"]}`)
	if w.Code != http.StatusOK {
		t.Fatalf("conflict pick status=%d body=%s", w.Code, w.Body.String())
	}
	id := userAPICoverField(t, w, "jobId")
	if id == "" {
		t.Fatalf("conflict pick missing jobId: %s", w.Body.String())
	}
	return id
}

func (fx *userAPICoverFixture) waitQuickReview(t *testing.T) {
	t.Helper()
	deadline := time.Now().Add(8 * time.Second)
	for time.Now().Before(deadline) {
		q := fx.srv.bot.QuickReviewFor("proj", "acme", "app", 1)
		if !q.Running && len(q.Review.Findings) > 0 {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	q := fx.srv.bot.QuickReviewFor("proj", "acme", "app", 1)
	t.Fatalf("quick review produced no findings: running=%v error=%q findings=%d", q.Running, q.Error, len(q.Review.Findings))
}

func stubUserAPICoverTickets(t *testing.T, srv *Server) {
	t.Helper()
	issue := map[string]any{
		"id": "1", "identifier": "ENG-1", "title": "Lin fixture",
		"url": "https://linear.app/x/issue/ENG-1", "description": "d",
		"state": map[string]string{"name": "Todo"},
		"team":  map[string]string{"key": "ENG"},
	}
	srv.linearNew = func(apiKey string) *linear.Client {
		c := linear.New(apiKey)
		c.HTTP = &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
			payload := map[string]any{
				"data": map[string]any{
					"issues": map[string]any{"nodes": []map[string]any{issue}},
					"issue":  issue,
				},
			}
			raw, _ := json.Marshal(payload)
			return &http.Response{
				StatusCode: http.StatusOK,
				Body:       io.NopCloser(strings.NewReader(string(raw))),
				Header:     make(http.Header),
			}, nil
		})}
		return c
	}
	task := map[string]any{
		"id": "abc", "custom_id": "DEV-1", "name": "One", "url": "https://app.clickup.com/t/abc",
		"status": map[string]string{"status": "open"}, "markdown_description": "task text",
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/api/v2/list/155/task", func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"tasks": []any{task}})
	})
	mux.HandleFunc("/api/v2/task/", func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(task)
	})
	api := httptest.NewServer(mux)
	t.Cleanup(api.Close)
	srv.clickupNew = func(key string) *clickup.Client {
		c := clickup.New(key)
		c.Base, c.HTTP = api.URL, api.Client()
		return c
	}
}

func stubUserAPICoverSentry(t *testing.T, srv *Server) {
	t.Helper()
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.Contains(r.URL.Path, "/events/latest") {
			_, _ = io.WriteString(w, `{"dateCreated":"2026-08-01T00:00:00Z","entries":[]}`)
			return
		}
		_, _ = io.WriteString(w, `{"id":"9","shortId":"APP-1A","title":"boom","count":"1","project":{"slug":"web"}}`)
	}))
	t.Cleanup(api.Close)
	srv.sentryNew = func(token, org, project, _ string) *sentrycli.Client {
		c := sentrycli.New(token, org, project, "https://sentry.test")
		c.HTTP = &http.Client{Transport: sentryRewrite{base: api.URL}}
		return c
	}
}

func stubUserAPICoverGH(t *testing.T, srv *Server, repo, sha string) {
	t.Helper()
	srv.ghRunner = func(_ context.Context, dir, name string, args ...string) ([]byte, error) {
		if name == "gh" {
			joined := strings.Join(args, " ")
			switch {
			case strings.HasPrefix(joined, "issue list"), strings.HasPrefix(joined, "pr list"):
				return []byte("[]"), nil
			case strings.HasPrefix(joined, "issue view"):
				return []byte(`{"number":1,"title":"t","body":"## Breakdown\n<!-- grokwork:tasklist -->\n- [ ] Add OIDC callback\n","state":"OPEN","url":"https://github.com/acme/app/issues/1","labels":[{"name":"plan"}],"comments":[]}`), nil
			case strings.Contains(joined, "issue create"):
				return []byte("https://github.com/acme/app/issues/7\n"), nil
			case strings.Contains(joined, "issue comment"), strings.Contains(joined, "issue close"), strings.Contains(joined, "pr comment"), strings.Contains(joined, "pr close"):
				return []byte("ok"), nil
			case strings.Contains(joined, "graphql"):
				return []byte(`{"data":{"repository":{"pullRequest":{"reviewThreads":{"nodes":[{"isResolved":false,"path":"README","line":1,"comments":{"nodes":[{"body":"please handle nil","url":"https://github.com/c","author":{"login":"rev"}}]}}]}}}}}`), nil
			case strings.HasPrefix(joined, "pr view"):
				return []byte(`{"number":1,"title":"t","body":"b","state":"OPEN","url":"https://github.com/acme/app/pull/1","headRefOid":"` + sha + `","headRefName":"feat","baseRefName":"main","mergeable":"CONFLICTING","mergeStateStatus":"DIRTY","author":{"login":"z"},"comments":[]}`), nil
			case strings.HasPrefix(joined, "pr diff"):
				return []byte("diff --git a/README b/README\n--- a/README\n+++ b/README\n@@ -1 +1 @@\n-a\n+b\n"), nil
			case strings.Contains(joined, "pr checks"):
				return []byte(`[{"name":"ci","state":"FAILURE","bucket":"fail"}]`), nil
			case strings.HasPrefix(joined, "workflow list"):
				return []byte(`[{"id":11,"name":"CI","path":".github/workflows/ci.yml","state":"active"}]`), nil
			case strings.HasPrefix(joined, "run list"):
				return []byte(`[{"databaseId":1,"number":1,"attempt":1,"displayTitle":"CI","workflowName":"CI","workflowDatabaseId":11,"headBranch":"main","headSha":"` + sha + `","event":"push","status":"completed","conclusion":"success","url":"https://github.com/acme/app/actions/runs/1","createdAt":"2026-08-01T12:00:00Z","updatedAt":"2026-08-01T12:05:00Z"}]`), nil
			case strings.HasPrefix(joined, "run view"):
				return []byte(`{"attempt":1,"displayTitle":"CI","workflowName":"CI","headBranch":"main","headSha":"` + sha + `","event":"push","status":"completed","conclusion":"success","url":"https://github.com/acme/app/actions/runs/1","createdAt":"2026-08-01T12:00:00Z","updatedAt":"2026-08-01T12:05:00Z","jobs":[]}`), nil
			case strings.Contains(joined, "workflow run"):
				return nil, nil
			}
			return []byte("{}"), nil
		}
		cmd := exec.Command(name, args...)
		if dir != "" {
			cmd.Dir = dir
		} else {
			cmd.Dir = repo
		}
		return cmd.Output()
	}
}

func userAPICoverGCS(_ context.Context, _ string, _ []string, _ string, args ...string) ([]byte, error) {
	joined := strings.Join(args, " ")
	switch {
	case strings.HasPrefix(joined, "storage objects describe"):
		return []byte(`{"name":"pre/report.pdf","size":"11","contentType":"application/pdf"}`), nil
	case strings.HasPrefix(joined, "storage cp"):
		return nil, os.WriteFile(args[len(args)-1], []byte("PDF-CONTENT"), 0o600)
	case strings.HasPrefix(joined, "storage rm"):
		return nil, nil
	}
	return []byte("[]"), nil
}

func writeUserAPICoverGrok(t *testing.T, hold string) string {
	t.Helper()
	dir := t.TempDir()
	path := filepath.Join(dir, "fake-grok")
	script := `#!/bin/sh
fmt=streaming-json
prompt=
prev=
for a in "$@"; do
  if [ "$prev" = "--output-format" ]; then
    fmt=$a
  fi
  if [ "$prev" = "--prompt-file" ]; then
    prompt=$a
  fi
  prev=$a
done
if [ -e '` + hold + `' ] && [ -n "$prompt" ] && grep -q hold "$prompt"; then
  : >'` + hold + `.started'
  while [ -e '` + hold + `' ]; do sleep 0.02; done
fi
review='{"summary":"looks fine","findings":[{"severity":"low","title":"nit","file":"README","detail":"n"}]}'
escaped=$(printf '%s' "$review" | sed 's/"/\\"/g')
if [ "$fmt" = "json" ]; then
  printf '%s\n' "{\"text\":\"$escaped\",\"sessionId\":\"sess-cover\",\"num_turns\":1}"
  exit 0
fi
printf '%s\n' "{\"type\":\"text\",\"data\":\"$escaped\"}"
printf '%s\n' '{"type":"end","sessionId":"sess-cover","stopReason":"EndTurn","num_turns":1}'
`
	if err := os.WriteFile(path, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	return path
}

func userAPICoverFill(path, body string, repl map[string]string) (string, string) {
	keys := make([]string, 0, len(repl))
	for k := range repl {
		keys = append(keys, k)
	}
	slices.SortFunc(keys, func(a, b string) int { return cmp.Compare(len(b), len(a)) })
	for _, k := range keys {
		path = strings.ReplaceAll(path, k, repl[k])
		body = strings.ReplaceAll(body, k, repl[k])
	}
	return path, body
}

func userAPICoverField(t *testing.T, w *httptest.ResponseRecorder, key string) string {
	t.Helper()
	var raw map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &raw); err != nil {
		return ""
	}
	s, _ := raw[key].(string)
	return s
}

func userAPICoverRev(t *testing.T, fx *userAPICoverFixture, name string) string {
	t.Helper()
	n, err := fx.srv.bot.Memory().Get("proj", name)
	if err != nil {
		trash, terr := fx.srv.bot.Memory().ListTrash("proj")
		if terr != nil {
			t.Fatal(terr)
		}
		for _, item := range trash {
			if item.Name == name {
				n = item
				err = nil
				break
			}
		}
		if err != nil {
			t.Fatal(err)
		}
	}
	return strings.TrimSpace(strings.ReplaceAll(jsonNumber(n.Revision), " ", ""))
}

func jsonNumber(n int64) string {
	b, _ := json.Marshal(n)
	return string(b)
}

func assertUserAPICovered(t *testing.T, w *httptest.ResponseRecorder, key, want string) {
	t.Helper()
	code, body := w.Code, w.Body.String()
	if code == http.StatusUnauthorized {
		t.Errorf("%s bearer rejected: %s", key, body)
		return
	}
	if code >= 500 {
		t.Errorf("%s server error status=%d body=%s", key, code, body)
		return
	}
	if strings.Contains(body, "404 page not found") {
		t.Errorf("%s route missing: status=%d body=%s", key, code, body)
		return
	}
	switch want {
	case userAPICoverOK:
		if code < 200 || code > 299 {
			t.Errorf("%s status=%d want success body=%s", key, code, body)
			return
		}
	case userAPICoverGate:
		if code != http.StatusForbidden && code != http.StatusNotFound {
			t.Errorf("%s status=%d want gate body=%s", key, code, body)
			return
		}
	default:
		t.Errorf("%s unknown want %q", key, want)
		return
	}
	trim := strings.TrimSpace(body)
	if strings.HasPrefix(trim, "{") || strings.HasPrefix(trim, "[") {
		var raw any
		if err := json.Unmarshal([]byte(body), &raw); err != nil {
			t.Errorf("%s JSON: %v body=%s", key, err, body)
		}
		return
	}
	if want == userAPICoverOK && code == http.StatusOK {
		return
	}
	t.Errorf("%s non-JSON status=%d body=%s", key, code, body)
}
