package cursorkey

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestStoreSaveReplaceClear(t *testing.T) {
	dir := t.TempDir()
	s, err := New(dir)
	if err != nil {
		t.Fatal(err)
	}
	if replaced, err := s.Set("42", " key-1\n"); err != nil || replaced {
		t.Fatalf("save: %v %v", replaced, err)
	}
	if replaced, err := s.Set("discord:42", "key-2"); err != nil || !replaced {
		t.Fatalf("replace: %v %v", replaced, err)
	}
	if _, err := s.Set("google:7", "key-g"); err != nil {
		t.Fatal(err)
	}
	fi, err := os.Stat(filepath.Join(dir, FileName))
	if err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatalf("mode=%v err=%v", fi.Mode(), err)
	}
	if s, err = New(dir); err != nil {
		t.Fatal(err)
	}
	if s.Key("42") != "key-2" || s.Key("google:7") != "key-g" || s.Key("7") != "" {
		t.Fatal("keys did not survive a reload, or crossed accounts")
	}
	if had, err := s.Clear("42"); err != nil || !had {
		t.Fatalf("clear: %v %v", had, err)
	}
	if s, err = New(dir); err != nil {
		t.Fatal(err)
	}
	if _, ok := s.SavedAt("42"); ok || s.Key("google:7") == "" {
		t.Fatal("clear did not persist, or cleared somebody else's key")
	}
}

func TestStoreRefusesBadKeys(t *testing.T) {
	s, err := New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Set("42", "good"); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{"  ", "BAD key", "BAD\r\nX-Header: 1", "BAD\x00", "BADé", strings.Repeat("B", maxKeyLen+1)} {
		_, err := s.Set("42", bad)
		if !errors.Is(err, ErrEmpty) && !errors.Is(err, ErrInvalid) {
			t.Fatalf("%q: err=%v", bad, err)
		}
	}
	if s.Key("42") != "good" {
		t.Fatal("a refused save changed the key")
	}
}

func TestStoreBrokenFileIsKept(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, FileName)
	if err := os.WriteFile(path, []byte(`{"keys": SECRET`), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := New(dir); err == nil || strings.Contains(err.Error(), "SECRET") {
		t.Fatalf("err=%v", err)
	}
	var s *Store
	if _, err := s.Set("42", "k"); err == nil {
		t.Fatal("a nil store accepted a key")
	}
	if raw, _ := os.ReadFile(path); !strings.Contains(string(raw), "SECRET") {
		t.Fatal("the broken file was overwritten")
	}
}

func TestStoreRewriteActor(t *testing.T) {
	s, err := New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	_, _ = s.Set("github:1", "alias-key")
	if err := s.RewriteActor("github:1", "42"); err != nil || s.Key("42") != "alias-key" || s.Key("github:1") != "" {
		t.Fatalf("not moved: %v", err)
	}
	_, _ = s.Set("google:2", "other-key")
	if err := s.RewriteActor("google:2", "42"); err != nil || s.Key("42") != "alias-key" || s.Key("google:2") != "" {
		t.Fatalf("the account's own key must win: %v", err)
	}
}
