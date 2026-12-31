package readynotice

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func put(t *testing.T, s *Store, id, project string, marks Marks) {
	t.Helper()
	if err := s.Update(func(p People) bool {
		id := ActorKey(id)
		if p[id] == nil {
			p[id] = map[string]Marks{}
		}
		p[id][ProjectKey(project)] = marks
		return true
	}); err != nil {
		t.Fatal(err)
	}
}

func TestStoreReloadAndCopies(t *testing.T) {
	dir := t.TempDir()
	s, err := New(dir)
	if err != nil {
		t.Fatal(err)
	}
	put(t, s, "discord:42", "App", nil)
	if s, err = New(dir); err != nil {
		t.Fatal(err)
	}
	if !s.On("42", "app") || s.On("42", "web") || s.On("google:42", "app") {
		t.Fatal("wrong switches after a reload")
	}
	s.All()["42"]["app"]["x"] = Mark{SHA: "s"} // also: no nil map after a reload
	if len(s.All()["42"]["app"]) != 0 {
		t.Fatal("All shares its maps")
	}
}

func TestStoreBrokenFileIsKept(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, FileName), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := New(dir); err == nil {
		t.Fatal("a broken file loaded as empty")
	}
	var s *Store
	if s.On("42", "app") || len(s.All()) != 0 || s.Update(func(People) bool { return true }) == nil {
		t.Fatal("a nil store must hold nothing and refuse writes")
	}
}

func TestStoreRewriteActor(t *testing.T) {
	s, err := New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	put(t, s, "github:1", "only", Marks{"a": {SHA: "1", State: Sent, At: now}})
	put(t, s, "github:1", "both", Marks{"a": {SHA: "2", State: Sent, At: now}, "b": {SHA: "1", State: Sent, At: now}})
	put(t, s, "42", "both", Marks{"a": {SHA: "1", State: Sent, At: now.Add(-time.Hour)}})
	for range 2 { // linking again is the repair path
		if err := s.RewriteActor("github:1", "42"); err != nil {
			t.Fatal(err)
		}
	}
	got := s.All()
	if len(got) != 1 || got["42"]["only"]["a"].SHA != "1" || got["42"]["both"]["a"].SHA != "2" || got["42"]["both"]["b"].SHA != "1" {
		t.Fatalf("got %+v", got)
	}
}
