package web

import (
	"context"
	"strings"
	"time"

	"github.com/acoshift/grokwork/internal/bot"
	"github.com/acoshift/grokwork/internal/clickup"
	"github.com/acoshift/grokwork/internal/ghpr"
	"github.com/acoshift/grokwork/internal/linear"
	"github.com/acoshift/grokwork/internal/sessionstore"
)

const (
	issueListTTL          = 20 * time.Second
	issueListMaxEntries   = 32
	issueListLimit        = 40
	defaultIssueListState = "active"
)

type issueListCacheEntry struct {
	issues []ghpr.IssueInfo
	at     time.Time
}

func (s *Server) cachedListIssues(ctx context.Context, key, path string, opts ghpr.IssueListOpts) ([]ghpr.IssueInfo, error) {
	now := time.Now()
	s.issueListMu.Lock()
	if e, ok := s.issueLists[key]; ok && now.Sub(e.at) < issueListTTL {
		issues := append([]ghpr.IssueInfo(nil), e.issues...)
		s.issueListMu.Unlock()
		return issues, nil
	}
	s.issueListMu.Unlock()

	issues, err := ghpr.ListIssuesWith(ctx, s.ghRun(), path, opts)
	if err != nil {
		// Do not cache failures — retries should hit GitHub again.
		return nil, err
	}

	s.issueListMu.Lock()
	if s.issueLists == nil {
		s.issueLists = map[string]issueListCacheEntry{}
	}
	for k, e := range s.issueLists {
		if now.Sub(e.at) >= issueListTTL {
			delete(s.issueLists, k)
		}
	}
	if len(s.issueLists) >= issueListMaxEntries {
		oldest, oldestAt := "", now
		for k, e := range s.issueLists {
			if e.at.Before(oldestAt) {
				oldest, oldestAt = k, e.at
			}
		}
		delete(s.issueLists, oldest)
	}
	s.issueLists[key] = issueListCacheEntry{
		issues: append([]ghpr.IssueInfo(nil), issues...),
		at:     now,
	}
	s.issueListMu.Unlock()
	return issues, nil
}

// invalidateIssueListCache drops cached lists for a repo (after write mutations).
func (s *Server) invalidateIssueListCache(project, owner, repo string) {
	project = strings.TrimSpace(project)
	owner = strings.TrimSpace(owner)
	repo = strings.TrimSpace(repo)
	if project == "" || owner == "" || repo == "" {
		return
	}
	prefix := project + "\x00" + owner + "\x00" + repo + "\x00"
	s.issueListMu.Lock()
	defer s.issueListMu.Unlock()
	for k := range s.issueLists {
		if strings.HasPrefix(k, prefix) {
			delete(s.issueLists, k)
		}
	}
	delete(s.openIssues, prefix+"open")
}

// annotateGitHubIssueWorkState marks issues FIXING when a non-terminal session binds them with Fixes.
func (s *Server) annotateGitHubIssueWorkState(project, owner, repo string, issues []ghpr.IssueInfo) []ghpr.IssueInfo {
	if s == nil || s.bot == nil || len(issues) == 0 {
		return issues
	}
	active := s.bot.ActiveFixGitHubIssues(project, owner, repo)
	if len(active) == 0 {
		return issues
	}
	for i := range issues {
		// Only overlay FIXING on still-open GitHub issues.
		if !strings.EqualFold(issues[i].State, "open") {
			continue
		}
		if _, ok := active[issues[i].Number]; ok {
			issues[i].WorkState = bot.IssueWorkStateFixing
		}
	}
	return issues
}

// annotateLinearIssueWorkState marks Linear issues FIXING for active Fixes sessions.
func (s *Server) annotateLinearIssueWorkState(project string, issues []linear.Issue) []linear.Issue {
	if s == nil || s.bot == nil || len(issues) == 0 {
		return issues
	}
	active := s.bot.ActiveFixLinearIssues(project)
	if len(active) == 0 {
		return issues
	}
	for i := range issues {
		id := sessionstore.NormalizeLinearIdentifier(issues[i].Identifier)
		if _, ok := active[id]; ok {
			issues[i].WorkState = bot.IssueWorkStateFixing
		}
	}
	return issues
}

// annotateClickUpTaskWorkState marks ClickUp tasks FIXING for active Fixes sessions.
func (s *Server) annotateClickUpTaskWorkState(project string, tasks []clickup.Task) []clickup.Task {
	if s == nil || s.bot == nil || len(tasks) == 0 {
		return tasks
	}
	active := s.bot.ActiveFixClickUpIssues(project)
	if len(active) == 0 {
		return tasks
	}
	for i := range tasks {
		keys := []string{}
		if cid := sessionstore.NormalizeClickUpCustomID(tasks[i].CustomID); cid != "" {
			keys = append(keys, strings.ToLower(cid))
		}
		if id := strings.TrimSpace(tasks[i].ID); id != "" {
			keys = append(keys, strings.ToLower(id))
		}
		for _, k := range keys {
			if _, ok := active[k]; ok {
				tasks[i].WorkState = bot.IssueWorkStateFixing
				break
			}
		}
	}
	return tasks
}
