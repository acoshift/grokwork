package grokrun

import "strings"

// Agent selects which coding CLI backs a run. The zero value is AgentGrok so
// existing callers that never set Options.Agent keep their behavior.
//
// cursor-agent used to be a third CLI. It merged into the grok CLI, so a stored
// "cursor" stamp is not an agent anymore — see RetiredCursorAgent.
type Agent string

const (
	AgentGrok   Agent = "grok"
	AgentClaude Agent = "claude"
	// AgentAntigravity is Google's agy CLI, which runs the Gemini models.
	AgentAntigravity Agent = "antigravity"
)

// Agents lists every coding CLI. A new one needs a case in each switch on an Agent:
// the default is grok, so a missing case runs it as grok without an error.
// TestEveryAgentIsHandled covers the ones in this package.
func Agents() []Agent { return []Agent{AgentGrok, AgentClaude, AgentAntigravity} }

// ParseAgent normalizes user/config input. Empty means "unset" and resolves to
// AgentGrok; ok is false for anything unrecognized so callers can reject typos
// instead of silently falling back. "cursor" and "cursor-agent" are unrecognized:
// those sessions are migrated by RetiredCursorAgent, not accepted as a CLI.
func ParseAgent(s string) (Agent, bool) {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "", "grok":
		return AgentGrok, true
	case "claude", "cc", "claude-code":
		return AgentClaude, true
	case "antigravity", "agy", "gemini":
		return AgentAntigravity, true
	default:
		return AgentGrok, false
	}
}

// RetiredCursorAgent reports a stored agent name from the removed cursor-agent
// CLI. Callers run that session on grok and rewrite its model with
// MigrateRetiredCursorModel. The name is not a selectable agent.
func RetiredCursorAgent(s string) bool {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "cursor", "cursor-agent":
		return true
	default:
		return false
	}
}

// claudeModelMarkers are substrings that identify a Claude model. The CLI's own
// aliases are bare words ("opus", "sonnet", "fable"), and third-party hosts use
// vendor-prefixed ids ("us.anthropic.claude-sonnet-4-5-…"), so both shapes match.
var claudeModelMarkers = []string{"claude", "anthropic", "opus", "sonnet", "haiku", "fable"}

// antigravityModelMarker identifies a Gemini model.
const antigravityModelMarker = "gemini"

// retiredCursorModelMarkers are substrings of catalog ids that belonged only to
// cursor-agent. Checked before grok/claude because those ids reuse vendor
// spellings (cursor-grok-*, claude-*-thinking-*). An unrecognized name is not
// guessed onto either remaining CLI. "gpt-" is deliberately absent: a
// hand-edited custom id such as gpt-9 must stay a pass-through, not a wipe.
var retiredCursorModelMarkers = []string{"cursor", "thinking", "composer", "glm", "kimi"}

// AgentForModel infers which CLI owns a model name.
//
// This is a heuristic over names neither vendor guarantees to keep
// distinguishable — the Claude aliases in particular are generic words. So an
// unrecognized name returns ok=false rather than guessing, and callers fall back
// to the explicitly configured agent. Never treat !ok as "grok".
func AgentForModel(model string) (Agent, bool) {
	m := strings.ToLower(strings.TrimSpace(model))
	if m == "" {
		return "", false
	}
	// Curated names win first so a listed id cannot be stolen by a marker that
	// happens to appear in some other spelling.
	for _, opt := range ModelOptions() {
		if strings.EqualFold(opt.Value, m) {
			return opt.Agent, true
		}
	}
	if a, _, ok := cutProgram(m); ok {
		return a, true
	}
	if retiredCursorModelName(m) {
		return "", false
	}
	// grok before Claude so a vendor-qualified name that happens to contain a
	// Claude marker still resolves to grok.
	if strings.Contains(m, "grok") {
		return AgentGrok, true
	}
	for _, marker := range claudeModelMarkers {
		if strings.Contains(m, marker) {
			return AgentClaude, true
		}
	}
	if strings.Contains(m, antigravityModelMarker) {
		return AgentAntigravity, true
	}
	return "", false
}

func retiredCursorModelName(m string) bool {
	for _, marker := range retiredCursorModelMarkers {
		if strings.Contains(m, marker) {
			return true
		}
	}
	return false
}

// MigrateRetiredCursorModel maps a cursor-agent model stamp onto the grok CLI.
// cursor-grok-4.7-high becomes grok-4.7-high (the same catalog id, without the
// prefix that existed only to keep the two CLIs apart). Every other cursor-only
// id is dropped so grok uses its own default instead of rejecting a name it
// does not have. changed is false when name is left as stored.
func MigrateRetiredCursorModel(name string) (next string, changed bool) {
	raw := strings.TrimSpace(name)
	if raw == "" {
		return "", false
	}
	if _, _, ok := cutProgram(raw); ok {
		return raw, false
	}
	lower := strings.ToLower(raw)
	if rest, ok := strings.CutPrefix(lower, "cursor-grok-"); ok && rest != "" {
		return "grok-" + rest, true
	}
	if retiredCursorModelName(lower) {
		return "", true
	}
	return raw, false
}

// ModelOption is one selectable model for the config UI.
type ModelOption struct {
	// Value is passed to the CLI's model flag verbatim.
	Value string
	Label string
	// Agent is the CLI this name belongs to, and must match what AgentForModel
	// infers — TestModelOptionsMatchInference pins that.
	Agent Agent
}

// ModelOptions is the curated list offered in the config UI, newest first per
// agent. It lives next to AgentForModel so the two cannot drift: a name added
// here that the inference table does not recognize fails the tests.
//
// Only pinned vendor ids are listed — no rolling aliases like "opus"/"sonnet".
// The CLIs also accept names not listed here. Admins add those in Settings
// (config.CustomModels, CustomModelName), so ask config.ModelOptions for what
// people can choose. The config page also keeps whatever is already in
// config.json as a selectable option, so a hand-edited value survives a save.
func ModelOptions() []ModelOption {
	return []ModelOption{
		// grok. `grok models` lists catalog ids (grok-4.7, grok-4.6, grok-4.5).
		// Each name appends an effort that id advertises. grokCLIModel passes
		// -m <id> --effort <level>. grok-4.7-build-fast is Grok 4.7 Fast, which
		// the CLI now calls grok-4.7-<effort>-fast. Our name stays, because saved
		// sessions, settings, and prices use it, and its rate key is its own
		// (RateModel), not grok-4.7.
		{Value: "grok-4.7-xhigh", Label: "grok-4.7-xhigh", Agent: AgentGrok},
		{Value: "grok-4.7-high", Label: "grok-4.7-high", Agent: AgentGrok},
		{Value: "grok-4.7-medium", Label: "grok-4.7-medium", Agent: AgentGrok},
		{Value: "grok-4.7-low", Label: "grok-4.7-low", Agent: AgentGrok},
		{Value: "grok-4.7-build-fast-xhigh", Label: "grok-4.7-build-fast-xhigh", Agent: AgentGrok},
		{Value: "grok-4.7-build-fast-high", Label: "grok-4.7-build-fast-high", Agent: AgentGrok},
		{Value: "grok-4.7-build-fast-medium", Label: "grok-4.7-build-fast-medium", Agent: AgentGrok},
		{Value: "grok-4.7-build-fast-low", Label: "grok-4.7-build-fast-low", Agent: AgentGrok},
		{Value: "grok-4.6-xhigh", Label: "grok-4.6-xhigh", Agent: AgentGrok},
		{Value: "grok-4.6-high", Label: "grok-4.6-high", Agent: AgentGrok},
		{Value: "grok-4.6-medium", Label: "grok-4.6-medium", Agent: AgentGrok},
		{Value: "grok-4.6-low", Label: "grok-4.6-low", Agent: AgentGrok},
		{Value: "grok-4.5-high", Label: "grok-4.5-high", Agent: AgentGrok},
		{Value: "grok-4.5-medium", Label: "grok-4.5-medium", Agent: AgentGrok},
		{Value: "grok-4.5-low", Label: "grok-4.5-low", Agent: AgentGrok},
		// The grok CLI also offers Claude models, paid by the grok account. They
		// carry a "grok-" prefix here (grokClaudePrefix), because the plain names
		// belong to Claude Code.
		{Value: "grok-claude-opus-5-6-medium", Label: "grok-claude-opus-5-6-medium", Agent: AgentGrok},
		{Value: "grok-claude-opus-5-6-low", Label: "grok-claude-opus-5-6-low", Agent: AgentGrok},

		// claude (Claude Code CLI). Every name carries -high / -xhigh,
		// and the latest Opus and Sonnet also -medium / -low:
		// claudeCLIModel passes --model <base> --effort <level>. Rates key
		// on the unsuffixed base.
		{Value: "claude-fable-5-2-xhigh", Label: "claude-fable-5-2-xhigh", Agent: AgentClaude},
		{Value: "claude-fable-5-2-high", Label: "claude-fable-5-2-high", Agent: AgentClaude},
		{Value: "claude-fable-5-1-xhigh", Label: "claude-fable-5-1-xhigh", Agent: AgentClaude},
		{Value: "claude-fable-5-1-high", Label: "claude-fable-5-1-high", Agent: AgentClaude},
		{Value: "claude-opus-5-6-xhigh", Label: "claude-opus-5-6-xhigh", Agent: AgentClaude},
		{Value: "claude-opus-5-6-high", Label: "claude-opus-5-6-high", Agent: AgentClaude},
		{Value: "claude-opus-5-6-medium", Label: "claude-opus-5-6-medium", Agent: AgentClaude},
		{Value: "claude-opus-5-6-low", Label: "claude-opus-5-6-low", Agent: AgentClaude},
		{Value: "claude-opus-5-5-xhigh", Label: "claude-opus-5-5-xhigh", Agent: AgentClaude},
		{Value: "claude-opus-5-5-high", Label: "claude-opus-5-5-high", Agent: AgentClaude},
		{Value: "claude-opus-5-xhigh", Label: "claude-opus-5-xhigh", Agent: AgentClaude},
		{Value: "claude-opus-5-high", Label: "claude-opus-5-high", Agent: AgentClaude},
		{Value: "claude-opus-4-8-xhigh", Label: "claude-opus-4-8-xhigh", Agent: AgentClaude},
		{Value: "claude-opus-4-8-high", Label: "claude-opus-4-8-high", Agent: AgentClaude},
		{Value: "claude-sonnet-5-6-xhigh", Label: "claude-sonnet-5-6-xhigh", Agent: AgentClaude},
		{Value: "claude-sonnet-5-6-high", Label: "claude-sonnet-5-6-high", Agent: AgentClaude},
		{Value: "claude-sonnet-5-6-medium", Label: "claude-sonnet-5-6-medium", Agent: AgentClaude},
		{Value: "claude-sonnet-5-6-low", Label: "claude-sonnet-5-6-low", Agent: AgentClaude},
		{Value: "claude-sonnet-5-5-xhigh", Label: "claude-sonnet-5-5-xhigh", Agent: AgentClaude},
		{Value: "claude-sonnet-5-5-high", Label: "claude-sonnet-5-5-high", Agent: AgentClaude},
		{Value: "claude-sonnet-5-xhigh", Label: "claude-sonnet-5-xhigh", Agent: AgentClaude},
		{Value: "claude-sonnet-5-high", Label: "claude-sonnet-5-high", Agent: AgentClaude},
		{Value: "claude-haiku-5-5-xhigh", Label: "claude-haiku-5-5-xhigh", Agent: AgentClaude},
		{Value: "claude-haiku-5-5-high", Label: "claude-haiku-5-5-high", Agent: AgentClaude},
		{Value: "claude-haiku-4-5-xhigh", Label: "claude-haiku-4-5-xhigh", Agent: AgentClaude},
		{Value: "claude-haiku-4-5-high", Label: "claude-haiku-4-5-high", Agent: AgentClaude},
		{Value: "claude-fable-5-xhigh", Label: "claude-fable-5-xhigh", Agent: AgentClaude},
		{Value: "claude-fable-5-high", Label: "claude-fable-5-high", Agent: AgentClaude},

		// antigravity (agy CLI). `agy models` lists these names with the effort in
		// them, and the whole name is passed to --model. Which ones an account can use
		// depends on its plan; agy refuses the others by name.
		{Value: "gemini-4-neon-xhigh", Label: "gemini-4-neon-xhigh", Agent: AgentAntigravity},
		{Value: "gemini-4-neon-high", Label: "gemini-4-neon-high", Agent: AgentAntigravity},
		{Value: "gemini-4-neon-medium", Label: "gemini-4-neon-medium", Agent: AgentAntigravity},
		{Value: "gemini-4-neon-low", Label: "gemini-4-neon-low", Agent: AgentAntigravity},
		{Value: "gemini-4-carbon-high", Label: "gemini-4-carbon-high", Agent: AgentAntigravity},
		{Value: "gemini-4-carbon-medium", Label: "gemini-4-carbon-medium", Agent: AgentAntigravity},
		{Value: "gemini-4-carbon-low", Label: "gemini-4-carbon-low", Agent: AgentAntigravity},
		{Value: "gemini-helium-xhigh", Label: "gemini-helium-xhigh", Agent: AgentAntigravity},
		{Value: "gemini-helium-high", Label: "gemini-helium-high", Agent: AgentAntigravity},
		{Value: "gemini-helium-medium", Label: "gemini-helium-medium", Agent: AgentAntigravity},
		{Value: "gemini-helium-low", Label: "gemini-helium-low", Agent: AgentAntigravity},
		{Value: "gemini-4-hydrogen-xhigh", Label: "gemini-4-hydrogen-xhigh", Agent: AgentAntigravity},
		{Value: "gemini-4-hydrogen-high", Label: "gemini-4-hydrogen-high", Agent: AgentAntigravity},
		{Value: "gemini-4-hydrogen-medium", Label: "gemini-4-hydrogen-medium", Agent: AgentAntigravity},
		{Value: "gemini-4-hydrogen-low", Label: "gemini-4-hydrogen-low", Agent: AgentAntigravity},
		{Value: "gemini-pro-orchestrator-neon", Label: "gemini-pro-orchestrator-neon", Agent: AgentAntigravity},
		{Value: "gemini-pro-orchestrator", Label: "gemini-pro-orchestrator", Agent: AgentAntigravity},
	}
}

// IsKnownModel reports whether name is one of the curated options.
func IsKnownModel(name string) bool {
	name = strings.TrimSpace(name)
	for _, opt := range ModelOptions() {
		if opt.Value == name {
			return true
		}
	}
	return false
}

// Resolve maps the zero value to the default agent.
func (a Agent) Resolve() Agent {
	if a == "" {
		return AgentGrok
	}
	return a
}

func (a Agent) String() string { return string(a.Resolve()) }

// Label is the display name for Discord cards and the web UI.
func (a Agent) Label() string {
	switch a.Resolve() {
	case AgentClaude:
		return "Claude"
	case AgentAntigravity:
		return "Gemini"
	default:
		return "Grok"
	}
}

// Limitations is the operator-facing caveat for this CLI, shown next to the
// model picker. Empty means the harness has nothing the picker must warn
// about. Keep this in lockstep with mcpCapsForRun: grok investigate cannot
// allow one named MCP server (--deny MCPTool) unless the project sets
// agentMCPAlways.
func (a Agent) Limitations() string {
	switch a.Resolve() {
	case AgentGrok:
		return "Investigate cannot use grokwork MCP (the CLI cannot allow one named server). Ship and Fix still attach MCP."
	case AgentAntigravity:
		return "Uses this server's Antigravity sign-in. Investigate, plan, and other read-only runs are refused in repositories that have Antigravity hooks, plugins, agents, or MCP servers."
	default:
		return ""
	}
}

// LimitationsForModel is Limitations of the CLI that owns model, or of
// fallback when the name identifies no CLI.
func LimitationsForModel(model string, fallback Agent) string {
	if a, ok := AgentForModel(model); ok {
		return a.Limitations()
	}
	return fallback.Limitations()
}

// SessionLabel names the durable session in user-facing copy ("the Grok
// session", "the Claude session").
func (a Agent) SessionLabel() string { return a.Label() + " session" }

// DefaultInvestigateTools is the file-only allowlist for investigate runs.
// Tool names are agent-specific vocabulary and are not interchangeable.
// Shell is added separately when the actor may use diagnostics (see
// InvestigateTools). Project investigateTools may override for grok when shell
// is allowed.
func (a Agent) DefaultInvestigateTools() string {
	switch a.Resolve() {
	case AgentClaude:
		return "Read,Grep,Glob,Write"
	case AgentAntigravity:
		// It has no tool that lists or searches files. See SearchesFiles. Files for
		// people go through the grokwork MCP server.
		return antigravityReadTool
	default:
		return "read_file,grep,write_file"
	}
}

// ShellInvestigateTool is the agent-specific shell tool name, or empty if none.
func (a Agent) ShellInvestigateTool() string {
	switch a.Resolve() {
	case AgentClaude:
		return "Bash"
	case AgentAntigravity:
		return antigravityShellTool
	default:
		return "run_terminal_command"
	}
}

// InvestigateTools returns the investigate allowlist for this agent.
// When shell is true, the diagnostic shell tool is included (not a sandbox —
// mutate intent stays prompt-enforced, apart from GitHub: see internal/ghread).
func (a Agent) InvestigateTools(shell bool) string {
	base := a.DefaultInvestigateTools()
	if !shell {
		return base
	}
	sh := a.ShellInvestigateTool()
	if sh == "" {
		return base
	}
	return base + "," + sh
}

// ExplainTools is the read-only file allowlist for explain runs.
// Grep/read/list so the agent can inspect the repo; no write, no shell.
// Project investigateTools must not apply — an override that listed Bash
// would re-open host shell on a customer-draft turn.
func (a Agent) ExplainTools() string {
	switch a.Resolve() {
	case AgentClaude:
		return "Read,Grep,Glob"
	case AgentAntigravity:
		return antigravityReadTool
	default:
		return "read_file,list_dir,grep"
	}
}

// SearchesFiles reports whether the CLI can list and search files without a shell.
// One that cannot needs the repo_list and repo_search MCP tools for that.
func (a Agent) SearchesFiles() bool { return a.Resolve() != AgentAntigravity }

// AttachesOnlyOurMCP reports whether a run with limited tools can use the grokwork
// MCP server without also getting the servers in the operator's own settings.
func (a Agent) AttachesOnlyOurMCP() bool { return a.Resolve() != AgentGrok }

// MakesSessionIDs reports whether the CLI names a new session itself, so that the
// caller learns the id from Options.OnSessionID instead of choosing it.
func (a Agent) MakesSessionIDs() bool { return a.Resolve() == AgentAntigravity }

// DefaultBin is the binary name looked up on PATH when config leaves it unset.
func (a Agent) DefaultBin() string {
	switch a.Resolve() {
	case AgentClaude:
		return "claude"
	case AgentAntigravity:
		return "agy"
	default:
		return "grok"
	}
}

// CLI is the resolved binary and model for one agent. Agent, binary, and model
// name always travel together — a grok model name is meaningless to claude and
// vice versa — so helpers take this instead of three loose strings.
type CLI struct {
	Agent Agent
	Bin   string
	Model string
	// Env is the child environment. nil means the host's, without its credentials.
	Env []string
	// OnResult gets the result of a one-off call whose function returns only the
	// answer (SummarizeTitle, ClassifyTask, SuggestConflictResolution), because such a
	// call costs money too.
	OnResult func(Result)
}

func (c CLI) report(r Result) {
	if c.OnResult != nil {
		c.OnResult(r)
	}
}

// Resolved fills in the default binary when Bin is unset.
func (c CLI) Resolved() CLI {
	c.Agent = c.Agent.Resolve()
	if strings.TrimSpace(c.Bin) == "" {
		c.Bin = c.Agent.DefaultBin()
	}
	return c
}

func (a Agent) driver() driver {
	switch a.Resolve() {
	case AgentClaude:
		return claudeDriver{}
	case AgentAntigravity:
		return antigravityDriver{}
	default:
		return grokDriver{}
	}
}
