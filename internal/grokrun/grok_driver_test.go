package grokrun

import (
	"slices"
	"testing"
)

func TestGrokCLIModel(t *testing.T) {
	cases := []struct {
		in, model, effort string
	}{
		{"grok-4.7-xhigh", "grok-4.7", "xhigh"},
		{"grok-4.7-high", "grok-4.7", "high"},
		{"grok-4.7-medium", "grok-4.7", "medium"},
		{"grok-4.7-low", "grok-4.7", "low"},
		{"grok-4.7", "grok-4.7", ""},
		{" GROK-4.7-XHIGH ", "grok-4.7", "xhigh"},
		{"grok-4.7-build-fast", "grok-4.7-build-fast", ""},
		{"grok-4.7-build-fast-xhigh", "grok-4.7-build-fast", "xhigh"},
		{"grok-4.7-build-fast-high", "grok-4.7-build-fast", "high"},
		{"grok-4.7-build-fast-medium", "grok-4.7-build-fast", "medium"},
		{"grok-4.7-build-fast-low", "grok-4.7-build-fast", "low"},
		{" GROK-4.7-BUILD-FAST-HIGH ", "grok-4.7-build-fast", "high"},
		{"grok-4.6-xhigh", "grok-4.6", "xhigh"},
		{" GROK-4.6-XHIGH ", "grok-4.6", "xhigh"},
		{"grok-4.6-high", "grok-4.6", "high"},
		{"grok-4.6-medium", "grok-4.6", "medium"},
		{"grok-4.6-low", "grok-4.6", "low"},
		{"grok-4.6", "grok-4.6", ""},
		{"grok-4.5", "grok-4.5", ""},
		{"grok-4.5-high", "grok-4.5", "high"},
		{"grok-4.5-medium", "grok-4.5", "medium"},
		{"grok-4.5-low", "grok-4.5", "low"},
		{" GROK-4.5-LOW ", "grok-4.5", "low"},
		// Claude models on the grok CLI go out under the CLI's own name.
		{"grok-claude-opus-5-6-medium", "claude-opus-5-6", "medium"},
		{"grok-claude-opus-5-6-low", "claude-opus-5-6", "low"},
		{" GROK-CLAUDE-OPUS-5-6-LOW ", "claude-opus-5-6", "low"},
		{"grok-claude-opus-5-6", "claude-opus-5-6", ""},
		// Retired cursor-agent aliases for the same grok catalog id.
		{"cursor-grok-4.7-xhigh", "grok-4.7", "xhigh"},
		{"cursor-grok-4.6-xhigh", "grok-4.6", "xhigh"},
		// A cursor-only id is not a grok model; omit -m.
		{"composer-2.5", "", ""},
		{"cursor-claude-opus-5-5-high", "", ""},
		{"", "", ""},
	}
	for _, c := range cases {
		model, effort := grokCLIModel(c.in)
		if model != c.model || effort != c.effort {
			t.Errorf("grokCLIModel(%q)=%q,%q want %q,%q", c.in, model, effort, c.model, c.effort)
		}
	}
}

func TestGrokArgsXhighMapsToEffort(t *testing.T) {
	args := grokArgs(Options{Model: "grok-4.6-xhigh", MaxTurns: 1})
	if got := argValue(args, "-m"); got != "grok-4.6" {
		t.Errorf("-m=%q want grok-4.6 in %v", got, args)
	}
	if got := argValue(args, "--effort"); got != "xhigh" {
		t.Errorf("--effort=%q want xhigh in %v", got, args)
	}
}

func TestRateModelStripsGrokAndClaudeEffort(t *testing.T) {
	cases := []struct{ in, want string }{
		{"grok-4.7-xhigh", "grok-4.7"},
		{"grok-4.7-high", "grok-4.7"},
		{"grok-4.7-medium", "grok-4.7"},
		{"grok-4.7-low", "grok-4.7"},
		{"grok-4.6-xhigh", "grok-4.6"},
		{" GROK-4.6-HIGH ", "grok-4.6"},
		{"grok-4.6-medium", "grok-4.6"},
		{"grok-4.6-low", "grok-4.6"},
		{"grok-4.5-low", "grok-4.5"},
		{"grok-4.5-medium", "grok-4.5"},
		{"grok-4.6", "grok-4.6"},
		// Fast is its own catalog id. Peeling it onto grok-4.7 would price a
		// 2x model at the base rate.
		{"grok-4.7-build-fast", "grok-4.7-build-fast"},
		{"grok-4.7-build-fast-xhigh", "grok-4.7-build-fast"},
		{"grok-4.7-build-fast-low", "grok-4.7-build-fast"},
		// The grok account pays for these, so they do not share Claude Code's row.
		{"grok-claude-opus-5-6-medium", "grok-claude-opus-5-6"},
		{"grok-claude-opus-5-6-low", "grok-claude-opus-5-6"},
		{"claude-fable-5-2-xhigh", "claude-fable-5-2"},
		{"claude-fable-5-1-xhigh", "claude-fable-5-1"},
		{"claude-opus-5-high", "claude-opus-5"},
		{"claude-haiku-4-5-high", "claude-haiku-4-5"},
		{"claude-opus-5-6-high", "claude-opus-5-6"},
		{"claude-opus-5-6-medium", "claude-opus-5-6"},
		{"claude-opus-5-6-low", "claude-opus-5-6"},
		{"claude-opus-5-6-xhigh", "claude-opus-5-6"},
		{"claude-opus-5-5-high", "claude-opus-5-5"},
		{"claude-opus-5-5-xhigh", "claude-opus-5-5"},
		{"claude-sonnet-5-6-xhigh", "claude-sonnet-5-6"},
		{"claude-sonnet-5-6-medium", "claude-sonnet-5-6"},
		{"claude-sonnet-5-6-low", "claude-sonnet-5-6"},
		{"claude-sonnet-5-5-xhigh", "claude-sonnet-5-5"},
		{"claude-haiku-5-5-high", "claude-haiku-5-5"},
		{"claude-opus-5", "claude-opus-5"},
		// An unlisted Claude effort still prices on the Claude base.
		{"claude-opus-5-5-medium", "claude-opus-5-5"},
		// Retired cursor-agent ids keep the name a past turn recorded.
		{"cursor-grok-4.7-xhigh", "cursor-grok-4.7-xhigh"},
		{"cursor-grok-4.6-xhigh", "cursor-grok-4.6-xhigh"},
		{"cursor-claude-opus-5-5-high", "cursor-claude-opus-5-5-high"},
		{"cursor-claude-opus-5-5-xhigh", "cursor-claude-opus-5-5-xhigh"},
		{"cursor-claude-sonnet-5-5-high", "cursor-claude-sonnet-5-5-high"},
		{"claude-haiku-5-5-thinking-high", "claude-haiku-5-5-thinking-high"},
		{"claude-fable-5-1-thinking-xhigh", "claude-fable-5-1-thinking-xhigh"},
		{"glm-5.2-high", "glm-5.2-high"},
		{"gpt-5.6-sol-medium", "gpt-5.6-sol-medium"},
		{"", ""},
	}
	for _, c := range cases {
		if got := RateModel(c.in); got != c.want {
			t.Errorf("RateModel(%q)=%q want %q", c.in, got, c.want)
		}
	}
}

func TestGrokArgsPlainModelOmitsEffort(t *testing.T) {
	args := grokArgs(Options{Model: "grok-4.6", MaxTurns: 1})
	if got := argValue(args, "-m"); got != "grok-4.6" {
		t.Errorf("-m=%q in %v", got, args)
	}
	if slices.Contains(args, "--effort") {
		t.Errorf("plain grok-4.6 must not pass --effort: %v", args)
	}
}
