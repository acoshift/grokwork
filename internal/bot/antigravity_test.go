package bot

import (
	"context"
	"encoding/json/v2"
	"errors"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/acoshift/grokwork/internal/agentauth"
	"github.com/acoshift/grokwork/internal/agentmcp"
	"github.com/acoshift/grokwork/internal/config"
	"github.com/acoshift/grokwork/internal/grokrun"
	"github.com/acoshift/grokwork/internal/runjournal"
	"github.com/acoshift/grokwork/internal/sessionstore"
)

const geminiModel = "gemini-4-neon-high"

// geminiBot has a fake agy that writes what each call got to dir. While dir has a
// file named "hold", a call stops after it has named its conversation.
func geminiBot(t *testing.T) (b *Bot, dir string) {
	t.Helper()
	b, _ = testFixBot(t)
	dir = t.TempDir()
	bin := filepath.Join(dir, "agy")
	script := `#!/bin/sh
d="` + dir + `"
case "$1" in
login) [ -e "$d/signed-out" ] && { echo "Error: not signed in" >&2; exit 1; }; exit 0;;
usage) cat "$d/usage" 2>/dev/null || { echo "error: usage is not available with a Gemini API key" >&2; exit 2; }; exit 0;;
esac
n=$(($(cat "$d/n" 2>/dev/null || echo 0) + 1))
echo $n > "$d/n"
printf '%s\n' "$@" > "$d/args.$n"
cat > "$d/stdin.$n"
echo "key=$GEMINI_API_KEY gh=$GH_TOKEN" > "$d/env.$n"
for a in "$@"; do case "$a" in --add-dir=*/agy) cp -R "${a#--add-dir=}/.agents" "$d/scratch.$n";; esac; done
echo '{"event":"init","conversation_id":"conv-1"}'
while [ -e "$d/hold" ]; do sleep 0.02; done
echo '{"event":"step_update","step_update":{"conversation_id":"conv-1","step_index":1,"state":"DONE","step_type":"agent_response","text_delta":"Did it.","usage":{"input_tokens":10,"output_tokens":2}}}'
echo '{"event":"result","result":{"conversation_id":"conv-1","status":"SUCCESS","response":"Did it."}}'
`
	if err := os.WriteFile(bin, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	b.cfg.AgyBin = bin
	b.cfg.Model = geminiModel
	if err := b.ensureAgentPlaneForTest(); err != nil {
		t.Fatal(err)
	}
	return b, dir
}

type fakeAgentHost struct{}

func (fakeAgentHost) ProjectAgentTools(agentauth.Cred) ([]agentmcp.ToolDef, error) {
	return []agentmcp.ToolDef{{Name: "sessions_list"}}, nil
}

func (fakeAgentHost) ProjectAgentCall(context.Context, agentauth.Cred, string, map[string]any) (any, error) {
	return nil, errors.New("not in this test")
}

func readFile(t *testing.T, parts ...string) string {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(parts...))
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

func geminiTask(t *testing.T, b *Bot, mode string) string {
	t.Helper()
	res, err := b.StartWebTask(StartWebTaskOpts{Project: "app", Prompt: "Look at login", Title: "Login", Mode: mode, Actor: Actor{ID: "u1"}})
	if err != nil {
		t.Fatal(err)
	}
	return res.ThreadID
}

func TestGeminiSessionKeepsItsConversation(t *testing.T) {
	t.Setenv("GEMINI_API_KEY", "host-key")
	t.Setenv("GH_TOKEN", "gh")
	b, dir := geminiBot(t)
	hold := filepath.Join(dir, "hold")
	if err := os.WriteFile(hold, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	id := geminiTask(t, b, "")
	t.Cleanup(func() { _ = os.Remove(hold); WaitIdleForTest(b, 10*time.Second) })

	// The CLI chose the id. A restart now must still find the conversation.
	var j runjournal.Journal
	for range 250 {
		j, _, _ = b.runs.Load(id)
		if j.SessionID != "" {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if j.SessionID != "conv-1" || j.Agent != "antigravity" {
		t.Fatalf("journal session=%q agent=%q", j.SessionID, j.Agent)
	}
	if sid, forceNew := b.prebindSessionID(id, "app", grokrun.AgentAntigravity); sid != "conv-1" || forceNew {
		t.Fatalf("a restart would use session %q forceNew=%v", sid, forceNew)
	}
	if err := os.Remove(hold); err != nil {
		t.Fatal(err)
	}
	WaitIdleForTest(b, 10*time.Second)

	e, _ := b.sessions.Get(id)
	if e.SessionID != "conv-1" || e.Agent != "antigravity" || e.Model != geminiModel {
		t.Fatalf("session=%q agent=%q model=%q", e.SessionID, e.Agent, e.Model)
	}
	first := readFile(t, dir, "args.1")
	if strings.Contains(first, "--conversation") || !strings.Contains(first, "--dangerously-skip-permissions") || strings.Contains(first, "--agent") {
		t.Errorf("args=%s", first)
	}
	if !strings.Contains(readFile(t, dir, "stdin.1"), "Never write a `file://` link") {
		t.Error("the run is not told to keep local paths out of what it writes")
	}
	if got := readFile(t, dir, "env.1"); got != "key=host-key gh=gh\n" {
		t.Errorf("env=%s", got)
	}

	var mcp struct {
		Servers map[string]struct {
			Env   map[string]string
			Tools map[string]struct{ Eager bool }
		} `json:"mcpServers"`
	}
	token := func(n string) string {
		if err := json.Unmarshal([]byte(readFile(t, dir, "scratch."+n, "mcp_config.json")), &mcp, json.MatchCaseInsensitiveNames(true)); err != nil {
			t.Fatal(err)
		}
		return mcp.Servers["grokwork"].Env[grokrun.AgentTokenEnv]
	}
	firstToken := token("1")
	if tools := mcp.Servers["grokwork"].Tools; !tools["session_get"].Eager || !tools["session_done"].Eager || tools["repo_search"].Eager {
		t.Errorf("tools=%v", slices.Sorted(maps.Keys(tools)))
	}
	followUp(t, b, id)
	if args := readFile(t, dir, "args.2"); !strings.Contains(args, "--conversation\nconv-1\n") {
		t.Errorf("args=%s", args)
	}
	if again := token("2"); again == "" || again == firstToken {
		t.Error("the second run has no token of its own")
	}
	scratch := func(n string) string {
		_, after, _ := strings.Cut(readFile(t, dir, "args."+n), "--add-dir=")
		path, _, _ := strings.Cut(after, "\n")
		return path
	}
	if scratch("1") == "" || scratch("1") != scratch("2") {
		t.Errorf("a resumed conversation reads the first folder: %q then %q", scratch("1"), scratch("2"))
	}
}

func TestGeminiKeyStaysAwayFromOtherCLIs(t *testing.T) {
	t.Setenv("GEMINI_API_KEY", "host-key")
	b, _ := geminiBot(t)
	for _, a := range grokrun.Agents() {
		cli := b.cfg.ProjectCLI("app", b.cfg.ResolveAgentCLI(a.String()))
		if got := slices.Contains(cli.Env, "GEMINI_API_KEY=host-key"); got != (a == grokrun.AgentAntigravity) {
			t.Errorf("%s has the key: %v", a, got)
		}
	}
}

func TestGeminiLimitedRuns(t *testing.T) {
	b, dir := geminiBot(t)
	geminiTask(t, b, ModeExplain)
	WaitIdleForTest(b, 10*time.Second)
	args := readFile(t, dir, "args.1")
	if strings.Contains(args, "--dangerously-skip-permissions") || !strings.Contains(args, "--agent") {
		t.Errorf("args=%s", args)
	}
	mcp := readFile(t, dir, "scratch.1", "mcp_config.json")
	if !strings.Contains(mcp, `"repo_search"`) || !strings.Contains(mcp, `"repo_list"`) || strings.Contains(mcp, `"session_get"`) || strings.Contains(mcp, `"issues_list"`) {
		t.Errorf("explain must get only the repository tools: %s", mcp)
	}
	if !strings.Contains(readFile(t, dir, "stdin.1"), "Find files with repo_list and repo_search") {
		t.Error("the agent is not told how to find files")
	}

	// Without the tools it could not find a file, so it says so instead.
	b.cfg.AgentMCP = new(false)
	id := geminiTask(t, b, ModeExplain)
	WaitIdleForTest(b, 10*time.Second)
	if n := readFile(t, dir, "n"); strings.TrimSpace(n) != "1" {
		t.Errorf("agy was called %s times", n)
	}
	if th, err := b.history.Get(id); err != nil || len(th.Turns) != 1 || !strings.Contains(th.Turns[0].Error, "agentMCP") {
		t.Errorf("turns=%+v err=%v", th.Turns, err)
	}
}

func TestGeminiMCPCaps(t *testing.T) {
	a := grokrun.AgentAntigravity
	run := func(mode string, caps config.Capabilities) RunPolicy {
		return BuildRunPolicy(PolicyInput{Agent: a, RequestedMode: mode, Caps: caps, ConfigYolo: true})
	}
	builder := config.Capabilities{StartSessions: true, GithubWrites: true, FileEscalation: true}
	operator := config.Capabilities{StartSessions: true}
	for _, c := range []struct {
		name     string
		pol      RunPolicy
		repoRead bool
		session  bool
	}{
		{"fix", run(ModeFix, builder), false, true},
		{"investigate with a shell", run(ModeInvestigate, builder), false, true},
		{"investigate without a shell", run(ModeInvestigate, operator), true, true},
		{"plan", run(ModePlan, builder), true, true},
		{"operate", run(ModeOperate, builder), true, true},
		{"explain", run(ModeExplain, builder), true, false},
	} {
		caps, ok := mcpCapsForRun(a, c.pol, false)
		if !ok || caps.RepoRead != c.repoRead || caps.SessionRead != c.session {
			t.Errorf("%s: caps=%+v ok=%v", c.name, caps, ok)
		}
	}
	if caps, ok := mcpCapsForRun(a, projectAgentRunPolicy(a), false); !ok || caps != (agentauth.Caps{ProjectAgent: true}) {
		t.Errorf("chat: %+v ok=%v", caps, ok)
	}
	if _, ok := mcpCapsForRun(a, RunPolicy{Tools: new("")}, true); ok {
		t.Error("tools-off must not attach")
	}
	for _, other := range []grokrun.Agent{grokrun.AgentGrok, grokrun.AgentClaude} {
		pol := BuildRunPolicy(PolicyInput{Agent: other, RequestedMode: ModeExplain, Caps: builder})
		if _, ok := mcpCapsForRun(other, pol, true); ok {
			t.Errorf("%s explain must not attach", other)
		}
	}
}

func TestGeminiReadsAttachments(t *testing.T) {
	b, dir := geminiBot(t)
	file := filepath.Join(t.TempDir(), "log.txt")
	if err := os.WriteFile(file, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := b.StartWebTask(StartWebTaskOpts{Project: "app", Prompt: "Read it", Title: "x", Mode: ModeInvestigate, Actor: Actor{ID: "u1"}, AttachmentPaths: []string{file}}); err != nil {
		t.Fatal(err)
	}
	WaitIdleForTest(b, 10*time.Second)
	args, stdin := readFile(t, dir, "args.1"), readFile(t, dir, "stdin.1")
	found := false
	for line := range strings.Lines(args) {
		if d, ok := strings.CutPrefix(strings.TrimSpace(line), "--add-dir="); ok && strings.Contains(stdin, d+"/") && strings.Contains(stdin, "log.txt") {
			found = true
		}
	}
	if !found {
		t.Errorf("the attachment's folder is not one agy may read: %s", args)
	}
}

func TestPollAntigravity(t *testing.T) {
	b, dir := geminiBot(t)
	out := filepath.Join(dir, "signed-out")
	if err := os.WriteFile(out, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	b.pollAntigravity(t.Context())
	if !b.AntigravitySignedOut() {
		t.Error("not reported as signed out")
	}
	if err := os.Remove(out); err != nil {
		t.Fatal(err)
	}
	b.pollAntigravity(t.Context()) // an API key: signed in, no limits
	if b.AntigravitySignedOut() || b.AccountQuota("antigravity", time.Now()).Known() {
		t.Error("an API key has no plan limits")
	}
	if err := os.WriteFile(filepath.Join(dir, "usage"), []byte(`{"gemini-weekly":{"remaining_fraction":0.4,"reset_in_seconds":3600}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	b.pollAntigravity(t.Context())
	if w := b.AccountQuota(b.cfg.QuotaAccount("app", grokrun.AgentAntigravity), time.Now()).Fullest(); w.Name != "seven_day" || w.UsedPercent != 60 {
		t.Errorf("window=%+v", w)
	}
}

func TestProjectAgentChatOnGemini(t *testing.T) {
	b, dir := geminiBot(t)
	b.cfg.WebAuth = &config.WebAuthConfig{Enabled: true, Features: config.WebAuthFeatures{ProjectAgent: true}}
	b.SetProjectAgentHost(fakeAgentHost{})
	res, err := b.StartProjectAgent(ProjectAgentOpts{Project: "app", Prompt: "hello", Actor: Actor{ID: "u1"}})
	if err != nil {
		t.Fatal(err)
	}
	WaitIdleForTest(b, 10*time.Second)
	if e, _ := b.sessions.Get(res.ThreadID); e.Agent != "antigravity" || e.SessionID != "conv-1" || e.SessionKind != sessionstore.SessionKindProjectAgent {
		t.Fatalf("entry=%+v", e)
	}
	agent, mcp := readFile(t, dir, "scratch.1", "agents", "grokwork-run.md"), readFile(t, dir, "scratch.1", "mcp_config.json")
	if !strings.Contains(agent, "tools: []") || !strings.Contains(mcp, `"sessions_list"`) || strings.Contains(mcp, `"session_get"`) {
		t.Errorf("agent=%s mcp=%s", agent, mcp)
	}
	args := readFile(t, dir, "args.1")
	if strings.Contains(args, "--dangerously-skip-permissions") || !strings.Contains(args, `"allow":["mcp(grokwork/*)"]`) {
		t.Errorf("args=%s", args)
	}
	if strings.Contains(readFile(t, dir, "stdin.1"), "Other servers may be connected") {
		t.Error("the grok warning is in a Gemini chat")
	}
}
