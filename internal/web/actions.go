package web

import (
	"context"
	"strconv"
	"strings"
	"time"

	"github.com/acoshift/grokwork/internal/ghpr"
)

const (
	actionsRunsTTL         = 15 * time.Second
	actionsWorkflowsTTL    = 60 * time.Second
	actionsCacheMaxEntries = 32
	actionsJobLogMaxRunes  = ghpr.DefaultJobLogRunes
)

type actionsRunsCacheEntry struct {
	runs []ghpr.RunInfo
	at   time.Time
}

type actionsWorkflowsCacheEntry struct {
	workflows []ghpr.WorkflowInfo
	at        time.Time
}

func (s *Server) cachedListWorkflows(ctx context.Context, project, owner, repo, path string) ([]ghpr.WorkflowInfo, error) {
	key := project + "\x00" + owner + "\x00" + repo
	now := time.Now()
	s.actionsWorkflowsMu.Lock()
	if e, ok := s.actionsWorkflows[key]; ok && now.Sub(e.at) < actionsWorkflowsTTL {
		out := append([]ghpr.WorkflowInfo(nil), e.workflows...)
		s.actionsWorkflowsMu.Unlock()
		return out, nil
	}
	s.actionsWorkflowsMu.Unlock()

	workflows, err := ghpr.ListWorkflowsWith(ctx, s.ghRun(), path)
	if err != nil {
		return nil, err
	}

	s.actionsWorkflowsMu.Lock()
	if s.actionsWorkflows == nil {
		s.actionsWorkflows = map[string]actionsWorkflowsCacheEntry{}
	}
	for k, e := range s.actionsWorkflows {
		if now.Sub(e.at) >= actionsWorkflowsTTL {
			delete(s.actionsWorkflows, k)
		}
	}
	if len(s.actionsWorkflows) >= actionsCacheMaxEntries {
		oldest, oldestAt := "", now
		for k, e := range s.actionsWorkflows {
			if e.at.Before(oldestAt) {
				oldest, oldestAt = k, e.at
			}
		}
		delete(s.actionsWorkflows, oldest)
	}
	s.actionsWorkflows[key] = actionsWorkflowsCacheEntry{
		workflows: append([]ghpr.WorkflowInfo(nil), workflows...),
		at:        now,
	}
	s.actionsWorkflowsMu.Unlock()
	return workflows, nil
}

func (s *Server) cachedListRuns(ctx context.Context, project, owner, repo, path string, opts ghpr.RunListOpts) ([]ghpr.RunInfo, error) {
	key := project + "\x00" + owner + "\x00" + repo + "\x00" +
		strconv.FormatInt(opts.WorkflowID, 10) + "\x00" + strings.TrimSpace(opts.Branch)
	now := time.Now()
	s.actionsRunsMu.Lock()
	if e, ok := s.actionsRuns[key]; ok && now.Sub(e.at) < actionsRunsTTL {
		out := append([]ghpr.RunInfo(nil), e.runs...)
		s.actionsRunsMu.Unlock()
		return out, nil
	}
	s.actionsRunsMu.Unlock()

	runs, err := ghpr.ListRunsWith(ctx, s.ghRun(), path, opts)
	if err != nil {
		return nil, err
	}

	s.actionsRunsMu.Lock()
	if s.actionsRuns == nil {
		s.actionsRuns = map[string]actionsRunsCacheEntry{}
	}
	for k, e := range s.actionsRuns {
		if now.Sub(e.at) >= actionsRunsTTL {
			delete(s.actionsRuns, k)
		}
	}
	if len(s.actionsRuns) >= actionsCacheMaxEntries {
		oldest, oldestAt := "", now
		for k, e := range s.actionsRuns {
			if e.at.Before(oldestAt) {
				oldest, oldestAt = k, e.at
			}
		}
		delete(s.actionsRuns, oldest)
	}
	s.actionsRuns[key] = actionsRunsCacheEntry{
		runs: append([]ghpr.RunInfo(nil), runs...),
		at:   now,
	}
	s.actionsRunsMu.Unlock()
	return runs, nil
}

func (s *Server) invalidateActionsRunsCache(project, owner, repo string) {
	project = strings.TrimSpace(project)
	owner = strings.TrimSpace(owner)
	repo = strings.TrimSpace(repo)
	if project == "" || owner == "" || repo == "" {
		return
	}
	prefix := project + "\x00" + owner + "\x00" + repo + "\x00"
	s.actionsRunsMu.Lock()
	defer s.actionsRunsMu.Unlock()
	for k := range s.actionsRuns {
		if strings.HasPrefix(k, prefix) {
			delete(s.actionsRuns, k)
		}
	}
}
