package web

import (
	"context"
	"net/http"
	"time"

	"github.com/acoshift/grokwork/internal/bot"
	"github.com/acoshift/grokwork/internal/config"
	"github.com/acoshift/grokwork/internal/ghpr"
	"github.com/acoshift/grokwork/internal/reviewstore"
)

// openIssuesTTL is how long a count from the last list of issues is worth showing.
const openIssuesTTL = time.Hour

// openIssueCount is what the last list of a repository's open issues had.
type openIssueCount struct {
	n  int
	at time.Time
}

func issueListKey(project string, ref config.GitHubRepoRef, state string) string {
	return project + "\x00" + ref.Owner + "\x00" + ref.Repo + "\x00" + state
}

// noteOpenIssues keeps the number of open issues that a list has just shown.
func (s *Server) noteOpenIssues(project string, ref config.GitHubRepoRef, issues []ghpr.IssueInfo) {
	s.issueListMu.Lock()
	defer s.issueListMu.Unlock()
	if s.openIssues == nil {
		s.openIssues = map[string]openIssueCount{}
	}
	s.openIssues[issueListKey(project, ref, "open")] = openIssueCount{n: len(issues), at: time.Now()}
}

// overviewCounts are the numbers beside the sections of a project. It asks nobody: what
// is not in memory is left out.
func (s *Server) overviewCounts(project string) map[string]any {
	out := map[string]any{}
	if n, atLeast, ok := s.knownOpenIssues(project); ok {
		out["openIssues"] = n
		if atLeast {
			out["openIssuesAtLeast"] = true
		}
	}
	if s.deploys != nil && s.cfg.ProjectDeployEnabled(project) {
		out["deploysRunning"] = s.deploys.ActiveCountFor(project)
	}
	if s.bot == nil {
		return out
	}
	if st := s.bot.Schedules(); st != nil {
		n := 0
		for _, x := range st.List(project) {
			if !x.Paused {
				n++
			}
		}
		out["schedulesActive"] = n
	}
	if st := s.bot.ErrorWatch(); st != nil && s.cfg.ProjectErrorWatch(project).Enabled {
		n, since := 0, time.Now().Add(-24*time.Hour)
		for _, f := range st.Get(project).Found {
			if f.FoundAt.After(since) {
				n++
			}
		}
		out["newErrors"] = n
	}
	return out
}

// knownOpenIssues adds up the repositories of a project. It knows nothing while one of
// them is missing, because the sum would be too low.
func (s *Server) knownOpenIssues(project string) (n int, atLeast, ok bool) {
	catalog, err := s.cfg.ProjectRepoCatalogWith(context.Background(), project, nil)
	if err != nil || len(catalog) == 0 {
		return 0, false, false
	}
	s.issueListMu.Lock()
	defer s.issueListMu.Unlock()
	for _, ref := range catalog {
		c, found := s.openIssues[issueListKey(project, ref, "open")]
		if !found || time.Since(c.at) > openIssuesTTL {
			return 0, false, false
		}
		n += c.n
		atLeast = atLeast || c.n >= issueListLimit
	}
	return n, atLeast, true
}

// userAPICounts are the numbers in the navigation, over every project that p may see.
func (s *Server) userAPICounts(w http.ResponseWriter, _ *http.Request, p userMCPPrincipal) {
	out := map[string]any{}
	if s.bot != nil {
		q := bot.CaseBoardQuery{}
		if !config.RoleAtLeast(p.Role, config.WebRoleAdmin) {
			q.Among = append([]string{}, s.cfg.ProjectsVisibleTo(p.ActorID, p.Role)...)
		}
		out["casesOpen"] = s.bot.ListCaseBoardQuery(q).OpenTotal
	}
	if store := s.reviewsStore(); store != nil && p.ActorID != "" {
		out["reviewsWaiting"] = s.pendingReviewCount(p, store, "")
	}
	writeUserAPIJSON(w, http.StatusOK, out)
}

// pendingReviewCount is how many team reviews wait for p.
func (s *Server) pendingReviewCount(p userMCPPrincipal, store *reviewstore.Store, project string) int {
	n := 0
	for _, req := range store.ListForReviewerAny(s.reviewerLookupIDs(p.ActorID), project, reviewstore.StatusPending) {
		if s.userMCPReviewVisible(p, req.Project) {
			n++
		}
	}
	return n
}
