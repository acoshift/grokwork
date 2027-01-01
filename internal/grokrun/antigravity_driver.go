package grokrun

import (
	"cmp"
	"context"
	stdjson "encoding/json"
	"encoding/json/v2"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// antigravityDriver runs the `agy` CLI (Antigravity headless mode), which is how
// Gemini models run.
//
// Differences from claude that shape this driver, all checked against agy 1.6.4:
//   - The prompt is one line of JSON on stdin, and that input format works only with
//     streaming output, so every run streams.
//   - The CLI makes its own conversation ids. A new conversation cannot be given one.
//   - Limits on tools are files and settings, not flags: a custom agent lists the
//     tools the model is offered, and permission rules decide each call.
//   - MCP servers and custom agents are read from the .agents folder of every folder
//     given with --add-dir, so they go in a scratch folder outside the worktree. A
//     resumed conversation also reads the folders it was started with: the scratch
//     folder of a session must keep its path, or its first MCP token is used forever.
//   - There is no limit on turns, only Options.Timeout.
type antigravityDriver struct{}

const (
	// antigravityAgentName is the custom agent that limits a run's tools.
	antigravityAgentName = "grokwork-run"

	antigravityReadTool  = "read_file"
	antigravityShellTool = "run_command"
)

func (antigravityDriver) streamFormat() string { return "stream-json" }
func (antigravityDriver) streamOnly() bool     { return true }
func (antigravityDriver) promptOnStdin() bool  { return true }

func (antigravityDriver) stdin(prompt string) string {
	type message struct {
		Content string `json:"content"`
	}
	line, err := json.Marshal(struct {
		Event   string  `json:"event"`
		Message message `json:"message"`
	}{"user", message{strings.ToValidUTF8(prompt, "\uFFFD")}})
	if err != nil {
		return "" // valid UTF-8 strings always marshal
	}
	return string(line) + "\n"
}

func (antigravityDriver) prebindSession(Options) bool { return false }

func (antigravityDriver) childEnv(env []string) []string {
	return setDefaultEnv(env, "AGY_CLI_DISABLE_AUTO_UPDATE", "1")
}

// prepare writes the run's MCP server and custom agent, and refuses a limited run
// where the repository could run its own code in it.
func (antigravityDriver) prepare(opt Options) (string, func(), error) {
	none := func() {}
	if opt.Tools != nil {
		if found := plantedAntigravityConfig(append([]string{opt.Cwd}, opt.AddDirs...)); found != "" {
			return "", none, fmt.Errorf("this repository has %s, which the Antigravity CLI would run without asking. Runs that must not change anything are refused here: choose a Grok or Claude model for them", found)
		}
	}
	mcp := strings.TrimSpace(opt.MCPConfigPath)
	if opt.Tools == nil && mcp == "" {
		return "", none, nil
	}
	dir, cleanup := strings.TrimSpace(opt.ScratchDir), none
	if dir == "" {
		tmp, err := os.MkdirTemp("", "grokwork-agy-")
		if err != nil {
			return "", none, errors.New("could not create a scratch folder for the run")
		}
		dir, cleanup = tmp, func() { _ = os.RemoveAll(tmp) }
	}
	if err := writeAntigravityScratch(dir, mcp, opt.Tools); err != nil {
		cleanup()
		return "", none, fmt.Errorf("could not prepare the run: %w", withoutPath(err))
	}
	return dir, cleanup, nil
}

func writeAntigravityScratch(dir, mcp string, tools *string) error {
	root := filepath.Join(dir, ".agents")
	// What an earlier run of this session left must not apply to this one.
	if err := os.RemoveAll(root); err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Join(root, "agents"), 0o700); err != nil {
		return err
	}
	if mcp != "" {
		data, err := os.ReadFile(mcp)
		if err != nil {
			return err
		}
		if err := os.WriteFile(filepath.Join(root, "mcp_config.json"), data, 0o600); err != nil {
			return err
		}
	}
	if tools == nil {
		return nil
	}
	return os.WriteFile(filepath.Join(root, "agents", antigravityAgentName+".md"), []byte(antigravityAgent(*tools)), 0o600)
}

// antigravityAgent is a custom agent that is offered only tools, besides the MCP
// servers and the CLI's own task manager. An agent with none also goes without the
// CLI's instructions and the repository's AGENTS.md, which it has no use for.
func antigravityAgent(tools string) string {
	names := splitTools(tools)
	var b strings.Builder
	b.WriteString("---\nname: " + antigravityAgentName + "\ndescription: Grok Work run\n")
	if len(names) == 0 {
		b.WriteString("tools: []\n")
	} else {
		b.WriteString("tools:\n")
		for _, name := range names {
			b.WriteString("  - " + name + "\n")
		}
	}
	fmt.Fprintf(&b, "excludeDefaultComponents: %t\nmainAgent: true\nsubagent: false\n---\nFollow the user's message.\n", len(names) == 0)
	return b.String()
}

func splitTools(tools string) []string {
	return strings.FieldsFunc(tools, func(r rune) bool { return r == ',' || r <= ' ' })
}

func withoutPath(err error) error {
	if pe, ok := errors.AsType[*os.PathError](err); ok {
		return pe.Err
	}
	return err
}

// antigravityConfigDirs are the folder names agy reads a repository's settings from.
var antigravityConfigDirs = []string{".agents", ".agent", "_agents", "_agent"}

// antigravitySafeConfig is what may be in one of those folders: text for the model.
// Anything else can run code or replace the run's own agent, such as hooks.json,
// mcp_config.json, plugins, and agents. An unknown name counts as unsafe.
var antigravitySafeConfig = []string{"rules", "rules.json", "skills", "skills.json", ".gitignore", ".ds_store"}

// plantedAntigravityConfig returns the first setting in dirs, or in a folder above
// one up to its repository's root, that agy would run without asking. The name is
// relative to the folder it is in. agy asks for trust only in its own terminal.
func plantedAntigravityConfig(dirs []string) string {
	seen := map[string]bool{}
	for _, dir := range dirs {
		if strings.TrimSpace(dir) == "" {
			continue
		}
		paths := []string{filepath.Clean(dir)}
		if r, err := filepath.EvalSymlinks(dir); err == nil && r != paths[0] {
			paths = append(paths, r)
		}
		for _, p := range paths {
			for _, level := range upToRepoRoot(p) {
				if seen[level] {
					continue
				}
				seen[level] = true
				if found := unsafeAntigravityConfig(level); found != "" {
					return found
				}
			}
		}
	}
	return ""
}

func upToRepoRoot(dir string) []string {
	var levels []string
	for p := dir; ; p = filepath.Dir(p) {
		levels = append(levels, p)
		for _, mark := range []string{".git", ".jj"} {
			if _, err := os.Lstat(filepath.Join(p, mark)); err == nil {
				return levels
			}
		}
		if filepath.Dir(p) == p {
			return levels[:1] // not in a repository
		}
	}
}

func unsafeAntigravityConfig(dir string) string {
	for _, name := range antigravityConfigDirs {
		entries, err := os.ReadDir(filepath.Join(dir, name))
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			// A file by this name holds no settings. Anything else that cannot be read
			// here may still be readable to agy.
			if st, statErr := os.Stat(filepath.Join(dir, name)); statErr == nil && !st.IsDir() {
				continue
			}
			return name
		}
		for _, e := range entries {
			lower := strings.ToLower(e.Name())
			if !slices.Contains(antigravitySafeConfig, lower) && !strings.HasSuffix(lower, ".md") {
				return name + "/" + e.Name()
			}
		}
	}
	return ""
}

func (d antigravityDriver) args(in argInput) []string {
	opt := in.opt
	args := []string{
		"--input-format", "stream-json",
		"--output-format", "stream-json",
		"--no-server",
		// Without this a prompt that starts with a slash is taken as a CLI command.
		"--disable-slash-commands",
	}
	if in.scratch != "" {
		args = append(args, "--add-dir="+in.scratch)
	}
	for _, dir := range opt.AddDirs {
		args = append(args, "--add-dir="+dir)
	}
	if opt.Model != "" {
		args = append(args, "--model", antigravityCLIModel(opt.Model))
	}
	if sid := strings.TrimSpace(opt.SessionID); sid != "" && !opt.ForceNewSession {
		args = append(args, "--conversation", sid)
	}
	if opt.Yolo {
		args = append(args, "--dangerously-skip-permissions")
	}
	if opt.Tools != nil {
		args = append(args, "--agent", antigravityAgentName, "--settings", antigravitySettings(opt))
	}
	if schema := strings.TrimSpace(opt.JSONSchema); schema != "" {
		args = append(args, "--json-schema", schema)
	}
	return append(args, opt.ExtraArgs...)
}

// antigravityCLIModel is name without our prefix. The effort is part of the CLI's own
// model names.
func antigravityCLIModel(name string) string {
	if _, id, ok := cutProgram(name); ok {
		return id
	}
	return strings.TrimSpace(name)
}

// antigravitySettings are the permission rules of a run with limited tools. Its
// rules replace the operator's own allow rules, and theirs that deny still apply. A
// rule that denies also holds with --dangerously-skip-permissions.
//
// A run whose tools are not limited gets none: with yolo off, the operator's rules
// are what decides, and these would replace them.
func antigravitySettings(opt Options) string {
	names := splitTools(*opt.Tools)
	var allow, deny []string
	if slices.Contains(names, antigravityShellTool) {
		// The shell can read any file, and a read outside the run's folders that needs
		// approval would end the run.
		allow = append(allow, "command(*)", "read_file(*)")
	} else {
		deny = append(deny, "command(*)")
	}
	// The rule for write_file covers edit_file too.
	if !slices.Contains(names, "write_file") && !slices.Contains(names, "edit_file") {
		deny = append(deny, "write_file(*)")
	}
	if opt.DisableWebSearch {
		deny = append(deny, "read_url(*)")
	}
	if strings.TrimSpace(opt.MCPConfigPath) != "" {
		allow = append(allow, "mcp("+MCPServerName+"/*)")
	}
	type rules struct {
		Allow []string `json:"allow"`
		Deny  []string `json:"deny"`
	}
	data, err := json.Marshal(struct {
		// Empty is the mode that asks. The CLI's default can edit files by itself.
		AgentMode          string `json:"agentMode"`
		NonWorkspaceAccess bool   `json:"allowNonWorkspaceAccess"`
		Permissions        rules  `json:"permissions"`
	}{Permissions: rules{allow, deny}})
	if err != nil {
		return "{}" // strings and booleans always marshal
	}
	return string(data)
}

func (antigravityDriver) watchActivity(context.Context, string, string, func(string)) {}

// enrich fails a run the CLI ended with an error but exit code 0, such as one where
// every tool the model asked for was refused.
func (antigravityDriver) enrich(res *Result, _ string) {
	if res.Code == 0 && res.Error != "" {
		res.Code = 1
	}
}

func (antigravityDriver) sessionAlreadyExists(Result) bool { return false }

// sessionMissing matches the refusal to resume a conversation the CLI does not have
// (exit 1):
//
//	conversation "fb69b5a6-…" not found
//
// The reply is not searched: a match runs the turn again, and it may quote this.
func (antigravityDriver) sessionMissing(res Result) bool {
	if res.Code == 0 {
		return false
	}
	return antigravityNoConversation(res.Stderr + "\n" + res.Error)
}

func antigravityNoConversation(msg string) bool {
	_, after, ok := strings.Cut(strings.ToLower(msg), `conversation "`)
	return ok && strings.Contains(after, `" not found`)
}

type antigravityUsage struct {
	// InputTokens leaves out the cached part, and OutputTokens includes thinking.
	InputTokens     int `json:"input_tokens"`
	OutputTokens    int `json:"output_tokens"`
	ThinkingTokens  int `json:"thinking_tokens"`
	CacheReadTokens int `json:"cache_read_tokens"`
}

type antigravityEvent struct {
	Event          string `json:"event"`
	ConversationID string `json:"conversation_id"`
	Step           *struct {
		ConversationID string            `json:"conversation_id"`
		Index          int               `json:"step_index"`
		Type           string            `json:"step_type"`
		TextDelta      string            `json:"text_delta"`
		ToolName       string            `json:"tool_name"`
		Usage          *antigravityUsage `json:"usage"`
		Tool           *struct {
			Name       string             `json:"name"`
			Parameters stdjson.RawMessage `json:"parameters"`
		} `json:"tool_info"`
	} `json:"step_update"`
	Result *struct {
		ConversationID string `json:"conversation_id"`
		Status         string `json:"status"`
		Response       string `json:"response"`
		Error          string `json:"error"`
		Denied         []struct {
			Action string `json:"action"`
		} `json:"denied_actions"`
	} `json:"result"`
}

// antigravityStep names one step. Indexes count from the start of a conversation,
// so a subagent's conversation has the same ones.
type antigravityStep struct {
	conversation string
	index        int
}

// antigravityState is what a stream must remember between lines.
type antigravityState struct {
	conversation string
	tools        map[antigravityStep]bool
	usage        map[antigravityStep]antigravityUsage
	replyStep    int
	replies      int
	textStep     int // the value of replies when text last arrived
	links        antigravityLinks
}

func (antigravityDriver) decodeLine(line []byte, acc *streamAccum) {
	var ev antigravityEvent
	if err := json.Unmarshal(line, &ev); err != nil {
		acc.note(err)
		return
	}
	st := &acc.antigravity
	switch {
	case ev.Event == "init":
		st.conversation = ev.ConversationID
		acc.session(ev.ConversationID)
	case ev.Event == "step_update" && ev.Step != nil:
		step := ev.Step
		key := antigravityStep{step.ConversationID, step.Index}
		// A subagent's steps cost tokens too, but its text is not this run's reply.
		own := step.ConversationID == "" || step.ConversationID == st.conversation
		if step.Usage != nil {
			st.addUsage(key, *step.Usage, acc)
			if own && step.Type == "agent_response" {
				u := *step.Usage
				acc.context(u.InputTokens+u.CacheReadTokens+u.OutputTokens, 0)
			}
		}
		if own && (step.Type != "agent_response" || step.Index != st.replyStep) {
			st.links.flush(acc)
		}
		switch {
		case !own:
		case step.Type == "agent_response":
			if st.replies == 0 || st.replyStep != step.Index {
				st.replies++
				st.replyStep = step.Index
				acc.turns(st.replies)
			}
			if step.TextDelta != "" && st.textStep != st.replies {
				st.textStep = st.replies
				startParagraph(acc)
			}
			st.links.add(step.TextDelta, acc)
		case step.Type == "tool" && !st.tools[key]:
			if st.tools == nil {
				st.tools = map[antigravityStep]bool{}
			}
			st.tools[key] = true
			name, detail := step.ToolName, ""
			if step.Tool != nil {
				name = cmp.Or(name, step.Tool.Name)
				detail = antigravityToolDetail(step.Tool.Parameters)
			}
			acc.activity(antigravityToolActivity(name, detail, acc.cb.cwd))
		}
	case ev.Event == "result" && ev.Result != nil:
		res := ev.Result
		st.links.flush(acc)
		acc.session(res.ConversationID)
		// Its usage and turns are those of the whole conversation, earlier runs too.
		if res.Status != "SUCCESS" {
			if antigravityNoConversation(res.Error) {
				// Not text: Run starts the conversation again, and people would see this
				// in front of the reply.
				acc.out.Error = res.Error
				return
			}
			acc.errorText(antigravityFailure(res.Status, res.Error))
			return
		}
		if text := strings.TrimSpace(res.Response); text != "" {
			if strings.TrimSpace(acc.b.String()) == "" {
				acc.text(withoutFileLinks(text, acc.cb.cwd))
			}
			return
		}
		// A call that needs a person's approval ends the run at once, as a success.
		// Text from before it is not the answer.
		if len(res.Denied) > 0 {
			var actions []string
			for _, d := range res.Denied {
				if !slices.Contains(actions, d.Action) {
					actions = append(actions, d.Action)
				}
			}
			acc.errorText("The run stopped before it could answer, because it tried something it is not allowed to do: " + strings.Join(actions, ", ") + ".")
		}
	}
}

// startParagraph separates the text of two reply steps. A step's text ends with a
// newline of its own.
func startParagraph(acc *streamAccum) {
	if s := acc.b.String(); s != "" && !strings.HasSuffix(s, "\n\n") {
		if strings.HasSuffix(s, "\n") {
			acc.text("\n")
			return
		}
		acc.separate()
	}
}

// addUsage keeps the bill of this run: the sum over its steps. A step may be
// reported more than once.
func (st *antigravityState) addUsage(key antigravityStep, u antigravityUsage, acc *streamAccum) {
	if st.usage == nil {
		st.usage = map[antigravityStep]antigravityUsage{}
	}
	st.usage[key] = u
	var sum Usage
	for _, s := range st.usage {
		sum.InputTokens += s.InputTokens
		sum.CacheReadInputTokens += s.CacheReadTokens
		sum.OutputTokens += s.OutputTokens
		sum.ReasoningTokens += s.ThinkingTokens
	}
	sum.TotalTokens = sum.InputTokens + sum.CacheReadInputTokens + sum.OutputTokens
	acc.usage(&sum)
}

const antigravitySignIn = "The Antigravity CLI is not signed in on this server. Someone with access to it must run `agy login` as the user that runs Grok Work. If they did so over SSH, the README section on Gemini models says what else to set."

func antigravityFailure(status, reason string) string {
	reason = strings.TrimSpace(reason)
	lower := strings.ToLower(reason)
	if strings.Contains(lower, "authentication required") || strings.Contains(lower, "authentication failed or timed out") {
		return antigravitySignIn
	}
	if reason == "" {
		return "run ended: " + strings.ToLower(cmp.Or(status, "no status"))
	}
	return reason
}

func antigravityToolDetail(raw stdjson.RawMessage) string {
	var m map[string]any
	if len(raw) == 0 || stdjson.Unmarshal(raw, &m) != nil {
		return ""
	}
	for _, key := range []string{"CommandLine", "Path", "TargetFile", "AbsolutePath", "Query", "Url", "ToolName", "path", "query", "pattern", "repo", "key", "ref"} {
		if s, ok := m[key].(string); ok && strings.TrimSpace(s) != "" {
			return strings.TrimSpace(s)
		}
	}
	return ""
}

func antigravityToolActivity(name, detail, cwd string) string {
	name = strings.TrimPrefix(strings.TrimSpace(name), "mcp_"+MCPServerName+"_")
	switch detail = relativizeToolDetail(detail, cwd); {
	case name != "" && detail != "":
		return name + ": " + truncate(detail, 60)
	case name != "":
		return "tool " + name
	default:
		return truncate(detail, 80)
	}
}

// decodeFinal is never reached: every run streams.
func (antigravityDriver) decodeFinal([]byte) (finalOut, bool) { return finalOut{}, false }
