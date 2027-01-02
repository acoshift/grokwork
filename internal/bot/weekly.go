package bot

import (
	"cmp"
	"errors"
	"fmt"
	"log"
	"slices"
	"strings"
	"time"

	"github.com/acoshift/grokwork/internal/config"
	"github.com/acoshift/grokwork/internal/history"
	"github.com/acoshift/grokwork/internal/inbox"
	"github.com/acoshift/grokwork/internal/readynotice"
	"github.com/acoshift/grokwork/internal/sessionstore"
	"github.com/acoshift/grokwork/internal/weekly"
)

// The weekly summary: a page for everybody, and a notice each Monday for those who
// asked for it. What the numbers mean is in internal/weekly.

const (
	weeklyInitialDelay = 3 * time.Minute
	weeklyInterval     = 10 * time.Minute
	// weeklyNoticeAfter is how long after a week's end its notice goes out. A merge is
	// seen by a poll, which can come ten minutes late.
	weeklyNoticeAfter = 30 * time.Minute
)

func (b *Bot) openWeekly(dataDir string) {
	b.weeklyLogs = weekly.NewLogs(b.history, b.quickReviews, askedByPerson)
	st, err := weekly.Open(dataDir, time.Now())
	if err != nil {
		log.Printf("error: weekly notices are unavailable: %v", err)
		return
	}
	b.weeklyNotices = st
}

// askedByPerson is Actor.asked for a stored turn. Without web auth a person has no id.
func askedByPerson(t history.Turn) bool {
	return t.UserID != "0" && (t.Via == "" || t.Via == ViaMCP)
}

// WeeklyQuery asks for the summary of one week.
type WeeklyQuery struct {
	// Week is any moment in it.
	Week time.Time
	Now  time.Time
	// Project limits it to one.
	Project string
	// Among are the projects of the viewer. Nil means all.
	Among []string
}

// WeeklySummary is one week, next to the one before.
type WeeklySummary struct {
	From, To time.Time
	// Current means that the week is not over. Before then covers the same part of the
	// week before.
	Current bool
	Before  weekly.Window
	weekly.Report
	Last weekly.Report
	// ReadyNow counts what waits for a person to merge it now. Only in the current
	// week: a wait that is not over is in no other number.
	ReadyNow int
}

// WeeklySummary adds up a week. It reads logs that changed, so do not hold a thread's
// lock.
func (b *Bot) WeeklySummary(q WeeklyQuery) (WeeklySummary, error) {
	from := weekly.Start(q.Week)
	out := WeeklySummary{From: from, To: from.AddDate(0, 0, 7)}
	out.Before = weekly.Window{From: from.AddDate(0, 0, -7), To: from}
	if b == nil || b.sessions == nil || b.history == nil || b.weeklyLogs == nil {
		return out, errors.New("the weekly summary is not available")
	}
	if out.Current = q.Now.Before(out.To); out.Current {
		out.Before.To = out.Before.From.Add(max(q.Now.Sub(from), 0))
	}
	logs, err := b.weeklyLogs.From(out.Before.From)
	if err != nil {
		return out, err
	}
	wq := weekly.Query{Project: q.Project, Since: b.weeklyNotices.State().Since, Window: weekly.Window{From: from, To: out.To}}
	if q.Among != nil {
		wq.Visible = func(project string) bool { return slices.Contains(q.Among, project) }
	}
	units := b.weeklyUnits()
	if out.Report, err = weekly.Build(units, logs, b.cfg, wq); err != nil {
		return out, err
	}
	wq.Window = out.Before
	if out.Last, err = weekly.Build(units, logs, b.cfg, wq); err != nil {
		return out, err
	}
	if out.Current {
		for _, r := range b.ListShipBoardAmong(q.Project, "ready", q.Among).Rows {
			if !r.MergeJob.Active() {
				out.ReadyNow++
			}
		}
	}
	return out, nil
}

// weeklyUnits are the sessions that the project shares. Private ones are left out.
func (b *Bot) weeklyUnits() []weekly.Unit {
	merged := b.mergedJobs()
	var out []weekly.Unit
	for _, l := range b.sessions.List() {
		if l.OwnerOnly() {
			continue
		}
		l.NormalizePRs()
		u := weekly.Unit{ThreadID: l.ThreadID, Project: strings.TrimSpace(l.Project), Review: l.IsPRReview()}
		if at, ok := sessionstore.ParseStamp(l.ShippedAt); ok {
			u.ShippedAt = at
		}
		for _, pr := range l.PRs {
			u.PRs = append(u.PRs, weekly.PR{TrackedPR: pr, AskedAt: merged[mergeRequestKey(pr.Owner, pr.Repo, pr.Number)].StartedAt})
		}
		out = append(out, u)
	}
	return out
}

// noteReady stores that r's commit is ready to merge since now, on every session that
// tracks it.
func (b *Bot) noteReady(r ShipPRRow) {
	now := time.Now().UTC()
	_, units := b.prPeople(r.Project, r.GHOwner, r.GHRepo, r.Number)
	for _, id := range units {
		if _, _, err := b.sessions.Patch(id, func(e *sessionstore.Entry) {
			e.NormalizePRs()
			for i := range e.PRs {
				if prMatches(e.PRs[i], r.GHOwner, r.GHRepo, r.Number) {
					e.PRs[i].ReadySHA, e.PRs[i].ReadyAt = r.HeadSHA, now
				}
			}
		}); err != nil {
			log.Printf("warn: ready time thread=%s: %v", id, err)
		}
	}
}

// fillPREnds looks up once when older pull requests were merged, in the record of the
// merges that grokwork did itself. The others stay unknown: a session's timeline says
// when grokwork heard of a merge, which can be weeks later.
func (b *Bot) fillPREnds() {
	if b.weeklyNotices == nil || b.weeklyNotices.State().Filled {
		return
	}
	merged := b.mergedJobs()
	ends := map[string]map[string]time.Time{}
	for _, l := range b.sessions.List() {
		l.NormalizePRs()
		for _, pr := range l.PRs {
			job, ok := merged[mergeRequestKey(pr.Owner, pr.Repo, pr.Number)]
			if !ok || !strings.EqualFold(pr.State, "MERGED") || !pr.EndedAt.IsZero() {
				continue
			}
			if ends[l.ThreadID] == nil {
				ends[l.ThreadID] = map[string]time.Time{}
			}
			ends[l.ThreadID][pr.PRKey()] = job.UpdatedAt
		}
	}
	n, err := b.sessions.StampPREnds(ends)
	if err != nil {
		log.Printf("error: weekly summary: store when pull requests were merged: %v", err)
		return
	}
	log.Printf("weekly summary: found when %d older pull requests were merged", n)
	if err := b.weeklyNotices.Update(func(st *weekly.State) bool { st.Filled = true; return true }); err != nil {
		log.Printf("warn: weekly summary: %v", err)
	}
}

// mergedJobs are the merges that went through the merge queue.
func (b *Bot) mergedJobs() map[string]MergeJob {
	out := map[string]MergeJob{}
	b.mergeJobsMu.Lock()
	defer b.mergeJobsMu.Unlock()
	for key, rt := range b.mergeJobs {
		if rt.job.Status == MergeJobMerged {
			out[key] = rt.job
		}
	}
	return out
}

// WeeklyNoticeAvailable reports whether people can ask for the notice. Without web auth
// there is nobody to name.
func (b *Bot) WeeklyNoticeAvailable() bool {
	return b != nil && b.weeklyNotices != nil && b.inbox != nil && b.cfg.WebAuthEnabled()
}

// WeeklyNoticeOn reports whether the account gets it.
func (b *Bot) WeeklyNoticeOn(actorID string) bool {
	if b == nil {
		return false
	}
	_, on := b.weeklyNotices.State().People[readynotice.ActorKey(actorID)]
	return on
}

// SetWeeklyNotice turns the account's own notice on or off. The first one comes when
// the current week is over.
func (b *Bot) SetWeeklyNotice(actorID string, on bool) error {
	id := readynotice.ActorKey(actorID)
	if !b.WeeklyNoticeAvailable() || id == "" {
		return errors.New("weekly notices are not available here")
	}
	return b.weeklyNotices.Update(func(st *weekly.State) bool {
		if _, was := st.People[id]; was == on {
			return false
		}
		if on {
			st.People[id] = weekly.Start(time.Now()).AddDate(0, 0, -7)
		} else {
			delete(st.People, id)
		}
		return true
	})
}

// RewriteWeeklyNotice moves a linked login's choice onto its account.
func (b *Bot) RewriteWeeklyNotice(alias, account string) error {
	if b == nil {
		return nil
	}
	b.weeklyNoticeMu.Lock()
	defer b.weeklyNoticeMu.Unlock()
	return b.weeklyNotices.RewriteActor(alias, account)
}

func (b *Bot) startWeekly() {
	b.weeklyOnce.Do(func() {
		go func() {
			ctx := b.bgContext()
			for delay := weeklyInitialDelay; sleepCtx(ctx, delay); delay = weeklyInterval {
				b.fillPREnds()
				b.sendWeeklyNotices(time.Now())
			}
		}()
	})
}

// sendWeeklyNotices tells each person who asked about the last week that is over, once.
// Of several weeks that were missed, only the last one is told. The record is saved
// first, so a crash in between can lose a notice and never repeat one.
func (b *Bot) sendWeeklyNotices(now time.Time) {
	if !b.WeeklyNoticeAvailable() {
		return
	}
	week := weekly.Start(now.Add(-weeklyNoticeAfter)).AddDate(0, 0, -7)
	b.weeklyNoticeMu.Lock()
	defer b.weeklyNoticeMu.Unlock()
	for id, last := range b.weeklyNotices.State().People {
		if !last.Before(week) {
			continue
		}
		var sum WeeklySummary
		// Access can be taken away after the switch was turned on.
		role, ok := b.cfg.ResolveWebRoleForConfig(id)
		if ok {
			var err error
			if sum, err = b.WeeklySummary(WeeklyQuery{Week: week, Now: now, Among: projectsAmong(b.cfg, id, role)}); err != nil {
				log.Printf("warn: weekly notice: %v", err)
				continue // the next pass tries again
			}
		}
		still := false
		if err := b.weeklyNotices.Update(func(st *weekly.State) bool {
			if _, still = st.People[id]; still {
				st.People[id] = week
			}
			return still
		}); err != nil {
			log.Printf("error: weekly notice: %v", err)
			continue
		}
		if !ok || !still || sum.Total.Empty() {
			continue
		}
		if err := b.QueueInbox(id, inbox.KindWeekly, "Weekly summary · "+weekName(sum), weeklyLine(sum.Total), "/weekly?week="+week.Format(time.DateOnly), "", ""); err != nil {
			log.Printf("warn: weekly notice actor=%s: %v", id, err)
		}
	}
}

// projectsAmong is WeeklyQuery.Among for an account. Nil means every project, so
// somebody without any gets an empty list.
func projectsAmong(cfg *config.Config, id string, role config.WebRole) []string {
	if config.RoleAtLeast(role, config.WebRoleAdmin) {
		return nil
	}
	return append([]string{}, cfg.ProjectsVisibleTo(id, role)...)
}

func weekName(s WeeklySummary) string {
	return s.From.Format("2 Jan") + " to " + s.To.AddDate(0, 0, -1).Format("2 Jan")
}

// weeklyLine is the week in one line, without any text that somebody wrote.
func weeklyLine(r weekly.Row) string {
	atLeast := func(min bool) string {
		if min {
			return "at least "
		}
		return ""
	}
	parts := []string{fmt.Sprintf("%s%d pull request%s merged", atLeast(r.Undated > 0), r.Merged, plural(r.Merged))}
	if r.Shipped > 0 {
		parts = append(parts, fmt.Sprintf("%d session%s shipped without one", r.Shipped, plural(r.Shipped)))
	}
	if r.ToMerge.Count > 0 {
		parts = append(parts, "typical wait for a merge "+atLeast(r.ToMerge.Minimum)+roughly(r.ToMerge.Typical))
	}
	if r.ToReply.Count > 0 {
		parts = append(parts, "typical wait for a reply "+roughly(r.ToReply.Typical))
	}
	if r.Runs > 0 {
		parts = append(parts, fmt.Sprintf("rework in %s%d of %d run%s", atLeast(r.Unsure), r.Rework, r.Runs, plural(r.Runs)))
	}
	switch {
	case r.Spend.HasCost():
		parts = append(parts, fmt.Sprintf("%s$%.2f spent", atLeast(r.SpendMinimum()), r.Spend.Dollars))
	case r.SpendMinimum():
		parts = append(parts, "cost not known")
	}
	line := strings.Join(parts, ", ") + "."
	return strings.ToUpper(line[:1]) + line[1:]
}

// roughly is a wait in words, with one unit.
func roughly(d time.Duration) string {
	unit := func(n int, name string) string { return fmt.Sprintf("%d %s%s", n, name, plural(n)) }
	switch {
	case d < time.Minute:
		return "under a minute"
	case d < time.Hour:
		return unit(int(d.Minutes()), "minute")
	case d < 48*time.Hour:
		return unit(int(d.Hours()), "hour")
	}
	return unit(cmp.Or(int(d.Hours()/24), 1), "day")
}
