package grokrun

import (
	"slices"
	"strings"
	"testing"
)

func TestCustomModelName(t *testing.T) {
	for _, c := range []struct {
		agent               Agent
		id, effort          string
		want                string // empty: refused
		cliModel, cliEffort string
		rate                string
	}{
		{AgentGrok, "grok-5", "low", "grok-5-low", "grok-5", "low", "grok-5"},
		{AgentGrok, " GROK-5 ", "", "grok-5", "grok-5", "", "grok-5"},
		{AgentGrok, "gpt-6.2-sol", "medium", "grok/gpt-6.2-sol-medium", "gpt-6.2-sol", "medium", "grok/gpt-6.2-sol"},
		{AgentGrok, "gemini-4-neon", "high", "grok/gemini-4-neon-high", "gemini-4-neon", "high", "grok/gemini-4-neon"},
		// The same names as the curated ones, so they share a price.
		{AgentGrok, "claude-opus-5-6", "xhigh", "grok-claude-opus-5-6-xhigh", "claude-opus-5-6", "xhigh", "grok-claude-opus-5-6"},
		// Words that used to mean the retired cursor-agent.
		{AgentGrok, "composer-2.5", "", "grok/composer-2.5", "composer-2.5", "", "grok/composer-2.5"},
		{AgentGrok, "kimi-k3", "max", "grok/kimi-k3-max", "kimi-k3", "max", "grok/kimi-k3"},
		{AgentGrok, "grok-4.7-high-fast", "", "grok-4.7-high-fast", "grok-4.7-high-fast", "", "grok-4.7-high-fast"},
		{AgentClaude, "claude-opus-6", "max", "claude-opus-6-max", "claude-opus-6", "max", "claude-opus-6"},
		{AgentClaude, "claude-opus-5-6[1m]", "low", "claude-opus-5-6[1m]-low", "claude-opus-5-6[1m]", "low", "claude-opus-5-6[1m]"},
		{AgentClaude, "mythos-6", "high", "claude/mythos-6-high", "mythos-6", "high", "claude/mythos-6"},
		{AgentAntigravity, "gemini-5-pro-high", "", "gemini-5-pro-high", "gemini-5-pro-high", "", "gemini-5-pro"},
		{AgentAntigravity, "claude-opus-5-6-high", "", "gemini/claude-opus-5-6-high", "claude-opus-5-6-high", "", "gemini/claude-opus-5-6"},
		{AgentAntigravity, "gemini-5-pro", "high", "", "", "", ""},
		{AgentGrok, "--yolo", "", "", "", "", ""},
		{AgentGrok, "a b", "", "", "", "", ""},
		{AgentGrok, "", "low", "", "", "", ""},
		{AgentGrok, "grok-5", "huge", "", "", "", ""},
	} {
		got, err := CustomModelName(c.agent, c.id, c.effort)
		if got != c.want || (err != nil) != (c.want == "") {
			t.Errorf("CustomModelName(%s, %q, %q)=%q, %v want %q", c.agent, c.id, c.effort, got, err, c.want)
			continue
		}
		if err != nil {
			continue
		}
		if a, ok := AgentForModel(got); !ok || a != c.agent {
			t.Errorf("%q runs on %q, want %q", got, a, c.agent)
		}
		if m, e := cliModel(c.agent, got); m != c.cliModel || e != c.cliEffort {
			t.Errorf("%q gives the CLI %q, %q want %q, %q", got, m, e, c.cliModel, c.cliEffort)
		}
		if r := RateModel(got); r != c.rate {
			t.Errorf("RateModel(%q)=%q want %q", got, r, c.rate)
		}
		if next, changed := MigrateRetiredCursorModel(got); changed {
			t.Errorf("%q was taken for a retired name and became %q", got, next)
		}
	}
}

func TestAddedModelReachesEachCLI(t *testing.T) {
	if got := argValue(grokArgs(Options{Model: "grok/gpt-6.2-sol-low", MaxTurns: 1}), "-m"); got != "gpt-6.2-sol" {
		t.Errorf("grok -m=%q", got)
	}
	if got := argValue(antigravityDriver{}.args(argInput{opt: Options{Model: "gemini/claude-opus-5-6-high"}}), "--model"); got != "claude-opus-5-6-high" {
		t.Errorf("agy --model=%q", got)
	}
	if got := argValue(claudeDriver{}.args(argInput{opt: Options{Model: "claude/mythos-6-high"}}), "--model"); got != "mythos-6" {
		t.Errorf("claude --model=%q", got)
	}
}

func TestSameModel(t *testing.T) {
	for _, c := range []struct {
		x, y string
		want bool
	}{
		{"grok/claude-opus-5-6-low", "grok-claude-opus-5-6-low", true},
		{"claude-opus-5-6-low", "grok-claude-opus-5-6-low", false},
		{"grok-4.7-high-fast", "grok-4.7-build-fast-high", true},
		{"grok-4.7-high", "grok-4.7-low", false},
		{"unknown", "unknown", false},
	} {
		if got := SameModel(c.x, c.y); got != c.want {
			t.Errorf("SameModel(%q, %q)=%v", c.x, c.y, got)
		}
	}
}

// The answers are what grok 2.0.31 and agy 1.6.4 printed, shortened.
func TestListModels(t *testing.T) {
	grok := "printf 'You are logged in with cursor.com.\\n\\nDefault model: grok-4.7\\n\\nAvailable models:\\n  - default\\n  * grok-4.7 (default)\\n  - gpt-6.2-sol\\n  - grok-4.7\\n'"
	got, err := ListModels(t.Context(), CLI{Agent: AgentGrok, Bin: fakeCLI(t, "grok", grok)})
	if err != nil || !slices.Equal(got, []string{"grok-4.7", "gpt-6.2-sol"}) {
		t.Errorf("grok: %q, %v", got, err)
	}
	agy := "printf 'gemini-4-neon-high\\tGemini Neon (High)\\ngemini-4-neon-low\\tGemini Neon (Low)\\n'"
	got, err = ListModels(t.Context(), CLI{Agent: AgentAntigravity, Bin: fakeCLI(t, "agy", agy)})
	if err != nil || !slices.Equal(got, []string{"gemini-4-neon-high", "gemini-4-neon-low"}) {
		t.Errorf("agy: %q, %v", got, err)
	}
	if got, err := ListModels(t.Context(), CLI{Agent: AgentGrok, Bin: fakeCLI(t, "grok", "echo Not signed in >&2; exit 1")}); err == nil || !strings.Contains(err.Error(), "Not signed in") {
		t.Errorf("signed out: %q, %v", got, err)
	}
	if got, err := ListModels(t.Context(), CLI{Agent: AgentGrok, Bin: fakeCLI(t, "grok", "echo hello")}); err == nil {
		t.Errorf("no list: %q", got)
	}
}
