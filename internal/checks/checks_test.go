package checks

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

func TestParse(t *testing.T) {
	specs, err := Parse([]byte(`version: 1
checks:
  web:
    dir: web
    paths: [web/**, "*.lock"]
    run: |
      bun install
      bun run build
  api:
    run: go build ./...
    timeout: 5m
`))
	if err != nil || len(specs) != 2 || specs[0].Name != "api" || specs[0].timeout != 5*time.Minute || specs[1].timeout != DefaultTimeout {
		t.Fatalf("specs=%+v err=%v", specs, err)
	}
	api, web := specs[0], specs[1]
	for file, want := range map[string]bool{"web/a/b.ts": true, "bun.lock": true, "api/main.go": false, "docs/web/x": false, "web": false, Path: true} {
		if got := web.Wants([]string{"x.md", file}); got != want {
			t.Errorf("web wants %s = %v", file, got)
		}
	}
	if !api.Wants(nil) {
		t.Error("a check without paths always runs")
	}
	for name, raw := range map[string]string{
		"empty": "", "no version": "checks: {a: {run: x}}", "none": "version: 1\nchecks: {}",
		"typo":     "version: 1\nchecks: {a: {rnu: x}}",
		"no run":   "version: 1\nchecks: {a: {dir: x}}",
		"name":     "version: 1\nchecks: {../a: {run: x}}",
		"outside":  "version: 1\nchecks: {a: {run: x, dir: ../..}}",
		"timeout":  "version: 1\nchecks: {a: {run: x, timeout: 9h}}",
		"two docs": "version: 1\nchecks: {a: {run: x}}\n---\nversion: 1\n",
	} {
		if _, err := Parse([]byte(raw)); err == nil {
			t.Errorf("%s: accepted", name)
		} else if strings.Contains(strings.TrimPrefix(err.Error(), Path+":"), "yaml:") {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestGlobs(t *testing.T) {
	for _, tc := range []struct {
		glob, path string
		want       bool
	}{
		{"**/*.go", "a.go", true}, {"**/*.go", "x/y/a.go", true}, {"*.go", "x/a.go", false}, {"api/", "api/x/y", true},
		{"a?c", "abc", true}, {"a?c", "a/c", false}, {"a.b", "axb", false}, {"docs/ไทย*", "docs/ไทยแลนด์", true},
	} {
		if got := globRegexp(tc.glob).MatchString(tc.path); got != tc.want {
			t.Errorf("%s ~ %s = %v", tc.glob, tc.path, got)
		}
	}
}

// testEngine has a repository with one commit, and temporary folders of its own.
func testEngine(t *testing.T, lim *Limits) (e *Engine, repo, sha string) {
	t.Helper()
	t.Setenv("TMPDIR", t.TempDir())
	repo = filepath.Join(t.TempDir(), "repo")
	git := func(args ...string) string {
		t.Helper()
		out, err := exec.Command("git", append([]string{"-C", repo, "-c", "user.name=t", "-c", "user.email=t@example.com"}, args...)...).CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	if err := os.MkdirAll(filepath.Join(repo, "api"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "api", "file"), []byte("committed"), 0o600); err != nil {
		t.Fatal(err)
	}
	git("init", "-q", "-b", "main")
	git("add", ".")
	git("commit", "-qm", "one")
	if lim.Parallel == 0 {
		lim.Parallel = 2
	}
	e, err := New(t.TempDir(), func() Limits { return *lim })
	if err != nil {
		t.Fatal(err)
	}
	return e, repo, git("rev-parse", "HEAD")
}

func specsOf(t *testing.T, scripts map[string]string) []Spec {
	t.Helper()
	var out []Spec
	for name, run := range scripts {
		s := Spec{Name: name, Run: run}
		if err := s.clean(); err != nil {
			t.Fatal(err)
		}
		out = append(out, s)
	}
	slices.SortFunc(out, func(a, b Spec) int { return strings.Compare(a.Name, b.Name) })
	return out
}

var testPR = PR{Project: "app", Owner: "o", Repo: "r", Number: 7}

func runNow(t *testing.T, e *Engine, repo, sha string, specs []Spec, changed ...string) Run {
	t.Helper()
	r, work, err := e.Start(t.Context(), Run{PR: testPR, SHA: sha, Branch: "b"}, repo, specs, changed)
	if err != nil {
		t.Fatal(err)
	}
	work()
	r, err = e.store.Get(r.ID)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func byName(r Run, name string) Check {
	return r.Checks[slices.IndexFunc(r.Checks, func(c Check) bool { return c.Name == name })]
}

func logOf(t *testing.T, e *Engine, r Run, name string) string {
	t.Helper()
	text, _, err := e.store.ReadLog(r.ID, name, 0)
	if err != nil {
		t.Fatal(err)
	}
	return string(text)
}

func TestRunLeavesNothingBehind(t *testing.T) {
	t.Setenv("GH_TOKEN", "TOKEN-OF-THE-HOST")
	e, repo, sha := testEngine(t, &Limits{CPUs: 8})
	// Not committed, so no check may see it.
	if err := os.WriteFile(filepath.Join(repo, "api", "file"), []byte("not committed"), 0o600); err != nil {
		t.Fatal(err)
	}
	specs := specsOf(t, map[string]string{
		"a": "cat api/file; env; echo mine > only-a; mkdir -p $TMPDIR/ro/x; chmod 500 $TMPDIR/ro; sleep 300 & echo pid=$!",
		"b": "test ! -e only-a || exit 9\nfalse\necho NOT-REACHED",
		"c": "echo never",
	})
	specs[2].globs = append(specs[2].globs, globRegexp("web/**"))
	start := time.Now()
	r := runNow(t, e, repo, sha, specs, "api/file")
	if r.Status != Failed || byName(r, "a").Status != Passed || byName(r, "b").Status != Failed || byName(r, "b").ExitCode != 1 || byName(r, "c").Status != Skipped {
		t.Fatalf("run=%+v", r)
	}
	if time.Since(start) > 30*time.Second {
		t.Error("it waited for a process in the background")
	}
	out := logOf(t, e, r, "a")
	for _, want := range []string{"committed", "CI=true", "GOMAXPROCS=4", "GW_PR=7", "GW_SHA=" + sha} {
		if !strings.Contains(out, want) {
			t.Errorf("no %s in the log:\n%s", want, out)
		}
	}
	if strings.Contains(out, "not committed") || strings.Contains(out, "TOKEN-OF-THE-HOST") {
		t.Errorf("log:\n%s", out)
	}
	if strings.Contains(logOf(t, e, r, "b"), "NOT-REACHED") {
		t.Error("it went on after a command that failed")
	}
	_, rest, _ := strings.Cut(out, "pid=")
	pid, err := strconv.Atoi(strings.TrimSpace(rest))
	if err != nil {
		t.Fatal(err)
	}
	if syscall.Kill(pid, 0) == nil {
		t.Error("a process of the check still runs")
	}
	if left, _ := os.ReadDir(e.work); len(left) != 0 {
		t.Errorf("work folder: %v", left)
	}
	if left, _ := os.ReadDir(os.TempDir()); len(left) != 0 {
		t.Errorf("temporary folder: %v", left)
	}
	if list, _ := exec.Command("git", "-C", repo, "worktree", "list").Output(); strings.Count(string(list), "\n") != 1 {
		t.Errorf("worktrees:\n%s", list)
	}
}

func TestTimeoutAndMissingFolder(t *testing.T) {
	e, repo, sha := testEngine(t, &Limits{})
	specs := specsOf(t, map[string]string{"dir": "true", "slow": "sleep 60"})
	specs[0].Dir, specs[1].timeout = "nope", time.Second
	r := runNow(t, e, repo, sha, specs)
	if c := byName(r, "dir"); c.Status != Failed || !strings.Contains(c.Error, "nope") {
		t.Errorf("dir: %+v", c)
	}
	if c := byName(r, "slow"); c.Status != Failed || !strings.Contains(c.Error, "timed out") {
		t.Errorf("slow: %+v", c)
	}
}

func waitFor(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for range 1000 {
		if ok() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("never: " + what)
}

func TestNewerCommitStopsTheOlder(t *testing.T) {
	e, repo, sha := testEngine(t, &Limits{})
	first, work, err := e.Start(t.Context(), Run{PR: testPR, SHA: sha}, repo, specsOf(t, map[string]string{"slow": "sleep 60"}), nil)
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() { work(); close(done) }()
	waitFor(t, "it runs", func() bool { r, _ := e.store.Get(first.ID); return r.Status == Running })
	other := testPR
	other.Owner = "O" // GitHub ignores the case
	next, work2, err := e.Start(t.Context(), Run{PR: other, SHA: sha}, repo, specsOf(t, map[string]string{"quick": "true"}), nil)
	if err != nil {
		t.Fatal(err)
	}
	work2()
	<-done
	if !strings.HasPrefix(e.tempPrefix, "gwcheck-") || len(e.tempPrefix) != 16 {
		t.Errorf("prefix %q", e.tempPrefix)
	}
	if r, _ := e.store.Get(first.ID); r.Status != Cancelled || !strings.Contains(r.Note, "newer") || r.Checks[0].Status != Cancelled {
		t.Fatalf("first=%+v", r)
	}
	if r, ok := e.store.Latest(testPR); !ok || r.ID != next.ID || r.Status != Passed {
		t.Fatalf("latest=%+v", r)
	}
	if err := e.Cancel(next.ID); err == nil {
		t.Error("stopped a run that has ended")
	}
}

func TestRestartIsNotAFailure(t *testing.T) {
	e, repo, sha := testEngine(t, &Limits{})
	ctx, stop := context.WithCancel(t.Context())
	r, work, err := e.Start(ctx, Run{PR: testPR, SHA: sha}, repo, specsOf(t, map[string]string{"slow": "sleep 60"}), nil)
	if err != nil {
		t.Fatal(err)
	}
	go func() {
		waitFor(t, "it runs", func() bool { r, _ := e.store.Get(r.ID); return r.Status == Running })
		stop()
	}()
	work()
	if r, _ := e.store.Get(r.ID); r.Status != Interrupted {
		t.Fatalf("run=%+v", r)
	}

	// The same after a crash, with what it left on the disk.
	r, _, err = e.Start(t.Context(), Run{PR: testPR, SHA: sha}, repo, specsOf(t, map[string]string{"x": "true"}), nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, dir := range []string{filepath.Join(e.work, r.ID, "x"), filepath.Join(os.TempDir(), e.tempPrefix+"1"), filepath.Join(os.TempDir(), "gwcheck-another-1"), filepath.Join(os.TempDir(), "somebody-else")} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	again, err := New(filepath.Dir(filepath.Dir(e.work)), e.limits)
	if err != nil {
		t.Fatal(err)
	}
	again.Recover()
	if got, _ := again.store.Get(r.ID); got.Status != Interrupted || got.Checks[0].Status != Interrupted {
		t.Fatalf("run=%+v", got)
	}
	left, _ := os.ReadDir(os.TempDir())
	if len(left) != 2 || left[0].Name() != "gwcheck-another-1" || left[1].Name() != "somebody-else" {
		t.Errorf("temporary folder: %v", left)
	}
	if _, err := os.Stat(again.work); !os.IsNotExist(err) {
		t.Errorf("work folder: %v", err)
	}
}

func TestLimits(t *testing.T) {
	lim := &Limits{Parallel: 1, MinFreeBytes: 100}
	e, repo, sha := testEngine(t, lim)
	var free int64 = 50
	e.free = func(string) (int64, error) { return free, nil }
	if !e.LowDisk() || e.slots.limit() != 0 {
		t.Fatal("it starts checks on a full disk")
	}
	free = 200
	if e.LowDisk() || e.slots.limit() != 1 {
		t.Fatal("it starts none with room")
	}
	mark := filepath.Join(t.TempDir(), "busy")
	alone := "mkdir " + mark + "\nsleep 0.2\nrmdir " + mark
	if r := runNow(t, e, repo, sha, specsOf(t, map[string]string{"a": alone, "b": alone, "c": alone})); r.Status != Passed {
		t.Fatalf("two ran at once: %+v", r)
	}
}

func TestShrinkCache(t *testing.T) {
	root := t.TempDir()
	put := func(name string, size int, age time.Duration) string {
		p := filepath.Join(root, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, make([]byte, size), 0o600); err != nil {
			t.Fatal(err)
		}
		at := time.Now().Add(-age)
		if err := os.Chtimes(p, at, at); err != nil {
			t.Fatal(err)
		}
		return p
	}
	exists := func(p string) bool { _, err := os.Stat(p); return err == nil }
	old, fresh := put("go-build/a", 500, time.Hour), put("go-build/b", 500, time.Minute)
	small := put("bun/pkg/x", 100, 9*time.Hour)
	if n := shrinkCache(root, 2000); n != 0 {
		t.Fatalf("removed %d below the limit", n)
	}
	if n := shrinkCache(root, 1000); n != 500 || exists(old) || !exists(fresh) || !exists(small) {
		t.Fatalf("removed %d", n)
	}
	// Part of a package is worse than none.
	a, b := put("bun/pkg/y", 900, time.Hour), put("bun/pkg/z", 900, 0)
	shrinkCache(root, 1000)
	if exists(a) || exists(b) || exists(small) {
		t.Fatal("a package lost some of its files")
	}
	if shrinkCache(root, 0); exists(fresh) {
		t.Fatal("a full disk must empty the caches")
	}
}

func TestPrune(t *testing.T) {
	e, repo, sha := testEngine(t, &Limits{})
	r := runNow(t, e, repo, sha, specsOf(t, map[string]string{"a": "echo hi"}))
	e.store.prune(time.Now())
	if logOf(t, e, r, "a") == "" {
		t.Fatal("a new run is gone")
	}
	e.store.prune(time.Now().Add(keepFor + time.Hour))
	if _, err := e.store.Get(r.ID); err == nil {
		t.Fatal("an old run stays")
	}
	if left, _ := os.ReadDir(e.store.dir); len(left) != 0 {
		t.Fatalf("left: %v", left)
	}
	for _, id := range []string{"../x", "c_1", ""} {
		if _, _, err := e.store.ReadLog(id, "a", 0); err == nil {
			t.Errorf("read a log of %q", id)
		}
	}
	if _, _, err := e.store.ReadLog(r.ID, "../../x", 0); err == nil {
		t.Error("read a log outside of the run")
	}
}

// A check that prints a secret shows that it has it, and the log must not.
func TestSecretsReachTheCheckAndNotItsLog(t *testing.T) {
	e, repo, sha := testEngine(t, &Limits{})
	secrets := map[string]Secrets{"app": {Rev: 1, Env: []string{"TEST_DB_URL=db-one-secret"}, Values: []string{"db-one-secret"}}}
	e.SetSecrets(func(project string) Secrets { return secrets[project] })
	specs := specsOf(t, map[string]string{"db": `printf 'db-one-'; sleep 0.1; printf 'secret\n'; echo "${TEST_DB_URL:-none} ${#TEST_DB_URL}"`})
	start := func(project string) Run {
		t.Helper()
		pr := testPR
		pr.Project = project
		r, work, err := e.Start(t.Context(), Run{PR: pr, SHA: sha, Branch: "b", Tree: "t1", Reuse: true}, repo, specs, nil)
		if err != nil {
			t.Fatal(err)
		}
		work()
		r, _ = e.store.Get(r.ID)
		return r
	}
	first := start("app")
	if log := logOf(t, e, first, "db"); log != "••••\n•••• 13\n" {
		t.Fatalf("log=%q", log)
	}
	if raw, err := json.Marshal(first); err != nil || strings.Contains(string(raw), "db-one-secret") {
		t.Fatalf("the run is stored with the secret: %s %v", raw, err)
	}
	if log := logOf(t, e, start("else"), "db"); log != "db-one-secret\nnone 0\n" {
		t.Fatalf("another project: %q", log)
	}
	if c := byName(start("app"), "db"); c.From != first.ID {
		t.Fatalf("the same secrets: %+v", c)
	}
	secrets["app"] = Secrets{Rev: 2, Env: []string{"TEST_DB_URL=db-two-secret"}, Values: []string{"db-two-secret"}}
	if c := byName(start("app"), "db"); c.From != "" {
		t.Fatal("a result with other secrets was taken over")
	}
}

func TestReuseOfWhatPassed(t *testing.T) {
	e, repo, sha := testEngine(t, &Limits{})
	specs := specsOf(t, map[string]string{"ok": "echo once", "git": "git --version", "bad": "exit 1"})
	start := func(r Run, specs []Spec) Run {
		t.Helper()
		r.SHA, r.Branch = sha, "b"
		r, work, err := e.Start(t.Context(), r, repo, specs, nil)
		if err != nil {
			t.Fatal(err)
		}
		work()
		r, _ = e.store.Get(r.ID)
		return r
	}
	first := start(Run{PR: PR{Project: "app", Owner: "O", Repo: "r"}, Session: "s", Tree: "t1", Reuse: true}, specs)
	second := start(Run{PR: testPR, Tree: "t1", Reuse: true}, specs)
	if c := byName(second, "ok"); c.From != first.ID || c.Status != Passed || c.EndedAt.IsZero() || logOf(t, e, second, "ok") != "once\n" {
		t.Fatalf("ok=%+v", c)
	}
	if byName(second, "git").From != "" || byName(second, "bad").From != "" || second.Status != Failed {
		t.Fatalf("second=%+v", second)
	}
	// Always the run that did the work.
	if c := byName(start(Run{PR: testPR, Tree: "t1", Reuse: true}, specs), "ok"); c.From != first.ID {
		t.Fatalf("from=%s", c.From)
	}
	other := testPR
	other.Project = "else"
	for name, r := range map[string]Run{
		"not asked for": {PR: testPR, Tree: "t1"}, "other files": {PR: testPR, Tree: "t2", Reuse: true},
		"unknown files": {PR: testPR, Reuse: true}, "other project": {PR: other, Tree: "t1", Reuse: true},
	} {
		if c := byName(start(r, specs), "ok"); c.From != "" || c.Status != Passed {
			t.Errorf("%s: %+v", name, c)
		}
	}
	if c := byName(start(Run{PR: testPR, Tree: "t1", Reuse: true}, specsOf(t, map[string]string{"ok": "echo twice"})), "ok"); c.From != "" {
		t.Error("another script took over the result")
	}
	if got := e.CleanLog(first, first.Checks[0], filepath.Join(e.work, first.ID, first.Checks[0].Name)+"/api/a.go:3: x"); got != "api/a.go:3: x" {
		t.Errorf("log=%q", got)
	}
}
