package web

import (
	"strings"

	"github.com/acoshift/grokwork/internal/ghpr"
)

const (
	overlapsShown     = 10
	overlapFilesShown = 20
)

// overlapsJSON lists the other sessions of the project that change files this one
// changes too, the ones that conflict first.
func (s *Server) overlapsJSON(project, sessionID string) []map[string]any {
	out := []map[string]any{}
	if s.sessions == nil {
		return out
	}
	for _, o := range s.bot.Overlaps(sessionID) {
		e, ok := s.sessions.Get(o.ThreadID)
		if !ok || !strings.EqualFold(e.Project, project) || e.OwnerOnly() {
			continue
		}
		if len(out) == overlapsShown {
			break
		}
		row := map[string]any{
			"sessionId": o.ThreadID, "goal": strings.TrimSpace(e.Goal), "ownerId": e.OwnerID, "ownerName": e.OwnerName,
			"running": s.bot.ThreadRunning(o.ThreadID), "state": o.State,
			"files": o.Files[:min(len(o.Files), overlapFilesShown)], "fileCount": len(o.Files),
		}
		e.NormalizePRs()
		if pr, ok := e.PrimaryPR(); ok && !ghpr.IsTerminal(pr.State) {
			pr.FillOwnerRepoFromURL()
			row["pr"] = map[string]any{"owner": pr.Owner, "repo": pr.Repo, "number": pr.Number}
		}
		out = append(out, row)
	}
	return out
}
