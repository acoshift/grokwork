package grokrun

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
)

// grokDriver runs the `grok` CLI (Grok Build headless).
type grokDriver struct{}

func (grokDriver) streamFormat() string { return "streaming-json" }
func (grokDriver) streamOnly() bool     { return false }
func (grokDriver) promptOnStdin() bool  { return false }

func (grokDriver) stdin(string) string { return "" }

func (grokDriver) prepare(Options) (string, func(), error) { return "", func() {}, nil }

// prebindSession is true when activity is wanted: streaming-json carries no tool
// events, so the session id must be known up front to tail updates.jsonl.
func (grokDriver) prebindSession(opt Options) bool { return opt.OnActivity != nil }

func (grokDriver) childEnv(env []string) []string { return env }

func (grokDriver) args(in argInput) []string {
	opt := in.opt
	args := []string{
		"--prompt-file", in.promptPath,
		"--verbatim",
		"--cwd", opt.Cwd,
		"--output-format", in.format,
		"--max-turns", fmt.Sprintf("%d", opt.MaxTurns),
		"--no-auto-update",
	}
	if opt.Yolo {
		args = append(args, "--yolo")
	}
	for _, dir := range opt.AddDirs {
		args = append(args, "--add-dir", dir)
	}
	if opt.Model != "" {
		model, effort := grokCLIModel(opt.Model)
		args = append(args, "-m", model)
		if effort != "" {
			args = append(args, "--effort", effort)
		}
	}
	if opt.SessionID != "" {
		if opt.ForceNewSession {
			args = append(args, "-s", opt.SessionID)
		} else {
			args = append(args, "--resume", opt.SessionID)
		}
	} else if in.prebound && in.runSessionID != "" {
		args = append(args, "-s", in.runSessionID)
	}
	args = append(args, toolFlags(opt.Tools, opt.AllowMCP)...)
	if deny := strings.TrimSpace(opt.DisallowedTools); deny != "" {
		args = append(args, "--disallowed-tools", deny)
	}
	if opt.NoSubagents {
		args = append(args, "--no-subagents")
	}
	if opt.NoPlan {
		args = append(args, "--no-plan")
	}
	if opt.NoMemory {
		args = append(args, "--no-memory")
	}
	if opt.DisableWebSearch {
		args = append(args, "--disable-web-search")
	}
	if schema := strings.TrimSpace(opt.JSONSchema); schema != "" {
		args = append(args, "--json-schema", schema)
	}
	return append(args, opt.ExtraArgs...)
}

func (grokDriver) watchActivity(ctx context.Context, cwd, sessionID string, onActivity func(string)) {
	watchSessionTools(ctx, cwd, sessionID, onActivity)
}

func (grokDriver) enrich(res *Result, cwd string) { enrichContext(res, cwd) }

// sessionAlreadyExists is always false: grok's -s is create-or-attach.
func (grokDriver) sessionAlreadyExists(Result) bool { return false }

// sessionMissing matches grok's refusal to resume an id it has no session for.
// Observed shape (exit 1, stderr and an error event):
//
//	Error: No session found with ID: d12b9891-…. Sessions saved to the …
//
// A first run that is stopped early or cannot start leaves its prebound id
// behind without a session, and every later run would fail on it. Only stderr
// counts: a match runs the turn again, and the reply may quote this very text.
func (grokDriver) sessionMissing(res Result) bool {
	return res.Code != 0 && strings.Contains(strings.ToLower(res.Stderr), "no session found with id")
}

func (grokDriver) decodeLine(line []byte, acc *streamAccum) {
	var ev streamEvent
	if err := json.Unmarshal(line, &ev); err != nil {
		acc.note(err)
		return
	}
	switch strings.ToLower(ev.Type) {
	case "text":
		acc.delta(firstNonEmpty(ev.Data, ev.Text))
	case "thought":
		acc.thought(firstNonEmpty(ev.Data, ev.Text))
	case "tool", "tool_call", "tool_use", "tool_start", "status":
		acc.activity(activityLine(ev))
		acc.session(ev.SessionID)
	case "max_turns_reached":
		acc.maxTurns()
		acc.session(ev.SessionID)
		acc.usage(ev.Usage)
		acc.turns(ev.NumTurns)
	case "end":
		acc.session(ev.SessionID)
		acc.usage(ev.Usage)
		acc.turns(ev.NumTurns)
	case "error":
		acc.errorText(firstNonEmpty(ev.Message, ev.Data, ev.Text))
		acc.usage(ev.Usage)
		acc.turns(ev.NumTurns)
		acc.session(ev.SessionID)
	default:
		// Soft-show unknown events that look like tool activity.
		if strings.Contains(strings.ToLower(ev.Type), "tool") {
			acc.activity(activityLine(ev))
		}
		acc.session(ev.SessionID)
	}
}

func (grokDriver) decodeFinal(stdout []byte) (finalOut, bool) {
	var parsed jsonOut
	if err := json.Unmarshal(stdout, &parsed); err != nil {
		return finalOut{}, false
	}
	out := finalOut{
		SessionID: parsed.SessionID,
		Usage:     parsed.Usage,
		NumTurns:  parsed.NumTurns,
	}
	switch {
	case parsed.Type == "error":
		out.Text = parsed.Message
		out.Error = parsed.Message
	default:
		out.Text = parsed.Text
	}
	return out, true
}

// effortSuffixes is longest-first so "xhigh" is not parsed as "high".
var effortSuffixes = []string{"xhigh", "medium", "high", "low", "max"}

// splitEffortSuffix peels a trailing effort token off a picker/stamp name.
// Grok and Claude take effort as --effort.
func splitEffortSuffix(name string) (base, effort string) {
	name = strings.TrimSpace(name)
	if name == "" {
		return "", ""
	}
	lower := strings.ToLower(name)
	for _, e := range effortSuffixes {
		if rest, ok := strings.CutSuffix(lower, "-"+e); ok {
			return name[:len(rest)], e
		}
	}
	return name, ""
}

// grokClaudePrefix starts our name for a Claude model that runs on the grok CLI. The
// CLI knows it without the "grok-", a name that AgentForModel gives to Claude Code.
// The prefix stays in RateModel: another account pays, so the price is its own row.
const grokClaudePrefix = "grok-claude-"

// grokFastModel is our name for Grok 4.7 Fast. CLI 2.0.31 refuses it, and has one id
// for each effort instead: grok-4.7-high-fast.
const grokFastModel = "grok-4.7-build-fast"

// grokCLIModel maps a picker/stamp name onto the grok CLI's -m value and an
// optional --effort. The CLI catalog is model ids only (`grok models` lists
// grok-4.7, grok-4.6, grok-4.5); effort is a flag. Only Grok 4.7 Fast has the
// effort in its id (grokFastModel). A retired cursor-grok-* alias is rewritten
// to that grok id first; any other cursor-only id is dropped so -m is omitted.
// grok-claude-opus-5-6-low becomes claude-opus-5-6 with effort low.
func grokCLIModel(name string) (model, effort string) {
	name = strings.TrimSpace(name)
	if name == "" {
		return "", ""
	}
	if _, id, ok := cutProgram(name); ok {
		base, effort := splitEffortSuffix(id)
		return strings.ToLower(base), effort
	}
	if next, changed := MigrateRetiredCursorModel(name); changed {
		name = next
	}
	if lower := strings.ToLower(name); strings.HasPrefix(lower, grokClaudePrefix) {
		name = strings.TrimPrefix(lower, "grok-")
	}
	if name == "" {
		return "", ""
	}
	base, effort := splitEffortSuffix(name)
	if effort == "" {
		return name, ""
	}
	base = strings.ToLower(base)
	if base == grokFastModel {
		return "grok-4.7-" + effort + "-fast", ""
	}
	return base, effort
}

// RateModel is the name rates are stored and looked up under. The picker aliases
// of every CLI share the unsuffixed catalog id (grok-4.6-xhigh → grok-4.6).
// Retired cursor-agent ids are left alone so an existing rate row still matches
// the name a past turn recorded.
func RateModel(name string) string {
	name = strings.ToLower(strings.TrimSpace(name))
	if name == "" {
		return ""
	}
	if _, ok := AgentForModel(name); !ok {
		return name
	}
	base, effort := splitEffortSuffix(name)
	if effort == "" {
		return name
	}
	return strings.ToLower(strings.TrimSpace(base))
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if v != "" {
			return v
		}
	}
	return ""
}
