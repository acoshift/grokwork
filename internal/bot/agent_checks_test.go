package bot

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/acoshift/grokwork/internal/agentapi"
	"github.com/acoshift/grokwork/internal/agentauth"
	"github.com/acoshift/grokwork/internal/agentmcp"
	"github.com/acoshift/grokwork/internal/checks"
	"github.com/acoshift/grokwork/internal/grokrun"
	"github.com/acoshift/grokwork/internal/sessionstore"
)

// agentSession is a session w_a with a worktree on branch feature, and call uses a tool
// with the token of one turn.
func agentSession(t *testing.T, b *Bot) (cwd string, turn func() (call func(tool string, wait int) (agentapi.ChecksState, error))) {
	t.Helper()
	if err := b.ensureAgentPlaneForTest(); err != nil {
		t.Fatal(err)
	}
	proj, _ := b.cfg.ProjectPath("app")
	runGit(t, proj, "fetch", "-q", "origin")
	cwd = filepath.Join(t.TempDir(), "work")
	runGit(t, proj, "worktree", "add", "-q", "-b", "feature", cwd, "origin/main")
	if err := b.sessions.Set("w_a", sessionstore.Entry{Project: "app", Cwd: cwd, WorktreeBranch: "feature"}); err != nil {
		t.Fatal(err)
	}
	return cwd, func() func(string, int) (agentapi.ChecksState, error) {
		token, _, err := b.agent.Auth.Mint("w_a", "app", "u", "", agentauth.DefaultShipCaps(), time.Hour)
		if err != nil {
			t.Fatal(err)
		}
		return func(tool string, wait int) (agentapi.ChecksState, error) {
			out, err := agentmcp.Call(t.Context(), b.agent.API, token, tool, map[string]any{"waitSeconds": float64(wait)})
			st, _ := out.(agentapi.ChecksState)
			return st, err
		}
	}
}

func put(t *testing.T, dir, name, body string) {
	t.Helper()
	p := filepath.Join(dir, name)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestAgentFixesItsChecksBeforeThePush(t *testing.T) {
	b, push, track := checksBot(t)
	ran := filepath.Join(t.TempDir(), "ran")
	push("main", map[string]string{checks.Path: "version: 1\nchecks:\n" +
		"  api: {paths: [api/**], run: \"echo x >> '" + ran + "'; pwd; grep good api/x\"}\n" +
		"  base: {paths: [api/**], run: \"echo $GW_BASE\"}\n" +
		"  web: {paths: [web/**], run: 'false'}\n"})
	cwd, turn := agentSession(t, b)
	proj, _ := b.cfg.ProjectPath("app")
	url := strings.TrimSpace(gitOut(t, proj, "remote", "get-url", "origin"))
	runGit(t, proj, "remote", "set-url", "origin", "https://github.com/o/r.git")
	call := turn()

	if _, err := call(agentmcp.ToolChecksGet, 0); err == nil {
		t.Fatal("a result before any try")
	}
	if _, err := call(agentmcp.ToolChecksRun, 0); err == nil || !strings.Contains(err.Error(), "changed nothing") {
		t.Fatalf("no change: %v", err)
	}
	put(t, cwd, "api/x", "bad")
	st, err := call(agentmcp.ToolChecksRun, 20)
	for err == nil && !st.Done {
		st, err = call(agentmcp.ToolChecksGet, 20)
	}
	if err != nil || st.Passed || st.TriesLeft != 2 || len(st.Checks) != 3 {
		t.Fatalf("st=%+v err=%v", st, err)
	}
	if api, web := st.Checks[0], st.Checks[2]; api.Status != "failed" || api.ExitCode != 1 || web.Status != "not needed" || st.Checks[1].Log != "" {
		t.Fatalf("checks=%+v", st.Checks)
	}
	e, _ := b.sessions.Get("w_a")
	if e.LastVerify == nil || e.LastVerify.OK {
		t.Fatalf("the page does not know: %+v", e.LastVerify)
	}

	put(t, cwd, "api/x", "good")
	if st, err = call(agentmcp.ToolChecksRun, 20); err != nil || !st.Done || !st.Passed || st.TriesLeft != 1 {
		t.Fatalf("st=%+v err=%v", st, err)
	}
	if e, _ = b.sessions.Get("w_a"); !e.LastVerify.OK {
		t.Fatalf("last=%+v", e.LastVerify)
	}
	mine, err := b.prChecks.Store().Get(e.LastVerify.RunID)
	if err != nil || !mine.Agent || mine.Session != "w_a" {
		t.Fatalf("run=%+v err=%v", mine, err)
	}

	// The same files in a pull request: what passed is taken over, but not what can
	// depend on the commit.
	runGit(t, proj, "remote", "set-url", "origin", url)
	before, _ := os.ReadFile(ran)
	sha := push("feature2", map[string]string{"api/x": "good"})
	track(9, "feature2", sha)
	b.startPRChecks(time.Now())
	r := checksOf(t, b, 9)
	if r.Status != checks.Passed || r.Checks[0].From != mine.ID || r.Checks[1].From != "" || r.Checks[2].Status != checks.Skipped {
		t.Fatalf("run=%+v", r)
	}
	if after, _ := os.ReadFile(ran); len(after) != len(before) {
		t.Fatal("it ran again")
	}
	if log, _, _ := b.prChecks.Store().ReadLog(r.ID, "api", 0); !strings.Contains(string(log), "good") {
		t.Fatalf("log=%q", log)
	}
	if got := b.runStatuses(r)[0]; got.State != "success" || !strings.Contains(got.Description, "same files") {
		t.Fatalf("status=%+v", got)
	}
	// A person who asks for a new run gets one.
	if _, err := b.RunPRChecks(checks.PR{Project: "app", Owner: "o", Repo: "r", Number: 9}, PRCommit{SHA: sha, Branch: "feature2", Base: "main"}, "u1"); err != nil {
		t.Fatal(err)
	}
	if r = checksOf(t, b, 9); r.Checks[0].From != "" || r.Status != checks.Passed {
		t.Fatalf("by hand: %+v", r)
	}
	b.drainWG.Wait()
}

func TestAgentChecksHaveALimitAndEndWithTheTurn(t *testing.T) {
	b, push, _ := checksBot(t)
	push("main", map[string]string{checks.Path: "version: 1\nchecks:\n  a: {run: exit 4}\n  slow: {run: \"echo in $PWD/x.go; sleep 60\"}\n"})
	cwd, turn := agentSession(t, b)
	put(t, cwd, "x", "1")
	call := turn()
	start := time.Now()
	st, err := call(agentmcp.ToolChecksRun, 30)
	// The first failure is news, also while the other one runs.
	if err != nil || st.Done || st.Passed || st.Checks[0].Status != "failed" {
		t.Fatalf("st=%+v err=%v", st, err)
	}
	// It is told once.
	if st, err = call(agentmcp.ToolChecksGet, 1); err != nil || st.Done || st.Checks[0].Log != "" {
		t.Fatalf("st=%+v err=%v", st, err)
	}
	if _, err := b.StartVerify("w_a", "", "1", nil); err == nil {
		t.Fatal("a person started the same checks")
	}
	for left := 1; left >= 0; left-- {
		if st, err = call(agentmcp.ToolChecksRun, 0); err != nil || st.TriesLeft != left {
			t.Fatalf("try with %d left: %+v %v", left, st, err)
		}
	}
	if _, err = call(agentmcp.ToolChecksRun, 0); err == nil || !strings.Contains(err.Error(), "limit") {
		t.Fatalf("over the limit: %v", err)
	}
	b.endAgentChecks("w_a")
	b.drainWG.Wait()
	if _, running := b.Verifying("w_a"); running || time.Since(start) > 40*time.Second {
		t.Fatal("the checks outlived the turn")
	}
	if e, _ := b.sessions.Get("w_a"); e.LastVerify != nil {
		t.Fatalf("checks that were stopped are a result: %+v", e.LastVerify)
	}
	if _, err = call(agentmcp.ToolChecksGet, 0); err == nil {
		t.Fatal("the turn is over")
	}
	// The next turn starts to count again.
	paused := b.cfg.ChecksSettings()
	paused.MaxParallel = 1
	if err := b.cfg.SetChecksSettings(paused); err != nil {
		t.Fatal(err)
	}
	if st, err = turn()(agentmcp.ToolChecksRun, 0); err != nil || st.TriesLeft != 2 {
		t.Fatalf("next turn: %+v %v", st, err)
	}
	b.endAgentChecks("w_a")
	b.drainWG.Wait()
}

func TestWhoGetsTheChecksTools(t *testing.T) {
	b, push, _ := checksBot(t)
	if _, turn := agentSession(t, b); turn == nil {
		t.Fatal("no session")
	}
	ship := RunPolicy{Mode: ModeFix, PrefixKind: "remote", AllowPR: true}
	may := func(thread string, pol RunPolicy) bool {
		t.Helper()
		_, token, ok := b.prepareAgentMCP(thread, "app", "u", grokrun.AgentClaude, pol)
		if !ok {
			return false
		}
		cred, err := b.agent.Auth.Verify(token)
		if err != nil {
			t.Fatal(err)
		}
		if told := strings.Contains(b.agentMCPPromptForToken(token), agentChecksRules[0]); told != cred.Caps.ChecksRun {
			t.Errorf("%s: told=%v caps=%v", thread, told, cred.Caps.ChecksRun)
		}
		return cred.Caps.ChecksRun
	}
	if may("w_a", ship) {
		t.Fatal("offered without a checks file")
	}
	e, _ := b.sessions.Get("w_a")
	put(t, e.Cwd, checks.Path, "version: 1\nchecks: {a: {run: 'true'}}\n")
	_ = push
	read := "Read"
	for id, x := range map[string]struct {
		e    sessionstore.Entry
		pol  RunPolicy
		want bool
	}{
		"w_ship":   {sessionstore.Entry{}, ship, true},
		"w_direct": {sessionstore.Entry{}, RunPolicy{Mode: ModeFix, PrefixKind: "remote", AllowDirectShip: true}, true},
		"w_review": {sessionstore.Entry{SessionKind: sessionstore.SessionKindPRReview}, ship, false},
		"w_ask":    {sessionstore.Entry{AskPRKey: "o/r#1"}, ship, false},
		"w_look":   {sessionstore.Entry{}, RunPolicy{Mode: ModeInvestigate, PrefixKind: "investigate", Tools: &read}, false},
	} {
		x.e.Project, x.e.Cwd = "app", e.Cwd
		if err := b.sessions.Set(id, x.e); err != nil {
			t.Fatal(err)
		}
		if got := may(id, x.pol); got != x.want {
			t.Errorf("%s: %v", id, got)
		}
	}
}
