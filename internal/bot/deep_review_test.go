package bot

import (
	"context"
	"encoding/json/v2"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/acoshift/grokwork/internal/agentauth"
	"github.com/acoshift/grokwork/internal/config"
	"github.com/acoshift/grokwork/internal/grokrun"
	"github.com/acoshift/grokwork/internal/inbox"
	"github.com/acoshift/grokwork/internal/quickreview"
	"github.com/acoshift/grokwork/internal/runjournal"
	"github.com/acoshift/grokwork/internal/sessionstore"
)

const deepReply = "I read it all.\n\n```review-findings\n" +
	`{"summary":"Refunds can repeat.","findings":[{"severity":"critical","file":"README.md","line":3,"title":"Pays twice, says @octocat in #7","detail":"See /Users/someone/app"},{"severity":"low","title":"A typo"}],"notCovered":"The worker."}` + "\n```\n"

// deepBot is a bot whose agent replies with what its folder says, and what it sent to GitHub.
type deepBot struct {
	*Bot
	dir string
	mu  sync.Mutex
	gh  []string
	// ghErr makes commenting fail.
	ghErr error
}

func newDeepBot(t *testing.T, capability string) *deepBot {
	t.Helper()
	b, _ := testFixBot(t)
	d := &deepBot{Bot: b, dir: t.TempDir()}
	bin := filepath.Join(d.dir, "claude")
	script := `#!/bin/sh
cd "` + d.dir + `"
cat > prompt
env > env
echo "$@" > args
echo run >> runs
echo '{"type":"system","subtype":"init","session_id":"sess-deep"}'
while [ -e hold ]; do sleep 0.05; done
cat reply
`
	if err := os.WriteFile(bin, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	b.cfg.ClaudeBin = bin
	setAgentSettingsKeepBins(t, b.cfg, config.AgentSettings{Model: "claude-opus-5-high"})
	pc := b.cfg.Projects["app"]
	pc.AllowedUserIDs = []string{"u1", "u2"}
	pc.CapabilityByUser = map[string]string{"u1": capability, "u2": "builder"}
	b.cfg.Projects["app"] = pc
	b.cfg.WebAuth = &config.WebAuthConfig{Enabled: true, MemberDiscordIDs: []string{"u1", "u2"}}
	d.reply(t, deepReply)
	b.SetGHRunner(func(_ context.Context, _, stdin string, args ...string) ([]byte, error) {
		d.mu.Lock()
		defer d.mu.Unlock()
		if joined := strings.Join(args, " "); strings.Contains(joined, "comment") {
			for i, a := range args {
				if a == "--body-file" && args[i+1] != "-" {
					body, _ := os.ReadFile(args[i+1])
					stdin += string(body)
				}
			}
			d.gh = append(d.gh, joined+"\n"+stdin)
			return []byte("https://github.com/acme/app/pull/9#issuecomment-1\n"), d.ghErr
		}
		return nil, errors.New("unexpected gh call")
	})
	return d
}

func (d *deepBot) reply(t *testing.T, text string) {
	t.Helper()
	raw, err := json.Marshal(map[string]any{"type": "result", "subtype": "success", "session_id": "sess-deep", "result": text, "num_turns": 1, "usage": map[string]int{"input_tokens": 5, "output_tokens": 5}})
	if err != nil {
		t.Fatal(err)
	}
	d.write(t, "reply", string(raw)+"\n")
}

func (d *deepBot) write(t *testing.T, name, text string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(d.dir, name), []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
}

func (d *deepBot) read(t *testing.T, name string) string {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(d.dir, name))
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

func (d *deepBot) hold(t *testing.T) (release func()) {
	t.Helper()
	d.write(t, "hold", "")
	release = func() { _ = os.Remove(filepath.Join(d.dir, "hold")) }
	t.Cleanup(release)
	return release
}

func (d *deepBot) start(t *testing.T) string {
	t.Helper()
	res, err := d.StartPRReview(prReviewOpts())
	if err != nil {
		t.Fatal(err)
	}
	return res.ThreadID
}

func (d *deepBot) waitRunning(t *testing.T) {
	t.Helper()
	for range 200 {
		if _, err := os.Stat(filepath.Join(d.dir, "args")); err == nil {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal("the agent did not start")
}

func (d *deepBot) ended(t *testing.T, session string) quickreview.DeepReview {
	t.Helper()
	WaitIdleForTest(d.Bot, 10*time.Second)
	d.drainWG.Wait()
	_, got, ok := d.DeepReviewOf(session)
	if !ok || got.State == quickreview.DeepRunning {
		t.Fatalf("not ended: %+v", got)
	}
	return got
}

func (d *deepBot) notices(t *testing.T, actor string) []string {
	t.Helper()
	items, err := d.inbox.List(actor)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, it := range items {
		if it.Kind != inbox.KindDeepReview || it.UnitID != "" || !strings.HasPrefix(it.URL, "/prs/acme/app/9") {
			t.Fatalf("notice=%+v", it)
		}
		out = append(out, it.Subject)
	}
	return out
}

func TestDeepReviewResult(t *testing.T) {
	t.Setenv("GH_TOKEN", "ghp_secret")
	d := newDeepBot(t, "builder")
	id := d.start(t)
	got := d.ended(t, id)
	if got.State != quickreview.DeepDone || got.Summary != "Refunds can repeat." || len(got.Findings) != 2 || got.NotCovered != "The worker." ||
		got.HeadSHA != prReviewOpts().HeadSHA || got.By != "Alice" || got.Model != "claude-opus-5-high" || got.EndedAt.IsZero() {
		t.Fatalf("%+v", got)
	}
	if strings.Contains(got.Findings[0].Detail, "/Users/") {
		t.Fatalf("a local path in %q", got.Findings[0].Detail)
	}

	// One comment, posted by grokwork, in which nothing reaches anybody.
	if len(d.gh) != 1 || got.Comment != quickreview.CommentPosted || got.CommentURL != "https://github.com/acme/app/pull/9#issuecomment-1" {
		t.Fatalf("gh=%q %+v", d.gh, got)
	}
	if body := d.gh[0]; strings.Contains(body, "@octocat") || strings.Contains(body, "#7") || !strings.Contains(body, "Pays twice") || !strings.Contains(body, "`README.md:3`") {
		t.Fatalf("comment=%s", body)
	}

	// The run could not write to GitHub, and was told what to do.
	if env := d.read(t, "env"); strings.Contains(env, "ghp_secret") || !strings.Contains(env, "GH_CONFIG_DIR=") {
		t.Fatal("gh would find the login of the host")
	}
	for _, want := range []string{"```review-findings", "You only read", "Review exactly commit " + prReviewOpts().HeadSHA} {
		if !strings.Contains(d.read(t, "prompt"), want) {
			t.Fatalf("prompt has no %q", want)
		}
	}
	for _, not := range []string{"next-prompts", "open a PR"} {
		if strings.Contains(d.read(t, "prompt"), not) {
			t.Fatalf("prompt has %q", not)
		}
	}

	// The log has the reply without the block.
	th, err := d.history.Get(id)
	if err != nil || len(th.Turns) != 1 || th.Turns[0].Response != "I read it all." {
		t.Fatalf("%+v %v", th.Turns, err)
	}
	e, _ := d.sessions.Get(id)
	if e.EffectiveLabel() != sessionstore.LabelDone {
		t.Fatalf("%+v", e)
	}
	if n := d.notices(t, "u1"); len(n) != 1 || n[0] != "Deep review: 2 findings (1 high) · acme/app#9" {
		t.Fatalf("notices=%q", n)
	}

	// A question afterwards is no second review.
	d.reply(t, "Because of the lock.")
	if _, err := d.StartContinue(ContinueOpts{ThreadID: id, Prompt: "why?", Actor: Actor{ID: "u1", DisplayName: "Alice"}}); err != nil {
		t.Fatal(err)
	}
	again := d.ended(t, id)
	if again.State != quickreview.DeepDone || again.Summary != got.Summary || len(d.gh) != 1 || strings.Contains(d.read(t, "prompt"), "```review-findings") || !strings.Contains(d.read(t, "prompt"), "You only read") {
		t.Fatalf("%+v gh=%d", again, len(d.gh))
	}
}

func TestDeepReviewWithoutAResult(t *testing.T) {
	d := newDeepBot(t, "builder")
	d.reply(t, "Looks fine to me.")
	id := d.start(t)
	got := d.ended(t, id)
	if got.State != quickreview.DeepFailed || got.Error != "the review ended without a result" || len(d.gh) != 0 {
		t.Fatalf("%+v gh=%q", got, d.gh)
	}
	if n := d.notices(t, "u1"); len(n) != 1 || !strings.HasPrefix(n[0], "Deep review: failed") {
		t.Fatalf("notices=%q", n)
	}
	d.write(t, "reply", `{"type":"result","subtype":"error_during_execution","is_error":true,"session_id":"sess-deep","errors":["the account is out of credit"],"num_turns":1}`+"\n")
	if got = d.ended(t, d.start(t)); got.State != quickreview.DeepFailed || !strings.Contains(got.Error, "out of credit") {
		t.Fatalf("%+v", got)
	}
}

func TestDeepReviewCommentFails(t *testing.T) {
	d := newDeepBot(t, "builder")
	d.ghErr = errors.New("HTTP 403\nmore")
	got := d.ended(t, d.start(t))
	if got.State != quickreview.DeepDone || got.Comment != quickreview.CommentFailed || got.CommentError == "" || got.CommentURL != "https://github.com/acme/app/pull/9#issuecomment-1" && got.CommentURL != "" {
		t.Fatalf("%+v", got)
	}
}

// Only somebody who may write to GitHub leaves something there.
func TestDeepReviewWithoutGitHubWrites(t *testing.T) {
	d := newDeepBot(t, "investigator")
	got := d.ended(t, d.start(t))
	if got.State != quickreview.DeepDone || got.Comment != "" || len(d.gh) != 0 {
		t.Fatalf("%+v gh=%q", got, d.gh)
	}
}

func TestDeepReviewOneAtATime(t *testing.T) {
	d := newDeepBot(t, "builder")
	release := d.hold(t)
	var wg sync.WaitGroup
	ids := make([]string, 5)
	already := make([]bool, 5)
	for i := range ids {
		wg.Go(func() {
			res, err := d.StartPRReview(prReviewOpts())
			if err != nil {
				t.Error(err)
			}
			ids[i], already[i] = res.ThreadID, res.AlreadyRunning
		})
	}
	wg.Wait()
	first := 0
	for i := range ids {
		if ids[i] != ids[0] {
			t.Fatalf("ids=%v", ids)
		}
		if !already[i] {
			first++
		}
	}
	if first != 1 || !d.DeepReviewRunning("app", "acme", "app", 9) {
		t.Fatalf("already=%v", already)
	}
	// It is in no list while it runs.
	if rows := d.collectBoardRows("", "", "", true, 0, time.Now()); len(rows) != 1 || rows[0].ThreadID == ids[0] {
		t.Fatalf("board=%+v", rows)
	}
	release()
	d.ended(t, ids[0])
	if second := d.start(t); second == ids[0] {
		t.Fatal("took the finished one")
	}
}

func TestDeepReviewStopped(t *testing.T) {
	d := newDeepBot(t, "builder")
	d.hold(t)
	id := d.start(t)
	d.waitRunning(t)
	if _, ok := d.CancelRun(id, "Bob"); !ok {
		t.Fatal("not cancelled")
	}
	got := d.ended(t, id)
	if got.State != quickreview.DeepStopped || got.StoppedBy != "Bob" || len(d.gh) != 0 {
		t.Fatalf("%+v", got)
	}
	if n := d.notices(t, "u1"); len(n) != 1 || !strings.HasPrefix(n[0], "Deep review: stopped") {
		t.Fatalf("notices=%q", n)
	}
}

// What cannot start leaves nothing behind.
func TestDeepReviewThatCannotStart(t *testing.T) {
	d := newDeepBot(t, "builder")
	for name, c := range map[string]struct {
		set  func()
		opts func(*PRReviewOpts)
	}{
		"no commit": {func() {}, func(o *PRReviewOpts) { o.HeadSHA = "" }},
		"no model":  {func() {}, func(o *PRReviewOpts) { o.Model = "gpt-9" }},
		"too many": {func() {
			d.cfg.MaxConcurrentRuns = new(1)
			if _, err := d.InjectActiveRunForTest("busy", "app"); err != nil {
				t.Fatal(err)
			}
		}, func(*PRReviewOpts) {}},
	} {
		c.set()
		before := len(d.sessions.List())
		o := prReviewOpts()
		o.State = "MERGED" // nothing to track
		c.opts(&o)
		if _, err := d.StartPRReview(o); err == nil {
			t.Fatalf("%s: started", name)
		}
		_, latest, _ := d.DeepReviews("app", "acme", "app", 9)
		if latest.Session != "" || len(d.sessions.List()) != before {
			t.Fatalf("%s: left %+v", name, latest)
		}
		d.cfg.MaxConcurrentRuns = nil
	}
}

func TestReviewPolicyOnlyReads(t *testing.T) {
	d := newDeepBot(t, "builder")
	if err := d.sessions.Set("rev", sessionstore.Entry{Project: "app", SessionKind: sessionstore.SessionKindPRReview, OwnerID: "u1"}); err != nil {
		t.Fatal(err)
	}
	actor := Actor{ID: "u1"}
	pol := d.resolveRunPolicy("rev", "app", taskItem{threadID: "rev", actor: actor, parsed: Parsed{Kind: KindTask, Prompt: "x"}}, "pr", actor, grokrun.AgentClaude)
	if pol.PrefixKind != "review" || pol.IncludeGHToken || pol.AllowPR || pol.AllowDirectShip || pol.AllowDirectIntegrate || pol.AllowUpload {
		t.Fatalf("%+v", pol)
	}
	caps, ok := mcpBaseCaps(grokrun.AgentClaude, pol, false)
	if !ok || caps.MemoryWrite || caps.RepoOpen || caps.ChecksRun || caps != agentauth.DefaultInvestigateCaps() {
		t.Fatalf("caps=%+v", caps)
	}
}

func seedCutOffReview(t *testing.T, d *deepBot, id, prompt string, attempt int) {
	t.Helper()
	if err := d.runs.Save(&runjournal.Journal{ThreadID: id, Host: d.hostname, Active: &runjournal.TaskRecord{
		ID: "task-1", Status: runjournal.StatusRunning, Prompt: prompt, Project: "app", Source: SourceWeb, Attempt: attempt,
		Actor: runjournal.Actor{ID: "u1", DisplayName: "Alice"}, CreatedAt: time.Now().UTC().Format(time.RFC3339),
	}}); err != nil {
		t.Fatal(err)
	}
}

func (d *deepBot) recovered(t *testing.T, id string) quickreview.DeepReview {
	t.Helper()
	if err := d.RecoverActiveRuns(t.Context()); err != nil {
		t.Fatal(err)
	}
	return d.ended(t, id)
}

func TestDeepReviewAfterARestart(t *testing.T) {
	head := prReviewOpts().HeadSHA
	pr := quickPR("app", "acme", "app", 9)
	running := quickreview.DeepReview{Session: "w_rev", HeadSHA: head, ByID: "u1", By: "Alice", StartedAt: time.Now()}
	entry := sessionstore.Entry{Project: "app", SessionKind: sessionstore.SessionKindPRReview, OwnerID: "u1", OwnerName: "Alice", Goal: "Review acme/app#9: add retry"}
	set := func(t *testing.T, d *deepBot, e sessionstore.Entry) {
		t.Helper()
		if err := d.sessions.Set("w_rev", e); err != nil {
			t.Fatal(err)
		}
	}

	t.Run("goes on", func(t *testing.T) {
		d := newDeepBot(t, "builder")
		set(t, d, entry)
		if err := d.addDeepReview(pr, running); err != nil {
			t.Fatal(err)
		}
		seedCutOffReview(t, d, "w_rev", BuildPRReviewPrompt(prReviewOpts()), 1)
		if got := d.recovered(t, "w_rev"); got.State != quickreview.DeepDone || len(d.gh) != 1 || len(d.notices(t, "u1")) != 1 {
			t.Fatalf("%+v", got)
		}
	})
	t.Run("does not go on", func(t *testing.T) {
		d := newDeepBot(t, "builder")
		set(t, d, entry)
		if err := d.addDeepReview(pr, running); err != nil {
			t.Fatal(err)
		}
		if got := d.recovered(t, "w_rev"); got.State != quickreview.DeepFailed || got.Error != deepRestartError || len(d.notices(t, "u1")) != 1 {
			t.Fatalf("%+v", got)
		}
	})
	t.Run("started by an earlier version", func(t *testing.T) {
		d := newDeepBot(t, "builder")
		old := entry
		old.UpsertPR(sessionstore.TrackedPR{Owner: "acme", Repo: "app", Number: 9, State: "OPEN", HeadSHA: strings.Repeat("b", 40), URL: "https://github.com/acme/app/pull/9"})
		set(t, d, old)
		seedCutOffReview(t, d, "w_rev", "## Task (Review PR from web by Alice)\n- Head SHA: "+head+"\nPost it yourself with `gh pr comment`.\n", 1)
		got := d.recovered(t, "w_rev")
		if got.State != quickreview.DeepDone || got.HeadSHA != head || got.ByID != "u1" || len(d.gh) != 1 {
			t.Fatalf("%+v gh=%q", got, d.gh)
		}
		// Its pull request stays on the board, without the review as its session.
		if rows := d.ListShipBoard("app", "open").Rows; len(rows) != 1 || !rows[0].Imported || rows[0].OwnerID != "" {
			t.Fatalf("rows=%+v", rows)
		}
	})
	t.Run("had ended", func(t *testing.T) {
		d := newDeepBot(t, "builder")
		set(t, d, entry)
		if err := d.addDeepReview(pr, running); err != nil {
			t.Fatal(err)
		}
		d.updateDeepReview("w_rev", func(r *quickreview.DeepReview) bool {
			r.State, r.Summary, r.Comment = quickreview.DeepDone, "Fine.", quickreview.CommentSending
			return true
		})
		seedCutOffReview(t, d, "w_rev", BuildPRReviewPrompt(prReviewOpts()), 1)
		got := d.recovered(t, "w_rev")
		if _, err := os.Stat(filepath.Join(d.dir, "runs")); err == nil {
			t.Fatal("ran again")
		}
		if got.Summary != "Fine." || got.Comment != quickreview.CommentFailed || !strings.Contains(got.CommentError, "restarted") || len(d.gh) != 0 {
			t.Fatalf("%+v", got)
		}
	})
}

// A restart in the middle neither ends the review nor says that it was stopped.
func TestDeepReviewWhileStopping(t *testing.T) {
	d := newDeepBot(t, "builder")
	d.hold(t)
	id := d.start(t)
	d.waitRunning(t)
	d.Stop(t.Context())
	if _, got, _ := d.DeepReviewOf(id); got.State != quickreview.DeepRunning || got.StoppedBy != "" {
		t.Fatalf("%+v", got)
	}
	if n := d.notices(t, "u1"); len(n) != 0 {
		t.Fatalf("notices=%q", n)
	}
}

func TestFixDeepFindings(t *testing.T) {
	d := newDeepBot(t, "builder")
	opts := FixFindingsOpts{Deep: true, Project: "app", Actor: Actor{ID: "u1", DisplayName: "Alice"}, Owner: "acme", Repo: "app", Number: 9, HeadSHA: prReviewOpts().HeadSHA}
	if _, err := d.StartFixFindings(opts); !errors.Is(err, ErrNoDeepFindings) {
		t.Fatal(err)
	}
	id := d.start(t)
	d.ended(t, id)
	old := opts
	old.HeadSHA = strings.Repeat("c", 40)
	if _, err := d.StartFixFindings(old); !errors.Is(err, ErrDeepReviewOld) {
		t.Fatal(err)
	}
	res, err := d.StartFixFindings(opts)
	if err != nil {
		t.Fatal(err)
	}
	if got := d.ended(t, id); got.FixSession != res.ThreadID || res.ThreadID == id {
		t.Fatalf("%+v %+v", got, res)
	}
	if p := d.read(t, "prompt"); !strings.Contains(p, "A deep review of pull request acme/app#9") || !strings.Contains(p, "Pays twice") {
		t.Fatalf("prompt=%s", p)
	}
}

// The checkout of a review goes with its run: it tracks no pull request whose end would
// take it away.
func TestDeepReviewWorktreeGoes(t *testing.T) {
	d := newDeepBot(t, "builder")
	repo, _ := d.cfg.ProjectPath("app")
	for _, args := range [][]string{{"init", "-q", "-b", "main"}, {"config", "user.email", "a@example.com"}, {"config", "user.name", "a"}, {"commit", "-q", "--allow-empty", "-m", "first"}} {
		if _, err := gitOutput(t.Context(), repo, args...); err != nil {
			t.Fatal(err)
		}
	}
	d.cfg.WorktreeIsolation = new(true)
	id := d.start(t)
	if got := d.ended(t, id); got.State != quickreview.DeepDone {
		t.Fatalf("%+v", got)
	}
	e, _ := d.sessions.Get(id)
	if list, err := gitOutput(t.Context(), repo, "worktree", "list"); err != nil || strings.Contains(list, id) || sessionHasWorktree(e) || e.SessionID == "" {
		t.Fatalf("worktrees=%s entry=%+v err=%v", list, e, err)
	}
	// A question makes it again, and goes on in the same conversation.
	if _, err := d.StartContinue(ContinueOpts{ThreadID: id, Prompt: "why?", Actor: Actor{ID: "u1", DisplayName: "Alice"}}); err != nil {
		t.Fatal(err)
	}
	d.ended(t, id)
	if args := d.read(t, "args"); !strings.Contains(args, "--resume sess-deep") {
		t.Fatalf("args=%s", args)
	}
	if th, _ := d.history.Get(id); len(th.Turns) != 2 || th.Turns[1].Error != "" {
		t.Fatalf("%+v", th.Turns)
	}
}
