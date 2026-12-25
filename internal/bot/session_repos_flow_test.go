package bot

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/acoshift/grokwork/internal/config"
	"github.com/acoshift/grokwork/internal/gitworktree"
	"github.com/acoshift/grokwork/internal/grokrun"
	"github.com/acoshift/grokwork/internal/sessionstore"
)

func gitIn(t *testing.T, dir string, args ...string) {
	t.Helper()
	out, err := exec.Command("git", append([]string{"-C", dir, "-c", "user.name=t", "-c", "user.email=t@example.com"}, args...)...).CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v %s", args, err, out)
	}
}

func commitFile(t *testing.T, dir, name, body string) string {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	gitIn(t, dir, "add", name)
	gitIn(t, dir, "commit", "-m", name)
	return gitRev(t, dir, "HEAD")
}

// twoRepoSession is a session that started in the project folder and opened both.
func twoRepoSession(t *testing.T) (b *Bot, api, ui sessionstore.SessionRepo) {
	t.Helper()
	b, _ = testFixBot(t)
	root, _, _ := addShopWithUI(t, b)
	if err := b.sessions.Set("s1", sessionstore.Entry{Project: "shop", MainCwd: root}); err != nil {
		t.Fatal(err)
	}
	var err error
	if api, err = b.openSessionRepo(t.Context(), "s1", "shop", "api"); err != nil {
		t.Fatal(err)
	}
	if ui, err = b.openSessionRepo(t.Context(), "s1", "shop", "ui"); err != nil {
		t.Fatal(err)
	}
	for _, r := range []sessionstore.SessionRepo{api, ui} {
		gitIn(t, r.Cwd, "config", "user.name", "t")
		gitIn(t, r.Cwd, "config", "user.email", "t@example.com")
	}
	return b, api, ui
}

func entry(t *testing.T, b *Bot, id string) sessionstore.Entry {
	t.Helper()
	e, ok := b.sessions.Get(id)
	if !ok {
		t.Fatal("no session")
	}
	return e
}

func setProject(t *testing.T, b *Bot, change func(*config.ProjectConfig)) {
	t.Helper()
	pc := b.cfg.Projects["shop"]
	change(&pc)
	b.cfg.Projects["shop"] = pc
}

// api merges before ui has a pull request: the work in ui must stay.
func TestCleanupKeepsUnsavedRepo(t *testing.T) {
	b, api, ui := twoRepoSession(t)
	setProject(t, b, func(pc *config.ProjectConfig) { pc.Disabled = true }) // no GitHub in tests
	head := commitFile(t, api.Cwd, "a.txt", "a")
	commitFile(t, ui.Cwd, "u.txt", "u")
	if _, _, err := b.sessions.Patch("s1", func(e *sessionstore.Entry) {
		e.UpsertPR(sessionstore.TrackedPR{URL: "https://github.com/acme/api/pull/1", Number: 1, State: "MERGED", HeadSHA: head})
	}); err != nil {
		t.Fatal(err)
	}
	if !b.worktreeCleanupPending("s1", entry(t, b, "s1")) {
		t.Fatal("api is done, so it can be cleaned up")
	}
	if err := b.cleanupWhenAllPRsDone("s1"); err != nil {
		t.Fatal(err)
	}
	if gitworktree.IsRepo(api.Cwd) || !gitworktree.IsRepo(ui.Cwd) {
		t.Fatalf("api there=%v, ui there=%v", gitworktree.IsRepo(api.Cwd), gitworktree.IsRepo(ui.Cwd))
	}
	e := entry(t, b, "s1")
	if rs := e.WorkRepos(); len(rs) != 1 || rs[0].Name != "ui" {
		t.Fatalf("repos=%+v", rs)
	}
	if b.worktreeCleanupPending("s1", e) {
		t.Fatal("ui is kept, so the poller must not try again")
	}
	if kept := b.sessionReposWithWork(t.Context(), e); len(kept) != 1 || kept[0] != "ui" {
		t.Fatalf("kept=%v", kept)
	}

	// api opens again from the primary branch, without the old commit.
	again, err := b.openSessionRepo(t.Context(), "s1", "shop", "api")
	if err != nil || gitRev(t, again.Cwd, "HEAD") == head {
		t.Fatalf("%+v %v", again, err)
	}

	// A person's own removal takes everything.
	if err := b.PruneWorktree("s1"); err != nil {
		t.Fatal(err)
	}
	if e := entry(t, b, "s1"); len(e.WorkRepos()) != 0 || dirExists(filepath.Dir(ui.Cwd)) {
		t.Fatalf("entry=%+v", e)
	}
}

func TestRepoWork(t *testing.T) {
	_, api, _ := twoRepoSession(t)
	work := func(prs ...sessionstore.TrackedPR) bool {
		t.Helper()
		w, err := repoWork(t.Context(), api, prs)
		if err != nil {
			t.Fatal(err)
		}
		return w
	}
	if work() {
		t.Fatal("a new worktree has no work")
	}
	if err := os.WriteFile(filepath.Join(api.Cwd, "new.txt"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if !work() {
		t.Fatal("a new file is work")
	}
	head := commitFile(t, api.Cwd, "new.txt", "x")
	if !work() {
		t.Fatal("a local commit is work")
	}
	gitIn(t, api.Cwd, "push", "-q", "origin", "HEAD:refs/heads/"+api.Branch)
	gitIn(t, api.Cwd, "fetch", "-q", "origin")
	if !work() {
		t.Fatal("a pushed branch with no pull request is work")
	}
	if work(sessionstore.TrackedPR{HeadSHA: head}) {
		t.Fatal("the pull request has it")
	}
	if err := os.RemoveAll(api.Cwd); err != nil {
		t.Fatal(err)
	}
	if !work() {
		t.Fatal("the branch still holds the commit")
	}
}

func TestCheckpointSeveralRepos(t *testing.T) {
	b, api, ui := twoRepoSession(t)
	cp, err := b.CheckpointSession("s1", Actor{ID: "u"}, "before")
	if err != nil || len(cp.Repos) != 2 {
		t.Fatalf("%+v %v", cp, err)
	}
	commitFile(t, api.Cwd, "a.txt", "a")
	commitFile(t, ui.Cwd, "u.txt", "u")
	if err := os.WriteFile(filepath.Join(ui.Cwd, "u.txt"), []byte("dirty"), 0o644); err != nil {
		t.Fatal(err)
	}
	// One dirty repository stops all of them.
	moved := gitRev(t, api.Cwd, "HEAD")
	if _, err := b.RestoreSession("s1", "", false); err == nil || gitRev(t, api.Cwd, "HEAD") != moved {
		t.Fatalf("err=%v", err)
	}
	if _, err := b.RestoreSession("s1", "", true); err != nil {
		t.Fatal(err)
	}
	for _, r := range []sessionstore.SessionRepo{api, ui} {
		if gitRev(t, r.Cwd, "HEAD") != cp.Repos[r.Name] {
			t.Errorf("%s was not reset", r.Name)
		}
	}
}

// advanceRemote adds a commit to a checkout's origin/main, as someone else would.
func advanceRemote(t *testing.T, main, name, body string) {
	t.Helper()
	dir := t.TempDir()
	out, err := exec.Command("git", "-C", main, "remote", "get-url", "origin").Output()
	if err != nil {
		t.Fatal(err)
	}
	gitIn(t, dir, "clone", "-q", "-b", "main", strings.TrimSpace(string(out)), "c")
	commitFile(t, filepath.Join(dir, "c"), name, body)
	gitIn(t, filepath.Join(dir, "c"), "push", "-q", "origin", "HEAD:main")
}

func TestSyncSeveralRepos(t *testing.T) {
	b, api, ui := twoRepoSession(t)
	commitFile(t, ui.Cwd, "same.txt", "mine")
	before := gitRev(t, api.Cwd, "HEAD")
	advanceRemote(t, api.MainCwd, "new.txt", "x")
	advanceRemote(t, ui.MainCwd, "same.txt", "theirs")
	res, err := b.SyncSession(t.Context(), "s1")
	if err != nil || len(res.Conflicts) != 1 || res.Conflicts[0] != "ui/same.txt" {
		t.Fatalf("%+v %v", res, err)
	}
	if gitRev(t, api.Cwd, "HEAD") != before {
		t.Fatal("a conflict in ui must put api back")
	}
}

func TestShipSeveralRepos(t *testing.T) {
	b, api, ui := twoRepoSession(t)
	ok := grokrun.Result{}
	if b.shipSessionRepos(nil, false, "s1", "shop", ok) || entry(t, b, "s1").Label == sessionstore.LabelDone {
		t.Fatal("nothing changed, so nothing ends")
	}
	a := commitFile(t, api.Cwd, "a.txt", "a")
	u := commitFile(t, ui.Cwd, "u.txt", "u")

	// ui is not ready, so api is not pushed either.
	if err := os.WriteFile(filepath.Join(ui.Cwd, "u.txt"), []byte("half"), 0o644); err != nil {
		t.Fatal(err)
	}
	if b.shipSessionRepos(nil, false, "s1", "shop", ok) || gitRev(t, api.MainCwd, "refs/remotes/origin/main") == a {
		t.Fatal("shipped one of two")
	}
	gitIn(t, ui.Cwd, "checkout", "--", "u.txt")

	// ui refuses the push itself.
	out, err := exec.Command("git", "-C", ui.MainCwd, "remote", "get-url", "origin").Output()
	if err != nil {
		t.Fatal(err)
	}
	hook := filepath.Join(strings.TrimSpace(string(out)), "hooks", "pre-receive")
	if err := os.MkdirAll(filepath.Dir(hook), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(hook, []byte("#!/bin/sh\nexit 1\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if b.shipSessionRepos(nil, false, "s1", "shop", ok) {
		t.Fatal("ui was refused")
	}
	e := entry(t, b, "s1")
	if e.Label == sessionstore.LabelDone || e.Repos[0].ShippedSHA != a || e.Repos[1].ShippedSHA != "" {
		t.Fatalf("entry=%+v", e)
	}

	// The second try ships only what is left.
	if err := os.Remove(hook); err != nil {
		t.Fatal(err)
	}
	if !b.shipSessionRepos(nil, false, "s1", "shop", ok) {
		t.Fatal("the second try failed")
	}
	e = entry(t, b, "s1")
	if e.Label != sessionstore.LabelDone || gitRev(t, ui.MainCwd, "refs/remotes/origin/main") != u {
		t.Fatalf("entry=%+v", e)
	}
	b.removeShippedRepos("s1", projectRef{Name: "shop"}, "", "")
	if gitworktree.IsRepo(api.Cwd) || gitworktree.IsRepo(ui.Cwd) {
		t.Fatal("shipped worktrees stay")
	}
}

func TestVerifyDirs(t *testing.T) {
	b, api, ui := twoRepoSession(t)
	cmds := []config.VerifyCommand{{Name: "api/test"}, {Name: "ui/test"}}
	run, dirs, err := b.verifyDirs(entry(t, b, "s1"), cmds, false)
	if err != nil || len(run) != 2 || dirs[0] != api.Cwd || dirs[1] != ui.Cwd {
		t.Fatalf("%v %v", dirs, err)
	}
	if _, _, err := b.verifyDirs(entry(t, b, "s1"), []config.VerifyCommand{{Name: "test"}}, false); err == nil {
		t.Fatal("a command must say its repository when there are several")
	}
	if _, _, err := b.sessions.Patch("s1", func(e *sessionstore.Entry) { e.Repos = e.Repos[:1] }); err != nil {
		t.Fatal(err)
	}
	if run, _, err := b.verifyDirs(entry(t, b, "s1"), cmds, false); err != nil || len(run) != 1 {
		t.Fatalf("%v %v", run, err)
	}
	if _, _, err := b.verifyDirs(entry(t, b, "s1"), cmds[1:], true); err == nil {
		t.Fatal("ui is not open")
	}
}

func TestSessionDiffSummarySeveralRepos(t *testing.T) {
	b, api, ui := twoRepoSession(t)
	commitFile(t, api.Cwd, "new.txt", "a\n")
	commitFile(t, ui.Cwd, "u.txt", "u\n")
	d, err := b.sessionDiffSummary(t.Context(), "s1", "shop", "")
	if err != nil || d.FileCount != 2 || d.Insertions != 2 || strings.Join(d.NameStatus, " ") != "A\tapi/new.txt A\tui/u.txt" {
		t.Fatalf("%+v %v", d, err)
	}
}

// A folder a person made gives sessions worktrees only once an admin says so.
func TestRepoWorktreesSwitch(t *testing.T) {
	b, _ := testFixBot(t)
	root, _, _ := addShopWithUI(t, b)
	b.cfg.Projects["mine"] = config.ProjectConfig{Path: filepath.Join(t.TempDir(), "mine")}
	mine := b.cfg.Projects["mine"].Path
	if err := os.CopyFS(mine, os.DirFS(root)); err != nil {
		t.Fatal(err)
	}
	if len(b.projectRepoDirs("mine")) != 0 {
		t.Fatal("on without being asked")
	}
	if err := b.cfg.SetProjectRepoWorktrees("shop", true); err == nil {
		t.Fatal("shop always works this way")
	}
	if err := b.cfg.SetProjectRepoWorktrees("mine", true); err != nil {
		t.Fatal(err)
	}
	if len(b.projectRepoDirs("mine")) != 2 || !b.startsInFolder(projectRef{Name: "mine", Cwd: mine}) {
		t.Fatal("the switch did nothing")
	}
	if err := b.cfg.SetProjectRepoWorktrees("mine", false); err != nil || len(b.projectRepoDirs("mine")) != 0 {
		t.Fatalf("err=%v", err)
	}
}
