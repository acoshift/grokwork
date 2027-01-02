package bot

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/acoshift/grokwork/internal/config"
	"github.com/acoshift/grokwork/internal/gitworktree"
	"github.com/acoshift/grokwork/internal/sessionstore"
)

// idleWorktreesBot has four worktrees that nobody touched for 40 days: one without
// work, one with a commit, one with a file that is not committed, and one of no session.
func idleWorktreesBot(t *testing.T) (*Bot, map[string]string) {
	t.Helper()
	repo, data := initIdleTestRepo(t), t.TempDir()
	past := time.Now().Add(-40 * 24 * time.Hour)
	paths, entries := map[string]string{}, map[string]sessionstore.Entry{}
	for _, id := range []string{"clean", "commit", "file", "orphan"} {
		tr, err := gitworktree.Ensure(t.Context(), repo, filepath.Join(data, "worktrees"), "app", id)
		if err != nil {
			t.Fatal(err)
		}
		paths[id] = tr.Path
		if id != "orphan" {
			entries[id] = sessionstore.Entry{Project: "app", Cwd: tr.Path, MainCwd: repo, WorktreeBranch: tr.Branch, UpdatedAt: past.UTC().Format(time.RFC3339)}
		}
	}
	commitFile(t, paths["commit"], "work.txt", "work")
	commitFile(t, paths["orphan"], "work.txt", "more")
	if err := os.WriteFile(filepath.Join(paths["file"], "new.txt"), make([]byte, 5000), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(paths["orphan"], past, past); err != nil {
		t.Fatal(err)
	}
	writeSessions(t, data, entries)
	sessions, err := sessionstore.New(data)
	if err != nil {
		t.Fatal(err)
	}
	return New(&config.Config{Projects: config.PathProjects(map[string]string{"app": repo}), DataDir: data}, sessions, nil), paths
}

func TestPruneIdleKeepsUnsavedWork(t *testing.T) {
	b, paths := idleWorktreesBot(t)
	removed, kept := b.pruneIdleWorktrees(time.Now(), 30*24*time.Hour)
	if removed != 1 || kept != 3 {
		t.Errorf("removed %d and kept %d", removed, kept)
	}
	for id, path := range paths {
		if there := gitworktree.IsRepo(path); there != (id != "clean") {
			t.Errorf("%s: there=%v", id, there)
		}
	}
	// A person's own removal takes it.
	if err := b.PruneWorktree("commit"); err != nil || gitworktree.IsRepo(paths["commit"]) {
		t.Errorf("err=%v", err)
	}
}

func TestWorktreeFactsComeInTheBackground(t *testing.T) {
	b, _ := idleWorktreesBot(t)
	for _, w := range b.ListWorktrees() {
		if w.SizeBytes != nil || w.Unsaved != nil {
			t.Fatalf("known before it was measured: %+v", w)
		}
	}
	st := b.stateFor("clean")
	st.mu.Lock()
	st.job = &runJob{start: time.Now(), project: "app"}
	st.mu.Unlock()
	b.measureWorktrees(t.Context())
	rev := b.WorktreeFactsRev()
	if rev == 0 {
		t.Fatal("open pages do not learn of it")
	}
	for _, w := range b.ListWorktrees() {
		if w.SizeBytes == nil || *w.SizeBytes == 0 || w.ThreadID == "file" && *w.SizeBytes < 5000 {
			t.Errorf("%s: size %v", w.ThreadID, w.SizeBytes)
		}
		if w.ThreadID == "clean" {
			if w.Unsaved != nil {
				t.Error("nobody knows what a running session leaves")
			}
		} else if w.Unsaved == nil || !*w.Unsaved {
			t.Errorf("%s: unsaved %v", w.ThreadID, w.Unsaved)
		}
	}
	b.measureWorktrees(t.Context())
	if b.WorktreeFactsRev() != rev {
		t.Error("measured again although nothing changed")
	}
	if _, _, err := b.sessions.Patch("file", func(e *sessionstore.Entry) { e.StampTurn("") }); err != nil {
		t.Fatal(err)
	}
	for _, w := range b.ListWorktrees() {
		if w.ThreadID == "file" && (w.Unsaved != nil || w.SizeBytes == nil) {
			t.Errorf("after more work: %+v", w)
		}
	}
}
