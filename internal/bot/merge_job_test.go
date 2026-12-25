package bot

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/acoshift/grokwork/internal/config"
	"github.com/acoshift/grokwork/internal/ghpr"
	"github.com/acoshift/grokwork/internal/history"
	"github.com/acoshift/grokwork/internal/sessionstore"
)

func TestStartMergeMergesWhenNoChecks(t *testing.T) {
	b, _ := mergeJobBot(t)
	var mu sync.Mutex
	merged := false
	b.SetGHRunner(func(ctx context.Context, dir, name string, args ...string) ([]byte, error) {
		joined := strings.Join(args, " ")
		mu.Lock()
		defer mu.Unlock()
		if strings.Contains(joined, "pr view") {
			return []byte(`{"number":9,"url":"https://github.com/acme/app/pull/9","title":"No CI","state":"OPEN","isDraft":false,"headRefOid":"abc","headRefName":"feat","baseRefName":"main"}`), nil
		}
		if strings.Contains(joined, "pr checks") {
			// gh pr checks --json exits 1 with this stderr and empty stdout
			// when the pull request has zero check runs.
			return nil, errors.New("gh pr checks https://github.com/acme/app/pull/9 --json name,state,bucket,link: no checks reported on the 'feat' branch")
		}
		if strings.Contains(joined, "/merge") {
			merged = true
			return []byte(`{"merged":true,"message":"ok"}`), nil
		}
		return nil, nil
	})
	if _, err := b.StartMerge(StartMergeOpts{
		Project: "app", Owner: "acme", Repo: "app", Number: 9, Method: ghpr.MergeSquash,
		Actor: Actor{ID: "u1", DisplayName: "Ada"},
	}); err != nil {
		t.Fatal(err)
	}
	job, ok := WaitMergeJobForTest(b, "acme", "app", 9, 2*time.Second)
	if !ok || job.Status != MergeJobMerged {
		t.Fatalf("job=%+v ok=%v", job, ok)
	}
	mu.Lock()
	defer mu.Unlock()
	if !merged {
		t.Fatal("PR with zero checks never reached merge")
	}
}

func TestStartMergeWaitsWhenChecksLookupFails(t *testing.T) {
	b, _ := mergeJobBot(t)
	var mu sync.Mutex
	merged := false
	b.SetGHRunner(func(ctx context.Context, dir, name string, args ...string) ([]byte, error) {
		joined := strings.Join(args, " ")
		mu.Lock()
		defer mu.Unlock()
		if strings.Contains(joined, "pr view") {
			return []byte(`{"number":10,"url":"https://github.com/acme/app/pull/10","title":"Lookup","state":"OPEN","isDraft":false,"headRefOid":"abc","headRefName":"feat","baseRefName":"main"}`), nil
		}
		if strings.Contains(joined, "pr checks") {
			return nil, errors.New("gh pr checks: GraphQL: API rate limit already exceeded")
		}
		if strings.Contains(joined, "/merge") {
			merged = true
			return []byte(`{"merged":true,"message":"ok"}`), nil
		}
		return nil, nil
	})
	if _, err := b.StartMerge(StartMergeOpts{
		Project: "app", Owner: "acme", Repo: "app", Number: 10, Method: ghpr.MergeSquash,
		Actor: Actor{ID: "u1", DisplayName: "Ada"},
	}); err != nil {
		t.Fatal(err)
	}
	time.Sleep(80 * time.Millisecond)
	mu.Lock()
	if merged {
		mu.Unlock()
		t.Fatal("merged while the checks lookup was failing")
	}
	mu.Unlock()
	job, ok := b.MergeJobFor("acme", "app", 10)
	if !ok || job.Status != MergeJobWaitingChecks {
		t.Fatalf("job=%+v ok=%v", job, ok)
	}
}

func TestStartMergeWaitsForPendingChecks(t *testing.T) {
	b, run := mergeJobBot(t)
	var mu sync.Mutex
	pending := true
	merged := false
	b.SetGHRunner(func(ctx context.Context, dir, name string, args ...string) ([]byte, error) {
		joined := strings.Join(args, " ")
		mu.Lock()
		defer mu.Unlock()
		if strings.Contains(joined, "pr view") {
			return []byte(`{"number":4,"url":"https://github.com/acme/app/pull/4","title":"Wait","state":"OPEN","isDraft":false,"headRefOid":"abc","headRefName":"feat","baseRefName":"main"}`), nil
		}
		if strings.Contains(joined, "pr checks") {
			if pending {
				return []byte(`[{"name":"ci","state":"PENDING","bucket":"pending"}]`), nil
			}
			return []byte(`[{"name":"ci","state":"SUCCESS","bucket":"pass"}]`), nil
		}
		if strings.Contains(joined, "/merge") {
			merged = true
			return []byte(`{"merged":true,"message":"ok"}`), nil
		}
		return run(ctx, dir, name, args...)
	})
	if _, err := b.StartMerge(StartMergeOpts{
		Project: "app", Owner: "acme", Repo: "app", Number: 4, Method: ghpr.MergeSquash,
		Actor: Actor{ID: "u1", DisplayName: "Ada"},
	}); err != nil {
		t.Fatal(err)
	}
	time.Sleep(80 * time.Millisecond)
	mu.Lock()
	if merged {
		mu.Unlock()
		t.Fatal("merged while checks were pending")
	}
	pending = false
	mu.Unlock()
	job, ok := WaitMergeJobForTest(b, "acme", "app", 4, 2*time.Second)
	if !ok || job.Status != MergeJobMerged {
		t.Fatalf("job=%+v ok=%v", job, ok)
	}
}

func TestStartMergeFixesFailingChecksThenMerges(t *testing.T) {
	b, _ := mergeJobBot(t)
	var mu sync.Mutex
	failing := true
	fixed := 0
	SetMergeFixHooksForTest(b, func(MergeJob) (string, error) {
		mu.Lock()
		fixed++
		failing = false
		mu.Unlock()
		return "w_ci", nil
	}, nil)
	b.SetGHRunner(func(ctx context.Context, dir, name string, args ...string) ([]byte, error) {
		joined := strings.Join(args, " ")
		mu.Lock()
		defer mu.Unlock()
		if strings.Contains(joined, "pr view") {
			return []byte(`{"number":5,"url":"https://github.com/acme/app/pull/5","title":"CI","state":"OPEN","isDraft":false,"headRefOid":"abc","headRefName":"feat","baseRefName":"main"}`), nil
		}
		if strings.Contains(joined, "pr checks") {
			if failing {
				return []byte(`[{"name":"ci","state":"FAILURE","bucket":"fail"}]`), nil
			}
			return []byte(`[{"name":"ci","state":"SUCCESS","bucket":"pass"}]`), nil
		}
		if strings.Contains(joined, "/merge") {
			return []byte(`{"merged":true,"message":"ok"}`), nil
		}
		return nil, nil
	})
	if _, err := b.StartMerge(StartMergeOpts{
		Project: "app", Owner: "acme", Repo: "app", Number: 5,
		Actor: Actor{ID: "u1"},
	}); err != nil {
		t.Fatal(err)
	}
	job, ok := WaitMergeJobForTest(b, "acme", "app", 5, 2*time.Second)
	if !ok || job.Status != MergeJobMerged {
		t.Fatalf("job=%+v ok=%v", job, ok)
	}
	mu.Lock()
	defer mu.Unlock()
	if fixed == 0 {
		t.Fatal("failing checks did not start a fix session")
	}
}

func TestPRMergedNotifiesProjectChannelOnce(t *testing.T) {
	b, _ := mergeJobBot(t)
	var mu sync.Mutex
	var msgs []string
	SetProjectSendHookForTest(b, func(project, content string) error {
		mu.Lock()
		msgs = append(msgs, project+"|"+content)
		mu.Unlock()
		return nil
	})
	b.notePRMerged("app", "acme", "app", 8, "Ship it", "https://github.com/acme/app/pull/8")
	b.notePRMerged("app", "acme", "app", 8, "Ship it", "https://github.com/acme/app/pull/8")
	b.ApplyPRTerminalState("acme", "app", 8, "MERGED")
	mu.Lock()
	defer mu.Unlock()
	if len(msgs) != 1 {
		t.Fatalf("msgs=%v", msgs)
	}
	if !strings.Contains(msgs[0], "Merged acme/app#8") || !strings.Contains(msgs[0], "Ship it") {
		t.Fatalf("msg=%q", msgs[0])
	}
}

func TestStartMergeCreatesCISessionThenMerges(t *testing.T) {
	b, _ := mergeSessionBot(t)
	var mu sync.Mutex
	failing := true
	b.SetGHRunner(func(ctx context.Context, dir, name string, args ...string) ([]byte, error) {
		joined := strings.Join(args, " ")
		mu.Lock()
		defer mu.Unlock()
		if strings.Contains(joined, "pr view") {
			return []byte(`{"number":6,"url":"https://github.com/acme/app/pull/6","title":"CI","state":"OPEN","isDraft":false,"headRefOid":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","headRefName":"feat","baseRefName":"main"}`), nil
		}
		if strings.Contains(joined, "pr checks") {
			if failing {
				return []byte(`[{"name":"ci","state":"FAILURE","bucket":"fail"}]`), nil
			}
			return []byte(`[{"name":"ci","state":"SUCCESS","bucket":"pass"}]`), nil
		}
		if strings.Contains(joined, "/merge") {
			return []byte(`{"merged":true,"message":"ok"}`), nil
		}
		return nil, nil
	})
	if _, err := b.StartMerge(StartMergeOpts{
		Project: "app", Owner: "acme", Repo: "app", Number: 6,
		Actor: Actor{ID: "u1", DisplayName: "Ada"},
	}); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(20 * time.Second)
	var created string
	for time.Now().Before(deadline) {
		for _, listed := range b.sessions.List() {
			if strings.Contains(listed.Goal, "CI acme/app#6") || strings.Contains(listed.Goal, "acme/app#6") {
				created = listed.ThreadID
				break
			}
		}
		if created != "" {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	if created == "" {
		t.Fatal("failing checks did not create a session")
	}
	mu.Lock()
	failing = false
	mu.Unlock()
	job, ok := WaitMergeJobForTest(b, "acme", "app", 6, 20*time.Second)
	if !ok || job.Status != MergeJobMerged {
		t.Fatalf("job=%+v ok=%v", job, ok)
	}
}

func TestStartMergeFixesConflictThenMerges(t *testing.T) {
	b, repo := mergeSessionBot(t)
	head := gitOutTrim(t, repo, "rev-parse", "HEAD")
	base := head
	if err := b.sessions.Set("merge-pr", sessionstore.Entry{
		Project: "app",
		PRs: []sessionstore.TrackedPR{{
			URL: "https://github.com/acme/app/pull/7", Number: 7, State: "OPEN",
			Owner: "acme", Repo: "app", HeadSHA: head, BaseSHA: base, BaseRef: "main",
			HeadRef: "feat", Checks: "✓ 1",
		}},
	}); err != nil {
		t.Fatal(err)
	}
	if !b.RememberMergeStatus("acme", "app", 7, ghpr.MergeStatus{
		HeadSHA: head, BaseTip: base, Mergeable: "CONFLICTING", MergeStateStatus: "DIRTY",
	}, head, base) {
		t.Fatal("remember dirty")
	}
	b.SetGHRunner(func(ctx context.Context, dir, name string, args ...string) ([]byte, error) {
		joined := strings.Join(args, " ")
		if strings.Contains(joined, "pr view") {
			return []byte(`{"number":7,"url":"https://github.com/acme/app/pull/7","title":"Conflict","state":"OPEN","isDraft":false,"headRefOid":"` + head + `","headRefName":"feat","baseRefName":"main","baseRefOid":"` + base + `"}`), nil
		}
		if strings.Contains(joined, "pr checks") {
			return []byte(`[{"name":"ci","state":"SUCCESS","bucket":"pass"}]`), nil
		}
		if strings.Contains(joined, "/merge") {
			return []byte(`{"merged":true,"message":"ok"}`), nil
		}
		return nil, nil
	})
	if _, err := b.StartMerge(StartMergeOpts{
		Project: "app", Owner: "acme", Repo: "app", Number: 7,
		Actor: Actor{ID: "u1", DisplayName: "Ada"},
	}); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(3 * time.Second)
	var created string
	for time.Now().Before(deadline) {
		for _, listed := range b.sessions.List() {
			if strings.Contains(listed.Goal, "Resolve conflicts acme/app#7") {
				created = listed.ThreadID
				break
			}
		}
		if created != "" {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	if created == "" {
		t.Fatal("conflict did not create a resolve session")
	}
	if !b.RememberMergeStatus("acme", "app", 7, ghpr.MergeStatus{
		HeadSHA: head, BaseTip: base, Mergeable: "MERGEABLE", MergeStateStatus: "CLEAN",
	}, head, base) {
		t.Fatal("remember clean")
	}
	job, ok := WaitMergeJobForTest(b, "acme", "app", 7, 3*time.Second)
	if !ok || job.Status != MergeJobMerged {
		t.Fatalf("job=%+v ok=%v", job, ok)
	}
}

func TestApplyPRTerminalStateNotifiesProjectChannel(t *testing.T) {
	b, _ := mergeJobBot(t)
	if err := b.sessions.Set("th-merge", sessionstore.Entry{
		Project: "app",
		PRs: []sessionstore.TrackedPR{{
			URL: "https://github.com/acme/app/pull/11", Number: 11, State: "OPEN",
			Owner: "acme", Repo: "app", Title: "Land it",
		}},
	}); err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	var msgs []string
	SetProjectSendHookForTest(b, func(project, content string) error {
		mu.Lock()
		msgs = append(msgs, project+"|"+content)
		mu.Unlock()
		return nil
	})
	b.ApplyPRTerminalState("acme", "app", 11, "MERGED")
	mu.Lock()
	defer mu.Unlock()
	if len(msgs) != 1 || !strings.Contains(msgs[0], "Merged acme/app#11") {
		t.Fatalf("msgs=%v", msgs)
	}
}

func TestNotePRMergedRetriesAfterSendFailure(t *testing.T) {
	b, _ := mergeJobBot(t)
	var mu sync.Mutex
	fail := true
	var msgs []string
	SetProjectSendHookForTest(b, func(project, content string) error {
		mu.Lock()
		defer mu.Unlock()
		if fail {
			return errors.New("discord down")
		}
		msgs = append(msgs, content)
		return nil
	})
	b.notePRMerged("app", "acme", "app", 12, "Retry", "")
	mu.Lock()
	fail = false
	mu.Unlock()
	b.notePRMerged("app", "acme", "app", 12, "Retry", "")
	b.notePRMerged("app", "acme", "app", 12, "Retry", "")
	mu.Lock()
	defer mu.Unlock()
	if len(msgs) != 1 {
		t.Fatalf("msgs=%v", msgs)
	}
}

func TestHistoricalMergedPRDoesNotNotifyOnSeed(t *testing.T) {
	dir := t.TempDir()
	cfg := &config.Config{
		Model:      "grok-4.5",
		Projects:   config.PathProjects(map[string]string{"app": dir}),
		Channels:   map[string]string{"chan-app": "app"},
		DataDir:    filepath.Join(dir, "data"),
		ConfigPath: filepath.Join(dir, "config.json"),
		GrokBin:    "grok",
		TimeoutMs:  1000,
	}
	store, err := sessionstore.New(cfg.DataDir)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Set("old", sessionstore.Entry{
		Project: "app",
		PRs: []sessionstore.TrackedPR{{
			URL: "https://github.com/acme/app/pull/3", Number: 3, State: "MERGED",
			Owner: "acme", Repo: "app", Title: "Old",
		}},
	}); err != nil {
		t.Fatal(err)
	}
	hist, err := history.New(cfg.DataDir)
	if err != nil {
		t.Fatal(err)
	}
	b := New(cfg, store, hist)
	drainBotOnCleanup(t, b)
	var mu sync.Mutex
	var msgs []string
	SetProjectSendHookForTest(b, func(project, content string) error {
		mu.Lock()
		msgs = append(msgs, content)
		mu.Unlock()
		return nil
	})
	b.notePRMerged("app", "acme", "app", 3, "Old", "")
	mu.Lock()
	defer mu.Unlock()
	if len(msgs) != 0 {
		t.Fatalf("historical merge notified: %v", msgs)
	}
}

func mergeJobBot(t *testing.T) (*Bot, ghpr.Runner) {
	t.Helper()
	dir := t.TempDir()
	cfg := &config.Config{
		Model:      "grok-4.5",
		Projects:   config.PathProjects(map[string]string{"app": dir}),
		Channels:   map[string]string{"chan-app": "app"},
		DataDir:    dir + "/data",
		ConfigPath: dir + "/config.json",
		GrokBin:    "grok",
		TimeoutMs:  1000,
	}
	store, err := sessionstore.New(cfg.DataDir)
	if err != nil {
		t.Fatal(err)
	}
	hist, err := history.New(cfg.DataDir)
	if err != nil {
		t.Fatal(err)
	}
	b := New(cfg, store, hist)
	drainBotOnCleanup(t, b)
	SetMergeJobTickForTest(b, 15*time.Millisecond)
	return b, b.ghRun()
}

func mergeSessionBot(t *testing.T) (*Bot, string) {
	t.Helper()
	dir := t.TempDir()
	repo := filepath.Join(dir, "repo")
	if err := os.MkdirAll(repo, 0o755); err != nil {
		t.Fatal(err)
	}
	initGitRepo(t, repo)
	cfg := &config.Config{
		Model:                "grok-4.5",
		GrokBin:              writeFakeGrok(t),
		ClaudeBin:            writeFakeClaude(t),
		Projects:             config.PathProjects(map[string]string{"app": repo}),
		Channels:             map[string]string{"chan-app": "app"},
		DataDir:              filepath.Join(dir, "data"),
		ConfigPath:           filepath.Join(dir, "config.json"),
		WorktreeIsolation:    new(true),
		SummarizeThreadTitle: new(false),
		MaxTurns:             5,
		TimeoutMs:            5000,
		Yolo:                 new(true),
	}
	store, err := sessionstore.New(cfg.DataDir)
	if err != nil {
		t.Fatal(err)
	}
	hist, err := history.New(cfg.DataDir)
	if err != nil {
		t.Fatal(err)
	}
	b := New(cfg, store, hist)
	drainBotOnCleanup(t, b)
	t.Cleanup(func() { WaitIdleForTest(b, 5*time.Second) })
	SetMergeJobTickForTest(b, 15*time.Millisecond)
	return b, repo
}
