// Package weekly adds up one week of work for each project: what was merged, how long
// work waited for a person, how much of it was rework, and what it cost.
//
// It is arithmetic over records that exist already. No model is asked, and no text
// that somebody wrote changes a number. What the records cannot answer is counted as
// unknown or makes the number a minimum. It is never counted as zero.
package weekly

import (
	"cmp"
	"slices"
	"strings"
	"time"

	"github.com/acoshift/grokwork/internal/ghpr"
	"github.com/acoshift/grokwork/internal/sessionstore"
	"github.com/acoshift/grokwork/internal/spend"
)

// queuedGap is how soon after a run the next one starts when its message was already
// waiting. Nobody was waited for then.
const queuedGap = 10 * time.Second

// Start is the Monday, 00:00 UTC, of t's week. UTC, like the months of the spend page.
func Start(t time.Time) time.Time {
	t = t.UTC()
	return time.Date(t.Year(), t.Month(), t.Day()-(int(t.Weekday())+6)%7, 0, 0, 0, 0, time.UTC)
}

// Window is a span of time. To is not part of it.
type Window struct{ From, To time.Time }

func (w Window) has(t time.Time) bool { return !t.Before(w.From) && t.Before(w.To) }

// Unit is what the summary needs of a session. Leave out private ones.
type Unit struct {
	ThreadID  string
	Project   string
	PRs       []PR
	ShippedAt time.Time
	// Review is a session that only reviews a pull request. Its runs change nothing.
	Review bool
}

// PR is a pull request as one session knows it.
type PR struct {
	sessionstore.TrackedPR
	// AskedAt is when a person asked grokwork for the merge. Zero when nobody did.
	AskedAt time.Time
}

// Query says what to add up.
type Query struct {
	Window
	// Project limits the summary to one. Empty means every visible one.
	Project string
	// Visible reports whether the viewer has access to a project. Nil means all.
	// Nothing of any other project gets into a sum.
	Visible func(project string) bool
	// Since is when grokwork began to store the times of merges. What ended without
	// one ended before.
	Since time.Time
}

func (q Query) covers(project string) bool {
	return (q.Project == "" || project == q.Project) && (q.Visible == nil || q.Visible(project))
}

// Wait is how long something waited. Typical is the median: one pull request that
// was forgotten for a month says little about the others.
type Wait struct {
	Count                   int
	Typical, Longest, Total time.Duration
	// Minimum means that some waits began before they were recorded.
	Minimum bool

	all []time.Duration
}

func (w *Wait) add(d time.Duration, minimum bool) {
	w.all = append(w.all, d)
	w.Minimum = w.Minimum || minimum
}

func (w *Wait) finish() {
	w.Count = len(w.all)
	if w.Count == 0 {
		return
	}
	slices.Sort(w.all)
	w.Longest = w.all[w.Count-1]
	w.Typical = (w.all[(w.Count-1)/2] + w.all[w.Count/2]) / 2
	for _, d := range w.all {
		w.Total += d
	}
	w.all = nil
}

// Row is the week of one project, or of all of them.
type Row struct {
	Project string
	// Merged counts pull requests. Undated ones merged at a time nobody stored, which
	// can be in this window.
	Merged, Undated int
	// Shipped counts sessions that pushed to the main branch without a pull request,
	// by their last push, which is the only one that is stored.
	Shipped int
	// ToMerge is the time from a pull request's last commit being ready to merge until
	// a person asked for the merge. It covers the merged ones where both are known.
	ToMerge Wait
	// ToReply is the time from the end of a run until the next message of a person in
	// the same session.
	ToReply Wait
	// Runs are those that may change code. Rework counts the ones in a session whose
	// pull request was open already, and is a minimum when Unsure is set.
	Runs, Rework int
	Unsure       bool
	// Spend is from the spend package, so it agrees with the spend page.
	Spend spend.Row
	// Unreported counts the runs that did not say what they used.
	Unreported int
}

// Empty reports that nothing happened.
func (r Row) Empty() bool {
	return r.Merged == 0 && r.Shipped == 0 && r.ToReply.Count == 0 && r.Runs == 0 && r.Spend.Turns == 0 && r.Unreported == 0
}

// SpendMinimum reports that some runs cost an amount nobody knows.
func (r Row) SpendMinimum() bool { return r.Spend.Unpriced > 0 || r.Unreported > 0 }

// Merge is one pull request that was merged.
type Merge struct {
	Project, Owner, Repo string
	Number               int
	Title                string
	At                   time.Time
}

// Report is the summary of one window.
type Report struct {
	Total    Row
	Projects []Row
	// Merges has the newest first.
	Merges []Merge
}

// Build adds up the window. logs must reach back to its start.
func Build(units []Unit, logs Turns, p spend.Pricer, q Query) (Report, error) {
	var out Report
	rows := map[string]*Row{}
	// each calls fn for the total and for the project, so the two cannot drift apart.
	each := func(project string, fn func(*Row)) {
		r := rows[project]
		if r == nil {
			r = &Row{Project: project}
			rows[project] = r
		}
		fn(r)
		fn(&out.Total)
	}

	prs := map[[2]string]PR{}
	for _, u := range units {
		if !q.covers(u.Project) {
			continue
		}
		if q.has(u.ShippedAt) {
			each(u.Project, func(r *Row) { r.Shipped++ })
		}
		for _, pr := range u.PRs {
			if key := pr.PRKey(); key != "" && strings.EqualFold(strings.TrimSpace(pr.State), "MERGED") {
				k := [2]string{u.Project, key}
				prs[k] = both(prs[k], pr)
			}
		}
		if !u.Review {
			addRuns(u, logs.byThread[u.ThreadID], q, each)
		}
	}
	for k, pr := range prs {
		project := k[0]
		switch {
		case pr.EndedAt.IsZero():
			if lastCommit(pr).Before(q.To) && (q.Since.IsZero() || q.Since.After(q.From)) {
				each(project, func(r *Row) { r.Undated++ })
			}
		case q.has(pr.EndedAt):
			each(project, func(r *Row) { r.Merged++ })
			if d, minimum, ok := mergeWait(pr, q.Since); ok {
				each(project, func(r *Row) { r.ToMerge.add(d, minimum) })
			}
			out.Merges = append(out.Merges, Merge{Project: project, Owner: pr.Owner, Repo: pr.Repo, Number: pr.Number, Title: pr.Title, At: pr.EndedAt})
		}
	}

	cost, err := spend.Build(logs.within(q.Window), p, spend.Query{Project: q.Project, Visible: q.Visible})
	if err != nil {
		return Report{}, err
	}
	for _, r := range cost.ByProject {
		each(r.Key, func(*Row) {})
		rows[r.Key].Spend = r
	}
	out.Total.Spend = cost.Total
	for t := range logs.all() {
		if t.unreported && q.has(t.end) && q.covers(t.turn.Project) {
			each(t.turn.Project, func(r *Row) { r.Unreported++ })
		}
	}

	out.Total.ToMerge.finish()
	out.Total.ToReply.finish()
	for _, r := range rows {
		r.ToMerge.finish()
		r.ToReply.finish()
		if !r.Empty() || r.Undated > 0 {
			out.Projects = append(out.Projects, *r)
		}
	}
	slices.SortFunc(out.Projects, func(a, b Row) int {
		return cmp.Or(cmp.Compare(b.Merged+b.Shipped, a.Merged+a.Shipped), cmp.Compare(b.Runs, a.Runs), cmp.Compare(a.Project, b.Project))
	})
	slices.SortFunc(out.Merges, func(a, b Merge) int {
		return cmp.Or(b.At.Compare(a.At), cmp.Compare(a.Repo, b.Repo), cmp.Compare(b.Number, a.Number))
	})
	return out, nil
}

// both is what two sessions know of the same pull request.
func both(a, b PR) PR {
	if a.Number == 0 {
		return b
	}
	if a.EndedAt.IsZero() || !b.EndedAt.IsZero() && b.EndedAt.Before(a.EndedAt) {
		a.EndedAt = b.EndedAt
	}
	if a.ReadyAt.IsZero() || strings.EqualFold(b.ReadySHA, a.HeadSHA) && !strings.EqualFold(a.ReadySHA, a.HeadSHA) {
		a.ReadyAt, a.ReadySHA = b.ReadyAt, b.ReadySHA
	}
	if a.CreatedAt.IsZero() {
		a.CreatedAt = b.CreatedAt
	}
	if b.HeadAt.After(a.HeadAt) {
		a.HeadAt = b.HeadAt
	}
	a.Title = cmp.Or(a.Title, b.Title)
	return a
}

// lastCommit is when the newest commit came, as far as that is known.
func lastCommit(pr PR) time.Time {
	if pr.HeadAt.After(pr.CreatedAt) {
		return pr.HeadAt
	}
	return pr.CreatedAt
}

// mergeWait is how long pr was ready until a person decided to merge it. ok is false
// when it was never seen ready, which also happens when somebody asks for the merge
// while checks still run.
func mergeWait(pr PR, since time.Time) (d time.Duration, minimum, ok bool) {
	if pr.ReadyAt.IsZero() || pr.ReadyAt.After(pr.EndedAt) {
		return 0, false, false
	}
	asked := !pr.AskedAt.Before(pr.ReadyAt) && pr.AskedAt.Before(pr.EndedAt)
	// The merge queue can add commits after it was asked. What waited before is the
	// commit that was ready.
	if !strings.EqualFold(pr.ReadySHA, pr.HeadSHA) && !(asked && pr.HeadAt.After(pr.AskedAt)) {
		return 0, false, false
	}
	end := pr.EndedAt
	if asked {
		end = pr.AskedAt
	}
	// Recorded from the first look on: it may have been ready for long by then.
	return end.Sub(pr.ReadyAt), lastCommit(pr).Before(since), true
}

func addRuns(u Unit, turns []logTurn, q Query, each func(string, func(*Row))) {
	for i, t := range turns {
		if t.turn.Project != u.Project {
			continue
		}
		if t.code && q.has(t.end) {
			rework, unsure := isRework(u, t.start)
			each(u.Project, func(r *Row) {
				r.Runs++
				if rework {
					r.Rework++
				}
				r.Unsure = r.Unsure || unsure
			})
		}
		if i == 0 || !t.asked || !q.has(t.start) {
			continue
		}
		before := turns[i-1].end
		if d := t.start.Sub(before); d >= queuedGap && !finished(u, Window{before, t.start}) {
			each(u.Project, func(r *Row) { r.ToReply.add(d, false) })
		}
	}
}

// finished reports whether the session's work ended in w. A message after that is new
// work, and nothing waited for it.
func finished(u Unit, w Window) bool {
	return w.has(u.ShippedAt) || slices.ContainsFunc(u.PRs, func(pr PR) bool { return w.has(pr.EndedAt) })
}

// isRework reports whether a pull request of the session was open when the run began.
// unsure means that the records do not say.
func isRework(u Unit, start time.Time) (rework, unsure bool) {
	for _, pr := range u.PRs {
		switch {
		case pr.CreatedAt.IsZero():
			unsure = true
		case start.Before(pr.CreatedAt):
		case !ghpr.IsTerminal(pr.State), start.Before(pr.EndedAt), start.Before(pr.HeadAt):
			return true, false
		case pr.EndedAt.IsZero():
			unsure = true
		}
	}
	return false, unsure
}
