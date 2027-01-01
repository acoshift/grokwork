package grokrun

import (
	"fmt"
	"slices"
	"strings"
	"testing"
)

func TestParseAgent(t *testing.T) {
	cases := []struct {
		in   string
		want Agent
		ok   bool
	}{
		{"", AgentGrok, true},
		{"grok", AgentGrok, true},
		{" GROK ", AgentGrok, true},
		{"claude", AgentClaude, true},
		{"Claude-Code", AgentClaude, true},
		{"cc", AgentClaude, true},
		{"cursor", AgentGrok, false},
		{"cursor-agent", AgentGrok, false},
		{"Cursor-Agent", AgentGrok, false},
		{"gpt", AgentGrok, false},
		{"antigravity", AgentAntigravity, true},
		{"agy", AgentAntigravity, true},
		{"Gemini", AgentAntigravity, true},
	}
	for _, c := range cases {
		got, ok := ParseAgent(c.in)
		if got != c.want || ok != c.ok {
			t.Errorf("ParseAgent(%q)=%q,%v want %q,%v", c.in, got, ok, c.want, c.ok)
		}
	}
}

// The zero value must behave as grok so callers that never set Agent keep working.
func TestAgentZeroValueIsGrok(t *testing.T) {
	var a Agent
	if a.Resolve() != AgentGrok || a.String() != "grok" || a.Label() != "Grok" {
		t.Fatalf("zero value resolved to %q/%q", a.String(), a.Label())
	}
	if _, isGrok := a.driver().(grokDriver); !isGrok {
		t.Fatalf("zero value picked %T", a.driver())
	}
	if _, isClaude := AgentClaude.driver().(claudeDriver); !isClaude {
		t.Fatalf("claude picked %T", AgentClaude.driver())
	}
	if RetiredCursorAgent("cursor") && RetiredCursorAgent("cursor-agent") && RetiredCursorAgent("Cursor") {
		if _, isGrok := Agent("cursor").driver().(grokDriver); !isGrok {
			t.Fatal("a retired cursor stamp must run on the grok driver")
		}
	} else {
		t.Fatal("cursor and cursor-agent must be recognized as retired")
	}
}

// A switch on Agent that misses one falls through to grok without an error, so each
// answer must differ from grok's.
func TestEveryAgentIsHandled(t *testing.T) {
	drivers := map[string]bool{}
	for _, a := range Agents() {
		drivers[fmt.Sprintf("%T", a.driver())] = true
		if got, ok := ParseAgent(a.String()); !ok || got != a {
			t.Errorf("ParseAgent(%q)=%q,%v", a, got, ok)
		}
		if a == AgentGrok {
			continue
		}
		for name, get := range map[string]func(Agent) string{
			"Label":                   Agent.Label,
			"DefaultBin":              Agent.DefaultBin,
			"DefaultInvestigateTools": Agent.DefaultInvestigateTools,
			"ShellInvestigateTool":    Agent.ShellInvestigateTool,
			"ExplainTools":            Agent.ExplainTools,
			"Limitations":             Agent.Limitations,
			"suggestConflictTools":    suggestConflictTools,
		} {
			if get(a) == get(AgentGrok) {
				t.Errorf("%s has no answer of its own for %s: %q", a, name, get(a))
			}
		}
	}
	if len(drivers) != len(Agents()) {
		t.Errorf("drivers=%v", drivers)
	}
}

// Tool names are per-agent vocabulary: grok's read_file means nothing to claude,
// so an allowlist must never be shared across agents.
func TestAgentToolVocabularyDiffers(t *testing.T) {
	if got := AgentGrok.DefaultInvestigateTools(); got != "read_file,grep,write_file" {
		t.Errorf("grok file tools=%q", got)
	}
	if got := AgentClaude.DefaultInvestigateTools(); got != "Read,Grep,Glob,Write" {
		t.Errorf("claude file tools=%q", got)
	}
	if got := AgentGrok.InvestigateTools(true); got != "read_file,grep,write_file,run_terminal_command" {
		t.Errorf("grok shell tools=%q", got)
	}
	if got := AgentClaude.InvestigateTools(true); got != "Read,Grep,Glob,Write,Bash" {
		t.Errorf("claude shell tools=%q", got)
	}
	if AgentGrok.InvestigateTools(true) == AgentClaude.InvestigateTools(true) {
		t.Error("agents must not share a tool allowlist")
	}
	if got := AgentGrok.ExplainTools(); got != "read_file,list_dir,grep" {
		t.Errorf("grok explain tools=%q", got)
	}
	if got := AgentClaude.ExplainTools(); got != "Read,Grep,Glob" {
		t.Errorf("claude explain tools=%q", got)
	}
	if strings.Contains(AgentGrok.ExplainTools(), "write") || strings.Contains(AgentClaude.ExplainTools(), "Write") {
		t.Error("explain must not include write tools")
	}
	if strings.Contains(AgentGrok.ExplainTools(), "run_terminal") || strings.Contains(AgentClaude.ExplainTools(), "Bash") {
		t.Error("explain must not include shell")
	}
}

// The dropdown list and the inference table are two halves of one contract: a
// model offered in the UI must route to the agent the UI claims it does, or the
// user picks "claude-sonnet-5" and the run goes to grok.
func TestModelOptionsMatchInference(t *testing.T) {
	opts := ModelOptions()
	if len(opts) == 0 {
		t.Fatal("no model options")
	}
	seen := map[string]bool{}
	for _, opt := range opts {
		got, ok := AgentForModel(opt.Value)
		if !ok {
			t.Errorf("%q is offered in the UI but AgentForModel does not recognize it", opt.Value)
			continue
		}
		if got != opt.Agent {
			t.Errorf("%q declared agent %q but infers %q", opt.Value, opt.Agent, got)
		}
		if opt.Label == "" {
			t.Errorf("%q has no label", opt.Value)
		}
		if seen[opt.Value] {
			t.Errorf("%q listed twice", opt.Value)
		}
		seen[opt.Value] = true
	}
	if !IsKnownModel("claude-opus-5-high") || IsKnownModel("claude-opus-5") || IsKnownModel("not-a-model") || IsKnownModel("opus") {
		t.Error("IsKnownModel disagrees with the option list")
	}
	// Every agent must be represented, or its CLI becomes unselectable in the UI.
	count := map[Agent]int{}
	for _, opt := range opts {
		if !slices.Contains(Agents(), opt.Agent) {
			t.Errorf("%q has unknown agent %q", opt.Value, opt.Agent)
		}
		count[opt.Agent]++
	}
	for _, a := range Agents() {
		if count[a] == 0 {
			t.Errorf("no model is offered for %s", a)
		}
	}
	if opts[0].Value != "grok-4.7-xhigh" || opts[0].Agent != AgentGrok {
		t.Fatalf("first option is %q/%q; newest grok model must lead", opts[0].Value, opts[0].Agent)
	}
	// `grok models` advertises these efforts, plus grok-4.7-build-fast as its
	// own id. Order is the dropdown order.
	wantGrok := []string{
		"grok-4.7-xhigh", "grok-4.7-high", "grok-4.7-medium", "grok-4.7-low",
		"grok-4.7-build-fast-xhigh", "grok-4.7-build-fast-high",
		"grok-4.7-build-fast-medium", "grok-4.7-build-fast-low",
		"grok-4.6-xhigh", "grok-4.6-high", "grok-4.6-medium", "grok-4.6-low",
		"grok-4.5-high", "grok-4.5-medium", "grok-4.5-low",
		"grok-claude-opus-5-6-medium", "grok-claude-opus-5-6-low",
	}
	var gotGrok []string
	for _, opt := range opts {
		if opt.Agent == AgentGrok {
			gotGrok = append(gotGrok, opt.Value)
		}
	}
	if !slices.Equal(gotGrok, wantGrok) {
		t.Fatalf("grok options=\n%v\nwant\n%v", gotGrok, wantGrok)
	}
	// Anthropic's current Claude Code ids, newest first per family, each with
	// the -xhigh/-high effort aliases the picker stamps (the latest Opus
	// and Sonnet also have -medium/-low). Older still-listed ids stay so a stored
	// config value remains selectable.
	wantClaude := []string{
		"claude-fable-5-2-xhigh", "claude-fable-5-2-high",
		"claude-fable-5-1-xhigh", "claude-fable-5-1-high",
		"claude-opus-5-6-xhigh", "claude-opus-5-6-high", "claude-opus-5-6-medium", "claude-opus-5-6-low",
		"claude-opus-5-5-xhigh", "claude-opus-5-5-high",
		"claude-opus-5-xhigh", "claude-opus-5-high",
		"claude-opus-4-8-xhigh", "claude-opus-4-8-high",
		"claude-sonnet-5-6-xhigh", "claude-sonnet-5-6-high", "claude-sonnet-5-6-medium", "claude-sonnet-5-6-low",
		"claude-sonnet-5-5-xhigh", "claude-sonnet-5-5-high",
		"claude-sonnet-5-xhigh", "claude-sonnet-5-high",
		"claude-haiku-5-5-xhigh", "claude-haiku-5-5-high",
		"claude-haiku-4-5-xhigh", "claude-haiku-4-5-high",
		"claude-fable-5-xhigh", "claude-fable-5-high",
	}
	var gotClaude []string
	for _, opt := range opts {
		if opt.Agent == AgentClaude {
			gotClaude = append(gotClaude, opt.Value)
		}
	}
	if !slices.Equal(gotClaude, wantClaude) {
		t.Fatalf("claude options=\n%v\nwant\n%v", gotClaude, wantClaude)
	}
}

func TestAgentForModel(t *testing.T) {
	cases := []struct {
		in   string
		want Agent
		ok   bool
	}{
		{"grok-4.7-xhigh", AgentGrok, true},
		{"grok-4.7-high", AgentGrok, true},
		{"grok-4.7-medium", AgentGrok, true},
		{"grok-4.7-low", AgentGrok, true},
		{"grok-4.7", AgentGrok, true},
		{"grok-4.7-build-fast", AgentGrok, true},
		{"grok-claude-opus-5-6-low", AgentGrok, true},
		{"grok-claude-opus-5-6", AgentGrok, true},
		{"grok-4.7-build-fast-xhigh", AgentGrok, true},
		{"grok-4.7-build-fast-high", AgentGrok, true},
		{"grok-4.6-xhigh", AgentGrok, true},
		{"grok-4.6-high", AgentGrok, true},
		{"grok-4.6-medium", AgentGrok, true},
		{"grok-4.6-low", AgentGrok, true},
		{"grok-4.6", AgentGrok, true},
		{"grok-4.5", AgentGrok, true},
		{"grok-4.5-high", AgentGrok, true},
		{"grok-4.5-medium", AgentGrok, true},
		{"grok-4.5-low", AgentGrok, true},
		{"grok-code-fast-1", AgentGrok, true},
		{"sonnet", AgentClaude, true},
		{"opus", AgentClaude, true},
		{"haiku", AgentClaude, true},
		{"fable", AgentClaude, true},
		{"claude-fable-5-2-xhigh", AgentClaude, true},
		{"claude-fable-5-2-high", AgentClaude, true},
		{"claude-fable-5-2", AgentClaude, true},
		{"claude-fable-5-1-xhigh", AgentClaude, true},
		{"claude-fable-5-1-high", AgentClaude, true},
		{"claude-fable-5-1", AgentClaude, true},
		{"claude-fable-5", AgentClaude, true},
		{"claude-opus-4-8", AgentClaude, true},
		{"claude-opus-5-6-xhigh", AgentClaude, true},
		{"claude-opus-5-6-high", AgentClaude, true},
		{"claude-opus-5-6-medium", AgentClaude, true},
		{"claude-opus-5-6-low", AgentClaude, true},
		{"claude-opus-5-6", AgentClaude, true},
		{"claude-opus-5-5-xhigh", AgentClaude, true},
		{"claude-opus-5-5-high", AgentClaude, true},
		{"claude-opus-5-high", AgentClaude, true},
		{"claude-opus-5", AgentClaude, true},
		{"claude-sonnet-5-6-high", AgentClaude, true},
		{"claude-sonnet-5-6-medium", AgentClaude, true},
		{"claude-sonnet-5-6-low", AgentClaude, true},
		{"claude-sonnet-5-6", AgentClaude, true},
		{"claude-sonnet-5-5-high", AgentClaude, true},
		{"claude-sonnet-5-5", AgentClaude, true},
		{"claude-haiku-5-5-high", AgentClaude, true},
		{"claude-haiku-5-5", AgentClaude, true},
		{"  SONNET  ", AgentClaude, true},
		// Third-party hosts prefix the vendor.
		{"us.anthropic.claude-sonnet-4-5-20250929-v1:0", AgentClaude, true},
		// An unlisted Claude effort still belongs to Claude Code.
		{"claude-opus-5-5-medium", AgentClaude, true},
		{"claude-sonnet-5-5-medium", AgentClaude, true},
		{"claude-haiku-5-5-medium", AgentClaude, true},
		{"claude-opus-5-medium", AgentClaude, true},
		// Retired cursor-agent catalog ids must not be guessed onto grok or
		// Claude. Thinking infixes and the cursor- prefix were that catalog.
		{"composer-2.5", "", false},
		{"claude-fable-5-1-thinking-xhigh", "", false},
		{"claude-opus-5-thinking-high", "", false},
		{"claude-haiku-5-5-thinking-high", "", false},
		{"claude-fable-5-thinking-xhigh", "", false},
		{"cursor-claude-opus-5-5-high", "", false},
		{"cursor-claude-sonnet-5-5-xhigh", "", false},
		{"cursor-grok-4.7-xhigh", "", false},
		{"cursor-grok-4.6-high", "", false},
		{"gpt-5", "", false},
		{"gemini-3-pro", AgentAntigravity, true},
		{"gemini-4-neon-xhigh", AgentAntigravity, true},
		{"cursor-gemini-3-pro", "", false},
		{"glm-5.2-high", "", false},
		{"kimi-k3-max", "", false},
		{"kimi-k2.7-code", "", false},
		// Unknown names must not be guessed at — the caller falls back to the
		// configured agent, and the CLI reports the bad model itself.
		{"", "", false},
		{"some-self-hosted-42", "", false},
	}
	for _, c := range cases {
		got, ok := AgentForModel(c.in)
		if ok != c.ok {
			t.Errorf("AgentForModel(%q) ok=%v want %v", c.in, ok, c.ok)
			continue
		}
		if ok && got != c.want {
			t.Errorf("AgentForModel(%q)=%q want %q", c.in, got, c.want)
		}
	}
}

func TestAgentLimitations(t *testing.T) {
	if got := AgentGrok.Limitations(); got == "" || !containsAll(got, "Investigate", "MCP") {
		t.Errorf("grok limitations=%q", got)
	}
	if got := AgentClaude.Limitations(); got != "" {
		t.Errorf("claude should have no picker caveat, got %q", got)
	}
	if got := LimitationsForModel("composer-2.5", AgentGrok); got != AgentGrok.Limitations() {
		t.Errorf("retired cursor id should use the fallback caveat, got %q", got)
	}
	if got := LimitationsForModel("claude-opus-5", AgentGrok); got != "" {
		t.Errorf("claude model limitations=%q", got)
	}
	if got := LimitationsForModel("", AgentGrok); got != AgentGrok.Limitations() {
		t.Errorf("empty model should use fallback, got %q", got)
	}
	if got := LimitationsForModel("not-a-model", AgentGrok); got != AgentGrok.Limitations() {
		t.Errorf("unknown model should use fallback, got %q", got)
	}
}

func TestMigrateRetiredCursorModel(t *testing.T) {
	cases := []struct {
		in, want string
		changed  bool
	}{
		{"cursor-grok-4.7-high", "grok-4.7-high", true},
		{"cursor-grok-4.6-xhigh", "grok-4.6-xhigh", true},
		{" CURSOR-GROK-4.7-LOW ", "grok-4.7-low", true},
		{"composer-2.5", "", true},
		{"cursor-claude-opus-5-5-high", "", true},
		{"claude-opus-5-thinking-high", "", true},
		// A custom or leftover gpt id is not wiped. It stays a pass-through.
		{"gpt-5.6-sol-medium", "gpt-5.6-sol-medium", false},
		{"grok-4.7-high", "grok-4.7-high", false},
		{"claude-opus-5-high", "claude-opus-5-high", false},
		{"", "", false},
	}
	for _, c := range cases {
		got, changed := MigrateRetiredCursorModel(c.in)
		if got != c.want || changed != c.changed {
			t.Errorf("MigrateRetiredCursorModel(%q)=%q,%v want %q,%v", c.in, got, changed, c.want, c.changed)
		}
	}
}

func containsAll(s string, parts ...string) bool {
	for _, p := range parts {
		if !strings.Contains(s, p) {
			return false
		}
	}
	return true
}

func TestCLIResolvedFillsDefaultBin(t *testing.T) {
	if got := (CLI{Agent: AgentClaude}).Resolved().Bin; got != "claude" {
		t.Errorf("claude bin=%q", got)
	}
	if got := (CLI{Agent: "cursor"}).Resolved().Bin; got != "grok" {
		t.Errorf("retired cursor stamp bin=%q", got)
	}
	if got := (CLI{}).Resolved().Bin; got != "grok" {
		t.Errorf("default bin=%q", got)
	}
	if got := (CLI{Agent: AgentClaude, Bin: "/opt/claude"}).Resolved().Bin; got != "/opt/claude" {
		t.Errorf("explicit bin overwritten: %q", got)
	}
}
