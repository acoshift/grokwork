package bot

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/acoshift/grokwork/internal/grokrun"
	"github.com/acoshift/grokwork/internal/history"
	"github.com/acoshift/grokwork/internal/runjournal"
	"github.com/acoshift/grokwork/internal/sessionstore"
)

func reportBot(t *testing.T) (b *Bot, dir, chat string) {
	t.Helper()
	b, dir = projectAgentBot(t)
	b.cfg.WebAuth.MemberDiscordIDs = []string{alice.ID}
	pc := b.cfg.Projects["app"]
	pc.AllowedUserIDs = []string{alice.ID}
	b.cfg.Projects["app"] = pc
	chat, _, err := b.ensureProjectAgentUnit("app", alice)
	if err != nil {
		t.Fatal(err)
	}
	return b, dir, chat
}

func chatReports(b *Bot, chat string) (out []history.Turn) {
	th, _ := b.history.Get(chat)
	for _, turn := range th.Turns {
		if turn.RunKind == RunKindReport {
			out = append(out, turn)
		}
	}
	return out
}

// settle waits for every run, and the reports they start, to end.
func settle(b *Bot) {
	WaitIdleForTest(b, 10*time.Second)
	b.drainWG.Wait()
}

func TestProjectAgentReportsWhenItsTaskEnds(t *testing.T) {
	b, dir, chat := reportBot(t)
	set := func(id string, report ...string) {
		t.Helper()
		if err := b.sessions.Set(id, sessionstore.Entry{Project: "app", Goal: "Fix login", AgentUnits: []string{chat}, AgentReportUnits: report}); err != nil {
			t.Fatal(err)
		}
	}
	set("work-1", chat)
	b.sessionIdle("work-1", outcomeOK)
	settle(b)
	got := chatReports(b, chat)
	if len(got) != 1 || got[0].Status != "done" || got[0].UserID != alice.ID || got[0].Prompt != `Session work-1 finished: "Fix login"` {
		t.Fatalf("reports=%+v", got)
	}
	p := readChatFile(t, dir, "prompt.1")
	if !strings.Contains(p, "This turn is not a message from Alice") || strings.Contains(p, "The message:") {
		t.Errorf("prompt:\n%s", p)
	}

	// The agent asked for one run. The next one is somebody else's.
	b.sessionIdle("work-1", outcomeOK)
	settle(b)
	if n := len(chatReports(b, chat)); n != 1 {
		t.Fatalf("a run the chat did not start woke the agent: %d reports", n)
	}
	if n := len(chatNotices(t, b, chat)); n != 2 {
		t.Errorf("notices=%d, want 2", n)
	}

	set("work-2", chat)
	b.sessionIdle("work-2", outcomeCancelled)
	settle(b)
	if n := len(chatReports(b, chat)); n != 1 {
		t.Errorf("a stopped session woke the agent: %d reports", n)
	}
	set("work-3", chat)
	pc := b.cfg.Projects["app"]
	pc.AllowedUserIDs = nil
	b.cfg.Projects["app"] = pc
	b.sessionIdle("work-3", outcomeOK)
	settle(b)
	if n := len(chatReports(b, chat)); n != 1 {
		t.Errorf("an owner without access still got a report: %d reports", n)
	}
}

// The whole path: a real run, linked by a start tool, survives the entry rebuild
// at run end and wakes the chat once.
func TestProjectAgentReportsOnRealRun(t *testing.T) {
	for name, script := range map[string]string{"finished": "sleep 0.3\n" + claudeOK, "failed": "exit 3\n"} {
		t.Run(name, func(t *testing.T) {
			b, _, chat := reportBot(t)
			id := agentTask(t, b, chat, script)
			for deadline := time.Now().Add(10 * time.Second); len(chatReports(b, chat)) == 0 && time.Now().Before(deadline); {
				time.Sleep(10 * time.Millisecond)
			}
			settle(b)
			got := chatReports(b, chat)
			if len(got) != 1 || !strings.HasPrefix(got[0].Prompt, "Session "+id+" "+name) {
				t.Fatalf("reports=%+v", got)
			}
			if e, _ := b.sessions.Get(id); len(e.AgentReportUnits) != 0 {
				t.Errorf("still waiting to report: %v", e.AgentReportUnits)
			}
		})
	}
}

func TestProjectAgentReportsShareOneTurn(t *testing.T) {
	b, dir, chat := reportBot(t)
	hold := filepath.Join(dir, "hold")
	if err := os.WriteFile(hold, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	sendChat(t, b, "hi")
	for _, id := range []string{"work-1", "work-2", "work-3"} {
		if err := b.sessions.Set(id, sessionstore.Entry{Project: "app", Goal: id, AgentUnits: []string{chat}, AgentReportUnits: []string{chat}}); err != nil {
			t.Fatal(err)
		}
		b.sessionIdle(id, outcomeOK)
	}
	if n := b.queueLen(chat); n != 1 {
		t.Errorf("queue=%d, want 1", n)
	}
	if j, ok, err := b.runs.Load(chat); err != nil || !ok || len(j.Queue) != 1 || !strings.Contains(j.Queue[0].Prompt, "work-3") {
		t.Errorf("journal=%+v ok=%v err=%v", j.Queue, ok, err)
	}
	if err := os.Remove(hold); err != nil {
		t.Fatal(err)
	}
	settle(b)
	got := chatReports(b, chat)
	if len(got) != 1 || strings.Count(got[0].Prompt, "finished") != 3 {
		t.Fatalf("reports=%+v", got)
	}
}

func TestProjectAgentReportIsReadOnly(t *testing.T) {
	b, _, chat := reportBot(t)
	for kind, want := range map[Kind]bool{KindTask: false, KindAgentReport: true} {
		pol := b.resolveRunPolicy(chat, "app", taskItem{parsed: Parsed{Kind: kind}}, "", alice, grokrun.AgentClaude)
		caps, ok := mcpCapsForRun(grokrun.AgentClaude, pol, false)
		if !ok || !caps.ProjectAgent || caps.ProjectAgentReadOnly != want {
			t.Errorf("kind %d: caps=%+v", kind, caps)
		}
	}
}

func TestProjectAgentInterruptedReport(t *testing.T) {
	b, _, chat := reportBot(t)
	rec := taskRecordFromItem(taskItem{parsed: Parsed{Kind: KindAgentReport, Prompt: "Session x finished"}, proj: projectRef{Name: "app"}, actor: alice, snapRunKind: RunKindReport}, runjournal.StatusRunning)
	if err := b.runs.Save(&runjournal.Journal{ThreadID: chat, Active: &rec}); err != nil {
		t.Fatal(err)
	}
	if err := b.RecoverActiveRuns(t.Context()); err != nil {
		t.Fatal(err)
	}
	got := chatReports(b, chat)
	if !slices.ContainsFunc(got, func(turn history.Turn) bool { return turn.Error == reportInterruptedMsg }) {
		t.Fatalf("reports=%+v", got)
	}
}
