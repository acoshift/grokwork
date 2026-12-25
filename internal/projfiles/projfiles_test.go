package projfiles

import (
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func put(t *testing.T, root, rel, body string) {
	t.Helper()
	p := filepath.Join(root, rel)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func read(t *testing.T, root, rel string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(root, rel))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func setup(t *testing.T) (*Store, string) {
	t.Helper()
	data := t.TempDir()
	root := filepath.Join(data, "repos", "shop")
	if err := os.MkdirAll(root, 0o755); err != nil {
		t.Fatal(err)
	}
	return New(data), root
}

func TestSnapshotRecordsProjectFilesOnly(t *testing.T) {
	s, root := setup(t)
	if c, err := s.Snapshot(t.Context(), root, Note{Kind: KindOutside}); err != nil || c.ID != "" {
		t.Fatalf("empty folder: %+v %v", c, err)
	}
	put(t, root, "design-spec/home page.md", "one\n")
	put(t, root, ".gitignore", "*.md\n")
	put(t, root, "api/main.go", "package main")
	put(t, root, "docs/tool/x.txt", "x")
	put(t, root, "node_modules/a/index.js", "x")
	for _, repo := range []string{"api", "docs/tool"} {
		if out, err := exec.Command("git", "init", "-q", filepath.Join(root, repo)).CombinedOutput(); err != nil {
			t.Fatalf("%v %s", err, out)
		}
	}
	big := filepath.Join(root, "big.bin")
	put(t, root, "big.bin", "")
	if err := os.Truncate(big, MaxFileBytes+1); err != nil {
		t.Fatal(err)
	}
	c, err := s.Snapshot(t.Context(), root, Note{Kind: KindRun, Session: "w_1", Others: []string{"w_2"}})
	if err != nil {
		t.Fatal(err)
	}
	if len(c.Files) != 2 || c.Files[0].Path != ".gitignore" || c.Files[1] != (File{"design-spec/home page.md", "added"}) {
		t.Fatalf("files=%+v", c.Files)
	}
	if _, err := os.Stat(filepath.Join(root, ".git")); err == nil {
		t.Fatal("the project folder became a repository")
	}
	items, more, err := List(root)
	if err != nil || more || len(items) != 3 || items[1].Path != "big.bin" || !items[1].NoHistory {
		t.Fatalf("items=%+v more=%v err=%v", items, more, err)
	}

	put(t, root, "design-spec/home page.md", "two\n")
	if _, err := s.Snapshot(t.Context(), root, Note{Kind: KindRun, Session: "w_2"}); err != nil {
		t.Fatal(err)
	}
	for session, want := range map[string]int{"w_1": 1, "w_2": 2, "w_": 0, "": 2} {
		if got, err := s.History(t.Context(), root, 10, session, ""); err != nil || len(got) != want {
			t.Errorf("history of %q = %d, %v; want %d", session, len(got), err, want)
		}
	}
}

// A person replaces and deletes files, and gets each version back.
func TestWriteRemoveRestore(t *testing.T) {
	s, root := setup(t)
	ctx := t.Context()
	const spec = "design-spec/a.md"
	put(t, root, spec, "from an agent")
	if err := s.Write(ctx, root, spec, []byte("from a person"), Person{Actor: "admin"}); err != nil {
		t.Fatal(err)
	}
	h, err := s.History(ctx, root, 10, "", spec)
	if err != nil || len(h) != 2 || h[0].Kind != KindPerson || h[0].Actor != "admin" || h[1].Kind != KindOutside {
		t.Fatalf("history=%+v err=%v", h, err)
	}
	if text, _, err := s.Diff(ctx, root, h[0].ID, spec); err != nil || text == "" {
		t.Fatalf("diff=%q err=%v", text, err)
	}
	if err := s.Remove(ctx, root, spec, Person{Actor: "admin"}); err != nil {
		t.Fatal(err)
	}
	h, _ = s.History(ctx, root, 1, "", "")
	if h[0].Files[0].Status != "deleted" {
		t.Fatalf("history=%+v", h)
	}
	if err := s.Restore(ctx, root, h[0].ID, spec, false, Person{Actor: "admin"}); !errors.Is(err, ErrNoFile) {
		t.Fatalf("restored a deleted version: %v", err)
	}
	if err := s.Restore(ctx, root, h[0].ID, spec, true, Person{Actor: "admin"}); err != nil || read(t, root, spec) != "from a person" {
		t.Fatalf("err=%v body=%q", err, read(t, root, spec))
	}
}

func TestPathsStayInProjectFiles(t *testing.T) {
	s, root := setup(t)
	outside := t.TempDir()
	put(t, outside, "secret", "x")
	put(t, root, "api/.git/HEAD", "x")
	put(t, root, "api/README", "x")
	if err := os.Symlink(outside, filepath.Join(root, "link")); err != nil {
		t.Fatal(err)
	}
	for _, rel := range []string{"", ".", "..", "../x", "/etc/passwd", "a/../b", "a//b", ".git/config", "x/.GIT/config", "api", "api/README", "link/secret", "a\\b"} {
		if err := s.Write(t.Context(), root, rel, []byte("y"), Person{}); err == nil {
			t.Errorf("wrote %q", rel)
		}
		if f, err := Open(root, rel); err == nil {
			f.Close()
			t.Errorf("opened %q", rel)
		}
	}
	if read(t, outside, "secret") != "x" || read(t, root, "api/README") != "x" {
		t.Fatal("a file outside changed")
	}
	put(t, root, "ok.md", "ok")
	f, err := Open(root, "ok.md")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if b, _ := io.ReadAll(f); string(b) != "ok" {
		t.Fatalf("%q", b)
	}
}

// A session that starts while another runs records that one's changes, so the
// other finds its own through Since and not in its last snapshot.
func TestSinceCoversOverlappingRuns(t *testing.T) {
	s, root := setup(t)
	ctx := t.Context()
	put(t, root, "old.md", "old")
	if _, err := s.Snapshot(ctx, root, Note{Kind: KindOutside}); err != nil {
		t.Fatal(err)
	}
	base := s.Head(ctx, root)
	put(t, root, "a.md", "first")
	if _, err := s.Snapshot(ctx, root, Note{Kind: KindOutside, Others: []string{"A"}}); err != nil {
		t.Fatal(err)
	}
	if c, err := s.Snapshot(ctx, root, Note{Kind: KindRun, Session: "A"}); err != nil || c.ID != "" {
		t.Fatalf("%+v %v", c, err)
	}
	got, err := s.Since(ctx, root, base)
	if err != nil || len(got) != 1 || len(got[0].Files) != 1 || got[0].Files[0].Path != "a.md" {
		t.Fatalf("%+v %v", got, err)
	}
	if all, err := s.Since(ctx, root, ""); err != nil || len(all) != 2 {
		t.Fatalf("%+v %v", all, err)
	}
	if _, err := s.Since(ctx, root, "--output=x"); err == nil {
		t.Fatal("took an option for an id")
	}
}

// A change on the page also records what running sessions did so far, and says
// that it may be theirs.
func TestPageChangeNamesRunningSessions(t *testing.T) {
	s, root := New(t.TempDir()), t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "agent.md"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := s.Write(t.Context(), root, "mine.md", []byte("y"), Person{Actor: "admin", Running: []string{"s1"}}); err != nil {
		t.Fatal(err)
	}
	h, err := s.History(t.Context(), root, 10, "", "")
	if err != nil || len(h) != 2 {
		t.Fatalf("%v %+v", err, h)
	}
	if h[0].Kind != KindPerson || len(h[0].Files) != 1 || len(h[0].Others) != 0 {
		t.Errorf("page change: %+v", h[0])
	}
	if h[1].Kind != KindOutside || len(h[1].Others) != 1 || h[1].Others[0] != "s1" {
		t.Errorf("session change: %+v", h[1])
	}
}

// A person who closes the page in the middle still gets a whole change.
func TestPageChangeOutlivesItsRequest(t *testing.T) {
	s, root := New(t.TempDir()), t.TempDir()
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := s.Write(ctx, root, "a.md", []byte("x"), Person{Actor: "admin"}); err != nil {
		t.Fatal(err)
	}
	if h, err := s.History(t.Context(), root, 10, "", ""); err != nil || len(h) != 1 || h[0].Actor != "admin" {
		t.Fatalf("%v %+v", err, h)
	}
}
