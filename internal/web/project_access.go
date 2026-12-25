package web

import (
	"strings"
)

// threadProject resolves the project for a Discord/web thread (session, then history).
func (s *Server) threadProject(threadID string) string {
	threadID = strings.TrimSpace(threadID)
	if threadID == "" {
		return ""
	}
	if s.sessions != nil {
		if e, ok := s.sessions.Get(threadID); ok {
			if p := strings.TrimSpace(e.Project); p != "" {
				return p
			}
		}
	}
	if s.history != nil {
		if th, err := s.history.Get(threadID); err == nil {
			return strings.TrimSpace(th.Project)
		}
	}
	return ""
}

// threadReadableBy is the owner check for private units (Entry.OwnerOnly). It
// says nothing about the project: callers still apply the project ACL.
func (s *Server) threadReadableBy(threadID, userID string) bool {
	if s.sessions == nil {
		return true
	}
	e, ok := s.sessions.Get(threadID)
	return !ok || e.ReadableBy(userID)
}
