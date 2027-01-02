package bot

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/acoshift/grokwork/internal/config"
	"github.com/acoshift/grokwork/internal/ghpr"
	"github.com/acoshift/grokwork/internal/gitworktree"
	"github.com/acoshift/grokwork/internal/history"
	"github.com/acoshift/grokwork/internal/sessionstore"
)

func testAddressBot(t *testing.T) (*Bot, string) {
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
		ClaudeBin:         writeFakeClaude(t),
		Projects:          config.PathProjects(map[string]string{"app": proj}),
		Channels:          map[string]string{"ch-app": "app"},
		DiscordGuildID:    "guild-1",
		DataDir:           filepath.Join(dir, "data"),
		ConfigPath:        filepath.Join(dir, "config.json"),
		WorktreeIsolation: new(false),
		MaxTurns:          5,
		TimeoutMs:         5000,
		Yolo:              new(true),
	}
	pc := cfg.Projects["app"]
	pc.DiscordChannelID = "ch-app"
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

func TestFindByPR(t *testing.T) {
	b, store := testBotSessions(t)
	e := sessionstore.Entry{Project: "app"}
	e.UpsertPR(sessionstore.TrackedPR{Owner: "acme", Repo: "app", Number: 9, State: "OPEN"})
	if err := store.Set("pr-th", e); err != nil {
		t.Fatal(err)
	}
	done := sessionstore.Entry{Project: "app", Label: sessionstore.LabelDone}
	done.UpsertPR(sessionstore.TrackedPR{Owner: "acme", Repo: "app", Number: 9})
	if err := store.Set("pr-done", done); err != nil {
		t.Fatal(err)
	}
	// A review of an earlier version binds the PR but is not one of its sessions.
	review := sessionstore.Entry{
		Project: "app", SessionKind: sessionstore.SessionKindPRReview, Goal: "Review acme/app#9",
	}
	review.UpsertPR(sessionstore.TrackedPR{Owner: "acme", Repo: "app", Number: 9, State: "OPEN"})
	if err := store.Set("pr-review", review); err != nil {
		t.Fatal(err)
	}
	hits := b.FindByPR("app", "acme", "app", 9, false)
	if len(hits) != 1 || hits[0].ThreadID != "pr-th" {
		t.Fatalf("%+v", hits)
	}
	if len(b.FindByPR("app", "acme", "app", 9, true)) != 2 {
		t.Fatal("include terminal (still excludes review)")
	}
	all := b.FindPRSessions("app", "acme", "app", 9)
	if len(all) != 2 {
		t.Fatalf("FindPRSessions want 2 (work+done), got %+v", all)
	}
}

func TestBuildAddressCIPromptSinglePRNoMerge(t *testing.T) {
	p := BuildAddressCIPrompt(AddressCIOpts{
		Actor: Actor{DisplayName: "Alice"},
		Owner: "acme", Repo: "app", Number: 4,
		Title: "T", URL: "https://github.com/acme/app/pull/4",
		HeadRef: "grok/discord/x",
		Failed:  []ghpr.Check{{Name: "ci", Link: "https://x"}},
	})
	for _, want := range []string{
		"Alice", "acme/app#4", "this pull request only", "Do not merge", "ci",
	} {
		if !strings.Contains(p, want) {
			t.Fatalf("missing %q in\n%s", want, p)
		}
	}
	// Must not claim multi-PR loop language from Discord multi path
	if strings.Contains(p, "pull requests linked to this Discord") {
		t.Fatal("must be single-PR scoped")
	}
}

func TestBuildAddressReviewPromptNoMerge(t *testing.T) {
	p := BuildAddressReviewPrompt(AddressReviewOpts{
		Actor: Actor{DisplayName: "Bob"},
		Owner: "acme", Repo: "app", Number: 2,
		Comments: []ghpr.ReviewComment{
			{Path: "f.go", Line: 3, Body: "nil check", Author: "r", URL: "u"},
		},
	})
	for _, want := range []string{"Bob", "acme/app#2", "nil check", "f.go", "Do not merge"} {
		if !strings.Contains(p, want) {
			t.Fatalf("missing %q", want)
		}
	}
	// No conversation supplied: no empty section, and the task list does not
	// tell the agent to read something that is not there.
	if strings.Contains(p, "PR conversation") {
		t.Fatalf("empty conversation section rendered:\n%s", p)
	}
}

// TestBuildAddressReviewPromptConversation pins that the PR conversation reaches
// the prompt, is kept distinct from inline threads (it is history, not a list of
// unresolved asks), and is bounded — an old PR's full thread would crowd out the
// code the agent has to read.
func TestBuildAddressReviewPromptConversation(t *testing.T) {
	p := BuildAddressReviewPrompt(AddressReviewOpts{
		Actor: Actor{DisplayName: "Bob"},
		Owner: "acme", Repo: "app", Number: 2,
		Comments: []ghpr.ReviewComment{{Path: "f.go", Line: 3, Body: "nil check"}},
		Conversation: []ghpr.IssueComment{
			{Author: "beam", Body: "also please add a changelog entry", URL: "https://x/1"},
		},
	})
	for _, want := range []string{
		"Unresolved review comments:",
		"nil check",
		"PR conversation",
		"beam",
		"also please add a changelog entry",
		"https://x/1",
		"may already be done",
	} {
		if !strings.Contains(p, want) {
			t.Fatalf("missing %q in:\n%s", want, p)
		}
	}

	// Conversation only: say so rather than heading an empty list.
	only := BuildAddressReviewPrompt(AddressReviewOpts{
		Owner: "acme", Repo: "app", Number: 2,
		Conversation: []ghpr.IssueComment{{Author: "beam", Body: "rework the retry logic"}},
	})
	if !strings.Contains(only, "No unresolved inline review threads.") {
		t.Fatalf("missing the empty-threads note:\n%s", only)
	}
	if strings.Contains(only, "Unresolved review comments:") {
		t.Fatalf("empty inline section rendered:\n%s", only)
	}

	// Over the cap: newest kept, oldest dropped, drop reported.
	many := make([]ghpr.IssueComment, maxPromptConversation+3)
	for i := range many {
		many[i] = ghpr.IssueComment{Author: "u", Body: fmt.Sprintf("comment-%d", i)}
	}
	capped := BuildAddressReviewPrompt(AddressReviewOpts{
		Owner: "acme", Repo: "app", Number: 2, Conversation: many,
	})
	if !strings.Contains(capped, "older ones omitted") {
		t.Fatalf("cap not reported:\n%s", capped)
	}
	if strings.Contains(capped, "comment-0\n") {
		t.Fatal("cap dropped the wrong end (oldest must go)")
	}
	if !strings.Contains(capped, fmt.Sprintf("comment-%d", len(many)-1)) {
		t.Fatal("newest comment missing")
	}

	// A single huge comment must not become the whole prompt.
	huge := BuildAddressReviewPrompt(AddressReviewOpts{
		Owner: "acme", Repo: "app", Number: 2,
		Conversation: []ghpr.IssueComment{{Author: "u", Body: strings.Repeat("x", maxPromptConversationBody*3)}},
	})
	if !strings.Contains(huge, "…(truncated)") {
		t.Fatal("oversized comment body not truncated")
	}
	if len(huge) > maxPromptConversationBody*2 {
		t.Fatalf("prompt still oversized: %d bytes", len(huge))
	}

	// The cut is by bytes, so a multi-byte body will land mid-rune. The prompt is
	// handed to a CLI (claude reads it as JSON on stdin), where invalid UTF-8 is
	// an encoding failure, not a cosmetic one.
	multibyte := BuildAddressReviewPrompt(AddressReviewOpts{
		Owner: "acme", Repo: "app", Number: 2,
		Conversation: []ghpr.IssueComment{{Author: "u", Body: strings.Repeat("ぁ", maxPromptConversationBody)}},
	})
	if !utf8.ValidString(multibyte) {
		t.Fatal("truncation produced invalid UTF-8")
	}
}

// A dispatch from the PR page creates a web-native session: it streams onto the
// session page the POST redirects to, and the PR is already where the team watches
// this work — so no Discord thread is opened even with the gateway up.
func TestStartAddressCICreateUpsertsPR(t *testing.T) {
	b, _ := testAddressBot(t)
	t.Cleanup(func() { WaitIdleForTest(b, 5*time.Second) })
	fake := &fakeThreadAPI{nextTh: "ci-th"}
	b.threadAPI = fake
	res, err := b.StartAddressCI(AddressCIOpts{
		Project: "app", Owner: "acme", Repo: "app", Number: 12,
		Title: "ci", Actor: Actor{ID: "u", DisplayName: "U"},
		Failed: []ghpr.Check{{Name: "test"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if !res.Created || !gitworktree.IsWebUnitID(res.ThreadID) {
		t.Fatalf("want web-native created unit, got %+v", res)
	}
	if len(fake.starts) != 0 {
		t.Fatalf("thread API must be untouched: %v", fake.starts)
	}
	e, ok := b.sessions.Get(res.ThreadID)
	if !ok || len(e.PRs) != 1 || e.PRs[0].Number != 12 {
		t.Fatalf("PR not bound: %+v", e)
	}
	// bindTrackedPR carries no goal, and there is no thread name to fall back on.
	if !strings.Contains(e.Goal, "acme/app#12") {
		t.Fatalf("goal=%q", e.Goal)
	}
}

// A reused session keeps the agent it was stamped with: a session id cannot be
// resumed by the other CLI, so a model named on the dispatch must not reach it.
func TestStartAddressCIReuseKeepsPinnedModel(t *testing.T) {
	b, _ := testAddressBot(t)
	t.Cleanup(func() { WaitIdleForTest(b, 5*time.Second) })
	e := sessionstore.Entry{Project: "app", Agent: "grok", Model: "grok-4.5", SessionID: "s-1"}
	e.UpsertPR(sessionstore.TrackedPR{Owner: "acme", Repo: "app", Number: 5, State: "OPEN"})
	if err := b.sessions.Set("exist-pinned", e); err != nil {
		t.Fatal(err)
	}
	res, err := b.StartAddressCI(AddressCIOpts{
		Project: "app", Owner: "acme", Repo: "app", Number: 5,
		Actor: Actor{ID: "u", DisplayName: "U"}, Model: "claude-opus-5-high",
	})
	if err != nil {
		t.Fatal(err)
	}
	if res.ThreadID != "exist-pinned" {
		t.Fatalf("want reuse, got %+v", res)
	}
	got, _ := b.sessions.Get("exist-pinned")
	if got.Agent != "grok" || got.Model != "grok-4.5" {
		t.Fatalf("reuse re-pinned the session: agent=%q model=%q", got.Agent, got.Model)
	}
}

func TestStartAddressCICreateStampsReviewModel(t *testing.T) {
	b, _ := testAddressBot(t)
	t.Cleanup(func() { WaitIdleForTest(b, 5*time.Second) })
	setAgentSettingsKeepBins(t, b.cfg, config.AgentSettings{
		Model: "grok-4.5-high", ReviewModel: "claude-opus-5-high",
	})
	res, err := b.StartAddressCI(AddressCIOpts{
		Project: "app", Owner: "acme", Repo: "app", Number: 21,
		Actor: Actor{ID: "u", DisplayName: "U"},
	})
	if err != nil {
		t.Fatal(err)
	}
	got, _ := b.sessions.Get(res.ThreadID)
	if got.Agent != "claude" || got.Model != "claude-opus-5-high" {
		t.Fatalf("want review model stamped, got agent=%q model=%q", got.Agent, got.Model)
	}
}

func TestStartAddressCIReuseNoCreate(t *testing.T) {
	b, _ := testAddressBot(t)
	t.Cleanup(func() { WaitIdleForTest(b, 5*time.Second) })
	fake := &fakeThreadAPI{nextTh: "nope"}
	b.threadAPI = fake
	e := sessionstore.Entry{Project: "app"}
	e.UpsertPR(sessionstore.TrackedPR{Owner: "acme", Repo: "app", Number: 5, State: "OPEN"})
	if err := b.sessions.Set("exist-ci", e); err != nil {
		t.Fatal(err)
	}
	res, err := b.StartAddressCI(AddressCIOpts{
		Project: "app", Owner: "acme", Repo: "app", Number: 5,
		Actor: Actor{ID: "u", DisplayName: "U"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if res.Created || res.ThreadID != "exist-ci" {
		t.Fatalf("%+v", res)
	}
	if len(fake.starts) != 0 {
		t.Fatal("reuse must not create")
	}
}

func TestStartAddressCIPicker(t *testing.T) {
	b, _ := testAddressBot(t)
	fake := &fakeThreadAPI{nextTh: "x"}
	b.threadAPI = fake
	for _, id := range []string{"a", "b"} {
		e := sessionstore.Entry{Project: "app"}
		e.UpsertPR(sessionstore.TrackedPR{Owner: "acme", Repo: "app", Number: 1})
		if err := b.sessions.Set(id, e); err != nil {
			t.Fatal(err)
		}
	}
	res, err := b.StartAddressCI(AddressCIOpts{
		Project: "app", Owner: "acme", Repo: "app", Number: 1,
		Actor: Actor{ID: "u", DisplayName: "U"},
	})
	if !errors.Is(err, ErrPickerRequired) || res.Status != FixStatusPicker {
		t.Fatalf("%v %+v", err, res)
	}
	if len(fake.starts) != 0 {
		t.Fatal("no create")
	}
}

func TestStartAddressCIDiscordDown(t *testing.T) {
	b, _ := testAddressBot(t)
	t.Cleanup(func() { WaitIdleForTest(b, 5*time.Second) })
	res, err := b.StartAddressCI(AddressCIOpts{
		Project: "app", Owner: "acme", Repo: "app", Number: 1,
		Actor: Actor{ID: "u", DisplayName: "U"},
	})
	if err != nil {
		t.Fatalf("web-native address create: %v", err)
	}
	if !res.Created || !gitworktree.IsWebUnitID(res.ThreadID) {
		t.Fatalf("%+v", res)
	}
	waitHistory(t, b, res.ThreadID, 1)
}

func TestStartContinueNoCreate(t *testing.T) {
	b, _ := testAddressBot(t)
	t.Cleanup(func() { WaitIdleForTest(b, 5*time.Second) })
	fake := &fakeThreadAPI{nextTh: "x"}
	b.threadAPI = fake
	if err := b.sessions.Set("cont-1", sessionstore.Entry{Project: "app", Origin: SourceWeb}); err != nil {
		t.Fatal(err)
	}
	res, err := b.StartContinue(ContinueOpts{
		ThreadID: "cont-1", Prompt: "keep going on the tests",
		Actor: Actor{ID: "u", DisplayName: "U"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if res.Created || res.ThreadID != "cont-1" {
		t.Fatalf("%+v", res)
	}
	if len(fake.starts) != 0 {
		t.Fatal("continue must not create")
	}
	waitHistory(t, b, "cont-1", 1)
	th, _ := b.history.Get("cont-1")
	if !strings.Contains(th.Turns[0].Prompt, "keep going") {
		t.Fatalf("%q", th.Turns[0].Prompt)
	}
	if !strings.Contains(strings.ToLower(th.Turns[0].Prompt), "do not merge") {
		t.Fatalf("want do not merge: %q", th.Turns[0].Prompt)
	}
}

func TestStartContinueImportedPRKeepsExisting(t *testing.T) {
	b, _ := testAddressBot(t)
	t.Cleanup(func() { WaitIdleForTest(b, 5*time.Second) })
	e := sessionstore.Entry{
		Project: "app", Origin: SourceWeb, SessionKind: sessionstore.SessionKindImportedPR,
	}
	e.UpsertPR(sessionstore.TrackedPR{
		Owner: "acme", Repo: "app", Number: 12, State: "OPEN", HeadRef: "feat-x",
		URL: "https://github.com/acme/app/pull/12",
	})
	if err := b.sessions.Set("imp-cont", e); err != nil {
		t.Fatal(err)
	}
	res, err := b.StartContinue(ContinueOpts{
		ThreadID: "imp-cont", Prompt: "fix the lint",
		Actor: Actor{ID: "u", DisplayName: "U"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if res.Created || res.ThreadID != "imp-cont" {
		t.Fatalf("%+v", res)
	}
	waitHistory(t, b, "imp-cont", 1)
	th, _ := b.history.Get("imp-cont")
	prompt := th.Turns[0].Prompt
	if !strings.Contains(prompt, "fix the lint") {
		t.Fatalf("%q", prompt)
	}
	if !strings.Contains(prompt, continueExistingPRNote) {
		t.Fatalf("want continue-existing-PR note: %q", prompt)
	}
	if strings.Contains(prompt, "do not open a new one") {
		t.Fatalf("must not forbid a new PR: %q", prompt)
	}
	if strings.Contains(prompt, "When you open or update a PR") {
		t.Fatalf("must not use the no-PR note: %q", prompt)
	}
}

func TestStartContinueExplicitNewPRNotForbidden(t *testing.T) {
	b, _ := testAddressBot(t)
	t.Cleanup(func() { WaitIdleForTest(b, 5*time.Second) })
	e := sessionstore.Entry{Project: "app", Origin: SourceWeb}
	e.UpsertPR(sessionstore.TrackedPR{
		Owner: "acme", Repo: "app", Number: 1370, State: "OPEN", HeadRef: "grokwork/158-qw-query",
		URL: "https://github.com/acme/app/pull/1370",
	})
	if err := b.sessions.Set("stack-cont", e); err != nil {
		t.Fatal(err)
	}
	res, err := b.StartContinue(ContinueOpts{
		ThreadID: "stack-cont",
		Prompt:   "create new PR to disable dual insert to old and new indexes",
		Actor:    Actor{ID: "u", DisplayName: "U"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if res.Created || res.ThreadID != "stack-cont" {
		t.Fatalf("%+v", res)
	}
	waitHistory(t, b, "stack-cont", 1)
	th, _ := b.history.Get("stack-cont")
	prompt := th.Turns[0].Prompt
	if !strings.Contains(prompt, "create new PR to disable dual insert") {
		t.Fatalf("user ask missing: %q", prompt)
	}
	if strings.Contains(prompt, "do not open a new one") {
		t.Fatalf("explicit new PR must not be forbidden: %q", prompt)
	}
	if !strings.Contains(prompt, "open that instead") {
		t.Fatalf("want allow-new-PR note: %q", prompt)
	}
}

func TestStartContinueSeveralOpenPRsKeepUpdateNote(t *testing.T) {
	b, _ := testAddressBot(t)
	t.Cleanup(func() { WaitIdleForTest(b, 5*time.Second) })
	e := sessionstore.Entry{Project: "app", Origin: SourceWeb}
	e.UpsertPR(sessionstore.TrackedPR{Owner: "acme", Repo: "app", Number: 1370, State: "OPEN"})
	e.UpsertPR(sessionstore.TrackedPR{Owner: "acme", Repo: "app", Number: 1384, State: "OPEN"})
	if err := b.sessions.Set("multi-cont", e); err != nil {
		t.Fatal(err)
	}
	if _, err := b.StartContinue(ContinueOpts{
		ThreadID: "multi-cont", Prompt: "fix the lint on 1370",
		Actor: Actor{ID: "u", DisplayName: "U"},
	}); err != nil {
		t.Fatal(err)
	}
	waitHistory(t, b, "multi-cont", 1)
	th, _ := b.history.Get("multi-cont")
	prompt := th.Turns[0].Prompt
	if !strings.Contains(prompt, continueExistingPRNote) {
		t.Fatalf("several open PRs still update unless asked: %q", prompt)
	}
	if strings.Contains(prompt, "When you open or update a PR") {
		t.Fatalf("must not use the no-PR note: %q", prompt)
	}
}

func TestStartContinueDirectOmitsDoNotMerge(t *testing.T) {
	b, _ := testAddressBot(t)
	t.Cleanup(func() { WaitIdleForTest(b, 5*time.Second) })
	if err := b.sessions.Set("direct-cont", sessionstore.Entry{
		Project: "app", Origin: SourceWeb, ShipMode: sessionstore.ShipModeDirect,
	}); err != nil {
		t.Fatal(err)
	}
	res, err := b.StartContinue(ContinueOpts{
		ThreadID: "direct-cont", Prompt: "push to main",
		Actor: Actor{ID: "u", DisplayName: "U"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if res.Created {
		t.Fatal("continue must not create")
	}
	waitHistory(t, b, "direct-cont", 1)
	th, _ := b.history.Get("direct-cont")
	if !strings.Contains(th.Turns[0].Prompt, "push to main") {
		t.Fatalf("%q", th.Turns[0].Prompt)
	}
	if strings.Contains(strings.ToLower(th.Turns[0].Prompt), "do not merge") {
		t.Fatalf("direct continue must not mention merge: %q", th.Turns[0].Prompt)
	}
}

func TestStartContinuePlanOmitsDoNotMerge(t *testing.T) {
	b, _ := testAddressBot(t)
	t.Cleanup(func() { WaitIdleForTest(b, 5*time.Second) })
	if err := b.sessions.Set("plan-cont", sessionstore.Entry{
		Project: "app", Origin: SourceWeb, Mode: ModePlan,
	}); err != nil {
		t.Fatal(err)
	}
	res, err := b.StartContinue(ContinueOpts{
		ThreadID: "plan-cont", Prompt: "use the API package",
		Actor: Actor{ID: "u", DisplayName: "U"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if res.Created {
		t.Fatal("continue must not create")
	}
	waitHistory(t, b, "plan-cont", 1)
	th, _ := b.history.Get("plan-cont")
	if strings.Contains(strings.ToLower(th.Turns[0].Prompt), "do not merge") {
		t.Fatalf("plan continue must not mention merge: %q", th.Turns[0].Prompt)
	}
}

func TestStartContinueOperateOmitsDoNotMerge(t *testing.T) {
	b, _ := testAddressBot(t)
	t.Cleanup(func() { WaitIdleForTest(b, 5*time.Second) })
	if err := b.sessions.Set("op-cont", sessionstore.Entry{
		Project: "app", Origin: SourceWeb, Mode: ModeOperate,
	}); err != nil {
		t.Fatal(err)
	}
	res, err := b.StartContinue(ContinueOpts{
		ThreadID: "op-cont", Prompt: "deploy api to prod",
		Actor: Actor{ID: "u", DisplayName: "U"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if res.Created {
		t.Fatal("continue must not create")
	}
	waitHistory(t, b, "op-cont", 1)
	th, _ := b.history.Get("op-cont")
	if strings.Contains(strings.ToLower(th.Turns[0].Prompt), "do not merge") {
		t.Fatalf("operate continue must not mention merge: %q", th.Turns[0].Prompt)
	}
	e, ok := b.sessions.Get("op-cont")
	if !ok || e.Mode != ModeOperate {
		t.Fatalf("follow-up rewrote mode: ok=%v mode=%q", ok, e.Mode)
	}
}

func TestStartContinueFixOnOperateRefused(t *testing.T) {
	b, _ := testAddressBot(t)
	if err := b.sessions.Set("op-fix", sessionstore.Entry{
		Project: "app", Origin: SourceWeb, Mode: ModeOperate,
	}); err != nil {
		t.Fatal(err)
	}
	_, err := b.StartContinue(ContinueOpts{
		ThreadID: "op-fix", Prompt: "ship the change",
		Actor: Actor{ID: "u", DisplayName: "U"}, Kind: KindStartFix,
	})
	if !errors.Is(err, ErrOperateRejectsShip) {
		t.Fatalf("%v", err)
	}
}

func TestStartContinueUnknownThread(t *testing.T) {
	b, _ := testAddressBot(t)
	_, err := b.StartContinue(ContinueOpts{ThreadID: "missing", Prompt: "x", Actor: Actor{ID: "u"}})
	if !errors.Is(err, ErrUnknownThread) {
		t.Fatalf("%v", err)
	}
}

func TestStartAddressReviewCreate(t *testing.T) {
	b, _ := testAddressBot(t)
	t.Cleanup(func() { WaitIdleForTest(b, 5*time.Second) })
	fake := &fakeThreadAPI{nextTh: "rev-th"}
	b.threadAPI = fake
	res, err := b.StartAddressReview(AddressReviewOpts{
		Project: "app", Owner: "acme", Repo: "app", Number: 8,
		Actor:    Actor{ID: "u", DisplayName: "U"},
		Comments: []ghpr.ReviewComment{{Path: "x.go", Body: "fix me", Author: "r"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if !res.Created || !gitworktree.IsWebUnitID(res.ThreadID) {
		t.Fatalf("want web-native created unit, got %+v", res)
	}
	if len(fake.starts) != 0 {
		t.Fatalf("thread API must be untouched: %v", fake.starts)
	}
	e, _ := b.sessions.Get(res.ThreadID)
	if len(e.PRs) != 1 || e.PRs[0].Number != 8 {
		t.Fatalf("%+v", e.PRs)
	}
}

func TestStartAddressReviewEmptyComments(t *testing.T) {
	b, _ := testAddressBot(t)
	_, err := b.StartAddressReview(AddressReviewOpts{
		Project: "app", Owner: "a", Repo: "b", Number: 1,
		Actor: Actor{ID: "u"}, Comments: nil,
	})
	if !errors.Is(err, ErrNoReviewComments) {
		t.Fatalf("%v", err)
	}
}

// A PR with no unresolved inline threads still has work to do when someone left
// the ask as a plain comment — including the agent review, which posts its
// findings with `gh pr comment` and would otherwise never be read back.
func TestStartAddressReviewConversationOnly(t *testing.T) {
	b, _ := testAddressBot(t)
	t.Cleanup(func() { WaitIdleForTest(b, 5*time.Second) })
	res, err := b.StartAddressReview(AddressReviewOpts{
		Project: "app", Owner: "acme", Repo: "app", Number: 8,
		Actor: Actor{ID: "u", DisplayName: "U"}, Comments: nil,
		Conversation: []ghpr.IssueComment{{Author: "beam", Body: "please rework the retry logic"}},
	})
	if err != nil {
		t.Fatalf("conversation-only dispatch refused: %v", err)
	}
	if strings.TrimSpace(res.ThreadID) == "" {
		t.Fatalf("no unit started: %+v", res)
	}
}
