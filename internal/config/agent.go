package config

import (
	"fmt"
	"slices"
	"strings"

	"github.com/acoshift/grokwork/internal/grokrun"
)

// AgentCLI is the resolved invocation for one agent: which binary to exec, which
// model to ask for, and which extra flags to append.
type AgentCLI struct {
	Agent     grokrun.Agent
	Bin       string
	Model     string
	ExtraArgs []string
}

// CLI is the grokrun view of this invocation.
func (a AgentCLI) CLI() grokrun.CLI {
	return grokrun.CLI{Agent: a.Agent, Bin: a.Bin, Model: a.Model}
}

// Model settings are shared across agents: `model` and `summarizeModel` hold a
// name from any supported CLI, and grokrun.AgentForModel decides which CLI it
// belongs to. Two rules keep that from doing damage:
//
//  1. A name it does not recognize never guesses — it falls back to the
//     configured `agent`, and the CLI itself reports an unknown model loudly.
//  2. Inference only chooses the agent for sessions that have not stamped one.
//     A stamped session keeps its CLI (its session id is not portable), and a
//     model belonging to a different agent is simply not passed, so that run
//     uses its own CLI's default model. Editing `model` therefore never
//     invalidates an existing thread's transcript.

// DefaultAgent is the agent for sessions that have not stamped one: the agent
// that owns `model`, or the explicitly configured `agent` when the model name
// identifies nothing.
func (c *Config) DefaultAgent() grokrun.Agent {
	if c == nil {
		return grokrun.AgentGrok
	}
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.defaultAgentLocked()
}

func (c *Config) defaultAgentLocked() grokrun.Agent {
	if c.modelAllowedLocked(c.Model) {
		if a, ok := grokrun.AgentForModel(c.Model); ok {
			return a
		}
	}
	agent, _ := grokrun.ParseAgent(c.Agent)
	return agent
}

// ModelAgent reports which agent owns the configured task model, and whether the
// name identified one at all. The web UI shows this so the derived agent is never
// a mystery.
func (c *Config) ModelAgent() (grokrun.Agent, bool) {
	if c == nil {
		return grokrun.AgentGrok, false
	}
	c.mu.RLock()
	defer c.mu.RUnlock()
	return grokrun.AgentForModel(c.Model)
}

// SummarizeModelAgent is ModelAgent for the thread-title model.
func (c *Config) SummarizeModelAgent() (grokrun.Agent, bool) {
	if c == nil {
		return grokrun.AgentGrok, false
	}
	c.mu.RLock()
	defer c.mu.RUnlock()
	return grokrun.AgentForModel(c.SummarizeModel)
}

// TaskModel is the configured task model. Empty means "let the CLI pick".
func (c *Config) TaskModel() string {
	if c == nil {
		return ""
	}
	c.mu.RLock()
	defer c.mu.RUnlock()
	return strings.TrimSpace(c.Model)
}

// EffectiveReviewModel is the model a review session runs on when the dispatch UI
// does not name one: the configured review model, else the task model. Empty means
// "let the CLI pick", same as Model.
//
// It must agree with ReviewAgentCLI("") — this is what the dispatch modal renders as
// its "Default (…)" option, and a label naming a model the run will not use is worse
// than no label. An uncurated stored name (config.json is hand-editable) is not
// usable as a *review* model, so both fall through to the task model rather than one
// promising it and the other dropping it.
func (c *Config) EffectiveReviewModel() string {
	if c == nil {
		return ""
	}
	c.mu.RLock()
	review := strings.TrimSpace(c.ReviewModel)
	task := strings.TrimSpace(c.Model)
	reviewOK := c.modelAllowedLocked(review)
	taskOK := c.modelAllowedLocked(task)
	c.mu.RUnlock()
	if review != "" && grokrun.IsKnownModel(review) && reviewOK {
		return review
	}
	if grokrun.IsKnownModel(task) && !taskOK {
		return ""
	}
	return task
}

// EffectiveAskModel is the model an in-page PR Ask runs on when the composer does
// not name one: the configured ask model, else EffectiveReviewModel (review, then
// task). Empty means "let the CLI pick".
//
// It must agree with AskAgentCLI("") — the Ask confirm modal's "Default (…)"
// option. An uncurated or disabled stored name is not usable as an *ask* model, so
// both fall through rather than one promising it and the other dropping it.
func (c *Config) EffectiveAskModel() string {
	if c == nil {
		return ""
	}
	c.mu.RLock()
	ask := strings.TrimSpace(c.AskModel)
	askOK := c.modelAllowedLocked(ask)
	c.mu.RUnlock()
	if ask != "" && grokrun.IsKnownModel(ask) && askOK {
		return ask
	}
	return c.EffectiveReviewModel()
}

// RequestedAgentCLI resolves a model chosen for a session that does not exist yet
// — the web start form and the review/PR dispatch pickers.
//
// Unlike ResolveAgentCLI, the *model* leads: the agent is whoever owns the name,
// because a caller asking for "claude-opus-5" is asking for claude. Only curated
// names are accepted, so a forged form value can never reach the CLI. Empty means
// "no preference" and falls back to global config.
func (c *Config) RequestedAgentCLI(model string) (AgentCLI, error) {
	m := strings.TrimSpace(model)
	if m == "" {
		return c.ResolveAgentCLI(""), nil
	}
	if !grokrun.IsKnownModel(m) || !c.ModelAllowed(m) {
		return AgentCLI{}, fmt.Errorf("model %q is not a known model", m)
	}
	a, ok := grokrun.AgentForModel(m)
	if !ok {
		// Curated names always identify an agent; treat a mismatch as a bug in the
		// option list rather than guessing which CLI to hand it to.
		return AgentCLI{}, fmt.Errorf("model %q does not identify a coding CLI", m)
	}
	if c == nil {
		return AgentCLI{Agent: a, Bin: a.DefaultBin(), Model: m}, nil
	}
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.cliLocked(a, m), nil
}

// ReviewAgentCLI is RequestedAgentCLI for review sessions: an empty choice falls
// back to the configured review model before the task model.
//
// Reviews resolve their model at creation and stamp it, so a review always runs on
// the review model even though the session machinery would otherwise re-resolve
// against `model` at run start.
//
// Unlike `model`, an uncurated `reviewModel` is not passed through to the CLI: it
// falls back to the task default, which is also what EffectiveReviewModel reports,
// so the dispatch modal's "Default (…)" label always names the model that will run.
func (c *Config) ReviewAgentCLI(model string) (AgentCLI, error) {
	if m := strings.TrimSpace(model); m != "" {
		return c.RequestedAgentCLI(m)
	}
	// EffectiveReviewModel already dropped an uncurated stored name, so what is left
	// is either curated or the task model — and a hand-set task model may itself be
	// uncurated, which is legal there and reaches the CLI via ResolveAgentCLI.
	cli, err := c.RequestedAgentCLI(c.EffectiveReviewModel())
	if err != nil {
		return c.ResolveAgentCLI(""), nil
	}
	return cli, nil
}

// AskAgentCLI is RequestedAgentCLI for in-page PR Ask: an empty choice falls
// back to the configured ask model, then the review model, then the task model.
//
// Ask units resolve their model at creation and stamp it. Unlike `model`, an
// uncurated `askModel` is not passed through to the CLI: it falls back, which is
// also what EffectiveAskModel reports, so the Ask composer's "Default (…)" label
// always names the model that will run.
func (c *Config) AskAgentCLI(model string) (AgentCLI, error) {
	if m := strings.TrimSpace(model); m != "" {
		return c.RequestedAgentCLI(m)
	}
	cli, err := c.RequestedAgentCLI(c.EffectiveAskModel())
	if err != nil {
		return c.ResolveAgentCLI(""), nil
	}
	return cli, nil
}

// ResolveAgentCLI returns how to run the named agent. An empty or unrecognized
// name resolves to the default agent (see DefaultAgent).
func (c *Config) ResolveAgentCLI(agent string) AgentCLI {
	if c == nil {
		return AgentCLI{Agent: grokrun.AgentGrok, Bin: grokrun.AgentGrok.DefaultBin()}
	}
	requested, explicit := grokrun.ParseAgent(agent)
	explicit = explicit && strings.TrimSpace(agent) != ""

	c.mu.RLock()
	defer c.mu.RUnlock()
	a := requested
	if !explicit {
		a = c.defaultAgentLocked()
	}
	model := c.Model
	if !c.modelAllowedLocked(model) {
		model = ""
	}
	return c.cliLocked(a, model)
}

// cliLocked builds the invocation for agent a, applying model only when a owns
// it. A model from the other vendor is dropped rather than passed through, which
// would make the CLI fail on a name it has never heard of.
func (c *Config) cliLocked(a grokrun.Agent, model string) AgentCLI {
	out := AgentCLI{Agent: a}
	switch a {
	case grokrun.AgentClaude:
		out.Bin = strings.TrimSpace(c.ClaudeBin)
		out.ExtraArgs = slices.Clone(c.ClaudeExtraArgs)
	default:
		out.Bin = strings.TrimSpace(c.GrokBin)
		out.ExtraArgs = slices.Clone(c.ExtraArgs)
	}
	if out.Bin == "" {
		out.Bin = a.DefaultBin()
	}
	m := strings.TrimSpace(model)
	if next, changed := grokrun.MigrateRetiredCursorModel(m); changed {
		m = next
	}
	if m != "" {
		if owner, ok := grokrun.AgentForModel(m); !ok || owner == a {
			// Unowned names are passed through so a custom or self-hosted model id
			// still reaches the CLI it was configured for. A retired cursor-only
			// id was already dropped above.
			out.Model = m
		}
	}
	return out
}

// ProjectAgentCLI is the invocation for a chat with a project's agent. The chat
// always runs on claude: grok cannot attach one named MCP server without also
// attaching every server in the operator's own config. It takes the first of
// projectAgentModel and the task model that is an enabled claude model;
// otherwise the CLI picks its default.
func (c *Config) ProjectAgentCLI() AgentCLI {
	if c == nil {
		return AgentCLI{Agent: grokrun.AgentClaude, Bin: grokrun.AgentClaude.DefaultBin()}
	}
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.projectAgentCLILocked()
}

func (c *Config) projectAgentCLILocked() AgentCLI {
	for _, model := range []string{c.ProjectAgentModel, c.Model} {
		if owner, _ := grokrun.AgentForModel(model); owner == grokrun.AgentClaude && c.modelAllowedLocked(model) {
			return c.cliLocked(grokrun.AgentClaude, model)
		}
	}
	return c.cliLocked(grokrun.AgentClaude, "")
}

// ResolveSummarizeCLI is the invocation for thread-title summarization.
//
// Naming a thread is a single tools-off turn returning a few words, so it can run
// on a cheaper model — and, unlike a task run, on a different CLI entirely: the
// title call's session id is discarded, so nothing about the thread depends on
// which agent produced it. A summarizeModel naming an agent therefore selects
// that agent, which does require its binary to be installed. Empty falls back to
// the task model.
func (c *Config) ResolveSummarizeCLI(agent string) AgentCLI {
	if c == nil {
		return AgentCLI{Agent: grokrun.AgentGrok, Bin: grokrun.AgentGrok.DefaultBin()}
	}
	// Deliberately not nested inside ResolveAgentCLI's RLock: RWMutex stops
	// admitting readers once a writer is queued, so a nested read lock on one
	// goroutine can deadlock against a concurrent config save from the web UI.
	c.mu.RLock()
	summarize := strings.TrimSpace(c.SummarizeModel)
	owner, owned := grokrun.AgentForModel(summarize)
	c.mu.RUnlock()

	if summarize == "" || !c.ModelAllowed(summarize) {
		return c.ResolveAgentCLI(agent)
	}
	if owned {
		c.mu.RLock()
		defer c.mu.RUnlock()
		return c.cliLocked(owner, summarize)
	}
	// Unowned name: keep the session's agent and hand it the name as configured.
	out := c.ResolveAgentCLI(agent)
	out.Model = summarize
	return out
}

// PinnedAgentCLI is the invocation for a session that already stamped its agent
// and model at creation. Global config cannot alter it — only the binary and
// extra args come from config, since those are host paths rather than session
// state, so moving a binary still works without disturbing live threads.
//
// An empty agent is pre-agent data: those sessions ran on grok with whatever the
// global model was, so that is what they keep running on.
func (c *Config) PinnedAgentCLI(agent, model string) AgentCLI {
	if c == nil {
		return AgentCLI{Agent: grokrun.AgentGrok, Bin: grokrun.AgentGrok.DefaultBin()}
	}
	stamped := strings.TrimSpace(agent) != ""
	if grokrun.RetiredCursorAgent(agent) {
		agent = string(grokrun.AgentGrok)
		model, _ = grokrun.MigrateRetiredCursorModel(model)
	}
	a, ok := grokrun.ParseAgent(agent)
	if !ok {
		a = grokrun.AgentGrok
	}
	c.mu.RLock()
	defer c.mu.RUnlock()
	if !stamped {
		return c.cliLocked(grokrun.AgentGrok, c.Model)
	}
	return c.cliLocked(a, model)
}

// ModelChoice is one option for the config page's model dropdowns.
type ModelChoice struct {
	Value string
	Label string
	// Selected marks the currently configured value.
	Selected bool
	// Agent is the CLI this name routes to (same as the enclosing group).
	Agent string
	// Limits is that CLI's harness caveat, copied onto the <option> so the
	// picker and the confirm modal can show it without a second lookup.
	Limits string
}

// ModelGroup is one optgroup: the models belonging to a single CLI. Grouping is
// computed here rather than in the template so the option list and its group
// label come from the same inference used at run time.
type ModelGroup struct {
	// Agent is the CLI these names route to.
	Agent   string
	Label   string
	Choices []ModelChoice
}

// PickerModelGroups is ModelGroups with disabled curated names omitted. Builder
// session-start and dispatch pickers must use this; the admin default-model
// dropdowns keep ModelGroups so a currently configured (even disabled) default
// remains visible.
func (c *Config) PickerModelGroups(current string) []ModelGroup {
	var deny []string
	if c != nil {
		c.mu.RLock()
		deny = slices.Clone(c.DisabledModels)
		c.mu.RUnlock()
	}
	return modelGroups(current, deny)
}

// ModelGroups returns the dropdown options grouped by agent, marking current as
// selected. When current is set but not one of the curated options it is appended
// to its inferred agent's group, so a value written into config.json by hand is
// offered rather than silently dropped the next time someone saves the form.
func ModelGroups(current string) []ModelGroup {
	return modelGroups(current, nil)
}

// claudeModelGroups is ModelGroups for a setting that only takes claude models.
func claudeModelGroups(current string) []ModelGroup {
	return slices.DeleteFunc(ModelGroups(current), func(g ModelGroup) bool {
		return g.Agent != grokrun.AgentClaude.String()
	})
}

func modelGroups(current string, deny []string) []ModelGroup {
	current = strings.TrimSpace(current)
	groups := []ModelGroup{
		{Agent: grokrun.AgentGrok.String(), Label: grokrun.AgentGrok.Label()},
		{Agent: grokrun.AgentClaude.String(), Label: grokrun.AgentClaude.Label()},
	}
	add := func(agent grokrun.Agent, choice ModelChoice) {
		name := agent.String()
		for i := range groups {
			if groups[i].Agent == name {
				groups[i].Choices = append(groups[i].Choices, choice)
				return
			}
		}
	}
	for _, opt := range grokrun.ModelOptions() {
		if slices.Contains(deny, opt.Value) {
			continue
		}
		add(opt.Agent, ModelChoice{
			Value:    opt.Value,
			Label:    opt.Label,
			Selected: opt.Value == current,
			Agent:    opt.Agent.String(),
			Limits:   opt.Agent.Limitations(),
		})
	}
	if current != "" && !grokrun.IsKnownModel(current) {
		agent, known := grokrun.AgentForModel(current)
		label := current + " (from config)"
		if !known {
			label = current + " (from config — agent not identified)"
		}
		add(agent, ModelChoice{
			Value:    current,
			Label:    label,
			Selected: true,
			Agent:    agent.String(),
			Limits:   agent.Limitations(),
		})
	}
	// Drop empty groups so the select has no stray labels.
	out := make([]ModelGroup, 0, len(groups))
	for _, g := range groups {
		if len(g.Choices) > 0 {
			out = append(out, g)
		}
	}
	return out
}

// validModelChoice reports whether a submitted model may be persisted. Empty is
// always allowed (means "let the CLI pick"); otherwise it must be curated or the
// value already stored, so the form can never introduce an unvetted name but also
// never destroys one an operator set by hand.
func validModelChoice(submitted, current string) bool {
	submitted = strings.TrimSpace(submitted)
	return submitted == "" ||
		grokrun.IsKnownModel(submitted) ||
		submitted == strings.TrimSpace(current)
}

// AgentSettings is the editable agent configuration written by the web UI.
// Model fields hold a name from any supported CLI; empty means "let the CLI pick".
type AgentSettings struct {
	// Agent is the fallback used when Model does not identify one.
	Agent string
	Model string
	// SummarizeModel applies to thread-title summarization only. Empty falls back
	// to Model.
	SummarizeModel string
	// ReviewModel is the default for review sessions started from the web. Empty
	// falls back to Model.
	ReviewModel string
	// AskModel is the default for in-page PR Ask. Empty falls back to ReviewModel
	// (then Model).
	AskModel string
	// ProjectAgentModel is for project-agent chats and must be a claude model.
	// Empty falls back to Model when that is one.
	ProjectAgentModel   string
	GrokBin             string
	ClaudeBin           string
	IncludeAnthropicEnv bool
}

// SetAgentSettings persists the agent defaults edited from the web UI.
// Existing sessions keep the agent they were stamped with; only new sessions
// pick up a changed default.
func (c *Config) SetAgentSettings(in AgentSettings) error {
	name, ok := grokrun.ParseAgent(in.Agent)
	if !ok {
		return fmt.Errorf("agent %q is not a known coding CLI (want %s)",
			in.Agent, grokrun.KnownAgents())
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if !validModelChoice(in.Model, c.Model) {
		return fmt.Errorf("model %q is not a known model", in.Model)
	}
	if !validModelChoice(in.SummarizeModel, c.SummarizeModel) {
		return fmt.Errorf("thread-title model %q is not a known model", in.SummarizeModel)
	}
	if !validModelChoice(in.ReviewModel, c.ReviewModel) {
		return fmt.Errorf("review model %q is not a known model", in.ReviewModel)
	}
	if !validModelChoice(in.AskModel, c.AskModel) {
		return fmt.Errorf("ask model %q is not a known model", in.AskModel)
	}
	if m := strings.TrimSpace(in.ProjectAgentModel); m != "" && m != strings.TrimSpace(c.ProjectAgentModel) {
		if owner, _ := grokrun.AgentForModel(m); owner != grokrun.AgentClaude || !grokrun.IsKnownModel(m) {
			return fmt.Errorf("project agent model %q is not a known Claude model", m)
		}
	}
	c.Agent = name.String()
	c.Model = strings.TrimSpace(in.Model)
	c.SummarizeModel = strings.TrimSpace(in.SummarizeModel)
	c.ReviewModel = strings.TrimSpace(in.ReviewModel)
	c.AskModel = strings.TrimSpace(in.AskModel)
	c.ProjectAgentModel = strings.TrimSpace(in.ProjectAgentModel)
	c.GrokBin = binOrDefault(in.GrokBin, grokrun.AgentGrok)
	c.ClaudeBin = binOrDefault(in.ClaudeBin, grokrun.AgentClaude)
	c.ClaudeIncludeAnthropicEnv = &in.IncludeAnthropicEnv
	return c.saveLocked()
}

func binOrDefault(bin string, a grokrun.Agent) string {
	if b := strings.TrimSpace(bin); b != "" {
		return b
	}
	return a.DefaultBin()
}

// AgentIncludesAnthropicEnv reports whether ANTHROPIC_* survives the denylist
// for this agent. Only claude can use those variables.
//
// ANTHROPIC_* is on the built-in denylist so host credentials never reach an
// agent child. claude does not need it — an OAuth/keychain login authenticates
// without any env var — so the passthrough stays opt-in for API-key, gateway,
// or custom base-URL setups, mirroring how GitHub tokens are gated.
func (c *Config) AgentIncludesAnthropicEnv(agent grokrun.Agent) bool {
	if c == nil || agent.Resolve() != grokrun.AgentClaude {
		return false
	}
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.ClaudeIncludeAnthropicEnv != nil && *c.ClaudeIncludeAnthropicEnv
}
