package bot

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/acoshift/grokwork/internal/config"
	"github.com/acoshift/grokwork/internal/gitworktree"
	"github.com/acoshift/grokwork/internal/history"
	"github.com/acoshift/grokwork/internal/sessionstore"
)

func testFixBot(t *testing.T) (*Bot, string) {
	t.Helper()
	dir := t.TempDir()
	proj := filepath.Join(dir, "proj")
	if err := os.MkdirAll(proj, 0o755); err != nil {
		t.Fatal(err)
	}
	cfg := &config.Config{
		Model:   "grok-4.5",
		GrokBin: writeFakeGrok(t),
		// Never leave ClaudeBin unset: it normalizes to "claude" and execs the real
		// CLI — see writeFakeClaude.
		ClaudeBin: writeFakeClaude(t),
		// Title summarize is async and shares the fake CLI with the task run;
		// leave it off so StartWebTask goal assertions are not racing a rename.
		// Tests that cover improveWebTaskGoal opt in explicitly.
		SummarizeThreadTitle: new(false),
		Projects:             config.PathProjects(map[string]string{"app": proj}),
		Channels:             map[string]string{"ch-app": "app"},
		DiscordGuildID:       "guild-1",
		DataDir:              filepath.Join(dir, "data"),
		ConfigPath:           filepath.Join(dir, "config.json"),
		WorktreeIsolation:    new(false),
		MaxTurns:             5,
		TimeoutMs:            5000,
		Yolo:                 new(true),
	}
	// preferred channel = mapped
	pc := cfg.Projects["app"]
	pc.DiscordChannelID = "ch-app"
	// enable linear for linear tests
	pc.Linear = &config.ProjectLinearConfig{Enabled: true, APIKey: "lin-key", TeamKey: "ENG"}
	cfg.Projects["app"] = pc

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

	return b, proj
}

func TestBuildGitHubImplementPromptContract(t *testing.T) {
	p := BuildGitHubImplementPrompt("Alice", "acme", "app", 42, "Auth SSO", "https://github.com/acme/app/issues/42", "## Breakdown\n- [ ] one\n", false, false)
	if !strings.HasPrefix(strings.TrimSpace(p), "/goal Implement the plan in GitHub issue acme/app#42") {
		t.Fatalf("new session must start with /goal:\n%s", p)
	}
	for _, want := range []string{
		"Alice", "Auth SSO", "## Breakdown", "- [ ] one", "Fixes acme/app#42", "Do not merge",
		"https://github.com/acme/app/issues/42",
	} {
		if !strings.Contains(p, want) {
			t.Fatalf("missing %q in\n%s", want, p)
		}
	}
	re := BuildGitHubImplementPrompt("Alice", "acme", "app", 42, "Auth SSO", "https://github.com/acme/app/issues/42", "## Breakdown\n- [ ] one\n", false, true)
	if strings.HasPrefix(strings.TrimSpace(re), "/goal") {
		t.Fatalf("reuse must not send /goal:\n%s", re)
	}
	if !strings.Contains(re, "Continue implementing") {
		t.Fatalf("reuse missing continue:\n%s", re)
	}
	d := BuildGitHubImplementPrompt("Alice", "acme", "app", 42, "Auth SSO", "", "body", true, false)
	if !strings.Contains(d, "host bot ships") {
		t.Fatalf("direct missing ship wording:\n%s", d)
	}
	if strings.Contains(d, "Do not merge") {
		t.Fatalf("direct must not use PR wording:\n%s", d)
	}
}

func TestStartFixUseGoalSendsGoalSlashAndGoal(t *testing.T) {
	b, _ := testFixBot(t)
	t.Cleanup(func() { WaitIdleForTest(b, 5*time.Second) })
	var got StartTaskOpts
	b.startTaskHook = func(opts StartTaskOpts) { got = opts }

	res, err := b.StartFix(FixStartOpts{
		Kind: FixKindGitHub, Project: "app", UseGoal: true, ForceNew: true,
		Owner: "acme", Repo: "app", Number: 42,
		Title: "Auth SSO", Body: "## Breakdown\n- [ ] one\n",
		Actor: Actor{ID: "u1", DisplayName: "Alice"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(strings.TrimSpace(got.Prompt), "/goal ") {
		t.Fatalf("prompt=%q", got.Prompt)
	}
	if !strings.Contains(got.Prompt, "Auth SSO") || !strings.Contains(got.Prompt, "## Breakdown") {
		t.Fatalf("prompt missing plan:\n%s", got.Prompt)
	}
	e, ok := b.sessions.Get(res.ThreadID)
	if !ok {
		t.Fatal("missing session")
	}
	if !strings.HasPrefix(e.Goal, "Implement acme/app#42") {
		t.Fatalf("goal=%q", e.Goal)
	}
	if len(e.Issues) != 1 || e.Issues[0].Number != 42 {
		t.Fatalf("issues=%+v", e.Issues)
	}
	if e.Issues[0].EffectiveKeyword() != sessionstore.IssueKeywordFixes {
		t.Fatalf("keyword=%q", e.Issues[0].Keyword)
	}
	waitHistory(t, b, res.ThreadID, 1)
}

func TestStartFixUseGoalReuseOmitsGoalSlash(t *testing.T) {
	b, _ := testFixBot(t)
	t.Cleanup(func() { WaitIdleForTest(b, 5*time.Second) })
	e := sessionstore.Entry{Project: "app", Goal: "already set"}
	e.UpsertIssue(sessionstore.TrackedIssue{Owner: "acme", Repo: "app", Number: 42, Keyword: sessionstore.IssueKeywordFixes})
	if err := b.sessions.Set("exist-goal", e); err != nil {
		t.Fatal(err)
	}
	var got StartTaskOpts
	b.startTaskHook = func(opts StartTaskOpts) { got = opts }

	res, err := b.StartFix(FixStartOpts{
		Kind: FixKindGitHub, Project: "app", UseGoal: true,
		ThreadID: "exist-goal",
		Owner:    "acme", Repo: "app", Number: 42,
		Title: "Auth SSO", Actor: Actor{ID: "u1", DisplayName: "Alice"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if res.ThreadID != "exist-goal" || res.Created {
		t.Fatalf("%+v", res)
	}
	if strings.HasPrefix(strings.TrimSpace(got.Prompt), "/goal") {
		t.Fatalf("reuse must not send /goal:\n%s", got.Prompt)
	}
	if !strings.Contains(got.Prompt, "Continue implementing") {
		t.Fatalf("prompt=%q", got.Prompt)
	}
	gotE, ok := b.sessions.Get("exist-goal")
	if !ok || gotE.Goal != "already set" {
		t.Fatalf("reuse must not rewrite goal: %+v", gotE)
	}
	waitHistory(t, b, "exist-goal", 1)
}

func TestBuildGitHubFixPromptContract(t *testing.T) {
	p := BuildGitHubFixPrompt("Alice", "acme", "app", 7, "Bug", "https://github.com/acme/app/issues/7", "body text", false, "")
	for _, want := range []string{
		"Alice", "acme/app#7", "Bug", "body text", "Fixes acme/app#7", "Do not merge",
	} {
		if !strings.Contains(p, want) {
			t.Fatalf("missing %q in\n%s", want, p)
		}
	}
	d := BuildGitHubFixPrompt("Alice", "acme", "app", 7, "Bug", "https://github.com/acme/app/issues/7", "body text", true, "")
	for _, want := range []string{
		"host bot ships", "Fixes acme/app#7",
	} {
		if !strings.Contains(d, want) {
			t.Fatalf("direct missing %q in\n%s", want, d)
		}
	}
	if strings.Contains(d, "open/update a PR") || strings.Contains(d, "Do not merge") {
		t.Fatalf("direct must not use PR wording:\n%s", d)
	}
}

func TestBuildLinearFixPromptContract(t *testing.T) {
	p := BuildLinearFixPrompt("Bob", "ENG-9", "Title", "https://linear.app/x/issue/ENG-9", "Todo", "desc", false, "")
	for _, want := range []string{
		"Bob", "ENG-9", "Title", "desc", "Fixes ENG-9", "Do not merge", "Do not call Linear issueUpdate", "linear_get_issue",
	} {
		if !strings.Contains(p, want) {
			t.Fatalf("missing %q in\n%s", want, p)
		}
	}
}

func TestStartFixPickerNoCreate(t *testing.T) {
	b, _ := testFixBot(t)
	fake := &fakeThreadAPI{nextTh: "should-not-create"}
	b.threadAPI = fake

	for _, id := range []string{"a", "b"} {
		e := sessionstore.Entry{Project: "app"}
		e.UpsertIssue(sessionstore.TrackedIssue{Owner: "acme", Repo: "app", Number: 1, Keyword: sessionstore.IssueKeywordFixes})
		if err := b.sessions.Set(id, e); err != nil {
			t.Fatal(err)
		}
	}
	res, err := b.StartFix(FixStartOpts{
		Kind: FixKindGitHub, Project: "app",
		Owner: "acme", Repo: "app", Number: 1,
		Title: "T", Actor: Actor{ID: "u", DisplayName: "U"},
	})
	if !errors.Is(err, ErrPickerRequired) {
		t.Fatalf("err=%v", err)
	}
	if res.Status != FixStatusPicker || len(res.Hits) != 2 {
		t.Fatalf("%+v", res)
	}
	if len(fake.starts) != 0 {
		t.Fatalf("create must not run: %v", fake.starts)
	}
}

func TestStartFixReuseNoCreate(t *testing.T) {
	b, _ := testFixBot(t)
	t.Cleanup(func() { WaitIdleForTest(b, 5*time.Second) })
	fake := &fakeThreadAPI{nextTh: "new-th"}
	b.threadAPI = fake

	e := sessionstore.Entry{Project: "app", Origin: SourceWeb}
	e.UpsertIssue(sessionstore.TrackedIssue{Owner: "acme", Repo: "app", Number: 5})
	if err := b.sessions.Set("exist-1", e); err != nil {
		t.Fatal(err)
	}
	res, err := b.StartFix(FixStartOpts{
		Kind: FixKindGitHub, Project: "app",
		Owner: "acme", Repo: "app", Number: 5,
		Title: "Fix me", Body: "details",
		Actor: Actor{ID: "u9", DisplayName: "WebU"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if res.Created || res.ThreadID != "exist-1" {
		t.Fatalf("%+v", res)
	}
	if len(fake.starts) != 0 {
		t.Fatal("reuse must not createWorkflowThread")
	}
	// Fixes keyword bound
	got, ok := b.sessions.Get("exist-1")
	if !ok || len(got.Issues) != 1 || got.Issues[0].EffectiveKeyword() != sessionstore.IssueKeywordFixes {
		t.Fatalf("%+v", got)
	}
	// Wait for async start
	waitHistory(t, b, "exist-1", 1)
}

func TestStartFixCreateCallsThreadAPIOnce(t *testing.T) {
	b, _ := testFixBot(t)
	t.Cleanup(func() { WaitIdleForTest(b, 5*time.Second) })
	fake := &fakeThreadAPI{nextMsg: "m1", nextTh: "th-new-42"}
	b.threadAPI = fake

	res, err := b.StartFix(FixStartOpts{
		Kind: FixKindGitHub, Project: "app",
		Owner: "acme", Repo: "app", Number: 42,
		Title: "Payment bug", Body: "repro",
		Actor: Actor{ID: "u1", DisplayName: "Alice"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if !res.Created || res.ThreadID != "th-new-42" {
		t.Fatalf("%+v", res)
	}
	if len(fake.starts) != 1 || len(fake.sends) != 1 {
		t.Fatalf("starts=%v sends=%v", fake.starts, fake.sends)
	}
	if !strings.Contains(fake.sends[0], "42") && !strings.Contains(fake.sends[0], "Alice") {
		t.Fatalf("starter=%v", fake.sends)
	}
	e, ok := b.sessions.Get("th-new-42")
	if !ok || e.Origin != SourceWeb || e.CreatedBy != "u1" {
		t.Fatalf("%+v", e)
	}
	if e.DiscordURL == "" || !strings.Contains(e.DiscordURL, "guild-1") {
		t.Fatalf("discordURL=%q", e.DiscordURL)
	}
	if len(e.Issues) != 1 || e.Issues[0].Number != 42 {
		t.Fatalf("issues=%+v", e.Issues)
	}
	waitHistory(t, b, "th-new-42", 1)
}

func TestStartFixForceNewBypassesReuse(t *testing.T) {
	b, _ := testFixBot(t)
	t.Cleanup(func() { WaitIdleForTest(b, 5*time.Second) })
	fake := &fakeThreadAPI{nextTh: "forced"}
	b.threadAPI = fake
	e := sessionstore.Entry{Project: "app"}
	e.UpsertIssue(sessionstore.TrackedIssue{Owner: "acme", Repo: "app", Number: 3})
	if err := b.sessions.Set("old", e); err != nil {
		t.Fatal(err)
	}
	res, err := b.StartFix(FixStartOpts{
		Kind: FixKindGitHub, Project: "app", ForceNew: true,
		Owner: "acme", Repo: "app", Number: 3,
		Title: "again", Actor: Actor{ID: "u", DisplayName: "U"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if !res.Created || res.ThreadID != "forced" {
		t.Fatalf("%+v", res)
	}
	if len(fake.starts) != 1 {
		t.Fatal("expected create")
	}
}

func TestStartFixCreateDiscordDown(t *testing.T) {
	b, _ := testFixBot(t)
	t.Cleanup(func() { WaitIdleForTest(b, 5*time.Second) })
	// no threadAPI, no Discord session → web-native unit
	res, err := b.StartFix(FixStartOpts{
		Kind: FixKindGitHub, Project: "app",
		Owner: "acme", Repo: "app", Number: 1,
		Title: "t", Actor: Actor{ID: "u", DisplayName: "U"},
	})
	if err != nil {
		t.Fatalf("web-native create should succeed: %v", err)
	}
	if !res.Created || !gitworktree.IsWebUnitID(res.ThreadID) {
		t.Fatalf("want web-native created unit, got %+v", res)
	}
	if res.DiscordURL != "" {
		t.Fatalf("web-native must not set Discord URL: %+v", res)
	}
	e, ok := b.sessions.Get(res.ThreadID)
	if !ok {
		t.Fatal("session missing")
	}
	if !strings.HasPrefix(e.WorktreeBranch, gitworktree.WebBranchPrefix) {
		t.Fatalf("branch=%q want web prefix", e.WorktreeBranch)
	}
	waitHistory(t, b, res.ThreadID, 1)
}

func TestStartFixReuseDiscordDownStillEnqueues(t *testing.T) {
	b, _ := testFixBot(t)
	t.Cleanup(func() { WaitIdleForTest(b, 5*time.Second) })
	// no Discord, no threadAPI
	e := sessionstore.Entry{Project: "app"}
	e.UpsertIssue(sessionstore.TrackedIssue{Owner: "acme", Repo: "app", Number: 8})
	if err := b.sessions.Set("reuse-off", e); err != nil {
		t.Fatal(err)
	}
	res, err := b.StartFix(FixStartOpts{
		Kind: FixKindGitHub, Project: "app",
		Owner: "acme", Repo: "app", Number: 8,
		Title: "t", Actor: Actor{ID: "u", DisplayName: "U"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if !res.DiscordOffline || res.Created {
		t.Fatalf("%+v", res)
	}
	waitHistory(t, b, "reuse-off", 1)
}

func TestStartFixQueueFull(t *testing.T) {
	b, _ := testFixBot(t)
	// Hold active + fill queue
	threadID := "qfull"
	e := sessionstore.Entry{Project: "app"}
	e.UpsertIssue(sessionstore.TrackedIssue{Owner: "acme", Repo: "app", Number: 11})
	if err := b.sessions.Set(threadID, e); err != nil {
		t.Fatal(err)
	}
	job := &runJob{cancel: func() {}, start: time.Now(), project: "app"}
	if claimed, _, err := b.claimOrEnqueue(threadID, job, taskItem{threadID: threadID}); err != nil || !claimed {
		t.Fatal(err)
	}
	for i := range maxFollowupQueue {
		if claimed, _, err := b.claimOrEnqueue(threadID, &runJob{cancel: func() {}}, taskItem{threadID: threadID}); err != nil || claimed {
			t.Fatalf("fill %d: %v %v", i, claimed, err)
		}
	}
	_, err := b.StartFix(FixStartOpts{
		Kind: FixKindGitHub, Project: "app",
		Owner: "acme", Repo: "app", Number: 11,
		Title: "t", Actor: Actor{ID: "u", DisplayName: "U"},
	})
	if !errors.Is(err, ErrQueueFull) {
		t.Fatalf("err=%v", err)
	}
	b.clearQueue(threadID)
	b.finishRun(threadID)
}

func TestStartFixLinearDisabled(t *testing.T) {
	b, _ := testFixBot(t)
	pc := b.cfg.Projects["app"]
	pc.Linear = &config.ProjectLinearConfig{Enabled: false}
	b.cfg.Projects["app"] = pc
	_, err := b.StartFix(FixStartOpts{
		Kind: FixKindLinear, Project: "app", Identifier: "ENG-1",
		Title: "t", Actor: Actor{ID: "u", DisplayName: "U"},
	})
	if !errors.Is(err, ErrLinearDisabled) {
		t.Fatalf("%v", err)
	}
}

func TestStartFixLinearCreate(t *testing.T) {
	b, _ := testFixBot(t)
	t.Cleanup(func() { WaitIdleForTest(b, 5*time.Second) })
	fake := &fakeThreadAPI{nextTh: "lin-th"}
	b.threadAPI = fake
	res, err := b.StartFix(FixStartOpts{
		Kind: FixKindLinear, Project: "app", Identifier: "ENG-55",
		Title: "Lin bug", Body: "steps", State: "Todo",
		URL:   "https://linear.app/x/issue/ENG-55",
		Actor: Actor{ID: "u", DisplayName: "U"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if !res.Created || res.ThreadID != "lin-th" {
		t.Fatalf("%+v", res)
	}
	e, _ := b.sessions.Get("lin-th")
	if len(e.Issues) != 1 || !e.Issues[0].IsLinear() || e.Issues[0].Identifier != "ENG-55" {
		t.Fatalf("%+v", e.Issues)
	}
	if e.Issues[0].EffectiveKeyword() != sessionstore.IssueKeywordFixes {
		t.Fatal("want Fixes")
	}
}

// TestStartFixNoChannelGoesWebNative pins the D5 behavior change: a project with
// no mapped Discord channel is a normal state, not a failure. StartFix used to be
// the odd one out here — StartWebTask and StartCase already fell back in exactly
// this situation, so a project that lives only on the web could open a case or a
// freeform task but not a fix.
func TestStartFixNoChannelGoesWebNative(t *testing.T) {
	b, _ := testFixBot(t)
	b.threadAPI = &fakeThreadAPI{nextTh: "x"}
	// Remove channel mapping
	b.cfg.Channels = map[string]string{}
	pc := b.cfg.Projects["app"]
	pc.DiscordChannelID = ""
	b.cfg.Projects["app"] = pc
	res, err := b.StartFix(FixStartOpts{
		Kind: FixKindGitHub, Project: "app",
		Owner: "a", Repo: "b", Number: 1,
		Title: "t", Actor: Actor{ID: "u", DisplayName: "U"},
	})
	if err != nil {
		t.Fatalf("no mapped channel must fall back web-native, got error: %v", err)
	}
	if !gitworktree.IsWebUnitID(res.ThreadID) {
		t.Fatalf("unit = %q, want a web-native w_* unit", res.ThreadID)
	}
	// The fallback actually queues a run, which this test did not do while
	// StartFix still errored here. Let it settle so the async runjournal write
	// does not race t.TempDir() cleanup.
	waitHistory(t, b, res.ThreadID, 1)
}

// TestStartFixBrokenChannelConfigErrors is the other half of the split: an
// *absent* channel is fine, a *broken* one is an operator error. Two channels
// mapped to one project with no discordChannelId to disambiguate is ambiguous,
// and silently making every session web-native would hide the misconfiguration
// for as long as it lasted.
func TestStartFixBrokenChannelConfigErrors(t *testing.T) {
	b, _ := testFixBot(t)
	b.threadAPI = &fakeThreadAPI{nextTh: "x"}
	b.cfg.Channels = map[string]string{"ch1": "app", "ch2": "app"}
	pc := b.cfg.Projects["app"]
	pc.DiscordChannelID = ""
	b.cfg.Projects["app"] = pc
	res, err := b.StartFix(FixStartOpts{
		Kind: FixKindGitHub, Project: "app",
		Owner: "a", Repo: "b", Number: 1,
		Title: "t", Actor: Actor{ID: "u", DisplayName: "U"},
	})
	if err == nil {
		t.Fatalf("ambiguous channel mapping must surface, got unit %q", res.ThreadID)
	}
	if errors.Is(err, config.ErrNoDiscordChannel) {
		t.Error("ambiguous mapping must not be reported as an absent channel")
	}
}

func TestStartFixPickerThenThreadID(t *testing.T) {
	b, _ := testFixBot(t)
	t.Cleanup(func() { WaitIdleForTest(b, 5*time.Second) })
	for _, id := range []string{"p1", "p2"} {
		e := sessionstore.Entry{Project: "app"}
		e.UpsertIssue(sessionstore.TrackedIssue{Owner: "acme", Repo: "app", Number: 2})
		if err := b.sessions.Set(id, e); err != nil {
			t.Fatal(err)
		}
	}
	// pick p2
	res, err := b.StartFix(FixStartOpts{
		Kind: FixKindGitHub, Project: "app", ThreadID: "p2",
		Owner: "acme", Repo: "app", Number: 2,
		Title: "t", Actor: Actor{ID: "u", DisplayName: "U"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if res.ThreadID != "p2" || res.Created {
		t.Fatalf("%+v", res)
	}
	waitHistory(t, b, "p2", 1)
}

func waitHistory(t *testing.T, b *Bot, threadID string, n int) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		th, err := b.history.Get(threadID)
		if err == nil && len(th.Turns) >= n {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	th, _ := b.history.Get(threadID)
	t.Fatalf("timeout history thread=%s turns=%+v", threadID, th)
}

func TestBuildClickUpFixPromptContract(t *testing.T) {
	p := BuildClickUpFixPrompt("Bob", "DEV-9", "Title", "https://app.clickup.com/t/999/DEV-9", "open", "desc", false, "")
	if !strings.Contains(p, "Fixes DEV-9") {
		t.Fatalf("%s", p)
	}
	if !strings.Contains(p, "Do not call ClickUp") {
		t.Fatalf("%s", p)
	}
	if !strings.Contains(p, "desc") {
		t.Fatalf("%s", p)
	}
}

func TestStartFixClickUpDisabled(t *testing.T) {
	b, _ := testFixBot(t)
	// ClickUp not enabled on test bot by default
	_, err := b.StartFix(FixStartOpts{
		Kind: FixKindClickUp, Project: "app", CustomID: "DEV-1",
		Actor: Actor{ID: "u1", DisplayName: "U"},
	})
	if !errors.Is(err, ErrClickUpDisabled) {
		t.Fatalf("err=%v", err)
	}
}

func TestStartFixNamedModelStampsOnCreate(t *testing.T) {
	b, _ := testFixBot(t)
	t.Cleanup(func() { WaitIdleForTest(b, 5*time.Second) })
	fake := &fakeThreadAPI{nextMsg: "m1", nextTh: "th-model-1"}
	b.threadAPI = fake
	// Pin task model so an empty pick would not accidentally look like a stamp.
	b.cfg.Model = "grok-4.5"

	res, err := b.StartFix(FixStartOpts{
		Kind: FixKindGitHub, Project: "app",
		Owner: "acme", Repo: "app", Number: 9,
		Title: "m", Actor: Actor{ID: "u1", DisplayName: "U"},
		Model: "claude-opus-5-high", ForceNew: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	e, ok := b.sessions.Get(res.ThreadID)
	if !ok {
		t.Fatal("no entry")
	}
	if e.Model != "claude-opus-5-high" || e.Agent != "claude" {
		t.Fatalf("agent=%q model=%q", e.Agent, e.Model)
	}
}

func TestStartFixRejectsUnknownModel(t *testing.T) {
	b, _ := testFixBot(t)
	_, err := b.StartFix(FixStartOpts{
		Kind: FixKindGitHub, Project: "app",
		Owner: "acme", Repo: "app", Number: 1,
		Actor: Actor{ID: "u1", DisplayName: "U"},
		Model: "gpt-9", ForceNew: true,
	})
	if err == nil || !strings.Contains(err.Error(), "gpt-9") {
		t.Fatalf("err=%v", err)
	}
}

func TestStartFixReuseIgnoresModel(t *testing.T) {
	b, _ := testFixBot(t)
	t.Cleanup(func() { WaitIdleForTest(b, 5*time.Second) })
	e := sessionstore.Entry{Project: "app", Agent: "grok", Model: "grok-4.5"}
	e.UpsertIssue(sessionstore.TrackedIssue{Owner: "acme", Repo: "app", Number: 3, Keyword: sessionstore.IssueKeywordFixes})
	if err := b.sessions.Set("exist-m", e); err != nil {
		t.Fatal(err)
	}
	res, err := b.StartFix(FixStartOpts{
		Kind: FixKindGitHub, Project: "app",
		Owner: "acme", Repo: "app", Number: 3,
		ThreadID: "exist-m",
		Title:    "again", Actor: Actor{ID: "u", DisplayName: "U"},
		Model: "claude-opus-5-high",
	})
	if err != nil {
		t.Fatal(err)
	}
	if res.Created || res.ThreadID != "exist-m" {
		t.Fatalf("%+v", res)
	}
	got, _ := b.sessions.Get("exist-m")
	if got.Model != "grok-4.5" || got.Agent != "grok" {
		t.Fatalf("reuse re-stamped: agent=%q model=%q", got.Agent, got.Model)
	}
}

func TestStartFixClickUpCreate(t *testing.T) {
	b, _ := testFixBot(t)
	pc := b.cfg.Projects["app"]
	pc.ClickUp = &config.ProjectClickUpConfig{
		Enabled: true, WorkspaceID: "ws", ListID: "list", CustomIdPrefix: "DEV", APIKey: "key",
	}
	b.cfg.Projects["app"] = pc
	// Force web-native path (no discord gateway / thread API).
	b.threadAPI = nil
	res, err := b.StartFix(FixStartOpts{
		Kind: FixKindClickUp, Project: "app", CustomID: "DEV-55",
		Title: "T", URL: "https://app.clickup.com/t/ws/DEV-55",
		Actor:    Actor{ID: "builder1", DisplayName: "B"},
		ForceNew: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if res.ThreadID == "" {
		t.Fatal("empty thread")
	}
	e, ok := b.sessions.Get(res.ThreadID)
	if !ok {
		t.Fatal("no entry")
	}
	found := false
	for _, iss := range e.Issues {
		if iss.IsClickUp() && iss.CustomID == "DEV-55" && iss.EffectiveKeyword() == sessionstore.IssueKeywordFixes {
			found = true
		}
	}
	if !found {
		t.Fatalf("issues=%+v", e.Issues)
	}
}
