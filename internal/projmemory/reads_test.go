package projmemory

import (
	"os"
	"path/filepath"
	"testing"
)

func TestReadsAreCountedBesideTheNote(t *testing.T) {
	s := newStore(t)
	n := mustWrite(t, s, "tests", "run them", 0)
	if r, since := s.Reads("app", []Note{n}); len(r) != 0 || !since.IsZero() {
		t.Fatalf("before the first: %v %v", r, since)
	}
	rev := s.Rev()
	s.NoteRead("app", n)
	s.NoteRead("app", n)
	got, since := s.Reads("app", []Note{n})
	if got["tests"].Count != 2 || got["tests"].LastAt.IsZero() || since.IsZero() {
		t.Fatalf("reads = %+v since %v", got, since)
	}
	if s.Rev() != rev {
		t.Error("a read counts as a change")
	}
	n = mustWrite(t, s, "tests", "run them all", n.Revision)
	if got, _ := s.Reads("app", []Note{n}); got["tests"].Count != 2 {
		t.Errorf("an edit lost the count: %+v", got)
	}
	// Another note with the same name starts at zero.
	other := n
	other.CreatedAt = n.CreatedAt.AddDate(0, 0, 1)
	if got, _ := s.Reads("app", []Note{other}); got["tests"].Count != 0 {
		t.Errorf("counts of an older note: %+v", got)
	}

	path := filepath.Join(s.root, "reads", "app.json")
	if err := os.WriteFile(path, []byte("{broken"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Get("app", "tests"); err != nil {
		t.Errorf("a damaged count costs a note: %v", err)
	}
	s.NoteRead("app", n)
	if got, _ := s.Reads("app", []Note{n}); got["tests"].Count != 1 {
		t.Errorf("after a damaged file: %+v", got)
	}
	if err := s.Archive("app"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Errorf("counts of a removed project stay: %v", err)
	}
}
