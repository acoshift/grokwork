package projmemory

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

var agent = By{ActorID: "u1", SessionID: "s1"}

func newStore(t *testing.T) *Store {
	t.Helper()
	s, err := New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func mustWrite(t *testing.T, s *Store, name, body string, rev int64) Note {
	t.Helper()
	n, err := s.Write("app", name, "about "+name, body, rev, agent)
	if err != nil {
		t.Fatal(err)
	}
	return n
}

func TestWriteEditDeleteRestore(t *testing.T) {
	s := newStore(t)
	first := mustWrite(t, s, "tests", "run with -p 1", 0)
	if first.CreatedBy != agent || first.UpdatedBy != agent || first.Revision == 0 {
		t.Fatalf("note=%+v", first)
	}
	person := By{ActorID: "u2"}
	second, err := s.Write("app", "tests", "how to\nrun  tests", "run with -p 2", first.Revision, person)
	if err != nil {
		t.Fatal(err)
	}
	if second.Description != "how to run tests" || second.CreatedBy != agent || second.UpdatedBy != person || second.Revision <= first.Revision {
		t.Fatalf("note=%+v", second)
	}
	for _, rev := range []int64{0, first.Revision} {
		_, err := s.Write("app", "tests", "d", "b", rev, agent)
		if c, ok := errors.AsType[*ConflictError](err); !ok || c.Revision != second.Revision {
			t.Fatalf("write at %d: %v", rev, err)
		}
		if _, err := s.Delete("app", "tests", rev, agent); err == nil {
			t.Fatalf("delete at old revision %d worked", rev)
		}
	}
	gone, err := s.Delete("app", "tests", second.Revision, person)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Get("app", "tests"); !errors.Is(err, ErrNoNote) {
		t.Fatalf("get after delete: %v", err)
	}
	if _, err := s.Write("app", "tests", "d", "b", second.Revision, agent); !errors.Is(err, ErrNoNote) {
		t.Fatalf("edit of a deleted note: %v", err)
	}
	// A reused name never repeats a revision.
	again := mustWrite(t, s, "tests", "new", 0)
	if again.Revision <= gone.Revision {
		t.Fatalf("revision went back: %d after %d", again.Revision, gone.Revision)
	}
	if _, err := s.Restore("app", "tests", gone.Revision, person); err == nil {
		t.Fatal("restored over a live note")
	}
	if _, err := s.Delete("app", "tests", again.Revision, person); err != nil {
		t.Fatal(err)
	}
	if n, err := s.GetTrashed("app", "tests", gone.Revision); err != nil || n.Body != "run with -p 2" {
		t.Fatalf("trashed=%+v %v", n, err)
	}
	back, err := s.Restore("app", "tests", gone.Revision, person)
	if err != nil || back.Body != "run with -p 2" || !back.DeletedAt.IsZero() || back.DeletedBy != (By{}) {
		t.Fatalf("restored=%+v %v", back, err)
	}
	if trash, err := s.ListTrash("app"); err != nil || len(trash) != 1 || trash[0].Revision == gone.Revision {
		t.Fatalf("trash=%+v %v", trash, err)
	}
}

func TestTwoWritersOneWins(t *testing.T) {
	s := newStore(t)
	n := mustWrite(t, s, "a", "0", 0)
	var wg sync.WaitGroup
	errs := make([]error, 8)
	for i := range errs {
		wg.Go(func() { _, errs[i] = s.Write("app", "a", "d", fmt.Sprint(i), n.Revision, agent) })
	}
	wg.Wait()
	won := 0
	for _, err := range errs {
		if err == nil {
			won++
		} else if _, ok := errors.AsType[*ConflictError](err); !ok {
			t.Fatal(err)
		}
	}
	if won != 1 {
		t.Fatalf("%d writers won", won)
	}
}

func TestRefusedInput(t *testing.T) {
	s := newStore(t)
	for _, name := range []string{"", "Upper", "a b", "../x", "a/b", "-a", "a-", "é", strings.Repeat("a", MaxNameLen+1)} {
		if _, err := s.Write("app", name, "d", "b", 0, agent); err == nil {
			t.Errorf("name %q accepted", name)
		}
	}
	secrets := []string{
		"-----BEGIN RSA PRIVATE KEY-----", "ghp_" + strings.Repeat("a", 36), "github_pat_" + strings.Repeat("a", 30),
		"sk-ant-" + strings.Repeat("a", 30), "AKIA" + strings.Repeat("A", 16), "xoxb-1234567890-abc",
		"gl_abcdef123456_" + strings.Repeat("a", 32),
	}
	for _, body := range append(secrets, "", "  ", strings.Repeat("x", MaxBodyBytes+1), "\xff") {
		if _, err := s.Write("app", "n", "d", body, 0, agent); err == nil {
			t.Errorf("body %.30q accepted", body)
		}
	}
	for _, d := range []string{"", "\n", strings.Repeat("ก", MaxDescriptionRunes+1), secrets[1]} {
		if _, err := s.Write("app", "n", d, "b", 0, agent); err == nil {
			t.Errorf("description %.30q accepted", d)
		}
	}
	if _, err := s.Write(" ", "n", "d", "b", 0, agent); err == nil {
		t.Error("empty project accepted")
	}
	if notes, err := s.List("app"); err != nil || len(notes) != 0 {
		t.Fatalf("a refused write left %v %v", notes, err)
	}
	for _, ok := range []string{"set the risk-based-routing-for-all-payments flag", "gl_context is a WebGL handle"} {
		if hasSecret(ok) {
			t.Errorf("%q taken for a secret", ok)
		}
	}
}

func TestDescriptionStaysOnOneLine(t *testing.T) {
	n, err := newStore(t).Write("app", "n", "a\r\nb\u2028c\u202ed\x00", "b", 0, agent)
	if err != nil || n.Description != "a b cd" {
		t.Fatalf("%q %v", n.Description, err)
	}
}

func TestLimits(t *testing.T) {
	s := newStore(t)
	now := time.Now()
	s.now = func() time.Time { return now }
	for i := range MaxNotes {
		mustWrite(t, s, fmt.Sprintf("n%d", i), "b", 0)
	}
	if _, err := s.Write("app", "extra", "d", "b", 0, agent); err == nil {
		t.Fatal("over the limit")
	}
	notes, err := s.List("app")
	if err != nil || notes[0].Name != "n99" || notes[0].Body != "" {
		t.Fatalf("first=%+v %v", notes[0], err)
	}
	for _, n := range notes[:MaxTrash+5] {
		if _, err := s.Delete("app", n.Name, n.Revision, agent); err != nil {
			t.Fatal(err)
		}
	}
	trash, err := s.ListTrash("app")
	if err != nil || len(trash) != MaxTrash || trash[0].Name != "n45" {
		t.Fatalf("trash=%d %v", len(trash), err)
	}
	now = now.Add(TrashTTL + time.Hour)
	if trash, _ := s.ListTrash("app"); len(trash) != 0 {
		t.Fatalf("%d notes outlived the trash", len(trash))
	}
}

func TestProjectsStayApart(t *testing.T) {
	s := newStore(t)
	mustWrite(t, s, "a", "b", 0)
	for _, p := range []string{"other", "../app", "x/app", "..", "."} {
		if _, err := s.Write(p, "a", "d", "from "+p, 0, agent); err != nil {
			t.Fatalf("%q: %v", p, err)
		}
		if n, err := s.Get(p, "a"); err != nil || n.Body != "from "+p {
			t.Fatalf("%q: %+v %v", p, n, err)
		}
	}
	if n, _ := s.Get("app", "a"); n.Body != "b" {
		t.Fatalf("app has %q", n.Body)
	}
	if entries, _ := os.ReadDir(s.root); len(entries) != 6 {
		t.Fatalf("%d files under the root, want 6", len(entries))
	}
}

func TestDamagedFileIsNeverOverwritten(t *testing.T) {
	s := newStore(t)
	p := filepath.Join(s.root, "app.json")
	if err := os.WriteFile(p, []byte(`{"project":"app","notes":[`), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := s.List("app"); err == nil {
		t.Fatal("a damaged file read as empty")
	}
	if _, err := s.Write("app", "a", "d", "b", 0, agent); err == nil {
		t.Fatal("wrote over a damaged file")
	}
	if raw, _ := os.ReadFile(p); len(raw) != 26 {
		t.Fatalf("file changed: %q", raw)
	}
}

func TestArchive(t *testing.T) {
	s := newStore(t)
	if err := s.Archive("app"); err != nil {
		t.Fatal(err)
	}
	mustWrite(t, s, "a", "b", 0)
	rev := s.Rev()
	if err := s.Archive("app"); err != nil {
		t.Fatal(err)
	}
	if notes, err := s.List("app"); err != nil || len(notes) != 0 {
		t.Fatalf("notes=%v %v", notes, err)
	}
	if kept, _ := filepath.Glob(filepath.Join(s.root, "removed", "app-*.json")); len(kept) != 1 || s.Rev() == rev {
		t.Fatalf("kept=%v", kept)
	}
}
