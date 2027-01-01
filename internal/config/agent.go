package config

import (
	"cmp"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"maps"
	"os"
	"os/exec"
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
	// Backups are the models to use, best first, when this one is not available. Only
	// a job that has not begun can move to one. A model a person named has none.
	Backups []string
}

// CLI is the grokrun view of this invocation.
func (a AgentCLI) CLI() grokrun.CLI {
	return grokrun.CLI{Agent: a.Agent, Bin: a.Bin, Model: a.Model}
}

// Model settings are shared across agents: `model` and `summarizeModel` hold a
// name from any supported CLI, and grokrun.AgentForModel decides which CLI it
// belongs to. Two rules keep that from doing damage:
//
//  1. The task model is required, because nothing else says which CLI to run.
//     When it is unset, disabled, or names no CLI, a new session is refused
//     (TaskAgentCLI) rather than run on a guess.
//  2. Inference only chooses the agent for sessions that have not stamped one.
//     A stamped session keeps its CLI (its session id is not portable), and a
//     model belonging to a different agent is simply not passed, so that run
//     uses its own CLI's default model. Editing `model` therefore never
//     invalidates an existing thread's transcript.

// ErrNoTaskModel means config names no usable task model, so a session that has
// not stamped its own CLI cannot run.
var ErrNoTaskModel = errors.New("no usable Tasks model")

// TaskAgentCLI is the invocation for a session that names no model of its own.
// It fails with ErrNoTaskModel when the task model is unset, disabled, or names
// no CLI.
func (c *Config) TaskAgentCLI() (AgentCLI, error) {
	const fix = "an admin must choose one in Settings, under Agent and models"
	if c == nil {
		return AgentCLI{}, fmt.Errorf("%w: %s", ErrNoTaskModel, fix)
	}
	c.mu.RLock()
	defer c.mu.RUnlock()
	model := c.taskModelLocked()
	if model == "" && isAuto(c.Model) {
		return AgentCLI{}, fmt.Errorf("%w: Auto has no enabled model for standard tasks, so %s", ErrNoTaskModel, fix)
	}
	if model == "" {
		return AgentCLI{}, fmt.Errorf("%w: %s", ErrNoTaskModel, fix)
	}
	if !c.modelAllowedLocked(model) {
		return AgentCLI{}, fmt.Errorf("%w: %q is disabled, so %s", ErrNoTaskModel, model, fix)
	}
	a, ok := grokrun.AgentForModel(model)
	if !ok {
		return AgentCLI{}, fmt.Errorf("%w: %q is not a Grok, Claude, or Gemini model, so %s", ErrNoTaskModel, model, fix)
	}
	cli := c.cliLocked(a, model)
	cli.Backups = c.backupsLocked(model, c.taskModelsLocked())
	return cli, nil
}

// DefaultAgent is the agent that owns the task model, for labels. It answers grok
// when there is no usable task model; a run must use TaskAgentCLI, which refuses.
func (c *Config) DefaultAgent() grokrun.Agent {
	if c == nil {
		return grokrun.AgentGrok
	}
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.defaultAgentLocked()
}

func (c *Config) defaultAgentLocked() grokrun.Agent {
	if a, ok := c.usableModelLocked(c.taskModelLocked()); ok {
		return a
	}
	return grokrun.AgentGrok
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

// TaskModel is the configured task model, which may be ModelAuto. Empty means none
// is set.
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
// neither is usable, so the dispatch is refused.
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
	task := c.taskModelLocked()
	reviewOK := c.knownModelLocked(review) && c.modelAllowedLocked(review)
	taskOK := c.modelAllowedLocked(task)
	c.mu.RUnlock()
	if review != "" && reviewOK {
		return review
	}
	if !taskOK {
		return ""
	}
	return task
}

// EffectiveAskModel is the model an in-page PR Ask runs on when the composer does
// not name one: the configured ask model, else EffectiveReviewModel (review, then
// task). Empty means none is usable, so the ask is refused.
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
	askOK := c.knownModelLocked(ask) && c.modelAllowedLocked(ask)
	c.mu.RUnlock()
	if ask != "" && askOK {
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
// "no preference" and falls back to the task model (see TaskAgentCLI).
func (c *Config) RequestedAgentCLI(model string) (AgentCLI, error) {
	m := strings.TrimSpace(model)
	if m == "" {
		return c.TaskAgentCLI()
	}
	if !c.KnownModel(m) || !c.ModelAllowed(m) {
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
	// uncurated, which is legal there and reaches the CLI via TaskAgentCLI.
	cli, err := c.RequestedAgentCLI(c.EffectiveReviewModel())
	if err != nil {
		cli, err = c.TaskAgentCLI()
	}
	if err != nil {
		return AgentCLI{}, err
	}
	c.mu.RLock()
	defer c.mu.RUnlock()
	cli.Backups = c.backupsLocked(cli.Model, c.ReviewBackupModels, c.taskModelsLocked())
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
		cli, err = c.TaskAgentCLI()
	}
	if err != nil {
		return AgentCLI{}, err
	}
	c.mu.RLock()
	defer c.mu.RUnlock()
	cli.Backups = c.backupsLocked(cli.Model, c.AskBackupModels, []string{c.ReviewModel}, c.ReviewBackupModels, c.taskModelsLocked())
	return cli, nil
}

// QuickReviewCLI is the invocation that takes a quick look at a pull request. It is
// false when no model for it is set and enabled, and then there are none.
func (c *Config) QuickReviewCLI() (AgentCLI, bool) {
	if c == nil {
		return AgentCLI{}, false
	}
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.quickReviewCLILocked()
}

func (c *Config) quickReviewCLILocked() (AgentCLI, bool) {
	models := c.backupsLocked("", []string{c.QuickReviewModel}, c.QuickReviewBackupModels)
	if strings.TrimSpace(c.QuickReviewModel) == "" || len(models) == 0 {
		return AgentCLI{}, false
	}
	a, _ := c.usableModelLocked(models[0])
	cli := c.cliLocked(a, models[0])
	cli.Backups = models[1:]
	return cli, true
}

// ResolveAgentCLI returns how to run the named agent. An empty or unrecognized
// name resolves to the default agent (see DefaultAgent), which is right for a label
// but not for starting a run: use TaskAgentCLI there.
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
	model := c.taskModelLocked()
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
	case grokrun.AgentAntigravity:
		out.Bin = strings.TrimSpace(c.AgyBin)
		out.ExtraArgs = slices.Clone(c.AgyExtraArgs)
	default:
		out.Bin = strings.TrimSpace(c.GrokBin)
		out.ExtraArgs = slices.Clone(c.ExtraArgs)
	}
	if out.Bin == "" {
		out.Bin = a.DefaultBin()
	}
	m := strings.TrimSpace(model)
	if isAuto(m) {
		// No CLI knows this name. Callers resolve it first; this is for a hand-edited
		// setting that Auto does not apply to.
		m = ""
	}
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

// ProjectAgentCLI is the invocation for a chat with a project's agent. It takes
// the first of projectAgentModel and the task model that is enabled and names a
// CLI. Otherwise it is claude on its own default model: grok cannot attach one named MCP server without also attaching every
// server in the operator's own config, so a chat runs on it only when a model
// setting says so.
func (c *Config) ProjectAgentCLI() AgentCLI {
	if c == nil {
		return AgentCLI{Agent: grokrun.AgentClaude, Bin: grokrun.AgentClaude.DefaultBin()}
	}
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.projectAgentCLILocked()
}

func (c *Config) projectAgentCLILocked() AgentCLI {
	for _, model := range []string{c.ProjectAgentModel, c.taskModelLocked()} {
		if owner, ok := grokrun.AgentForModel(model); ok && c.modelAllowedLocked(model) {
			return c.cliLocked(owner, model)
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
	cli := c.resolveSummarizeCLI(agent)
	if c != nil {
		c.mu.RLock()
		defer c.mu.RUnlock()
		cli.Backups = c.backupsLocked(cli.Model, c.SummarizeBackupModels, c.taskModelsLocked())
	}
	return cli
}

func (c *Config) resolveSummarizeCLI(agent string) AgentCLI {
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

	if summarize == "" || isAuto(summarize) || !c.ModelAllowed(summarize) {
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
		return c.cliLocked(grokrun.AgentGrok, c.taskModelLocked())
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
	// Limits is that CLI's harness caveat, copied onto the option so the
	// picker can show it without a second lookup.
	Limits string
}

// ModelGroup is one optgroup: the models belonging to a single CLI. Grouping is
// computed here rather than in the client so the option list and its group
// label come from the same inference used at run time.
type ModelGroup struct {
	// Agent is the CLI these names route to.
	Agent   string
	Label   string
	Choices []ModelChoice
}

// PickerModelGroups returns the enabled models grouped by agent, for a <select>.
func (c *Config) PickerModelGroups(current string) []ModelGroup {
	if c == nil {
		return modelGroups(current, grokrun.DefaultModels(), nil)
	}
	c.mu.RLock()
	defer c.mu.RUnlock()
	return modelGroups(current, c.modelOptionsLocked(), c.DisabledModels)
}

// modelGroups groups the options not in deny by agent and marks current as
// selected. A current that is not an option is appended to its inferred agent's
// group, so a value written into config.json by hand is offered rather than
// silently dropped the next time someone saves the form. One that is denied is
// left out: runs treat it as unset, so the blank option is what is in effect.
func modelGroups(current string, options []grokrun.ModelOption, deny []string) []ModelGroup {
	current = strings.TrimSpace(current)
	var groups []ModelGroup
	for _, a := range grokrun.Agents() {
		groups = append(groups, ModelGroup{Agent: a.String(), Label: a.Label()})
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
	for _, opt := range options {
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
	if current != "" && !slices.ContainsFunc(options, func(o grokrun.ModelOption) bool { return o.Value == current }) {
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

// checkModelChoiceLocked reports why a submitted model may not be persisted.
// Empty is always allowed (the setting is unset), and so is the value already
// stored, so a save never destroys one an operator set by hand. Anything else
// must be curated and enabled, which is what the dropdowns offer.
func (c *Config) checkModelChoiceLocked(label, submitted, current string) error {
	m := strings.TrimSpace(submitted)
	switch {
	case m == "" || m == strings.TrimSpace(current):
		return nil
	case !c.knownModelLocked(m):
		return fmt.Errorf("%s %q is not a known model", label, m)
	case !c.modelAllowedLocked(m):
		return fmt.Errorf("%s %q is disabled", label, m)
	}
	return nil
}

// AgentSettings is the editable agent configuration written by the web UI.
// Model fields hold a name from any supported CLI.
type AgentSettings struct {
	// Model is the task model. While it is empty, new sessions are refused.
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
	// The backups of the three settings above, best first. See AgentCLI.Backups.
	SummarizeBackups []string
	ReviewBackups    []string
	AskBackups       []string
	// QuickReviewModel is for the automatic look at every pull request. Empty means
	// there is none.
	QuickReviewModel   string
	QuickReviewBackups []string
	// ProjectAgentModel is for project-agent chats. Empty falls back to Model.
	ProjectAgentModel string
	// ProjectAgentCompact is Config.ProjectAgentCompactTokens.
	ProjectAgentCompact int

	GrokBin   string
	ClaudeBin string
	AgyBin    string
	// Auto is what ModelAuto chooses from. Nil keeps the stored settings.
	Auto *AutoModel
}

const maxCompactTokens = 1_000_000

// ProjectAgentCompactAt is the size at which a chat's older messages become a summary,
// or 0 to leave it to the CLI.
func (c *Config) ProjectAgentCompactAt() int {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.ProjectAgentCompactTokens
}

// SetAgentSettings persists the agent defaults edited from the web UI.
// Existing sessions keep the agent they were stamped with; only new sessions
// pick up a changed default.
func (c *Config) SetAgentSettings(in AgentSettings) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !isAuto(in.Model) {
		if err := c.checkModelChoiceLocked("model", in.Model, c.Model); err != nil {
			return err
		}
	} else {
		in.Model = ModelAuto
	}
	auto := c.AutoModel
	if in.Auto != nil || isAuto(in.Model) {
		var err error
		if auto, err = c.checkAutoModelLocked(cmp.Or(in.Auto, c.AutoModel), in.Model); err != nil {
			return err
		}
	}
	for _, f := range []struct{ label, submitted, current string }{
		{"thread-title model", in.SummarizeModel, c.SummarizeModel},
		{"review model", in.ReviewModel, c.ReviewModel},
		{"ask model", in.AskModel, c.AskModel},
		{"quick review model", in.QuickReviewModel, c.QuickReviewModel},
		{"project agent model", in.ProjectAgentModel, c.ProjectAgentModel},
	} {
		if err := c.checkModelChoiceLocked(f.label, f.submitted, f.current); err != nil {
			return err
		}
	}
	if n := in.ProjectAgentCompact; n != 0 && (n < grokrun.MinCompactAt || n > maxCompactTokens) {
		return fmt.Errorf("a chat can be summarized at %d to %d tokens, or at 0 to leave it to the program", grokrun.MinCompactAt, maxCompactTokens)
	}
	var backups [4][]string
	for i, f := range []struct {
		label             string
		submitted, stored []string
	}{
		{"thread-title backup", in.SummarizeBackups, c.SummarizeBackupModels},
		{"review backup", in.ReviewBackups, c.ReviewBackupModels},
		{"ask backup", in.AskBackups, c.AskBackupModels},
		{"quick review backup", in.QuickReviewBackups, c.QuickReviewBackupModels},
	} {
		var err error
		if backups[i], err = c.cleanModelListLocked(f.label, f.submitted, f.stored); err != nil {
			return err
		}
	}
	c.SummarizeBackupModels, c.ReviewBackupModels, c.AskBackupModels = backups[0], backups[1], backups[2]
	c.QuickReviewBackupModels = backups[3]
	c.QuickReviewModel = strings.TrimSpace(in.QuickReviewModel)
	c.Model = strings.TrimSpace(in.Model)
	c.AutoModel = auto
	c.SummarizeModel = strings.TrimSpace(in.SummarizeModel)
	c.ReviewModel = strings.TrimSpace(in.ReviewModel)
	c.AskModel = strings.TrimSpace(in.AskModel)
	c.ProjectAgentModel = strings.TrimSpace(in.ProjectAgentModel)
	c.ProjectAgentCompactTokens = in.ProjectAgentCompact
	c.GrokBin = binOrDefault(in.GrokBin, grokrun.AgentGrok)
	c.ClaudeBin = binOrDefault(in.ClaudeBin, grokrun.AgentClaude)
	c.AgyBin = binOrDefault(in.AgyBin, grokrun.AgentAntigravity)
	return c.saveLocked()
}

func binOrDefault(bin string, a grokrun.Agent) string {
	if b := strings.TrimSpace(bin); b != "" {
		return b
	}
	return a.DefaultBin()
}

// claudeTokenPrefix starts every token `claude setup-token` prints. API keys
// start with sk-ant-api and do not work in its place.
const claudeTokenPrefix = "sk-ant-oat"

// SetProjectClaudeToken stores the Claude account a project's runs use. An empty
// token keeps the stored one; clearToken removes it, and the project goes back to
// the account signed in on the host.
func (c *Config) SetProjectClaudeToken(name, token string, clearToken bool) error {
	name = strings.TrimSpace(name)
	token = strings.TrimSpace(token)
	if !clearToken && token != "" {
		if !strings.HasPrefix(token, claudeTokenPrefix) {
			return errors.New("this is not a Claude token: run `claude setup-token` and paste what it prints")
		}
		// A terminal wraps the long token, and a copy can then hold a line break.
		if strings.ContainsFunc(token, func(r rune) bool { return r <= ' ' || r > '~' }) {
			return errors.New("the Claude token has a space or line break in it: copy it again as one line")
		}
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	pc, ok := c.Projects[name]
	if !ok {
		return fmt.Errorf("project %q not found", name)
	}
	if clearToken {
		pc.ClaudeToken = ""
	} else if token != "" {
		pc.ClaudeToken = token
	}
	c.Projects[name] = pc
	return c.saveLocked()
}

// ChildEnvPolicy is the environment gate for one of a project's agent children.
// Every call that starts a CLI for a project must use it: one that does not runs
// on the host's Claude account. Only claude gets the project's token, and only agy
// gets a Gemini sign-in from the host's environment.
func (c *Config) ChildEnvPolicy(project string, agent grokrun.Agent) grokrun.ChildEnvPolicy {
	pol := grokrun.ChildEnvPolicy{
		ExtraDenylist:          c.GrokEnvDenylistPrefixes(),
		IncludeAntigravityAuth: agent.Resolve() == grokrun.AgentAntigravity,
	}
	if agent.Resolve() == grokrun.AgentClaude {
		c.mu.RLock()
		defer c.mu.RUnlock()
		pol.ClaudeToken = strings.TrimSpace(c.Projects[project].ClaudeToken)
	}
	return pol
}

// QuotaAccount names the account a's runs in project are charged to. It is safe to
// show: a project's own Claude token only appears as a hash.
func (c *Config) QuotaAccount(project string, a grokrun.Agent) string {
	name := a.Resolve().String()
	if c == nil || a.Resolve() != grokrun.AgentClaude {
		return name
	}
	c.mu.RLock()
	defer c.mu.RUnlock()
	return claudeAccount(c.Projects[project].ClaudeToken)
}

func claudeAccount(token string) string {
	name := grokrun.AgentClaude.String()
	token = strings.TrimSpace(token)
	if token == "" {
		return name
	}
	sum := sha256.Sum256([]byte(token))
	return name + ":" + hex.EncodeToString(sum[:8])
}

// QuotaAccountInfo is one account that runs can be charged to.
type QuotaAccountInfo struct {
	Key   string
	Agent grokrun.Agent
	// Projects are the ones with this account's token. Empty is the login on the host.
	Projects []string
}

// QuotaAccounts lists the host's logins first, then the projects' own accounts. The
// Gemini one is listed only while GeminiAvailable.
func (c *Config) QuotaAccounts() []QuotaAccountInfo {
	out := []QuotaAccountInfo{
		{Key: grokrun.AgentGrok.String(), Agent: grokrun.AgentGrok},
		{Key: grokrun.AgentClaude.String(), Agent: grokrun.AgentClaude},
	}
	if c == nil {
		return out
	}
	gemini := c.GeminiAvailable()
	c.mu.RLock()
	defer c.mu.RUnlock()
	if gemini {
		out = append(out, QuotaAccountInfo{Key: grokrun.AgentAntigravity.String(), Agent: grokrun.AgentAntigravity})
	}
	for _, name := range slices.Sorted(maps.Keys(c.Projects)) {
		token := c.Projects[name].ClaudeToken
		if strings.TrimSpace(token) == "" {
			continue
		}
		key := claudeAccount(token)
		if i := slices.IndexFunc(out, func(a QuotaAccountInfo) bool { return a.Key == key }); i >= 0 {
			out[i].Projects = append(out[i].Projects, name)
		} else {
			out = append(out, QuotaAccountInfo{Key: key, Agent: grokrun.AgentClaude, Projects: []string{name}})
		}
	}
	return out
}

// GeminiAvailable reports whether a session can run on Gemini: a model setting names
// a model of it, or people can pick one because a model is enabled and agy is
// installed.
func (c *Config) GeminiAvailable() bool {
	if c == nil {
		return false
	}
	if c.UsesAgent(grokrun.AgentAntigravity) {
		return true
	}
	if !slices.ContainsFunc(c.ModelOptions(), func(m grokrun.ModelOption) bool {
		return m.Agent == grokrun.AgentAntigravity && c.ModelAllowed(m.Value)
	}) {
		return false
	}
	c.mu.RLock()
	bin := binOrDefault(c.AgyBin, grokrun.AgentAntigravity)
	c.mu.RUnlock()
	_, err := exec.LookPath(bin)
	return err == nil
}

// UsesAgent reports whether a model setting names a model of a.
func (c *Config) UsesAgent(a grokrun.Agent) bool {
	if c == nil {
		return false
	}
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.usesAgentLocked(a)
}

func (c *Config) usesAgentLocked(a grokrun.Agent) bool {
	models := slices.Concat([]string{c.Model, c.SummarizeModel, c.ReviewModel, c.AskModel, c.QuickReviewModel, c.ProjectAgentModel},
		c.SummarizeBackupModels, c.ReviewBackupModels, c.AskBackupModels, c.QuickReviewBackupModels)
	if isAuto(c.Model) && c.AutoModel != nil {
		models = slices.Concat(models, []string{c.AutoModel.ClassifierModel}, c.AutoModel.Light, c.AutoModel.Standard, c.AutoModel.Hard)
	}
	return slices.ContainsFunc(models, func(m string) bool {
		owner, ok := grokrun.AgentForModel(m)
		return ok && owner == a
	})
}

// ProjectCLI is a's grokrun view for a one-off call outside a session, with the
// environment of project.
func (c *Config) ProjectCLI(project string, a AgentCLI) grokrun.CLI {
	cli := a.CLI()
	cli.Env, _ = grokrun.FilterChildEnv(os.Environ(), c.ChildEnvPolicy(project, a.Agent))
	return cli
}
