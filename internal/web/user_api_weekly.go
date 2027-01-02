package web

import (
	"errors"
	"log"
	"maps"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/acoshift/grokwork/internal/audit"
	"github.com/acoshift/grokwork/internal/bot"
	"github.com/acoshift/grokwork/internal/weekly"
)

// userAPIWeekly answers for the week that ?week=2006-01-02 is in, or the current one.
func (s *Server) userAPIWeekly(w http.ResponseWriter, r *http.Request, p userMCPPrincipal) {
	project := strings.TrimSpace(r.URL.Query().Get("project"))
	if project != "" {
		if err := s.userMCPBrowseEnsureProject(p, project); err != nil {
			s.writeUserAPIResult(w, err, nil)
			return
		}
	}
	now := time.Now()
	week := now
	if raw := strings.TrimSpace(r.URL.Query().Get("week")); raw != "" {
		at, err := time.Parse(time.DateOnly, raw)
		if err != nil {
			s.writeUserAPIResult(w, errors.New("week must be a date, like 2026-01-05"), nil)
			return
		}
		if at.Before(now) {
			week = at
		}
	}
	q := bot.WeeklyQuery{Week: week, Now: now, Project: project}
	if visible := s.visibleProjectSetFor(p.ActorID, p.Role); visible != nil {
		q.Among = slices.AppendSeq([]string{}, maps.Keys(visible))
	}
	sum, err := s.bot.WeeklySummary(q)
	if err != nil {
		log.Printf("error: weekly summary: %v", err)
		writeUserAPIError(w, http.StatusInternalServerError, "internal", "the weekly summary failed")
		return
	}
	last := make(map[string]weekly.Row, len(sum.Last.Projects))
	for _, row := range sum.Last.Projects {
		last[row.Project] = row
	}
	projects := make([]map[string]any, 0, len(sum.Projects))
	for _, row := range sum.Projects {
		projects = append(projects, weeklyRowJSON(row, last[row.Project]))
	}
	merges := make([]map[string]any, 0, len(sum.Merges))
	for _, m := range sum.Merges {
		merges = append(merges, map[string]any{
			"project": m.Project, "owner": m.Owner, "repo": m.Repo, "number": m.Number, "title": m.Title, "at": m.At,
		})
	}
	writeUserAPIJSON(w, http.StatusOK, map[string]any{
		"from": sum.From.Format(time.DateOnly), "to": sum.To.AddDate(0, 0, -1).Format(time.DateOnly),
		"current": sum.Current, "readyNow": sum.ReadyNow,
		"total": weeklyRowJSON(sum.Total, sum.Last.Total), "projects": projects, "merges": merges,
		"notice": s.weeklyNoticeJSON(p),
	})
}

func (s *Server) weeklyNoticeJSON(p userMCPPrincipal) map[string]any {
	return map[string]any{
		"available": p.ActorID != "" && s.bot.WeeklyNoticeAvailable(),
		"on":        s.bot.WeeklyNoticeOn(p.ActorID),
	}
}

func weeklyRowJSON(row, before weekly.Row) map[string]any {
	out := weeklyNumbersJSON(row)
	out["before"] = weeklyNumbersJSON(before)
	return out
}

func weeklyNumbersJSON(r weekly.Row) map[string]any {
	wait := func(w weekly.Wait) map[string]any {
		return map[string]any{
			"count": w.Count, "minimum": w.Minimum,
			"typical": int64(w.Typical.Seconds()), "longest": int64(w.Longest.Seconds()), "total": int64(w.Total.Seconds()),
		}
	}
	return map[string]any{
		"project": r.Project, "empty": r.Empty(),
		"merged": r.Merged, "undated": r.Undated, "shipped": r.Shipped,
		"toMerge": wait(r.ToMerge), "toReply": wait(r.ToReply),
		"runs": r.Runs, "rework": r.Rework, "reworkMinimum": r.Unsure,
		"dollars": r.Spend.Dollars, "priced": r.Spend.Priced, "unpriced": r.Spend.Unpriced, "unreported": r.Unreported,
	}
}

// userAPIWeeklyNoticeSet is the caller's own switch. Nothing in the request can name
// another account.
func (s *Server) userAPIWeeklyNoticeSet(w http.ResponseWriter, r *http.Request, p userMCPPrincipal) {
	args, ok := s.userAPIBody(w, r)
	if !ok {
		return
	}
	on, ok := args["on"].(bool)
	err := errors.New("on must be true or false")
	if ok {
		err = s.bot.SetWeeklyNotice(p.ActorID, on)
	}
	s.auditUserP(p, audit.ActionWeeklyNoticeSet, err, map[string]any{"on": on})
	if err != nil {
		s.writeUserAPIResult(w, errors.New(audit.ScrubPaths(err.Error())), nil)
		return
	}
	writeUserAPIJSON(w, http.StatusOK, s.weeklyNoticeJSON(p))
}
