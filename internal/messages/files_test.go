package messages

import (
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func staged(t *testing.T, name, text string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestFilesAreKeptByID(t *testing.T) {
	dir := t.TempDir()
	s := open(t, dir)
	c := conversation("a", "b")
	files, _, err := s.SaveFiles(c.ID, []string{staged(t, "log\x1b[2J\u202egnp.exe", "one"), staged(t, strings.Repeat("ก", 70)+".pdf", "two")})
	if err != nil || len(files) != 2 {
		t.Fatal(files, err)
	}
	for _, f := range files {
		if !fileIDRe.MatchString(f.ID) || f.Size != 3 || len(f.Name) > 120 || strings.ContainsAny(f.Name, "\x1b\u202e/\\") {
			t.Errorf("%+v", f)
		}
		st, err := os.Stat(filepath.Join(dir, "messages", c.ID, f.ID))
		if err != nil || st.Mode().Perm() != 0o600 {
			t.Errorf("%v %v", st, err)
		}
	}
	if st, err := os.Stat(filepath.Join(dir, "messages", c.ID)); err != nil || st.Mode().Perm() != 0o700 {
		t.Errorf("%v %v", st, err)
	}
	c.Messages[0].Files = files
	if err := s.Create(c, nil); err != nil {
		t.Fatal(err)
	}
	// Neither the caller nor a reader shares memory with the store.
	files[0].Name = "changed"
	got, _ := s.Get(c.ID)
	got.Messages[0].Files[0].Name = "changed"
	s = open(t, dir)
	got, _ = s.Get(c.ID)
	if got.Messages[0].Files[0].Name == "changed" {
		t.Error("changed from outside")
	}
	f, err := s.OpenFile(c.ID, got.Messages[0].Files[0].ID)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if raw, _ := io.ReadAll(f); string(raw) != "one" {
		t.Errorf("%q", raw)
	}
	for _, id := range []string{"", ".", "../" + c.ID + ".json", "../settings.json", c.ID} {
		if f, err := s.OpenFile(c.ID, id); err == nil {
			f.Close()
			t.Errorf("opened %q", id)
		}
	}
	if _, _, err := s.SaveFiles("../x", []string{staged(t, "a", "x")}); err == nil {
		t.Error("stored outside the folder")
	}
}

func TestLeftoverFilesAreRemoved(t *testing.T) {
	dir := t.TempDir()
	s := open(t, dir)
	save := func(c Conversation) (File, string) {
		t.Helper()
		files, _, err := s.SaveFiles(c.ID, []string{staged(t, "a.txt", "x")})
		if err != nil {
			t.Fatal(err)
		}
		path := filepath.Join(dir, "messages", c.ID, files[0].ID)
		if err := os.Chtimes(path, time.Time{}, time.Now().Add(-2*leftoverAge)); err != nil {
			t.Fatal(err)
		}
		return files[0], path
	}
	there := func(path string) bool { _, err := os.Stat(path); return err == nil }

	kept, broken := conversation("a", "b"), conversation("a", "b")
	file, used := save(kept)
	kept.Messages[0].Files = []File{file}
	_, unused := save(kept)
	_, unreadable := save(broken)
	_, never := save(conversation("a", "b")) // cut off before its message was stored
	fresh, _, err := s.SaveFiles(kept.ID, []string{staged(t, "b.txt", "x")})
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []Conversation{kept, broken} {
		if err := s.Create(c, nil); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(dir, "messages", broken.ID+".json"), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	open(t, dir)
	if !there(used) || !there(unreadable) || !there(filepath.Join(filepath.Dir(used), fresh[0].ID)) {
		t.Error("removed a file that may be needed")
	}
	if there(unused) || there(filepath.Dir(never)) {
		t.Error("a leftover stays")
	}
}

func TestDiscardFiles(t *testing.T) {
	dir := t.TempDir()
	s := open(t, dir)
	id := NewID()
	_, discard, err := s.SaveFiles(id, []string{staged(t, "a", "x"), staged(t, "b", "x")})
	if err != nil {
		t.Fatal(err)
	}
	discard()
	if _, _, err := s.SaveFiles(id, []string{staged(t, "a", "x"), filepath.Join(dir, "gone")}); err == nil || strings.Contains(err.Error(), dir) {
		t.Errorf("%v", err)
	}
	if left, _ := os.ReadDir(filepath.Join(dir, "messages", id)); len(left) != 0 {
		t.Errorf("left %v", left)
	}
}

// A conversation from before files and reminders.
func TestOldFileLoads(t *testing.T) {
	dir := t.TempDir()
	const id = "m_0123456789abcdef0123456789abcdef"
	const old = `{"id":"` + id + `","project":"app","subject":"s","people":["a","b"],"messages":[{"id":"m_1","at":"2027-01-01T00:00:00Z","from":"a","text":"hi"}],"state":{"a":{"read":1}}}` + "\n"
	path := filepath.Join(dir, "messages", id+".json")
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(old), 0o600); err != nil {
		t.Fatal(err)
	}
	s := open(t, dir)
	c, err := s.Get(id)
	if err != nil || c.Unread("a") || !c.Unread("b") || c.State["a"].Remind != (Reminder{}) {
		t.Fatalf("%+v %v", c, err)
	}
	if _, err := s.Update(id, func(*Conversation) error { return nil }); err != nil {
		t.Fatal(err)
	}
	if raw, _ := os.ReadFile(path); string(raw) != old {
		t.Errorf("what was not used is written: %s", raw)
	}
}

func TestWhatEndsAReminder(t *testing.T) {
	r := Reminder{At: time.Now(), Offer: "m_x"}
	sent := Reminder{At: time.Now(), Sent: true}
	for name, c := range map[string]struct {
		r    Reminder
		m    Message
		want bool
	}{
		"somebody else writes":   {r, Message{From: "b"}, false},
		"any of several":         {r, Message{From: "c", Text: "x"}, false},
		"an agent of them":       {r, Message{From: "b", Via: BySessionAgent}, false},
		"own message":            {r, Message{From: "a"}, true},
		"own message after it":   {sent, Message{From: "a"}, false},
		"declined":               {r, Message{From: "b", Event: Declined}, false},
		"taken back by yourself": {r, Message{From: "a", Event: Withdrawn}, false},
	} {
		x := conversation("a", "b", "c")
		x.SetReminder("a", c.r)
		if err := x.Add(c.m); err != nil {
			t.Fatal(err)
		}
		if got := x.State["a"].Remind != (Reminder{}); got != c.want {
			t.Errorf("%s: still there = %v", name, got)
		}
	}
}

func TestRewriteActorMovesTheReminder(t *testing.T) {
	dir := t.TempDir()
	s := open(t, dir)
	r := Reminder{At: time.Now().UTC(), Offer: "m_x"}
	moved, merged := conversation("old", "b"), conversation("old", "b", "new")
	merged.SetRead("new", true)
	for _, c := range []*Conversation{&moved, &merged} {
		c.SetReminder("old", r)
		if err := s.Create(*c, nil); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.RewriteActor(func(id string) bool { return id == "old" }, "new"); err != nil {
		t.Fatal(err)
	}
	s = open(t, dir)
	for _, id := range []string{moved.ID, merged.ID} {
		c, _ := s.Get(id)
		got := c.State["new"].Remind
		if !got.At.Equal(r.At) || got.Offer != r.Offer || slices.Contains(c.People, "old") || c.State["old"] != (Mine{}) {
			t.Errorf("%+v", c.State)
		}
	}
}
