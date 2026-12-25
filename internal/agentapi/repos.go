package agentapi

import (
	"context"
	"errors"

	"github.com/acoshift/grokwork/internal/audit"
)

// OpenedRepo is a repository the session can change.
type OpenedRepo struct {
	Repo   string `json:"repo"`
	Path   string `json:"path"`
	Branch string `json:"branch"`
	// Base is the branch the pull request goes to.
	Base string `json:"base,omitempty"`
}

// RepoOpen opens a repository of the token's own project for its own session.
func (s *Service) RepoOpen(ctx context.Context, token, name string) (OpenedRepo, error) {
	cred, err := s.verify(token)
	if err != nil {
		return OpenedRepo{}, err
	}
	var out OpenedRepo
	switch {
	case !cred.Caps.RepoOpen:
		err = errors.New("forbidden: this run may not open repositories")
	case s.OpenRepo == nil:
		err = errors.New("repositories are unavailable")
	default:
		// A client that hangs up must not leave half a worktree.
		out, err = s.OpenRepo(context.WithoutCancel(ctx), cred.ThreadID, cred.Project, name)
	}
	// The name asked for may be any text, so only one that exists is recorded.
	s.deny(cred, audit.ActionAgentRepoOpen, err, map[string]any{"repo": out.Repo})
	return out, err
}
