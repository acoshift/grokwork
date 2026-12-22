package bot

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/acoshift/grokwork/internal/config"
	"github.com/acoshift/grokwork/internal/ghpr"
	"github.com/acoshift/grokwork/internal/history"
	"github.com/acoshift/grokwork/internal/sessionstore"
)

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

func mergeJobBot(t *testing.T) (*Bot, ghpr.Runner) {
	t.Helper()
	dir := t.TempDir()
	cfg := &config.Config{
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
