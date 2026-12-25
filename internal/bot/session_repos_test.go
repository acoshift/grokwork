package bot

import (
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/acoshift/grokwork/internal/agentapi"
	"github.com/acoshift/grokwork/internal/agentauth"
	"github.com/acoshift/grokwork/internal/agentmcp"
	"github.com/acoshift/grokwork/internal/gitworktree"
	"github.com/acoshift/grokwork/internal/grokrun"
	"github.com/acoshift/grokwork/internal/sessionstore"
)

// addShopWithUI is addShop with a second repository.
func addShopWithUI(t *testing.T, b *Bot) (root, api, ui string) {
	t.Helper()
	b.cfg.WorktreeIsolation = new(true)
	root, api = addShop(t, b)
	ui = filepath.Join(root, "ui")
	from, _ := checkoutBehindRemote(t)
	if err := os.Rename(from, ui); err != nil {
		t.Fatal(err)
	}
	return root, api, ui
}

func TestOpenSessionRepo(t *testing.T) {
	b, _ := testFixBot(t)
	_, _, ui := addShopWithUI(t, b)
	if err := b.sessions.Set("s1", sessionstore.Entry{Project: "shop"}); err != nil {
		t.Fatal(err)
	}
	// Two calls at once give one worktree.
	var wg sync.WaitGroup
	got := make([]sessionstore.SessionRepo, 4)
	for i := range got {
		wg.Go(func() {
			r, err := b.openSessionRepo(t.Context(), "s1", "shop", "UI")
			if err != nil {
				t.Error(err)
			}
			got[i] = r
		})
	}
	wg.Wait()
	first := got[0]
	for _, r := range got {
		if r != first {
			t.Fatalf("%+v and %+v", first, r)
		}
	}
	if first.Name != "ui" || first.MainCwd != ui || first.Branch != "grokwork/s1" || !gitworktree.IsRepo(first.Cwd) {
		t.Fatalf("%+v", first)
	}
	if head, tip := gitRev(t, first.Cwd, "HEAD"), gitRev(t, ui, "refs/remotes/origin/main"); head != tip {
		t.Fatalf("starts at %s, want the latest primary %s", head, tip)
	}
	if e, _ := b.sessions.Get("s1"); len(e.Repos) != 1 {
		t.Fatalf("repos=%+v", e.Repos)
	}
	// It must not look like a session of its own.
	if list, err := gitworktree.ListOnDisk(b.cfg.WorktreesRoot()); err != nil || len(list) != 0 {
		t.Fatalf("%+v %v", list, err)
	}
	for _, bad := range []string{"", "..", "../app", "app", ui, "design-spec"} {
		if _, err := b.openSessionRepo(t.Context(), "s1", "shop", bad); err == nil || strings.Contains(err.Error(), b.cfg.DataDir) {
			t.Errorf("%q: err=%v", bad, err)
		}
	}
	if _, err := b.openSessionRepo(t.Context(), "s1", "app", "ui"); err == nil {
		t.Error("opened through another project")
	}
}

// A session that started in one repository gets that worktree back for it.
func TestOpenSessionRepoItStartedIn(t *testing.T) {
	b, _ := testFixBot(t)
	_, api, _ := addShopWithUI(t, b)
	tree, err := gitworktree.EnsureWith(t.Context(), api, b.cfg.WorktreesRoot(), "shop", "s2", gitworktree.EnsureOpts{})
	if err != nil {
		t.Fatal(err)
	}
	if err := b.sessions.Set("s2", sessionstore.Entry{Project: "shop", Cwd: tree.Path, MainCwd: api, WorktreeBranch: tree.Branch}); err != nil {
		t.Fatal(err)
	}
	r, err := b.openSessionRepo(t.Context(), "s2", "shop", "api")
	if err != nil || r.Cwd != tree.Path {
		t.Fatalf("%+v %v", r, err)
	}
	if _, err := b.openSessionRepo(t.Context(), "s2", "shop", "ui"); err != nil {
		t.Fatal(err)
	}
	e, _ := b.sessions.Get("s2")
	if repos := e.WorkRepos(); len(repos) != 2 || repos[0].Name != "api" || repos[1].Name != "ui" {
		t.Fatalf("%+v", repos)
	}
}

// The tool reaches the bot with the token's own session and project, and only a
// run that ships in a project with something to open has it.
func TestRepoOpenTool(t *testing.T) {
	b, _ := testFixBot(t)
	addShopWithUI(t, b)
	if err := b.ensureAgentPlaneForTest(); err != nil {
		t.Fatal(err)
	}
	for id, kind := range map[string]string{"s1": "", "review": sessionstore.SessionKindPRReview} {
		if err := b.sessions.Set(id, sessionstore.Entry{Project: "shop", SessionKind: kind}); err != nil {
			t.Fatal(err)
		}
	}
	mint := func(thread, project string, caps agentauth.Caps) string {
		t.Helper()
		token, _, err := b.agent.Auth.Mint(thread, project, "u", "", caps, time.Hour)
		if err != nil {
			t.Fatal(err)
		}
		return token
	}
	args := map[string]any{"repo": "ui"}
	out, err := agentmcp.Call(t.Context(), b.agent.API, mint("s1", "shop", agentauth.DefaultShipCaps()), agentmcp.ToolRepoOpen, args)
	if r, ok := out.(agentapi.OpenedRepo); err != nil || !ok || r.Repo != "ui" || r.Base != "main" || r.Branch != "grokwork/s1" {
		t.Fatalf("%+v %v", out, err)
	}
	if _, err := agentmcp.Call(t.Context(), b.agent.API, mint("s1", "shop", agentauth.DefaultInvestigateCaps()), agentmcp.ToolRepoOpen, args); err == nil {
		t.Fatal("a read-only run opened a repository")
	}
	ship := RunPolicy{Mode: ModeFix, PrefixKind: "remote", AllowPR: true}
	for _, tt := range []struct {
		thread, project string
		want            bool
	}{{"s1", "shop", true}, {"review", "shop", false}, {"s1", "app", false}} {
		_, token, ok := b.prepareAgentMCP(tt.thread, tt.project, "u", grokrun.AgentClaude, ship)
		if !ok {
			t.Fatalf("%+v: no token", tt)
		}
		cred, err := b.agent.Auth.Verify(token)
		if err != nil || cred.Caps.RepoOpen != tt.want {
			t.Errorf("%+v: caps=%+v %v", tt, cred.Caps, err)
		}
	}
}

// A session in a project with several repositories starts in its own folder, and
// the next turn finds the repository that one opened, also when it went missing.
func TestSessionStartsInFolder(t *testing.T) {
	b, _ := testFixBot(t)
	root, api, _ := addShopWithUI(t, b)
	dir := t.TempDir()
	bin := filepath.Join(dir, "grok")
	script := `#!/bin/sh
pwd > '` + dir + `/cwd'
while [ $# -gt 0 ]; do [ "$1" = --prompt-file ] && cat "$2" > '` + dir + `/prompt'; shift; done
echo '{"type":"text","data":"ok"}'
echo '{"type":"end","sessionId":"s1","stopReason":"EndTurn","num_turns":1}'
`
	if err := os.WriteFile(bin, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	b.cfg.GrokBin = bin
	read := func(name string) string {
		raw, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			t.Fatal(err)
		}
		return strings.TrimSpace(string(raw))
	}
	wait := func(id string, turns int) sessionstore.Entry {
		t.Helper()
		for range 600 {
			if th, err := b.history.Get(id); err == nil && len(th.Turns) >= turns && !b.isThreadBusy(id) {
				e, _ := b.sessions.Get(id)
				return e
			}
			time.Sleep(25 * time.Millisecond)
		}
		t.Fatal("the run did not end")
		return sessionstore.Entry{}
	}
	res, err := b.StartWebTask(StartWebTaskOpts{Project: "shop", Prompt: "add a page", Actor: Actor{ID: "u"}})
	if err != nil {
		t.Fatal(err)
	}
	id := res.ThreadID
	e := wait(id, 1)
	if e.MainCwd != root || e.Cwd != "" || e.WorktreeBranch != "" || len(e.Repos) != 0 {
		t.Fatalf("entry=%+v", e)
	}
	cwd := read("cwd")
	if !strings.HasSuffix(cwd, filepath.Join("session-repos", "shop", id)) {
		t.Fatalf("cwd=%q", cwd)
	}
	prompt := read("prompt")
	for _, want := range []string{"- api: not open", "- ui: not open", "repo_open", "one pull request in each repository"} {
		if !strings.Contains(prompt, want) {
			t.Errorf("prompt has no %q:\n%s", want, prompt)
		}
	}
	if strings.Contains(prompt, "existing checkout of this session's pull-request branch") {
		t.Error("took the session folder for a borrowed checkout")
	}

	r, err := b.openSessionRepo(t.Context(), id, "shop", "ui")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll(r.Cwd); err != nil {
		t.Fatal(err)
	}
	if _, err := b.StartTask(StartTaskOpts{ThreadID: id, Proj: projectRef{Name: "shop", Cwd: root}, Prompt: "more", Kind: KindTask, Actor: Actor{ID: "u"}, Source: SourceWeb}); err != nil {
		t.Fatal(err)
	}
	e = wait(id, 2)
	if read("cwd") != cwd || len(e.Repos) != 1 || !gitworktree.IsRepo(r.Cwd) || !strings.Contains(read("prompt"), "- ui: open at "+r.Cwd) {
		t.Fatalf("cwd=%q entry=%+v prompt=%s", read("cwd"), e, read("prompt"))
	}

	// Without the tool it gets every repository.
	b.cfg.AgentMCP = new(false)
	res, err = b.StartWebTask(StartWebTaskOpts{Project: "shop", Prompt: "x", Actor: Actor{ID: "u"}})
	if err != nil {
		t.Fatal(err)
	}
	if e := wait(res.ThreadID, 1); len(e.Repos) != 2 || e.Repos[0].MainCwd != api {
		t.Fatalf("repos=%+v", e.Repos)
	}
}
