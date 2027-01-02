package web

import (
	"net/http"

	"github.com/acoshift/grokwork/internal/bot"
	"github.com/acoshift/grokwork/internal/config"
)

func (s *Server) visibleProjectSetFor(userID string, role config.WebRole) map[string]struct{} {
	if config.RoleAtLeast(role, config.WebRoleAdmin) {
		return nil
	}
	if s.cfg == nil {
		return map[string]struct{}{}
	}
	names := s.cfg.ProjectsVisibleTo(userID, role)
	set := make(map[string]struct{}, len(names))
	for _, n := range names {
		set[n] = struct{}{}
	}
	return set
}

// statusVisibleHTTP is statusVisible for handlers with *http.Request (SSE).
func (s *Server) statusVisibleHTTP(r *http.Request) bot.StatusSnapshot {
	userID, role := s.sessionIdentityHTTP(r)
	return s.filterStatusVisible(s.bot.StatusSnapshot(), userID, role)
}

func (s *Server) sessionIdentityHTTP(r *http.Request) (userID string, role config.WebRole) {
	if s == nil || s.cfg == nil || !s.cfg.WebAuthEnabled() {
		return "", config.WebRoleAdmin
	}
	sess := sessionFromContext(r.Context())
	if sess == nil {
		sess = s.sessionFromRequest(r)
	}
	if sess == nil {
		return "", config.WebRoleNone
	}
	return sess.DiscordUserID, sess.Role
}

func (s *Server) filterStatusVisible(snap bot.StatusSnapshot, userID string, role config.WebRole) bot.StatusSnapshot {
	snap = s.dropPrivateRuns(snap, userID)
	allowed := s.visibleProjectSetFor(userID, role)
	if allowed == nil {
		return snap
	}
	runs := make([]bot.ActiveRun, 0, len(snap.ActiveRuns))
	queued := 0
	for _, r := range snap.ActiveRuns {
		if _, ok := allowed[r.Project]; ok {
			runs = append(runs, r)
			queued += r.QueueLen
		}
	}
	snap.ActiveRuns = runs
	snap.ActiveCount = len(runs)
	// Only queues on visible active runs are counted; idle queues on hidden
	// projects stay out of the dashboard (those threads are not listed).
	snap.QueuedTotal = queued
	if s.cfg != nil {
		snap.ProjectCount = len(s.cfg.ProjectsVisibleTo(userID, role))
	} else {
		snap.ProjectCount = 0
	}
	return snap
}

// dropPrivateRuns removes other people's private units from a snapshot. A run
// row carries live activity and links to a page only the owner may open. Deep reviews
// go too: their pull request shows them.
func (s *Server) dropPrivateRuns(snap bot.StatusSnapshot, userID string) bot.StatusSnapshot {
	runs := make([]bot.ActiveRun, 0, len(snap.ActiveRuns))
	for _, r := range snap.ActiveRuns {
		if s.threadReadableBy(r.ThreadID, userID) && !s.isDeepReview(r.ThreadID) {
			runs = append(runs, r)
			continue
		}
		snap.ActiveCount--
		snap.QueuedTotal -= r.QueueLen
	}
	snap.ActiveRuns = runs
	return snap
}

// statusForProject narrows a status snapshot to one project's runs.
func statusForProject(snap bot.StatusSnapshot, project string) bot.StatusSnapshot {
	runs := make([]bot.ActiveRun, 0, len(snap.ActiveRuns))
	queued := 0
	for _, r := range snap.ActiveRuns {
		if r.Project == project {
			runs = append(runs, r)
			queued += r.QueueLen
		}
	}
	snap.ActiveRuns = runs
	snap.ActiveCount = len(runs)
	snap.QueuedTotal = queued
	return snap
}

func filterWorktreesProject(list []bot.WorktreeInfo, project string) []bot.WorktreeInfo {
	out := make([]bot.WorktreeInfo, 0, len(list))
	for _, w := range list {
		if w.Project == project {
			out = append(out, w)
		}
	}
	return out
}
