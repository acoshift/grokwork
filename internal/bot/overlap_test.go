package bot

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/acoshift/grokwork/internal/ghpr"
	"github.com/acoshift/grokwork/internal/sessionstore"
)

// overlapRepo gives the bot's project a repository, and returns how to add a session
// with a worktree in it.
func overlapRepo(t *testing.T) (*Bot, func(id string, edit func(*sessionstore.Entry), files map[string]string) string) {
	t.Helper()
	b, proj := testAddressBot(t)
	git := func(dir string, args ...string) {
		t.Helper()
		runGit(t, dir, append([]string{"-c", "user.name=t", "-c", "user.email=t@example.com"}, args...)...)
	}
	git(proj, "init", "-q", "-b", "main")
	put := func(dir string, files map[string]string) {
		t.Helper()
		for name, text := range files {
			if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		git(dir, "add", ".")
		git(dir, "commit", "-qm", "change")
	}
	put(proj, map[string]string{"a.go": "1\n2\n3\n4\n5\n6\n7\n8\n9\n", "b.go": "b\n", "go.sum": "x\n"})
	return b, func(id string, edit func(*sessionstore.Entry), files map[string]string) string {
		t.Helper()
		dir := filepath.Join(t.TempDir(), id)
		git(proj, "worktree", "add", "-q", "-b", "grokwork/"+id, dir, "main")
		put(dir, files)
		e := sessionstore.Entry{Project: "app", Goal: "GOAL of " + id, Cwd: dir, MainCwd: proj, WorktreeBranch: "grokwork/" + id, UpdatedAt: time.Now().UTC().Format(time.RFC3339)}
		if edit != nil {
			edit(&e)
		}
		if err := b.sessions.Set(id, e); err != nil {
			t.Fatal(err)
		}
		return dir
	}
}

func openPR(n int, head string) []sessionstore.TrackedPR {
	return []sessionstore.TrackedPR{{Owner: "o", Repo: "r", Number: n, State: "OPEN", HeadRef: head, BaseRef: "main"}}
}

func TestOverlapsOfActiveSessions(t *testing.T) {
	b, session := overlapRepo(t)
	top, bottom := "X\n2\n3\n4\n5\n6\n7\n8\n9\n", "1\n2\n3\n4\n5\n6\n7\n8\nX\n"
	session("w_top", nil, map[string]string{"a.go": top, "go.sum": "mine\n"})
	session("w_same", func(e *sessionstore.Entry) {
		// Agents end their session when the pull request is open.
		e.Label, e.PRs = sessionstore.LabelDone, openPR(7, "grokwork/w_same")
	}, map[string]string{"a.go": "Y\n2\n3\n4\n5\n6\n7\n8\n9\n", "go.sum": "theirs\n"})
	dirty := session("w_bottom", nil, map[string]string{"a.go": bottom})
	session("w_else", nil, map[string]string{"b.go": "other\n"})
	// None of these is on its way to the main branch.
	session("w_done", func(e *sessionstore.Entry) { e.Label = sessionstore.LabelDone }, map[string]string{"a.go": top})
	session("w_idle", func(e *sessionstore.Entry) { e.UpdatedAt = "2026-01-01T00:00:00Z" }, map[string]string{"a.go": top})
	session("w_ask", func(e *sessionstore.Entry) { e.SessionKind = sessionstore.SessionKindPRAsk }, map[string]string{"a.go": top})
	// A session that fixes w_same's pull request works on the same change.
	session("w_fix", func(e *sessionstore.Entry) { e.PRs = openPR(7, "grokwork/w_same") }, map[string]string{"a.go": bottom})

	b.scanOverlaps(t.Context(), time.Now())
	find := func(id, other string) *Overlap {
		list := b.Overlaps(id)
		if i := slices.IndexFunc(list, func(o Overlap) bool { return o.ThreadID == other }); i >= 0 {
			return &list[i]
		}
		return nil
	}
	if o := b.Overlaps("w_top"); len(o) != 3 || o[0].ThreadID != "w_same" || o[0].State != OverlapConflict || !slices.Equal(o[0].Files, []string{"a.go"}) {
		t.Fatalf("w_top: %+v", o)
	}
	if o := find("w_top", "w_bottom"); o == nil || o.State != OverlapClean {
		t.Fatalf("different lines of one file: %+v", o)
	}
	if find("w_same", "w_fix") != nil || find("w_fix", "w_same") != nil || len(b.Overlaps("w_else")) != 0 || len(b.Overlaps("w_done")) != 0 {
		t.Fatalf("overlaps=%+v", b.overlaps)
	}

	// The next scan changes nothing, and reads an idle session only after a change.
	rev := b.OverlapRev()
	if err := os.WriteFile(filepath.Join(dirty, "a.go"), []byte(top), 0o600); err != nil {
		t.Fatal(err)
	}
	b.scanOverlaps(t.Context(), time.Now())
	if b.OverlapRev() != rev || find("w_top", "w_bottom").State != OverlapClean {
		t.Fatal("an idle session was read again")
	}
	if _, _, err := b.sessions.Patch("w_bottom", func(e *sessionstore.Entry) { e.UpdatedAt = time.Now().Add(time.Second).UTC().Format(time.RFC3339) }); err != nil {
		t.Fatal(err)
	}
	b.scanOverlaps(t.Context(), time.Now())
	if b.OverlapRev() == rev || find("w_top", "w_bottom").State != OverlapUnknown {
		t.Fatalf("uncommitted: %+v", find("w_top", "w_bottom"))
	}
}

func TestOverlapReadsAWorktreeAgainAfterAFailure(t *testing.T) {
	b, session := overlapRepo(t)
	dir := session("w_1", nil, map[string]string{"a.go": "one\n"})
	session("w_2", nil, map[string]string{"a.go": "two\n"})
	git := filepath.Join(dir, ".git")
	link, err := os.ReadFile(git)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(git, []byte("gitdir: /nowhere\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	b.scanOverlaps(t.Context(), now)
	if err := os.WriteFile(git, link, 0o600); err != nil {
		t.Fatal(err)
	}
	b.scanOverlaps(t.Context(), now.Add(overlapRetry+time.Minute))
	if len(b.Overlaps("w_1")) != 1 {
		t.Fatal("a failed read counts as no changes for good")
	}
}

func TestOverlapPrompt(t *testing.T) {
	b, session := overlapRepo(t)
	session("w_1", nil, map[string]string{"a.go": "one\n"})
	session("w_2", func(e *sessionstore.Entry) { e.PRs = openPR(9, "grokwork/w_2") }, map[string]string{"a.go": "two\n", "b.go": "two\n"})
	b.scanOverlaps(t.Context(), time.Now())
	ship := RunPolicy{PrefixKind: "remote"}
	got := b.overlapPromptBlock("w_1", "app", ship)
	for _, want := range []string{"- `a.go` in `grokwork/w_2` (PR #9), and you changed it too\n", "- `b.go` in `grokwork/w_2` (PR #9)\n"} {
		if !strings.Contains(got, want) {
			t.Errorf("no %q in:\n%s", want, got)
		}
	}
	// A title can be the text of an error, which strangers write.
	if strings.Contains(got, "GOAL") || strings.Contains(got, "w_1") || strings.Contains(got, os.TempDir()) {
		t.Errorf("block:\n%s", got)
	}
	if got := b.overlapPromptBlock("w_new", "app", ship); !strings.Contains(got, "`grokwork/w_1`, `grokwork/w_2`") && !strings.Contains(got, "`grokwork/w_2` (PR #9), `grokwork/w_1`") {
		t.Errorf("a new session is not told: %s", got)
	}
	for _, pol := range []RunPolicy{{PrefixKind: "investigate"}, {PrefixKind: "explain"}} {
		if got := b.overlapPromptBlock("w_1", "app", pol); got != "" {
			t.Errorf("%s: %s", pol.PrefixKind, got)
		}
	}
	if got := b.overlapPromptBlock("w_1", "other", ship); got != "" {
		t.Errorf("another project's files: %s", got)
	}
}

// The block has to reach the CLI, and not only exist.
func TestOverlapReachesTheAgent(t *testing.T) {
	b, session := overlapRepo(t)
	session("w_1", nil, map[string]string{"a.go": "one\n"})
	b.scanOverlaps(t.Context(), time.Now())
	saw := t.TempDir() // the title is a call of its own, so one file for each
	b.cfg.GrokBin = filepath.Join(t.TempDir(), "grok")
	script := "#!/bin/sh\nwhile [ $# -gt 0 ]; do [ \"$1\" = --prompt-file ] && cp \"$2\" '" + saw + "'/$$; shift; done\n" +
		`printf '%s\n' '{"type":"text","data":"ok"}' '{"type":"end","sessionId":"s","stopReason":"EndTurn"}'` + "\n"
	if err := os.WriteFile(b.cfg.GrokBin, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	res, err := b.StartWebTask(StartWebTaskOpts{Project: "app", Prompt: "do it", Mode: "fix", Actor: Actor{ID: "u1"}, WebNative: true})
	if err != nil {
		t.Fatal(err)
	}
	waitHistory(t, b, res.ThreadID, 1)
	files, err := filepath.Glob(filepath.Join(saw, "*"))
	if err != nil {
		t.Fatal(err)
	}
	if !slices.ContainsFunc(files, func(f string) bool {
		raw, err := os.ReadFile(f)
		return err == nil && strings.Contains(string(raw), "do it") && strings.Contains(string(raw), "- `a.go` in `grokwork/w_1`")
	}) {
		t.Fatalf("no prompt with the list in %q", files)
	}
}

func TestTodayListsConflicts(t *testing.T) {
	b, store := testBotSessions(t)
	now := time.Now().UTC()
	for n, x := range map[int]struct {
		state string
		edit  func(*sessionstore.TrackedPR)
	}{
		1: {"DIRTY", nil},
		2: {"CLEAN", nil},
		3: {"DIRTY", func(p *sessionstore.TrackedPR) { p.IsDraft = true }},
		4: {"DIRTY", func(p *sessionstore.TrackedPR) { p.State = "MERGED" }},
	} {
		pr := sessionstore.TrackedPR{Owner: "o", Repo: "r", Number: n, State: "OPEN", Checks: "✓ 1", HeadSHA: "h", BaseSHA: "b", CreatedAt: now}
		if x.edit != nil {
			x.edit(&pr)
		}
		// Whoever started it, and also when its session is done.
		if err := store.Set("w_"+string(rune('0'+n)), sessionstore.Entry{Project: "app", OwnerID: "someone", Label: sessionstore.LabelDone, UpdatedAt: now.Format(time.RFC3339), PRs: []sessionstore.TrackedPR{pr}}); err != nil {
			t.Fatal(err)
		}
		b.RememberMergeStatus("o", "r", n, ghpr.MergeStatus{HeadSHA: "h", BaseTip: "b", MergeStateStatus: x.state}, "h", "b")
	}
	got := b.ListReadyToMerge("app", nil)
	if len(got.Conflicts) != 1 || got.Conflicts[0].Number != 1 || got.ConflictsMatched != 1 || len(got.Rows) != 1 || got.Rows[0].Number != 2 || got.Matched != 1 {
		t.Fatalf("got=%+v", got)
	}
	if rows := b.ListShipBoard("app", "conflicts").Rows; len(rows) != 1 || rows[0].Number != 1 {
		t.Fatalf("rows=%+v", rows)
	}
	if got := b.ListReadyToMerge("", []string{"other"}); len(got.Conflicts)+got.ConflictsMatched != 0 {
		t.Fatalf("another project's: %+v", got)
	}
}
