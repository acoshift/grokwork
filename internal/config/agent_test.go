package config

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/acoshift/grokwork/internal/grokrun"
)

// loadAgentConfig writes a minimal config with the given top-level extras and loads it.
func loadAgentConfig(t *testing.T, extra string) (*Config, error) {
	t.Helper()
	dir := t.TempDir()
	proj := filepath.Join(dir, "p")
	if err := os.MkdirAll(proj, 0o755); err != nil {
		t.Fatal(err)
	}
	cfgPath := filepath.Join(dir, "config.json")
	raw := `{
		"discordToken": "tok",
		"projects": { "p": "` + proj + `" },
		"channels": { "c1": "p" },
		"webAuth": {"enabled": false}` + extra + `
	}`
	if err := os.WriteFile(cfgPath, []byte(raw), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GROK_WORK_CONFIG", cfgPath)
	t.Setenv("DISCORD_BOT_TOKEN", "")
	t.Setenv("GROK_WORK_HTTP_LISTEN", "")
	return Load()
}

func TestAgentDefaultsToGrok(t *testing.T) {
	cfg, err := loadAgentConfig(t, "")
	if err != nil {
		t.Fatal(err)
	}
	if got := cfg.DefaultAgent(); got != grokrun.AgentGrok {
		t.Fatalf("default agent=%q", got)
	}
	// An unset claudeBin still resolves so claude works without extra config.
	if got := cfg.ClaudeBin; got != "claude" {
		t.Fatalf("claudeBin=%q", got)
	}
}

// A stored cursor-agent choice boots as grok. The CLI merged into grok, so an
// old config must not fail load or keep selecting a binary that is gone.
func TestRetiredCursorAgentLoadsAsGrok(t *testing.T) {
	cfg, err := loadAgentConfig(t, `, "agent": "cursor", "model": "cursor-grok-4.7-high", "reviewModel": "composer-2.5", "cursorBin": "/opt/cursor-agent"`)
	if err != nil {
		t.Fatalf("retired cursor config must load: %v", err)
	}
	if cfg.Model != "grok-4.7-high" {
		t.Fatalf("model=%q", cfg.Model)
	}
	if cfg.ReviewModel != "" {
		t.Fatalf("reviewModel=%q, cursor-only id must be cleared", cfg.ReviewModel)
	}
	got := cfg.DefaultAgent()
	if got != grokrun.AgentGrok {
		t.Fatalf("default agent=%q", got)
	}
	cli := cfg.ResolveAgentCLI("")
	if cli.Agent != grokrun.AgentGrok || cli.Bin != "grok" || cli.Model != "grok-4.7-high" {
		t.Fatalf("cli=%+v", cli)
	}
	pinned := cfg.PinnedAgentCLI("cursor", "composer-2.5")
	if pinned.Agent != grokrun.AgentGrok || pinned.Bin != "grok" || pinned.Model != "" {
		t.Fatalf("pinned cursor session cli=%+v", pinned)
	}
	aliased := cfg.PinnedAgentCLI("cursor-agent", "cursor-grok-4.6-xhigh")
	if aliased.Agent != grokrun.AgentGrok || aliased.Model != "grok-4.6-xhigh" {
		t.Fatalf("pinned cursor-grok alias cli=%+v", aliased)
	}
}

// The model name selects the CLI. A stored `agent` from an old config is ignored.
func TestModelNamePicksTheAgent(t *testing.T) {
	cfg, err := loadAgentConfig(t, `,
		"agent": "grok",
		"model": "sonnet",
		"grokBin": "/usr/local/bin/grok",
		"claudeBin": "/opt/claude"`)
	if err != nil {
		t.Fatal(err)
	}
	if got := cfg.DefaultAgent(); got != grokrun.AgentClaude {
		t.Fatalf("default agent=%q, want claude from the model name", got)
	}
	got := cfg.ResolveAgentCLI("")
	if got.Agent != grokrun.AgentClaude || got.Bin != "/opt/claude" || got.Model != "sonnet" {
		t.Fatalf("cli=%+v", got)
	}
}

// A retired cursor Claude id must not be handed to Claude Code. Load clears it
// and new sessions are refused until a model is chosen.
func TestRetiredCursorClaudeIDIsCleared(t *testing.T) {
	cfg, err := loadAgentConfig(t, `,
		"agent": "grok",
		"model": "claude-opus-5-thinking-high"`)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Model != "" {
		t.Fatalf("model=%q, thinking id must be cleared", cfg.Model)
	}
	if _, err := cfg.TaskAgentCLI(); !errors.Is(err, ErrNoTaskModel) {
		t.Fatalf("err=%v", err)
	}
}

// Binaries and extra args stay per-agent: only the model is shared.
func TestResolveAgentCLIKeepsBinariesAndArgsSeparate(t *testing.T) {
	cfg, err := loadAgentConfig(t, `,
		"grokBin": "/usr/local/bin/grok",
		"extraArgs": ["--no-plan"],
		"claudeBin": "/opt/claude",
		"claudeExtraArgs": ["--effort", "high"]`)
	if err != nil {
		t.Fatal(err)
	}
	g := cfg.ResolveAgentCLI("grok")
	c := cfg.ResolveAgentCLI("claude")
	if g.Bin != "/usr/local/bin/grok" || c.Bin != "/opt/claude" {
		t.Fatalf("bins g=%q c=%q", g.Bin, c.Bin)
	}
	if len(g.ExtraArgs) != 1 || g.ExtraArgs[0] != "--no-plan" {
		t.Fatalf("grok extraArgs=%v", g.ExtraArgs)
	}
	if len(c.ExtraArgs) != 2 || c.ExtraArgs[0] != "--effort" {
		t.Fatalf("claude extraArgs=%v — grok flags would be rejected by claude", c.ExtraArgs)
	}
}

// An explicit agent (a stamped session or /agent) wins over the model's agent,
// and a model belonging to the other CLI is dropped rather than passed to a CLI
// that has never heard of it. This is what keeps editing `model` from switching
// the driver on existing threads and destroying their transcripts.
func TestExplicitAgentWinsAndForeignModelIsDropped(t *testing.T) {
	cfg, err := loadAgentConfig(t, `, "agent": "grok", "model": "sonnet"`)
	if err != nil {
		t.Fatal(err)
	}
	got := cfg.ResolveAgentCLI("grok")
	if got.Agent != grokrun.AgentGrok {
		t.Fatalf("agent=%q, a stamped session must keep its CLI", got.Agent)
	}
	if got.Model != "" {
		t.Fatalf("model=%q, a Claude model must not be handed to grok", got.Model)
	}
	// And the reverse.
	cfg, err = loadAgentConfig(t, `, "model": "grok-4"`)
	if err != nil {
		t.Fatal(err)
	}
	if got := cfg.ResolveAgentCLI("claude"); got.Model != "" {
		t.Fatalf("model=%q, a grok model must not be handed to claude", got.Model)
	}
}

// Only the task model says which CLI runs a new session, so without a usable one
// every default is refused, and a stored `agent` from an old config does not help.
func TestNoUsableTaskModelRefusesDefaults(t *testing.T) {
	for name, tc := range map[string]struct{ extra, want string }{
		"unset":        {`, "agent": "claude"`, "must choose one"},
		"disabled":     {`, "model": "claude-opus-5-high", "disabledModels": ["claude-opus-5-high"]`, "is disabled"},
		"unidentified": {`, "model": "some-self-hosted-42"`, "not a Grok, Claude, or Gemini model"},
	} {
		t.Run(name, func(t *testing.T) {
			cfg, err := loadAgentConfig(t, tc.extra)
			if err != nil {
				t.Fatalf("the config must still load: %v", err)
			}
			for what, resolve := range map[string]func(string) (AgentCLI, error){
				"task": cfg.RequestedAgentCLI, "review": cfg.ReviewAgentCLI, "ask": cfg.AskAgentCLI,
			} {
				if _, err := resolve(""); !errors.Is(err, ErrNoTaskModel) || !strings.Contains(err.Error(), tc.want) {
					t.Errorf("%s: err=%v", what, err)
				}
				if cli, err := resolve("grok-4.6-high"); err != nil || cli.Agent != grokrun.AgentGrok {
					t.Errorf("%s with a named model: cli=%+v err=%v", what, cli, err)
				}
			}
		})
	}
	// An uncurated name that still identifies a CLI is passed through.
	cfg, err := loadAgentConfig(t, `, "model": "claude-custom-42"`)
	if err != nil {
		t.Fatal(err)
	}
	for _, resolve := range []func(string) (AgentCLI, error){cfg.ReviewAgentCLI, cfg.AskAgentCLI} {
		if cli, err := resolve(""); err != nil || cli.Agent != grokrun.AgentClaude || cli.Model != "claude-custom-42" {
			t.Fatalf("cli=%+v err=%v", cli, err)
		}
	}
}

func TestLegacyClaudeAnthropicEnvIsIgnored(t *testing.T) {
	if !legacyClaudeAnthropicEnv([]byte(`{"claudeIncludeAnthropicEnv": true}`)) {
		t.Fatal("a host that still uses the setting gets no warning")
	}
	if legacyClaudeAnthropicEnv([]byte(`{"claudeIncludeAnthropicEnv": false}`)) || legacyClaudeAnthropicEnv([]byte(`{}`)) {
		t.Fatal("warned about a setting that changed nothing")
	}
	if _, err := loadAgentConfig(t, `, "claudeIncludeAnthropicEnv": true`); err != nil {
		t.Fatal(err)
	}
}

func TestSnapshotCarriesAgentSettings(t *testing.T) {
	cfg, err := loadAgentConfig(t, `, "claudeBin": "/opt/claude", "model": "opus", "summarizeModel": "grok-code-fast-1", "askModel": "grok-4.6-high"`)
	if err != nil {
		t.Fatal(err)
	}
	snap := cfg.Snapshot()
	if snap.ClaudeBin != "/opt/claude" || snap.Model != "opus" {
		t.Fatalf("snapshot=%+v", snap)
	}
	if snap.SummarizeModel != "grok-code-fast-1" || snap.AskModel != "grok-4.6-high" {
		t.Fatalf("snapshot title=%q ask=%q", snap.SummarizeModel, snap.AskModel)
	}
}

func TestModelGroupsCarryLimits(t *testing.T) {
	want := map[string]struct{ agent, limits string }{
		"grok-4.6-high":      {agent: "grok", limits: grokrun.AgentGrok.Limitations()},
		"claude-opus-5-high": {agent: "claude", limits: ""},
	}
	seen := map[string]bool{}
	for _, g := range modelGroups("", grokrun.DefaultModels(), nil) {
		for _, c := range g.Choices {
			w, ok := want[c.Value]
			if !ok {
				continue
			}
			seen[c.Value] = true
			if c.Agent != w.agent || c.Limits != w.limits {
				t.Errorf("%s agent=%q limits=%q want %q / %q", c.Value, c.Agent, c.Limits, w.agent, w.limits)
			}
		}
	}
	for name := range want {
		if !seen[name] {
			t.Errorf("missing option %s", name)
		}
	}
}

// Live config edits round-trip through save(): the web config page writes the
// file while the bot is running.
func TestAgentSettingsSurviveSaveRoundTrip(t *testing.T) {
	cfg, err := loadAgentConfig(t, `, "agent": "claude", "model": "opus", "claudeExtraArgs": ["--effort", "high"]`)
	if err != nil {
		t.Fatal(err)
	}
	if err := cfg.Save(); err != nil {
		t.Fatal(err)
	}
	reloaded, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if reloaded.DefaultAgent() != grokrun.AgentClaude {
		t.Fatalf("agent=%q", reloaded.DefaultAgent())
	}
	cli := reloaded.ResolveAgentCLI("claude")
	if cli.Model != "opus" || len(cli.ExtraArgs) != 2 {
		t.Fatalf("cli=%+v", cli)
	}
}

// The title model is an override, not a replacement: unset means "use the task
// model", which is the behavior every existing config relies on.
func TestResolveSummarizeCLIFallsBackToTaskModel(t *testing.T) {
	cfg, err := loadAgentConfig(t, `, "model": "grok-4"`)
	if err != nil {
		t.Fatal(err)
	}
	if got := cfg.ResolveSummarizeCLI(""); got.Model != "grok-4" {
		t.Fatalf("summarize model=%q want the task model", got.Model)
	}
}

// A title is not tied to the thread's session (its id is discarded), so the
// title model may name the other CLI and the title call follows it there.
func TestResolveSummarizeCLICanCrossAgents(t *testing.T) {
	cfg, err := loadAgentConfig(t, `,
		"model": "sonnet",
		"summarizeModel": "grok-code-fast-1",
		"claudeBin": "/opt/claude",
		"grokBin": "/usr/local/bin/grok"`)
	if err != nil {
		t.Fatal(err)
	}
	task := cfg.ResolveAgentCLI("")
	if task.Agent != grokrun.AgentClaude || task.Model != "sonnet" {
		t.Fatalf("task cli=%+v", task)
	}
	title := cfg.ResolveSummarizeCLI("")
	if title.Agent != grokrun.AgentGrok || title.Model != "grok-code-fast-1" {
		t.Fatalf("title cli=%+v", title)
	}
	if title.Bin != "/usr/local/bin/grok" {
		t.Fatalf("title must use that agent's binary, got %q", title.Bin)
	}
}

// An empty override must not be confused with "clear the model" when the agent
// default is also empty.
func TestResolveSummarizeCLIAllEmpty(t *testing.T) {
	cfg, err := loadAgentConfig(t, "")
	if err != nil {
		t.Fatal(err)
	}
	if got := cfg.ResolveSummarizeCLI(""); got.Model != "" {
		t.Fatalf("model=%q want empty so the CLI picks", got.Model)
	}
}

// Like the title model, the review model is an override: unset means "use the task
// model", so adding the field changes nothing for an existing config.
func TestReviewAgentCLIFallsBackToTaskModel(t *testing.T) {
	cfg, err := loadAgentConfig(t, `, "model": "grok-4.5-high"`)
	if err != nil {
		t.Fatal(err)
	}
	got, err := cfg.ReviewAgentCLI("")
	if err != nil {
		t.Fatal(err)
	}
	if got.Model != "grok-4.5-high" || got.Agent != grokrun.AgentGrok {
		t.Fatalf("review cli=%+v want the task model", got)
	}
}

// The review model chooses the CLI for a review session, and an explicit pick from
// the dispatch modal beats it.
func TestReviewAgentCLIPrecedence(t *testing.T) {
	cfg, err := loadAgentConfig(t, `,
		"model": "grok-4.5-high",
		"reviewModel": "claude-opus-5-high",
		"claudeBin": "/opt/claude"`)
	if err != nil {
		t.Fatal(err)
	}
	def, err := cfg.ReviewAgentCLI("")
	if err != nil {
		t.Fatal(err)
	}
	if def.Agent != grokrun.AgentClaude || def.Model != "claude-opus-5-high" || def.Bin != "/opt/claude" {
		t.Fatalf("default review cli=%+v", def)
	}
	pick, err := cfg.ReviewAgentCLI("grok-4.5-high")
	if err != nil {
		t.Fatal(err)
	}
	if pick.Agent != grokrun.AgentGrok || pick.Model != "grok-4.5-high" {
		t.Fatalf("explicit pick cli=%+v", pick)
	}
	if got := cfg.EffectiveReviewModel(); got != "claude-opus-5-high" {
		t.Fatalf("effective review model=%q", got)
	}
}

// A hand-edited reviewModel that is not curated must not break dispatch: reviews
// fall back to the task default rather than failing. Crucially the *label* the
// dispatch modal renders must fall back with it — a modal promising a model the run
// will not use is worse than no label at all.
func TestReviewAgentCLIToleratesUncuratedStoredName(t *testing.T) {
	cfg, err := loadAgentConfig(t, `, "model": "grok-4", "reviewModel": "gpt-9"`)
	if err != nil {
		t.Fatal(err)
	}
	got, err := cfg.ReviewAgentCLI("")
	if err != nil {
		t.Fatalf("stored name must not fail the dispatch: %v", err)
	}
	if got.Agent != grokrun.AgentGrok || got.Model != "grok-4" {
		t.Fatalf("review cli=%+v want the task default", got)
	}
	if label := cfg.EffectiveReviewModel(); label != got.Model {
		t.Fatalf("modal would advertise %q while the run uses %q", label, got.Model)
	}
}

// The same agreement must hold for every combination, since the label and the run
// are computed by different functions on different call paths.
func TestEffectiveReviewModelMatchesWhatRuns(t *testing.T) {
	for _, tc := range []struct{ name, extra string }{
		{"task only", `, "model": "grok-4.5-high"`},
		{"curated review model", `, "model": "grok-4.5-high", "reviewModel": "claude-opus-5-high"`},
		{"uncurated review model", `, "model": "grok-4.5-high", "reviewModel": "gpt-9"`},
		{"uncurated task model", `, "model": "grok-4-fast"`},
		{"both uncurated", `, "model": "grok-4-fast", "reviewModel": "gpt-9"`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg, err := loadAgentConfig(t, tc.extra)
			if err != nil {
				t.Fatal(err)
			}
			cli, err := cfg.ReviewAgentCLI("")
			if err != nil {
				t.Fatal(err)
			}
			if label := cfg.EffectiveReviewModel(); label != cli.Model {
				t.Fatalf("label=%q but the run uses %q", label, cli.Model)
			}
		})
	}
}

// A model named by a request is only accepted from the curated list — a forged form
// value can never reach the CLI.
func TestRequestedAgentCLIRejectsUncuratedName(t *testing.T) {
	cfg, err := loadAgentConfig(t, `, "model": "grok-4"`)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := cfg.RequestedAgentCLI("gpt-9"); err == nil {
		t.Fatal("want rejection of an uncurated request")
	}
	got, err := cfg.RequestedAgentCLI("")
	if err != nil || got.Model != "grok-4" {
		t.Fatalf("empty request must use config: cli=%+v err=%v", got, err)
	}
	if _, err := cfg.RequestedAgentCLI("composer-2.5"); err == nil {
		t.Fatal("retired cursor model must be refused")
	}
}

func TestSetAgentSettingsRoundTripsModels(t *testing.T) {
	cfg, err := loadAgentConfig(t, "")
	if err != nil {
		t.Fatal(err)
	}
	err = cfg.SetAgentSettings(AgentSettings{
		Model:          "claude-opus-5-high",
		SummarizeModel: "claude-haiku-4-5-high",
		ReviewModel:    "claude-sonnet-5-high",
		AskModel:       "grok-4.6-high",
	})
	if err != nil {
		t.Fatal(err)
	}
	reloaded, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if got := reloaded.ResolveAgentCLI("").Model; got != "claude-opus-5-high" {
		t.Fatalf("task model=%q", got)
	}
	if got := reloaded.ResolveSummarizeCLI(""); got.Model != "claude-haiku-4-5-high" || got.Agent != grokrun.AgentClaude {
		t.Fatalf("summarize cli=%+v", got)
	}
	if got := reloaded.EffectiveReviewModel(); got != "claude-sonnet-5-high" {
		t.Fatalf("review model=%q", got)
	}
	if got := reloaded.EffectiveAskModel(); got != "grok-4.6-high" {
		t.Fatalf("ask model=%q", got)
	}
	if got := reloaded.Snapshot().AskModel; got != "grok-4.6-high" {
		t.Fatalf("stored askModel=%q", got)
	}
	// Blank claude binary resolves rather than persisting empty.
	if got := reloaded.ResolveAgentCLI("claude").Bin; got != "claude" {
		t.Fatalf("claudeBin=%q", got)
	}
	// An unrelated save must not drop askModel: it is part of the known schema.
	if err := reloaded.SetGrokRunLimits(40, DefaultTimeoutMs); err != nil {
		t.Fatal(err)
	}
	again, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if got := again.Snapshot().AskModel; got != "grok-4.6-high" {
		t.Fatalf("askModel dropped by unrelated save: %q", got)
	}
}

// Empty askModel must inherit the review default (then the task model). Falling
// through only to the task model would retarget hosts that already set
// reviewModel ≠ model.
func TestAskAgentCLIFallsBackToReviewThenTask(t *testing.T) {
	cfg, err := loadAgentConfig(t, `, "model": "grok-4.5-high", "reviewModel": "claude-opus-5-high"`)
	if err != nil {
		t.Fatal(err)
	}
	got, err := cfg.AskAgentCLI("")
	if err != nil {
		t.Fatal(err)
	}
	if got.Model != "claude-opus-5-high" || got.Agent != grokrun.AgentClaude {
		t.Fatalf("ask cli=%+v want the review model", got)
	}
	if label := cfg.EffectiveAskModel(); label != got.Model {
		t.Fatalf("modal would advertise %q while the run uses %q", label, got.Model)
	}

	cfg, err = loadAgentConfig(t, `, "model": "grok-4.5-high"`)
	if err != nil {
		t.Fatal(err)
	}
	got, err = cfg.AskAgentCLI("")
	if err != nil {
		t.Fatal(err)
	}
	if got.Model != "grok-4.5-high" || got.Agent != grokrun.AgentGrok {
		t.Fatalf("ask cli=%+v want the task model", got)
	}
}

// A curated askModel is what an empty dispatch runs, and an explicit pick beats it.
func TestAskAgentCLIPrecedence(t *testing.T) {
	cfg, err := loadAgentConfig(t, `,
		"model": "grok-4.5-high",
		"reviewModel": "claude-opus-5-high",
		"askModel": "grok-4.6-high",
		"claudeBin": "/opt/claude"`)
	if err != nil {
		t.Fatal(err)
	}
	def, err := cfg.AskAgentCLI("")
	if err != nil {
		t.Fatal(err)
	}
	if def.Agent != grokrun.AgentGrok || def.Model != "grok-4.6-high" {
		t.Fatalf("default ask cli=%+v", def)
	}
	pick, err := cfg.AskAgentCLI("claude-opus-5-high")
	if err != nil {
		t.Fatal(err)
	}
	if pick.Agent != grokrun.AgentClaude || pick.Model != "claude-opus-5-high" || pick.Bin != "/opt/claude" {
		t.Fatalf("explicit pick cli=%+v", pick)
	}
	if got := cfg.EffectiveAskModel(); got != "grok-4.6-high" {
		t.Fatalf("effective ask model=%q", got)
	}
	if got := cfg.EffectiveReviewModel(); got != "claude-opus-5-high" {
		t.Fatalf("effective review model=%q must be unchanged by askModel", got)
	}
}

// A hand-edited askModel that is not curated must not break dispatch: Ask falls
// back rather than failing. The label must fall back with it.
func TestAskAgentCLIToleratesUncuratedStoredName(t *testing.T) {
	cfg, err := loadAgentConfig(t, `, "model": "grok-4", "reviewModel": "claude-opus-5-high", "askModel": "gpt-9"`)
	if err != nil {
		t.Fatal(err)
	}
	got, err := cfg.AskAgentCLI("")
	if err != nil {
		t.Fatalf("stored name must not fail the dispatch: %v", err)
	}
	if got.Agent != grokrun.AgentClaude || got.Model != "claude-opus-5-high" {
		t.Fatalf("ask cli=%+v want the review default", got)
	}
	if label := cfg.EffectiveAskModel(); label != got.Model {
		t.Fatalf("modal would advertise %q while the run uses %q", label, got.Model)
	}
}

func TestEffectiveAskModelMatchesWhatRuns(t *testing.T) {
	for _, tc := range []struct{ name, extra string }{
		{"task only", `, "model": "grok-4.5-high"`},
		{"review only", `, "model": "grok-4.5-high", "reviewModel": "claude-opus-5-high"`},
		{"curated ask model", `, "model": "grok-4.5-high", "reviewModel": "claude-opus-5-high", "askModel": "grok-4.6-high"`},
		{"uncurated ask model", `, "model": "grok-4.5-high", "reviewModel": "claude-opus-5-high", "askModel": "gpt-9"`},
		{"uncurated ask and review", `, "model": "grok-4.5-high", "reviewModel": "gpt-9", "askModel": "gpt-9"`},
		{"uncurated task model", `, "model": "grok-4-fast"`},
		{"all uncurated", `, "model": "grok-4-fast", "reviewModel": "gpt-9", "askModel": "gpt-8"`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg, err := loadAgentConfig(t, tc.extra)
			if err != nil {
				t.Fatal(err)
			}
			cli, err := cfg.AskAgentCLI("")
			if err != nil {
				t.Fatal(err)
			}
			if label := cfg.EffectiveAskModel(); label != cli.Model {
				t.Fatalf("label=%q but the run uses %q", label, cli.Model)
			}
		})
	}
}

// A forged uncurated POST is rejected; a previously stored hand-edited name
// remains selectable so a save does not silently wipe it.
func TestSetAgentSettingsKeepsHandEditedAskModel(t *testing.T) {
	cfg, err := loadAgentConfig(t, `, "askModel": "gpt-9"`)
	if err != nil {
		t.Fatal(err)
	}
	if err := cfg.SetAgentSettings(AgentSettings{AskModel: "invented"}); err == nil {
		t.Fatal("want rejection of an uncurated ask model")
	}
	if got := cfg.Snapshot().AskModel; got != "gpt-9" {
		t.Fatalf("rejected write overwrote askModel: %q", got)
	}
	if err := cfg.SetAgentSettings(AgentSettings{AskModel: "gpt-9"}); err != nil {
		t.Fatalf("re-saving the stored name must succeed: %v", err)
	}
	snap := cfg.Snapshot()
	if snap.AskModel != "gpt-9" {
		t.Fatalf("askModel=%q", snap.AskModel)
	}
	found := false
	for _, g := range cfg.PickerModelGroups(snap.AskModel) {
		for _, c := range g.Choices {
			if c.Value == "gpt-9" && c.Selected {
				found = true
			}
		}
	}
	if !found {
		t.Fatal("hand-edited askModel must stay in the dropdown")
	}
}

func TestGeminiAvailable(t *testing.T) {
	dir := t.TempDir()
	bin := filepath.Join(dir, "agy")
	if err := os.WriteFile(bin, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	var gemini []string
	for _, m := range grokrun.DefaultModels() {
		if m.Agent == grokrun.AgentAntigravity {
			gemini = append(gemini, m.Value)
		}
	}
	missing := filepath.Join(dir, "none")
	for _, c := range []struct {
		name string
		cfg  *Config
		want bool
	}{
		{"installed, no setting names it", &Config{AgyBin: bin, Model: "claude-opus-5-6-high"}, true},
		{"one model on", &Config{AgyBin: bin, DisabledModels: gemini[1:]}, true},
		{"every model off", &Config{AgyBin: bin, DisabledModels: gemini}, false},
		{"not installed", &Config{AgyBin: missing}, false},
		// The row then says what is wrong instead of missing.
		{"not installed, but a setting names it", &Config{AgyBin: missing, ReviewModel: gemini[0]}, true},
		{"nil", nil, false},
	} {
		if got := c.cfg.GeminiAvailable(); got != c.want {
			t.Errorf("%s: %v", c.name, got)
		}
		listed := slices.ContainsFunc(c.cfg.QuotaAccounts(), func(a QuotaAccountInfo) bool { return a.Agent == grokrun.AgentAntigravity })
		if listed != c.want {
			t.Errorf("%s: listed=%v", c.name, listed)
		}
	}
}
