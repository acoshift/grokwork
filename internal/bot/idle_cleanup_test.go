package bot

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/acoshift/grokwork/internal/config"
	"github.com/acoshift/grokwork/internal/gitworktree"
	"github.com/acoshift/grokwork/internal/history"
	"github.com/acoshift/grokwork/internal/sessionstore"
)

func TestPruneIdleWorktrees(t *testing.T) {
	repo := initIdleTestRepo(t)
	data := t.TempDir()
	ctx := context.Background()

	oldThread := "1001"
	tr, err := gitworktree.Ensure(ctx, repo, filepath.Join(data, "worktrees"), "app", oldThread)
	if err != nil {
		t.Fatal(err)
	}

	newThread := "1002"
	trNew, err := gitworktree.Ensure(ctx, repo, filepath.Join(data, "worktrees"), "app", newThread)
	if err != nil {
		t.Fatal(err)
	}

	busyThread := "1003"
	trBusy, err := gitworktree.Ensure(ctx, repo, filepath.Join(data, "worktrees"), "app", busyThread)
	if err != nil {
		t.Fatal(err)
	}

	orphanThread := "1004"
	trOrphan, err := gitworktree.Ensure(ctx, repo, filepath.Join(data, "worktrees"), "app", orphanThread)
	if err != nil {
		t.Fatal(err)
	}
	past := time.Now().Add(-40 * 24 * time.Hour)
	if err := os.Chtimes(trOrphan.Path, past, past); err != nil {
		t.Fatal(err)
	}

	// Persist sessions with explicit UpdatedAt (writeSessions bypasses Set).
	oldAt := time.Now().Add(-40 * 24 * time.Hour).UTC().Format(time.RFC3339)
	newAt := time.Now().UTC().Format(time.RFC3339)
	writeSessions(t, data, map[string]sessionstore.Entry{
		oldThread: {
			SessionID:      "s-old",
			Project:        "app",
			Cwd:            tr.Path,
			MainCwd:        repo,
			WorktreeBranch: tr.Branch,
			UpdatedAt:      oldAt,
		},
		newThread: {
			SessionID:      "s-new",
			Project:        "app",
			Cwd:            trNew.Path,
			MainCwd:        repo,
			WorktreeBranch: trNew.Branch,
			UpdatedAt:      newAt,
		},
		busyThread: {
			SessionID:      "s-busy",
			Project:        "app",
			Cwd:            trBusy.Path,
			MainCwd:        repo,
			WorktreeBranch: trBusy.Branch,
			UpdatedAt:      oldAt,
		},
	})

	sessions, err := sessionstore.New(data)
	if err != nil {
		t.Fatal(err)
	}

	cfg := &config.Config{
		Model:    "grok-4.5",
		Projects: config.PathProjects(map[string]string{"app": repo}),
		DataDir:  data,
	}
	b := New(cfg, sessions, nil)

	st := b.stateFor(busyThread)
	st.mu.Lock()
	st.job = &runJob{start: time.Now(), project: "app"}
	st.mu.Unlock()

	removed, _ := b.pruneIdleWorktrees(time.Now(), 30*24*time.Hour)
	if removed < 2 {
		t.Fatalf("removed=%d want >=2 (old session + orphan)", removed)
	}

	if _, err := os.Stat(tr.Path); !os.IsNotExist(err) {
		t.Fatalf("old worktree still exists: %v", err)
	}
	oldEnt, ok := sessions.Get(oldThread)
	if !ok {
		t.Fatal("old session should be kept as abandoned tombstone")
	}
	if oldEnt.EffectiveLabel() != sessionstore.LabelAbandoned {
		t.Fatalf("old label=%q want abandoned", oldEnt.EffectiveLabel())
	}
	if oldEnt.SessionID != "" || oldEnt.Cwd != "" || oldEnt.WorktreeBranch != "" {
		t.Fatalf("old tombstone not cleared: %+v", oldEnt)
	}
	if _, err := os.Stat(trNew.Path); err != nil {
		t.Fatalf("fresh worktree should remain: %v", err)
	}
	if _, ok := sessions.Get(newThread); !ok {
		t.Fatal("fresh session should remain")
	}
	if _, err := os.Stat(trBusy.Path); err != nil {
		t.Fatalf("busy worktree should remain: %v", err)
	}
	if _, ok := sessions.Get(busyThread); !ok {
		t.Fatal("busy session should remain")
	}
	if _, err := os.Stat(trOrphan.Path); !os.IsNotExist(err) {
		t.Fatalf("orphan worktree should be removed: %v", err)
	}
}

func TestPruneIdleSkipsWhenTTLZero(t *testing.T) {
	s, err := sessionstore.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	b := New(&config.Config{DataDir: t.TempDir()}, s, nil)
	if n, _ := b.pruneIdleWorktrees(time.Now(), 0); n != 0 {
		t.Fatalf("n=%d", n)
	}
}

func TestListAndPruneWorktree(t *testing.T) {
	repo := initIdleTestRepo(t)
	data := t.TempDir()
	ctx := context.Background()

	threadID := "2001"
	tr, err := gitworktree.Ensure(ctx, repo, filepath.Join(data, "worktrees"), "app", threadID)
	if err != nil {
		t.Fatal(err)
	}
	writeSessions(t, data, map[string]sessionstore.Entry{
		threadID: {
			SessionID:      "s1",
			Project:        "app",
			Cwd:            tr.Path,
			MainCwd:        repo,
			WorktreeBranch: tr.Branch,
			UpdatedAt:      time.Now().UTC().Format(time.RFC3339),
		},
	})
	sessions, err := sessionstore.New(data)
	if err != nil {
		t.Fatal(err)
	}
	cfg := &config.Config{
		Model:    "grok-4.5",
		Projects: config.PathProjects(map[string]string{"app": repo}),
		DataDir:  data,
	}
	b := New(cfg, sessions, nil)

	list := b.ListWorktrees()
	if len(list) != 1 {
		t.Fatalf("list=%+v", list)
	}
	if list[0].ThreadID != threadID || !list[0].OnDisk || !list[0].HasSession {
		t.Fatalf("info=%+v", list[0])
	}

	if err := b.PruneWorktree(threadID); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(tr.Path); !os.IsNotExist(err) {
		t.Fatalf("path still exists: %v", err)
	}
	ent, ok := sessions.Get(threadID)
	if !ok {
		t.Fatal("session should be kept as abandoned tombstone")
	}
	if ent.EffectiveLabel() != sessionstore.LabelAbandoned {
		t.Fatalf("label=%q want abandoned", ent.EffectiveLabel())
	}
	if ent.SessionID != "" || ent.Cwd != "" || ent.WorktreeBranch != "" {
		t.Fatalf("tombstone not cleared: %+v", ent)
	}
	// No worktree fields / on-disk tree → not listed as a live worktree row.
	if n := len(b.ListWorktrees()); n != 0 {
		t.Fatalf("list after prune len=%d", n)
	}

	// Busy refuse
	tr2, err := gitworktree.Ensure(ctx, repo, filepath.Join(data, "worktrees"), "app", "2002")
	if err != nil {
		t.Fatal(err)
	}
	if err := sessions.Set("2002", sessionstore.Entry{
		SessionID: "s2", Project: "app", Cwd: tr2.Path, MainCwd: repo, WorktreeBranch: tr2.Branch,
	}); err != nil {
		t.Fatal(err)
	}
	st := b.stateFor("2002")
	st.mu.Lock()
	st.job = &runJob{start: time.Now(), project: "app"}
	st.mu.Unlock()
	if err := b.PruneWorktree("2002"); err == nil {
		t.Fatal("expected busy error")
	}
}

func TestListWorktreesHealsStaleDataDirCwd(t *testing.T) {
	// Sessions saved under an old absolute dataDir (e.g. …/grok-discord/data/…)
	// while worktrees still exist under the new dataDir (…/grokwork/data/…).
	repo := initIdleTestRepo(t)
	data := t.TempDir()
	ctx := context.Background()
	threadID := "rename-1"
	tr, err := gitworktree.Ensure(ctx, repo, filepath.Join(data, "worktrees"), "app", threadID)
	if err != nil {
		t.Fatal(err)
	}
	staleCwd := filepath.Join(t.TempDir(), "grok-discord", "data", "worktrees", "app", threadID)
	writeSessions(t, data, map[string]sessionstore.Entry{
		threadID: {
			SessionID:      "s",
			Project:        "app",
			Cwd:            staleCwd,
			MainCwd:        repo,
			WorktreeBranch: tr.Branch,
			UpdatedAt:      time.Now().UTC().Format(time.RFC3339),
		},
	})
	sessions, err := sessionstore.New(data)
	if err != nil {
		t.Fatal(err)
	}
	cfg := &config.Config{
		Model:    "grok-4.5",
		Projects: config.PathProjects(map[string]string{"app": repo}),
		DataDir:  data,
	}
	b := New(cfg, sessions, nil)

	list := b.ListWorktrees()
	if len(list) != 1 {
		t.Fatalf("list=%+v", list)
	}
	if !list[0].OnDisk {
		t.Fatalf("expected OnDisk after dataDir rename heal: %+v", list[0])
	}
	if list[0].Path != tr.Path {
		t.Fatalf("path=%q want %q", list[0].Path, tr.Path)
	}
	// Session cwd should be rewritten to the live path.
	e, ok := sessions.Get(threadID)
	if !ok || e.Cwd != tr.Path {
		t.Fatalf("session not healed: ok=%v cwd=%q want %q", ok, e.Cwd, tr.Path)
	}
}

func TestPruneIdleNowUsesConfig(t *testing.T) {
	repo := initIdleTestRepo(t)
	data := t.TempDir()
	ctx := context.Background()
	threadID := "3001"
	tr, err := gitworktree.Ensure(ctx, repo, filepath.Join(data, "worktrees"), "app", threadID)
	if err != nil {
		t.Fatal(err)
	}
	oldAt := time.Now().Add(-40 * 24 * time.Hour).UTC().Format(time.RFC3339)
	writeSessions(t, data, map[string]sessionstore.Entry{
		threadID: {
			SessionID: "s", Project: "app", Cwd: tr.Path, MainCwd: repo,
			WorktreeBranch: tr.Branch, UpdatedAt: oldAt,
		},
	})
	sessions, err := sessionstore.New(data)
	if err != nil {
		t.Fatal(err)
	}
	cfg := &config.Config{
		Model:               "grok-4.5",
		Projects:            config.PathProjects(map[string]string{"app": repo}),
		DataDir:             data,
		WorktreeIdleTTLDays: new(30),
	}
	b := New(cfg, sessions, nil)
	n, _, err := b.PruneIdleNow()
	if err != nil {
		t.Fatal(err)
	}
	if n != 1 {
		t.Fatalf("n=%d", n)
	}

	cfg.WorktreeIdleTTLDays = new(0)
	if _, _, err := b.PruneIdleNow(); err == nil {
		t.Fatal("expected disabled error")
	}
}

func TestSessionHasWorktree(t *testing.T) {
	if sessionHasWorktree(sessionstore.Entry{}) {
		t.Fatal("empty")
	}
	if !sessionHasWorktree(sessionstore.Entry{WorktreeBranch: "grok/discord/1"}) {
		t.Fatal("branch")
	}
	if !sessionHasWorktree(sessionstore.Entry{Cwd: "/wt", MainCwd: "/main"}) {
		t.Fatal("cwd pair")
	}
	if sessionHasWorktree(sessionstore.Entry{Cwd: "/main", MainCwd: "/main"}) {
		t.Fatal("same cwd is not worktree")
	}
}

func writeSessions(t *testing.T, dataDir string, entries map[string]sessionstore.Entry) {
	t.Helper()
	raw, err := json.MarshalIndent(entries, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dataDir, "sessions.json"), raw, 0o600); err != nil {
		t.Fatal(err)
	}
}

func initIdleTestRepo(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	run := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
		cmd.Env = append(os.Environ(),
			"GIT_AUTHOR_NAME=test",
			"GIT_AUTHOR_EMAIL=test@example.com",
			"GIT_COMMITTER_NAME=test",
			"GIT_COMMITTER_EMAIL=test@example.com",
		)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	run("init")
	if err := os.WriteFile(filepath.Join(dir, "README"), []byte("hi\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	run("add", "README")
	run("commit", "-m", "init")
	return dir
}

func TestPruneTerminalSessions(t *testing.T) {
	data := t.TempDir()
	oldAt := time.Now().Add(-40 * 24 * time.Hour).UTC().Format(time.RFC3339)
	newAt := time.Now().UTC().Format(time.RFC3339)
	writeSessions(t, data, map[string]sessionstore.Entry{
		"old-done": {
			Project:   "app",
			Label:     sessionstore.LabelDone,
			UpdatedAt: oldAt,
		},
		"old-abandoned": {
			Project:     "app",
			Label:       sessionstore.LabelAbandoned,
			LabelManual: true,
			UpdatedAt:   oldAt,
		},
		"fresh-done": {
			Project:   "app",
			Label:     sessionstore.LabelDone,
			UpdatedAt: newAt,
		},
		"active": {
			Project:   "app",
			Label:     sessionstore.LabelInProgress,
			UpdatedAt: oldAt,
		},
	})
	sessions, err := sessionstore.New(data)
	if err != nil {
		t.Fatal(err)
	}
	cfg := &config.Config{
		Model:    "grok-4.5",
		Projects: config.PathProjects(map[string]string{"app": t.TempDir()}),
		DataDir:  data,
	}
	// enable 30d terminal TTL via pointer
	cfg.TerminalSessionTTLDays = new(30)
	b := New(cfg, sessions, nil)

	n, files := b.pruneTerminalSessions(time.Now(), 30*24*time.Hour)
	if n != 2 {
		t.Fatalf("removed=%d want 2 (old done + old abandoned)", n)
	}
	if files != 0 {
		t.Fatalf("files=%d want 0 (no history store)", files)
	}
	if _, ok := sessions.Get("old-done"); ok {
		t.Fatal("old-done should be deleted")
	}
	if _, ok := sessions.Get("old-abandoned"); ok {
		t.Fatal("old-abandoned should be deleted")
	}
	if _, ok := sessions.Get("fresh-done"); !ok {
		t.Fatal("fresh-done should remain")
	}
	if _, ok := sessions.Get("active"); !ok {
		t.Fatal("active should remain")
	}

	// disabled TTL
	if n, files := b.pruneTerminalSessions(time.Now(), 0); n != 0 || files != 0 {
		t.Fatalf("disabled n=%d files=%d", n, files)
	}
}

func TestSweepTerminalSessionsDropsStaleFiles(t *testing.T) {
	data := t.TempDir()
	oldAt := time.Now().Add(-40 * 24 * time.Hour).UTC().Format(time.RFC3339)
	newAt := time.Now().UTC().Format(time.RFC3339)
	writeSessions(t, data, map[string]sessionstore.Entry{
		"old-done": {
			Project:   "app",
			Label:     sessionstore.LabelDone,
			UpdatedAt: oldAt,
		},
		"old-empty": {
			Project:   "app",
			Label:     sessionstore.LabelAbandoned,
			UpdatedAt: oldAt,
		},
		"fresh-done": {
			Project:   "app",
			Label:     sessionstore.LabelDone,
			UpdatedAt: newAt,
		},
		"active": {
			Project:   "app",
			Label:     sessionstore.LabelInProgress,
			UpdatedAt: oldAt,
		},
		"case-open": {
			Project:   "app",
			Mode:      "case",
			Phase:     "fixing",
			Label:     sessionstore.LabelDone,
			UpdatedAt: oldAt,
		},
	})
	sessions, err := sessionstore.New(data)
	if err != nil {
		t.Fatal(err)
	}
	hist, err := history.New(data)
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"old-done", "fresh-done", "active", "case-open", "hist-old", "hist-new", "hist-busy"} {
		at := oldAt
		if id == "fresh-done" || id == "hist-new" {
			at = newAt
		}
		seedHistoryFiles(t, hist, id, at)
	}
	orphan := filepath.Join(data, "history", "orphan-dir", "1")
	if err := os.MkdirAll(orphan, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(orphan, "x.bin"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	past := time.Now().Add(-40 * 24 * time.Hour)
	if err := os.Chtimes(filepath.Join(data, "history", "orphan-dir"), past, past); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(data, "history", "orphan-new"), 0o700); err != nil {
		t.Fatal(err)
	}

	cfg := &config.Config{
		Model:    "grok-4.5",
		Projects: config.PathProjects(map[string]string{"app": t.TempDir()}),
		DataDir:  data,
	}
	cfg.TerminalSessionTTLDays = new(30)
	b := New(cfg, sessions, hist)
	st := b.stateFor("hist-busy")
	st.mu.Lock()
	st.job = &runJob{start: time.Now(), project: "app"}
	st.mu.Unlock()

	nSess, nFiles := b.sweepTerminalSessions()
	if nSess != 2 {
		t.Fatalf("sessions=%d want 2 (old-done, old-empty)", nSess)
	}
	if nFiles != 3 {
		t.Fatalf("files=%d want 3 (old-done, hist-old, orphan-dir)", nFiles)
	}

	assertHistoryFilesGone(t, hist, "old-done")
	assertHistoryFilesKept(t, hist, "fresh-done")
	assertHistoryFilesKept(t, hist, "active")
	assertHistoryFilesKept(t, hist, "case-open")
	assertHistoryFilesGone(t, hist, "hist-old")
	assertHistoryFilesKept(t, hist, "hist-new")
	assertHistoryFilesKept(t, hist, "hist-busy")
	if _, err := os.Stat(filepath.Join(data, "history", "orphan-dir")); !os.IsNotExist(err) {
		t.Fatalf("orphan-dir still present: %v", err)
	}
	if _, err := os.Stat(filepath.Join(data, "history", "orphan-new")); err != nil {
		t.Fatalf("recent orphan dir should remain: %v", err)
	}
	if _, ok := sessions.Get("fresh-done"); !ok {
		t.Fatal("fresh-done session should remain")
	}
	if _, ok := sessions.Get("case-open"); !ok {
		t.Fatal("open case should remain")
	}
	if _, ok := sessions.Get("old-done"); ok {
		t.Fatal("old-done session should be deleted")
	}
	if _, ok := sessions.Get("old-empty"); ok {
		t.Fatal("old-empty session should be deleted")
	}

	// Second pass is a no-op: kept files stay, gone files stay gone.
	nSess, nFiles = b.sweepTerminalSessions()
	if nSess != 0 || nFiles != 0 {
		t.Fatalf("second sweep sessions=%d files=%d", nSess, nFiles)
	}
	assertHistoryFilesKept(t, hist, "fresh-done")
}

func seedHistoryFiles(t *testing.T, h *history.Store, threadID, at string) {
	t.Helper()
	note := filepath.Join(t.TempDir(), "note.txt")
	if err := os.WriteFile(note, []byte("hi"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := h.AppendFiles(threadID, history.Turn{
		At:       at,
		Prompt:   "see " + threadID,
		Response: "ok",
		Status:   "done",
		Project:  "app",
		Usage:    &history.Usage{InputTokens: 3, OutputTokens: 1},
		Artifacts: []history.Attachment{{
			Name: "out.txt", Size: 2,
		}},
	}, []history.File{{
		Path: note, Name: "note.txt", ContentType: "text/plain",
	}}); err != nil {
		t.Fatal(err)
	}
	if _, err := h.PutArtifact(threadID, history.File{Name: "out.txt", Bytes: []byte("go")}); err != nil {
		t.Fatal(err)
	}
}

func assertHistoryFilesGone(t *testing.T, h *history.Store, threadID string) {
	t.Helper()
	th, err := h.Get(threadID)
	if err != nil {
		t.Fatal(err)
	}
	if len(th.Turns) != 1 || th.Turns[0].Prompt != "see "+threadID || th.Turns[0].Response != "ok" {
		t.Fatalf("%s transcript: %+v", threadID, th.Turns)
	}
	if th.Turns[0].Usage == nil || th.Turns[0].Usage.InputTokens != 3 {
		t.Fatalf("%s usage: %+v", threadID, th.Turns[0].Usage)
	}
	if len(th.Turns[0].Attachments) != 0 || len(th.Turns[0].Artifacts) != 0 || len(th.Artifacts) != 0 {
		t.Fatalf("%s allowlist still set: turns=%+v artifacts=%+v", threadID, th.Turns[0], th.Artifacts)
	}
	if _, _, err := h.OpenFile(threadID, 1, "note.txt"); err == nil {
		t.Fatalf("%s attachment still opens", threadID)
	}
	if _, _, err := h.OpenArtifact(threadID, "out.txt"); err == nil {
		t.Fatalf("%s artifact still opens", threadID)
	}
}

func assertHistoryFilesKept(t *testing.T, h *history.Store, threadID string) {
	t.Helper()
	f, _, err := h.OpenFile(threadID, 1, "note.txt")
	if err != nil {
		t.Fatalf("%s attachment: %v", threadID, err)
	}
	f.Close()
	f, _, err = h.OpenArtifact(threadID, "out.txt")
	if err != nil {
		t.Fatalf("%s artifact: %v", threadID, err)
	}
	f.Close()
}
