package bot

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/acoshift/grokwork/internal/config"
	"github.com/acoshift/grokwork/internal/grokrun"
)

// Every session has its own rules for shipping. In a project that ships without pull
// requests, a prompt that asks for one contradicts them.
func TestProjectAgentLeavesShippingRulesToTheSession(t *testing.T) {
	p := projectAgentPromptPrefix(grokrun.AgentClaude, "app", Actor{ID: "u1", DisplayName: "Ada"}, config.BuiltinCapabilityTemplates["builder"])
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

// What a chat is told depends on the role: rules for work it cannot start only
// make the agent offer that work.
func TestProjectAgentPromptFollowsTheRole(t *testing.T) {
	const (
		plain = "End with where this comes from"
		ships = "Changing code means starting a session"
		looks = "You can start a session that investigates"
		steer = "Before you start a session"
		notes = "Save or change one"
	)
	for role, want := range map[string][]string{
		"operator":     {plain},
		"investigator": {plain, looks, steer},
		"builder":      {ships, steer, notes},
		"admin":        {ships, steer, notes},
	} {
		p := projectAgentPromptPrefix(grokrun.AgentClaude, "app", Actor{ID: "u1", DisplayName: "Ada 100%"}, config.BuiltinCapabilityTemplates[role])
		for _, s := range []string{plain, ships, looks, steer, notes} {
			if got := strings.Contains(p, s); got != slices.Contains(want, s) {
				t.Errorf("%s: has %q = %v", role, s, got)
			}
		}
		if strings.Contains(p, "%!") || strings.Contains(p, "%[") || !strings.Contains(p, "code_search") {
			t.Errorf("%s: prompt:\n%s", role, p)
		}
	}
}

// Grok cannot be limited to grokwork's tools, so a role without a shell here never
// gets a chat on it, or its other tool servers in an investigation.
func TestGrokToolServersNeedARoleWithShell(t *testing.T) {
	b, dir := projectAgentBot(t)
	setModel := chatOnGrok(t, b, dir)
	setModel("grok-4.6-high")
	if err := b.cfg.SetProjectAgentMCPAlways("app", true); err != nil {
		t.Fatal(err)
	}
	attaches := func() bool {
		_, _, ok := b.prepareAgentMCP("t-role", "app", alice.ID, grokrun.AgentGrok, RunPolicy{Tools: new("read_file,grep")})
		return ok
	}
	for role, allowed := range map[string]bool{"operator": false, "investigator": true, "builder": true} {
		if err := b.cfg.SetProjectCapabilityByUser("app", alice.ID, role); err != nil {
			t.Fatal(err)
		}
		if err := b.ProjectAgentAllowed("app", alice.ID); (err == nil) != allowed {
			t.Errorf("%s: chat err=%v", role, err)
		}
		if got := attaches(); got != allowed {
			t.Errorf("%s: an investigation gets the tool servers = %v", role, got)
		}
	}
	if err := b.cfg.SetProjectCapabilityByUser("app", alice.ID, "operator"); err != nil {
		t.Fatal(err)
	}
	if _, err := b.StartProjectAgent(ProjectAgentOpts{Project: "app", Actor: alice, Prompt: "hi"}); !errors.Is(err, ErrProjectAgentGrok) {
		t.Fatalf("err=%v", err)
	}
	if b.FindProjectAgent("app", alice.ID) != "" {
		t.Error("a refused message made a chat")
	}
	// The role changes while a message waits in the queue.
	setModel("claude-opus-5-6-medium")
	if err := os.WriteFile(filepath.Join(dir, "hold"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	id := sendChat(t, b, "one").ThreadID
	sendChat(t, b, "two")
	setModel("grok-4.6-high")
	if err := os.Remove(filepath.Join(dir, "hold")); err != nil {
		t.Fatal(err)
	}
	WaitIdleForTest(b, 10*time.Second)
	th, err := b.history.Get(id)
	if err != nil {
		t.Fatal(err)
	}
	if last := th.Turns[len(th.Turns)-1]; last.Status != "error" || !strings.Contains(last.Error, "runs on Grok") {
		t.Errorf("last turn=%+v", last)
	}
	if n := strings.TrimSpace(readChatFile(t, dir, "n")); n != "1" {
		t.Errorf("%s runs started", n)
	}
}
