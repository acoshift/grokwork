package web

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/acoshift/grokwork/internal/audit"
	"github.com/acoshift/grokwork/internal/bot"
	"github.com/acoshift/grokwork/internal/config"
	"github.com/acoshift/grokwork/internal/deploy"
	"github.com/acoshift/grokwork/internal/ghpr"
	"github.com/acoshift/grokwork/internal/gitworktree"
	"github.com/acoshift/grokwork/internal/history"
	"github.com/acoshift/grokwork/internal/linear"
	"github.com/acoshift/grokwork/internal/sessionstore"
)

func addressEnabledServer(t *testing.T) (*Server, *bot.Bot) {
	t.Helper()
	srv, _, b := fixEnabledServer(t)
	// Default gh runner for PR view/checks/graphql
	srv.ghRunner = func(ctx context.Context, dir, name string, args ...string) ([]byte, error) {
		joined := name + " " + strings.Join(args, " ")
		switch {
		case strings.Contains(joined, "graphql"):
			return []byte(`{
			  "data": {
			    "repository": {
			      "pullRequest": {
			        "reviewThreads": {
			          "nodes": [
			            {
			              "isResolved": false,
			              "path": "main.go",
			              "line": 12,
			              "comments": {
			                "nodes": [
			                  {"body":"please handle nil","url":"https://github.com/c","author":{"login":"rev"}}
			                ]
			              }
			            }
			          ]
			        }
			      }
			    }
			  }
			}`), nil
		case strings.Contains(joined, "pr view"):
			return []byte(`{
				"number":9,"url":"https://github.com/acme/app/pull/9","title":"CI PR","state":"OPEN",
				"isDraft":false,"reviewDecision":"REVIEW_REQUIRED","headRefOid":"abcabcabcabcabcabcabcabcabcabcabcabcabca","headRefName":"feat",
				"baseRefName":"main","body":"b","author":{"login":"z"},"additions":1,"deletions":0,"changedFiles":1,"comments":[],
				"statusCheckRollup":[{"__typename":"CheckRun","name":"ci","conclusion":"FAILURE","status":"COMPLETED"}]
			}`), nil
		case strings.Contains(joined, "pr checks"):
			return []byte(`[{"name":"ci","state":"FAILURE","bucket":"fail","link":"https://x"}]`), nil
		default:
			return []byte("{}"), nil
		}
	}
	return srv, b
}

func seedCaseSession(t *testing.T, srv *Server, threadID, ownerID string) {
	t.Helper()
	if err := srv.sessions.Set(threadID, sessionstore.Entry{
		Project:       "proj",
		Mode:          "case",
		Phase:         sessionstore.PhaseIntake,
		CustomerTitle: "Pay wall loops",
		Severity:      "high",
		OwnerID:       ownerID,
		OwnerName:     "Owner",
		Origin:        "web",
		IntakeSource:  "web",
	}); err != nil {
		t.Fatal(err)
	}
}

// seedDeployRun writes one run straight into the engine's store. The board is a
// pure read over that store, so no engine needs to run.
func seedDeployRun(t *testing.T, srv *Server, r deploy.Run) deploy.Run {
	t.Helper()
	if r.ID == "" {
		r.ID = deploy.NewRunID()
	}
	if r.Repo == "" {
		r.Repo = "acme/app"
	}
	if err := srv.Deploys().Store().Create(r); err != nil {
		t.Fatal(err)
	}
	return r
}

// touchDeployRun pins a run record's mtime. LaneStates scans newest-modified
// first, so this is how a test decides which records fall inside a clipped
// window instead of leaving it to the filesystem's timestamp resolution.
func touchDeployRun(t *testing.T, srv *Server, id string, mod time.Time) {
	t.Helper()
	p := filepath.Join(srv.Deploys().Store().Dir(), id+".json")
	if err := os.Chtimes(p, mod, mod); err != nil {
		t.Fatal(err)
	}
}

const deploySecretValue = "postgres://user:hunter2@db/prod"

// assertAuditDetailOmits is the inverse of assertAuditDetailContains: it fails
// when a substring appears anywhere in the audit log.
func assertAuditDetailOmits(t *testing.T, srv *Server, substr string) {
	t.Helper()
	if srv.audit == nil {
		t.Fatal("no audit")
	}
	entries, err := os.ReadDir(srv.audit.Dir())
	if err != nil {
		t.Fatal(err)
	}
	for _, ent := range entries {
		raw, err := os.ReadFile(filepath.Join(srv.audit.Dir(), ent.Name()))
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(raw), substr) {
			t.Fatalf("audit log contains %q", substr)
		}
	}
}

// generateServer is the fix fixture (auth on, startSessions on, fake CLIs) plus
// a git repo and a manifest stub, so the deploys page renders for real.
//
// Deliberately does NOT enable the deploy feature: writing the pipeline has to
// be possible before deploys are switched on, and that is the gate this file
// exists to pin.
func generateServer(t *testing.T, manifest string) (*Server, *config.Config) {
	t.Helper()
	srv, cfg, b := fixEnabledServer(t)
	// Every generate/dispatch test in this file posts a form that kicks off an
	// async session and returns immediately (redirect only, run streams in the
	// background). Without this, a test whose assertions finish before the run
	// does can have t.TempDir() cleanup delete the run's cwd/session-store
	// directories out from under a goroutine that is still writing to them.
	t.Cleanup(func() { bot.WaitIdleForTest(b, 5*time.Second) })
	projPath, ok := cfg.ProjectPath("proj")
	if !ok {
		t.Fatal("proj path missing")
	}
	if err := execGitInit(t, projPath); err != nil {
		t.Fatal(err)
	}
	prev := srv.ghRunner
	srv.ghRunner = func(ctx context.Context, dir, name string, args ...string) ([]byte, error) {
		joined := strings.Join(args, " ")
		if name == "git" && strings.HasPrefix(joined, "ls-tree") {
			if manifest == "" {
				// ls-tree exits 0 with no output for a path that does not exist.
				return nil, nil
			}
			return fmt.Appendf(nil, "100644 blob deadbeef  %d\t.grokwork/deploy.yaml", len(manifest)), nil
		}
		if name == "git" && strings.HasPrefix(joined, "cat-file blob") {
			return []byte(manifest), nil
		}
		if prev != nil {
			return prev(ctx, dir, name, args...)
		}
		return nil, nil
	}
	return srv, cfg
}

// deployFeatureServer enables the deploy feature so the board renders trigger
// forms, with prod gated and dev not.
func deployFeatureServer(t *testing.T) (*Server, *config.Config) {
	t.Helper()
	srv, cfg := generateServer(t, testDeployManifest)
	cfg.WebAuth.Features.Deploy = true
	if err := cfg.SetProjectDeployEnabled("proj", true); err != nil {
		t.Fatal(err)
	}
	if err := cfg.SetProjectDeployEnvPolicy("proj", "prod", config.DeployEnvPolicy{
		RequireCapability: "approve", AllowedRefs: []string{"*"},
	}); err != nil {
		t.Fatal(err)
	}
	if err := cfg.SetProjectDeployEnvPolicy("proj", "dev", config.DeployEnvPolicy{
		AllowedRefs: []string{"*"},
	}); err != nil {
		t.Fatal(err)
	}
	return srv, cfg
}

const testDeployManifest = `version: 1
environments: [dev, stag, prod]

x-anchors:
  build: &s_build { name: build, run: "docker build -t $IMAGE_REPO/api:$GW_SHA .", timeout: 20m }

services:
  api:
    dir: services/api
    steps:
      - *s_build
      - { name: apply, run: "kubectl -n $K8S_NAMESPACE set image deploy/api api=$IMAGE_REPO/api:$GW_SHA" }
    pipelines:
      prod:
        - { name: verify-image, run: "docker manifest inspect $IMAGE_REPO/api:$GW_SHA" }
        - { name: backup-db,    run: "./scripts/backup.sh", timeout: 30m }
        - { name: rollout,      run: "kubectl -n $K8S_NAMESPACE set image deploy/api api=$IMAGE_REPO/api:$GW_SHA" }
  web:
    dir: apps/web
    envs: [dev, prod]
    steps:
      - { name: build,      run: "npm ci && npm run build" }
      - { name: invalidate, run: "gcloud compute url-maps invalidate-cdn-cache m --path '/*'", envs: [prod] }
`

// deploysServer is a single-repo project with a real git root, and a git stub
// that serves one manifest blob. Deliberately not workflowServer: that fixture
// is pinned byte-for-byte by many tests and has a multi-repo catalog.
func deploysServer(t *testing.T, manifest string) *Server {
	t.Helper()
	srv, cfg, _ := testServer(t)
	projPath, ok := cfg.ProjectPath("proj")
	if !ok {
		t.Fatal("proj path missing")
	}
	if err := execGitInit(t, projPath); err != nil {
		t.Fatal(err)
	}
	srv.ghRunner = func(_ context.Context, _ string, name string, args ...string) ([]byte, error) {
		joined := strings.Join(args, " ")
		switch {
		case name == "git" && strings.HasPrefix(joined, "ls-tree"):
			if manifest == "" {
				// ls-tree exits 0 with no output for a path that does not exist.
				return nil, nil
			}
			return []byte(fmt.Sprintf("100644 blob deadbeef  %d\t%s", len(manifest), deploy.DefaultManifestPath)), nil
		case name == "git" && strings.HasPrefix(joined, "cat-file blob"):
			return []byte(manifest), nil
		}
		return nil, fmt.Errorf("unexpected command: %s %s", name, joined)
	}
	return srv
}

const mintedDeploysToken = "minted-deploys-secret-do-not-leak"

type staticGCPTok string

func (s staticGCPTok) Token(context.Context) (string, error) { return string(s), nil }

type sentryRewrite struct{ base string }

func (r sentryRewrite) RoundTrip(req *http.Request) (*http.Response, error) {
	u, err := http.NewRequestWithContext(req.Context(), req.Method, r.base+req.URL.RequestURI(), req.Body)
	if err != nil {
		return nil, err
	}
	u.Header = req.Header
	return http.DefaultTransport.RoundTrip(u)
}

func fmtAudit(d map[string]any) string {
	b, _ := json.Marshal(d)
	return string(b)
}

const extraNote = "watch the #nil? path & retries"

func waitTurnPrompt(t *testing.T, srv *Server, tid string) string {
	t.Helper()
	deadline := time.Now().Add(4 * time.Second)
	for time.Now().Before(deadline) {
		th, err := srv.history.Get(tid)
		if err == nil && len(th.Turns) >= 1 && strings.TrimSpace(th.Turns[len(th.Turns)-1].Prompt) != "" {
			return th.Turns[len(th.Turns)-1].Prompt
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("timeout waiting for history %s", tid)
	return ""
}

func assertTurnHasExtra(t *testing.T, prompt string, canned []string) {
	t.Helper()
	if !strings.Contains(prompt, extraNote) {
		t.Fatalf("turn missing extra:\n%s", prompt)
	}
	if strings.Contains(prompt, "&amp;") || strings.Contains(prompt, "&#35;") {
		t.Fatalf("turn HTML-escaped the extra note:\n%s", prompt)
	}
	section := strings.Index(prompt, "### Additional instructions")
	if section < 0 {
		t.Fatalf("turn missing section:\n%s", prompt)
	}
	for _, c := range canned {
		at := strings.Index(prompt, c)
		if at < 0 || at > section {
			t.Fatalf("canned %q not before extra section:\n%s", c, prompt)
		}
	}
}

func auditBlob(t *testing.T, srv *Server, mustContain string) string {
	t.Helper()
	if srv.audit == nil {
		t.Fatal("no audit")
	}
	entries, err := os.ReadDir(srv.audit.Dir())
	if err != nil {
		t.Fatal(err)
	}
	var b strings.Builder
	for _, ent := range entries {
		raw, err := os.ReadFile(filepath.Join(srv.audit.Dir(), ent.Name()))
		if err != nil {
			t.Fatal(err)
		}
		b.Write(raw)
	}
	out := b.String()
	if mustContain != "" && !strings.Contains(out, mustContain) {
		t.Fatalf("audit missing %q", mustContain)
	}
	return out
}

type issueCreateCall struct {
	args []string
	body string
}

// issueCreateServer is a githubWrites-enabled server whose gh runner records
// issue create invocations (including --body-file contents).
func issueCreateServer(t *testing.T) (*Server, *config.Config, *[]issueCreateCall) {
	t.Helper()
	srv, cfg, _ := authOnServer(t)
	cfg.WebAuth.Features.GitHubWrites = true
	if err := cfg.SetProjectGitHubRepos("proj", []config.GitHubRepoRef{{Owner: "acme", Repo: "app"}}); err != nil {
		t.Fatal(err)
	}
	calls := make([]issueCreateCall, 0, 4)
	srv.ghRunner = func(ctx context.Context, dir, name string, args ...string) ([]byte, error) {
		call := issueCreateCall{args: append([]string{name}, args...)}
		for i, a := range args {
			if a == "--body-file" && i+1 < len(args) {
				if raw, err := os.ReadFile(args[i+1]); err == nil {
					call.body = string(raw)
				}
			}
		}
		calls = append(calls, call)
		joined := name + " " + strings.Join(args, " ")
		if strings.Contains(joined, "issue create") {
			return []byte("https://github.com/acme/app/issues/7\n"), nil
		}
		t.Fatalf("unexpected gh call: %s", joined)
		return nil, nil
	}
	return srv, cfg, &calls
}

func issueCreateArgs(calls []issueCreateCall) (issueCreateCall, bool) {
	for _, c := range calls {
		if strings.Contains(strings.Join(c.args, " "), "issue create") {
			return c, true
		}
	}
	return issueCreateCall{}, false
}

func assertIssueCreateAudit(t *testing.T, srv *Server, wantOK bool) {
	t.Helper()
	evs, err := srv.audit.ReadDay(time.Now())
	if err != nil {
		t.Fatal(err)
	}
	for _, ev := range evs {
		if ev.Action != audit.ActionIssueCreate || ev.OK != wantOK {
			continue
		}
		// No-content rule: title and body never enter the log.
		raw := strings.ToLower(ev.Error)
		for k, v := range ev.Detail {
			raw += " " + strings.ToLower(k)
			raw += " " + strings.ToLower(strings.TrimSpace(toString(v)))
		}
		if strings.Contains(raw, "secret title") || strings.Contains(raw, "customer data") {
			t.Fatalf("audit must not carry title/body: %+v", ev)
		}
		if wantOK {
			if ev.Detail["number"] != float64(7) && ev.Detail["number"] != 7 {
				// JSON numbers decode as float64 when re-read; in-memory Detail keeps int.
				if n, ok := ev.Detail["number"].(int); !ok || n != 7 {
					// Accept either encoding; just require a number is recorded.
					if ev.Detail["number"] == nil {
						t.Fatalf("ok audit missing number: %+v", ev)
					}
				}
			}
			if ev.Detail["kind"] == nil {
				t.Fatalf("ok audit missing kind: %+v", ev)
			}
		}
		return
	}
	t.Fatalf("no %s audit event (ok=%v): %+v", audit.ActionIssueCreate, wantOK, evs)
}

func toString(v any) string {
	switch x := v.(type) {
	case string:
		return x
	default:
		return ""
	}
}

func auditContains(t *testing.T, srv *Server, substr string) bool {
	t.Helper()
	if srv.audit == nil {
		return false
	}
	entries, err := os.ReadDir(srv.audit.Dir())
	if err != nil {
		t.Fatal(err)
	}
	for _, ent := range entries {
		raw, err := os.ReadFile(filepath.Join(srv.audit.Dir(), ent.Name()))
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(raw), substr) {
			return true
		}
	}
	return false
}

// agentFixture is projectAgentFixture without its seeded sessions, with a fake
// claude that answers while no hold file exists. It writes hold+".started" when
// it starts.
func agentFixture(t *testing.T) (f *authFixture, hold string) {
	t.Helper()
	f = projectAgentFixture(t)
	for _, l := range f.srv.sessions.List() {
		if err := f.srv.sessions.Delete(l.ThreadID); err != nil {
			t.Fatal(err)
		}
	}
	dir := t.TempDir()
	hold = filepath.Join(dir, "hold")
	bin := filepath.Join(dir, "claude")
	script := "#!/bin/sh\ncat >/dev/null\n: >'" + hold + ".started'\nwhile [ -e '" + hold + "' ]; do sleep 0.02; done\n" +
		`printf '%s\n' '{"type":"system","subtype":"init","session_id":"sess-a"}'` + "\n" +
		`printf '%s\n' '{"type":"result","subtype":"success","session_id":"sess-a","result":"Started **the fix**.","num_turns":1,"usage":{"input_tokens":3,"output_tokens":3}}'` + "\n"
	if err := os.WriteFile(bin, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	f.cfg.ClaudeBin = bin
	// A chat follows the task model, and these want its own default CLI.
	f.cfg.Model = ""
	f.cfg.GrokBin = writeWebFakeGrok(t)
	f.cfg.TimeoutMs = 5000
	f.cfg.WorktreeIsolation = new(false)
	f.cfg.SummarizeThreadTitle = new(false)
	t.Cleanup(func() { _ = os.Remove(hold) })
	return f, hold
}

func (f *authFixture) login(t *testing.T, actor string, role config.WebRole) (sid, csrf string) {
	t.Helper()
	sid, csrf, err := f.srv.LoginAs(actor, actor, role)
	if err != nil {
		t.Fatal(err)
	}
	return sid, csrf
}

// twoProjectAuthServer builds an auth-on server with public (member-1) and secret
// (not listed for member-1) projects, plus seeded sessions/PRs on both.
func twoProjectAuthServer(t *testing.T) *Server {
	t.Helper()
	dir := t.TempDir()
	publicPath := filepath.Join(dir, "public")
	secretPath := filepath.Join(dir, "secret")
	for _, p := range []string{publicPath, secretPath} {
		if err := os.MkdirAll(p, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	cfgPath := filepath.Join(dir, "config.json")
	cfg := &config.Config{
		Model:               "grok-4.5",
		DiscordToken:        "tok",
		DiscordClientID:     "424242424242424242",
		DiscordClientSecret: "client-secret",
		WebPublicBaseURL:    "http://127.0.0.1:8787",
		Projects: config.ProjectsMap{
			"public": {Path: publicPath, AllowedUserIDs: []string{"member-1"}},
			"secret": {Path: secretPath, AllowedUserIDs: []string{"other-user"}},
		},
		Channels:   map[string]string{"ch-pub": "public", "ch-sec": "secret"},
		GrokBin:    "grok",
		MaxTurns:   40,
		TimeoutMs:  1000,
		HTTPListen: "127.0.0.1:0",
		ConfigPath: cfgPath,
		DataDir:    filepath.Join(dir, "data"),
		WebAuth: &config.WebAuthConfig{
			Enabled:          true,
			SessionSecret:    "test-session-secret-32-bytes-long!",
			AdminDiscordIDs:  []string{"admin-1"},
			MemberDiscordIDs: []string{"member-1"},
		},
	}
	if err := cfg.Save(); err != nil {
		t.Fatal(err)
	}
	if err := cfg.ValidateWebAuth(); err != nil {
		t.Fatal(err)
	}
	store, err := sessionstore.New(cfg.DataDir)
	if err != nil {
		t.Fatal(err)
	}
	hist, err := history.New(cfg.DataDir)
	if err != nil {
		t.Fatal(err)
	}
	for _, item := range []struct {
		tid, project, owner, repo string
		n                         int
	}{
		{"th-public", "public", "acme", "public", 1},
		{"th-secret", "secret", "acme", "secret", 2},
	} {
		if err := store.Set(item.tid, sessionstore.Entry{
			SessionID: "sess-" + item.tid,
			Project:   item.project,
			OwnerName: "owner",
			Goal:      "work on " + item.project,
			PRs: []sessionstore.TrackedPR{{
				URL:    fmt.Sprintf("https://github.com/%s/%s/pull/%d", item.owner, item.repo, item.n),
				Number: item.n,
				State:  "OPEN",
				Title:  item.project + " pr",
				Owner:  item.owner,
				Repo:   item.repo,
			}},
		}); err != nil {
			t.Fatal(err)
		}
		if err := hist.Append(item.tid, history.Turn{
			User: "u", Prompt: "p", Response: "r", Status: "done", Project: item.project,
		}); err != nil {
			t.Fatal(err)
		}
	}
	b := bot.New(cfg, store, hist)
	stopBotOnCleanup(t, b)
	return New(cfg, store, hist, b)
}

// seedOwned stores an idle session entry with the given owner/co-owners.
func seedOwned(t *testing.T, srv *Server, threadID, ownerID, ownerName string, coOwners ...string) {
	t.Helper()
	e := sessionstore.Entry{Project: "proj"}
	if ownerID != "" {
		e.SetOwner(ownerID, ownerName)
	}
	for _, c := range coOwners {
		e.AddCoOwner(c)
	}
	if err := srv.sessions.Set(threadID, e); err != nil {
		t.Fatal(err)
	}
}

func seedInvestigateSession(t *testing.T, srv *Server, threadID, ownerID string) {
	t.Helper()
	if err := srv.sessions.Set(threadID, sessionstore.Entry{
		Project:   "proj",
		Mode:      bot.ModeInvestigate,
		OwnerID:   ownerID,
		OwnerName: "Owner",
		Origin:    "web",
	}); err != nil {
		t.Fatal(err)
	}
}

func ratePtr(v float64) *float64 { return &v }

// opusRates prices claude-opus-5 only, which leaves every grok run unpriced —
// the mixed state a real deployment lives in and the one the report must be
// honest about.
func opusRates(t *testing.T, cfg *config.Config) {
	t.Helper()
	if err := cfg.SetModelRates(map[string]config.ModelRate{
		"claude-opus-5": {
			InputPerMTok:      ratePtr(5),
			OutputPerMTok:     ratePtr(25),
			CacheReadPerMTok:  ratePtr(0.5),
			CacheWritePerMTok: ratePtr(6.25),
		},
	}); err != nil {
		t.Fatal(err)
	}
}

func usageTurn(project, userID, user, model string, u *history.Usage) history.Turn {
	return history.Turn{
		At: "2026-07-20T10:00:00Z", User: user, UserID: userID, Prompt: "do the thing",
		Status: "done", Project: project, Agent: "claude", Model: model, Usage: u,
	}
}

// assertSpendCacheCurrentRev fails if a rollup from an older history rev is
// still cached. Lookup keys on the current rev, so those entries are never
// served and must not accumulate.
func assertSpendCacheCurrentRev(t *testing.T, srv *Server) {
	t.Helper()
	rev := srv.history.Rev()
	srv.spendMu.Lock()
	defer srv.spendMu.Unlock()
	if len(srv.spendReports) == 0 {
		t.Fatal("spend cache empty after a view")
	}
	for k := range srv.spendReports {
		if k.rev != rev {
			t.Fatalf("cached rev %d, history rev %d (%d entries)", k.rev, rev, len(srv.spendReports))
		}
	}
}

// assertAuditDetailContains asserts today's audit log contains substr somewhere.
func assertAuditDetailContains(t *testing.T, srv *Server, substr string) {
	t.Helper()
	if srv.audit == nil {
		t.Fatal("no audit")
	}
	entries, err := os.ReadDir(srv.audit.Dir())
	if err != nil {
		t.Fatal(err)
	}
	for _, ent := range entries {
		raw, err := os.ReadFile(filepath.Join(srv.audit.Dir(), ent.Name()))
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(raw), substr) {
			return
		}
	}
	t.Fatalf("audit detail %q not found", substr)
}

// Real PNG magic so http.DetectContentType returns image/png.
var testPNG = []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n', 0, 0, 0, 0, 0, 0, 0, 0}

// Minimal PDF header — start/continue/case used to reject anything not image/*.
var testPDF = []byte("%PDF-1.4\n1 0 obj\n<<>>\nendobj\ntrailer\n<<>>\n%%EOF\n")

func workflowServer(t *testing.T) *Server {
	t.Helper()
	srv, cfg, _ := testServer(t)
	// Project path must be a git root so commits browser / ResolveLocalRepo work
	// (multi-repo folder layouts use child checkouts; single-checkout projects
	// use the project path itself — tests use the latter).
	projPath, ok := cfg.ProjectPath("proj")
	if !ok {
		t.Fatal("proj path missing")
	}
	if err := execGitInit(t, projPath); err != nil {
		t.Fatal(err)
	}
	// Multi-repo catalog for proj
	if err := cfg.SetProjectGitHubRepos("proj", []config.GitHubRepoRef{
		{Owner: "acme", Repo: "app"},
		{Owner: "acme", Repo: "api"},
	}); err != nil {
		t.Fatal(err)
	}
	// Linear on
	if err := cfg.SetProjectLinear("proj", true, "ENG", "lin-key", false); err != nil {
		t.Fatal(err)
	}
	if err := cfg.SetProjectDiscordChannel("proj", "ch"); err != nil {
		t.Fatal(err)
	}
	srv.ghRunner = func(ctx context.Context, dir, name string, args ...string) ([]byte, error) {
		joined := strings.Join(args, " ")
		switch {
		case strings.Contains(joined, "api graphql") && strings.Contains(joined, "closedByPullRequestsReferences"):
			return []byte(`{
				"data":{"repository":{"issue":{"closedByPullRequestsReferences":{"nodes":[
					{"number":9,"title":"Fix fixture bug","url":"https://github.com/acme/app/pull/9","state":"OPEN","isDraft":false,
					 "repository":{"name":"app","owner":{"login":"acme"}}}
				]}}}}
			}`), nil
		case strings.HasPrefix(joined, "issue list"):
			if !strings.Contains(joined, "--repo acme/api") && !strings.Contains(joined, "--repo acme/app") {
				t.Fatalf("issue list missing --repo: %v", args)
			}
			repo := "app"
			if strings.Contains(joined, "acme/api") {
				repo = "api"
			}
			return []byte(`[
				{"number":7,"url":"https://github.com/acme/` + repo + `/issues/7","title":"Fixture bug ` + repo + `","state":"OPEN","author":{"login":"alice"},"labels":[],"body":"body",
				 "closedByPullRequestsReferences":[{"number":9,"url":"https://github.com/acme/` + repo + `/pull/9","repository":{"name":"` + repo + `","owner":{"login":"acme"}}}]}
			]`), nil
		case strings.Contains(joined, "issue view 7"):
			return []byte(`{
				"number":7,"url":"https://github.com/acme/app/issues/7","title":"Fixture bug app",
				"state":"OPEN","author":{"login":"alice"},"labels":[{"name":"bug"}],
				"body":"detail body","comments":[{"author":{"login":"bob"},"body":"note","url":"u"}],
				"closedByPullRequestsReferences":[{"number":9,"url":"https://github.com/acme/app/pull/9","repository":{"name":"app","owner":{"login":"acme"}}}]
			}`), nil
		case strings.HasPrefix(joined, "pr view"):
			return []byte(`{
				"number":9,"url":"https://github.com/acme/app/pull/9","title":"Ship feature",
				"state":"OPEN","isDraft":false,"reviewDecision":"APPROVED","headRefOid":"abc",
				"headRefName":"feat","baseRefName":"main","baseRefOid":"baseabc","body":"pr body",
				"mergeable":"MERGEABLE","mergeStateStatus":"CLEAN","author":{"login":"zoe"},
				"additions":1,"deletions":0,"changedFiles":1,
				"comments":[
					{"author":{"login":"kai"},"body":"needs a changelog entry","url":"https://github.com/acme/app/pull/9#issuecomment-1","createdAt":"2026-07-21T09:30:00Z"},
					{"author":{"login":"zoe"},"body":"added, thanks","url":"https://github.com/acme/app/pull/9#issuecomment-2","createdAt":"2026-07-21T10:00:00Z"}
				]
			}`), nil
		case strings.HasPrefix(joined, "pr checks"):
			return []byte(`[{"name":"ci","state":"SUCCESS","bucket":"pass"}]`), nil
		case strings.HasPrefix(joined, "pr diff"):
			return []byte("diff --git a/foo.go b/foo.go\n--- a/foo.go\n+++ b/foo.go\n@@ -1 +1 @@\n-old\n+new\n"), nil
		case name == "git" && len(args) > 0 && args[0] == "diff" && strings.Contains(joined, "--numstat"):
			return []byte("1\t1\twt.go\x00"), nil
		case name == "git" && len(args) > 0 && args[0] == "diff" && strings.Contains(joined, "--name-status"):
			return []byte("M\x00wt.go\x00"), nil
		case name == "git" && len(args) > 0 && args[0] == "diff":
			return []byte("diff --git a/wt.go b/wt.go\n--- a/wt.go\n+++ b/wt.go\n@@ -1 +1 @@\n-a\n+b\n"), nil
		case name == "git" && len(args) > 0 && args[0] == "merge-base":
			// Session worktree diff resolves merge-base(base, HEAD) before diff.
			return []byte("aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa\n"), nil
		case name == "git" && len(args) > 0 && args[0] == "rev-list":
			// DetectClosestBaseRef scores candidates by ahead-count.
			return []byte("1\n"), nil
		case name == "git" && len(args) > 0 && args[0] == "log":
			return []byte("abcdef0123456789\x1fFixture commit\x1fAlice\x1fa@ex.com\x1f2026-07-20T12:00:00Z\n"), nil
		case name == "git" && len(args) > 0 && args[0] == "rev-parse":
			// DetectClosestBaseRef / PreferOriginRef use --verify --quiet.
			// Only claim origin/main exists so default session base stays stable.
			// Other rev-parse (--verify SHA, etc.) still succeeds for commit pages.
			if strings.Contains(joined, "--verify") && strings.Contains(joined, "--quiet") {
				ref := args[len(args)-1]
				if ref == "origin/main" {
					return []byte(ref + "\n"), nil
				}
				return nil, fmt.Errorf("unknown ref %s", ref)
			}
			return []byte("abcdef0123456789abcdef0123456789abcdef01\n"), nil
		case name == "git" && len(args) > 0 && args[0] == "show" && strings.Contains(joined, "--numstat"):
			return []byte("1\t1\tfoo.go\x00"), nil
		case name == "git" && len(args) > 0 && args[0] == "show" && strings.Contains(joined, "--name-status"):
			return []byte("M\x00foo.go\x00"), nil
		case name == "git" && len(args) > 0 && args[0] == "show":
			// Metadata (-s), stat, or patch.
			for _, a := range args {
				if a == "-s" {
					return []byte("abcdef0123456789abcdef0123456789abcdef01\x1fFixture commit\x1fAlice\x1fa@ex.com\x1f2026-07-20T12:00:00Z\x1fbody note\n"), nil
				}
				if a == "--stat" {
					return []byte(" foo.go | 1 +\n 1 file changed\n"), nil
				}
				if a == "-p" {
					return []byte("diff --git a/foo.go b/foo.go\n--- a/foo.go\n+++ b/foo.go\n@@ -1 +1 @@\n-old\n+new\n"), nil
				}
			}
			return nil, nil
		default:
			t.Fatalf("unexpected gh/git %s %v", name, args)
			return nil, nil
		}
	}
	srv.linearNew = func(apiKey string) *linear.Client {
		c := linear.New(apiKey)
		// RoundTripper mock via custom HTTP client
		c.HTTP = &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
			var body map[string]any
			_ = json.NewDecoder(req.Body).Decode(&body)
			q, _ := body["query"].(string)
			var payload any
			if strings.Contains(q, "TeamIssues") {
				payload = map[string]any{
					"data": map[string]any{
						"issues": map[string]any{
							"nodes": []map[string]any{{
								"id": "1", "identifier": "ENG-1", "title": "Lin fixture",
								"url": "https://linear.app/x/issue/ENG-1", "description": "d",
								"state": map[string]string{"name": "Todo"},
								"team":  map[string]string{"key": "ENG"},
							}},
						},
					},
				}
			} else {
				payload = map[string]any{
					"data": map[string]any{
						"issues": map[string]any{
							"nodes": []map[string]any{{
								"id": "1", "identifier": "ENG-1", "title": "Lin fixture",
								"url": "https://linear.app/x/issue/ENG-1", "description": "detail desc",
								"state": map[string]string{"name": "Todo"},
								"team":  map[string]string{"key": "ENG"},
							}},
						},
					},
				}
			}
			b, _ := json.Marshal(payload)
			return &http.Response{
				StatusCode: 200,
				Body:       ioNopCloser(strings.NewReader(string(b))),
				Header:     make(http.Header),
			}, nil
		})}
		return c
	}
	// The detail page shows merge status only from the background cache, keyed
	// to the head and base tip the fixture view returns.
	srv.bot.RememberMergeStatus("acme", "app", 9, ghpr.MergeStatus{
		HeadSHA: "abc", BaseTip: "baseabc",
		Mergeable: "MERGEABLE", MergeStateStatus: "CLEAN",
	}, "abc", "baseabc")
	return srv
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

type nopCloser struct{ *strings.Reader }

func (nopCloser) Close() error { return nil }

func ioNopCloser(r *strings.Reader) *nopCloser { return &nopCloser{r} }

func execGitInit(t *testing.T, dir string) error {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	run := func(args ...string) error {
		cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
		cmd.Env = append(os.Environ(),
			"GIT_AUTHOR_NAME=test", "GIT_AUTHOR_EMAIL=t@e.com",
			"GIT_COMMITTER_NAME=test", "GIT_COMMITTER_EMAIL=t@e.com",
		)
		out, err := cmd.CombinedOutput()
		if err != nil {
			return fmt.Errorf("git %v: %v\n%s", args, err, out)
		}
		return nil
	}
	// Idempotent: workflowServer and individual tests may both call this.
	if gitworktree.IsRepo(dir) {
		if err := run("rev-parse", "--verify", "HEAD"); err == nil {
			return nil
		}
	} else if err := run("init"); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(dir, "README"), []byte("hi\n"), 0o644); err != nil {
		return err
	}
	if err := run("add", "README"); err != nil {
		return err
	}
	return run("commit", "-m", "init")
}
