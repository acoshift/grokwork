package deploy

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/acoshift/grokwork/internal/config"
)

const manyManifest = `version: 1
environments: [dev, prod]
services:
  api: { steps: [{ name: go, run: "sleep 0.3" }] }
  web: { steps: [{ name: go, run: "sleep 0.3" }] }
  bad: { steps: [{ name: boom, run: "exit 3" }] }
  job: { steps: [{ name: go, run: "true", envs: [prod] }] }
`

func manyReq(repo string) TriggerRequest {
	return TriggerRequest{
		Project: "app", RepoPath: repo, Env: "dev", Ref: "main", Caps: builderCaps(), Actor: Actor{ID: "u1", Name: "Alice"},
	}
}

// Two runs that select a cluster at the same time must each keep their own.
func TestRunsHaveTheirOwnToolSettings(t *testing.T) {
	skipOnWindows(t)
	step := func(name string) string {
		return `{ steps: [
      { name: select, run: "test ! -e $KUBECONFIG && test -d $CLOUDSDK_CONFIG && echo ` + name + ` > $KUBECONFIG && echo ` + name + ` > $CLOUDSDK_CONFIG/account && sleep 0.5" },
      { name: use, run: "cat $KUBECONFIG $CLOUDSDK_CONFIG/account; echo dir=$KUBECONFIG" }] }`
	}
	host := filepath.Join(t.TempDir(), "host-kubeconfig")
	t.Setenv("KUBECONFIG", host)
	eng, _, repo := testEngine(t, "version: 1\nenvironments: [dev]\nservices:\n  api: "+step("one")+"\n  web: "+step("two")+"\n")
	runs, err := eng.TriggerAll(t.Context(), manyReq(repo), []string{"api", "web"})
	if err != nil {
		t.Fatal(err)
	}
	for i, want := range []string{"one\none\n", "two\ntwo\n"} {
		got := waitTerminal(t, eng, runs[i].ID)
		if got.Status != StatusSucceeded {
			t.Fatalf("%s: %s %+v", got.Service, got.Error, got.Steps)
		}
		out, _, err := eng.Store().ReadStepLogTail(got.ID, 1, "use", 1<<10)
		if err != nil || !strings.HasPrefix(string(out), want) || !strings.Contains(string(out), got.ID) {
			t.Fatalf("%s read %q, %v", got.Service, out, err)
		}
	}
	if _, err := os.Stat(host); !os.IsNotExist(err) {
		t.Fatal("a step wrote the host's settings")
	}
	// They can hold credentials, so nothing stays.
	if left, _ := os.ReadDir(filepath.Join(eng.root, "tools")); len(left) != 0 {
		t.Fatalf("%d tool folders stayed", len(left))
	}
}

func TestRecoverRemovesToolSettings(t *testing.T) {
	eng, _, _ := testEngine(t, manyManifest)
	dir, err := eng.newToolDir("d_crashed")
	if err != nil {
		t.Fatal(err)
	}
	if fi, _ := os.Stat(dir); !filepath.IsAbs(dir) || fi.Mode().Perm() != 0o700 {
		t.Fatalf("dir %s mode %v", dir, fi.Mode())
	}
	eng.RecoverAtStartup()
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Fatal("the settings of a crashed run stayed")
	}
}

// Over the host's cap a deploy waits. It used to be refused.
func TestDeploysWaitForAFreeSlot(t *testing.T) {
	skipOnWindows(t)
	eng, cfg, repo := testEngine(t, manyManifest)
	cfg.MaxConcurrentDeploys = new(1)
	n := &fakeNotifier{}
	eng.SetNotifier(n)
	eng.SetPublicBaseURL("https://gw.test")
	runs, err := eng.TriggerAll(t.Context(), manyReq(repo), []string{"api", "bad", "web", "api"})
	if err != nil {
		t.Fatal(err)
	}
	if len(runs) != 3 || eng.ActiveCount() > 1 {
		t.Fatalf("%d runs, %d active", len(runs), eng.ActiveCount())
	}
	want := []Status{StatusSucceeded, StatusFailed, StatusSucceeded}
	var last time.Time
	for i, r := range runs {
		got := waitTerminal(t, eng, r.ID)
		if got.Status != want[i] || got.SHA != runs[0].SHA {
			t.Fatalf("%s: %s at %s", got.Service, got.Status, got.ShortSHA)
		}
		if start := parseTime(got.StartedAt); start.Before(last) {
			t.Fatalf("%s did not wait for its turn", got.Service)
		}
		last = parseTime(got.EndedAt)
	}
	eng.wg.Wait()
	ch, _ := n.snapshot()
	if len(ch) != 1 {
		t.Fatalf("%d notices for one release: %q", len(ch), ch)
	}
	for _, s := range []string{"2 of 3 services → dev", "Deployed: api, web", "**bad** failed at step `boom`", runs[1].ID, "https://gw.test/projects/app/deploys>"} {
		if !strings.Contains(ch[0], s) {
			t.Errorf("notice lacks %q:\n%s", s, ch[0])
		}
	}
	if len(eng.lanes)+len(eng.batches) != 0 {
		t.Fatalf("left %d lanes, %d batches", len(eng.lanes), len(eng.batches))
	}
}

func TestCancelARunThatWaitsForASlot(t *testing.T) {
	skipOnWindows(t)
	eng, cfg, repo := testEngine(t, manyManifest)
	cfg.MaxConcurrentDeploys = new(1)
	n := &fakeNotifier{chanErr: errors.New("no channel")}
	eng.SetNotifier(n)
	runs, err := eng.TriggerAll(t.Context(), manyReq(repo), []string{"api", "web"})
	if err != nil {
		t.Fatal(err)
	}
	if err := eng.Cancel(runs[1].ID); err != nil {
		t.Fatal(err)
	}
	waitTerminal(t, eng, runs[0].ID)
	eng.wg.Wait()
	if got, _, _ := eng.Store().Get(runs[1].ID); got.Status != StatusCancelled || got.StartedAt != "" {
		t.Fatalf("waiting run = %+v", got)
	}
	if _, inbox := n.snapshot(); len(inbox) != 1 || !strings.Contains(inbox[0], "1 of 2 services") {
		t.Fatalf("inbox = %q", inbox)
	}
}

func TestTriggerAllStartsNothingWhenOneCannot(t *testing.T) {
	skipOnWindows(t)
	eng, _, repo := testEngine(t, manyManifest)
	for _, services := range [][]string{{"api", "nope"}, {"api", "job"}, {}} {
		if _, err := eng.TriggerAll(t.Context(), manyReq(repo), services); err == nil {
			t.Errorf("%v was accepted", services)
		}
	}
	req := manyReq(repo)
	req.Caps = config.Capabilities{}
	if _, err := eng.TriggerAll(t.Context(), req, []string{"api", "web"}); !errors.Is(err, ErrForbidden) {
		t.Errorf("err = %v", err)
	}
	if runs, _ := eng.Store().List(); len(runs) != 0 {
		t.Fatalf("%d runs after refusals", len(runs))
	}
}

// A shutdown must not swallow the news of what a release did so far.
func TestStopTellsAboutAnOpenBatch(t *testing.T) {
	skipOnWindows(t)
	eng, cfg, repo := testEngine(t, manyManifest)
	cfg.MaxConcurrentDeploys = new(1)
	n := &fakeNotifier{}
	eng.SetNotifier(n)
	runs, err := eng.TriggerAll(t.Context(), manyReq(repo), []string{"bad", "api", "web"})
	if err != nil {
		t.Fatal(err)
	}
	waitTerminal(t, eng, runs[0].ID)
	eng.Stop(t.Context())
	ch, _ := n.snapshot()
	if len(ch) != 1 || !strings.Contains(ch[0], "**bad** failed") || !strings.Contains(ch[0], "**web** cancelled") {
		t.Fatalf("notices = %q", ch)
	}
}

// A step finds a program that only the configured folder has.
func TestStepsFindProgramsInDeployPath(t *testing.T) {
	skipOnWindows(t)
	eng, cfg, repo := testEngine(t, "version: 1\nenvironments: [dev]\nservices:\n  api: { steps: [{ name: go, run: gw-test-tool }] }\n")
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "gw-test-tool"), []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := cfg.SetDeployPath([]string{dir}); err != nil {
		t.Fatal(err)
	}
	runs, err := eng.TriggerAll(t.Context(), manyReq(repo), []string{"api"})
	if err != nil {
		t.Fatal(err)
	}
	if got := waitTerminal(t, eng, runs[0].ID); got.Status != StatusSucceeded {
		t.Fatalf("%s %+v", got.Error, got.Steps)
	}
}
