package web

import (
	"github.com/acoshift/grokwork/internal/clickup"
	"github.com/acoshift/grokwork/internal/ghpr"
	"github.com/acoshift/grokwork/internal/linear"
)

// ghRun returns the injectable Runner (tests set s.ghRunner).
func (s *Server) ghRun() ghpr.Runner {
	if s != nil && s.ghRunner != nil {
		return s.ghRunner
	}
	return nil // ghpr *With treats nil as default
}

func (s *Server) linearClient(project string) *linear.Client {
	key := s.cfg.ProjectLinearAPIKey(project)
	if s.linearNew != nil {
		return s.linearNew(key)
	}
	return linear.New(key)
}

func (s *Server) clickupClient(project string) *clickup.Client {
	key := s.cfg.ProjectClickUpAPIKey(project)
	if s.clickupNew != nil {
		return s.clickupNew(key)
	}
	return clickup.New(key)
}
