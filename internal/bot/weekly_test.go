package bot

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/acoshift/grokwork/internal/config"
	"github.com/acoshift/grokwork/internal/ghpr"
	"github.com/acoshift/grokwork/internal/history"
	"github.com/acoshift/grokwork/internal/inbox"
	"github.com/acoshift/grokwork/internal/readynotice"
	"github.com/acoshift/grokwork/internal/sessionstore"
	"github.com/acoshift/grokwork/internal/weekly"
)

func weeklyBot(t *testing.T) *Bot {
	t.Helper()
	b := followBot(t)
	b.cfg.WebAuth.MemberDiscordIDs = []string{"u1", "u2"}
	return b
}

func ranAt(t *testing.T, b *Bot, id string, at time.Time) {
	t.Helper()
	if err := b.history.Append(id, history.Turn{
		At: at.UTC().Format(time.RFC3339), UserID: "u1", Project: "app", RunKind: "fix", Status: "done", Agent: "claude", Model: "m",
		Prompt: "PROMPT TEXT", Response: "REPLY TEXT", Elapsed: "1m 0s",
	}); err != nil {
		t.Fatal(err)
	}
	// A log is as new as its last run, also when a test is in the future.
	if at.After(time.Now()) {
		if err := os.Chtimes(filepath.Join(b.cfg.DataDir, "history", id+".json"), at, at); err != nil {
			t.Fatal(err)
		}
	}
}

func weeklyRows(t *testing.T, b *Bot, actor string) (out []inbox.Item) {
	t.Helper()
	items, err := b.Inbox().List(actor)
	if err != nil {
		t.Fatal(err)
	}
	for _, i := range items {
		if i.Kind == inbox.KindWeekly {
			out = append(out, i)
		}
	}
	return out
}

func TestWeeklyNoticeOncePerWeek(t *testing.T) {
	b := weeklyBot(t)
	thisWeek := weekly.Start(time.Now())
	next := thisWeek.AddDate(0, 0, 7)
	putPR(t, b, "a", sessionstore.Entry{Project: "app"})
	ranAt(t, b, "a", thisWeek.Add(-time.Hour)) // last week
	ranAt(t, b, "a", thisWeek.Add(time.Hour))  // this week
	want := func(step string, now time.Time, n int) {
		t.Helper()
		for range 2 {
			b.sendWeeklyNotices(now)
		}
		if got := weeklyRows(t, b, "u1"); len(got) != n {
			t.Fatalf("%s: %d notices, want %d: %+v", step, len(got), n, got)
		}
	}
	want("off by default", next.Add(time.Hour), 0)
	if err := b.SetWeeklyNotice("u1", true); err != nil {
		t.Fatal(err)
	}
	want("turning it on is not news", thisWeek.Add(2*time.Hour), 0)
	want("the week has just ended", next.Add(10*time.Minute), 0)
	want("monday", next.Add(time.Hour), 1)
	got := weeklyRows(t, b, "u1")[0]
	if got.URL != "/weekly?week="+thisWeek.Format(time.DateOnly) || !strings.Contains(got.Body, "rework in 0 of 1 run,") || strings.Contains(got.Subject+got.Body, "TEXT") {
		t.Fatalf("%+v", got)
	}

	// A restart repeats nothing.
	b.openWeekly(b.cfg.DataDir)
	want("after a restart", next.Add(2*time.Hour), 1)
	want("an empty week", next.AddDate(0, 0, 7).Add(time.Hour), 1)

	// Three weeks with work while the service was down: only the last one is told.
	for i := range 3 {
		ranAt(t, b, "a", next.AddDate(0, 0, 7*(i+1)).Add(time.Hour))
	}
	want("missed weeks", next.AddDate(0, 0, 28).Add(50*time.Hour), 2)
	if len(weeklyRows(t, b, "u2")) != 0 {
		t.Fatal("somebody who did not ask got one")
	}
	if err := b.SetWeeklyNotice("u1", false); err != nil {
		t.Fatal(err)
	}
	ranAt(t, b, "a", next.AddDate(0, 0, 28).Add(time.Hour))
	want("off again", next.AddDate(0, 0, 35).Add(time.Hour), 2)
}

// What the account may see is read when the notice goes out, not when it was turned on.
func TestWeeklyNoticeReadsAccessAgain(t *testing.T) {
	b := weeklyBot(t)
	thisWeek := weekly.Start(time.Now())
	monday := thisWeek.AddDate(0, 0, 7).Add(time.Hour)
	putPR(t, b, "a", sessionstore.Entry{Project: "app"})
	ranAt(t, b, "a", thisWeek.Add(time.Hour))
	for _, id := range []string{"u1", "u2"} {
		if err := b.SetWeeklyNotice(id, true); err != nil {
			t.Fatal(err)
		}
	}
	pc := b.cfg.Projects["app"]
	old := pc.AllowedUserIDs
	pc.AllowedUserIDs = []string{"u3"}
	b.cfg.Projects["app"] = pc
	b.cfg.WebAuth.MemberDiscordIDs = []string{"u1"}
	b.sendWeeklyNotices(monday)
	if a, c := weeklyRows(t, b, "u1"), weeklyRows(t, b, "u2"); len(a)+len(c) != 0 {
		t.Fatalf("no project: %+v, no role: %+v", a, c)
	}
	// Access that comes back does not bring old weeks.
	pc.AllowedUserIDs = old
	b.cfg.Projects["app"] = pc
	b.cfg.WebAuth.MemberDiscordIDs = []string{"u1", "u2"}
	b.sendWeeklyNotices(monday)
	if a, c := weeklyRows(t, b, "u1"), weeklyRows(t, b, "u2"); len(a)+len(c) != 0 {
		t.Fatalf("%+v %+v", a, c)
	}
}

// The record is saved first, so a notice that cannot be recorded is not sent.
func TestWeeklyNoticeIsStoredBeforeItIsSent(t *testing.T) {
	b := weeklyBot(t)
	thisWeek := weekly.Start(time.Now())
	putPR(t, b, "a", sessionstore.Entry{Project: "app"})
	ranAt(t, b, "a", thisWeek.Add(time.Hour))
	if err := b.SetWeeklyNotice("u1", true); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(b.cfg.DataDir, "weekly-summary.json")
	if err := os.Remove(file); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(file, "x"), 0o755); err != nil {
		t.Fatal(err)
	}
	b.sendWeeklyNotices(thisWeek.AddDate(0, 0, 7).Add(time.Hour))
	if got := weeklyRows(t, b, "u1"); len(got) != 0 {
		t.Fatalf("sent without a record: %+v", got)
	}
}

func TestWeeklyNoticeNeedsAccounts(t *testing.T) {
	b := weeklyBot(t)
	b.cfg.WebAuth = nil
	if b.WeeklyNoticeAvailable() || b.SetWeeklyNotice("u1", true) == nil {
		t.Fatal("available without web auth")
	}
}

// Private sessions are left out, and a PR review is no work on the pull request.
func TestWeeklyUnits(t *testing.T) {
	b := weeklyBot(t)
	putPR(t, b, "shared", sessionstore.Entry{Project: "app"})
	putPR(t, b, "chat", sessionstore.Entry{Project: "app", SessionKind: sessionstore.SessionKindProjectAgent, OwnerID: "u1"})
	putPR(t, b, "ask", sessionstore.Entry{Project: "app", SessionKind: sessionstore.SessionKindPRAsk, OwnerID: "u1"})
	putPR(t, b, "review", sessionstore.Entry{Project: "app", SessionKind: sessionstore.SessionKindPRReview})
	got := map[string]bool{}
	for _, u := range b.weeklyUnits() {
		got[u.ThreadID] = u.Review
	}
	if len(got) != 2 || got["shared"] || !got["review"] {
		t.Fatalf("%v", got)
	}
}

// The time of a merge comes from GitHub, and the time of being ready from the poll.
func TestWeeklyTimesAreRecorded(t *testing.T) {
	b := weeklyBot(t)
	now := time.Now()
	putPR(t, b, "a", readyEntry(1, now.Add(-time.Hour), nil))
	first := func() sessionstore.TrackedPR {
		e, _ := b.sessions.Get("a")
		return e.PRs[0]
	}
	b.notifyReadyPRs()
	if !first().ReadyAt.IsZero() {
		t.Fatal("ready before GitHub said that it can be merged")
	}
	rememberMerge(t, b, 1, "CLEAN")
	b.notifyReadyPRs()
	ready := first()
	if ready.ReadySHA != "head" || time.Since(ready.ReadyAt) > time.Minute {
		t.Fatalf("%+v", ready)
	}
	b.notifyReadyPRs()
	if !first().ReadyAt.Equal(ready.ReadyAt) {
		t.Fatal("the same commit became ready twice")
	}
	end := now.Add(-time.Minute).UTC().Truncate(time.Second)
	if err := b.applyPRInfo(nil, "a", ghpr.Info{
		Owner: "acme", Repo: "app", Number: 1, URL: ready.URL, Title: "Change", State: "MERGED", HeadSHA: "head",
		CreatedAt: ready.CreatedAt, EndedAt: end, ReadAt: now,
	}); err != nil {
		t.Fatal(err)
	}
	if pr := first(); !pr.EndedAt.Equal(end) || !pr.ReadyAt.Equal(ready.ReadyAt) {
		t.Fatalf("%+v", pr)
	}
}

func TestFillPREnds(t *testing.T) {
	b := weeklyBot(t)
	done := time.Date(2026, 3, 4, 5, 6, 7, 0, time.UTC)
	merged := func(e *sessionstore.Entry) { e.PRs[0].State = "MERGED" }
	putPR(t, b, "queue", readyEntry(1, done.Add(-time.Hour), merged))
	putPR(t, b, "github", readyEntry(2, done.Add(-time.Hour), merged))
	b.mergeJobs = map[string]*mergeJobRuntime{mergeRequestKey("acme", "app", 1): {job: MergeJob{
		Owner: "acme", Repo: "app", Number: 1, Status: MergeJobMerged, StartedAt: done.Add(-time.Minute), UpdatedAt: done,
	}}}
	b.fillPREnds()
	a, _ := b.sessions.Get("queue")
	c, _ := b.sessions.Get("github")
	if !a.PRs[0].EndedAt.Equal(done) || !c.PRs[0].EndedAt.IsZero() || !b.weeklyNotices.State().Filled {
		t.Fatalf("queue=%v github=%v", a.PRs[0].EndedAt, c.PRs[0].EndedAt)
	}
	if a.UpdatedAt != done.Add(-time.Hour).Format(time.RFC3339) {
		t.Fatal("looking up a date counted as activity")
	}
}

// The week before is cut at the same moment while the week runs.
func TestWeeklySummaryComparesTheSamePart(t *testing.T) {
	b := weeklyBot(t)
	week := weekly.Start(time.Now())
	now := week.Add(50 * time.Hour)
	putPR(t, b, "a", sessionstore.Entry{Project: "app"})
	ranAt(t, b, "a", week.AddDate(0, 0, -7).Add(40*time.Hour))
	ranAt(t, b, "a", week.AddDate(0, 0, -7).Add(60*time.Hour))
	sum, err := b.WeeklySummary(WeeklyQuery{Week: now, Now: now})
	if err != nil || !sum.Current || sum.Last.Total.Runs != 1 {
		t.Fatalf("%+v %v", sum, err)
	}
	if sum, err = b.WeeklySummary(WeeklyQuery{Week: week, Now: now.AddDate(0, 0, 7)}); err != nil || sum.Current || sum.Last.Total.Runs != 2 {
		t.Fatalf("%+v %v", sum, err)
	}
	if got := projectsAmong(b.cfg, "nobody", config.WebRoleMember); got == nil || len(got) != 0 {
		t.Fatalf("somebody without a project sees %v", got)
	}
}

func TestRewriteWeeklyNotice(t *testing.T) {
	b := weeklyBot(t)
	if err := b.SetWeeklyNotice("google:g1", true); err != nil {
		t.Fatal(err)
	}
	if err := b.RewriteWeeklyNotice("google:g1", "u1"); err != nil {
		t.Fatal(err)
	}
	if st := b.weeklyNotices.State(); len(st.People) != 1 || st.People[readynotice.ActorKey("u1")].IsZero() {
		t.Fatalf("%+v", st)
	}
}
