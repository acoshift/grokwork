package web

import (
	"cmp"
	"maps"
	"strconv"
	"strings"

	"github.com/acoshift/grokwork/internal/bot"
	"github.com/acoshift/grokwork/internal/config"
	"github.com/acoshift/grokwork/internal/ghpr"
	"github.com/acoshift/grokwork/internal/history"
	"github.com/acoshift/grokwork/internal/sessionstore"
)

// prFacts are the tracked pull requests that one viewer may see, for lists that
// show the state of each. It is built once for a request, from memory.
type prFacts struct {
	s    *Server
	rows map[string]bot.ShipPRRow
}

func prFactKey(project, owner, repo string, n int) string {
	return project + "\x00" + bot.GitHubKey(owner, repo, n)
}

// prFactsFor reads the board of every project that p may see, or of project only.
// The caller has checked project.
func (s *Server) prFactsFor(p userMCPPrincipal, project string) *prFacts {
	if project != "" {
		return s.prFactsAmong([]string{project})
	}
	if config.RoleAtLeast(p.Role, config.WebRoleAdmin) {
		return s.prFactsAmong(nil)
	}
	return s.prFactsAmong(append([]string{}, s.cfg.ProjectsVisibleTo(p.ActorID, p.Role)...))
}

// prFactsAmong is prFactsFor these projects. Nil means every project.
func (s *Server) prFactsAmong(projects []string) *prFacts {
	f := &prFacts{s: s, rows: map[string]bot.ShipPRRow{}}
	if s.bot == nil {
		return f
	}
	for _, r := range s.bot.ListShipBoardAmong("", "all", projects).Rows {
		if r.GHOwner != "" && r.GHRepo != "" && r.Number > 0 {
			f.rows[prFactKey(r.Project, r.GHOwner, r.GHRepo, r.Number)] = r
		}
	}
	return f
}

func (f *prFacts) row(project, owner, repo string, n int) (bot.ShipPRRow, bool) {
	r, ok := f.rows[prFactKey(project, owner, repo, n)]
	return r, ok
}

// add puts the facts of a pull request on row when it is known.
func (f *prFacts) add(row map[string]any, project, owner, repo string, n int) {
	if r, ok := f.row(project, owner, repo, n); ok {
		row["facts"] = f.s.prFactsJSON(r)
	}
}

// list is the pull requests of a session row, with their facts.
func (f *prFacts) list(project string, prs []history.SummaryPR) []map[string]any {
	out := userMCPSessionListPRs(prs)
	for i, pr := range prs {
		tracked := sessionstore.TrackedPR{Owner: pr.Owner, Repo: pr.Repo, Number: pr.Number, URL: pr.URL}
		tracked.FillOwnerRepoFromURL()
		f.add(out[i], project, tracked.Owner, tracked.Repo, pr.Number)
	}
	return out
}

// ofSession is list for the id of a session. The caller has checked that it may be seen.
func (f *prFacts) ofSession(threadID string) []map[string]any {
	e, ok := f.s.sessions.Get(threadID)
	if !ok {
		return []map[string]any{}
	}
	e.NormalizePRs()
	return f.list(e.Project, summaryPRs(e.PRs))
}

// describe adds to a session row what a list shows beside its pull requests.
func (f *prFacts) describe(row map[string]any, t history.Summary) {
	row["prs"] = f.list(t.Project, t.PRs)
	e, ok := f.s.sessions.Get(t.ThreadID)
	if !ok {
		return
	}
	row["ownerName"] = e.OwnerName
	if n := openQuestionCount(e); n > 0 {
		row["openQuestionCount"] = n
	}
	// A direct ship has no pull request, so this is all that says it is on the
	// main branch.
	if e.ShippedAt != "" {
		row["shippedAt"] = e.ShippedAt
	}
}

func openQuestionCount(e sessionstore.Entry) int {
	n := 0
	for _, q := range e.OpenQuestions {
		if q.Status == "" || q.Status == "open" {
			n++
		}
	}
	return n
}

// prFactsJSON is what a list needs to show how far a pull request is. What is not
// known is left out, so that it is never taken for "no".
func (s *Server) prFactsJSON(r bot.ShipPRRow) map[string]any {
	out := map[string]any{"state": strings.ToLower(r.State), "status": bot.ShipRowStatus(r), "ready": r.Ready}
	if state := checksState(r); state != "" {
		out["checks"] = state
	}
	maps.Copy(out, checkCounts(r.Checks))
	if state := reviewState(r); state != "" {
		out["review"] = state
	}
	// A team verdict does not count on GitHub, so it has a name of its own.
	if r.TeamRollup != "" && r.TeamRollup != "none" {
		out["teamReview"] = r.TeamRollup
	}
	switch r.MergeState {
	case "", "calculating", "UNKNOWN":
	default:
		out["conflicts"] = r.MergeState == "DIRTY" || r.MergeState == "CONFLICTING"
		out["mergeState"] = r.MergeState
	}
	if r.MergeJob.Active() {
		out["merging"] = true
	}
	if r.Old {
		out["old"] = true
	}
	if !ghpr.IsTerminal(r.State) {
		if q := s.bot.QuickReviewFor(r.Project, r.GHOwner, r.GHRepo, r.Number); q.HeadSHA != "" && strings.EqualFold(q.HeadSHA, r.HeadSHA) {
			out["findings"] = len(q.Review.Findings)
		}
		if n := s.bot.RowReviewNeed(r); n.Need != "" {
			out["need"] = n.Need
		}
	}
	return out
}

// checksState joins GitHub's checks with those of this server: passed, failed,
// running, none, or empty when it is not known.
func checksState(r bot.ShipPRRow) string {
	known := strings.TrimSpace(r.Checks)
	switch {
	case ghpr.ChecksFailing(known) || r.ServerChecks == bot.ServerChecksFailed:
		return "failed"
	case ghpr.ChecksPending(known) || r.ServerChecks == bot.ServerChecksRunning:
		return "running"
	case known == "" || r.ServerChecks == bot.ServerChecksMissing || r.ServerChecks == bot.ServerChecksStopped:
		return ""
	case strings.EqualFold(known, "none") && r.ServerChecks == bot.ServerChecksNone:
		return "none"
	}
	return "passed"
}

// checkCounts reads the numbers of GitHub's summary ("✓ 3 · ✗ 1 · … 2"). Without a
// summary there are none.
func checkCounts(summary string) map[string]any {
	out := map[string]any{}
	names := map[string]string{"✓": "checksPassed", "✗": "checksFailed", "…": "checksRunning"}
	fields := strings.Fields(summary)
	for i := range len(fields) - 1 {
		name, ok := names[fields[i]]
		if n, err := strconv.Atoi(fields[i+1]); ok && err == nil {
			out[name] = n
		}
	}
	return out
}

// reviewState is what GitHub counts, and a request for changes by the team.
func reviewState(r bot.ShipPRRow) string {
	switch decision := strings.ToUpper(strings.TrimSpace(r.Review)); {
	case r.ChangesRequested:
		return "changes"
	case decision == "APPROVED":
		return "approved"
	case decision == "REVIEW_REQUIRED":
		return "waiting"
	case cmp.Or(decision, r.Checks) == "":
		return "" // nobody has asked GitHub yet
	}
	return "none"
}
