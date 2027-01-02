package bot

import (
	"bytes"
	"context"
	"errors"
	"io"
	"log"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/acoshift/grokwork/internal/config"
	"github.com/acoshift/grokwork/internal/ghpr"
	"github.com/acoshift/grokwork/internal/runjournal"
	"github.com/acoshift/grokwork/internal/sessionstore"
)

// A snowflake: with Discord on, this unit is a thread.
const oldThread = "123456789012345678"

// offBot is a bot without Discord, in a project that still has its channel. What it
// logs as a problem fails the test.
func offBot(t *testing.T) *Bot {
	t.Helper()
	b, _ := mergeSessionBot(t)
	b.cfg.NotifyOnDone = config.NotifyOnDoneAlways
	var logged bytes.Buffer
	log.SetOutput(io.MultiWriter(&logged, os.Stderr))
	t.Cleanup(func() {
		WaitIdleForTest(b, 5*time.Second)
		log.SetOutput(os.Stderr)
		for line := range strings.Lines(logged.String()) {
			if low := strings.ToLower(line); strings.Contains(low, "discord session") || strings.Contains(low, "warn: notify") || strings.Contains(low, "panic") {
				t.Errorf("logged: %s", line)
			}
		}
	})
	return b
}

func TestRunWithoutDiscord(t *testing.T) {
	b := offBot(t)
	alice := Actor{ID: "223456789012345678", DisplayName: "Alice"}
	if err := b.sessions.Set(oldThread, sessionstore.Entry{Project: "app", OwnerID: alice.ID, BriefMsgID: "1"}); err != nil {
		t.Fatal(err)
	}
	started, err := b.StartWebTask(StartWebTaskOpts{Project: "app", Prompt: "do it", Actor: alice})
	if err != nil {
		t.Fatal(err)
	}
	if b.hasDiscordSurface(started.ThreadID) || started.DiscordURL != "" {
		t.Fatalf("started in Discord: %+v", started)
	}
	if _, err := b.StartContinue(ContinueOpts{ThreadID: oldThread, Prompt: "go on", Actor: alice}); err != nil {
		t.Fatal(err)
	}
	WaitIdleForTest(b, 15*time.Second)
	for _, id := range []string{started.ThreadID, oldThread} {
		h, err := b.history.Get(id)
		if err != nil || len(h.Turns) != 1 || h.Turns[0].Status != "done" {
			t.Errorf("unit %s: turns=%+v err=%v", id, h.Turns, err)
		}
	}
	items, err := b.inbox.List(alice.ID)
	if err != nil {
		t.Fatal(err)
	}
	told := map[string]bool{}
	for _, it := range items {
		told[it.UnitID] = true
	}
	if !told[started.ThreadID] || !told[oldThread] {
		t.Errorf("the inbox has %+v", items)
	}
}

func TestRecoverWithoutDiscord(t *testing.T) {
	b := offBot(t)
	cwd, _ := b.cfg.ProjectPath("app")
	if err := b.sessions.Set(oldThread, sessionstore.Entry{Project: "app"}); err != nil {
		t.Fatal(err)
	}
	if err := b.Runs().Save(&runjournal.Journal{
		ThreadID: oldThread, Host: b.hostname,
		Active: &runjournal.TaskRecord{
			ID: "t1", Status: runjournal.StatusRunning, Prompt: "go on", Project: "app", ProjectCwd: cwd,
			Source: "discord", Attempt: 1, CreatedAt: time.Now().UTC().Format(time.RFC3339),
		},
	}); err != nil {
		t.Fatal(err)
	}
	b.EnableReadyGate()
	if err := b.RecoverActiveRuns(t.Context()); err != nil {
		t.Fatal(err)
	}
	b.SetReady(true)
	WaitIdleForTest(b, 15*time.Second)
	if h, err := b.history.Get(oldThread); err != nil || len(h.Turns) != 1 || h.Turns[0].Status != "done" {
		t.Fatalf("turns=%+v err=%v", h.Turns, err)
	}
}

// Failed checks are noted once, and the automatic fix starts.
func TestCIFailureWithoutDiscord(t *testing.T) {
	b := offBot(t)
	b.cfg.AutoFixCI, b.cfg.AutoFixCIMax = new(true), 1
	cwd, _ := b.cfg.ProjectPath("app")
	e := sessionstore.Entry{Project: "app", Cwd: cwd, MainCwd: cwd}
	e.UpsertPR(sessionstore.TrackedPR{
		URL: "https://github.com/acme/app/pull/7", Number: 7, State: "OPEN", HeadSHA: "abc", Owner: "acme", Repo: "app",
	})
	if err := b.sessions.Set(oldThread, e); err != nil {
		t.Fatal(err)
	}
	b.SetGHRunner(func(_ context.Context, _, _ string, args ...string) ([]byte, error) {
		if strings.HasPrefix(strings.Join(args, " "), "pr checks") {
			return []byte(`[{"name":"test","state":"FAILURE","bucket":"fail"}]`), nil
		}
		return nil, errors.New("not in this test")
	})
	info := ghpr.Info{
		URL: "https://github.com/acme/app/pull/7", Number: 7, State: "OPEN", HeadSHA: "abc", Owner: "acme", Repo: "app", Checks: "✗ 1",
	}
	for range 2 {
		b.maybeHandleCIFailure(b.Discord(), oldThread, info, nil, nil)
		WaitIdleForTest(b, 15*time.Second)
	}
	if h, err := b.history.Get(oldThread); err != nil || len(h.Turns) != 1 {
		t.Fatalf("fix runs: %+v err=%v", h.Turns, err)
	}
	if got, _ := b.sessions.Get(oldThread); got.PRs[0].CINotifiedSHA != "abc" {
		t.Errorf("the failure is not marked as noted: %+v", got.PRs[0])
	}
	// The card of a pull request stays as it is.
	if id, err := b.upsertPRStatusMessage(b.Discord(), oldThread, "42", "card"); err != nil || id != "42" {
		t.Errorf("card id=%q err=%v", id, err)
	}
}

func TestProjectMessageWithoutDiscord(t *testing.T) {
	b := offBot(t)
	if err := b.SendProjectMessage("app", "hi"); !errors.Is(err, config.ErrDiscordOff) || !errors.Is(err, config.ErrNoDiscordChannel) {
		t.Fatalf("err=%v", err)
	}
	b.notePRMerged("app", "acme", "app", 7, "Fees", "https://github.com/acme/app/pull/7")
	if b.CanMessageOnDiscord("223456789012345678") {
		t.Error("nobody can get a direct message")
	}
}
