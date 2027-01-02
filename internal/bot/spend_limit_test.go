package bot

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/acoshift/grokwork/internal/audit"
	"github.com/acoshift/grokwork/internal/config"
	"github.com/acoshift/grokwork/internal/ghpr"
	"github.com/acoshift/grokwork/internal/grokrun"
	"github.com/acoshift/grokwork/internal/history"
	"github.com/acoshift/grokwork/internal/inbox"
	"github.com/acoshift/grokwork/internal/quickreview"
	"github.com/acoshift/grokwork/internal/runjournal"
	"github.com/acoshift/grokwork/internal/schedule"
	"github.com/acoshift/grokwork/internal/sessionstore"
)

var mergeDetailForTest = ghpr.PRDetail{State: "OPEN", HeadSHA: "abc", HeadRef: "feat", BaseRef: "main"}

const pricedModel, unpricedModel = "claude-haiku-5-5-high", "claude-opus-5-6-low"

func setLimit(t *testing.T, b *Bot, usd float64, atLimit string) {
	t.Helper()
	if b.cfg.ModelRates == nil {
		b.cfg.ModelRates = map[string]config.ModelRate{"claude-haiku-5-5": {InputPerMTok: new(1.0)}}
	}
	if err := b.cfg.SetProjectSpendLimit("app", new(usd), atLimit); err != nil {
		t.Fatal(err)
	}
	b.NoteSpend("app")
}

// spendTurn records a run that cost usd, as the end of a real one does.
func spendTurn(t *testing.T, b *Bot, model string, usd float64) {
	t.Helper()
	now := time.Now()
	if b.spendNow != nil {
		now = b.spendNow()
	}
	if err := b.history.Append("spent", history.Turn{
		At: now.UTC().Format(time.RFC3339), Prompt: "p", Status: "done", Project: "app", Agent: "claude", Model: model,
		Usage: &history.Usage{InputTokens: int(usd * 1e6)},
	}); err != nil {
		t.Fatal(err)
	}
	b.NoteSpend("app")
}

func spendNotes(t *testing.T, b *Bot, actor string) (out []string) {
	t.Helper()
	items, err := b.inbox.List(actor)
	if err != nil {
		t.Fatal(err)
	}
	for _, it := range items {
		if it.Kind == inbox.KindSpendLimit {
			if it.Project != "app" || it.URL != "/projects/app/spend" {
				t.Errorf("item=%+v", it)
			}
			out = append(out, it.Subject+"\n"+it.Body)
		}
	}
	return out
}

// fakeCLIs are fake CLIs that leave a mark for each start. macOS checks a new program
// before it first runs, which takes a second, so one test shares them.
type fakeCLIs struct{ grok, claude, mark string }

func newFakeCLIs(t *testing.T) fakeCLIs {
	t.Helper()
	dir := t.TempDir()
	f := fakeCLIs{mark: filepath.Join(dir, "starts")}
	wrap := func(name, bin string) string {
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, []byte("#!/bin/sh\necho x >> '"+f.mark+"'\nexec '"+bin+"' \"$@\"\n"), 0o755); err != nil {
			t.Fatal(err)
		}
		return path
	}
	f.grok, f.claude = wrap("grok", writeFakeGrok(t)), wrap("claude", writeFakeClaude(t))
	return f
}

// noGitHub gives the steps after a run, which ask GitHub about its branch, a gh that fails.
// It is not t.Setenv, which does not allow parallel subtests: a test that has some must not
// be parallel itself, and then nothing else runs until they have ended.
func noGitHub(t *testing.T) {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "gh"), []byte("#!/bin/sh\nexit 1\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	path := os.Getenv("PATH")
	t.Cleanup(func() { _ = os.Setenv("PATH", path) })
	if err := os.Setenv("PATH", dir+string(os.PathListSeparator)+path); err != nil {
		t.Fatal(err)
	}
}

// use gives them to b, and counts from here.
func (f fakeCLIs) use(b *Bot) (starts func() int) {
	_ = os.Remove(f.mark)
	b.cfg.GrokBin, b.cfg.ClaudeBin = f.grok, f.claude
	return func() int {
		raw, _ := os.ReadFile(f.mark)
		return strings.Count(string(raw), "x")
	}
}

func TestSpendLimitIsOffByDefault(t *testing.T) {
	b, _ := testAddressBot(t)
	b.cfg.WebAuth = &config.WebAuthConfig{AdminDiscordIDs: []string{"100"}}
	b.cfg.ModelRates = map[string]config.ModelRate{"claude-haiku-5-5": {InputPerMTok: new(1.0)}}
	spendTurn(t, b, pricedModel, 1e6)
	if _, ok, err := b.SpendLimit("app"); ok || err != nil {
		t.Fatalf("ok=%v err=%v", ok, err)
	}
	if err := b.requireSpend("app"); err != nil {
		t.Fatal(err)
	}
	if n := spendNotes(t, b, "100"); len(n) != 0 {
		t.Fatalf("notices=%q", n)
	}
}

func TestSpendLimitWarnsAndDoesNotStop(t *testing.T) {
	b, _ := testAddressBot(t)
	b.cfg.WebAuth = &config.WebAuthConfig{AdminDiscordIDs: []string{"100"}}
	pc := b.cfg.Projects["app"]
	pc.AllowedUserIDs = []string{"200", "300"}
	pc.CapabilityByUser = map[string]string{"200": "admin"}
	b.cfg.Projects["app"] = pc
	var posts []string
	b.projectSendHook = func(_, msg string) error { posts = append(posts, msg); return nil }

	setLimit(t, b, 10, config.SpendLimitWarn)
	spendTurn(t, b, pricedModel, 7.99)
	if n := spendNotes(t, b, "100"); len(n) != 0 {
		t.Fatalf("too early: %q", n)
	}
	spendTurn(t, b, pricedModel, 0.01)
	spendTurn(t, b, pricedModel, 1)
	n := spendNotes(t, b, "100")
	if len(n) != 1 || !strings.Contains(n[0], "80% of the spending limit used · app") || !strings.Contains(n[0], "$8.00 of $10.00 used in") || strings.Contains(strings.ToLower(n[0]), "at least") {
		t.Fatalf("notices=%q", n)
	}
	spendTurn(t, b, pricedModel, 5)
	spendTurn(t, b, pricedModel, 5)
	for _, id := range []string{"100", "200"} {
		// Newest first or last, there are two.
		if n := spendNotes(t, b, id); len(n) != 2 || !strings.Contains(strings.Join(n, "\n"), "Spending limit reached · app") || !strings.Contains(strings.Join(n, "\n"), "only a warning") {
			t.Fatalf("%s: notices=%q", id, n)
		}
	}
	if n := spendNotes(t, b, "300"); len(n) != 0 {
		t.Errorf("a member who is no admin was told: %q", n)
	}
	if len(posts) != 2 {
		t.Errorf("posts=%q", posts)
	}
	if err := b.requireSpend("app"); err != nil {
		t.Fatalf("a warning stopped work: %v", err)
	}
	if st, _, _ := b.SpendLimit("app"); !st.Reached() || st.Percent() != 190 {
		t.Fatalf("st=%+v", st)
	}
}

func TestSpendNoticesAreNotRepeated(t *testing.T) {
	b, _ := testAddressBot(t)
	auth := &config.WebAuthConfig{AdminDiscordIDs: []string{"100"}}
	b.cfg.WebAuth = auth
	setLimit(t, b, 10, config.SpendLimitStop)
	spendTurn(t, b, pricedModel, 8.5)
	// A new process on the same data.
	b = New(b.cfg, b.sessions, b.history)
	drainBotOnCleanup(t, b)
	want := func(n int, why string) {
		t.Helper()
		b.CheckSpendLimits()
		if got := spendNotes(t, b, "100"); len(got) != n {
			t.Fatalf("%s: %d notices, want %d: %q", why, len(got), n, got)
		}
	}
	want(1, "after a restart")
	setLimit(t, b, 10, config.SpendLimitWarn)
	want(1, "the same amount")
	setLimit(t, b, 8, config.SpendLimitStop)
	want(2, "lowered below what is used")
	setLimit(t, b, 10, config.SpendLimitStop)
	want(2, "raised, and 80% was told already")
	spendTurn(t, b, pricedModel, 2)
	want(3, "reached the higher limit")
	setLimit(t, b, 100, config.SpendLimitStop)
	want(3, "raised far")
	spendTurn(t, b, pricedModel, 70)
	want(4, "80% of the new limit")
}

func TestSpendLimitStartsAgainEachMonth(t *testing.T) {
	b, _ := testAddressBot(t)
	b.cfg.WebAuth = &config.WebAuthConfig{AdminDiscordIDs: []string{"100"}}
	now := time.Date(2026, 1, 31, 23, 59, 0, 0, time.UTC)
	b.spendNow = func() time.Time { return now }
	setLimit(t, b, 10, config.SpendLimitStop)
	spendTurn(t, b, pricedModel, 10)
	err := b.requireSpend("app")
	if !IsSpendLimit(err) {
		t.Fatalf("err=%v", err)
	}
	for _, want := range []string{"limit for January", "$10.00 of $10.00 used", "web admin", "1 February"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("%q lacks %q", err, want)
		}
	}
	now = now.Add(time.Minute)
	if err := b.requireSpend("app"); err != nil {
		t.Fatal(err)
	}
	if st, _, _ := b.SpendLimit("app"); st.Dollars != 0 || st.Key != "2026-02" {
		t.Fatalf("st=%+v", st)
	}
	spendTurn(t, b, pricedModel, 10)
	if n := spendNotes(t, b, "100"); len(n) != 2 {
		t.Fatalf("notices=%q", n)
	}
	if !IsSpendLimit(b.requireSpend("app")) {
		t.Fatal("the second month has no limit")
	}
}

func TestSpendLimitSaysWhenItIsAMinimum(t *testing.T) {
	b, _ := testAddressBot(t)
	b.cfg.WebAuth = &config.WebAuthConfig{AdminDiscordIDs: []string{"100"}}
	setLimit(t, b, 10, config.SpendLimitStop)
	spendTurn(t, b, unpricedModel, 500)
	// Nothing else is known, and one model without a price does not stop a project.
	if err := b.requireSpend("app"); err != nil {
		t.Fatal(err)
	}
	spendTurn(t, b, unpricedModel, 500)
	n := spendNotes(t, b, "100")
	if len(n) != 1 || !strings.Contains(n[0], "Some costs are not known") || !strings.Contains(n[0], unpricedModel) {
		t.Fatalf("notices=%q", n)
	}
	// A run that was stopped, whose CLI had no time to say what it used.
	if err := b.history.Append("stopped", history.Turn{Prompt: "p", Status: "cancelled", Project: "app", Agent: "grok", Model: "grok-4.5-high"}); err != nil {
		t.Fatal(err)
	}
	// One that never started, and a line that grokwork wrote.
	for _, turn := range []history.Turn{{Status: "error", Project: "app"}, {Status: "done", Project: "app", RunKind: RunKindNotice}} {
		if err := b.history.Append("free", turn); err != nil {
			t.Fatal(err)
		}
	}
	spendTurn(t, b, pricedModel, 10)
	st, _, err := b.SpendLimit("app")
	if err != nil || !st.Minimum() || st.Unpriced != 2 || st.Unreported != 1 || st.Dollars != 10 {
		t.Fatalf("st=%+v err=%v", st, err)
	}
	if err := b.requireSpend("app"); err == nil || !strings.Contains(err.Error(), "at least $10.00 of $10.00 used") {
		t.Fatalf("err=%v", err)
	}
	if n = spendNotes(t, b, "100"); len(n) != 2 || !strings.Contains(strings.Join(n, "\n"), "At least $10.00 of $10.00") || !strings.Contains(strings.Join(n, "\n"), "The cost of 3 runs is not known") {
		t.Fatalf("notices=%q", n)
	}
}

// Each way to start work, in a project at its limit and after the limit was raised.
func TestSpendLimitCoversEveryStart(t *testing.T) {
	ann := Actor{ID: "u1", DisplayName: "Ann"}
	noGitHub(t)
	session := auditTestSession(t) // for the one case that needs it
	one := func(_ FixStartResult, err error) error { return err }
	for _, tc := range []struct {
		name  string
		setup func(b *Bot)
		start func(b *Bot) error
	}{
		{"new session", nil, func(b *Bot) error {
			return one(b.StartWebTask(StartWebTaskOpts{Project: "app", Prompt: "x", Actor: ann}))
		}},
		{"new session on a named model", nil, func(b *Bot) error {
			return one(b.StartWebTask(StartWebTaskOpts{Project: "app", Prompt: "x", Actor: ann, Model: pricedModel, WebNative: true}))
		}},
		{"follow-up", nil, func(b *Bot) error {
			return one(b.StartContinue(ContinueOpts{ThreadID: "work", Prompt: "x", Actor: ann}))
		}},
		{"fix an issue", nil, func(b *Bot) error {
			return one(b.StartFix(FixStartOpts{Kind: FixKindGitHub, Project: "app", Actor: ann, Owner: "acme", Repo: "app", Number: 5}))
		}},
		{"fix an issue in a session", nil, func(b *Bot) error {
			return one(b.StartFix(FixStartOpts{Kind: FixKindGitHub, Project: "app", Actor: ann, Owner: "acme", Repo: "app", Number: 5, ThreadID: "work"}))
		}},
		{"error", func(b *Bot) { _ = b.cfg.SetProjectErrorsDeploys("app", true, "acme", "loc", "api", "tok", false) }, func(b *Bot) error {
			return one(b.StartError(ErrorStartOpts{Provider: "deploys", Project: "app", Actor: ann, ID: "e1", Location: "loc", Resource: "api", Title: "boom"}))
		}},
		{"case with notes", nil, func(b *Bot) error {
			return one(b.StartCase(StartCaseOpts{Project: "app", Title: "Broken", Notes: "look", Actor: ann}))
		}},
		{"failing checks", nil, func(b *Bot) error {
			return one(b.StartAddressCI(AddressCIOpts{Project: "app", Actor: ann, Owner: "acme", Repo: "app", Number: 9}))
		}},
		{"review comments", nil, func(b *Bot) error {
			return one(b.StartAddressReview(AddressReviewOpts{Project: "app", Actor: ann, Owner: "acme", Repo: "app", Number: 9, Conversation: []ghpr.IssueComment{{Author: "bob", Body: "rename it"}}}))
		}},
		{"conflicts", nil, func(b *Bot) error {
			return one(b.StartResolveConflicts(ResolveConflictsOpts{Project: "app", Actor: ann, Owner: "acme", Repo: "app", Number: 9, State: "OPEN"}))
		}},
		{"deep review", nil, func(b *Bot) error {
			res, err := b.StartPRReview(PRReviewOpts{Project: "app", Actor: ann, Owner: "acme", Repo: "app", Number: 9, State: "OPEN", HeadSHA: strings.Repeat("a", 40)})
			return one(res.FixStartResult, err)
		}},
		{"commit review", nil, func(b *Bot) error {
			return one(b.StartCommitReview(CommitReviewOpts{Project: "app", Actor: ann, Owner: "acme", Repo: "app", SHA: "abcdef0123"}))
		}},
		{"question on a pull request", nil, func(b *Bot) error {
			return one(b.StartPRAsk(PRAskOpts{Project: "app", Actor: ann, Owner: "acme", Repo: "app", Number: 9, State: "OPEN", Question: "why?"}))
		}},
		{"feature plan", nil, func(b *Bot) error {
			return one(b.StartFeaturePlan(FeaturePlanOpts{Project: "app", Actor: ann, Owner: "acme", Repo: "app", Number: 5}))
		}},
		{"checklist item", nil, func(b *Bot) error {
			return one(b.StartChecklistItem(ChecklistItemOpts{Project: "app", Actor: ann, Owner: "acme", Repo: "app", Number: 5, ItemText: "do"}))
		}},
		{"deploy manifest", nil, func(b *Bot) error {
			return one(b.StartDeployManifestDraft(DeployManifestOpts{Project: "app", Actor: ann}))
		}},
		{"findings of a quick review", func(b *Bot) {
			pr := quickPR("app", "acme", "app", 9)
			if err := b.quickReviews.Update(pr, time.Now(), func(r *quickreview.Record) {
				r.HeadSHA, r.At, r.Review.Findings = "abc", time.Now(), []quickreview.Finding{{Severity: "high", Title: "t"}}
			}); err != nil {
				panic(err)
			}
		}, func(b *Bot) error {
			return one(b.StartFixFindings(FixFindingsOpts{Project: "app", Actor: ann, Owner: "acme", Repo: "app", Number: 9, HeadSHA: "abc"}))
		}},
		{"project agent", chatSetup, func(b *Bot) error {
			return one(b.StartProjectAgent(ProjectAgentOpts{Project: "app", Actor: ann, Prompt: "hi"}))
		}},
		{"report of the project agent", func(b *Bot) {
			chatSetup(b)
			if _, _, err := b.ensureProjectAgentUnit("app", ann); err != nil {
				panic(err)
			}
		}, func(b *Bot) error {
			return b.startAgentReport(b.FindProjectAgent("app", ann.ID), "Session x finished")
		}},
		{"automatic fix of checks", nil, func(b *Bot) error {
			return b.queueSystemTask(session, "work", "fix it", "auto-fix-ci")
		}},
		{"title", nil, func(b *Bot) error {
			_, err := titleForTest(b)
			return err
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b, _ := testAddressBot(t)
			b.cfg.SummarizeThreadTitle = new(false)
			starts := newFakeCLIs(t).use(b)
			t.Parallel() // after the scripts are written
			if err := b.sessions.Set("work", sessionstore.Entry{Project: "app"}); err != nil {
				t.Fatal(err)
			}
			if tc.setup != nil {
				tc.setup(b)
			}
			spendTurn(t, b, pricedModel, 10)
			setLimit(t, b, 10, config.SpendLimitStop)
			sessions := len(b.sessions.List())
			before, _ := b.sessions.Get("work")

			err := tc.start(b)
			WaitIdleForTest(b, 5*time.Second)
			if !IsSpendLimit(err) {
				t.Fatalf("at the limit: %v", err)
			}
			if n := starts(); n != 0 {
				t.Fatalf("%d CLIs ran at the limit", n)
			}
			after, _ := b.sessions.Get("work")
			if n := len(b.sessions.List()); n != sessions || len(after.Issues) != len(before.Issues) || len(after.PRs) != len(before.PRs) {
				t.Fatalf("the refusal left something: %d sessions, had %d; %+v", n, sessions, after)
			}

			setLimit(t, b, 1000, config.SpendLimitStop)
			if err := tc.start(b); err != nil {
				t.Fatalf("after it was raised: %v", err)
			}
			WaitIdleForTest(b, 10*time.Second)
			b.drainWG.Wait()
			if starts() == 0 {
				t.Fatal("no CLI ran after it was raised")
			}
		})
	}

	// The answer goes to Discord, and the row in the audit log says what it was.
	t.Run("message in Discord", func(t *testing.T) {
		b, _ := testAddressBot(t)
		starts := newFakeCLIs(t).use(b)
		b.cfg.Channels["ch1"] = "app"
		spendTurn(t, b, pricedModel, 10)
		setLimit(t, b, 10, config.SpendLimitStop)
		b.handleTask(auditTestSession(t), auditTestMessage("ch1", "u1", "do it"), Parsed{Kind: KindTask, Prompt: "do it"})
		evs, _ := readAuditEvents(t, b)
		if len(evs) != 1 || evs[0].Action != audit.ActionSessionStart || evs[0].OK || !strings.Contains(evs[0].Error, "spending limit") {
			t.Fatalf("audit=%+v", evs)
		}
		if n := len(b.sessions.List()); n != 0 || starts() != 0 {
			t.Fatalf("sessions=%d starts=%d", n, starts())
		}
	})

	t.Run("quick review", func(t *testing.T) {
		b := quickReviewBot(t, func(string) (string, error) { return quickAnswerText, nil })
		spendTurn(t, b, pricedModel, 10)
		setLimit(t, b, 10, config.SpendLimitStop)
		if n := b.startQuickReviews(); n != 0 {
			t.Fatalf("started %d", n)
		}
		if err := b.StartQuickReview("app", "acme", "app", 1, nil); !IsSpendLimit(err) {
			t.Fatalf("by hand: %v", err)
		}
		// One that cannot start must not hold back the notice either.
		for _, r := range b.ListShipBoard("", "open").Rows {
			if b.quickReviewPending(r) {
				t.Error("still pending")
			}
		}
		setLimit(t, b, 1000, config.SpendLimitStop)
		if n := b.startQuickReviews(); n != 1 {
			t.Fatalf("started %d after it was raised", n)
		}
		waitQuickReview(t, b)
	})

	t.Run("suggested notes", func(t *testing.T) {
		b, prompts := notesBot(t, func(string) (string, error) { return `{"notes":[]}`, nil })
		addSession(t, b, "w_1", "use pnpm", nil)
		spendTurn(t, b, pricedModel, 10)
		setLimit(t, b, 10, config.SpendLimitStop)
		if err := b.SuggestNotes("app", ann, ""); !IsSpendLimit(err) || len(prompts()) != 0 {
			t.Fatalf("err=%v", err)
		}
		// The limit can also be reached between two parts.
		if _, err := b.askForNotes(t.Context(), "app", b.cfg.ResolveAgentCLI(""), "p", nil); !IsSpendLimit(err) || len(prompts()) != 0 {
			t.Fatalf("err=%v", err)
		}
	})

	t.Run("judge of auto", func(t *testing.T) {
		b, _ := testAddressBot(t)
		starts := newFakeCLIs(t).use(b)
		spendTurn(t, b, pricedModel, 10)
		setLimit(t, b, 10, config.SpendLimitStop)
		err := b.TryModels(t.Context(), "app", config.AgentCLI{Agent: grokrun.AgentClaude, Model: pricedModel}, true, func(config.AgentCLI) error {
			t.Error("a model was called")
			return nil
		})
		if !IsSpendLimit(err) || starts() != 0 {
			t.Fatalf("err=%v", err)
		}
	})
}

func chatSetup(b *Bot) {
	b.cfg.WebAuth = &config.WebAuthConfig{Enabled: true, MemberDiscordIDs: []string{"u1"}, Features: config.WebAuthFeatures{ProjectAgent: true}}
	pc := b.cfg.Projects["app"]
	pc.AllowedUserIDs = []string{"u1"}
	b.cfg.Projects["app"] = pc
	b.cfg.ProjectAgentModel = pricedModel
	if err := b.ensureAgentPlaneForTest(); err != nil {
		panic(err)
	}
}

func titleForTest(b *Bot) (string, error) {
	var title string
	err := b.TryModels(context.Background(), "app", b.threadSummarizeCLI("work"), false, func(cli config.AgentCLI) (err error) {
		title, err = grokrun.SummarizeTitle(context.Background(), b.OneOffCLI("app", cli, "Session titles"), "x", "", 0)
		return err
	})
	return title, err
}

// What waited in the queue, and what a restart cut off, is refused when its turn comes.
func TestSpendLimitRefusesQueuedAndResumedWork(t *testing.T) {
	b, _ := testAddressBot(t)
	noGitHub(t)
	starts := newFakeCLIs(t).use(b)
	if err := b.sessions.Set("work", sessionstore.Entry{Project: "app"}); err != nil {
		t.Fatal(err)
	}
	if err := SeedActiveRunForTest(b, "work", "app", "first", ""); err != nil {
		t.Fatal(err)
	}
	if _, err := b.StartContinue(ContinueOpts{ThreadID: "work", Prompt: "second", Actor: Actor{ID: "u1"}}); err != nil {
		t.Fatal(err)
	}
	spendTurn(t, b, pricedModel, 10)
	setLimit(t, b, 10, config.SpendLimitStop)
	// The run that goes on is not stopped.
	if !b.threadBusy("work") {
		t.Fatal("the run was stopped")
	}
	next, ok := b.finishRun("work")
	if !ok {
		t.Fatal("nothing queued")
	}
	job := &runJob{cancel: func() {}, start: time.Now(), project: "app"}
	b.replaceJob("work", job)
	b.drainWG.Add(1)
	b.drainTaskQueue(t.Context(), func() {}, next, job)

	th, err := b.history.Get("work")
	if err != nil || len(th.Turns) != 1 || !strings.Contains(th.Turns[0].Error, "spending limit") || th.Turns[0].Status != "error" || !strings.Contains(th.Turns[0].Prompt, "second") {
		t.Fatalf("turns=%+v err=%v", th.Turns, err)
	}
	evs, _ := readAuditEvents(t, b)
	last := evs[len(evs)-1]
	if last.Action != audit.ActionSessionStart || last.OK || last.Actor != "u1" || last.Detail["source"] != "spend-limit" || last.Detail["threadId"] != "work" {
		t.Fatalf("audit=%+v", last)
	}

	if err := b.runs.Save(&runjournal.Journal{ThreadID: "work", Host: b.hostname, Active: &runjournal.TaskRecord{
		ID: "task-1", Status: runjournal.StatusRunning, Prompt: "cut off", Project: "app", Source: SourceWeb, Attempt: 1,
		Actor: runjournal.Actor{ID: "u1"}, CreatedAt: time.Now().UTC().Format(time.RFC3339),
	}}); err != nil {
		t.Fatal(err)
	}
	if err := b.RecoverActiveRuns(t.Context()); err != nil {
		t.Fatal(err)
	}
	WaitIdleForTest(b, 5*time.Second)
	b.drainWG.Wait()
	if th, _ = b.history.Get("work"); len(th.Turns) != 2 || !strings.Contains(th.Turns[1].Error, "spending limit") {
		t.Fatalf("turns=%+v", th.Turns)
	}
	if n := starts(); n != 0 {
		t.Fatalf("%d CLIs ran", n)
	}
}

// Shipping what is finished takes no agent.
func TestSpendLimitDoesNotStopShipping(t *testing.T) {
	b, _ := testAddressBot(t)
	noGitHub(t)
	starts := newFakeCLIs(t).use(b)
	if err := b.sessions.Set("work", sessionstore.Entry{Project: "app", ShipMode: sessionstore.ShipModeDirect, ShipBlocked: "checks"}); err != nil {
		t.Fatal(err)
	}
	spendTurn(t, b, pricedModel, 10)
	setLimit(t, b, 10, config.SpendLimitStop)
	if err := b.ShipAgain("work", true, Actor{ID: "u1"}); err != nil {
		t.Fatal(err)
	}
	WaitIdleForTest(b, 5*time.Second)
	if starts() != 0 {
		t.Fatal("a CLI ran")
	}
}

func TestSpendLimitSkipsSchedules(t *testing.T) {
	due := scheduleBase.Add(time.Hour)
	b, s := scheduleBot(t, scheduleBase, nil)
	spendTurn(t, b, pricedModel, 10)
	setLimit(t, b, 10, config.SpendLimitStop)
	b.runDueSchedules(due)
	got := scheduleNow(t, b, s.ID)
	if len(got.Runs) != 1 || !strings.Contains(got.Runs[0].Skipped, "spending limit") || got.Paused || !got.NextAt.After(due) {
		t.Fatalf("schedule=%+v", got)
	}
	if _, err := b.RunScheduleNow("app", s.ID, "u1"); err == nil || !strings.Contains(err.Error(), "spending limit") {
		t.Fatalf("by hand: %v", err)
	}
	// Saving one costs nothing.
	if _, err := b.schedules.Save("app", "", schedule.Draft{Name: "n", Prompt: "p", When: s.When}, "u1", "One", due); err != nil {
		t.Fatal(err)
	}
	if err := b.CheckSchedule("app", "u1", "", ""); err != nil {
		t.Fatal(err)
	}
	setLimit(t, b, 1000, config.SpendLimitStop)
	b.runDueSchedules(got.NextAt)
	if got = scheduleNow(t, b, s.ID); len(got.Runs) != 2 || got.Runs[1].SessionID == "" {
		t.Fatalf("after it was raised: %+v", got.Runs)
	}
}

// New errors wait: they are investigated once there is money again.
func TestSpendLimitHoldsTheErrorWatch(t *testing.T) {
	base := time.Now().UTC()
	b, src := watchBot(t, base, 5)
	src.add("new", 3, base.Add(time.Minute))
	spendTurn(t, b, pricedModel, 10)
	setLimit(t, b, 10, config.SpendLimitStop)
	b.watchErrors(t.Context(), base.Add(20*time.Minute))
	found := b.errorWatch.Get("app").Found
	if len(found) != 1 || !found[0].Pending() || found[0].Note != "" {
		t.Fatalf("found=%+v", found)
	}
	setLimit(t, b, 1000, config.SpendLimitStop)
	b.watchErrors(t.Context(), base.Add(40*time.Minute))
	if found = b.errorWatch.Get("app").Found; found[0].SessionID == "" {
		t.Fatalf("after it was raised: %+v", found)
	}
	WaitIdleForTest(b, 5*time.Second)
}

// A merge that needs an agent ends at once, with the reason, and leaves its turn.
func TestSpendLimitEndsAMergeThatNeedsAFix(t *testing.T) {
	for _, name := range []string{"conflict", "checks"} {
		t.Run(name, func(t *testing.T) {
			b, _ := mergeJobBot(t)
			spendTurn(t, b, pricedModel, 10)
			setLimit(t, b, 10, config.SpendLimitStop)
			job := MergeJob{Project: "app", Owner: "acme", Repo: "app", Number: 1, ActorID: "u1", Status: MergeJobWaitingChecks, StartedAt: time.Now()}
			key := mergeRequestKey("acme", "app", 1)
			b.mergeJobsMu.Lock()
			b.mergeJobs[key] = &mergeJobRuntime{job: job}
			b.mergeJobsMu.Unlock()
			step := b.mergeJobFixCI
			if name == "conflict" {
				if !b.mergeJobFixConflict(key, job, mergeDetailForTest) {
					t.Fatal("it goes on")
				}
			} else if !step(key, job, mergeDetailForTest, "failure") {
				t.Fatal("it goes on")
			}
			got := b.mergeRuntime(key).job
			if got.Status != MergeJobFailed || !strings.Contains(got.Error, "spending limit") {
				t.Fatalf("job=%+v", got)
			}
		})
	}
}

// Calls outside of sessions, and a session whose log is deleted, count too.
func TestSpendLimitCountsOneOffCallsAndDeletedLogs(t *testing.T) {
	b, _ := testAddressBot(t)
	setLimit(t, b, 10, config.SpendLimitStop)
	cli := config.AgentCLI{Agent: grokrun.AgentClaude, Model: pricedModel}
	b.OneOffCLI("app", cli, "Session titles").OnResult(grokrun.Result{Usage: &grokrun.Usage{InputTokens: 4_000_000}})
	b.OneOffCLI("app", cli, "Session titles").OnResult(grokrun.Result{Text: "a title"})                  // did not say what it used
	b.OneOffCLI("app", cli, "Session titles").OnResult(grokrun.Result{Code: 127, Error: "no such file"}) // never ran
	if err := b.history.Append("ask", history.Turn{Prompt: "why", Status: "done", Project: "app", UserID: "u1", User: "Ann", Agent: "claude", Model: pricedModel, Usage: &history.Usage{InputTokens: 6_000_000}}); err != nil {
		t.Fatal(err)
	}
	if err := b.sessions.Set("ask", sessionstore.Entry{Project: "app", SessionKind: sessionstore.SessionKindPRAsk}); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		st, _, err := b.SpendLimit("app")
		if err != nil || st.Dollars != 10 || st.Priced != 2 || st.Unreported != 1 {
			t.Fatalf("st=%+v err=%v", st, err)
		}
		e, _ := b.sessions.Get("ask")
		if err := b.deletePRAskUnit("ask", e); err != nil {
			t.Fatal(err)
		}
		if th, _ := b.history.Get("ask"); len(th.Turns) != 0 {
			t.Fatal("the log is still there")
		}
	}
}

func TestSpendLimitThatCannotBeChecked(t *testing.T) {
	b, _ := testAddressBot(t)
	setLimit(t, b, 10, config.SpendLimitStop)
	dir := filepath.Join(b.cfg.DataDir, "history")
	if err := os.RemoveAll(dir); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(dir, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	b.spendMonths = nil
	b.openSpendLimits(b.cfg.DataDir)
	err := b.requireSpend("app")
	if !errors.Is(err, errSpendUnknown) || strings.Contains(err.Error(), dir) {
		t.Fatalf("err=%v", err)
	}
	setLimit(t, b, 10, config.SpendLimitWarn)
	if err := b.requireSpend("app"); err != nil {
		t.Fatal(err)
	}
}
