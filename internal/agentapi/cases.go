package agentapi

import (
	"fmt"

	"github.com/acoshift/grokwork/internal/sessionstore"
)

// CaseInfo is one case of the bound project, with what its investigation found.
type CaseInfo struct {
	CaseKey        string                      `json:"caseKey"`
	SessionID      string                      `json:"sessionId"`
	Title          string                      `json:"title,omitempty"`
	Goal           string                      `json:"goal,omitempty"`
	Phase          string                      `json:"phase,omitempty"`
	Severity       string                      `json:"severity,omitempty"`
	Closed         bool                        `json:"closed"`
	CustomerRef    string                      `json:"customerRef,omitempty"`
	EngineerName   string                      `json:"engineerName,omitempty"`
	Resolution     string                      `json:"resolution,omitempty"`
	ResolutionNote string                      `json:"resolutionNote,omitempty"`
	Dossier        *sessionstore.Dossier       `json:"dossier,omitempty"`
	OpenQuestions  []sessionstore.OpenQuestion `json:"openQuestions,omitempty"`
	RelatedCases   []string                    `json:"relatedCases,omitempty"`
	PRs            []sessionstore.TrackedPR    `json:"prs,omitempty"`
	Issues         []sessionstore.TrackedIssue `json:"issues,omitempty"`
}

// GetCase reads one case by key. A case of another project answers exactly as a
// missing one, so the key space cannot be probed.
func (s *Service) GetCase(token, key string) (CaseInfo, error) {
	cred, err := s.verify(token)
	if err != nil {
		return CaseInfo{}, err
	}
	if !cred.Caps.SessionRead {
		return CaseInfo{}, fmt.Errorf("forbidden: case read")
	}
	if s.Sessions == nil {
		return CaseInfo{}, fmt.Errorf("no session store")
	}
	id, e, ok := s.Sessions.FindByCaseKey(key)
	if !ok || !e.IsCase() || e.Project != cred.Project {
		return CaseInfo{}, fmt.Errorf("case not found in this project")
	}
	e.NormalizePRs()
	return CaseInfo{
		CaseKey:        e.CaseKey,
		SessionID:      id,
		Title:          e.CustomerTitle,
		Goal:           e.Goal,
		Phase:          e.CasePhase(),
		Severity:       e.Severity,
		Closed:         e.IsCaseClosed(),
		CustomerRef:    e.CustomerRef,
		EngineerName:   e.EngineerName,
		Resolution:     e.Resolution,
		ResolutionNote: e.ResolutionNote,
		Dossier:        e.Dossier,
		OpenQuestions:  e.OpenQuestions,
		RelatedCases:   e.RelatedCaseKeys(),
		PRs:            e.PRs,
		Issues:         e.Issues,
	}, nil
}
