package bot

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/acoshift/grokwork/internal/config"
	"github.com/acoshift/grokwork/internal/gitworktree"
	"github.com/acoshift/grokwork/internal/history"
	"github.com/acoshift/grokwork/internal/sessionstore"
)

func TestTrackedPRToAdopt(t *testing.T) {
	t.Parallel()
	imported := sessionstore.Entry{
		Project:     "app",
		SessionKind: sessionstore.SessionKindImportedPR,
	}
	imported.UpsertPR(sessionstore.TrackedPR{
		Owner: "acme", Repo: "app", Number: 12, State: "OPEN", HeadRef: "feat-x",
		URL: "https://github.com/acme/app/pull/12",
	})
	pr, branch, ok := trackedPRToAdopt(imported, "")
	if !ok || branch != "feat-x" || pr.Number != 12 {
		t.Fatalf("imported: ok=%v branch=%q pr=%d", ok, branch, pr.Number)
	}

	// Kind already cleared after first run; WorktreeBranch is the adopted head.
	cleared := imported
	cleared.SessionKind = ""
	cleared.WorktreeBranch = "feat-x"
	_, branch, ok = trackedPRToAdopt(cleared, "")
	if !ok || branch != "feat-x" {
		t.Fatalf("cleared kind: ok=%v branch=%q", ok, branch)
	}

	managed := imported
	managed.SessionKind = ""
	managed.WorktreeBranch = "grok/web/w_1"
	if _, _, ok := trackedPRToAdopt(managed, ""); ok {
		t.Fatal("managed worktree must not adopt")
	}

	review := imported
	review.SessionKind = sessionstore.SessionKindPRReview
	if _, _, ok := trackedPRToAdopt(review, ""); ok {
		t.Fatal("PR review must not adopt")
	}

	primaryHead := imported
	primaryHead.PRs[0].HeadRef = "main"
	if _, _, ok := trackedPRToAdopt(primaryHead, ""); ok {
		t.Fatal("primary head must not adopt")
	}

	none := sessionstore.Entry{Project: "app"}
	if _, _, ok := trackedPRToAdopt(none, ""); ok {
		t.Fatal("no PR must not adopt")
	}
}

func TestExistingPRForPrompt(t *testing.T) {
	t.Parallel()
	e := sessionstore.Entry{Project: "app"}
	e.UpsertPR(sessionstore.TrackedPR{Owner: "acme", Repo: "app", Number: 9, State: "OPEN"})
	pr, ok := existingPRForPrompt(e)
	if !ok || pr.Number != 9 {
		t.Fatalf("%v %+v", ok, pr)
	}
	e.SessionKind = sessionstore.SessionKindPRReview
	if _, ok := existingPRForPrompt(e); ok {
		t.Fatal("review units do not continue-PR")
	}
	if openPRsForPrompt(e) != nil {
		t.Fatal("review units have no prompt PRs")
	}

	several := sessionstore.Entry{Project: "app"}
	several.UpsertPR(sessionstore.TrackedPR{Owner: "acme", Repo: "app", Number: 9, State: "OPEN"})
	several.UpsertPR(sessionstore.TrackedPR{Owner: "acme", Repo: "app", Number: 10, State: "OPEN"})
	if _, ok := existingPRForPrompt(several); ok {
		t.Fatal("several open PRs are not a single continue target")
	}
	if got := openPRsForPrompt(several); len(got) != 2 {
		t.Fatalf("open PRs=%d want 2", len(got))
	}
}

func TestResolveRunCwdAdoptsImportedPRHead(t *testing.T) {
	dir := t.TempDir()
	proj := filepath.Join(dir, "proj")
	if err := os.MkdirAll(proj, 0o755); err != nil {
		t.Fatal(err)
	}
	initGitRepo(t, proj)
	primary := gitOutTrim(t, proj, "rev-parse", "--abbrev-ref", "HEAD")
	runGitIn(t, proj, "checkout", "-b", "feat-x")
	if err := os.WriteFile(filepath.Join(proj, "pr.txt"), []byte("imported\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGitIn(t, proj, "add", "pr.txt")
	runGitIn(t, proj, "commit", "-m", "pr")
	runGitIn(t, proj, "checkout", primary)

	cfg := &config.Config{
		Model:             "grok-4.5",
		GrokBin:           "false",
		Projects:          config.PathProjects(map[string]string{"app": proj}),
		Channels:          map[string]string{"ch1": "app"},
		DataDir:           filepath.Join(dir, "data"),
		ConfigPath:        filepath.Join(dir, "config.json"),
		WorktreeIsolation: new(true),
		MaxTurns:          5,
		TimeoutMs:         5000,
		Yolo:              new(true),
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
	unit := gitworktree.NewWebUnitID()
	e := sessionstore.Entry{
		Project:     "app",
		SessionKind: sessionstore.SessionKindImportedPR,
		Origin:      SourceWeb,
	}
	e.UpsertPR(sessionstore.TrackedPR{
		Owner: "acme", Repo: "app", Number: 12, State: "OPEN", HeadRef: "feat-x",
		URL: "https://github.com/acme/app/pull/12",
	})
	if err := store.Set(unit, e); err != nil {
		t.Fatal(err)
	}

	cwd, branch, err := b.resolveRunCwd(t.Context(), projectRef{Name: "app", Cwd: proj}, unit)
	if err != nil {
		t.Fatal(err)
	}
	if branch != "feat-x" {
		t.Fatalf("branch=%q want feat-x (not a managed grok/web/ branch)", branch)
	}
	if gitworktree.IsManagedBranch(branch) {
		t.Fatal("imported PR must not mint a managed branch")
	}
	body, err := os.ReadFile(filepath.Join(cwd, "pr.txt"))
	if err != nil || string(body) != "imported\n" {
		t.Fatalf("worktree not on PR head: %q err=%v", body, err)
	}
	got, ok := store.Get(unit)
	if !ok || got.WorktreeBranch != "feat-x" {
		t.Fatalf("session WorktreeBranch=%q", got.WorktreeBranch)
	}

	// After kind is cleared, a later turn still reuses the PR head.
	b.clearImportedPRKind(unit)
	cwd2, branch2, err := b.resolveRunCwd(t.Context(), projectRef{Name: "app", Cwd: proj}, unit)
	if err != nil {
		t.Fatal(err)
	}
	if branch2 != "feat-x" || cwd2 != cwd {
		t.Fatalf("reuse branch=%q cwd=%q", branch2, cwd2)
	}
}

func TestResolveRunCwdContinuesWhenPRBranchCheckedOut(t *testing.T) {
	dir := t.TempDir()
	parent := filepath.Join(dir, "proj")
	landing := filepath.Join(parent, "hah-landing")
	if err := os.MkdirAll(landing, 0o755); err != nil {
		t.Fatal(err)
	}
	initGitRepo(t, landing)
	runGitIn(t, landing, "checkout", "-b", "blog/author-mdx-format")

	cfg := &config.Config{
		Model:             "grok-4.5",
		GrokBin:           "false",
		Projects:          config.PathProjects(map[string]string{"healthathome": parent}),
		Channels:          map[string]string{"ch1": "healthathome"},
		DataDir:           filepath.Join(dir, "data"),
		ConfigPath:        filepath.Join(dir, "config.json"),
		WorktreeIsolation: new(true),
		MaxTurns:          5,
		TimeoutMs:         5000,
		Yolo:              new(true),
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
	unit := gitworktree.NewWebUnitID()
	e := sessionstore.Entry{
		Project:   "healthathome",
		SessionID: "sess-1",
		Cwd:       parent,
		MainCwd:   parent,
		Origin:    SourceWeb,
	}
	e.UpsertPR(sessionstore.TrackedPR{
		Owner: "healthathome", Repo: "hah-landing", Number: 75, State: "OPEN",
		HeadRef: "blog/author-mdx-format",
		URL:     "https://github.com/healthathome/hah-landing/pull/75",
	})
	if err := store.Set(unit, e); err != nil {
		t.Fatal(err)
	}

	cwd, branch, err := b.resolveRunCwd(t.Context(), projectRef{Name: "healthathome", Cwd: parent}, unit)
	if err != nil {
		t.Fatal(err)
	}
	if cwd != parent || branch != "" {
		t.Fatalf("cwd=%q branch=%q want project cwd and no worktree branch", cwd, branch)
	}
	wt := gitworktree.WorktreePath(cfg.WorktreesRoot(), "healthathome", unit)
	if _, statErr := os.Stat(wt); !os.IsNotExist(statErr) {
		t.Fatalf("worktree created at %s: %v", wt, statErr)
	}
	got, ok := store.Get(unit)
	if !ok || got.WorktreeBranch != "" || got.Cwd != parent {
		t.Fatalf("session stamped cwd=%q branch=%q", got.Cwd, got.WorktreeBranch)
	}

	// A later turn hits the same checkout and still continues.
	cwd2, branch2, err := b.resolveRunCwd(t.Context(), projectRef{Name: "healthathome", Cwd: parent}, unit)
	if err != nil {
		t.Fatal(err)
	}
	if cwd2 != parent || branch2 != "" {
		t.Fatalf("second turn cwd=%q branch=%q", cwd2, branch2)
	}
}

func TestResolveRunCwdMissingProjectCheckout(t *testing.T) {
	dir := t.TempDir()
	missing := filepath.Join(dir, "gone")
	cfg := &config.Config{
		Model:             "grok-4.5",
		GrokBin:           "false",
		Projects:          config.PathProjects(map[string]string{"healthathome": missing}),
		Channels:          map[string]string{"ch1": "healthathome"},
		DataDir:           filepath.Join(dir, "data"),
		ConfigPath:        filepath.Join(dir, "config.json"),
		WorktreeIsolation: new(true),
		MaxTurns:          5,
		TimeoutMs:         5000,
		Yolo:              new(true),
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
	cwd, branch, err := b.resolveRunCwd(t.Context(), projectRef{Name: "healthathome", Cwd: missing}, "w_missing")
	if err == nil || err.Error() != "project checkout for healthathome is missing" {
		t.Fatalf("err=%v", err)
	}
	if cwd != "" || branch != "" {
		t.Fatalf("cwd=%q branch=%q", cwd, branch)
	}
	if strings.Contains(err.Error(), missing) {
		t.Fatalf("error leaks path: %v", err)
	}
}

func TestResolveRunCwdContinuesInProjectCheckout(t *testing.T) {
	dir := t.TempDir()
	proj := filepath.Join(dir, "proj")
	if err := os.MkdirAll(proj, 0o755); err != nil {
		t.Fatal(err)
	}
	initGitRepo(t, proj)
	runGitIn(t, proj, "checkout", "-b", "feat-x")

	cfg := &config.Config{
		Model:             "grok-4.5",
		GrokBin:           "false",
		Projects:          config.PathProjects(map[string]string{"app": proj}),
		Channels:          map[string]string{"ch1": "app"},
		DataDir:           filepath.Join(dir, "data"),
		ConfigPath:        filepath.Join(dir, "config.json"),
		WorktreeIsolation: new(true),
		MaxTurns:          5,
		TimeoutMs:         5000,
		Yolo:              new(true),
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
	unit := gitworktree.NewWebUnitID()
	e := sessionstore.Entry{
		Project: "app", SessionID: "sess-1", Cwd: proj, MainCwd: proj, Origin: SourceWeb,
	}
	e.UpsertPR(sessionstore.TrackedPR{
		Owner: "acme", Repo: "app", Number: 4, State: "OPEN", HeadRef: "feat-x",
		URL: "https://github.com/acme/app/pull/4",
	})
	if err := store.Set(unit, e); err != nil {
		t.Fatal(err)
	}

	cwd, branch, err := b.resolveRunCwd(t.Context(), projectRef{Name: "app", Cwd: proj}, unit)
	if err != nil {
		t.Fatal(err)
	}
	if cwd != proj || branch != "" {
		t.Fatalf("cwd=%q branch=%q", cwd, branch)
	}
	if head := gitOutTrim(t, proj, "rev-parse", "--abbrev-ref", "HEAD"); head != "feat-x" {
		t.Fatalf("HEAD moved to %q", head)
	}
}

func TestResolveRunCwdContinuesInExistingCheckout(t *testing.T) {
	dir := t.TempDir()
	proj := filepath.Join(dir, "proj")
	if err := os.MkdirAll(proj, 0o755); err != nil {
		t.Fatal(err)
	}
	initGitRepo(t, proj)
	primary := gitOutTrim(t, proj, "rev-parse", "--abbrev-ref", "HEAD")
	runGitIn(t, proj, "checkout", "-b", "chore/bun-1.4.4-node-24.22.1")
	runGitIn(t, proj, "commit", "--allow-empty", "-m", "feat")
	runGitIn(t, proj, "checkout", primary)
	other := filepath.Join(dir, ".worktrees", "console-bun-node-deps")
	if err := os.MkdirAll(filepath.Dir(other), 0o755); err != nil {
		t.Fatal(err)
	}
	runGitIn(t, proj, "worktree", "add", other, "chore/bun-1.4.4-node-24.22.1")

	cfg := &config.Config{
		Model:             "grok-4.5",
		GrokBin:           "false",
		Projects:          config.PathProjects(map[string]string{"app": proj}),
		Channels:          map[string]string{"ch1": "app"},
		DataDir:           filepath.Join(dir, "data"),
		ConfigPath:        filepath.Join(dir, "config.json"),
		WorktreeIsolation: new(true),
		MaxTurns:          5,
		TimeoutMs:         5000,
		Yolo:              new(true),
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
	unit := gitworktree.NewWebUnitID()
	e := sessionstore.Entry{Project: "app", Origin: SourceWeb, Cwd: proj, MainCwd: proj}
	e.UpsertPR(sessionstore.TrackedPR{
		Owner: "acme", Repo: "app", Number: 12, State: "OPEN", HeadRef: "chore/bun-1.4.4-node-24.22.1",
		URL: "https://github.com/acme/app/pull/12",
	})
	if err := store.Set(unit, e); err != nil {
		t.Fatal(err)
	}

	ref := projectRef{Name: "app", Cwd: proj}
	cwd, branch, err := b.resolveRunCwd(t.Context(), ref, unit)
	if err != nil {
		t.Fatal(err)
	}
	if !samePath(cwd, other) || branch != "" {
		t.Fatalf("cwd=%q branch=%q want the existing checkout and no owned branch", cwd, branch)
	}
	if head := gitOutTrim(t, proj, "rev-parse", "--abbrev-ref", "HEAD"); head != primary {
		t.Fatalf("main checkout HEAD moved to %q", head)
	}
	got, ok := store.Get(unit)
	if !ok || got.Cwd != proj || got.WorktreeBranch != "" {
		t.Fatalf("session stamped cwd=%q branch=%q", got.Cwd, got.WorktreeBranch)
	}
	owned := gitworktree.WorktreePath(cfg.WorktreesRoot(), "app", unit)
	if _, statErr := os.Stat(owned); !os.IsNotExist(statErr) {
		t.Fatalf("managed worktree created at %s: %v", owned, statErr)
	}

	cwd2, branch2, err := b.resolveRunCwd(t.Context(), ref, unit)
	if err != nil {
		t.Fatal(err)
	}
	if !samePath(cwd2, other) || branch2 != "" {
		t.Fatalf("second turn cwd=%q branch=%q", cwd2, branch2)
	}
	if _, statErr := os.Stat(other); statErr != nil {
		t.Fatalf("existing checkout removed: %v", statErr)
	}
}

func TestResolveRunCwdRefusesPRBranchInOtherUnitWorktree(t *testing.T) {
	dir := t.TempDir()
	proj := filepath.Join(dir, "proj")
	if err := os.MkdirAll(proj, 0o755); err != nil {
		t.Fatal(err)
	}
	initGitRepo(t, proj)
	primary := gitOutTrim(t, proj, "rev-parse", "--abbrev-ref", "HEAD")
	runGitIn(t, proj, "checkout", "-b", "feat-x")
	runGitIn(t, proj, "commit", "--allow-empty", "-m", "feat")
	runGitIn(t, proj, "checkout", primary)

	cfg := &config.Config{
		Model:             "grok-4.5",
		GrokBin:           "false",
		Projects:          config.PathProjects(map[string]string{"app": proj}),
		Channels:          map[string]string{"ch1": "app"},
		DataDir:           filepath.Join(dir, "data"),
		ConfigPath:        filepath.Join(dir, "config.json"),
		WorktreeIsolation: new(true),
		MaxTurns:          5,
		TimeoutMs:         5000,
		Yolo:              new(true),
	}
	other := filepath.Join(cfg.WorktreesRoot(), "app", "other-unit")
	if err := os.MkdirAll(filepath.Dir(other), 0o755); err != nil {
		t.Fatal(err)
	}
	runGitIn(t, proj, "worktree", "add", other, "feat-x")

	store, err := sessionstore.New(cfg.DataDir)
	if err != nil {
		t.Fatal(err)
	}
	hist, err := history.New(cfg.DataDir)
	if err != nil {
		t.Fatal(err)
	}
	b := New(cfg, store, hist)
	unit := gitworktree.NewWebUnitID()
	e := sessionstore.Entry{Project: "app", Origin: SourceWeb}
	e.UpsertPR(sessionstore.TrackedPR{
		Owner: "acme", Repo: "app", Number: 12, State: "OPEN", HeadRef: "feat-x",
		URL: "https://github.com/acme/app/pull/12",
	})
	if err := store.Set(unit, e); err != nil {
		t.Fatal(err)
	}

	_, _, err = b.resolveRunCwd(t.Context(), projectRef{Name: "app", Cwd: proj}, unit)
	if err == nil || !strings.Contains(err.Error(), "already checked out") {
		t.Fatalf("got %v", err)
	}
	if gitworktree.CheckedOutAtMain(err, proj) {
		t.Fatal("other unit worktree must not count as the main checkout")
	}
	if _, statErr := os.Stat(other); statErr != nil {
		t.Fatalf("other unit worktree removed: %v", statErr)
	}
}

func TestStoredRunCwdSkipsBorrowedCheckout(t *testing.T) {
	dir := t.TempDir()
	proj := filepath.Join(dir, "proj")
	cfg := &config.Config{
		Model:      "grok-4.5",
		DataDir:    filepath.Join(dir, "data"),
		ConfigPath: filepath.Join(dir, "config.json"),
		Projects:   config.PathProjects(map[string]string{"app": proj}),
	}
	b := New(cfg, nil, nil)
	ref := projectRef{Name: "app", Cwd: proj}
	unit := "w_unit"
	borrowed := filepath.Join(dir, ".worktrees", "console-bun-node-deps")

	if got := b.storedRunCwd(ref, unit, borrowed, "", proj); got != proj {
		t.Fatalf("borrowed stored as %q", got)
	}
	if sessionHasWorktree(sessionstore.Entry{Cwd: b.storedRunCwd(ref, unit, borrowed, "", ""), MainCwd: proj}) {
		t.Fatal("borrowed checkout would be swept as this unit's worktree")
	}
	if got := b.storedRunCwd(ref, unit, borrowed, "", borrowed); got != proj {
		t.Fatalf("already-borrowed prev stored as %q", got)
	}
	owned := gitworktree.WorktreePath(cfg.WorktreesRoot(), "app", unit)
	if got := b.storedRunCwd(ref, unit, borrowed, "", owned); got != owned {
		t.Fatalf("owned prev stored as %q", got)
	}
	ask := gitworktree.PRAskPath(cfg.DataDir, "app", unit)
	if got := b.storedRunCwd(ref, unit, ask, "", ""); got != ask {
		t.Fatalf("pr-ask stored as %q", got)
	}
	if got := b.storedRunCwd(ref, unit, owned, "grokwork/w_unit", ""); got != owned {
		t.Fatalf("managed cwd stored as %q", got)
	}
	if !strings.Contains(borrowedCheckoutNote(), "do not remove this checkout") {
		t.Fatal("note must tell the agent the checkout is not ours")
	}
}

func TestEnsureShipModeImportedPRStaysPR(t *testing.T) {
	b, store := testBotSessions(t)
	on := true
	pc := b.cfg.Projects["app"]
	pc.DirectToPrimary = &on
	b.cfg.Projects["app"] = pc

	e := sessionstore.Entry{Project: "app", SessionKind: sessionstore.SessionKindImportedPR}
	e.UpsertPR(sessionstore.TrackedPR{Owner: "acme", Repo: "app", Number: 12, State: "OPEN", HeadRef: "feat-x"})
	if err := store.Set("w_imp_ship", e); err != nil {
		t.Fatal(err)
	}
	if got := b.ensureShipMode("w_imp_ship", "app"); got != sessionstore.ShipModePR {
		t.Fatalf("imported shipMode=%q want pr", got)
	}
	got, _ := store.Get("w_imp_ship")
	if got.ShipMode != sessionstore.ShipModePR {
		t.Fatalf("stamped %q", got.ShipMode)
	}

	// Fresh session with no PR still follows the project default.
	if err := store.Set("w_new", sessionstore.Entry{Project: "app"}); err != nil {
		t.Fatal(err)
	}
	if got := b.ensureShipMode("w_new", "app"); got != sessionstore.ShipModeDirect {
		t.Fatalf("empty session shipMode=%q want direct", got)
	}
}

func TestSnapshotPolicyImportedPRAllowsPR(t *testing.T) {
	b, store := testBotSessions(t)
	on := true
	pc := b.cfg.Projects["app"]
	pc.DirectToPrimary = &on
	b.cfg.Projects["app"] = pc
	e := sessionstore.Entry{Project: "app", SessionKind: sessionstore.SessionKindImportedPR}
	e.UpsertPR(sessionstore.TrackedPR{Owner: "acme", Repo: "app", Number: 3, State: "OPEN", HeadRef: "feat-x"})
	if err := store.Set("w_imp_pol", e); err != nil {
		t.Fatal(err)
	}
	item := taskItem{threadID: "w_imp_pol", parsed: Parsed{Kind: KindTask}, actor: Actor{ID: "u"}}
	b.snapshotPolicyOntoItem(&item, "app")
	if !item.snapAllowPR {
		t.Fatalf("imported PR session on direct-to-primary must AllowPR: allowPR=%v allowDirect=%v", item.snapAllowPR, item.snapAllowDirect)
	}
	if item.snapAllowDirect {
		t.Fatal("must not snapshot direct-ship for an open imported PR")
	}
}

func TestRemoteWorkPromptContinuePR(t *testing.T) {
	pr := sessionstore.TrackedPR{
		Owner: "acme", Repo: "app", Number: 12,
		URL: "https://github.com/acme/app/pull/12", HeadRef: "feat-x",
	}
	p := remoteWorkPromptContinuePR("feat-x", "main", pr)
	for _, want := range []string{
		"Branch: feat-x",
		"acme/app#12",
		"https://github.com/acme/app/pull/12",
		"Its head branch is feat-x.",
		"Follow-up path: commit on feat-x",
		"Do not run `gh pr create` for the same change",
		"that request wins",
		"New pull request path:",
		"`gh pr create`",
		"--base feat-x",
		"--base main",
		"Do not refuse",
		"Do not merge",
		"SCRUTINIZE_VERDICT:",
	} {
		if !strings.Contains(p, want) {
			t.Fatalf("missing %q in:\n%s", want, p)
		}
	}
	for _, bad := range []string{
		"`gh pr create` is forbidden",
		"4. Open a pull request with `gh pr create`",
		"not this worktree",
	} {
		if strings.Contains(p, bad) {
			t.Fatalf("must not contain %q:\n%s", bad, p)
		}
	}
}

func TestRemoteWorkPromptContinuePRHeadDiffersFromWorktree(t *testing.T) {
	pr := sessionstore.TrackedPR{
		Owner: "acme", Repo: "app", Number: 1370,
		URL:     "https://github.com/acme/app/pull/1370",
		HeadRef: "grokwork/158-qw-query",
	}
	p := remoteWorkPromptContinuePR("grokwork/158", "main", pr)
	for _, want := range []string{
		"Branch: grokwork/158",
		"Its head branch is grokwork/158-qw-query, not this worktree's grokwork/158.",
		"commit on grokwork/158-qw-query",
		"--base grokwork/158-qw-query",
		"that request wins",
		"Do not refuse",
	} {
		if !strings.Contains(p, want) {
			t.Fatalf("missing %q in:\n%s", want, p)
		}
	}
}

func TestRemoteWorkPromptContinueMultiplePRs(t *testing.T) {
	prs := []sessionstore.TrackedPR{
		{
			Owner: "acme", Repo: "app", Number: 1370, State: "OPEN",
			URL: "https://github.com/acme/app/pull/1370", HeadRef: "grokwork/158-qw-query",
		},
		{
			Owner: "acme", Repo: "app", Number: 1384, State: "OPEN",
			URL: "https://github.com/acme/app/pull/1384", HeadRef: "grokwork/158-qw-v3-insert",
		},
	}
	p := remoteWorkPromptContinuePRs("grokwork/158", "main", prs)
	for _, want := range []string{
		"these open pull requests",
		"acme/app#1370",
		"on branch grokwork/158-qw-query",
		"acme/app#1384",
		"on branch grokwork/158-qw-v3-insert",
		"that request wins",
		"Do not run `gh pr create` for the same change",
		"Do not refuse",
	} {
		if !strings.Contains(p, want) {
			t.Fatalf("missing %q in:\n%s", want, p)
		}
	}
	if strings.Contains(p, "is forbidden") {
		t.Fatalf("several open PRs must not forbid gh pr create:\n%s", p)
	}
	if strings.Contains(p, "This session tracks open pull request ") {
		t.Fatalf("singular binding must not be used for several PRs:\n%s", p)
	}
}

func TestRemoteWorkPromptContinuePRNoWorktree(t *testing.T) {
	pr := sessionstore.TrackedPR{
		Owner: "acme", Repo: "app", Number: 12,
		URL: "https://github.com/acme/app/pull/12", HeadRef: "feat-x",
	}
	p := remoteWorkPromptContinuePR("", "main", pr)
	if strings.Contains(p, "Branch: ") {
		t.Fatalf("no worktree branch line:\n%s", p)
	}
	for _, want := range []string{
		"acme/app#12",
		"commit on feat-x",
		"that request wins",
		"not a git repository",
	} {
		if !strings.Contains(p, want) {
			t.Fatalf("missing %q in:\n%s", want, p)
		}
	}
	if strings.Contains(p, "is forbidden") {
		t.Fatalf("no-worktree continue must not forbid gh pr create:\n%s", p)
	}
}

func TestRemoteWorkPromptContinuePRSkipsUnsafeHead(t *testing.T) {
	pr := sessionstore.TrackedPR{
		Number: 4, URL: "https://github.com/acme/app/pull/4", HeadRef: "feat;rm",
	}
	p := remoteWorkPromptContinuePR("grokwork/1", "", pr)
	if strings.Contains(p, "feat;rm") || strings.Contains(p, "--base feat") {
		t.Fatalf("unsafe ref leaked:\n%s", p)
	}
	if !strings.Contains(p, "that request wins") {
		t.Fatalf("missing allow-new-PR rule:\n%s", p)
	}
	if !strings.Contains(p, "pass `--base` as its head branch") {
		t.Fatalf("unsafe head should fall back to unnamed base:\n%s", p)
	}
}

func runGitIn(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
	cmd.Env = append(os.Environ(),
		"GIT_AUTHOR_NAME=test",
		"GIT_AUTHOR_EMAIL=test@example.com",
		"GIT_COMMITTER_NAME=test",
		"GIT_COMMITTER_EMAIL=test@example.com",
	)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
}

func gitOut(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return string(out)
}

func gitOutTrim(t *testing.T, dir string, args ...string) string {
	t.Helper()
	return strings.TrimSpace(gitOut(t, dir, args...))
}
