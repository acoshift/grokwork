package bot

import (
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/acoshift/grokwork/internal/config"
	"github.com/acoshift/grokwork/internal/gitworktree"
	"github.com/acoshift/grokwork/internal/grokrun"
	"github.com/acoshift/grokwork/internal/sessionstore"
)

func TestWebTaskKindMapping(t *testing.T) {
	cases := map[string]Kind{
		"":              KindTask,
		"fix":           KindStartFix,
		"FIX":           KindStartFix,
		" investigate ": KindStartInvestigate,
		"investigate":   KindStartInvestigate,
		"explain":       KindStartExplain,
		"plan":          KindStartPlan,
		"operate":       KindStartOperate,
		" OPERATE ":     KindStartOperate,
		"nonsense":      KindTask,
	}
	for in, want := range cases {
		if got := webTaskKind(in); got != want {
			t.Fatalf("webTaskKind(%q)=%d want %d", in, got, want)
		}
	}
}

func TestStartWebTaskWebNativeSkipsDiscord(t *testing.T) {
	b, _ := testFixBot(t)
	t.Cleanup(func() { WaitIdleForTest(b, 5*time.Second) })
	fake := &fakeThreadAPI{nextMsg: "m1", nextTh: "th-should-not-create"}
	SetThreadAPIForTest(b, fake)

	res, err := b.StartWebTask(StartWebTaskOpts{
		Project:   "app",
		Prompt:    "investigate the checkout panic",
		Actor:     Actor{ID: "token:abc", DisplayName: "cloud-vm"},
		Mode:      ModeInvestigate,
		WebNative: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if !gitworktree.IsWebUnitID(res.ThreadID) {
		t.Fatalf("WebNative start produced Discord-shaped id %q", res.ThreadID)
	}
	if res.DiscordURL != "" {
		t.Fatalf("discordURL=%q", res.DiscordURL)
	}
	if len(fake.starts) != 0 {
		t.Fatalf("Discord thread create ran: %v", fake.starts)
	}
	e, ok := b.sessions.Get(res.ThreadID)
	if !ok || e.OwnerID != "token:abc" {
		t.Fatalf("owner stamp: ok=%v %+v", ok, e)
	}
}

func TestStartWebTaskDiscordCreate(t *testing.T) {
	b, _ := testFixBot(t)
	t.Cleanup(func() { WaitIdleForTest(b, 5*time.Second) })
	fake := &fakeThreadAPI{nextMsg: "m1", nextTh: "th-webtask"}
	SetThreadAPIForTest(b, fake)

	res, err := b.StartWebTask(StartWebTaskOpts{
		Project: "app",
		Prompt:  "add rate limiting to the login endpoint",
		Actor:   Actor{ID: "u1", DisplayName: "Alice"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if !res.Created || res.ThreadID != "th-webtask" {
		t.Fatalf("%+v", res)
	}
	if len(fake.starts) != 1 || len(fake.sends) != 1 {
		t.Fatalf("starts=%v sends=%v", fake.starts, fake.sends)
	}
	if !strings.Contains(fake.sends[0], "task") || !strings.Contains(fake.sends[0], "Alice") || !strings.Contains(fake.sends[0], "(web)") {
		t.Fatalf("starter=%v", fake.sends)
	}
	e, ok := b.sessions.Get("th-webtask")
	if !ok {
		t.Fatal("session missing")
	}
	// Owner stamp is critical: the creator must be able to cancel/reset.
	if e.OwnerID != "u1" {
		t.Fatalf("owner=%q want u1 (%+v)", e.OwnerID, e)
	}
	if e.Origin != SourceWeb || e.CreatedBy != "u1" {
		t.Fatalf("%+v", e)
	}
	if e.DiscordURL == "" || !strings.Contains(e.DiscordURL, "guild-1") {
		t.Fatalf("discordURL=%q", e.DiscordURL)
	}
	if !strings.Contains(e.Goal, "rate limiting") {
		t.Fatalf("goal=%q", e.Goal)
	}
	waitHistory(t, b, "th-webtask", 1)
}

func TestStartWebTaskThreadCreateFailFallsBackWebNative(t *testing.T) {
	b, _ := testFixBot(t)
	t.Cleanup(func() { WaitIdleForTest(b, 5*time.Second) })
	SetThreadAPIForTest(b, &fakeThreadAPI{failStart: fmt.Errorf("discord api outage")})

	res, err := b.StartWebTask(StartWebTaskOpts{
		Project: "app",
		Prompt:  "investigate flaky test",
		Actor:   Actor{ID: "u2", DisplayName: "Bob"},
	})
	if err != nil {
		t.Fatalf("expected web-native fallback, got %v", err)
	}
	if !res.Created || !gitworktree.IsWebUnitID(res.ThreadID) {
		t.Fatalf("want web-native unit, got %+v", res)
	}
	if res.DiscordURL != "" {
		t.Fatalf("web-native should not have Discord URL: %+v", res)
	}
	// Broken promise: the start page advertised a Discord destination but the
	// thread create failed, so the session page must surface discord=offline.
	if !res.DiscordOffline {
		t.Fatalf("thread-create failure fallback must flag DiscordOffline: %+v", res)
	}
	e, ok := b.sessions.Get(res.ThreadID)
	if !ok || e.OwnerID != "u2" {
		t.Fatalf("owner not stamped on fallback: %+v", e)
	}
	if !strings.HasPrefix(e.WorktreeBranch, gitworktree.WebBranchPrefix) {
		t.Fatalf("branch=%q want web prefix", e.WorktreeBranch)
	}
	waitHistory(t, b, res.ThreadID, 1)
}

func TestStartWebTaskNoChannelMappedFallsBackWebNative(t *testing.T) {
	b, _ := testFixBot(t)
	t.Cleanup(func() { WaitIdleForTest(b, 5*time.Second) })
	// Gateway available (threadAPI) but the project has no mapped channel.
	// Unlike StartCommitReview, a freeform web start must still succeed web-native.
	SetThreadAPIForTest(b, &fakeThreadAPI{nextTh: "should-not-create"})
	b.cfg.Channels = map[string]string{}
	pc := b.cfg.Projects["app"]
	pc.DiscordChannelID = ""
	b.cfg.Projects["app"] = pc

	res, err := b.StartWebTask(StartWebTaskOpts{
		Project: "app",
		Prompt:  "write a design doc",
		Title:   "design doc",
		Actor:   Actor{ID: "u3", DisplayName: "Cara"},
	})
	if err != nil {
		t.Fatalf("no-channel web start should succeed web-native: %v", err)
	}
	if !res.Created || !gitworktree.IsWebUnitID(res.ThreadID) {
		t.Fatalf("want web-native unit, got %+v", res)
	}
	if res.DiscordURL != "" {
		t.Fatalf("web-native should not have Discord URL: %+v", res)
	}
	// No mapped channel: the page already showed "web-native", so no broken promise.
	if res.DiscordOffline {
		t.Fatalf("no-channel fallback must not flag DiscordOffline: %+v", res)
	}
	e, ok := b.sessions.Get(res.ThreadID)
	if !ok || e.OwnerID != "u3" {
		t.Fatalf("owner not stamped: %+v", e)
	}
	// The optional Title becomes the session goal (not just a would-be thread name).
	if e.Goal != "design doc" {
		t.Fatalf("title should become goal: goal=%q", e.Goal)
	}
	waitHistory(t, b, res.ThreadID, 1)
}

func TestStartWebTaskEmptyPrompt(t *testing.T) {
	b, _ := testFixBot(t)
	_, err := b.StartWebTask(StartWebTaskOpts{
		Project: "app",
		Prompt:  "   ",
		Actor:   Actor{ID: "u", DisplayName: "U"},
	})
	if !errors.Is(err, ErrEmptyPrompt) {
		t.Fatalf("err=%v want ErrEmptyPrompt", err)
	}
}

// Blank Title seeds Goal from threadNameFromPrompt immediately (summarize off
// in testFixBot). The async model path is TestStartWebTaskAutoGoalFromSummarize.
func TestStartWebTaskBlankTitleUsesLocalShortGoal(t *testing.T) {
	b, _ := testFixBot(t)
	t.Cleanup(func() { WaitIdleForTest(b, 5*time.Second) })
	SetThreadAPIForTest(b, &fakeThreadAPI{nextMsg: "m1", nextTh: "th-local-goal"})

	prompt := "please add rate limiting to the login endpoint and cover it with tests"
	res, err := b.StartWebTask(StartWebTaskOpts{
		Project: "app",
		Prompt:  prompt,
		Actor:   Actor{ID: "u1", DisplayName: "Alice"},
	})
	if err != nil {
		t.Fatal(err)
	}
	e, ok := b.sessions.Get(res.ThreadID)
	if !ok {
		t.Fatal("session missing")
	}
	want := threadNameFromPrompt(prompt, "Alice")
	if e.Goal != want {
		t.Fatalf("goal=%q want local short name %q", e.Goal, want)
	}
	// "please " stripped; not the full multi-clause prompt dump.
	if strings.HasPrefix(strings.ToLower(e.Goal), "please ") {
		t.Fatalf("goal should strip leading please: %q", e.Goal)
	}
	if e.Goal == prompt {
		t.Fatalf("goal should not be the full prompt: %q", e.Goal)
	}
}

// Explicit Title is the Goal as typed (clamped), not re-derived from the prompt.
func TestStartWebTaskExplicitTitleIsGoal(t *testing.T) {
	b, _ := testFixBot(t)
	t.Cleanup(func() { WaitIdleForTest(b, 5*time.Second) })
	SetThreadAPIForTest(b, &fakeThreadAPI{nextMsg: "m1", nextTh: "th-title-goal"})

	res, err := b.StartWebTask(StartWebTaskOpts{
		Project: "app",
		Prompt:  "a long task body that must not become the goal",
		Title:   "keep this goal",
		Actor:   Actor{ID: "u1", DisplayName: "Alice"},
	})
	if err != nil {
		t.Fatal(err)
	}
	e, ok := b.sessions.Get(res.ThreadID)
	if !ok {
		t.Fatal("session missing")
	}
	if e.Goal != "keep this goal" {
		t.Fatalf("goal=%q want keep this goal", e.Goal)
	}
}

// Blank Title seeds Goal from the local short name immediately, then
// SummarizeTitle replaces it asynchronously (same off-path call Discord uses).
func TestStartWebTaskAutoGoalFromSummarize(t *testing.T) {
	b, _ := testFixBot(t)
	t.Cleanup(func() { WaitIdleForTest(b, 5*time.Second) })
	// Fake CLI returns a fixed "hello from fake" text; SummarizeTitle cleans it
	// into the sticky Goal.
	b.cfg.SummarizeThreadTitle = new(true)
	b.cfg.SummarizeTimeoutMs = 5000
	SetThreadAPIForTest(b, &fakeThreadAPI{nextMsg: "m1", nextTh: "th-autogoal"})

	prompt := "please add rate limiting to the login endpoint and cover it with tests"
	res, err := b.StartWebTask(StartWebTaskOpts{
		Project: "app",
		Prompt:  prompt,
		Actor:   Actor{ID: "u1", DisplayName: "Alice"},
	})
	if err != nil {
		t.Fatal(err)
	}
	// Provisional Goal is the local short name so the sessions list is never blank.
	e, ok := b.sessions.Get(res.ThreadID)
	if !ok {
		t.Fatal("session missing")
	}
	if e.Goal != threadNameFromPrompt(prompt, "Alice") {
		t.Fatalf("provisional goal=%q", e.Goal)
	}
	want := "hello from fake"
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		e, _ = b.sessions.Get(res.ThreadID)
		if strings.TrimSpace(e.Goal) == want {
			return
		}
		time.Sleep(25 * time.Millisecond)
	}
	t.Fatalf("goal never improved: got %q want %q", e.Goal, want)
}

// An explicit Title is the Goal; summarize must not overwrite it.
func TestStartWebTaskTitleNotOverwrittenBySummarize(t *testing.T) {
	b, _ := testFixBot(t)
	t.Cleanup(func() { WaitIdleForTest(b, 5*time.Second) })
	b.cfg.SummarizeThreadTitle = new(true)
	b.cfg.SummarizeTimeoutMs = 5000
	SetThreadAPIForTest(b, &fakeThreadAPI{nextMsg: "m1", nextTh: "th-title-keep"})

	res, err := b.StartWebTask(StartWebTaskOpts{
		Project: "app",
		Prompt:  "a long task body that would otherwise be summarized",
		Title:   "keep this goal",
		Actor:   Actor{ID: "u1", DisplayName: "Alice"},
	})
	if err != nil {
		t.Fatal(err)
	}
	// Give any accidental async path a beat to race; it must not run for Title.
	time.Sleep(200 * time.Millisecond)
	e, ok := b.sessions.Get(res.ThreadID)
	if !ok {
		t.Fatal("session missing")
	}
	if e.Goal != "keep this goal" {
		t.Fatalf("goal=%q want keep this goal", e.Goal)
	}
}

// improveWebTaskGoal refuses to clobber a Goal the user edited after start.
func TestImproveWebTaskGoalSkipsEditedGoal(t *testing.T) {
	b, _ := testFixBot(t)
	b.cfg.SummarizeThreadTitle = new(true)
	b.cfg.SummarizeTimeoutMs = 5000
	threadID := "w_edit-goal-1"
	provisional := "please implement feature X carefully"
	if err := b.sessions.Set(threadID, sessionstore.Entry{
		Project: "app", Origin: SourceWeb, Goal: "user edited goal",
	}); err != nil {
		t.Fatal(err)
	}
	b.improveWebTaskGoal("app", threadID, provisional, "alice", t.TempDir(), provisional)
	e, ok := b.sessions.Get(threadID)
	if !ok {
		t.Fatal("missing")
	}
	if e.Goal != "user edited goal" {
		t.Fatalf("goal=%q was overwritten", e.Goal)
	}
}

func TestStartWebTaskInvestigatorDeniedFixMode(t *testing.T) {
	dir := t.TempDir()
	cfg := &config.Config{
		Model: "grok-4.5",
		Projects: config.ProjectsMap{
			"app": {
				Path:             dir,
				SafeTeamMode:     new(true),
				AllowedUserIDs:   []string{"inv1"},
				CapabilityByUser: map[string]string{"inv1": "investigator"},
			},
		},
	}
	b := &Bot{cfg: cfg}
	// Explicit fix mode
	_, err := b.StartWebTask(StartWebTaskOpts{
		Project: "app",
		Prompt:  "ship a fix",
		Actor:   Actor{ID: "inv1", DisplayName: "Inv"},
		Mode:    ModeFix,
	})
	if !errors.Is(err, ErrCannotStartFix) {
		t.Fatalf("explicit fix: err=%v want ErrCannotStartFix", err)
	}
	// Empty mode + project default fix (legacy empty = fix)
	_, err = b.StartWebTask(StartWebTaskOpts{
		Project: "app",
		Prompt:  "ship a fix",
		Actor:   Actor{ID: "inv1", DisplayName: "Inv"},
	})
	if !errors.Is(err, ErrCannotStartFix) {
		t.Fatalf("default fix: err=%v want ErrCannotStartFix", err)
	}
	// Investigate still allowed (no unit created without sessions/grok — may fail later)
	// Gate must not return ErrCannotStartFix for investigate.
	_, err = b.StartWebTask(StartWebTaskOpts{
		Project: "app",
		Prompt:  "look into timeout",
		Actor:   Actor{ID: "inv1", DisplayName: "Inv"},
		Mode:    ModeInvestigate,
	})
	if errors.Is(err, ErrCannotStartFix) {
		t.Fatal("investigate must not hard-block as fix")
	}
	_, err = b.StartWebTask(StartWebTaskOpts{
		Project: "app",
		Prompt:  "write a plan",
		Actor:   Actor{ID: "inv1", DisplayName: "Inv"},
		Mode:    ModePlan,
	})
	if !errors.Is(err, ErrCannotStartPlan) {
		t.Fatalf("plan: err=%v want ErrCannotStartPlan", err)
	}
}

func TestWantsFixStartMode(t *testing.T) {
	if !wantsFixStartMode("", "") {
		t.Fatal("empty+empty default fix")
	}
	if !wantsFixStartMode("fix", "investigate") {
		t.Fatal("explicit fix")
	}
	if wantsFixStartMode("investigate", "") {
		t.Fatal("investigate not fix")
	}
	if wantsFixStartMode("", "investigate") {
		t.Fatal("default investigate not fix")
	}
	if wantsFixStartMode("explain", "fix") {
		t.Fatal("explain not fix")
	}
}

func TestRequireCanStartFixInvestigator(t *testing.T) {
	cfg := &config.Config{
		Model: "grok-4.5",
		Projects: config.ProjectsMap{
			"app": {
				Path:             t.TempDir(),
				SafeTeamMode:     new(true),
				AllowedUserIDs:   []string{"inv1", "eng1"},
				CapabilityByUser: map[string]string{"inv1": "investigator", "eng1": "builder"},
			},
		},
	}
	b := &Bot{cfg: cfg}
	if err := b.requireCanStartFix("app", "inv1"); !errors.Is(err, ErrCannotStartFix) {
		t.Fatalf("investigator: %v", err)
	}
	if err := b.requireCanStartFix("app", "eng1"); err != nil {
		t.Fatalf("builder: %v", err)
	}
}

// A web-originated investigate task must never open a PR — same policy path as
// Discord "/start investigate" (mode select → KindStartInvestigate → snapshot).
func TestStartWebTaskInvestigateNonShip(t *testing.T) {
	cfg := &config.Config{
		Model: "grok-4.5",
		Yolo:  new(true),
		Projects: config.ProjectsMap{
			"app": {
				Path:           t.TempDir(),
				AllowedUserIDs: []string{"builder1"},
			},
		},
	}
	b := &Bot{cfg: cfg}
	item := taskItem{
		parsed:   Parsed{Kind: webTaskKind("investigate"), Prompt: "why is checkout slow"},
		threadID: "th-web-inv",
		proj:     projectRef{Name: "app", Cwd: "/tmp"},
		actor:    Actor{ID: "builder1", DisplayName: "Builder"},
	}
	b.snapshotPolicyOntoItem(&item, "app")

	if item.snapMode != ModeInvestigate {
		t.Fatalf("snapMode=%q want %q", item.snapMode, ModeInvestigate)
	}
	if item.snapAllowPR || item.snapAllowDirect {
		t.Fatalf("investigate must not ship: allowPR=%v allowDirect=%v", item.snapAllowPR, item.snapAllowDirect)
	}
	pol := b.resolveRunPolicy("th-web-inv", "app", item, "pr", item.actor, grokrun.AgentGrok)
	if pol.AllowPR || pol.AllowDirectShip || pol.AllowDirectIntegrate {
		t.Fatalf("resolve must not ship: %+v", pol)
	}
}

// Sanity: the shared bind renamed cleanly and commit review still owner-stamps.
func TestBindWebStartedSessionStampsOwner(t *testing.T) {
	b, _ := testFixBot(t)
	if err := b.bindWebStartedSession("bind-1", "app", "goal text", Actor{ID: "o1", DisplayName: "Owner"}, "https://x/guild-1/bind-1", true); err != nil {
		t.Fatal(err)
	}
	e, ok := b.sessions.Get("bind-1")
	if !ok {
		t.Fatal("missing")
	}
	if e.OwnerID != "o1" || e.Origin != SourceWeb || e.Goal != "goal text" || e.DiscordURL == "" {
		t.Fatalf("%+v", e)
	}
}
