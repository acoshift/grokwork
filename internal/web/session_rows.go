package web

import (
	"slices"
	"strings"
	"time"

	"github.com/acoshift/grokwork/internal/bot"
	"github.com/acoshift/grokwork/internal/ghpr"
	"github.com/acoshift/grokwork/internal/history"
	"github.com/acoshift/grokwork/internal/sessionstore"
)

// annotateSessionRunning marks rows whose thread has an in-memory active run.
// Lifecycle Label "in_progress" is sticky after a turn ends; Running is the
// live agent job (StatusSnapshot), so a Claude (or Grok) session that is
// actually working shows a distinct "running" badge on the list.
func annotateSessionRunning(threads []history.Summary, b *bot.Bot) {
	if b == nil || len(threads) == 0 {
		return
	}
	snap := b.StatusSnapshot()
	if snap.ActiveCount == 0 {
		return
	}
	busy := make(map[string]struct{}, snap.ActiveCount)
	for _, r := range snap.ActiveRuns {
		if r.ThreadID != "" {
			busy[r.ThreadID] = struct{}{}
		}
	}
	for i := range threads {
		if _, ok := busy[threads[i].ThreadID]; ok {
			threads[i].Running = true
		}
	}
}

// mergeSessionRows adds session-store threads that have no history turns yet,
// and overlays label/PR/case closed state onto every matching history row so
// the sessions list still shows final state after worktree cleanup.
func mergeSessionRows(hist []history.Summary, sessions []sessionstore.Listed) []history.Summary {
	byID := make(map[string]sessionstore.Listed, len(sessions))
	for _, se := range sessions {
		byID[se.ThreadID] = se
	}
	seen := make(map[string]struct{}, len(hist))
	for i := range hist {
		seen[hist[i].ThreadID] = struct{}{}
		if se, ok := byID[hist[i].ThreadID]; ok {
			applySessionOverlay(&hist[i], se)
		}
	}
	for _, se := range sessions {
		if _, ok := seen[se.ThreadID]; ok {
			continue
		}
		row := history.Summary{
			ThreadID:  se.ThreadID,
			Project:   se.Project,
			LastUser:  se.LastUser,
			UpdatedAt: se.UpdatedAt,
			TurnCount: 0,
		}
		applySessionOverlay(&row, se)
		hist = append(hist, row)
	}
	return hist
}

// applySessionOverlay copies lifecycle, ownership, and tracked PRs from a
// session entry onto a list row (history may already have turns / project).
func applySessionOverlay(row *history.Summary, se sessionstore.Listed) {
	if row == nil {
		return
	}
	e := se.Entry
	e.NormalizePRs()
	if row.Project == "" {
		row.Project = e.Project
	}
	if row.LastUser == "" {
		row.LastUser = e.LastUser
	}
	// Prefer the more recent of history turn time vs session UpdatedAt.
	if e.UpdatedAt != "" && (row.UpdatedAt == "" || e.UpdatedAt > row.UpdatedAt) {
		row.UpdatedAt = e.UpdatedAt
	}
	// Sticky goal is list identity; cases fall back to customer title.
	goal := strings.TrimSpace(e.Goal)
	if goal == "" && e.IsCase() {
		goal = strings.TrimSpace(e.CustomerTitle)
	}
	row.Goal = goal
	row.Label = e.EffectiveLabel()
	row.Mode = strings.TrimSpace(e.Mode)
	row.SessionKind = strings.TrimSpace(e.SessionKind)
	row.Phase = e.CasePhase()
	row.Resolution = strings.TrimSpace(e.Resolution)
	row.AllPRsTerminal = e.AllPRsTerminal()
	row.PRsEndedAt = time.Time{}
	if row.AllPRsTerminal {
		for _, p := range e.PRs {
			if p.EndedAt.After(row.PRsEndedAt) {
				row.PRsEndedAt = p.EndedAt
			}
		}
	}
	row.OwnerID = e.OwnerID
	row.CoOwnerIDs = slices.Clone(e.CoOwnerIDs)
	row.PRs = summaryPRs(e.PRs)
}

// summaryPRs copies tracked PRs onto a list row. Display state folds an open
// draft into DRAFT. Checks-failing is reported only while the PR is open.
func summaryPRs(prs []sessionstore.TrackedPR) []history.SummaryPR {
	if len(prs) == 0 {
		return nil
	}
	out := make([]history.SummaryPR, 0, len(prs))
	for _, p := range prs {
		if p.Number <= 0 {
			continue
		}
		state := strings.ToUpper(strings.TrimSpace(p.State))
		if p.IsDraft && (state == "" || state == "OPEN") {
			state = "DRAFT"
		}
		out = append(out, history.SummaryPR{
			Number:  p.Number,
			State:   state,
			Owner:   p.Owner,
			Repo:    p.Repo,
			URL:     p.URL,
			Failing: ghpr.ChecksFailing(p.Checks) && !ghpr.IsTerminal(p.State),
		})
	}
	return out
}

func filterThreadsProject(threads []history.Summary, project string) []history.Summary {
	out := make([]history.Summary, 0, len(threads))
	for _, t := range threads {
		if t.Project == project {
			out = append(out, t)
		}
	}
	return out
}

// projectThreads returns the project's merged sessions, newest first.
// mergeSessionRows appends turn-less sessions after the sorted history
// list, so re-sort before slicing a "recent" prefix.
func (s *Server) projectThreads(project string) []history.Summary {
	threads, err := s.history.List()
	if err != nil {
		threads = nil
	}
	threads = filterThreadsProject(mergeSessionRows(threads, s.sessions.List()), project)
	threads = dropOwnerOnlyRows(threads)
	sortThreadsByUpdated(threads)
	return threads
}

func sortThreadsByUpdated(threads []history.Summary) {
	// RFC3339 UTC sorts lexicographically; empty timestamps sink.
	for i := 1; i < len(threads); i++ {
		for j := i; j > 0; j-- {
			a, b := threads[j-1], threads[j]
			if a.UpdatedAt == "" && b.UpdatedAt != "" || (b.UpdatedAt != "" && a.UpdatedAt < b.UpdatedAt) {
				threads[j-1], threads[j] = b, a
			} else {
				break
			}
		}
	}
}
