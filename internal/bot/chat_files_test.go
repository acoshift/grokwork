package bot

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/acoshift/grokwork/internal/history"
	"github.com/acoshift/grokwork/internal/runjournal"
	"github.com/acoshift/grokwork/internal/sessionstore"
)

// A message that a restart cut off keeps its files: whoever sends it again can point at them.
func TestInterruptedChatKeepsFiles(t *testing.T) {
	b, store := testBotSessions(t)
	b.history, _ = history.New(b.cfg.DataDir)
	b.runs, _ = runjournal.New(b.cfg.DataDir)
	if err := store.Set("w_chat", sessionstore.Entry{Project: "app", OwnerID: "u", SessionKind: sessionstore.SessionKindProjectAgent}); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "shot.txt")
	if err := os.WriteFile(path, []byte("what it says"), 0o600); err != nil {
		t.Fatal(err)
	}
	b.dropInterruptedChat("w_chat", runjournal.Journal{Active: &runjournal.TaskRecord{
		ID: "a", Project: "app", AttachmentPaths: []string{path},
	}})
	th, err := b.history.Get("w_chat")
	if err != nil || len(th.Turns) != 1 || len(th.Turns[0].Attachments) != 1 {
		t.Fatalf("turns=%+v err=%v", th.Turns, err)
	}
	id := th.Turns[0].Attachments[0].ID
	f, meta, err := b.OpenChatFile("w_chat", id)
	if err != nil || meta.Name != "shot.txt" {
		t.Fatalf("meta=%+v err=%v", meta, err)
	}
	_ = f.Close()
	// The record for a new conversation on another CLI names it too.
	if rec := b.projectAgentRecord("w_chat"); !strings.Contains(rec, id+": shot.txt") {
		t.Errorf("record=%q", rec)
	}
	// An id is good only in a chat, and only in its own.
	if err := store.Set("w_work", sessionstore.Entry{Project: "app", OwnerID: "u"}); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct{ thread, id string }{{"w_work", id}, {"w_none", id}, {"w_chat", ""}, {"w_chat", "shot.txt"}} {
		if _, _, err := b.OpenChatFile(c.thread, c.id); !errors.Is(err, ErrChatFile) {
			t.Errorf("%+v: %v", c, err)
		}
	}
}
