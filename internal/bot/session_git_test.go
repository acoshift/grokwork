package bot

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/acoshift/grokwork/internal/checks"
	"github.com/acoshift/grokwork/internal/sessionstore"
)

// gitSessionBot has session w_g on a managed branch of a clone of origin.
func gitSessionBot(t *testing.T) (b *Bot, cwd, origin string) {
	t.Helper()
	b, _ = testFixBot(t)
	root := t.TempDir()
	origin, cwd = filepath.Join(root, "origin"), filepath.Join(root, "work")
	if err := os.Mkdir(origin, 0o755); err != nil {
		t.Fatal(err)
	}
	runGitWave2(t, origin, "init", "-q", "-b", "main")
	commitIn(t, origin, "a.txt", "one\n")
	runGitWave2(t, root, "clone", "-q", origin, cwd)
	runGitWave2(t, cwd, "checkout", "-q", "-b", "grokwork/w_g")
	if err := b.sessions.Set("w_g", sessionstore.Entry{Project: "app", Cwd: cwd, WorktreeBranch: "grokwork/w_g", PrimaryBranch: "main"}); err != nil {
		t.Fatal(err)
	}
	return b, cwd, origin
}

func commitIn(t *testing.T, dir, name, body string) {
	t.Helper()
	writeIn(t, dir, name, body)
	runGitWave2(t, dir, "add", "-A")
	runGitWave2(t, dir, "-c", "user.name=t", "-c", "user.email=t@example.com", "commit", "-q", "-m", name)
}

func writeIn(t *testing.T, dir, name, body string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func readIn(t *testing.T, dir, name string) string {
	t.Helper()
	raw, _ := os.ReadFile(filepath.Join(dir, name))
	return string(raw)
}

func setGitIdentity(t *testing.T) {
	for _, k := range []string{"GIT_AUTHOR_NAME", "GIT_COMMITTER_NAME"} {
		t.Setenv(k, "t")
	}
	for _, k := range []string{"GIT_AUTHOR_EMAIL", "GIT_COMMITTER_EMAIL"} {
		t.Setenv(k, "t@example.com")
	}
}

func TestSessionCheckpointAndRestore(t *testing.T) {
	b, cwd, _ := gitSessionBot(t)
	if _, err := b.RestoreSession("w_g", "", false); !errors.Is(err, errNoCheckpoint) {
		t.Fatalf("restore without a checkpoint: %v", err)
	}
	cp, err := b.CheckpointSession("w_g", Actor{ID: "1"}, "before")
	if err != nil || cp.Label != "before" {
		t.Fatalf("checkpoint: %+v %v", cp, err)
	}
	commitIn(t, cwd, "a.txt", "two\n")
	writeIn(t, cwd, "a.txt", "uncommitted\n")
	if _, err := b.RestoreSession("w_g", cp.ID, false); err == nil || readIn(t, cwd, "a.txt") != "uncommitted\n" {
		t.Fatalf("dirty restore: %v", err)
	}
	if _, err := b.RestoreSession("w_g", "nope", true); !errors.Is(err, errNoCheckpoint) {
		t.Fatalf("unknown id: %v", err)
	}
	st := b.stateFor("w_g")
	st.job = &runJob{}
	if _, err := b.RestoreSession("w_g", "", true); !errors.Is(err, errSessionBusy) {
		t.Fatalf("restore under a run: %v", err)
	}
	st.job = nil
	if _, err := b.RestoreSession("w_g", "", true); err != nil || readIn(t, cwd, "a.txt") != "one\n" {
		t.Fatalf("restore: %v %q", err, readIn(t, cwd, "a.txt"))
	}
}

func TestSyncSession(t *testing.T) {
	setGitIdentity(t)
	b, cwd, origin := gitSessionBot(t)
	commitIn(t, cwd, "mine.txt", "mine\n")
	commitIn(t, origin, "b.txt", "new\n")
	res, err := b.SyncSession(t.Context(), "w_g")
	if err != nil || res.Base != "main" || res.Head == "" || len(res.Conflicts) != 0 || readIn(t, cwd, "b.txt") != "new\n" {
		t.Fatalf("sync: %+v %v", res, err)
	}

	// A merge that fails without a conflict must not stay half done either.
	commitIn(t, origin, "c.txt", "c\n")
	hook := filepath.Join(cwd, ".git", "hooks", "pre-merge-commit")
	if err := os.WriteFile(hook, []byte("#!/bin/sh\nexit 1\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := b.SyncSession(t.Context(), "w_g"); err == nil {
		t.Fatal("the hook's refusal was dropped")
	}
	if _, err := os.Stat(filepath.Join(cwd, ".git", "MERGE_HEAD")); err == nil || readIn(t, cwd, "c.txt") != "" {
		t.Fatal("left in the middle of a merge")
	}
	if err := os.Remove(hook); err != nil {
		t.Fatal(err)
	}

	commitIn(t, cwd, "a.txt", "ours\n")
	commitIn(t, origin, "a.txt", "theirs\n")
	res, err = b.SyncSession(t.Context(), "w_g")
	if err != nil || len(res.Conflicts) != 1 || res.Conflicts[0] != "a.txt" {
		t.Fatalf("conflict: %+v %v", res, err)
	}
	if readIn(t, cwd, "a.txt") != "ours\n" {
		t.Fatal("the conflict was left in the worktree")
	}
	writeIn(t, cwd, "a.txt", "uncommitted\n")
	if _, err := b.SyncSession(t.Context(), "w_g"); err == nil || readIn(t, cwd, "a.txt") != "uncommitted\n" {
		t.Fatalf("dirty: %v", err)
	}
	b.stateFor("w_g").job = &runJob{}
	if _, err := b.SyncSession(t.Context(), "w_g"); !errors.Is(err, errSessionBusy) {
		t.Fatalf("busy: %v", err)
	}
	_ = b.sessions.Set("w_none", sessionstore.Entry{Project: "app", Cwd: filepath.Join(cwd, "gone"), WorktreeBranch: "grokwork/w_none"})
	if _, err := b.SyncSession(t.Context(), "w_none"); !errors.Is(err, errNoWorktree) {
		t.Fatalf("no worktree: %v", err)
	}
}

func TestStartVerify(t *testing.T) {
	b, cwd, _ := gitSessionBot(t)
	if e, _ := b.sessions.Get("w_g"); b.CanVerify(e) {
		t.Fatal("offered without a checks file")
	}
	if _, err := b.StartVerify("w_g", "", "1", nil); !errors.Is(err, errNoChecks) {
		t.Fatalf("without a checks file: %v", err)
	}
	if err := os.Mkdir(filepath.Join(cwd, ".grokwork"), 0o755); err != nil {
		t.Fatal(err)
	}
	gate := filepath.Join(t.TempDir(), "gate")
	writeIn(t, cwd, checks.Path, "version: 1\nchecks:\n  slow: {run: \"while [ ! -f '"+gate+"' ]; do sleep 0.02; done\"}\n  bad: {run: echo broken; exit 3}\n")
	if _, err := b.StartVerify("w_g", "nope", "1", nil); err == nil || !strings.Contains(err.Error(), "bad, slow") {
		t.Fatalf("unknown name: %v", err)
	}
	ended := make(chan error, 1)
	names, err := b.StartVerify("w_g", "", "1", func(_ []string, err error) { ended <- err })
	if _, running := b.Verifying("w_g"); err != nil || len(names) != 2 || !running {
		t.Fatalf("start: %v %v", names, err)
	}
	if _, err := b.StartVerify("w_g", "", "1", nil); err == nil {
		t.Fatal("two at once")
	}
	if err := os.WriteFile(gate, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	select {
	case err = <-ended:
	case <-time.After(10 * time.Second):
		t.Fatal("did not end")
	}
	e, _ := b.sessions.Get("w_g")
	if err == nil || e.LastVerify == nil || e.LastVerify.OK || e.LastVerify.ExitCode != 3 || !strings.Contains(e.LastVerify.LogTail, "broken") {
		t.Fatalf("result: %v %+v", err, e.LastVerify)
	}
}

func TestLinkAndHandOffSession(t *testing.T) {
	b, _, _ := gitSessionBot(t)
	linked, err := b.LinkIssue("w_g", "fixes acme/app#42")
	if err != nil || len(linked) != 1 || linked[0].Number != 42 || !strings.EqualFold(linked[0].EffectiveKeyword(), "fixes") {
		t.Fatalf("link: %+v %v", linked, err)
	}
	if _, err := b.LinkIssue("w_g", "nothing here"); err == nil {
		t.Fatal("linked nothing")
	}
	if _, err := b.UnlinkIssue("w_g", "acme/app#7"); err == nil {
		t.Fatal("unlinked a missing issue")
	}
	if ref, err := b.UnlinkIssue("w_g", "acme/app#42"); err != nil || ref == "" {
		t.Fatalf("unlink: %q %v", ref, err)
	}
	if e, _ := b.sessions.Get("w_g"); len(e.Issues) != 0 {
		t.Fatalf("issues = %+v", e.Issues)
	}
	me, you := Actor{ID: "1"}, Actor{ID: "2", DisplayName: "You"}
	if b.HandOffSession("w_g", me, me) == nil || b.HandOffSession("w_x", me, you) == nil {
		t.Fatal("accepted a bad hand-off")
	}
	if err := b.HandOffSession("w_g", me, you); err != nil {
		t.Fatal(err)
	}
	if e, _ := b.sessions.Get("w_g"); e.OwnerID != "2" || !e.CanControl("1") {
		t.Fatalf("owner = %+v", e)
	}
}
