package bot

import (
	"strings"
	"testing"
	"time"

	"github.com/acoshift/grokwork/internal/config"
	"github.com/acoshift/grokwork/internal/history"
	"github.com/acoshift/grokwork/internal/inbox"
	"github.com/acoshift/grokwork/internal/schedule"
	"github.com/acoshift/grokwork/internal/sessionstore"
)

// scheduleBot has one daily schedule of u1, saved at at and due an hour later.
func scheduleBot(t *testing.T, at time.Time, edit func(*schedule.Draft)) (*Bot, schedule.Schedule) {
	t.Helper()
	b, _ := testAddressBot(t)
	t.Cleanup(func() { WaitIdleForTest(b, 5*time.Second) })
	b.cfg.WebAuth = &config.WebAuthConfig{
		Enabled: true, MemberDiscordIDs: []string{"u1"}, Features: config.WebAuthFeatures{StartSessions: true},
	}
	pc := b.cfg.Projects["app"]
	pc.AllowedUserIDs = []string{"u1"}
	b.cfg.Projects["app"] = pc
	d := schedule.Draft{
		Name: "Daily deps", Prompt: "Update the dependencies",
		When: schedule.Cadence{Every: schedule.Daily, Time: at.UTC().Add(time.Hour).Format("15:04"), Zone: "UTC"},
	}
	if edit != nil {
		edit(&d)
	}
	s, err := b.schedules.Save("app", "", d, "u1", "One", at)
	if err != nil {
		t.Fatal(err)
	}
	return b, s
}

func scheduleNow(t *testing.T, b *Bot, id string) schedule.Schedule {
	t.Helper()
	s, err := b.schedules.Get("app", id)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

var scheduleBase = time.Now().UTC().Truncate(time.Hour)

func TestSessionKeepsItsScheduleAfterARun(t *testing.T) {
	next := sessionstore.Entry{}
	preserveWorkflowFields(&next, sessionstore.Entry{ScheduleID: "sch_1", FilesOnly: true})
	if next.ScheduleID != "sch_1" || !next.FilesOnly {
		t.Fatalf("next=%+v", next)
	}
}

func TestScheduleStartsOnceWhenDue(t *testing.T) {
	b, s := scheduleBot(t, scheduleBase, nil)
	b.runDueSchedules(scheduleBase.Add(59 * time.Minute))
	if n := len(scheduleNow(t, b, s.ID).Runs); n != 0 {
		t.Fatalf("%d runs before the time", n)
	}
	// Five days late: grokwork was down. That is one run, not five.
	late := scheduleBase.Add(5*24*time.Hour + 90*time.Minute)
	for range 3 {
		b.runDueSchedules(late)
	}
	got := scheduleNow(t, b, s.ID)
	if len(got.Runs) != 1 || got.Runs[0].SessionID == "" || got.Runs[0].Error != "" {
		t.Fatalf("runs=%+v", got.Runs)
	}
	if want := scheduleBase.Add(6*24*time.Hour + time.Hour); !got.NextAt.Equal(want) {
		t.Fatalf("next=%s, want %s", got.NextAt, want)
	}
	e, ok := b.sessions.Get(got.Runs[0].SessionID)
	if !ok || e.OwnerID != "u1" || e.Goal != "Daily deps" || e.ScheduleID != s.ID {
		t.Fatalf("session=%+v", e)
	}
	WaitIdleForTest(b, 5*time.Second)
	th, err := b.history.Get(got.Runs[0].SessionID)
	if err != nil || len(th.Turns) == 0 {
		t.Fatalf("history: %+v %v", th, err)
	}
	for _, want := range []string{"Update the dependencies", `schedule "Daily deps"`, "Nobody is watching"} {
		if !strings.Contains(th.Turns[0].Prompt, want) {
			t.Errorf("prompt lacks %q", want)
		}
	}
}

func TestSchedulePromptNamesOpenPullRequests(t *testing.T) {
	b, s := scheduleBot(t, scheduleBase, nil)
	for id, state := range map[string]string{"old-open": "OPEN", "old-merged": "MERGED"} {
		e := sessionstore.Entry{Project: "app"}
		e.UpsertPR(sessionstore.TrackedPR{Owner: "acme", Repo: "app", Number: len(id), State: state, URL: "https://github.com/acme/app/pull/" + id})
		if err := b.sessions.Set(id, e); err != nil {
			t.Fatal(err)
		}
		s.AddRun(schedule.Run{SessionID: id})
	}
	p := b.schedulePrompt(s)
	if !strings.Contains(p, "pull/old-open") || strings.Contains(p, "pull/old-merged") || !strings.Contains(p, s.LastSession()) {
		t.Fatalf("prompt=%s", p)
	}
}

func TestScheduleSkips(t *testing.T) {
	due := scheduleBase.Add(time.Hour)
	ran := func(b *Bot, id string) {
		if _, err := b.schedules.Update("app", id, func(s *schedule.Schedule) error {
			s.AddRun(schedule.Run{At: scheduleBase, SessionID: "earlier"})
			return nil
		}); err != nil {
			t.Fatal(err)
		}
	}
	spent := func(b *Bot, model string) {
		if err := b.history.Append("earlier", history.Turn{
			At: due.Format(time.RFC3339), Prompt: "p", Status: "done", Project: "app", Model: model,
			Usage: &history.Usage{InputTokens: 1_000_000},
		}); err != nil {
			t.Fatal(err)
		}
	}
	for _, tc := range []struct {
		name  string
		limit float64
		setup func(b *Bot, id string)
		want  string
	}{
		{"last run is going", 0, func(b *Bot, id string) {
			ran(b, id)
			if err := SeedActiveRunForTest(b, "earlier", "app", "p", ""); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { FinishRunForTest(b, "earlier") })
		}, "still going"},
		{"limit used up", 5, func(b *Bot, id string) { ran(b, id); spent(b, "claude-haiku-5-5-high") }, "used up"},
		{"limit not used up", 5.01, func(b *Bot, id string) { ran(b, id); spent(b, "claude-haiku-5-5-high") }, ""},
		// Without a price the limit would never be reached, so it does not run.
		{"no price", 5, func(b *Bot, id string) { ran(b, id); spent(b, "claude-opus-5-6-low") }, "not known: claude-opus-5-6-low"},
		{"no usage reported", 5, func(b *Bot, id string) {
			ran(b, id)
			if err := b.history.Append("earlier", history.Turn{At: due.Format(time.RFC3339), Prompt: "p", Status: "done", Project: "app", Model: "grok-4.5-low"}); err != nil {
				t.Fatal(err)
			}
		}, "not known: grok-4.5-low"},
		{"inactive project", 0, func(b *Bot, id string) {
			if err := b.cfg.SetProjectDisabled("app", true); err != nil {
				t.Fatal(err)
			}
		}, "inactive"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b, s := scheduleBot(t, scheduleBase, func(d *schedule.Draft) { d.LimitUSD = tc.limit })
			b.cfg.ModelRates = map[string]config.ModelRate{"claude-haiku-5-5": {InputPerMTok: new(5.0)}}
			tc.setup(b, s.ID)
			b.runDueSchedules(due)
			got := scheduleNow(t, b, s.ID)
			last := got.Runs[len(got.Runs)-1]
			if tc.want == "" {
				if last.SessionID == "" || last.Skipped != "" {
					t.Fatalf("run=%+v", last)
				}
				return
			}
			if !strings.Contains(last.Skipped, tc.want) || last.SessionID != "" || got.Paused || !got.NextAt.After(due) {
				t.Fatalf("run=%+v next=%s", last, got.NextAt)
			}
			if _, err := b.RunScheduleNow("app", s.ID, "u1"); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("by hand: %v", err)
			}
		})
	}
}

// The runs have the access that the owner has now, not the one from when it was saved.
func TestScheduleStopsWithoutItsOwnersAccess(t *testing.T) {
	for name, take := range map[string]func(*config.ProjectConfig){
		"no access": func(pc *config.ProjectConfig) { pc.AllowedUserIDs = []string{"u2"} },
		"no longer ships": func(pc *config.ProjectConfig) {
			pc.CapabilityByUser = map[string]string{"u1": "investigator"}
		},
	} {
		t.Run(name, func(t *testing.T) {
			b, s := scheduleBot(t, scheduleBase, nil)
			pc := b.cfg.Projects["app"]
			take(&pc)
			b.cfg.Projects["app"] = pc
			for range 2 {
				b.runDueSchedules(scheduleBase.Add(time.Hour))
			}
			got := scheduleNow(t, b, s.ID)
			if !got.Paused || !strings.Contains(got.Stopped, "owner") || len(got.Runs) != 0 {
				t.Fatalf("%+v", got)
			}
			if items, err := b.Inbox().List("u1"); err != nil || len(items) != 1 || items[0].Kind != inbox.KindScheduleStopped {
				t.Fatalf("inbox=%+v %v", items, err)
			}
			if _, err := b.RunScheduleNow("app", s.ID, "u2"); err == nil {
				t.Fatal("another person ran it with access that is gone")
			}
		})
	}
}

func TestScheduleWaitsForASlot(t *testing.T) {
	b, s := scheduleBot(t, scheduleBase, nil)
	b.cfg.MaxConcurrentRuns = new(1)
	if err := SeedActiveRunForTest(b, "busy", "app", "p", ""); err != nil {
		t.Fatal(err)
	}
	due := scheduleBase.Add(time.Hour)
	b.runDueSchedules(due)
	if got := scheduleNow(t, b, s.ID); len(got.Runs) != 0 || !got.NextAt.Equal(due) {
		t.Fatalf("it did not wait: %+v", got)
	}
	FinishRunForTest(b, "busy")
	b.runDueSchedules(due.Add(time.Minute))
	if got := scheduleNow(t, b, s.ID); len(got.Runs) != 1 || got.Runs[0].SessionID == "" {
		t.Fatalf("runs=%+v", got.Runs)
	}
}

func TestScheduleByHandKeepsTheNextTime(t *testing.T) {
	b, s := scheduleBot(t, scheduleBase, nil)
	id, err := b.RunScheduleNow("app", s.ID, "u2")
	if err != nil {
		t.Fatal(err)
	}
	got := scheduleNow(t, b, s.ID)
	if !got.NextAt.Equal(s.NextAt) || len(got.Runs) != 1 || got.Runs[0].By != "u2" {
		t.Fatalf("%+v", got)
	}
	if e, _ := b.sessions.Get(id); e.OwnerID != "u1" {
		t.Fatalf("owner=%q", e.OwnerID)
	}
}

func TestScheduleHoldsStill(t *testing.T) {
	due := scheduleBase.Add(time.Hour)
	b, s := scheduleBot(t, scheduleBase, nil)
	check := func(why string) {
		t.Helper()
		b.runDueSchedules(due)
		if got := scheduleNow(t, b, s.ID); len(got.Runs) != 0 || !got.NextAt.Equal(due) {
			t.Fatalf("%s: %+v", why, got)
		}
	}
	b.EnableReadyGate()
	check("before the last process is recovered")
	b.SetReady(true)
	b.cfg.WebAuth.Features.StartSessions = false
	check("with sessions switched off")
	b.cfg.WebAuth.Features.StartSessions = true
	if _, err := b.schedules.Update("app", s.ID, func(s *schedule.Schedule) error { s.Paused = true; return nil }); err != nil {
		t.Fatal(err)
	}
	check("paused")
}

func TestCheckSchedule(t *testing.T) {
	b, _ := scheduleBot(t, scheduleBase, nil)
	for _, ok := range []string{"", "fix", "investigate", "operate"} {
		if err := b.CheckSchedule("app", "u1", ok, ""); err != nil {
			t.Errorf("%q: %v", ok, err)
		}
	}
	if err := b.CheckSchedule("app", "u1", "dance", ""); err == nil {
		t.Error("unknown mode")
	}
	if err := b.CheckSchedule("app", "u1", "", "no-such-model"); err == nil {
		t.Error("unknown model")
	}
	pc := b.cfg.Projects["app"]
	pc.CapabilityByUser = map[string]string{"u1": "investigator"}
	b.cfg.Projects["app"] = pc
	if err := b.CheckSchedule("app", "u1", "investigate", ""); err == nil {
		t.Error("someone who cannot ship may schedule")
	}
}
