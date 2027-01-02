package web

import (
	"cmp"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"maps"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/acoshift/grokwork/internal/audit"
	"github.com/acoshift/grokwork/internal/bot"
	"github.com/acoshift/grokwork/internal/codetree"
	"github.com/acoshift/grokwork/internal/config"
	"github.com/acoshift/grokwork/internal/ghpr"
	"github.com/acoshift/grokwork/internal/gitworktree"
	"github.com/acoshift/grokwork/internal/history"
	"github.com/acoshift/grokwork/internal/inbox"
	"github.com/acoshift/grokwork/internal/reviewstore"
	"github.com/acoshift/grokwork/internal/sessionstore"
	"github.com/acoshift/grokwork/internal/usermcp"
)

// callUserMCPBrowse handles extra browse tools. Filled by the browse agent.
func (s *Server) callUserMCPBrowse(p userMCPPrincipal, name string, args map[string]any) (any, error, bool) {
	switch name {
	case usermcp.ToolProjectGet:
		out, err := s.userMCPProjectGet(p, argString(args, "project"))
		return out, err, true
	case usermcp.ToolSessionDiff:
		out, err := s.userMCPSessionDiff(p, args)
		return out, err, true
	case usermcp.ToolSearch:
		out, err := s.userMCPSearch(p, argString(args, "q"), argString(args, "project"))
		return out, err, true
	case usermcp.ToolSessionClaim:
		out, err := s.userMCPSessionClaim(p, argString(args, "sessionId"))
		return out, err, true
	case usermcp.ToolSessionLabel:
		out, err := s.userMCPSessionLabel(p, argString(args, "sessionId"), argString(args, "label"))
		return out, err, true
	case usermcp.ToolSessionGoal:
		out, err := s.userMCPSessionGoal(p, argString(args, "sessionId"), argString(args, "goal"))
		return out, err, true
	case usermcp.ToolSessionReset:
		out, err := s.userMCPSessionReset(p, argString(args, "sessionId"))
		return out, err, true
	case usermcp.ToolSessionDequeue:
		out, err := s.userMCPSessionDequeue(p, args)
		return out, err, true
	case usermcp.ToolSessionWatch:
		out, err := s.userMCPSessionWatch(p, argString(args, "sessionId"), true)
		return out, err, true
	case usermcp.ToolSessionUnwatch:
		out, err := s.userMCPSessionWatch(p, argString(args, "sessionId"), false)
		return out, err, true
	case usermcp.ToolSessionWake:
		out, err := s.userMCPSessionWake(p, argString(args, "sessionId"), argString(args, "agentId"))
		return out, err, true
	case usermcp.ToolSessionWebhook:
		out, err := s.userMCPSessionWebhook(p, argString(args, "sessionId"), argString(args, "url"))
		return out, err, true
	case usermcp.ToolCommitsList:
		out, err := s.userMCPCommitsList(p, args)
		return out, err, true
	case usermcp.ToolCommitGet:
		out, err := s.userMCPCommitGet(p, args)
		return out, err, true
	case usermcp.ToolCommitDiff:
		out, err := s.userMCPCommitDiff(p, args)
		return out, err, true
	case usermcp.ToolCommitReview:
		out, err := s.userMCPCommitReview(p, args)
		return out, err, true
	case usermcp.ToolCodeList:
		out, err := s.userMCPCodeList(p, args)
		return out, err, true
	case usermcp.ToolCodeRead:
		out, err := s.userMCPCodeReadLines(p, args)
		return out, err, true
	case usermcp.ToolCodeOverview:
		out, err := s.userMCPCodeOverview(p, args)
		return out, err, true
	case usermcp.ToolCodeSearch:
		out, err := s.userMCPCodeSearch(p, args)
		return out, err, true
	case usermcp.ToolInboxList:
		out, err := s.userMCPInboxList(p)
		return out, err, true
	case usermcp.ToolTodayList:
		out, err := s.userMCPTodayList(p, argString(args, "project"))
		return out, err, true
	case usermcp.ToolShipList:
		out, err := s.userMCPShipList(p, argString(args, "project"), argString(args, "state"))
		return out, err, true
	case usermcp.ToolReviewsList:
		out, err := s.userMCPReviewsList(p, argString(args, "project"), argString(args, "status"))
		return out, err, true
	case usermcp.ToolWorktreesList:
		out, err := s.userMCPWorktreesList(p, argString(args, "project"))
		return out, err, true
	default:
		return nil, nil, false
	}
}

func (s *Server) userMCPBrowseEnsureProject(p userMCPPrincipal, project string) error {
	project = strings.TrimSpace(project)
	if project == "" {
		return errUserMCPNotFound
	}
	if s.cfg == nil {
		return errUserMCPNotFound
	}
	if _, ok := s.cfg.ProjectPath(project); !ok {
		return errUserMCPNotFound
	}
	if !s.cfg.CanAccessProject(project, p.ActorID, p.Role) {
		return errUserMCPNotFound
	}
	return nil
}

func (s *Server) userMCPBrowseActor(p userMCPPrincipal) bot.Actor {
	name := strings.TrimSpace(p.DisplayName)
	if name == "" {
		name = p.ActorID
	}
	return bot.Actor{ID: p.ActorID, DisplayName: name}
}

func (s *Server) userMCPProjectGet(p userMCPPrincipal, project string) (map[string]any, error) {
	project = strings.TrimSpace(project)
	if err := s.userMCPBrowseEnsureProject(p, project); err != nil {
		return nil, err
	}
	status := bot.StatusSnapshot{}
	if s.bot != nil {
		status = statusForProject(s.dropPrivateRuns(s.bot.StatusSnapshot(), p.ActorID), project)
	}
	facts := s.prFactsFor(p, project)
	runs := s.describedRunsJSON(status.ActiveRuns, facts)
	ship := bot.ShipBoard{}
	cases := bot.CaseBoard{}
	if s.bot != nil {
		ship = s.bot.ListShipBoard(project, "open")
		cases = s.bot.ListCaseBoard(project, "", "", "all")
	}
	threads := s.projectThreads(project)
	if len(threads) > 8 {
		threads = threads[:8]
	}
	annotateSessionRunning(threads, s.bot)
	recent := make([]map[string]any, 0, len(threads))
	for _, t := range threads {
		row := map[string]any{
			"sessionId":  t.ThreadID,
			"project":    t.Project,
			"goal":       t.Goal,
			"label":      t.Label,
			"mode":       t.Mode,
			"running":    t.Running,
			"updatedAt":  t.UpdatedAt,
			"url":        s.sessionPublicURL(t.ThreadID),
			"turnCount":  t.TurnCount,
			"lastUser":   t.LastUser,
			"lastPrompt": t.LastPrompt,
		}
		facts.describe(row, t)
		userMCPSessionStateJSON(row, t)
		recent = append(recent, row)
	}
	_, hasFolder := s.cfg.ProjectFolder(project)
	out := map[string]any{
		"project":          project,
		"running":          status.ActiveCount,
		"queued":           status.QueuedTotal,
		"runs":             runs,
		"openPRs":          ship.Open,
		"checksFailing":    ship.ChecksFailing,
		"casesOpen":        cases.OpenTotal,
		"investigate":      cases.Investigate,
		"engineering":      cases.Fixing + cases.Shipping,
		"draft":            ship.Draft,
		"closed":           cases.Closed,
		"intake":           cases.Intake,
		"answered":         cases.Answered,
		"fixing":           cases.Fixing,
		"shipping":         cases.Shipping,
		"recent":           recent,
		"recentShown":      len(recent),
		"forcePushTargets": s.cfg.ProjectForcePushTargets(project),
		"defaultMode":      s.cfg.ProjectDefaultMode(project),
		"githubRepos":      s.userMCPProjectReposJSON(project),
		"errorSources":     s.userMCPErrorSourcesJSON(project),
		"checksEnabled":    s.cfg.ProjectChecks(project),
		// Which optional screens this project has. Clients hide the others.
		"linearEnabled":  s.cfg.ProjectLinearEnabled(project),
		"clickUpEnabled": s.cfg.ProjectClickUpEnabled(project),
		"deployEnabled":  s.cfg.ProjectDeployEnabled(project),
		"storageEnabled": s.cfg.EffectiveStorage(project) != nil,
		"folderEnabled":  hasFolder,
	}
	maps.Copy(out, s.overviewCounts(project))
	if s.cfg.FeatureProjectAgent() {
		if id := s.bot.FindProjectAgent(project, p.ActorID); id != "" {
			out["agentSessionId"] = id
		}
	}
	return out, nil
}

func (s *Server) userMCPProjectReposJSON(project string) []map[string]any {
	catalog, err := s.cfg.ProjectRepoCatalogWith(context.Background(), project, nil)
	if err != nil || len(catalog) == 0 {
		return []map[string]any{}
	}
	return userMCPCatalogReposJSON(catalog)
}

func (s *Server) userMCPSessionDiff(p userMCPPrincipal, args map[string]any) (map[string]any, error) {
	sessionID := strings.TrimSpace(argString(args, "sessionId"))
	ent, project, err := s.userMCPLoadVisibleSession(p, sessionID)
	if err != nil {
		return nil, err
	}
	if s.sessions == nil {
		return nil, errUserMCPNotFound
	}
	if _, ok := s.sessions.Get(sessionID); !ok {
		return nil, errUserMCPNotFound
	}
	ctx := context.Background()
	repos := s.sessionDiffRepos(ctx, ent)
	path := strings.TrimSpace(argString(args, "path"))
	if len(repos) > 0 && path == "" {
		repo, base, index, diffErr := s.sessionRepoDiff(ctx, repos, args)
		if repo.Name == "" {
			return nil, diffErr
		}
		out := userMCPDiffIndexJSON(index)
		out["sessionId"], out["project"], out["base"], out["repo"] = sessionID, project, base, repo.Name
		names := []string{}
		for _, r := range repos {
			names = append(names, r.Name)
		}
		out["repos"] = names
		if diffErr != nil {
			out["error"] = diffErr.Error()
		}
		return out, nil
	}
	cwd, resolvedProject := s.resolveSessionDiffCwd(ctx, ent, sessionID)
	if len(repos) > 0 {
		// The index named the repository, and paths alone do not.
		name := strings.TrimSpace(argString(args, "repo"))
		i := slices.IndexFunc(repos, func(r sessionDiffRepo) bool { return strings.EqualFold(r.Name, name) })
		if i < 0 {
			return nil, errors.New("this session works in several repositories: pass the repo that the file list names")
		}
		cwd, ent = repos[i].Cwd, repos[i].Ent
	}
	if project == "" {
		project = resolvedProject
	}
	base := s.sessionDiffBase(ctx, ent, cwd, argString(args, "base"))
	if path == "" {
		if cwd == "" {
			return nil, fmt.Errorf("worktree no longer on disk for this session (project=%q)", project)
		}
		index, diffErr := ghpr.WorktreeDiffIndexWith(ctx, s.ghRun(), cwd, base)
		out := userMCPDiffIndexJSON(index)
		out["sessionId"] = sessionID
		out["project"] = project
		out["base"] = base
		if diffErr != nil {
			out["error"] = diffErr.Error()
		}
		return out, nil
	}
	reqPath, ok := cleanDiffPath(path)
	if !ok {
		return nil, errors.New("invalid path")
	}
	if cwd == "" {
		return nil, fmt.Errorf("worktree no longer on disk for this session (project=%q)", project)
	}
	oldPath, _ := cleanDiffPath(argString(args, "old"))
	diff, diffErr := ghpr.WorktreeDiffFileWith(ctx, s.ghRun(), cwd, base, reqPath, oldPath, ghpr.FileCaps())
	out := userMCPDiffFileJSON(diff, reqPath, diffErr)
	out["sessionId"] = sessionID
	out["base"] = base
	return out, nil
}

func (s *Server) userMCPSearch(p userMCPPrincipal, q, project string) (map[string]any, error) {
	q = normalizeSearchQuery(q)
	project = strings.TrimSpace(project)
	allowed := s.visibleProjectSetFor(p.ActorID, p.Role)
	if project != "" && !searchVisible(allowed, project) {
		// Hidden project filter reads as no project, matching /search.
		project = ""
	}
	if key := sessionstore.NormalizeCaseKey(q); key != "" && s.bot != nil {
		if threadID, ent, ok := s.bot.FindCaseByKey(key); ok && searchVisible(allowed, ent.Project) {
			return map[string]any{
				"query": q,
				"redirect": map[string]any{
					"sessionId": threadID,
					"project":   ent.Project,
					"url":       s.sessionPublicURL(threadID),
					"caseKey":   ent.CaseKey,
				},
			}, nil
		}
	}
	res := s.userMCPRunSearch(q, project, allowed, p)
	return userMCPSearchJSON(res, s.prFactsFor(p, project)), nil
}

// userMCPRunSearch is runSearch with actor visibility instead of a cookie session.
func (s *Server) userMCPRunSearch(q, project string, allowed map[string]struct{}, p userMCPPrincipal) searchResults {
	res := searchResults{
		Query:      q,
		Project:    project,
		Projects:   s.cfg.ProjectsVisibleTo(p.ActorID, p.Role),
		KindCap:    searchKindCap,
		CommitScan: searchCommitScan,
	}
	if q == "" {
		return res
	}
	needle := strings.ToLower(q)
	back := searchBackHref(q, project)

	var cases, sessions, prs, issues []searchHit
	if s.sessions != nil {
		for _, listed := range s.sessions.List() {
			e := listed.Entry
			if !searchVisible(allowed, e.Project) {
				continue
			}
			if project != "" && !strings.EqualFold(e.Project, project) {
				continue
			}
			e.NormalizePRs()
			if e.Unlisted() {
				continue
			}
			if e.IsCase() {
				if h, ok := caseSearchHit(listed.ThreadID, e, needle, back); ok {
					h.prs = summaryPRs(e.PRs)
					cases = append(cases, h)
				}
			} else if h, ok := sessionSearchHit(listed.ThreadID, e, needle, back); ok {
				h.prs = summaryPRs(e.PRs)
				sessions = append(sessions, h)
			}
			prs = append(prs, prSearchHits(e, needle)...)
			issues = append(issues, issueSearchHits(e, needle)...)
		}
	}

	commits := s.userMCPSearchCommits(project, needle, allowed, &res)

	for _, g := range []searchGroup{
		newSearchGroup(searchKindCase, "Cases", cases),
		newSearchGroup(searchKindSession, "Sessions", sessions),
		newSearchGroup(searchKindPR, "Pull requests", dedupeSearchHits(prs)),
		newSearchGroup(searchKindIssue, "Issues", dedupeSearchHits(issues)),
		newSearchGroup(searchKindCommit, "Commits", commits),
	} {
		if g.Total == 0 {
			continue
		}
		res.Groups = append(res.Groups, g)
		res.Total += g.Total
		res.Shown += len(g.Hits)
	}
	return res
}

func (s *Server) userMCPSearchCommits(project, needle string, allowed map[string]struct{}, res *searchResults) []searchHit {
	if project == "" || !searchVisible(allowed, project) {
		res.CommitNote = searchNoProjectNote
		return nil
	}
	root, err := s.projectPath(project)
	if err != nil {
		res.CommitNote = err.Error()
		return nil
	}
	cctx, cancel := context.WithTimeout(context.Background(), searchCommitTimeout)
	defer cancel()
	catalog, catErr := s.cfg.ProjectRepoCatalogWith(cctx, project, nil)
	if catErr != nil {
		res.CommitNote = catErr.Error()
		return nil
	}
	var active config.GitHubRepoRef
	if len(catalog) > 0 {
		picked, pickErr := config.ResolveRepoPicker(catalog, "", "")
		if pickErr != nil {
			res.CommitNote = pickErr.Error()
			return nil
		}
		active = picked
	}
	repoPath, pathErr := gitworktree.ResolveLocalRepo(cctx, root, active.Owner, active.Repo)
	if pathErr != nil {
		res.CommitNote = pathErr.Error()
		return nil
	}
	pref := ""
	if s.cfg != nil {
		pref = s.cfg.ProjectPrimaryBranch(project)
	}
	ref := gitworktree.PrimaryStartRef(cctx, repoPath, pref)
	list, logErr := ghpr.ListCommitsWith(cctx, s.ghRun(), repoPath, ghpr.CommitListOpts{
		Ref:   ref,
		Limit: searchCommitScan,
	})
	if logErr != nil {
		res.CommitNote = logErr.Error()
		return nil
	}
	res.CommitsSearched = true
	res.CommitRef = ref
	if active.Owner != "" && active.Repo != "" {
		res.CommitRepo = active.Owner + "/" + active.Repo
	}
	out := make([]searchHit, 0, len(list))
	for _, c := range list {
		score := commitScore(c, needle)
		if score == 0 {
			continue
		}
		when := ""
		if !c.AuthorDate.IsZero() {
			when = c.AuthorDate.UTC().Format(time.RFC3339)
		}
		detail := []string{}
		if a := strings.TrimSpace(c.AuthorName); a != "" {
			detail = append(detail, a)
		}
		if when != "" {
			detail = append(detail, c.AuthorDate.UTC().Format("2006-01-02"))
		}
		out = append(out, searchHit{
			Kind:    searchKindCommit,
			Title:   c.Subject,
			Detail:  strings.Join(detail, ", "),
			Mono:    c.ShortSHA,
			Project: project,
			Badge:   "commit",
			Href:    commitSearchHref(project, c.SHA, active.Owner, active.Repo),
			score:   score,
			when:    when,
			id:      c.SHA,
		})
	}
	return out
}

func userMCPSearchJSON(res searchResults, facts *prFacts) map[string]any {
	groups := make([]map[string]any, 0, len(res.Groups))
	for _, g := range res.Groups {
		hits := make([]map[string]any, 0, len(g.Hits))
		for _, h := range g.Hits {
			hit := map[string]any{
				"kind":     h.Kind,
				"title":    h.Title,
				"detail":   h.Detail,
				"mono":     h.Mono,
				"project":  h.Project,
				"badge":    h.Badge,
				"href":     h.Href,
				"external": h.External,
			}
			if len(h.prs) > 0 {
				hit["prs"] = facts.list(h.Project, h.prs)
			}
			if h.when != "" {
				hit["at"] = h.when
			}
			hits = append(hits, hit)
		}
		groups = append(groups, map[string]any{
			"kind":   g.Kind,
			"label":  g.Label,
			"hits":   hits,
			"total":  g.Total,
			"capped": g.Capped,
		})
	}
	projects := res.Projects
	if projects == nil {
		projects = []string{}
	}
	return map[string]any{
		"query":           res.Query,
		"project":         res.Project,
		"projects":        projects,
		"groups":          groups,
		"shown":           res.Shown,
		"total":           res.Total,
		"kindCap":         res.KindCap,
		"commitScan":      res.CommitScan,
		"commitsSearched": res.CommitsSearched,
		"commitRepo":      res.CommitRepo,
		"commitRef":       res.CommitRef,
		"commitNote":      res.CommitNote,
	}
}

func (s *Server) userMCPSessionClaim(p userMCPPrincipal, sessionID string) (map[string]any, error) {
	_, _, err := s.userMCPLoadVisibleSession(p, sessionID)
	if err != nil {
		return nil, err
	}
	actor := s.userMCPBrowseActor(p)
	if strings.TrimSpace(actor.ID) == "" {
		err := errors.New("claim requires a signed-in identity")
		s.auditUserP(p, audit.ActionSessionClaim, err, map[string]any{
			"threadId": sessionID, "origin": "user-mcp",
		})
		return nil, err
	}
	if ent, ok := s.sessions.Get(sessionID); ok && sessionstore.IsTerminalLabel(ent.EffectiveLabel()) {
		err := errors.New("cannot claim a done or abandoned session")
		s.auditUserP(p, audit.ActionSessionClaim, err, map[string]any{
			"threadId": sessionID, "origin": "user-mcp",
		})
		return nil, err
	}
	claimErr := s.bot.ClaimThread(sessionID, actor)
	s.auditUserP(p, audit.ActionSessionClaim, claimErr, map[string]any{
		"threadId": sessionID, "origin": "user-mcp",
	})
	if claimErr != nil {
		return nil, claimErr
	}
	return map[string]any{"ok": true, "sessionId": sessionID}, nil
}

func (s *Server) userMCPSessionLabel(p userMCPPrincipal, sessionID, label string) (map[string]any, error) {
	if _, _, err := s.userMCPLoadVisibleSession(p, sessionID); err != nil {
		return nil, err
	}
	label = strings.TrimSpace(label)
	if label == "" {
		return nil, errors.New("label is required")
	}
	setErr := s.bot.SetSessionLabel(sessionID, label)
	s.auditUserP(p, audit.ActionSessionLabel, setErr, map[string]any{
		"threadId": sessionID, "label": label, "origin": "user-mcp",
	})
	if setErr != nil {
		return nil, setErr
	}
	return map[string]any{"ok": true, "sessionId": sessionID, "label": label}, nil
}

func (s *Server) userMCPSessionGoal(p userMCPPrincipal, sessionID, goal string) (map[string]any, error) {
	if _, _, err := s.userMCPLoadVisibleSession(p, sessionID); err != nil {
		return nil, err
	}
	goal = strings.TrimSpace(goal)
	setErr := s.bot.SetSessionGoal(sessionID, goal)
	s.auditUserP(p, audit.ActionSessionGoal, setErr, map[string]any{
		"threadId": sessionID, "origin": "user-mcp",
	})
	if setErr != nil {
		return nil, setErr
	}
	return map[string]any{"ok": true, "sessionId": sessionID, "goal": goal}, nil
}

func (s *Server) userMCPSessionReset(p userMCPPrincipal, sessionID string) (map[string]any, error) {
	ent, project, err := s.userMCPLoadVisibleSession(p, sessionID)
	if err != nil {
		return nil, err
	}
	if !canControlSessionActor(p.ActorID, p.Role, ent) {
		s.auditUserP(p, audit.ActionSessionReset, errControlForbidden, map[string]any{
			"threadId": sessionID, "origin": "user-mcp",
		})
		return nil, errControlForbidden
	}
	if _, hasSession := s.sessions.Get(sessionID); hasSession && sessionstore.IsTerminalLabel(ent.EffectiveLabel()) {
		return nil, errors.New("Session is already done or abandoned.")
	}
	msg, resetErr := s.bot.ResetUnit(sessionID)
	s.auditUserP(p, audit.ActionSessionReset, resetErr, map[string]any{
		"threadId": sessionID, "project": project, "origin": "user-mcp",
	})
	if resetErr != nil {
		if msg != "" {
			return nil, errors.New(msg)
		}
		return nil, resetErr
	}
	return map[string]any{"ok": true, "sessionId": sessionID, "message": "Session abandoned."}, nil
}

func (s *Server) userMCPSessionDequeue(p userMCPPrincipal, args map[string]any) (map[string]any, error) {
	sessionID := strings.TrimSpace(argString(args, "sessionId"))
	ent, _, err := s.userMCPLoadVisibleSession(p, sessionID)
	if err != nil {
		return nil, err
	}
	taskID := strings.TrimSpace(argString(args, "taskId"))
	if taskID == "" {
		idx, ok := browseArgInt(args, "index")
		if !ok {
			return nil, errors.New("index is required")
		}
		items := s.bot.QueueItems(sessionID)
		taskID = userMCPQueueTaskID(items, idx)
		if taskID == "" {
			return nil, errors.New("queue index out of range")
		}
	}
	rmErr := s.bot.RemoveQueuedTask(sessionID, taskID, p.ActorID, canControlSessionActor(p.ActorID, p.Role, ent))
	s.auditUserP(p, audit.ActionSessionDequeue, rmErr, map[string]any{
		"threadId": sessionID, "taskId": taskID, "origin": "user-mcp",
	})
	if rmErr != nil {
		return nil, rmErr
	}
	return map[string]any{"ok": true, "sessionId": sessionID, "taskId": taskID}, nil
}

func userMCPQueueTaskID(items []bot.QueueItem, index int) string {
	if len(items) == 0 {
		return ""
	}
	// Schema calls this "queue position" (QueueItem.Position is 1-based).
	// Also accept 0 as the first item.
	if index == 0 {
		return items[0].TaskID
	}
	for _, it := range items {
		if it.Position == index {
			return it.TaskID
		}
	}
	if index > 0 && index <= len(items) {
		return items[index-1].TaskID
	}
	return ""
}

func (s *Server) userMCPSessionWake(p userMCPPrincipal, sessionID, agentID string) (map[string]any, error) {
	sessionID, agentID = strings.TrimSpace(sessionID), strings.TrimSpace(agentID)
	if _, _, err := s.userMCPLoadVisibleSession(p, sessionID); err != nil {
		return nil, err
	}
	idle, err := s.bot.SetGrokBuildWake(sessionID, agentID, p.ActorID)
	s.auditUserP(p, audit.ActionSessionWake, err, map[string]any{
		"threadId": sessionID, "set": agentID != "", "origin": "user-mcp",
	})
	if err != nil {
		return nil, err
	}
	return map[string]any{"sessionId": sessionID, "wake": agentID != "", "idle": idle}, nil
}

func (s *Server) userMCPSessionWebhook(p userMCPPrincipal, sessionID, target string) (map[string]any, error) {
	sessionID, target = strings.TrimSpace(sessionID), strings.TrimSpace(target)
	if _, _, err := s.userMCPLoadVisibleSession(p, sessionID); err != nil {
		return nil, err
	}
	secret, idle, err := s.bot.SetSessionWebhook(sessionID, target, p.ActorID)
	detail := map[string]any{"threadId": sessionID, "set": target != ""}
	if u, uErr := url.Parse(target); uErr == nil && u.Host != "" {
		detail["host"] = u.Host // never the rest, which can hold a secret
	}
	s.auditUserP(p, audit.ActionSessionWebhook, err, detail)
	if err != nil {
		return nil, err
	}
	out := map[string]any{"sessionId": sessionID, "webhook": target != "", "idle": idle}
	if secret != "" {
		out["secret"] = secret
	}
	return out, nil
}

func (s *Server) userMCPSessionWatch(p userMCPPrincipal, sessionID string, watch bool) (map[string]any, error) {
	action := audit.ActionSessionWatch
	if !watch {
		action = audit.ActionSessionUnwatch
	}
	if _, _, err := s.userMCPLoadVisibleSession(p, sessionID); err != nil {
		return nil, err
	}
	if strings.TrimSpace(p.ActorID) == "" {
		err := errors.New("watch requires a signed-in identity")
		s.auditUserP(p, action, err, map[string]any{
			"threadId": sessionID, "origin": "user-mcp",
		})
		return nil, err
	}
	var changed bool
	e, ok, err := s.sessions.Patch(sessionID, func(ent *sessionstore.Entry) {
		if watch {
			changed = ent.AddWatcher(p.ActorID)
		} else {
			changed = ent.RemoveWatcher(p.ActorID)
		}
	})
	detail := map[string]any{"threadId": sessionID, "watchers": len(e.WatcherIDs), "origin": "user-mcp"}
	if watch {
		detail["added"] = changed
	} else {
		detail["removed"] = changed
	}
	auditErr := err
	if auditErr == nil && !ok {
		auditErr = errors.New("no session")
	}
	s.auditUserP(p, action, auditErr, detail)
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, errors.New("No session for this thread yet.")
	}
	return map[string]any{"ok": true, "sessionId": sessionID, "watching": watch, "changed": changed}, nil
}

func (s *Server) userMCPBrowseRepo(project, owner, repo string) (config.GitHubRepoRef, string, error) {
	root, err := s.projectPath(project)
	if err != nil {
		return config.GitHubRepoRef{}, "", err
	}
	ctx := context.Background()
	catalog, catErr := s.cfg.ProjectRepoCatalogWith(ctx, project, nil)
	if catErr != nil {
		return config.GitHubRepoRef{}, "", catErr
	}
	owner = strings.TrimSpace(owner)
	repo = strings.TrimSpace(repo)
	var active config.GitHubRepoRef
	if owner != "" || repo != "" {
		active, err = config.ResolveRepoPicker(catalog, owner, repo)
		if err != nil {
			return config.GitHubRepoRef{}, "", err
		}
	} else if len(catalog) > 0 {
		active = catalog[0]
	}
	path, pathErr := gitworktree.ResolveLocalRepo(ctx, root, active.Owner, active.Repo)
	if pathErr != nil {
		return active, "", pathErr
	}
	return active, path, nil
}

func (s *Server) userMCPCommitsList(p userMCPPrincipal, args map[string]any) (map[string]any, error) {
	project := strings.TrimSpace(argString(args, "project"))
	if err := s.userMCPBrowseEnsureProject(p, project); err != nil {
		return nil, err
	}
	want := argString(args, "ref")
	history, err := codeHistoryArgs(args)
	if err != nil {
		return nil, err
	}
	if p.isAgent() && (want != "" || history.path != "") {
		if err := s.agentMustNameRepo(project, argString(args, "owner"), argString(args, "repo")); err != nil {
			return nil, err
		}
	}
	active, repoPath, err := s.userMCPBrowseRepo(project, argString(args, "owner"), argString(args, "repo"))
	if err != nil {
		return nil, err
	}
	if p.isAgent() {
		branch, commit, err := s.agentCodeRef(context.Background(), repoPath, want, "")
		if err != nil {
			return nil, err
		}
		want = cmp.Or(commit, branch)
	}
	ref := gitworktree.ResolveCommitsRef(context.Background(), repoPath, want)
	pageSize := ghpr.DefaultCommitListLimit
	page := 1
	if n, ok := browseArgInt(args, "page"); ok && n > 0 {
		page = n
	}
	skip := (page - 1) * pageSize
	ctx, cancel := context.WithTimeout(context.Background(), codeHistoryTimeout)
	defer cancel()
	list, listErr := ghpr.ListCommitsWith(ctx, s.ghRun(), repoPath, ghpr.CommitListOpts{
		Ref:   ref,
		Limit: pageSize + 1,
		Skip:  skip,
		Path:  history.path,
		From:  history.from,
		To:    history.to,
	})
	if history.path != "" {
		if err := history.check(ctx, listErr, len(list)+skip); err != nil {
			return nil, err
		}
	}
	hasNext := false
	if len(list) > pageSize {
		hasNext = true
		list = list[:pageSize]
	}
	rows := make([]map[string]any, 0, len(list))
	for _, c := range list {
		rows = append(rows, userMCPCommitJSON(c))
	}
	out := map[string]any{
		"project": project,
		"owner":   active.Owner,
		"repo":    active.Repo,
		"ref":     ref,
		"page":    page,
		"hasNext": hasNext,
		"commits": rows,
		"refs":    commitsRefOptions(context.Background(), repoPath, ref),
	}
	if listErr != nil {
		out["error"] = listErr.Error()
	}
	if history.path != "" {
		// The rest is for moving commits between branches, and is long.
		delete(out, "refs")
		out["path"] = history.path
		return out, nil
	}
	targets := s.userMCPPickableTargets(p, project, repoPath)
	out["cherryPickTargets"] = targets
	if p.isUserMCP() {
		out["targetBranches"] = userMCPTargetBranches(context.Background(), repoPath, targets)
	}
	if job, ok := s.userMCPOpenCherryPickJob(project); ok {
		out["openCherryPickJob"] = map[string]any{"id": job.ID, "target": job.Target}
	}
	return out, nil
}

// userMCPOpenCherryPickJob is the commits-page conflict notice. Paths stay off
// the payload; the phone only needs the job id and target to open Resolve.
func (s *Server) userMCPOpenCherryPickJob(project string) (gitworktree.Job, bool) {
	if s.cfg == nil {
		return gitworktree.Job{}, false
	}
	list, err := gitworktree.ListJobs(s.cfg.DataDir)
	if err != nil {
		return gitworktree.Job{}, false
	}
	for _, job := range list {
		if job.Open() && job.Project == project {
			return job, true
		}
	}
	return gitworktree.Job{}, false
}

// userMCPPickableTargets is the target list the web cherry-pick and force-push
// pickers show, and empty for someone who may do neither.
func (s *Server) userMCPPickableTargets(p userMCPPrincipal, project, repoPath string) []string {
	if !config.RoleAtLeast(p.Role, config.WebRoleMember) || !s.cfg.ResolveCapabilities(project, p.ActorID).CanShip() {
		return []string{}
	}
	return append([]string{}, s.userMCPCherryPickTargets(project, repoPath)...)
}

func (s *Server) userMCPCommitGet(p userMCPPrincipal, args map[string]any) (map[string]any, error) {
	project := strings.TrimSpace(argString(args, "project"))
	sha := strings.TrimSpace(argString(args, "sha"))
	if err := s.userMCPBrowseEnsureProject(p, project); err != nil {
		return nil, err
	}
	if sha == "" {
		return nil, errors.New("sha is required")
	}
	active, repoPath, err := s.userMCPBrowseRepo(project, argString(args, "owner"), argString(args, "repo"))
	if err != nil {
		return nil, err
	}
	detail, showErr := ghpr.ShowCommitMetaWith(context.Background(), s.ghRun(), repoPath, sha)
	if showErr != nil {
		return nil, showErr
	}
	out := userMCPCommitJSON(detail.CommitSummary)
	out["project"] = project
	out["owner"] = active.Owner
	out["repo"] = active.Repo
	out["body"] = detail.Body
	targets := []map[string]any{}
	if config.RoleAtLeast(p.Role, config.WebRoleMember) {
		for _, t := range s.revertTargetsFor(context.Background(), project, repoPath, p.ActorID) {
			targets = append(targets, map[string]any{"branch": t.Branch, "pullRequest": t.PR})
		}
	}
	out["revertTargets"] = targets
	out["cherryPickTargets"] = s.userMCPPickableTargets(p, project, repoPath)
	if detail.SHA != "" {
		index, idxErr := ghpr.CommitDiffIndexWith(context.Background(), s.ghRun(), repoPath, detail.SHA)
		for k, v := range userMCPDiffIndexJSON(index) {
			out[k] = v
		}
		if idxErr != nil {
			out["error"] = idxErr.Error()
		}
	}
	return out, nil
}

func (s *Server) userMCPCommitDiff(p userMCPPrincipal, args map[string]any) (map[string]any, error) {
	project := strings.TrimSpace(argString(args, "project"))
	sha := strings.TrimSpace(argString(args, "sha"))
	if err := s.userMCPBrowseEnsureProject(p, project); err != nil {
		return nil, err
	}
	if sha == "" {
		return nil, errors.New("sha is required")
	}
	_, repoPath, err := s.userMCPBrowseRepo(project, argString(args, "owner"), argString(args, "repo"))
	if err != nil {
		return nil, err
	}
	path := strings.TrimSpace(argString(args, "path"))
	if path == "" {
		index, idxErr := ghpr.CommitDiffIndexWith(context.Background(), s.ghRun(), repoPath, sha)
		out := userMCPDiffIndexJSON(index)
		out["project"] = project
		out["sha"] = sha
		if idxErr != nil {
			out["error"] = idxErr.Error()
		}
		return out, nil
	}
	reqPath, ok := cleanDiffPath(path)
	if !ok {
		return nil, errors.New("invalid path")
	}
	oldPath, _ := cleanDiffPath(argString(args, "old"))
	diff, diffErr := ghpr.ShowCommitFileWith(context.Background(), s.ghRun(), repoPath, sha, reqPath, oldPath, ghpr.FileCaps())
	out := userMCPDiffFileJSON(diff, reqPath, diffErr)
	out["project"] = project
	out["sha"] = sha
	return out, nil
}

func (s *Server) userMCPCommitReview(p userMCPPrincipal, args map[string]any) (map[string]any, error) {
	project := strings.TrimSpace(argString(args, "project"))
	sha := strings.TrimSpace(argString(args, "sha"))
	if err := s.userMCPBrowseEnsureProject(p, project); err != nil {
		s.auditUserP(p, audit.ActionCommitReviewStart, errUserMCPNotFound, map[string]any{
			"project": project, "sha": sha, "origin": "user-mcp",
		})
		return nil, errUserMCPNotFound
	}
	if sha == "" {
		return nil, errors.New("sha is required")
	}
	owner := strings.TrimSpace(argString(args, "owner"))
	repo := strings.TrimSpace(argString(args, "repo"))
	active, cwd, err := s.userMCPBrowseRepo(project, owner, repo)
	if err != nil {
		s.auditUserP(p, audit.ActionCommitReviewStart, err, map[string]any{
			"project": project, "sha": sha, "origin": "user-mcp",
		})
		return nil, err
	}
	owner, repo = active.Owner, active.Repo
	if owner == "" || repo == "" {
		err := errors.New("owner, repo, and commit sha are required")
		s.auditUserP(p, audit.ActionCommitReviewStart, err, map[string]any{
			"project": project, "sha": sha, "origin": "user-mcp",
		})
		return nil, err
	}
	if err := s.checkStartRateActor(p.ActorID); err != nil {
		s.auditUserP(p, audit.ActionCommitReviewStart, err, map[string]any{
			"project": project, "owner": owner, "repo": repo, "sha": sha, "origin": "user-mcp",
		})
		return nil, err
	}
	detail, showErr := ghpr.ShowCommitMetaWith(context.Background(), s.ghRun(), cwd, sha)
	if showErr != nil {
		s.auditUserP(p, audit.ActionCommitReviewStart, showErr, map[string]any{
			"project": project, "owner": owner, "repo": repo, "sha": sha, "origin": "user-mcp",
		})
		return nil, showErr
	}
	author := strings.TrimSpace(detail.AuthorName)
	if detail.AuthorEmail != "" {
		if author != "" {
			author += " <" + detail.AuthorEmail + ">"
		} else {
			author = detail.AuthorEmail
		}
	}
	date := ""
	if !detail.AuthorDate.IsZero() {
		date = detail.AuthorDate.UTC().Format("2006-01-02 15:04 UTC")
	}
	model := strings.TrimSpace(argString(args, "model"))
	res, startErr := s.bot.StartCommitReview(bot.CommitReviewOpts{
		Project:  project,
		Actor:    s.userMCPBrowseActor(p),
		Owner:    owner,
		Repo:     repo,
		SHA:      detail.SHA,
		ShortSHA: detail.ShortSHA,
		Subject:  detail.Subject,
		Body:     detail.Body,
		Author:   author,
		Date:     date,
		Model:    model,
		Extra:    argString(args, "extra"),
	})
	detailMap := map[string]any{
		"project": project, "owner": owner, "repo": repo, "sha": detail.SHA, "model": model,
		"threadId": res.ThreadID, "status": string(res.Status),
		"queuePos": res.QueuePos, "created": res.Created, "origin": "user-mcp",
	}
	s.auditUserP(p, audit.ActionCommitReviewStart, startErr, detailMap)
	if startErr != nil {
		return nil, startErr
	}
	return map[string]any{
		"sessionId": res.ThreadID,
		"status":    string(res.Status),
		"queuePos":  res.QueuePos,
		"created":   res.Created,
		"url":       s.sessionPublicURL(res.ThreadID),
	}, nil
}

func (s *Server) userMCPCodeOpen(p userMCPPrincipal, args map[string]any) (project string, active config.GitHubRepoRef, repoPath, ref, treeOID, clean string, err error) {
	project = strings.TrimSpace(argString(args, "project"))
	if err = s.userMCPBrowseEnsureProject(p, project); err != nil {
		return
	}
	owner, repo := argString(args, "owner"), argString(args, "repo")
	if p.isAgent() {
		if err = s.agentMustNameRepo(project, owner, repo); err != nil {
			return
		}
	}
	active, repoPath, err = s.userMCPBrowseRepo(project, owner, repo)
	if err != nil {
		return
	}
	wantRef, wantCommit := argString(args, "ref"), argString(args, "commit")
	if p.isAgent() {
		if wantRef, wantCommit, err = s.agentCodeRef(context.Background(), repoPath, wantRef, wantCommit); err != nil {
			return
		}
	}
	ref, treeOID, err = s.codeCommit(context.Background(), repoPath, wantRef, wantCommit)
	if err != nil {
		return
	}
	clean, pathErr := codetree.CleanPath(argString(args, "path"))
	if pathErr != nil {
		err = errors.New("invalid path")
		return
	}
	return
}

// codeCommit resolves a listed branch or tag, or else the repository's main branch
// on origin, and the commit to read there: the one named, or the branch's newest.
func (s *Server) codeCommit(ctx context.Context, repoPath, ref, commit string) (picked, oid string, err error) {
	branches, _ := gitworktree.OriginTrackingRefs(ctx, repoPath)
	tags, _ := codetree.TagRefs(ctx, s.codeRun(), repoPath)
	fallback := gitworktree.ResolveCommitsRef(ctx, repoPath, "")
	rev := pickCodeRef(branches, tags, strings.TrimSpace(ref), fallback)
	requested, err := normalizeCommit(commit)
	if err != nil {
		return rev.Ref, "", err
	}
	oid, err = codetree.ResolveCommit(ctx, s.codeRun(), repoPath, rev.Qualified)
	if err == nil && requested != "" {
		oid, err = codetree.ResolveCommit(ctx, s.codeRun(), repoPath, requested)
	}
	return rev.Ref, oid, err
}

func (s *Server) userMCPCodeList(p userMCPPrincipal, args map[string]any) (map[string]any, error) {
	project, active, repoPath, ref, treeOID, clean, err := s.userMCPCodeOpen(p, args)
	if err != nil {
		return nil, err
	}
	node, readErr := codetree.Read(context.Background(), s.codeRun(), repoPath, treeOID, clean)
	if readErr != nil {
		if errors.Is(readErr, codetree.ErrNotFound) {
			return nil, errUserMCPNotFound
		}
		return nil, readErr
	}
	if !node.Dir {
		return nil, errors.New("not a directory")
	}
	kids := node.Children
	clipped := false
	total := len(kids)
	if len(kids) > codeListCap {
		clipped = true
		kids = kids[:codeListCap]
	}
	entries := make([]map[string]any, 0, len(kids))
	for _, e := range kids {
		rel := e.Name
		if clean != "" {
			rel = clean + "/" + e.Name
		}
		row := map[string]any{
			"name": e.Name,
			"path": rel,
			"kind": userMCPCodeKind(e),
		}
		if e.Size >= 0 {
			row["size"] = e.Size
		}
		switch e.Kind() {
		case codetree.KindSubmodule:
			row["meta"] = "submodule " + shortOID(e.OID)
		case codetree.KindSymlink:
			row["meta"] = "symlink"
		}
		entries = append(entries, row)
	}
	out := map[string]any{
		"project": project,
		"owner":   active.Owner,
		"repo":    active.Repo,
		"ref":     ref,
		"commit":  treeOID,
		"path":    clean,
		"entries": entries,
		"total":   total,
		"clipped": clipped,
	}
	query := argString(args, "q")
	s.userMCPAttachCodeQuery(out, repoPath, treeOID, query)
	switch {
	case !p.isAgent():
		s.userMCPAttachCodePicker(out, repoPath, ref, treeOID)
	case clean == "" && strings.TrimSpace(query) == "":
		// The page fills its menus from this. An agent needs the branches at most
		// once, and has commits_list for the commits.
		s.userMCPAttachCodePicker(out, repoPath, ref, treeOID)
		delete(out, "commits")
	}
	return out, nil
}

// userMCPAttachCodeQuery is the web Open file search. q matches path fragments
// and returns a capped match list beside the directory listing.
func (s *Server) userMCPAttachCodeQuery(out map[string]any, repoPath, treeOID, q string) {
	q = strings.TrimSpace(q)
	if q == "" {
		return
	}
	out["query"] = q
	paths, err := codetree.ListPaths(context.Background(), s.codeRun(), repoPath, treeOID)
	if err != nil {
		if errors.Is(err, codetree.ErrOutputCapped) {
			out["queryNote"] = "This tree is too large to search."
			return
		}
		out["queryNote"] = "Could not list this revision."
		return
	}
	shown, total := filterCodePaths(paths, q)
	matches := make([]map[string]any, 0, len(shown))
	for _, p := range shown {
		matches = append(matches, map[string]any{"name": p, "path": p})
	}
	out["matches"] = matches
	out["queryTotal"] = total
	out["queryShown"] = len(shown)
	out["queryClipped"] = total > len(shown)
}

func (s *Server) userMCPAttachCodePicker(out map[string]any, repoPath, ref, treeOID string) {
	ctx := context.Background()
	branches, _ := gitworktree.OriginTrackingRefs(ctx, repoPath)
	if branches == nil {
		branches = []string{}
	}
	if ref != "" && !slices.Contains(branches, ref) {
		branches = append(branches, ref)
	}
	tags, _ := codetree.TagRefs(ctx, s.codeRun(), repoPath)
	tagRows := make([]map[string]any, 0, len(tags))
	for _, tag := range tags {
		tagRows = append(tagRows, map[string]any{
			"ref": tag, "label": strings.TrimPrefix(tag, "refs/tags/"),
		})
	}
	list, _ := ghpr.ListCommitsWith(ctx, s.ghRun(), repoPath, ghpr.CommitListOpts{
		Ref:   ref,
		Limit: ghpr.DefaultCommitListLimit,
	})
	commits := make([]map[string]any, 0, len(list))
	for _, c := range list {
		short := c.ShortSHA
		if short == "" {
			short = c.SHA
			if len(short) > 7 {
				short = short[:7]
			}
		}
		commits = append(commits, map[string]any{
			"sha": c.SHA, "short": short, "subject": c.Subject,
		})
	}
	out["branches"] = branches
	out["tags"] = tagRows
	out["commits"] = commits
	out["tip"] = treeOID
}

func (s *Server) userMCPCodeRead(p userMCPPrincipal, args map[string]any) (map[string]any, error) {
	out, body, err := s.userMCPCodeBody(p, args)
	if err != nil || body == "" {
		return out, err
	}
	parts, tooMany := splitCodeLines(body)
	if tooMany {
		out["tooMany"] = true
		return out, nil
	}
	out["content"] = strings.Join(parts, "\n")
	out["lines"] = len(parts)
	return out, nil
}

// userMCPCodeBody describes one file and returns its text. The text is empty when
// there is none to show, and out says why.
func (s *Server) userMCPCodeBody(p userMCPPrincipal, args map[string]any) (map[string]any, string, error) {
	project, active, repoPath, ref, treeOID, clean, err := s.userMCPCodeOpen(p, args)
	if err != nil {
		return nil, "", err
	}
	if clean == "" {
		return nil, "", errors.New("path is required")
	}
	node, readErr := codetree.Read(context.Background(), s.codeRun(), repoPath, treeOID, clean)
	if readErr != nil {
		if errors.Is(readErr, codetree.ErrNotFound) {
			return nil, "", errUserMCPNotFound
		}
		// git ls-tree -l prints BAD when the blob is not in this clone.
		if strings.Contains(readErr.Error(), `parsing "BAD"`) {
			return map[string]any{
				"project": project, "owner": active.Owner, "repo": active.Repo,
				"ref": ref, "commit": treeOID, "path": clean, "missingObject": true,
			}, "", nil
		}
		return nil, "", readErr
	}
	if node.Dir {
		return nil, "", errors.New("not a file")
	}
	out := map[string]any{
		"project":   project,
		"owner":     active.Owner,
		"repo":      active.Repo,
		"ref":       ref,
		"commit":    treeOID,
		"path":      clean,
		"size":      node.Entry.Size,
		"mode":      node.Entry.Mode,
		"blob":      node.Entry.OID,
		"symlink":   node.Symlink,
		"submodule": node.Submodule,
	}
	if node.Submodule {
		return out, "", nil
	}
	if node.Entry.Size > codetree.MaxBlobBytes {
		out["tooBig"] = true
		return out, "", nil
	}
	body, blobErr := codetree.ReadBlob(context.Background(), s.codeRun(), repoPath, node.Entry.OID, node.Entry.Size, codetree.MaxBlobBytes)
	if errors.Is(blobErr, codetree.ErrTooBig) {
		out["tooBig"] = true
		return out, "", nil
	}
	if blobErr != nil {
		out["missingObject"] = true
		return out, "", nil
	}
	if node.Symlink {
		if !codetree.Binary(body) {
			out["linkText"] = string(body)
		} else {
			out["binary"] = true
		}
		return out, "", nil
	}
	if codetree.Binary(body) {
		out["binary"] = true
		return out, "", nil
	}
	if codetree.LFSPointer(body) {
		out["lfs"] = true
	}
	if len(body) == 0 {
		out["empty"] = true
		out["content"] = ""
		return out, "", nil
	}
	return out, string(body), nil
}

// userMCPCodeRaw returns the blob a phone needs to render or save a file.
// /code/file stays the line-oriented read; binary files have no content there.
func (s *Server) userMCPCodeRaw(p userMCPPrincipal, args map[string]any) (map[string]any, error) {
	project, active, repoPath, ref, treeOID, clean, err := s.userMCPCodeOpen(p, args)
	if err != nil {
		return nil, err
	}
	if clean == "" {
		return nil, errors.New("path is required")
	}
	node, readErr := codetree.Read(context.Background(), s.codeRun(), repoPath, treeOID, clean)
	if readErr != nil {
		if errors.Is(readErr, codetree.ErrNotFound) {
			return nil, errUserMCPNotFound
		}
		return nil, readErr
	}
	if node.Dir {
		return nil, errors.New("not a file")
	}
	out := map[string]any{
		"project": project,
		"owner":   active.Owner,
		"repo":    active.Repo,
		"ref":     ref,
		"commit":  treeOID,
		"path":    clean,
		"size":    node.Entry.Size,
		"mode":    node.Entry.Mode,
	}
	if node.Submodule {
		out["submodule"] = true
		return out, nil
	}
	if node.Entry.Size > codetree.MaxBlobBytes {
		return nil, errors.New("file is too large to download")
	}
	body, blobErr := codetree.ReadBlob(context.Background(), s.codeRun(), repoPath, node.Entry.OID, node.Entry.Size, codetree.MaxBlobBytes)
	if errors.Is(blobErr, codetree.ErrTooBig) {
		return nil, errors.New("file is too large to download")
	}
	if blobErr != nil {
		return nil, blobErr
	}
	binary := codetree.Binary(body)
	out["binary"] = binary
	out["symlink"] = node.Symlink
	if binary {
		out["encoding"] = "base64"
		out["contentType"] = "application/octet-stream"
		out["content"] = base64.StdEncoding.EncodeToString(body)
		return out, nil
	}
	out["encoding"] = "utf-8"
	out["contentType"] = "text/plain; charset=utf-8"
	out["content"] = string(body)
	return out, nil
}

func userMCPCodeKind(e codetree.Entry) string {
	switch e.Kind() {
	case codetree.KindDir:
		return "dir"
	case codetree.KindSymlink:
		return "symlink"
	case codetree.KindSubmodule:
		return "submodule"
	default:
		return "file"
	}
}

func (s *Server) userMCPInboxList(p userMCPPrincipal) (map[string]any, error) {
	rows := []map[string]any{}
	if strings.TrimSpace(p.ActorID) == "" || s.bot == nil {
		return map[string]any{"items": rows}, nil
	}
	store := s.bot.Inbox()
	if store == nil {
		return map[string]any{"items": rows}, nil
	}
	items, err := store.List(p.ActorID)
	if err != nil {
		return nil, errors.New("could not read your inbox")
	}
	cur := store.ReadCursor(p.ActorID)
	for _, it := range items {
		if p.ReadOnly && it.Kind == inbox.KindMessage {
			continue // its subject is part of a message, which such a token may not read
		}
		if strings.TrimSpace(it.Project) != "" {
			if err := s.userMCPBrowseEnsureProject(p, it.Project); err != nil {
				continue
			}
		}
		rows = append(rows, map[string]any{
			"seq":     it.Seq,
			"at":      it.At,
			"kind":    it.Kind,
			"subject": it.Subject,
			"body":    it.Body,
			"url":     it.URL,
			"unitId":  it.UnitID,
			"project": it.Project,
			"unread":  cur.Unread(it.Seq),
		})
	}
	return map[string]any{"items": rows}, nil
}

func (s *Server) userMCPTodayList(p userMCPPrincipal, project string) (map[string]any, error) {
	project = strings.TrimSpace(project)
	if project != "" {
		if err := s.userMCPBrowseEnsureProject(p, project); err != nil {
			return nil, err
		}
	}
	q := bot.WaitingQuery{ActorID: p.ActorID}
	if p.ActorID != "" {
		q.LookupIDs = s.reviewerLookupIDs(p.ActorID)
	}
	if !config.RoleAtLeast(p.Role, config.WebRoleAdmin) {
		q.Among = s.cfg.ProjectsVisibleTo(p.ActorID, p.Role)
	}
	if project != "" {
		q.Project = project
	}
	waiting := bot.WaitingBoard{}
	ready := bot.ReadyBoard{}
	if s.bot != nil {
		waiting = s.bot.ListWaitingOnYou(q)
		among := q.Among
		if among == nil && !config.RoleAtLeast(p.Role, config.WebRoleAdmin) {
			among = []string{} // nil means every project
		}
		ready = s.bot.ListReadyToMerge(project, among)
	}
	facts := s.prFactsFor(p, project)
	waitRows := make([]map[string]any, 0, len(waiting.Rows))
	for _, r := range waiting.Rows {
		reasons := make([]string, 0, len(r.Reasons))
		for _, reason := range r.Reasons {
			reasons = append(reasons, string(reason))
		}
		row := map[string]any{
			"kind":         r.Kind,
			"sessionId":    r.ThreadID,
			"project":      r.Project,
			"title":        r.Title,
			"caseKey":      r.CaseKey,
			"url":          r.URL,
			"reasons":      reasons,
			"updatedAt":    r.UpdatedAt,
			"decisionText": r.DecisionText,
			"prNumber":     r.PRNumber,
			"prUrl":        r.PRURL,
			"ownerName":    r.Owner,
		}
		if r.PRNumber > 0 {
			if known, ok := facts.row(r.Project, r.GHOwner, r.GHRepo, r.PRNumber); ok {
				row["facts"], row["prTitle"] = s.prFactsJSON(known), known.Title
				if r.Kind == bot.WaitingKindReview {
					// The one who waits is the viewer, so name whose work it is.
					row["ownerName"] = known.OwnerName
					if r.Title == fmt.Sprintf("%s/%s#%d", r.GHOwner, r.GHRepo, r.PRNumber) && known.Title != "" {
						row["title"] = known.Title
					}
				}
			}
		}
		waitRows = append(waitRows, row)
	}
	sessions, matched := s.userMCPTodaySessions(p, waiting.Project)
	sessRows := make([]map[string]any, 0, len(sessions))
	for _, t := range sessions {
		row := map[string]any{
			"sessionId":  t.ThreadID,
			"project":    t.Project,
			"goal":       t.Goal,
			"label":      t.Label,
			"mode":       t.Mode,
			"running":    t.Running,
			"updatedAt":  t.UpdatedAt,
			"url":        s.sessionPublicURL(t.ThreadID),
			"turnCount":  t.TurnCount,
			"lastUser":   t.LastUser,
			"lastPrompt": t.LastPrompt,
		}
		facts.describe(row, t)
		userMCPSessionStateJSON(row, t)
		sessRows = append(sessRows, row)
	}
	return map[string]any{
		"project":        project,
		"waiting":        waitRows,
		"waitingMatched": waiting.Matched,
		"waitingShown":   waiting.Shown,
		"ready":          s.userMCPShipRowsJSON(ready.Rows),
		"readyMatched":   ready.Matched,
		"oldPrs":         ready.Old,

		"conflicts":        s.userMCPShipRowsJSON(ready.Conflicts),
		"conflictsMatched": ready.ConflictsMatched,

		"sessions":       sessRows,
		"sessionMatched": matched,
		"sessionShown":   len(sessRows),
	}, nil
}

func (s *Server) userMCPTodaySessions(p userMCPPrincipal, project string) ([]history.Summary, int) {
	actorID := strings.TrimSpace(p.ActorID)
	if actorID == "" || s.history == nil || s.sessions == nil {
		return nil, 0
	}
	threads, err := s.history.List()
	if err != nil {
		return nil, 0
	}
	threads = mergeSessionRows(threads, s.sessions.List())
	threads = s.filterThreadsVisibleFor(p.ActorID, p.Role, threads)
	threads = dropOwnerOnlyRows(threads)
	annotateSessionRunning(threads, s.bot)
	return clipTodaySessions(threads, sessionFilters{
		State:    "active",
		Owner:    sessionOwnerMine,
		ViewerID: actorID,
		Project:  project,
	}, time.Now())
}

func (s *Server) userMCPShipList(p userMCPPrincipal, project, state string) (map[string]any, error) {
	project = strings.TrimSpace(project)
	if project != "" {
		if err := s.userMCPBrowseEnsureProject(p, project); err != nil {
			return nil, err
		}
	}
	var board bot.ShipBoard
	if s.bot == nil {
		board = bot.ShipBoard{Rows: []bot.ShipPRRow{}}
	} else if config.RoleAtLeast(p.Role, config.WebRoleAdmin) {
		board = s.bot.ListShipBoard(project, state)
	} else {
		board = s.bot.ListShipBoardAmong(project, state, s.cfg.ProjectsVisibleTo(p.ActorID, p.Role))
	}
	rows := s.userMCPShipRowsJSON(board.Rows)
	return map[string]any{
		"project":          board.ProjectFilter,
		"state":            board.StateFilter,
		"rows":             rows,
		"open":             board.Open,
		"draft":            board.Draft,
		"checksFailing":    board.ChecksFailing,
		"changesRequested": board.ChangesRequested,
		"approved":         board.Approved,
		"merged":           board.Merged,
		"closed":           board.Closed,
		"total":            board.Total,
		"ready":            board.Ready,
		"old":              board.Old,
		"conflicts":        board.Conflicts,
	}, nil
}

func (s *Server) userMCPShipRowsJSON(board []bot.ShipPRRow) []map[string]any {
	rows := make([]map[string]any, 0, len(board))
	for _, r := range board {
		row := userMCPShipRowJSON(r)
		row["facts"] = s.prFactsJSON(r)
		if r.MergeJob.Active() {
			job := s.userMCPMergeJobJSON(r.MergeJob)
			// The merge may have been asked for in another project that tracks the
			// same pull request, and its name is not for every viewer.
			delete(job, "project")
			row["mergeJob"] = job
		}
		if q := s.bot.QuickReviewFor(r.Project, r.GHOwner, r.GHRepo, r.Number); q.Running {
			row["quickReview"] = map[string]any{"running": true}
		} else if q.HeadSHA != "" && strings.EqualFold(q.HeadSHA, r.HeadSHA) {
			quick := map[string]any{
				"summary": q.Review.Summary, "findings": len(q.Review.Findings), "high": q.High(), "deep": q.Deep(),
			}
			if n := s.bot.RowReviewNeed(r); n.Need != "" {
				quick["need"] = n.Need
				if len(n.Reasons) > 0 {
					quick["reason"] = n.Reasons[0].Text
				}
			}
			row["quickReview"] = quick
		}
		if s.bot.DeepReviewRunning(r.Project, r.GHOwner, r.GHRepo, r.Number) {
			row["deepReview"] = map[string]any{"running": true}
		}
		rows = append(rows, row)
	}
	return rows
}

func userMCPShipRowJSON(r bot.ShipPRRow) map[string]any {
	return map[string]any{
		"sessionId":         r.ThreadID,
		"project":           r.Project,
		"ownerId":           r.OwnerID,
		"ownerName":         r.OwnerName,
		"goal":              r.Goal,
		"label":             r.Label,
		"running":           r.Running,
		"queue":             r.Queue,
		"updatedAt":         r.UpdatedAt,
		"url":               r.URL,
		"number":            r.Number,
		"state":             r.State,
		"title":             r.Title,
		"checks":            r.Checks,
		"review":            r.Review,
		"headRef":           r.HeadRef,
		"headSha":           r.HeadSHA,
		"isDraft":           r.IsDraft,
		"ghOwner":           r.GHOwner,
		"ghRepo":            r.GHRepo,
		"checksFailing":     r.ChecksFailing,
		"fromCase":          r.FromCase,
		"sessionCount":      r.SessionCount,
		"createdAt":         userMCPTimeJSON(r.CreatedAt),
		"mergeState":        r.MergeState,
		"teamRollup":        r.TeamRollup,
		"imported":          r.Imported,
		"teamReviewSummary": r.TeamReviewSummary,
		"caseTitle":         r.CaseTitle,
		"casePhase":         r.CasePhase,
		"labelManual":       r.LabelManual,
		"ready":             r.Ready,
		"old":               r.Old,
	}
}

func (s *Server) userMCPReviewsList(p userMCPPrincipal, project, status string) (map[string]any, error) {
	project = strings.TrimSpace(project)
	if project != "" {
		if err := s.userMCPBrowseEnsureProject(p, project); err != nil {
			return nil, err
		}
	}
	status = strings.ToLower(strings.TrimSpace(status))
	if status == "" {
		status = reviewstore.StatusPending
	}
	rows := []map[string]any{}
	pending := 0
	store := s.reviewsStore()
	if store != nil && p.ActorID != "" {
		facts := s.prFactsFor(p, project)
		reqs := store.ListForReviewerAny(s.reviewerLookupIDs(p.ActorID), project, status)
		for _, req := range reqs {
			if !s.userMCPReviewVisible(p, req.Project) {
				continue
			}
			bucket := store.ListForPR(req.Owner, req.Repo, req.Number)
			head := bucket.LastHeadSHA
			row := map[string]any{
				"id":            req.ID,
				"owner":         req.Owner,
				"repo":          req.Repo,
				"number":        req.Number,
				"project":       req.Project,
				"sessionId":     req.ThreadID,
				"status":        req.Status,
				"requesterId":   req.RequesterID,
				"requesterName": req.RequesterName,
				"reviewerId":    req.ReviewerID,
				"note":          req.Note,
				"headSha":       req.HeadSHA,
				"headNow":       head,
				"state":         bucket.LastState,
				"stale":         req.HeadSHA != "" && head != "" && !strings.EqualFold(req.HeadSHA, head),
				"createdAt":     userMCPTimeJSON(req.CreatedAt),
				"prUrl":         fmt.Sprintf("https://github.com/%s/%s/pull/%d", req.Owner, req.Repo, req.Number),
			}
			if r, ok := facts.row(req.Project, req.Owner, req.Repo, req.Number); ok {
				row["title"], row["facts"] = r.Title, s.prFactsJSON(r)
			}
			rows = append(rows, row)
		}
		pending = s.pendingReviewCount(p, store, project)
	}
	return map[string]any{
		"project": project,
		"status":  status,
		"reviews": rows,
		"pending": pending,
	}, nil
}

func (s *Server) userMCPReviewVisible(p userMCPPrincipal, project string) bool {
	project = strings.TrimSpace(project)
	if project != "" {
		return s.userMCPBrowseEnsureProject(p, project) == nil
	}
	return config.RoleAtLeast(p.Role, config.WebRoleAdmin)
}

func (s *Server) userMCPWorktreesList(p userMCPPrincipal, project string) (map[string]any, error) {
	project = strings.TrimSpace(project)
	if project != "" {
		if err := s.userMCPBrowseEnsureProject(p, project); err != nil {
			return nil, err
		}
	}
	var list []bot.WorktreeInfo
	if s.bot != nil {
		list = s.bot.ListWorktrees()
		s.bot.MeasureWorktrees()
	}
	if !config.RoleAtLeast(p.Role, config.WebRoleAdmin) {
		allowed := make(map[string]struct{})
		for _, n := range s.cfg.ProjectsVisibleTo(p.ActorID, p.Role) {
			allowed[n] = struct{}{}
		}
		filtered := make([]bot.WorktreeInfo, 0, len(list))
		for _, w := range list {
			if _, ok := allowed[w.Project]; ok {
				filtered = append(filtered, w)
			}
		}
		list = filtered
	}
	if project != "" {
		list = filterWorktreesProject(list, project)
	}
	rows := make([]map[string]any, 0, len(list))
	for _, w := range list {
		row := map[string]any{
			"threadId":     w.ThreadID,
			"project":      w.Project,
			"branch":       w.Branch,
			"lastActiveAt": w.LastActiveAt,
			"idleFor":      w.IdleFor,
			"busy":         w.Busy,
			"onDisk":       w.OnDisk,
			"hasSession":   w.HasSession,
			"idlePastTTL":  w.IdlePastTTL,
		}
		if w.SizeBytes != nil {
			row["sizeBytes"] = *w.SizeBytes
		}
		if w.Unsaved != nil {
			row["unsaved"] = *w.Unsaved
		}
		if e, ok := s.sessions.Get(w.ThreadID); ok && e.ReadableBy(p.ActorID) {
			row["title"] = cmp.Or(strings.TrimSpace(e.Goal), strings.TrimSpace(e.CustomerTitle))
			row["ownerName"] = e.OwnerName
		}
		rows = append(rows, row)
	}
	return map[string]any{"worktrees": rows, "idleTTLDays": s.cfg.WorktreeIdleTTLDaysValue()}, nil
}

func userMCPCommitJSON(c ghpr.CommitSummary) map[string]any {
	out := map[string]any{
		"sha":         c.SHA,
		"shortSha":    c.ShortSHA,
		"subject":     c.Subject,
		"authorName":  c.AuthorName,
		"authorEmail": c.AuthorEmail,
	}
	if !c.AuthorDate.IsZero() {
		out["authorDate"] = c.AuthorDate.UTC().Format(time.RFC3339)
	}
	if n := prInSubject(c.Subject); n > 0 {
		out["pullRequest"] = n
	}
	return out
}

func userMCPDiffIndexJSON(index ghpr.DiffIndex) map[string]any {
	files := make([]map[string]any, 0, len(index.Files))
	for _, f := range index.Files {
		files = append(files, map[string]any{
			"path":      f.Path,
			"oldPath":   f.OldPath,
			"status":    f.Status,
			"adds":      f.Adds,
			"dels":      f.Dels,
			"binary":    f.Binary,
			"generated": ghpr.IsGeneratedPath(f.Path),
		})
	}
	return map[string]any{
		"files":     files,
		"totalAdds": index.TotalAdds,
		"totalDels": index.TotalDels,
		"truncated": index.Truncated,
	}
}

func userMCPDiffFileJSON(diff ghpr.Diff, reqPath string, err error) map[string]any {
	frag := fileFragFromDiff(diff, reqPath)
	out := map[string]any{
		"path":      frag.Path,
		"truncated": frag.Truncated,
		"hunks":     frag.Hunks,
	}
	if err != nil {
		out["error"] = err.Error()
	}
	return out
}

func browseArgInt(args map[string]any, key string) (int, bool) {
	if args == nil {
		return 0, false
	}
	v, ok := args[key]
	if !ok || v == nil {
		return 0, false
	}
	switch t := v.(type) {
	case int:
		return t, true
	case int32:
		return int(t), true
	case int64:
		return int(t), true
	case float64:
		return int(t), true
	case float32:
		return int(t), true
	case string:
		n, err := strconv.Atoi(strings.TrimSpace(t))
		if err != nil {
			return 0, false
		}
		return n, true
	default:
		n, err := strconv.Atoi(strings.TrimSpace(fmt.Sprint(t)))
		if err != nil {
			return 0, false
		}
		return n, true
	}
}
