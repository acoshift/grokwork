package bot

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/acoshift/grokwork/internal/config"
	"github.com/acoshift/grokwork/internal/projfiles"
	"github.com/acoshift/grokwork/internal/sessionstore"
	"github.com/acoshift/grokwork/internal/timeline"
)

// addShop is a project grokwork made, with a spec folder and one repository.
func addShop(t *testing.T, b *Bot) (root, api string) {
	t.Helper()
	root = filepath.Join(b.cfg.ReposRoot(), "shop")
	api = filepath.Join(root, "api")
	if err := os.MkdirAll(filepath.Join(root, "design-spec"), 0o755); err != nil {
		t.Fatal(err)
	}
	from, _ := checkoutBehindRemote(t)
	if err := os.Rename(from, api); err != nil {
		t.Fatal(err)
	}
	b.cfg.Projects["shop"] = config.ProjectConfig{Path: root, AllowedUserIDs: []string{"u"}}
	return root, api
}

func TestRunGetsProjectFolder(t *testing.T) {
	b, _ := testFixBot(t)
	b.cfg.WorktreeIsolation = new(true)
	root, _ := addShop(t, b)
	if err := os.WriteFile(filepath.Join(root, "AGENTS.md"), []byte("rules"), 0o644); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	bin := filepath.Join(dir, "grok")
	script := `#!/bin/sh
echo "$@" > '` + dir + `/args'
pwd > '` + dir + `/cwd'
while [ $# -gt 0 ]; do [ "$1" = --prompt-file ] && cat "$2" > '` + dir + `/prompt'; shift; done
echo new > '` + root + `/design-spec/home.md'
echo '{"type":"text","data":"ok"}'
echo '{"type":"end","sessionId":"s1","stopReason":"EndTurn","num_turns":1}'
`
	if err := os.WriteFile(bin, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	b.cfg.GrokBin = bin
	res, err := b.StartWebTask(StartWebTaskOpts{Project: "shop", Prompt: "write the spec", Actor: Actor{ID: "u"}})
	if err != nil {
		t.Fatal(err)
	}
	var card CompletionCardInput
	for range 400 {
		evs, _ := b.Events().Read(res.ThreadID)
		for _, ev := range evs {
			if ev.Kind == timeline.KindCompletion {
				if err := ev.DecodeData(&card); err != nil {
					t.Fatal(err)
				}
			}
		}
		if card.Status != "" {
			break
		}
		time.Sleep(25 * time.Millisecond)
	}
	if !slices.Equal(card.ProjectFiles, []string{"design-spec/home.md"}) || card.ProjectFilesShared {
		t.Fatalf("card=%+v", card)
	}
	if text := FormatCompletionCard(card); !strings.Contains(text, "design-spec/home.md") || strings.Contains(text, root) {
		t.Fatalf("card text=%q", text)
	}
	read := func(name string) string {
		raw, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			t.Fatal(err)
		}
		return string(raw)
	}
	if args := read("args"); !strings.Contains(args, "--add-dir "+root) {
		t.Fatalf("args=%q", args)
	}
	if cwd := read("cwd"); !strings.Contains(cwd, res.ThreadID) {
		t.Fatalf("cwd=%q, want the session's worktree", cwd)
	}
	prompt := read("prompt")
	for _, want := range []string{root, "design-spec/", "Read its AGENTS.md first", "Repositories there: api", "You may change project files"} {
		if !strings.Contains(prompt, want) {
			t.Errorf("prompt has no %q:\n%s", want, prompt)
		}
	}
	list, err := b.ProjectFiles().History(t.Context(), root, 10, res.ThreadID, "")
	if err != nil || len(list) != 1 || list[0].Kind != projfiles.KindRun || list[0].Actor != "u" {
		t.Fatalf("history=%+v %v", list, err)
	}
}

func TestProjectFilesPerRun(t *testing.T) {
	b, _ := testFixBot(t)
	root, _ := addShop(t, b)
	if err := b.sessions.Set("review", sessionstore.Entry{Project: "shop", SessionKind: sessionstore.SessionKindPRReview}); err != nil {
		t.Fatal(err)
	}
	ship := RunPolicy{PrefixKind: "remote", AllowPR: true}
	for _, tt := range []struct {
		name, thread, project string
		pol                   RunPolicy
		read, write           bool
	}{
		{"ship", "x", "shop", ship, true, true},
		{"direct", "x", "shop", RunPolicy{PrefixKind: "remote", AllowDirectShip: true}, true, true},
		{"pr review", "review", "shop", ship, true, false},
		{"investigate", "x", "shop", RunPolicy{PrefixKind: "investigate"}, true, false},
		{"plan", "x", "shop", RunPolicy{PrefixKind: "plan"}, true, false},
		{"explain", "x", "shop", RunPolicy{Mode: ModeExplain, PrefixKind: "explain"}, false, false},
		{"chat", "x", "shop", RunPolicy{PrefixKind: "chat"}, false, false},
		{"folder of someone else", "x", "app", ship, false, false},
	} {
		f := b.projectFilesForRun(tt.thread, tt.project, tt.pol)
		if (f.root == root) != tt.read || f.write != tt.write {
			t.Errorf("%s: %+v", tt.name, f)
		}
		if may := strings.Contains(f.prompt(""), "You may change"); may != tt.write {
			t.Errorf("%s: prompt=%q", tt.name, f.prompt(""))
		}
	}
}

// A session that starts in the middle records the first one's changes, and both
// cards must still name them.
func TestOverlappingRunsNameTheirFiles(t *testing.T) {
	b, _ := testFixBot(t)
	root, _ := addShop(t, b)
	put := func(name string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(root, name), []byte(name), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	put("before.md")
	f := runProjectFiles{root: root, write: true}
	one := b.projectFilesRunStart("one", f)
	put("one.md")
	two := b.projectFilesRunStart("two", f)
	put("two.md")
	if got := b.projectFilesRunEnd("two", two, Actor{}); !slices.Equal(got.Paths, []string{"two.md"}) || !got.Shared {
		t.Errorf("two=%+v", got)
	}
	if got := b.projectFilesRunEnd("one", one, Actor{}); !slices.Equal(got.Paths, []string{"one.md", "two.md"}) || !got.Shared {
		t.Errorf("one=%+v", got)
	}
}

func TestEmptyProjectStartsNoSession(t *testing.T) {
	b, _ := testFixBot(t)
	root := filepath.Join(b.cfg.ReposRoot(), "empty")
	if err := os.MkdirAll(root, 0o755); err != nil {
		t.Fatal(err)
	}
	b.cfg.Projects["empty"] = config.ProjectConfig{Path: root}
	before := len(b.sessions.List())
	if _, err := b.StartWebTask(StartWebTaskOpts{Project: "empty", Prompt: "x", Actor: Actor{ID: "u"}}); !errors.Is(err, ErrNoProjectRepo) {
		t.Fatalf("err=%v", err)
	}
	if n := len(b.sessions.List()); n != before {
		t.Fatalf("left %d sessions", n-before)
	}
	if err := b.sessions.Set("chat", sessionstore.Entry{Project: "empty", SessionKind: sessionstore.SessionKindProjectAgent}); err != nil {
		t.Fatal(err)
	}
	if err := b.requireCanRun("chat", "empty"); err != nil {
		t.Fatalf("chat: %v", err)
	}
}

// A session stays in its repository when the project gets another one.
func TestSessionKeepsItsRepository(t *testing.T) {
	b, _ := testFixBot(t)
	root, api := addShop(t, b)
	if got, _ := b.cfg.ProjectPath("shop"); got != api {
		t.Fatalf("path=%q want %q", got, api)
	}
	if err := b.sessions.Set("s", sessionstore.Entry{Project: "shop"}); err != nil {
		t.Fatal(err)
	}
	b.sessionProject("s", projectRef{Name: "shop", Cwd: api})
	from, _ := checkoutBehindRemote(t)
	if err := os.Rename(from, filepath.Join(root, "ui")); err != nil {
		t.Fatal(err)
	}
	now, _ := b.cfg.ProjectPath("shop")
	if now != root {
		t.Fatalf("path=%q want the folder", now)
	}
	if got := b.sessionProject("s", projectRef{Name: "shop", Cwd: now}); got.Cwd != api {
		t.Fatalf("moved to %q", got.Cwd)
	}
}
