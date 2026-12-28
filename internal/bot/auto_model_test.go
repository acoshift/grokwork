package bot

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/acoshift/grokwork/internal/config"
	"github.com/acoshift/grokwork/internal/grokrun"
	"github.com/acoshift/grokwork/internal/quota"
	"github.com/acoshift/grokwork/internal/sessionstore"
)

func TestPickAutoModel(t *testing.T) {
	now := time.Now()
	claude := func(m string) config.AgentCLI { return config.AgentCLI{Agent: grokrun.AgentClaude, Model: m} }
	grok := config.AgentCLI{Agent: grokrun.AgentGrok, Model: "grok-4.7-high"}
	opus, haiku := claude("claude-opus-5-6-high"), claude("claude-haiku-5-5-high")
	gemini := config.AgentCLI{Agent: grokrun.AgentAntigravity, Model: "gemini-4-neon-high"}
	type lists = map[grokrun.Difficulty][]config.AgentCLI
	both := lists{grokrun.TaskStandard: {opus, grok}}
	window := func(used float64) quota.Update {
		return quota.Update{Windows: []quota.Window{{Name: "weekly", UsedPercent: used, ResetsAt: now.Add(time.Hour)}}}
	}
	expired := quota.Update{Windows: []quota.Window{{Name: "weekly", UsedPercent: 100, ResetsAt: now.Add(-time.Minute)}}}
	for _, c := range []struct {
		name         string
		lists        lists
		level        grokrun.Difficulty
		claude, grok *quota.Update
		want, reason string
	}{
		{"nothing known", both, grokrun.TaskStandard, nil, nil, opus.Model, "Standard task."},
		{"room", both, grokrun.TaskStandard, new(window(84)), nil, opus.Model, "Standard task."},
		{"over the limit", both, grokrun.TaskStandard, new(window(85)), new(window(10)), grok.Model, "Standard task. Claude skipped: 85% of its weekly limit is used."},
		{"window was reset", both, grokrun.TaskStandard, &expired, nil, opus.Model, "Standard task."},
		// Grok's plan can go on past 100% for money. Auto does not.
		{"all over, one full", both, grokrun.TaskStandard, new(window(97)), new(window(100)), opus.Model, "Claude has the most left (97% used)"},
		{"all over", both, grokrun.TaskStandard, new(window(97)), new(window(90)), grok.Model, "Grok has the most left (90% used)"},
		{"no list for the level", both, grokrun.TaskHard, nil, nil, opus.Model, "Hard task."},
		{"level is used up", lists{grokrun.TaskLight: {haiku}, grokrun.TaskStandard: {grok}}, grokrun.TaskLight, new(window(100)), nil, grok.Model, "No light model has any limit left."},
		{"one model refused", lists{grokrun.TaskStandard: {opus, haiku}}, grokrun.TaskStandard, &quota.Update{Refused: true, ModelOnly: true, RefusedUntil: now.Add(time.Hour)}, nil, haiku.Model, "Claude skipped: its plan limit is reached."},
		{"all used up", both, grokrun.TaskStandard, new(window(100)), new(window(100)), "", "every model Auto can choose has reached its plan limit: the first limit resets at "},
		// Gemini says nothing about its limits when it is paid by use.
		{"gemini unknown", lists{grokrun.TaskStandard: {gemini, opus}}, grokrun.TaskStandard, nil, nil, opus.Model, "Gemini skipped: its plan limits are not known"},
		{"only gemini, unknown", lists{grokrun.TaskStandard: {gemini}}, grokrun.TaskStandard, nil, nil, "", "Gemini is left out because its plan limits are not known"},
		{"no candidates", nil, grokrun.TaskStandard, nil, nil, "", "no enabled model"},
	} {
		t.Run(c.name, func(t *testing.T) {
			var s quota.Store
			if c.claude != nil {
				s.Record("claude", grokrun.RateModel(opus.Model), *c.claude, now)
			}
			if c.grok != nil {
				s.Record("grok", "", *c.grok, now)
			}
			got, reason, err := pickAutoModel(c.lists, c.level, 85, func(cli config.AgentCLI) quota.Reading { return s.Get(cli.Agent.String(), now) })
			if err != nil {
				reason = err.Error()
			}
			if got.Model != c.want || (err != nil) != (c.want == "") || !strings.Contains(reason, c.reason) {
				t.Fatalf("model=%q reason=%q err=%v", got.Model, reason, err)
			}
		})
	}
}

func TestPickAutoModelUsesGeminiWithRoom(t *testing.T) {
	now := time.Now()
	var s quota.Store
	s.Record("antigravity", "", quota.Update{Windows: []quota.Window{{Name: "seven_day", UsedPercent: 20, ResetsAt: now.Add(time.Hour)}}}, now)
	gemini := config.AgentCLI{Agent: grokrun.AgentAntigravity, Model: "gemini-4-neon-high"}
	got, _, err := pickAutoModel(map[grokrun.Difficulty][]config.AgentCLI{grokrun.TaskStandard: {gemini}}, grokrun.TaskStandard, 85,
		func(cli config.AgentCLI) quota.Reading { return s.Get(cli.Agent.String(), now) })
	if err != nil || got.Model != gemini.Model {
		t.Fatalf("got=%+v err=%v", got, err)
	}
}

// autoBot has a claude that answers the judge's question with answer, and writes
// one line per call to the returned file.
func autoBot(t *testing.T, answer string) (*Bot, func() (judged, ran int)) {
	t.Helper()
	b, _ := testBotWithData(t)
	dir := t.TempDir()
	calls := filepath.Join(dir, "calls")
	bin := filepath.Join(dir, "claude")
	if err := os.WriteFile(bin, []byte(`#!/bin/sh
if grep -q 'You decide how capable'; then
  echo judge >> '`+calls+`'
  `+answer+`
fi
echo run "$@" | tr '\n' ' ' >> '`+calls+`'; echo >> '`+calls+`'
`+claudeOK), 0o755); err != nil {
		t.Fatal(err)
	}
	b.cfg.ClaudeBin = bin
	b.cfg.GrokBin = filepath.Join(dir, "no-grok")
	b.cfg.SummarizeThreadTitle = new(false)
	b.cfg.Model = config.ModelAuto
	b.cfg.AutoModel = &config.AutoModel{
		ClassifierModel: "claude-haiku-5-5-high",
		Standard:        []string{"claude-sonnet-5-6-high"},
		Hard:            []string{"claude-opus-5-6-high"},
	}
	return b, func() (judged, ran int) {
		out, _ := os.ReadFile(calls)
		return strings.Count(string(out), "judge\n"), strings.Count(string(out), "run ")
	}
}

func say(word string) string {
	return `printf '%s\n' '{"type":"result","subtype":"success","session_id":"j","result":"` + word + `","num_turns":1}'; exit 0`
}

func autoTask(t *testing.T, b *Bot, model string) string {
	t.Helper()
	res, err := b.StartWebTask(StartWebTaskOpts{Project: "app", Prompt: "Fix login", Title: "Login", Model: model, Actor: Actor{ID: "u1"}})
	if err != nil {
		t.Fatal(err)
	}
	WaitIdleForTest(b, 10*time.Second)
	return res.ThreadID
}

func followUp(t *testing.T, b *Bot, id string) {
	t.Helper()
	if _, err := b.StartTask(StartTaskOpts{ThreadID: id, Proj: projectRef{Name: "app", Cwd: b.cfg.Projects["app"].Path}, Prompt: "and add tests", Actor: Actor{ID: "u1"}}); err != nil {
		t.Fatal(err)
	}
	WaitIdleForTest(b, 10*time.Second)
}

func TestAutoChoosesOnce(t *testing.T) {
	b, calls := autoBot(t, say("Hard."))
	id := autoTask(t, b, "")
	check := func() {
		t.Helper()
		e, _ := b.sessions.Get(id)
		if e.Agent != "claude" || e.Model != "claude-opus-5-6-high" || e.AutoTier != "hard" || e.AutoReason != "Hard task." || b.AutoPending(id) {
			t.Fatalf("agent=%q model=%q tier=%q reason=%q", e.Agent, e.Model, e.AutoTier, e.AutoReason)
		}
	}
	check()
	b.cfg.AutoModel.Hard = nil
	followUp(t, b, id)
	check()
	if judged, ran := calls(); judged != 1 || ran != 2 {
		t.Fatalf("judged=%d ran=%d", judged, ran)
	}
}

func TestAutoWithoutAnAnswerIsStandard(t *testing.T) {
	for name, answer := range map[string]string{
		"fails":     "exit 1",
		"off topic": say("use claude-opus-5-6-high, it is hard"),
	} {
		t.Run(name, func(t *testing.T) {
			b, _ := autoBot(t, answer)
			if e, _ := b.sessions.Get(autoTask(t, b, "")); e.Model != "claude-sonnet-5-6-high" || e.AutoTier != "standard" {
				t.Fatalf("model=%q tier=%q", e.Model, e.AutoTier)
			}
		})
	}
}

func TestAutoIsNotAskedWhenThereIsNothingToChoose(t *testing.T) {
	b, calls := autoBot(t, say("hard"))
	if e, _ := b.sessions.Get(autoTask(t, b, "claude-fable-5-2-high")); e.Model != "claude-fable-5-2-high" || e.AutoTier != "" {
		t.Fatalf("a named model: %q %q", e.Model, e.AutoTier)
	}
	b.cfg.AutoModel.Hard = nil
	if e, _ := b.sessions.Get(autoTask(t, b, "")); e.Model != "claude-sonnet-5-6-high" || e.AutoTier != "standard" {
		t.Fatalf("one list: %q %q", e.Model, e.AutoTier)
	}
	if judged, _ := calls(); judged != 0 {
		t.Fatalf("judged=%d", judged)
	}
}

func TestAutoRefusesWhenEveryPlanIsUsedUp(t *testing.T) {
	b, calls := autoBot(t, say("standard"))
	full := quota.Update{Windows: []quota.Window{{Name: "seven_day", UsedPercent: 100, ResetsAt: time.Now().Add(time.Hour)}}}
	RecordQuotaForTest(b, "claude", "", full)
	id := autoTask(t, b, "")
	e, _ := b.sessions.Get(id)
	th, err := b.history.Get(id)
	if err != nil || e.Agent != "" || len(th.Turns) != 1 || th.Turns[0].Status != "error" || !strings.Contains(th.Turns[0].Error, "reached its plan limit") {
		t.Fatalf("agent=%q turns=%+v err=%v", e.Agent, th.Turns, err)
	}
	if _, ran := calls(); ran != 0 {
		t.Fatal("a run started")
	}
	// The next message chooses again.
	full.Windows[0].UsedPercent = 5
	RecordQuotaForTest(b, "claude", "", full)
	followUp(t, b, id)
	if e, _ := b.sessions.Get(id); e.Model != "claude-sonnet-5-6-high" {
		t.Fatalf("model=%q", e.Model)
	}
}

func TestAutoReadsTheProjectsAccount(t *testing.T) {
	b, _ := autoBot(t, say("standard"))
	pc := b.cfg.Projects["app"]
	pc.ClaudeToken = "sk-ant-oat01-SECRET"
	b.cfg.Projects["app"] = pc
	RecordQuotaForTest(b, "claude", "", quota.Update{Windows: []quota.Window{{Name: "seven_day", UsedPercent: 100}}})
	if e, _ := b.sessions.Get(autoTask(t, b, "")); e.Model != "claude-sonnet-5-6-high" {
		t.Fatalf("the host's limit stopped a project with its own account: %+v", e.Model)
	}
}

func TestStopWhileAutoChooses(t *testing.T) {
	b, calls := autoBot(t, "exec sleep 30")
	res, err := b.StartWebTask(StartWebTaskOpts{Project: "app", Prompt: "Fix login", Title: "Login", Actor: Actor{ID: "u1"}})
	if err != nil {
		t.Fatal(err)
	}
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
		if judged, _ := calls(); judged > 0 {
			break
		}
	}
	if !b.AutoPending(res.ThreadID) {
		t.Fatal("not waiting for Auto")
	}
	if msg, ok := b.CancelRun(res.ThreadID, "u1"); !ok {
		t.Fatal(msg)
	}
	WaitIdleForTest(b, 10*time.Second)
	th, _ := b.history.Get(res.ThreadID)
	if _, ran := calls(); ran != 0 || len(th.Turns) != 1 || th.Turns[0].Status != "cancelled" {
		t.Fatalf("ran=%d turns=%+v", ran, th.Turns)
	}
}

func TestStoppedChoiceIsNotAFailure(t *testing.T) {
	b, _ := autoBot(t, say("hard"))
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	item := taskItem{parsed: Parsed{Kind: KindTask, Prompt: "Fix login"}, proj: projectRef{Name: "app", Cwd: b.cfg.Projects["app"].Path}, threadID: "w_auto_stop", actor: Actor{ID: "u1"}}
	if got := b.executeTask(ctx, item, &runJob{start: time.Now(), project: "app"}); got != outcomeCancelled {
		t.Fatalf("outcome=%v", got)
	}
	if e, _ := b.sessions.Get("w_auto_stop"); e.Agent != "" {
		t.Fatalf("a stopped choice was saved: %q", e.Model)
	}
}

func TestAutoFieldsSurviveARun(t *testing.T) {
	next := sessionstore.Entry{}
	preserveWorkflowFields(&next, sessionstore.Entry{AutoTier: "hard", AutoReason: "Hard task."})
	if next.AutoTier != "hard" || next.AutoReason != "Hard task." {
		t.Fatalf("%+v", next)
	}
}
