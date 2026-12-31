package web

import (
	"errors"
	"net/http"

	"github.com/acoshift/grokwork/internal/audit"
)

// A person's own switch for the ready notices of a whole project. The account is
// always the caller: nothing in the request can name another one.

func (s *Server) userAPIReadyNotices(w http.ResponseWriter, r *http.Request, p userMCPPrincipal) {
	project := r.PathValue("project")
	if err := s.userMCPBrowseEnsureProject(p, project); err != nil {
		s.writeUserAPIResult(w, err, nil)
		return
	}
	s.writeUserAPIResult(w, nil, map[string]any{
		"available": p.ActorID != "" && s.bot.ReadyNoticesAvailable(),
		"all":       s.bot.ReadyNoticesOn(p.ActorID, project),
	})
}

func (s *Server) userAPIReadyNoticesSet(w http.ResponseWriter, r *http.Request, p userMCPPrincipal) {
	args, ok := s.userAPIBody(w, r)
	if !ok {
		return
	}
	project := r.PathValue("project")
	all, ok := args["all"].(bool)
	err := s.userMCPBrowseEnsureProject(p, project)
	switch {
	case err != nil:
	case !ok:
		err = errors.New("all must be true or false")
	default:
		err = s.bot.SetReadyNotices(p.ActorID, project, all)
	}
	s.auditUserP(p, audit.ActionReadyNoticeSet, err, map[string]any{"project": project, "all": all})
	if err != nil {
		if !errors.Is(err, errUserMCPNotFound) {
			err = errors.New(audit.ScrubPaths(err.Error()))
		}
		s.writeUserAPIResult(w, err, nil)
		return
	}
	s.userAPIReadyNotices(w, r, p)
}
