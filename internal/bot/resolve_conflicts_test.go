package bot

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/acoshift/grokwork/internal/config"
	"github.com/acoshift/grokwork/internal/gitworktree"
	"github.com/acoshift/grokwork/internal/history"
	"github.com/acoshift/grokwork/internal/sessionstore"
)

func TestBuildResolveConflictsPrompt(t *testing.T) {
	p := BuildResolveConflictsPrompt(ResolveConflictsOpts{
		Actor:   Actor{DisplayName: "Ada"},
		Owner:   "acme",
		Repo:    "app",
		Number:  9,
		Title:   "Ship",
		HeadRef: "feat",
		BaseRef: "main",
		HeadSHA: "abc1234",
		Extra:   "keep the lockfile",
	})
	for _, want := range []string{
		"Resolve conflicts from web by Ada",
		"acme/app#9",
		"Head branch: feat",
		"Base branch: main",
		"git merge origin/main",
		"git checkout --detach origin/feat",
		"git push origin HEAD:refs/heads/feat",
		"Do not rebase",
		"Do not force-push",
		"Do not merge the pull request",
		"keep the lockfile",
	} {
		if !strings.Contains(p, want) {
			t.Errorf("missing %q\n%s", want, p)
		}
	}
	if strings.Contains(p, "git push --force") || strings.Contains(p, "git push -f ") {
		t.Fatalf("prompt must not instruct a force-push\n%s", p)
	}

	plain := BuildResolveConflictsPrompt(ResolveConflictsOpts{
		Owner: "acme", Repo: "app", Number: 9, HeadRef: "feat", BaseRef: "main",
	})
	if strings.Contains(plain, "Additional instructions") {
		t.Fatal("empty extra must not add a heading")
	}

	unsafe := BuildResolveConflictsPrompt(ResolveConflictsOpts{
		Owner: "acme", Repo: "app", Number: 9, HeadRef: "feat;touch /tmp/x", BaseRef: "main",
	})
	if strings.Contains(unsafe, "feat;touch") || strings.Contains(unsafe, "git checkout --detach") {
		t.Fatalf("unsafe head leaked into a command\n%s", unsafe)
	}
	if !strings.Contains(unsafe, "gh pr view 9") {
		t.Fatalf("unsafe head should fall back to gh\n%s", unsafe)
	}
}

func TestStartResolveConflictsAdoptsHead(t *testing.T) {
	b, repo := resolveConflictsBot(t)
	primary := gitOutTrim(t, repo, "rev-parse", "--abbrev-ref", "HEAD")
	runGitIn(t, repo, "checkout", "-b", "feat-x")
	if err := os.WriteFile(filepath.Join(repo, "pr.txt"), []byte("on-pr\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGitIn(t, repo, "add", "pr.txt")
	runGitIn(t, repo, "commit", "-m", "pr")
	runGitIn(t, repo, "checkout", primary)

	res, err := b.StartResolveConflicts(ResolveConflictsOpts{
		Project: "app", Actor: Actor{ID: "u1", DisplayName: "Ada"},
		Owner: "acme", Repo: "app", Number: 12, Title: "Conflict",
		HeadRef: "feat-x", BaseRef: primary, State: "OPEN",
	})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(res.ThreadID, "w_") {
		t.Fatalf("thread=%q", res.ThreadID)
	}
	WaitIdleForTest(b, 5*time.Second)

	e, ok := b.sessions.Get(res.ThreadID)
	if !ok {
		t.Fatal("missing session")
	}
	if e.WorktreeBranch != "feat-x" {
		t.Fatalf("branch=%q want feat-x", e.WorktreeBranch)
	}
	if gitworktree.IsManagedBranch(e.WorktreeBranch) {
		t.Fatal("adopted head must not be a managed branch")
	}
	if len(e.PRs) != 1 || e.PRs[0].Number != 12 || e.PRs[0].HeadRef != "feat-x" {
		t.Fatalf("PRs=%+v", e.PRs)
	}
	if !strings.Contains(e.Goal, "Resolve conflicts acme/app#12") {
		t.Fatalf("goal=%q", e.Goal)
	}
	body, err := os.ReadFile(filepath.Join(e.Cwd, "pr.txt"))
	if err != nil || string(body) != "on-pr\n" {
		t.Fatalf("cwd=%q body=%q err=%v", e.Cwd, body, err)
	}
}

func TestStartResolveConflictsDoesNotAdoptManagedHead(t *testing.T) {
	b, repo := resolveConflictsBot(t)
	primary := gitOutTrim(t, repo, "rev-parse", "--abbrev-ref", "HEAD")
	runGitIn(t, repo, "checkout", "-b", "grokwork/old")
	runGitIn(t, repo, "commit", "--allow-empty", "-m", "old")
	runGitIn(t, repo, "checkout", primary)

	res, err := b.StartResolveConflicts(ResolveConflictsOpts{
		Project: "app", Actor: Actor{ID: "u1", DisplayName: "Ada"},
		Owner: "acme", Repo: "app", Number: 4, HeadRef: "grokwork/old", BaseRef: primary,
	})
	if err != nil {
		t.Fatal(err)
	}
	WaitIdleForTest(b, 5*time.Second)
	e, ok := b.sessions.Get(res.ThreadID)
	if !ok {
		t.Fatal("missing session")
	}
	if e.WorktreeBranch == "grokwork/old" || !strings.HasPrefix(e.WorktreeBranch, gitworktree.WebBranchPrefix) {
		t.Fatalf("branch=%q", e.WorktreeBranch)
	}
	if !branchExists(t, repo, "grokwork/old") {
		t.Fatal("managed pull-request branch was deleted")
	}
}

func TestStartResolveConflictsAlwaysNew(t *testing.T) {
	b, _ := resolveConflictsBot(t)
	existing := sessionstore.Entry{Project: "app", Goal: "older"}
	existing.UpsertPR(sessionstore.TrackedPR{Owner: "acme", Repo: "app", Number: 9, State: "OPEN", HeadRef: "feat"})
	if err := b.sessions.Set("already", existing); err != nil {
		t.Fatal(err)
	}
	res, err := b.StartResolveConflicts(ResolveConflictsOpts{
		Project: "app", Actor: Actor{ID: "u1"},
		Owner: "acme", Repo: "app", Number: 9, HeadRef: "no-such", BaseRef: "main",
	})
	if err != nil {
		t.Fatal(err)
	}
	if res.ThreadID == "already" || !res.Created {
		t.Fatalf("reused %+v", res)
	}
	WaitIdleForTest(b, 5*time.Second)
}

func TestStartResolveConflictsRefusesPrimary(t *testing.T) {
	b, _ := resolveConflictsBot(t)
	_, err := b.StartResolveConflicts(ResolveConflictsOpts{
		Project: "app", Actor: Actor{ID: "u1"},
		Owner: "acme", Repo: "app", Number: 9, HeadRef: "main",
	})
	if err == nil || !strings.Contains(err.Error(), "protected") {
		t.Fatalf("err=%v", err)
	}
}

func resolveConflictsBot(t *testing.T) (*Bot, string) {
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
	return b, repo
}

func branchExists(t *testing.T, repo, name string) bool {
	t.Helper()
	cmd := exec.Command("git", "-C", repo, "rev-parse", "--verify", "--quiet", "refs/heads/"+name)
	return cmd.Run() == nil
}
