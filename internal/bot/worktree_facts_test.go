package bot

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/bwmarrin/discordgo"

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

// The sweep of ended sessions runs right after the idle one, and must not take what that
// one has kept.
func TestPruneTerminalKeepsUnsavedWork(t *testing.T) {
	b, paths := idleWorktreesBot(t)
	for _, id := range []string{"clean", "commit", "file"} {
		e, _ := b.sessions.Get(id)
		e.Label = sessionstore.LabelDone // not with Patch, which would make it active now
		if err := b.sessions.Set(id, e); err != nil {
			t.Fatal(err)
		}
	}
	later := time.Now().Add(40 * 24 * time.Hour)
	if removed, _ := b.pruneTerminalSessions(later, 30*24*time.Hour); removed != 1 {
		t.Errorf("removed %d", removed)
	}
	for _, id := range []string{"clean", "commit", "file"} {
		_, row := b.sessions.Get(id)
		if want := id != "clean"; row != want || gitworktree.IsRepo(paths[id]) != want {
			t.Errorf("%s: row=%v worktree=%v", id, row, gitworktree.IsRepo(paths[id]))
		}
	}
}

// A squash merge with a deleted remote branch leaves the commits on no other branch.
// The pull request has them, so the worktree does not stay for ever.
func TestPruneIdleTakesSquashMergedWork(t *testing.T) {
	b, paths := idleWorktreesBot(t)
	head, err := gitworktree.HeadSHA(t.Context(), paths["commit"])
	if err != nil {
		t.Fatal(err)
	}
	e, _ := b.sessions.Get("commit")
	e.PRs = []sessionstore.TrackedPR{{Owner: "acme", Repo: "app", Number: 7, State: "MERGED", HeadSHA: head}}
	if err := b.sessions.Set("commit", e); err != nil {
		t.Fatal(err)
	}
	b.pruneIdleWorktrees(time.Now().Add(40*24*time.Hour), 30*24*time.Hour)
	if gitworktree.IsRepo(paths["commit"]) {
		t.Error("the worktree of a merged pull request is still there")
	}
	if !gitworktree.IsRepo(paths["file"]) {
		t.Error("unsaved work is gone")
	}
}

func TestDiscordConnectedDoesNotWaitForADial(t *testing.T) {
	s := &discordgo.Session{DataReady: true}
	b := &Bot{}
	b.setDiscord(s)
	if !b.DiscordConnected() {
		t.Fatal("connected, but not said so")
	}
	s.Lock() // as Session.Open does while it dials
	defer s.Unlock()
	if b.DiscordConnected() {
		t.Fatal("connected during a dial")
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
	// Work asks git again, but reading every file again can wait.
	sizeAt := b.worktreeMeter.facts["file"].sizeAt
	b.measureWorktrees(t.Context())
	if f := b.worktreeMeter.facts["file"]; f.unsaved == nil || !f.sizeAt.Equal(sizeAt) {
		t.Errorf("measured after more work: %+v", f)
	}
}
