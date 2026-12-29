package agentapi

import (
	"context"
	"errors"

	"github.com/acoshift/grokwork/internal/agentauth"
	"github.com/acoshift/grokwork/internal/audit"
)

// ChecksState is how the checks of a session do.
type ChecksState struct {
	Done bool `json:"done"`
	// Passed is set when all that ran passed. It says nothing before Done.
	Passed    bool          `json:"passed"`
	Checks    []CheckResult `json:"checks"`
	TriesLeft int           `json:"triesLeft"`
	// MergedWith says that the base branch has moved, so more than the branch was checked.
	MergedWith string `json:"mergedWith,omitempty"`
	Note       string `json:"note,omitempty"`
}

// CheckResult is one check. Log is the end of a failed one's.
type CheckResult struct {
	Name       string `json:"name"`
	Status     string `json:"status"`
	Seconds    int    `json:"seconds,omitzero"`
	ExitCode   int    `json:"exitCode,omitzero"`
	Error      string `json:"error,omitempty"`
	Log        string `json:"log,omitempty"`
	LogClipped bool   `json:"logClipped,omitzero"`
}

// ChecksHost runs the checks of the token's own session.
type ChecksHost struct {
	Run func(ctx context.Context, cred agentauth.Cred, waitSeconds int) (ChecksState, error)
	Get func(ctx context.Context, cred agentauth.Cred, waitSeconds int) (ChecksState, error)
}

func (s *Service) checksCred(token string) (agentauth.Cred, error) {
	cred, err := s.verify(token)
	switch {
	case err != nil:
	case !cred.Caps.ChecksRun:
		err = errors.New("forbidden: this run may not run checks")
	case s.Checks.Run == nil || s.Checks.Get == nil:
		err = errors.New("checks are unavailable")
	}
	return cred, err
}

// ChecksRun runs the checks on the files that the session has now.
func (s *Service) ChecksRun(ctx context.Context, token string, waitSeconds int) (ChecksState, error) {
	cred, err := s.checksCred(token)
	if err != nil {
		return ChecksState{}, err
	}
	st, err := s.Checks.Run(ctx, cred, waitSeconds)
	s.deny(cred, audit.ActionAgentChecksRun, err, map[string]any{"triesLeft": st.TriesLeft})
	return st, err
}

// ChecksGet reads how the checks from ChecksRun do.
func (s *Service) ChecksGet(ctx context.Context, token string, waitSeconds int) (ChecksState, error) {
	cred, err := s.checksCred(token)
	if err != nil {
		return ChecksState{}, err
	}
	return s.Checks.Get(ctx, cred, waitSeconds)
}
