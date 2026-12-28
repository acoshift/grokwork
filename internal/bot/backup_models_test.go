package bot

import (
	"errors"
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

const (
	downReview = "claude-opus-5-6-high"
	apiDown    = `{"type":"result","subtype":"success","is_error":true,"terminal_reason":"api_error","api_error_status":529,"session_id":"dead","num_turns":1,"usage":{"output_tokens":0},"result":"API Error: 529 Overloaded."}`
)

// backupBot reviews with claude, whose backup is a working gemini. claude prints out
// and exits with code 1. The function counts the claude runs.
func backupBot(t *testing.T, out string) (*Bot, string, func() int) {
	t.Helper()
	b, dir := geminiBot(t)
	calls := filepath.Join(dir, "claude-calls")
	bin := filepath.Join(dir, "claude")
	if err := os.WriteFile(bin, []byte("#!/bin/sh\ncat >/dev/null\necho x >> '"+calls+"'\ncat <<'EOF'\n"+out+"\nEOF\nexit 1\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	b.cfg.ClaudeBin = bin
	b.cfg.SummarizeThreadTitle = new(false)
	b.cfg.ReviewModel, b.cfg.ReviewBackupModels = downReview, []string{"claude-sonnet-5-6-high", geminiModel}
	return b, dir, func() int {
		raw, _ := os.ReadFile(calls)
		return strings.Count(string(raw), "x")
	}
}

func review(t *testing.T, b *Bot, model string) (string, sessionstore.Entry) {
	t.Helper()
	res, err := b.StartCommitReview(CommitReviewOpts{Project: "app", Owner: "acme", Repo: "app", SHA: "abcdef1234567", Model: model, Actor: Actor{ID: "u1"}})
	if err != nil {
		t.Fatal(err)
	}
	WaitIdleForTest(b, 15*time.Second)
	e, _ := b.sessions.Get(res.ThreadID)
	return res.ThreadID, e
}

func TestReviewMovesToABackup(t *testing.T) {
	b, dir, calls := backupBot(t, apiDown)
	id, e := review(t, b, "")
	// Both claude models are tried: one that is overloaded says nothing about another.
	if e.Agent != "antigravity" || e.Model != geminiModel || e.SessionID != "conv-1" || len(e.BackupModels) != 0 || calls() != 2 {
		t.Fatalf("agent=%q model=%q session=%q backups=%v claude runs=%d", e.Agent, e.Model, e.SessionID, e.BackupModels, calls())
	}
	th, err := b.history.Get(id)
	if err != nil || len(th.Turns) != 1 || th.Turns[0].Agent != "antigravity" || th.Turns[0].Status == "error" {
		t.Fatalf("turns=%+v err=%v", th.Turns, err)
	}
	events, err := b.events.Read(id)
	if err != nil {
		t.Fatal(err)
	}
	var notes []string
	for _, ev := range events {
		if strings.Contains(string(ev.Data), "Moved from") {
			notes = append(notes, string(ev.Data))
		}
	}
	if len(notes) != 2 || !strings.Contains(notes[0], "Moved from claude-opus-5-6-high to claude-sonnet-5-6-high: it did not answer.") {
		t.Errorf("notes=%q", notes)
	}

	// The next one does not wait for claude to fail again, and the form says so.
	if got := b.DefaultReviewModel("app"); got != geminiModel {
		t.Errorf("default=%q", got)
	}
	if _, e := review(t, b, ""); e.Model != geminiModel || calls() != 2 {
		t.Errorf("model=%q claude runs=%d", e.Model, calls())
	}
	// A follow-up stays in its conversation.
	followUp(t, b, id)
	if args := readFile(t, dir, "args.3"); !strings.Contains(args, "conv-1") {
		t.Errorf("args=%s", args)
	}
}

func TestSessionStaysWithItsModel(t *testing.T) {
	const tool = `{"type":"assistant","session_id":"dead","message":{"content":[{"type":"tool_use","name":"Bash","input":{"command":"gh pr comment"}}]}}` + "\n"
	for _, c := range []struct{ name, out, model string }{
		{"the agent had begun", tool + apiDown, ""},
		{"a person named it", apiDown, downReview},
		{"the task failed", `{"type":"result","subtype":"error_during_execution","is_error":true,"session_id":"dead","errors":["something else"]}`, ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			b, _, calls := backupBot(t, c.out)
			if _, e := review(t, b, c.model); e.Model != downReview || calls() != 1 {
				t.Errorf("model=%q claude runs=%d", e.Model, calls())
			}
		})
	}
}

func TestReviewStartsOnABackup(t *testing.T) {
	full := quota.Update{Windows: []quota.Window{{Name: "seven_day", UsedPercent: 100, ResetsAt: time.Now().Add(time.Hour)}}}
	for name, set := range map[string]func(*Bot){
		"limit":         func(b *Bot) { RecordQuotaForTest(b, "claude", "", full) },
		"not installed": func(b *Bot) { b.cfg.ClaudeBin = filepath.Join(t.TempDir(), "none") },
	} {
		t.Run(name, func(t *testing.T) {
			b, _, calls := backupBot(t, apiDown)
			set(b)
			if _, e := review(t, b, ""); e.Model != geminiModel || calls() != 0 {
				t.Errorf("model=%q claude runs=%d", e.Model, calls())
			}
			// With nothing else left, the configured model is tried all the same.
			b.agySignedOut.Store(true)
			if _, e := review(t, b, ""); e.Model != downReview {
				t.Errorf("model=%q", e.Model)
			}
		})
	}
}

func TestTryModels(t *testing.T) {
	b, _, _ := backupBot(t, apiDown)
	cli, _ := b.cfg.ReviewAgentCLI("")
	unavailable := func() error {
		_, err := grokrun.SummarizeTitle(t.Context(), grokrun.CLI{Agent: grokrun.AgentGrok, Bin: "/none"}, "x", t.TempDir(), 0)
		return err
	}()
	run := func(always bool, fail error) (tried []string, err error) {
		err = b.TryModels(t.Context(), "app", cli, always, func(c config.AgentCLI) error {
			tried = append(tried, c.Model)
			if len(tried) == 1 {
				return fail
			}
			return nil
		})
		return tried, err
	}
	if tried, err := run(false, errors.New("bad answer")); err == nil || len(tried) != 1 {
		t.Errorf("another failure: tried=%v err=%v", tried, err)
	}
	if tried, err := run(true, errors.New("bad answer")); err != nil || len(tried) != 2 {
		t.Errorf("always: tried=%v err=%v", tried, err)
	}
	// The account is down, so its other model is not tried.
	if tried, err := run(false, unavailable); err != nil || len(tried) != 2 || tried[1] != geminiModel {
		t.Errorf("outage: tried=%v err=%v", tried, err)
	}
}

func TestTitleUsesABackup(t *testing.T) {
	b, _, calls := backupBot(t, apiDown)
	b.cfg.SummarizeModel, b.cfg.SummarizeBackupModels = "claude-haiku-5-5-high", []string{geminiModel}
	if title, ok := b.summarizeTitleOnce("app", "t1", "Fix login", t.TempDir()); !ok || title != "Did it." || calls() != 1 {
		t.Fatalf("title=%q ok=%v claude runs=%d", title, ok, calls())
	}
}

func TestAutoMovesToABackup(t *testing.T) {
	b, _, calls := backupBot(t, apiDown)
	RecordQuotaForTest(b, "antigravity", "", quota.Update{Windows: []quota.Window{{Name: "seven_day", UsedPercent: 5, ResetsAt: time.Now().Add(time.Hour)}}})
	b.cfg.Model = config.ModelAuto
	b.cfg.AutoModel = &config.AutoModel{Standard: []string{"claude-sonnet-5-6-high", geminiModel}}
	e, _ := b.sessions.Get(autoTask(t, b, ""))
	if e.Model != geminiModel || e.AutoTier != "standard" || !strings.Contains(e.AutoReason, "Moved from claude-sonnet-5-6-high") || calls() != 1 {
		t.Fatalf("model=%q tier=%q reason=%q claude runs=%d", e.Model, e.AutoTier, e.AutoReason, calls())
	}
	// Now Auto knows.
	if e, _ := b.sessions.Get(autoTask(t, b, "")); e.Model != geminiModel || !strings.Contains(e.AutoReason, "Claude skipped: it could not be reached.") || calls() != 1 {
		t.Errorf("model=%q reason=%q claude runs=%d", e.Model, e.AutoReason, calls())
	}
	// Paying by use is not a choice Auto makes, as a backup either.
	b.quotas = quota.Store{}
	if e, _ := b.sessions.Get(autoTask(t, b, "")); e.Model != "claude-sonnet-5-6-high" || calls() != 2 {
		t.Errorf("model=%q claude runs=%d", e.Model, calls())
	}
	// Everything is down or unknown: the model that is down is tried again.
	if e, _ := b.sessions.Get(autoTask(t, b, "")); e.Model != "claude-sonnet-5-6-high" || calls() != 3 {
		t.Errorf("model=%q claude runs=%d", e.Model, calls())
	}
}
