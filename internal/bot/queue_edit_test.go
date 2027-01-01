package bot

import (
	"errors"
	"testing"

	"github.com/acoshift/grokwork/internal/runjournal"
)

// The new text is what runs, also after a restart. The note that grokwork put behind the
// old one stays, and its author never sees it.
func TestEditQueuedTask(t *testing.T) {
	b, _ := testBotSessions(t)
	drainBotOnCleanup(t, b)
	b.runs, _ = runjournal.New(b.cfg.DataDir)
	claimed, _, err := b.claimOrEnqueue("w_1", &runJob{cancel: func() {}}, taskItem{threadID: "w_1", taskID: "run", parsed: Parsed{Kind: KindTask, Prompt: "first"}})
	if err != nil || !claimed {
		t.Fatalf("claimed=%v err=%v", claimed, err)
	}
	add := func(id string, kind Kind, prompt, via string) {
		t.Helper()
		if _, _, err := b.claimOrEnqueue("w_1", &runJob{}, taskItem{
			threadID: "w_1", taskID: id, authorID: "u", actor: Actor{ID: "u", Via: via}, attachmentPaths: []string{"/f"}, parsed: Parsed{Kind: kind, Prompt: prompt},
		}); err != nil {
			t.Fatal(err)
		}
	}
	add("a", KindTask, "add tests\n\n"+continueExistingPRNote, "")
	add("ship", KindShip, "Check again", "")
	add("auto", KindTask, "scheduled", ViaMergeQueue)

	if q := b.QueueItems("w_1"); q[0].Prompt != "add tests" || !q[0].Editable || q[1].Editable || q[2].Editable {
		t.Fatalf("queue=%+v", q)
	}
	if err := b.EditQueuedTask("w_1", "a", "u", " add more tests\nplease "); err != nil {
		t.Fatal(err)
	}
	want := "add more tests\nplease\n\n" + continueExistingPRNote
	j, ok, err := b.runs.Load("w_1")
	if err != nil || !ok || len(j.Queue) != 3 || j.Queue[0].Prompt != want || len(j.Queue[0].AttachmentPaths) != 1 {
		t.Fatalf("journal=%+v ok=%v err=%v", j, ok, err)
	}
	for _, c := range []struct {
		task, actor, text string
		want              error
	}{
		{"a", "u", "  ", ErrEmptyPrompt},
		{"a", "someone", "x", ErrQueuedTaskNotYours},
		{"a", "", "x", ErrQueuedTaskNotYours},
		{"run", "u", "x", ErrQueuedTaskGone},
		{"", "u", "x", ErrQueuedTaskGone},
	} {
		if err := b.EditQueuedTask("w_1", c.task, c.actor, c.text); !errors.Is(err, c.want) {
			t.Errorf("%+v: %v", c, err)
		}
	}
	for _, id := range []string{"ship", "auto"} {
		if err := b.EditQueuedTask("w_1", id, "u", "x"); err == nil {
			t.Errorf("%s was changed", id)
		}
	}
	if err := b.EditQueuedTask("w_unknown", "a", "u", "x"); !errors.Is(err, ErrQueuedTaskGone) {
		t.Errorf("unknown session: %v", err)
	}

	// Its run begins: the text it has is the new one, and a later change is refused.
	next, ok := b.finishRun("w_1")
	if !ok || next.taskID != "a" || next.parsed.Prompt != want || next.intentPreview != "add more tests\nplease" {
		t.Fatalf("next=%+v", next.parsed)
	}
	if err := b.EditQueuedTask("w_1", "a", "u", "too late"); !errors.Is(err, ErrQueuedTaskGone) {
		t.Errorf("after the start: %v", err)
	}
	for range 3 {
		b.finishRun("w_1")
	}
}
