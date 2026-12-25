package bot

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/acoshift/grokwork/internal/config"
	"github.com/acoshift/grokwork/internal/history"
	"github.com/acoshift/grokwork/internal/sessionstore"
)

// A run that ends before its CLI starts must leave a turn: without one, a caller
// takes the run before it for the result.
func TestFailedStartLeavesTurn(t *testing.T) {
	for _, tc := range []struct {
		name   string
		setup  func(cfg *config.Config, store *sessionstore.Store, item *taskItem)
		stop   bool
		status string
		want   string
	}{
		{name: "worktree", status: "error", want: "Could not start the run: "},
		{name: "stopped", stop: true, status: "cancelled", want: "Could not start the run: "},
		{name: "no model", status: "error", want: "Could not start the run: ", setup: func(cfg *config.Config, _ *sessionstore.Store, _ *taskItem) { cfg.Model = "" }},
		{name: "closed case", status: "error", want: "case is closed", setup: func(_ *config.Config, store *sessionstore.Store, _ *taskItem) {
			if err := store.Set("w_x", sessionstore.Entry{Project: "app", Mode: ModeCase, Phase: sessionstore.PhaseClosed}); err != nil {
				t.Fatal(err)
			}
		}},
		{name: "lost files", status: "error", want: "attached files were lost", setup: func(cfg *config.Config, _ *sessionstore.Store, item *taskItem) {
			cfg.WorktreeIsolation = new(false)
			item.attachmentPaths = []string{"/nowhere/file.txt"}
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			initGitRepo(t, dir)
			cfg := &config.Config{
				Model: "grok-4.5", GrokBin: "false", DataDir: t.TempDir(),
				Projects: config.PathProjects(map[string]string{"app": dir}), WorktreeIsolation: new(true),
			}
			// A file where the worktrees go, so none can be made.
			if err := os.WriteFile(filepath.Join(cfg.DataDir, "worktrees"), nil, 0o600); err != nil {
				t.Fatal(err)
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
			item := taskItem{
				threadID: "w_x", proj: projectRef{Name: "app", Cwd: dir}, actor: Actor{ID: "1", DisplayName: "Ann"},
				parsed: Parsed{Kind: KindTask, Prompt: "do it"},
			}
			if tc.setup != nil {
				tc.setup(cfg, store, &item)
			}
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			if tc.stop {
				cancel()
			}
			if got := b.executeTask(ctx, item, &runJob{cancel: cancel, start: time.Now(), project: "app"}); got != outcomeError {
				t.Fatalf("outcome = %v", got)
			}
			th, err := hist.Get("w_x")
			if err != nil || len(th.Turns) != 1 {
				t.Fatalf("turns = %v, %v", th.Turns, err)
			}
			turn := th.Turns[0]
			if turn.Status != tc.status || !strings.Contains(turn.Error, tc.want) || turn.Prompt != "do it" || turn.UserID != "1" || turn.Usage != nil || turn.Agent != "" {
				t.Errorf("turn = %+v", turn)
			}
			if strings.Contains(turn.Error, dir) || strings.Contains(turn.Error, cfg.DataDir) {
				t.Errorf("error names a local path: %s", turn.Error)
			}
		})
	}
}
