package messages

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"
)

func conversation(people ...string) Conversation {
	c := Conversation{ID: NewID(), Project: "app", Subject: "s", People: people}
	_ = c.Add(Message{ID: NewID(), At: time.Now().UTC(), From: people[0], Text: "hi"})
	return c
}

func open(t *testing.T, dir string) *Store {
	t.Helper()
	s, err := New(dir)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestReadAndArchived(t *testing.T) {
	dir := t.TempDir()
	s := open(t, dir)
	c := conversation("a", "b")
	if err := s.Create(c, nil); err != nil {
		t.Fatal(err)
	}
	if c.Unread("a") || !c.Unread("b") {
		t.Fatal("the author has read it, and the other has not")
	}
	change := func(f func(*Conversation)) Conversation {
		t.Helper()
		got, err := s.Update(c.ID, func(c *Conversation) error { f(c); return nil })
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	if got := change(func(c *Conversation) { c.SetRead("b", true); c.SetArchived("b", true) }); got.Unread("b") || !got.Archived("b") || got.Archived("a") {
		t.Fatalf("%+v", got.State)
	}
	if got := change(func(c *Conversation) { _ = c.Add(Message{ID: NewID(), From: "a", Text: "more"}) }); !got.Unread("b") || got.Archived("b") {
		t.Fatalf("a new message must bring it back: %+v", got.State)
	}
	if got, err := open(t, dir).Get(c.ID); err != nil || len(got.Messages) != 2 || !got.Unread("b") {
		t.Fatalf("after a restart: %+v, %v", got, err)
	}
	if got := change(func(c *Conversation) { c.SetRead("b", true); c.SetRead("b", false) }); !got.Unread("b") {
		t.Fatal("not marked as unread")
	}
}

func TestACopyCannotChangeTheStore(t *testing.T) {
	s := open(t, t.TempDir())
	c := conversation("a", "b")
	c.Messages[0].Offer = &Offer{SessionID: "w", To: "b"}
	if err := s.Create(c, nil); err != nil {
		t.Fatal(err)
	}
	c.Messages[0].Offer.To = "x"
	got, _ := s.Get(c.ID)
	got.Messages[0].Offer.To, got.People[0], got.State["a"] = "x", "x", Mine{}
	boom := errors.New("boom")
	if _, err := s.Update(c.ID, func(c *Conversation) error { c.Messages[0].Offer.Answer = Accepted; return boom }); !errors.Is(err, boom) {
		t.Fatal(err)
	}
	got, _ = s.Get(c.ID)
	if o := got.Messages[0].Offer; o.To != "b" || o.Answer != "" || got.People[0] != "a" || got.Unread("a") {
		t.Fatalf("changed from outside: %+v %+v", got, got.Messages[0].Offer)
	}
}

// The next message would replace a file that is taken for an empty conversation.
func TestABrokenFileStays(t *testing.T) {
	dir := t.TempDir()
	c := conversation("a", "b")
	if err := open(t, dir).Create(c, nil); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "messages", c.ID+".json")
	if err := os.WriteFile(path, []byte(`{"id":`), 0o600); err != nil {
		t.Fatal(err)
	}
	s := open(t, dir)
	if _, err := s.Get(c.ID); !errors.Is(err, ErrUnreadable) {
		t.Fatalf("get: %v", err)
	}
	if _, err := s.Update(c.ID, func(*Conversation) error { return nil }); !errors.Is(err, ErrUnreadable) {
		t.Fatalf("update: %v", err)
	}
	if err := s.Create(c, nil); err == nil {
		t.Fatal("created over it")
	}
	if raw, _ := os.ReadFile(path); string(raw) != `{"id":` {
		t.Fatalf("the file changed: %q", raw)
	}
}

func TestFilesAreForTheOwnerOnly(t *testing.T) {
	dir := t.TempDir()
	c := conversation("a", "b")
	if err := open(t, dir).Create(c, nil); err != nil {
		t.Fatal(err)
	}
	for path, want := range map[string]os.FileMode{"messages": 0o700, "messages/" + c.ID + ".json": 0o600} {
		if st, err := os.Stat(filepath.Join(dir, path)); err != nil || st.Mode().Perm() != want {
			t.Errorf("%s: %v %v", path, st.Mode(), err)
		}
	}
}

func TestRewriteActor(t *testing.T) {
	dir := t.TempDir()
	s := open(t, dir)
	c := conversation("a", "old", "new")
	c.Messages[0].Offer = &Offer{SessionID: "w", To: "old", Owner: "a"}
	c.SetRead("old", true)
	other := conversation("a", "b")
	for _, x := range []Conversation{c, other} {
		if err := s.Create(x, nil); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.SetWantsDiscord("old", false); err != nil {
		t.Fatal(err)
	}
	for range 2 { // it can run again
		if err := s.RewriteActor(func(id string) bool { return id == "old" }, "new"); err != nil {
			t.Fatal(err)
		}
	}
	s = open(t, dir)
	got, _ := s.Get(c.ID)
	if !slices.Equal(got.People, []string{"a", "new"}) || got.Messages[0].Offer.To != "new" || got.Unread("new") || len(got.State) != 2 {
		t.Fatalf("%+v", got)
	}
	if s.WantsDiscord("new") || !s.WantsDiscord("old") || !s.WantsDiscord("a") {
		t.Fatal("the switch did not move")
	}
	if got, _ := s.Get(other.ID); !slices.Equal(got.People, other.People) {
		t.Fatalf("changed somebody else's: %+v", got)
	}
}
