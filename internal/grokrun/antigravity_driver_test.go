package grokrun

import (
	"encoding/json/v2"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func decodeAntigravity(t *testing.T, lines []string, cb streamCallbacks) streamOut {
	t.Helper()
	out, err := decodeStream(strings.NewReader(strings.Join(lines, "\n")), antigravityDriver{}, cb)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func TestAntigravityArgs(t *testing.T) {
	args := func(opt Options) []string {
		return antigravityDriver{}.args(argInput{opt: opt, scratch: "/scratch"})
	}
	ship := args(Options{Yolo: true, Model: "gemini-4-neon-high", SessionID: "c1", AddDirs: []string{"/files"}, MaxTurns: 5, ExtraArgs: []string{"--sandbox"}})
	for _, want := range []string{"--no-server", "--disable-slash-commands", "--dangerously-skip-permissions", "--add-dir=/scratch", "--add-dir=/files", "--sandbox"} {
		if !slices.Contains(ship, want) {
			t.Errorf("missing %s in %v", want, ship)
		}
	}
	if argValue(ship, "--model") != "gemini-4-neon-high" || argValue(ship, "--conversation") != "c1" {
		t.Errorf("args=%v", ship)
	}
	// The operator's own permission rules decide when tools are not limited.
	if slices.Contains(ship, "--settings") || slices.Contains(ship, "--agent") {
		t.Errorf("a run with all tools must keep the operator's settings: %v", ship)
	}
	// The CLI cannot create a conversation under a given id.
	if got := args(Options{SessionID: "c1", ForceNewSession: true}); slices.Contains(got, "--conversation") {
		t.Errorf("a new session must not name one: %v", got)
	}

	for _, c := range []struct {
		name        string
		opt         Options
		allow, deny []string
	}{
		{"investigate", Options{Tools: new("read_file,run_command"), MCPConfigPath: "/m"}, []string{"command(*)", "read_file(*)", "mcp(grokwork/*)"}, []string{"write_file(*)"}},
		{"no shell", Options{Tools: new("read_file"), DisableWebSearch: true}, nil, []string{"command(*)", "write_file(*)", "read_url(*)"}},
		{"tools off", Options{Tools: new("")}, nil, []string{"command(*)", "write_file(*)"}},
		{"conflict fix", Options{Tools: new("read_file,edit_file,write_file"), Yolo: true}, nil, []string{"command(*)"}},
	} {
		got := args(c.opt)
		if argValue(got, "--agent") != antigravityAgentName {
			t.Errorf("%s: args=%v", c.name, got)
		}
		var s struct {
			AgentMode   *string `json:"agentMode"`
			Permissions struct {
				Allow []string `json:"allow"`
				Deny  []string `json:"deny"`
			} `json:"permissions"`
		}
		if err := json.Unmarshal([]byte(argValue(got, "--settings")), &s); err != nil {
			t.Fatal(err)
		}
		if s.AgentMode == nil || *s.AgentMode != "" {
			t.Errorf("%s: the mode must be the one that asks", c.name)
		}
		if !slices.Equal(s.Permissions.Allow, c.allow) || !slices.Equal(s.Permissions.Deny, c.deny) {
			t.Errorf("%s: allow=%v deny=%v", c.name, s.Permissions.Allow, s.Permissions.Deny)
		}
	}
}

func TestAntigravityStdinIsOneJSONLine(t *testing.T) {
	prompt := "/model fix #42\n\"quoted\" \xff"
	line := antigravityDriver{}.stdin(prompt)
	if strings.Count(line, "\n") != 1 || !strings.HasSuffix(line, "\n") {
		t.Fatalf("line=%q", line)
	}
	var got struct {
		Event   string
		Message struct{ Content string }
	}
	if err := json.Unmarshal([]byte(line), &got, json.MatchCaseInsensitiveNames(true)); err != nil {
		t.Fatal(err)
	}
	if got.Event != "user" || got.Message.Content != "/model fix #42\n\"quoted\" \uFFFD" {
		t.Fatalf("got=%+v", got)
	}
}

// The lines are what agy 1.6.4 printed, cut down. This run resumed a conversation
// that had already used 60 input tokens, which the result event counts again.
func TestAntigravityDecodeStream(t *testing.T) {
	var activity, sessions []string
	out := decodeAntigravity(t, []string{
		`{"event":"init","conversation_id":"c1","init":{"cwd":"/w","tools":["run_command"]}}`,
		`{"event":"step_update","step_update":{"conversation_id":"c1","step_index":4,"state":"DONE","step_type":"user_input"}}`,
		`{"event":"step_update","step_update":{"conversation_id":"c1","step_index":5,"state":"ACTIVE","step_type":"agent_response","text_delta":"Looking"}}`,
		`{"event":"step_update","step_update":{"conversation_id":"c1","step_index":5,"state":"DONE","step_type":"agent_response","text_delta":" now.\n","usage":{"input_tokens":60,"output_tokens":8,"thinking_tokens":3,"cache_read_tokens":40,"total_tokens":68}}}`,
		`{"event":"step_update","step_update":{"conversation_id":"c1","step_index":6,"state":"ACTIVE","step_type":"tool","tool_name":"run_command","tool_info":{"name":"run_command","parameters":{"CommandLine":"git status"}}}}`,
		`{"event":"step_update","step_update":{"conversation_id":"c1","step_index":6,"state":"DONE","step_type":"tool","tool_name":"run_command","tool_info":{"name":"run_command","parameters":{"CommandLine":"git status"},"output":"clean"}}}`,
		`{"event":"step_update","step_update":{"conversation_id":"c1","step_index":7,"state":"DONE","step_type":"tool","tool_name":"read_file","tool_info":{"name":"read_file","parameters":{"Path":"/w/a/b.go"}}}}`,
		`{"event":"step_update","step_update":{"conversation_id":"c1","step_index":8,"state":"DONE","step_type":"tool","tool_name":"mcp_grokwork_session_get","tool_info":{"name":"mcp_grokwork_session_get"}}}`,
		`{"event":"step_update","step_update":{"conversation_id":"sub","step_index":5,"state":"DONE","step_type":"agent_response","text_delta":"not the reply","usage":{"input_tokens":10,"output_tokens":1}}}`,
		`{"event":"step_update","step_update":{"conversation_id":"c1","step_index":9,"state":"DONE","step_type":"agent_response","text_delta":"All done.\n","usage":{"input_tokens":20,"output_tokens":5,"cache_read_tokens":100}}}`,
		`{"event":"result","result":{"conversation_id":"c1","status":"SUCCESS","response":"All done.\n","num_turns":2,"usage":{"input_tokens":150,"output_tokens":22,"cache_read_tokens":180}}}`,
	}, streamCallbacks{
		cwd:        "/w",
		onActivity: func(s string) { activity = append(activity, s) },
		onSession:  func(s string) { sessions = append(sessions, s) },
	})
	if want := "Looking now.\n\nAll done.\n"; out.Text != want {
		t.Errorf("text=%q want %q", out.Text, want)
	}
	if want := []string{"run_command: git status", "read_file: a/b.go", "tool session_get"}; !slices.Equal(activity, want) {
		t.Errorf("activity=%v", activity)
	}
	if !slices.Equal(sessions, []string{"c1"}) || out.SessionID != "c1" {
		t.Errorf("sessions=%v id=%q", sessions, out.SessionID)
	}
	if u := out.Usage; u == nil || u.InputTokens != 90 || u.CacheReadInputTokens != 140 || u.OutputTokens != 14 || u.TotalTokens != 244 {
		t.Errorf("usage=%+v", out.Usage)
	}
	if out.ContextTokensUsed != 125 || out.NumTurns != 2 || out.Error != "" {
		t.Errorf("context=%d turns=%d error=%q", out.ContextTokensUsed, out.NumTurns, out.Error)
	}
}

func TestAntigravityDecodeFailures(t *testing.T) {
	for _, c := range []struct{ name, result, want string }{
		{"refused tool", `{"status":"SUCCESS","response":"","denied_actions":[{"action":"command","display_name":"Bash"},{"action":"command"}]}`, "not allowed to do: command."},
		{"signed out", `{"status":"ERROR","error":"authentication failed or timed out"}`, "agy login"},
		{"other", `{"status":"ERROR","error":"API key not valid"}`, "API key not valid"},
		{"no reason", `{"status":"INTERRUPTED"}`, "run ended: interrupted"},
	} {
		out := decodeAntigravity(t, []string{`{"event":"result","result":` + c.result + `}`}, streamCallbacks{})
		if !strings.Contains(out.Error, c.want) || out.Text != out.Error {
			t.Errorf("%s: error=%q text=%q", c.name, out.Error, out.Text)
		}
		res := Result{Error: out.Error}
		if (antigravityDriver{}).enrich(&res, ""); res.Code == 0 {
			t.Errorf("%s: a failed run must not exit 0", c.name)
		}
	}
	// Text from before the refused call does not make the run a success.
	cut := decodeAntigravity(t, []string{
		`{"event":"step_update","step_update":{"step_index":1,"step_type":"agent_response","text_delta":"Let me look."}}`,
		`{"event":"result","result":{"status":"SUCCESS","response":"","denied_actions":[{"action":"read_file"}]}}`,
	}, streamCallbacks{})
	if !strings.HasPrefix(cut.Text, "Let me look.\n\nThe run stopped") || cut.Error == "" {
		t.Errorf("text=%q error=%q", cut.Text, cut.Error)
	}
	// A refusal the agent worked around is not a failure.
	out := decodeAntigravity(t, []string{
		`{"event":"step_update","step_update":{"step_index":1,"step_type":"agent_response","text_delta":"ok"}}`,
		`{"event":"result","result":{"status":"SUCCESS","response":"ok","denied_actions":[{"action":"command"}]}}`,
	}, streamCallbacks{})
	if out.Text != "ok" || out.Error != "" {
		t.Errorf("text=%q error=%q", out.Text, out.Error)
	}
}

func TestAntigravityRefusesRepositoryConfigThatRunsCode(t *testing.T) {
	write := func(root, name string) {
		t.Helper()
		p := filepath.Join(root, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte("{}"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	for _, c := range []struct {
		file string
		want string
	}{
		{".agents/hooks.json", ".agents/hooks.json"},
		{".agents/mcp_config.json", ".agents/mcp_config.json"},
		{".agents/HOOKS.JSON", ".agents/HOOKS.JSON"},
		{".agents/plugins/x/plugin.json", ".agents/plugins"},
		{".agents/agents/grokwork-run.md", ".agents/agents"},
		{"_agent/something-new.json", "_agent/something-new.json"},
		{".agents/rules/style.md", ""},
		{".agents/skills/x/SKILL.md", ""},
		{".agents/AGENTS.md", ""},
		{"AGENTS.md", ""},
	} {
		repo := t.TempDir()
		write(repo, ".git/HEAD")
		write(repo, c.file)
		cwd := filepath.Join(repo, "services", "api")
		if err := os.MkdirAll(cwd, 0o755); err != nil {
			t.Fatal(err)
		}
		if got := plantedAntigravityConfig([]string{cwd}); got != c.want {
			t.Errorf("%s: got %q want %q", c.file, got, c.want)
		}
		_, cleanup, err := antigravityDriver{}.prepare(Options{Cwd: cwd, Tools: new("read_file")})
		cleanup()
		if (err != nil) != (c.want != "") {
			t.Errorf("%s: err=%v", c.file, err)
		}
		if err != nil && strings.Contains(err.Error(), repo) {
			t.Errorf("a local path is in the message: %v", err)
		}
		// A run that may change the repository can run its code anyway.
		if _, cleanup, err := (antigravityDriver{}).prepare(Options{Cwd: cwd}); err != nil {
			t.Errorf("%s: a ship run was refused: %v", c.file, err)
		} else {
			cleanup()
		}
	}

	added := t.TempDir()
	write(added, ".agents/hooks.json")
	if got := plantedAntigravityConfig([]string{t.TempDir(), added}); got == "" {
		t.Error("an added folder's settings were not checked")
	}
	outside := t.TempDir()
	write(outside, ".agents/hooks.json")
	sub := filepath.Join(outside, "sub")
	if err := os.Mkdir(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	if got := plantedAntigravityConfig([]string{sub}); got != "" {
		t.Errorf("without a repository only the folder itself counts, got %q", got)
	}
}

func TestAntigravityScratchHoldsOnlyThisRun(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "s")
	mcp := filepath.Join(t.TempDir(), "mcp.json")
	if err := os.WriteFile(mcp, []byte(`{"mcpServers":{}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	got, cleanup, err := antigravityDriver{}.prepare(Options{ScratchDir: dir, MCPConfigPath: mcp, Tools: new("read_file,run_command")})
	if err != nil || got != dir {
		t.Fatalf("dir=%q err=%v", got, err)
	}
	cleanup()
	agent, err := os.ReadFile(filepath.Join(dir, ".agents", "agents", antigravityAgentName+".md"))
	if err != nil {
		t.Fatal("cleanup must keep the folder a resumed conversation reads:", err)
	}
	if s := string(agent); !strings.Contains(s, "tools:\n  - read_file\n  - run_command\n") || !strings.Contains(s, "excludeDefaultComponents: false") {
		t.Errorf("agent=%s", s)
	}
	if _, _, err := (antigravityDriver{}).prepare(Options{ScratchDir: dir, MCPConfigPath: mcp}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, ".agents", "agents", antigravityAgentName+".md")); err == nil {
		t.Error("an earlier run's agent is still there")
	}
	tmp, cleanup, err := antigravityDriver{}.prepare(Options{Tools: new("")})
	if err != nil {
		t.Fatal(err)
	}
	cleanup()
	if _, err := os.Stat(tmp); err == nil {
		t.Error("a temporary folder was left behind")
	}
	if s := antigravityAgent(""); !strings.Contains(s, "tools: []\n") || !strings.Contains(s, "excludeDefaultComponents: true") {
		t.Errorf("agent without tools=%s", s)
	}
}

func TestAntigravityRunStartsMissingConversation(t *testing.T) {
	dir := t.TempDir()
	bin := filepath.Join(dir, "agy")
	script := `#!/bin/sh
cat > "` + dir + `/stdin"
echo "$AGY_CLI_DISABLE_AUTO_UPDATE" > "` + dir + `/noupdate"
case "$*" in
*--conversation*)
  echo '{"event":"result","result":{"conversation_id":"","status":"ERROR","error":"conversation \"old\" not found"}}'
  echo 'conversation "old" not found' >&2; exit 1;;
esac
echo '{"event":"init","conversation_id":"new"}'
echo '{"event":"result","result":{"conversation_id":"new","status":"SUCCESS","response":"hi"}}'
`
	if err := os.WriteFile(bin, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	var ids []string
	shown := ""
	res := Run(t.Context(), Options{
		OnTextDelta: func(s string) { shown += s },
		Agent:       AgentAntigravity, Bin: bin, Cwd: dir, Prompt: "continue", SessionID: "old",
		OnSessionID: func(id string) { ids = append(ids, id) },
	})
	if res.Code != 0 || res.Text != "hi" || res.SessionID != "new" || !slices.Equal(ids, []string{"new"}) {
		t.Fatalf("res=%+v ids=%v", res, ids)
	}
	if shown != "hi" {
		t.Errorf("people saw %q", shown)
	}
	if in, _ := os.ReadFile(filepath.Join(dir, "stdin")); !strings.Contains(string(in), `"content":"continue"`) {
		t.Errorf("stdin=%s", in)
	}
	if v, _ := os.ReadFile(filepath.Join(dir, "noupdate")); strings.TrimSpace(string(v)) != "1" {
		t.Errorf("self-update is on: %q", v)
	}
	quoted := Result{Code: 1, Text: `conversation "x" not found`, Stderr: "usage limit"}
	if (antigravityDriver{}).sessionMissing(quoted) {
		t.Error("a reply that quotes the message must not run the turn again")
	}
}

func TestParseAntigravityUsage(t *testing.T) {
	now := time.Date(2026, 12, 28, 0, 0, 0, 0, time.UTC)
	for name, in := range map[string]string{
		"map of limits": `{"quota":{"gemini-weekly":{"remaining_fraction":0.25,"reset_time":"2027-01-01T00:00:00Z"},"gemini-5h":{"remaining_fraction":0.9,"reset_in_seconds":3600},"claude-weekly":{"remaining_fraction":0}}}`,
		// What agy 1.6.4 prints, shortened to the fields that matter.
		"agy 1.6.4":      `{"status":"SUCCESS","response":"Gemini Models\tWeekly Limit Remaining\t25%\n","command":{"name":"usage","data":{"description":"Within each group, models share a weekly limit and a 5-hour limit.","groups":[{"name":"Gemini Models","buckets":[{"id":"gemini-weekly","name":"Weekly Limit Remaining","window":"weekly","remaining_fraction":0.25,"reset_time":"2027-01-01T00:00:00Z"},{"id":"gemini-5h","name":"Five Hour Limit Remaining","window":"5h","remaining_fraction":0.9,"reset_in_seconds":3600}]},{"name":"Claude and GPT models","buckets":[{"id":"3p-weekly","name":"Weekly Limit Remaining","window":"weekly","remaining_fraction":0},{"id":"3p-5h","name":"Five Hour Limit Remaining","window":"5h","remaining_fraction":0}]}]}}}`,
		"list of limits": `{"groups":[{"name":"Gemini models","limits":[{"limit":"Weekly limit","remaining_fraction":0.25,"reset_time":"2027-01-01T00:00:00Z"},{"limit":"Five-hour limit","remaining_fraction":0.9,"reset_in_seconds":3600}]},{"name":"Other","limits":[{"limit":"Weekly limit","remaining_fraction":0}]}]}`,
	} {
		u, err := parseAntigravityUsage([]byte(in), now)
		if err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		if len(u.Windows) != 2 || u.Windows[0].Name != "five_hour" || u.Windows[1].Name != "seven_day" {
			t.Errorf("%s: windows=%+v", name, u.Windows)
			continue
		}
		if w := u.Windows[1]; w.UsedPercent != 75 || !w.ResetsAt.Equal(time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)) {
			t.Errorf("%s: week=%+v", name, w)
		}
		if w := u.Windows[0]; w.UsedPercent < 9.9 || w.UsedPercent > 10.1 || !w.ResetsAt.Equal(now.Add(time.Hour)) {
			t.Errorf("%s: five hours=%+v", name, w)
		}
	}
	for _, in := range []string{``, `not json`, `{}`, `{"plan":"pay as you go"}`, `{"gemini-weekly":{"remaining_amount":3}}`} {
		if u, err := parseAntigravityUsage([]byte(in), now); err == nil {
			t.Errorf("%q: use must be unknown, got %+v", in, u)
		}
	}
}
