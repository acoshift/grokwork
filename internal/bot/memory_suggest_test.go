package bot

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/acoshift/grokwork/internal/grokrun"
	"github.com/acoshift/grokwork/internal/history"
	"github.com/acoshift/grokwork/internal/inbox"
	"github.com/acoshift/grokwork/internal/quota"
	"github.com/acoshift/grokwork/internal/sessionstore"
)

func notesBot(t *testing.T, answer func(prompt string) (string, error)) (*Bot, func() []string) {
	t.Helper()
	b, _ := testAddressBot(t)
	var mu sync.Mutex
	var prompts []string
	b.notesAnswer = func(_ context.Context, _ grokrun.CLI, prompt string, _ time.Duration, _ func(quota.Update)) (string, grokrun.Result, error) {
		mu.Lock()
		prompts = append(prompts, prompt)
		mu.Unlock()
		text, err := answer(prompt)
		return text, grokrun.Result{}, err
	}
	return b, func() []string {
		mu.Lock()
		defer mu.Unlock()
		return slices.Clone(prompts)
	}
}

func addSession(t *testing.T, b *Bot, id, prompt string, edit func(*sessionstore.Entry)) {
	t.Helper()
	e := sessionstore.Entry{Project: "app", Goal: id}
	if edit != nil {
		edit(&e)
	}
	if err := b.sessions.Set(id, e); err != nil {
		t.Fatal(err)
	}
	if err := b.history.Append(id, history.Turn{Prompt: prompt, Response: "reply to " + prompt, Status: "done", Project: e.Project}); err != nil {
		t.Fatal(err)
	}
}

func suggest(t *testing.T, b *Bot) {
	t.Helper()
	if err := b.SuggestNotes("app", Actor{ID: "u1"}, ""); err != nil {
		t.Fatal(err)
	}
	for range 500 {
		if !b.SuggestingNotes("app") {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("still running")
}

func TestSuggestNotesFromPastSessions(t *testing.T) {
	merging := func(p string) bool { return strings.Contains(p, "=== Suggested\n") }
	b, prompts := notesBot(t, func(p string) (string, error) {
		if merging(p) {
			return `Here: {"notes":[{"name":"Use pnpm!","description":"Use pnpm,\n not npm","body":"People said so.","sessions":["w_1","w_other"]}]}`, nil
		}
		return `{"notes":[{"name":"use-pnpm","description":"Use pnpm","body":"b","sessions":["w_1"]}]}`, nil
	})
	dir, _ := b.cfg.ProjectPath("app")
	if err := os.WriteFile(filepath.Join(dir, "AGENTS.md"), []byte("RULE-OF-THE-REPO"), 0o600); err != nil {
		t.Fatal(err)
	}
	outside := filepath.Join(t.TempDir(), "private")
	if err := os.WriteFile(outside, []byte("OUTSIDE-FILE"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(dir, "CLAUDE.md")); err != nil {
		t.Fatal(err)
	}
	addSession(t, b, "w_1", "use pnpm here", nil)
	addSession(t, b, "w_key", "the key is ghp_"+strings.Repeat("a1B2", 9), nil)
	addSession(t, b, "w_other", "ELSEWHERE", func(e *sessionstore.Entry) { e.Project = "other" })
	addSession(t, b, "w_chat", "PRIVATE-CHAT", func(e *sessionstore.Entry) { e.SessionKind = sessionstore.SessionKindProjectAgent })
	addSession(t, b, "w_case", "CUSTOMER", func(e *sessionstore.Entry) { e.Mode = ModeCase })
	addSession(t, b, "w_error", "STRANGER", func(e *sessionstore.Entry) { e.FilesOnly = true })
	if n := b.UnreadForNotes("app", nil); n != 2 {
		t.Fatalf("unread=%d", n)
	}
	suggest(t, b)
	all := prompts()
	if len(all) != 2 || !merging(all[1]) || !strings.Contains(all[1], "RULE-OF-THE-REPO") || !strings.Contains(all[0], "Person: use pnpm here") {
		t.Fatalf("prompts=%q", all)
	}
	for _, p := range all {
		for _, no := range []string{"ELSEWHERE", "PRIVATE-CHAT", "CUSTOMER", "STRANGER", "ghp_", "OUTSIDE-FILE"} {
			if strings.Contains(p, no) {
				t.Errorf("a prompt has %s", no)
			}
		}
	}
	got, err := b.memory.Suggested("app")
	if err != nil || len(got.Waiting) != 1 {
		t.Fatalf("got=%+v err=%v", got, err)
	}
	if x := got.Waiting[0]; x.Name != "use-pnpm" || x.Description != "Use pnpm, not npm" || !slices.Equal(x.Sessions, []string{"w_1"}) {
		t.Fatalf("suggestion=%+v", x)
	}
	if notes, _ := b.memory.List("app"); len(notes) != 0 {
		t.Fatal("agents see it before anybody kept it")
	}
	items, _ := b.inbox.List("u1")
	if len(items) != 1 || items[0].Kind != inbox.KindNotes || items[0].URL != "/projects/app/memory" {
		t.Fatalf("inbox=%+v", items)
	}

	// The next time reads only what is new, and is told what nobody wanted.
	if err := b.SuggestNotes("app", Actor{ID: "u1"}, ""); !errors.Is(err, ErrNothingToRead) {
		t.Fatalf("err=%v", err)
	}
	if err := b.memory.Reject("app", got.Waiting[0].ID); err != nil {
		t.Fatal(err)
	}
	addSession(t, b, "w_1", "SECOND TURN", func(e *sessionstore.Entry) {})
	suggest(t, b)
	all = prompts()[2:]
	if len(all) != 2 || strings.Contains(all[0], "use pnpm here") || !strings.Contains(all[0], "SECOND TURN") || !strings.Contains(all[1], "=== Rejected\n- Use pnpm, not npm") {
		t.Fatalf("prompts=%q", all)
	}
}

func TestSuggestNotesReadsAFailedPartAgain(t *testing.T) {
	b, _ := notesBot(t, func(p string) (string, error) {
		if strings.Contains(p, "BAD") {
			return "I would rather not.", nil
		}
		return `{"notes":[]}`, nil
	})
	big := strings.Repeat("x", notesPromptMax)
	for i := range 90 { // more than one part
		addSession(t, b, "w_a"+string(rune('a'+i/26))+string(rune('a'+i%26)), big, nil)
		if i == 0 {
			addSession(t, b, "w_bad", "BAD", nil)
		}
	}
	suggest(t, b)
	got, _ := b.memory.Suggested("app")
	if got.Error != "" || got.Read["w_bad"] != 0 || len(got.Read) == 0 && b.UnreadForNotes("app", got.Read) != 91 {
		t.Fatalf("error=%q read=%d", got.Error, len(got.Read))
	}

	one, _ := notesBot(t, func(string) (string, error) { return "", errors.New("exit 1: open /Users/me/x: no") })
	addSession(t, one, "w_1", "hello", nil)
	suggest(t, one)
	got, _ = one.memory.Suggested("app")
	if got.Error == "" || strings.Contains(got.Error, "/Users/") || one.UnreadForNotes("app", got.Read) != 1 {
		t.Fatalf("got=%+v", got)
	}
}

func TestNotesToReadIsBounded(t *testing.T) {
	b, _ := notesBot(t, nil)
	big := strings.Repeat("ก", notesPromptMax) // three bytes each
	for i := range 400 {
		addSession(t, b, "w_"+time.Duration(i).String(), big, nil)
	}
	batches, err := b.notesToRead("app", nil)
	if err != nil || len(batches) != notesBatches {
		t.Fatalf("batches=%d err=%v", len(batches), err)
	}
	for _, batch := range batches {
		if n := len(notesPrompt(batch)); n > notesBatchBytes+20<<10 {
			t.Errorf("a prompt of %d bytes", n)
		}
	}
}
