package bot

import (
	"strings"
	"testing"

	"github.com/acoshift/grokwork/internal/grokrun"
)

// Every session has its own rules for shipping. In a project that ships without pull
// requests, a prompt that asks for one contradicts them.
func TestProjectAgentLeavesShippingRulesToTheSession(t *testing.T) {
	p := projectAgentPromptPrefix(grokrun.AgentClaude, "app", Actor{ID: "u1", DisplayName: "Ada"})
	if !strings.Contains(p, "Leave all of that out of the prompt") || !strings.Contains(p, "only when Ada wants something else") || strings.Contains(p, "%!") {
		t.Fatalf("prompt:\n%s", p)
	}
	for _, direct := range []bool{false, true} {
		rules := remoteWorkPromptPrefixMode("grokwork/x", direct, "main")
		if !strings.Contains(rules, "Commit on this branch") || !strings.Contains(strings.ToLower(rules), "not merge") {
			t.Errorf("direct=%v: the session is not told how to ship:\n%s", direct, rules)
		}
	}
}
