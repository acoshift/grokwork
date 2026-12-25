package web

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/acoshift/grokwork/internal/audit"
	"github.com/acoshift/grokwork/internal/bot"
	"github.com/acoshift/grokwork/internal/config"
	"github.com/acoshift/grokwork/internal/ghpr"
	"github.com/acoshift/grokwork/internal/grokrun"
	"github.com/acoshift/grokwork/internal/history"
	"github.com/acoshift/grokwork/internal/sessionstore"
	"github.com/acoshift/grokwork/internal/spend"
	"github.com/acoshift/grokwork/internal/timeline"
	"github.com/acoshift/grokwork/internal/usermcp"
)

const userMCPTurnCap = 20

var (
	errUserMCPNotFound  = errors.New("not found")
	errUserMCPForbidden = errors.New("forbidden")
)

func (s *Server) callUserMCPTool(ctx context.Context, p userMCPPrincipal, name string, args map[string]any) (any, error) {
	gates := s.userMCPGates(p)
	if !usermcp.ToolAllowed(name, gates) {
		if _, known := userMCPKnownTool(name); !known {
			return nil, fmt.Errorf("unknown tool %q", name)
		}
		if userMCPFeatureOff(name, gates) {
			s.auditUserP(p, audit.ActionAccessDeny, errUserMCPNotFound, map[string]any{
				"tool": name, "reason": "feature_off",
			})
			return nil, errUserMCPNotFound
		}
		s.auditUserP(p, audit.ActionAccessDeny, errUserMCPForbidden, map[string]any{
			"tool": name, "reason": "forbidden",
		})
		return nil, errUserMCPForbidden
	}
	if err := s.userMCPChatRefusal(p, name, args); err != nil {
		s.auditUserP(p, audit.ActionAccessDeny, err, map[string]any{
			"tool": name, "reason": "project_agent_chat",
		})
		return nil, err
	}
	switch name {
	case usermcp.ToolWhoami:
		return s.userMCPWhoami(p), nil
	case usermcp.ToolProjectsList:
		return s.userMCPProjectsList(p), nil
	case usermcp.ToolSessionsList:
		return s.userMCPSessionsList(p, args)
	case usermcp.ToolSessionGet:
		return s.userMCPSessionGet(p, argString(args, "sessionId"))
	case usermcp.ToolUploadCreate:
		return s.userMCPUploadCreate(ctx, p, args)
	case usermcp.ToolSessionStart:
		return s.userMCPSessionStart(p, args)
	case usermcp.ToolSessionContinue:
		return s.userMCPSessionContinue(p, args)
	case usermcp.ToolSessionCancel:
		return s.userMCPSessionCancel(p, argString(args, "sessionId"))
	case usermcp.ToolSessionStatus:
		return s.userMCPSessionStatus(p, argString(args, "sessionId"))
	case usermcp.ToolProjectAgentSend:
		return s.userMCPProjectAgentSend(p, args)
	default:
		if out, err, ok := s.callUserMCPBrowse(p, name, args); ok {
			return out, err
		}
		if out, err, ok := s.callUserMCPCasesIssues(p, name, args); ok {
			return out, err
		}
		if out, err, ok := s.callUserMCPPRs(p, name, args); ok {
			return out, err
		}
		if out, err, ok := s.callUserMCPOps(p, name, args); ok {
			return out, err
		}
		return nil, fmt.Errorf("unknown tool %q", name)
	}
}

// userMCPChatTools are the tools that may name a project-agent chat. The others
// take it for a unit of work. session_reset, for one, would label it abandoned and
// drop its conversation without the marker ResetProjectAgent leaves.
var userMCPChatTools = map[string]bool{
	usermcp.ToolSessionGet:     true,
	usermcp.ToolSessionStatus:  true,
	usermcp.ToolSessionCancel:  true,
	usermcp.ToolSessionDequeue: true,
}

func (s *Server) userMCPChatRefusal(p userMCPPrincipal, name string, args map[string]any) error {
	if userMCPChatTools[name] || s.sessions == nil {
		return nil
	}
	for _, key := range []string{"sessionId", "threadId"} {
		e, ok := s.sessions.Get(strings.TrimSpace(argString(args, key)))
		if !ok || !e.IsProjectAgent() {
			continue
		}
		if !e.ReadableBy(p.ActorID) {
			return errUserMCPNotFound
		}
		return fmt.Errorf("%s does not work on a chat with a project's agent: write to it with %s", name, usermcp.ToolProjectAgentSend)
	}
	return nil
}

func userMCPFeatureOff(name string, g usermcp.Gates) bool {
	switch name {
	case usermcp.ToolUploadCreate, usermcp.ToolSessionStart, usermcp.ToolSessionContinue, usermcp.ToolSessionCancel, usermcp.ToolSessionClaim, usermcp.ToolSessionLabel, usermcp.ToolSessionGoal, usermcp.ToolSessionReset, usermcp.ToolSessionDequeue,
		usermcp.ToolCaseCreate, usermcp.ToolCaseEscalate, usermcp.ToolCaseAnswer, usermcp.ToolCaseClose, usermcp.ToolCaseReopen, usermcp.ToolCaseCustomerUpdate, usermcp.ToolCaseLink, usermcp.ToolCaseUnlink,
		usermcp.ToolIssueFix, usermcp.ToolIssueImplement, usermcp.ToolIssuePlan, usermcp.ToolIssueItemStart, usermcp.ToolLinearFix, usermcp.ToolClickUpFix, usermcp.ToolErrorInvestigate, usermcp.ToolErrorFix, usermcp.ToolErrorResolve,
		usermcp.ToolPRAddressCI, usermcp.ToolPRAddressReview, usermcp.ToolPRAgentReview, usermcp.ToolPRAsk, usermcp.ToolPRResolveConflicts, usermcp.ToolCommitReview, usermcp.ToolDeployGenerate:
		return !g.StartSessions
	case usermcp.ToolIssueCreate, usermcp.ToolIssueComment, usermcp.ToolIssueClose, usermcp.ToolPRComment, usermcp.ToolPRClose, usermcp.ToolPRGitHubReview, usermcp.ToolPRUpdateBranch, usermcp.ToolActionsDispatch:
		return !g.GitHubWrites
	case usermcp.ToolPRTeamReview, usermcp.ToolPRReviewRequest, usermcp.ToolPRReviewRequestCancel:
		return !g.PRReviews
	case usermcp.ToolPRMerge:
		return !g.Merge
	case usermcp.ToolSessionWake:
		return !g.GrokBuildHook
	case usermcp.ToolProjectAgentSend:
		return !g.ProjectAgent
	case usermcp.ToolDeployTrigger, usermcp.ToolDeployCancel, usermcp.ToolDeployRedeploy:
		return !g.Deploy
	case usermcp.ToolFilesUpload, usermcp.ToolFilesDelete:
		return !g.Storage
	default:
		return false
	}
}

func userMCPKnownTool(name string) (usermcp.ToolDef, bool) {
	for _, d := range usermcp.ToolDefs() {
		if d.Name == name {
			return d, true
		}
	}
	return usermcp.ToolDef{}, false
}

func (s *Server) userMCPWhoami(p userMCPPrincipal) map[string]any {
	projects := s.cfg.ProjectsVisibleTo(p.ActorID, p.Role)
	if projects == nil {
		projects = []string{}
	}
	caps := map[string]any{}
	for _, proj := range projects {
		c := s.cfg.ResolveCapabilities(proj, p.ActorID)
		caps[proj] = map[string]bool{
			"investigate":        c.Investigate,
			"draftCustomerReply": c.DraftCustomerReply,
			"fileEscalation":     c.FileEscalation,
			"safeOps":            c.SafeOps,
			"startSessions":      c.StartSessions,
			"githubWrites":       c.GithubWrites,
			"merge":              c.Merge,
			"approve":            c.Approve,
			"adminProject":       c.AdminProject,
			"canShip":            c.CanShip(),
		}
	}
	return map[string]any{
		"actorId":     p.ActorID,
		"displayName": p.DisplayName,
		"role":        string(p.Role),
		"projects":    projects,
		"features": map[string]bool{
			"githubWrites":  s.cfg.FeatureGitHubWrites(),
			"merge":         s.cfg.FeatureMerge(),
			"startSessions": s.cfg.FeatureStartSessions(),
			"prReviews":     s.cfg.FeaturePRReviews(),
			"deploy":        s.cfg.FeatureDeploy(),
			"storage":       s.cfg.FeatureStorage(),
			"projectAgent":  s.cfg.FeatureProjectAgent(),
		},
		"capabilities": caps,
	}
}

func (s *Server) userMCPProjectsList(p userMCPPrincipal) map[string]any {
	names := s.cfg.ProjectsVisibleTo(p.ActorID, p.Role)
	type card struct {
		label                                   string
		running, queued, openPRs, checksFailing int
		sessions                                int
		lastActivity                            string
		inactive                                bool
	}
	idx := make(map[string]int, len(names))
	cards := make([]card, len(names))
	for i, n := range names {
		idx[n] = i
		cards[i].label = n
		cards[i].inactive = s.cfg.ProjectDisabled(n)
	}
	runs := []map[string]any{}
	if s.bot != nil {
		snap := s.dropPrivateRuns(s.bot.StatusSnapshot(), p.ActorID)
		visible := make([]bot.ActiveRun, 0, len(snap.ActiveRuns))
		for _, r := range snap.ActiveRuns {
			i, ok := idx[r.Project]
			if !ok {
				continue
			}
			visible = append(visible, r)
			cards[i].running++
			cards[i].queued += r.QueueLen
		}
		runs = userMCPActiveRunsJSON(visible)
		for i, r := range visible {
			s.userMCPDescribeRun(runs[i], r)
		}
		for _, r := range s.bot.ListShipBoard("", "all").Rows {
			i, ok := idx[r.Project]
			if !ok {
				continue
			}
			switch r.State {
			case "OPEN", "DRAFT":
				cards[i].openPRs++
				if r.ChecksFailing {
					cards[i].checksFailing++
				}
			}
		}
	}
	if s.history != nil {
		if threads, err := s.history.List(); err == nil {
			if s.sessions != nil {
				threads = mergeSessionRows(threads, s.sessions.List())
			}
			threads = dropOwnerOnlyRows(threads)
			lastAt := make([]string, len(names))
			for _, t := range threads {
				i, ok := idx[t.Project]
				if !ok {
					continue
				}
				cards[i].sessions++
				if t.UpdatedAt > lastAt[i] {
					lastAt[i] = t.UpdatedAt
				}
			}
			for i := range cards {
				cards[i].lastActivity = relativeAge(lastAt[i])
			}
		}
	}
	list := make([]map[string]any, 0, len(cards))
	for _, c := range cards {
		list = append(list, map[string]any{
			"name": c.label, "running": c.running, "queued": c.queued,
			"openPRs": c.openPRs, "checksFailing": c.checksFailing,
			"sessions": c.sessions, "lastActivity": c.lastActivity, "inactive": c.inactive,
		})
	}
	return map[string]any{"projects": list, "runs": runs}
}

func userMCPActiveRunsJSON(runs []bot.ActiveRun) []map[string]any {
	out := make([]map[string]any, 0, len(runs))
	for _, r := range runs {
		out = append(out, map[string]any{
			"sessionId": r.ThreadID,
			"project":   r.Project,
			"elapsed":   r.Elapsed,
			"queueLen":  r.QueueLen,
			"activity":  r.Activity,
		})
	}
	return out
}

// userMCPDescribeRun adds what names a run in a list: its title, who started
// the session, and when this run began. The caller has checked visibility.
func (s *Server) userMCPDescribeRun(row map[string]any, r bot.ActiveRun) {
	var e sessionstore.Entry
	if s.sessions != nil {
		e, _ = s.sessions.Get(r.ThreadID)
	}
	goal := strings.TrimSpace(e.Goal)
	if goal == "" && e.IsCase() {
		goal = strings.TrimSpace(e.CustomerTitle)
	}
	if goal == "" {
		// A first turn has no history yet, so the prompt is all there is.
		prompt := []rune(strings.TrimSpace(r.Prompt))
		goal = string(prompt[:min(len(prompt), 200)])
	}
	row["goal"] = goal
	row["startedById"] = cmp.Or(e.CreatedBy, e.OwnerID)
	row["startedByName"] = cmp.Or(e.CreatedByName, e.OwnerName)
	row["startedAt"] = userMCPTimeJSON(r.Started)
	row["sessionKind"] = e.SessionKind
	row["askPrKey"] = e.AskPRKey
}

func userMCPSessionStateJSON(row map[string]any, t history.Summary) {
	row["phase"] = t.Phase
	row["resolution"] = t.Resolution
	row["sessionKind"] = t.SessionKind
}

func userMCPSessionListPRs(prs []history.SummaryPR) []map[string]any {
	out := make([]map[string]any, 0, len(prs))
	for _, pr := range prs {
		out = append(out, map[string]any{
			"number": pr.Number, "url": pr.URL, "state": pr.State,
			"owner": pr.Owner, "repo": pr.Repo, "failing": pr.Failing,
		})
	}
	return out
}

func userMCPTimeJSON(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.UTC().Format(time.RFC3339)
}

func (s *Server) userMCPSessionsList(p userMCPPrincipal, args map[string]any) (map[string]any, error) {
	project := strings.TrimSpace(argString(args, "project"))
	if project != "" && !s.cfg.CanAccessProject(project, p.ActorID, p.Role) {
		return nil, errUserMCPNotFound
	}
	f, limit, err := userMCPSessionFilters(p, args)
	if err != nil {
		return nil, err
	}
	f.Project = project
	var threads []history.Summary
	if s.history != nil {
		var err error
		threads, err = s.history.List()
		if err != nil {
			return nil, err
		}
	}
	if s.sessions != nil {
		threads = mergeSessionRows(threads, s.sessions.List())
	}
	threads = s.filterThreadsVisibleFor(p.ActorID, p.Role, threads)
	threads = dropOwnerOnlyRows(threads)
	if project != "" {
		threads = filterThreadsProject(threads, project)
	}
	// unfilteredTotal is the visible count before state, owner, and query,
	// matching the web "shown of Total" line. total stays the match count
	// before limit.
	unfilteredTotal := len(threads)
	annotateSessionRunning(threads, s.bot)
	threads = filterSessionRows(threads, f, time.Now())
	total := len(threads)
	if limit > 0 {
		sortThreadsByUpdated(threads)
		threads = threads[:min(limit, total)]
	}
	rows := make([]map[string]any, 0, len(threads))
	for _, t := range threads {
		watchers := []string{}
		watching := false
		if s.sessions != nil {
			if ent, ok := s.sessions.Get(t.ThreadID); ok {
				watchers = slices.Clone(ent.WatcherIDs)
				if watchers == nil {
					watchers = []string{}
				}
				watching = ent.IsWatcher(p.ActorID)
			}
		}
		row := map[string]any{
			"sessionId":  t.ThreadID,
			"project":    t.Project,
			"goal":       t.Goal,
			"label":      t.Label,
			"mode":       t.Mode,
			"ownerId":    t.OwnerID,
			"running":    t.Running,
			"updatedAt":  t.UpdatedAt,
			"url":        s.sessionPublicURL(t.ThreadID),
			"watcherIds": watchers,
			"watching":   watching,
			"turnCount":  t.TurnCount,
			"lastUser":   t.LastUser,
			"lastPrompt": t.LastPrompt,
			"prs":        userMCPSessionListPRs(t.PRs),
		}
		userMCPSessionStateJSON(row, t)
		rows = append(rows, row)
	}
	// total is the match count before limit, so a cut list does not read as all
	// of them. unfilteredTotal is the count before that filter.
	return map[string]any{"sessions": rows, "total": total, "unfilteredTotal": unfilteredTotal}, nil
}

// userMCPSessionFilters reads the optional sessions_list narrowing. No arguments
// means every visible session. An unknown state is an error rather than an empty
// or unfiltered list, because the caller is usually a model that would report
// either one as the answer.
func userMCPSessionFilters(p userMCPPrincipal, args map[string]any) (f sessionFilters, limit int, err error) {
	f = sessionFilters{State: "all", ViewerID: p.ActorID, Query: strings.TrimSpace(argString(args, "q"))}
	if mine, _ := opsArgBool(args, "mine"); mine {
		f.Owner = sessionOwnerMine
	} else if strings.EqualFold(strings.TrimSpace(argString(args, "owner")), "mine") {
		f.Owner = sessionOwnerMine
	}
	switch state := strings.ToLower(strings.TrimSpace(argString(args, "state"))); state {
	case "":
	case "all", "active", "closed", "running":
		f.State = state
	default:
		label, ok := sessionstore.ParseLabel(state)
		if !ok {
			return f, 0, fmt.Errorf("unknown state %q: use all, active, running, closed, or a board label", state)
		}
		f.State = label
	}
	return f, max(userMCPPRInt(args, "limit"), 0), nil
}

func (s *Server) filterThreadsVisibleFor(userID string, role config.WebRole, threads []history.Summary) []history.Summary {
	if config.RoleAtLeast(role, config.WebRoleAdmin) {
		return threads
	}
	allowed := make(map[string]struct{})
	for _, n := range s.cfg.ProjectsVisibleTo(userID, role) {
		allowed[n] = struct{}{}
	}
	out := make([]history.Summary, 0, len(threads))
	for _, t := range threads {
		if t.Project == "" {
			continue
		}
		if _, ok := allowed[t.Project]; ok {
			out = append(out, t)
		}
	}
	return out
}

func (s *Server) userMCPLoadVisibleSession(p userMCPPrincipal, sessionID string) (sessionstore.Entry, string, error) {
	sessionID = strings.TrimSpace(sessionID)
	if sessionID == "" {
		return sessionstore.Entry{}, "", errUserMCPNotFound
	}
	var ent sessionstore.Entry
	hasSession := false
	if s.sessions != nil {
		if e, ok := s.sessions.Get(sessionID); ok {
			e.NormalizePRs()
			ent = e
			hasSession = true
		}
	}
	hasHistory := false
	if s.history != nil {
		if th, err := s.history.Get(sessionID); err == nil && (len(th.Turns) > 0 || strings.TrimSpace(th.Project) != "") {
			hasHistory = true
		}
	}
	if !hasSession && !hasHistory {
		return sessionstore.Entry{}, "", errUserMCPNotFound
	}
	if !ent.ReadableBy(p.ActorID) {
		return sessionstore.Entry{}, "", errUserMCPNotFound
	}
	project := s.threadProject(sessionID)
	if project == "" {
		if !config.RoleAtLeast(p.Role, config.WebRoleAdmin) {
			return sessionstore.Entry{}, "", errUserMCPNotFound
		}
		return ent, project, nil
	}
	if !s.cfg.CanAccessProject(project, p.ActorID, p.Role) {
		return sessionstore.Entry{}, "", errUserMCPNotFound
	}
	return ent, project, nil
}

func (s *Server) userMCPSessionGet(p userMCPPrincipal, sessionID string) (map[string]any, error) {
	ent, project, err := s.userMCPLoadVisibleSession(p, sessionID)
	if err != nil {
		return nil, err
	}
	out := s.userMCPSessionJSON(sessionID, project, ent)
	turns := s.userMCPRecentTurns(sessionID)
	out["turns"] = turns
	// The newest turn's number counts the older ones that turns leaves out.
	out["turnCount"] = 0
	if n := len(turns); n > 0 {
		out["turnCount"] = turns[n-1]["n"]
		if turns[n-1]["response"] == "" {
			out["transcript"] = s.lastRunTranscript(sessionID)
		}
	}
	// Without a stored session only the history is left, and nothing can be sent.
	if s.sessions != nil {
		_, out["stored"] = s.sessions.Get(sessionID)
	}
	out["notice"] = s.sessionErrorNotice(ent, sessionID, p.ActorID)
	out["watching"] = ent.IsWatcher(p.ActorID)
	if spendJSON := s.userMCPSessionSpendJSON(sessionID); spendJSON != nil {
		out["spend"] = spendJSON
	}
	return out, nil
}

func (s *Server) userMCPSessionSpendJSON(sessionID string) map[string]any {
	if s.history == nil {
		return nil
	}
	th, err := s.history.Get(sessionID)
	if err != nil {
		return nil
	}
	row := spend.ForThread(th, s.cfg)
	if row.Turns == 0 {
		return nil
	}
	return map[string]any{
		"turns":    row.Turns,
		"tokens":   row.TotalTokens(),
		"dollars":  row.Dollars,
		"hasCost":  row.HasCost(),
		"partial":  row.Partial(),
		"unpriced": row.Unpriced,
		"priced":   row.Priced,
		"models":   row.Models,
	}
}

func (s *Server) userMCPSessionStatus(p userMCPPrincipal, sessionID string) (map[string]any, error) {
	ent, _, err := s.userMCPLoadVisibleSession(p, sessionID)
	if err != nil {
		return nil, err
	}
	rt := bot.SessionRuntimeInfo{}
	if s.bot != nil {
		rt = s.bot.SessionRuntime(sessionID)
	}
	return s.userMCPLiveStatusJSON(sessionID, ent, rt), nil
}

func (s *Server) userMCPLiveStatusJSON(sessionID string, ent sessionstore.Entry, rt bot.SessionRuntimeInfo) map[string]any {
	openQ := 0
	for _, q := range ent.OpenQuestions {
		if strings.TrimSpace(q.Status) == "" || q.Status == "open" {
			openQ++
		}
	}
	out := map[string]any{
		"sessionId":         sessionID,
		"running":           rt.Running,
		"queueLen":          rt.QueueLen,
		"activity":          rt.Activity,
		"idle":              !rt.Running && rt.QueueLen == 0,
		"phases":            rt.Phases,
		"elapsed":           rt.Elapsed,
		"label":             ent.EffectiveLabel(),
		"goal":              strings.TrimSpace(ent.Goal),
		"caseKey":           ent.CaseKey,
		"casePhase":         ent.CasePhase(),
		"openQuestionCount": openQ,
		"project":           ent.Project,
	}
	if !rt.StartedAt.IsZero() {
		out["startedAt"] = rt.StartedAt.UTC().Format(time.RFC3339)
	}
	return out
}

func (s *Server) userMCPSessionJSON(id, project string, ent sessionstore.Entry) map[string]any {
	rt := bot.SessionRuntimeInfo{}
	if s.bot != nil {
		rt = s.bot.SessionRuntime(id)
	}
	var prs []map[string]any
	for _, pr := range ent.PRs {
		prs = append(prs, map[string]any{
			"number":  pr.Number,
			"url":     pr.URL,
			"state":   pr.State,
			"isDraft": pr.IsDraft,
			"title":   pr.Title,
			"owner":   pr.Owner,
			"repo":    pr.Repo,
			"failing": ghpr.ChecksFailing(pr.Checks) && !ghpr.IsTerminal(pr.State),
		})
	}
	if prs == nil {
		prs = []map[string]any{}
	}
	discordURL := strings.TrimSpace(ent.DiscordURL)
	if discordURL == "" && project != "" && !strings.HasPrefix(id, "w_") {
		discordURL = bot.DiscordThreadURL(s.cfg.ProjectDiscordGuildID(project), id)
	}
	goal := strings.TrimSpace(ent.Goal)
	live := s.userMCPLiveStatusJSON(id, ent, rt)
	live["sessionId"] = id
	live["project"] = project
	live["goal"] = goal
	live["mode"] = ent.Mode
	live["label"] = ent.EffectiveLabel()
	live["ownerId"] = ent.OwnerID
	live["ownerName"] = ent.OwnerName
	coOwners := slices.Clone(ent.CoOwnerIDs)
	if coOwners == nil {
		coOwners = []string{}
	}
	live["coOwnerIds"] = coOwners
	watchers := slices.Clone(ent.WatcherIDs)
	if watchers == nil {
		watchers = []string{}
	}
	live["watcherIds"] = watchers
	live["prs"] = prs
	live["runFiles"] = s.userMCPRunFiles(id)
	live["artifacts"] = s.userMCPSessionArtifacts(id)
	live["url"] = s.sessionPublicURL(id)
	live["discordUrl"] = discordURL
	qs := make([]map[string]any, 0, len(ent.OpenQuestions))
	for _, q := range ent.OpenQuestions {
		row := map[string]any{
			"id":     q.ID,
			"text":   q.Text,
			"status": q.Status,
			"answer": q.Answer,
		}
		if len(q.Options) > 0 {
			row["options"] = q.Options
		}
		qs = append(qs, row)
	}
	live["openQuestions"] = qs
	queue := []map[string]any{}
	if s.bot != nil {
		queue = userMCPQueueJSON(s.bot.QueueItems(id))
	}
	live["queue"] = queue
	live["phase"] = ent.CasePhase()
	live["closed"] = ent.IsCaseClosed()
	live["agent"] = ent.Agent
	live["model"] = ent.Model
	if ent.LastVerify != nil {
		live["lastVerify"] = map[string]any{
			"name":     ent.LastVerify.Name,
			"ok":       ent.LastVerify.OK,
			"exitCode": ent.LastVerify.ExitCode,
			"at":       ent.LastVerify.At,
			"summary":  ent.LastVerify.Summary,
			"logTail":  ent.LastVerify.LogTail,
		}
	}
	if completion := s.userMCPCompletionJSON(id); completion != nil {
		live["completion"] = completion
	}
	live["origin"] = ent.Origin
	live["labelManual"] = ent.LabelManual
	hasWorktree := s.userMCPSessionHasWorktree(ent, id)
	live["hasWorktree"] = hasWorktree
	lab := ent.EffectiveLabel()
	live["worktreeCleaned"] = !hasWorktree && (ent.IsCaseClosed() || lab == sessionstore.LabelDone || lab == sessionstore.LabelAbandoned || ent.AllPRsTerminal())
	issues := make([]map[string]any, 0, len(ent.Issues))
	for _, iss := range ent.Issues {
		issues = append(issues, map[string]any{
			"displayRef": iss.DisplayRef(),
			"keyword":    iss.EffectiveKeyword(),
			"url":        iss.URL,
			"owner":      iss.Owner,
			"repo":       iss.Repo,
			"number":     iss.Number,
			"provider":   iss.Provider,
			"title":      iss.Title,
			"identifier": iss.Identifier,
			"customId":   iss.CustomID,
			"clickUpId":  iss.ClickUpID,
		})
	}
	live["issues"] = issues
	return live
}

// userMCPSessionHasWorktree reports whether the session worktree is still on
// disk. The path stays on the server; the phone only gets the boolean.
func (s *Server) userMCPSessionHasWorktree(ent sessionstore.Entry, sessionID string) bool {
	cwd, _ := s.resolveSessionDiffCwd(context.Background(), ent, sessionID)
	return cwd != ""
}

// userMCPCompletionJSON is the session-page Last completion card without cwd,
// branch, or live text. Status, file counts, uncommitted, and risky paths only.
func (s *Server) userMCPCompletionJSON(sessionID string) map[string]any {
	if s.bot == nil {
		return nil
	}
	events := s.bot.Events()
	if events == nil {
		return nil
	}
	evs, err := events.Read(sessionID)
	if err != nil {
		return nil
	}
	for i := len(evs) - 1; i >= 0; i-- {
		if evs[i].Kind != timeline.KindCompletion {
			continue
		}
		var c bot.CompletionCardInput
		if err := evs[i].DecodeData(&c); err != nil {
			return nil
		}
		risky := slices.Clone(c.Diff.Risky)
		if risky == nil {
			risky = []string{}
		}
		return map[string]any{
			"status":      c.Status,
			"fileCount":   c.Diff.FileCount,
			"insertions":  c.Diff.Insertions,
			"deletions":   c.Diff.Deletions,
			"uncommitted": c.ShowUncommitted(),
			"risky":       risky,
		}
	}
	return nil
}

func (s *Server) userMCPRecentTurns(sessionID string) []map[string]any {
	out := []map[string]any{}
	if s.history == nil {
		return out
	}
	th, err := s.history.Get(sessionID)
	if err != nil {
		return out
	}
	turns := th.Turns
	start := 0
	if len(turns) > userMCPTurnCap {
		start = len(turns) - userMCPTurnCap
		turns = turns[start:]
	}
	for i, t := range turns {
		out = append(out, map[string]any{
			"n":         start + i + 1,
			"kind":      t.RunKind,
			"at":        t.At,
			"user":      t.User,
			"prompt":    t.Prompt,
			"response":  t.Response,
			"status":    t.Status,
			"error":     t.Error,
			"elapsed":   t.Elapsed,
			"exitCode":  t.ExitCode,
			"sessionId": t.SessionID,
			"files":     userMCPAttachmentJSON(t.Attachments),
			"artifacts": userMCPAttachmentJSON(t.Artifacts),
		})
	}
	return out
}

func userMCPAttachmentJSON(files []history.Attachment) []map[string]any {
	out := make([]map[string]any, 0, len(files))
	for _, f := range files {
		out = append(out, map[string]any{
			"name":        f.Name,
			"contentType": f.ContentType,
			"size":        f.Size,
		})
	}
	return out
}

func (s *Server) userMCPRunFiles(sessionID string) []map[string]any {
	if s.bot == nil {
		return []map[string]any{}
	}
	return userMCPAttachmentJSON(s.bot.RunAttachmentMeta(sessionID))
}

func (s *Server) userMCPSessionArtifacts(sessionID string) []map[string]any {
	if s.history == nil {
		return []map[string]any{}
	}
	th, err := s.history.Get(sessionID)
	if err != nil {
		return []map[string]any{}
	}
	return userMCPAttachmentJSON(th.Artifacts)
}

func (s *Server) userMCPSessionStart(p userMCPPrincipal, args map[string]any) (map[string]any, error) {
	project := strings.TrimSpace(argString(args, "project"))
	prompt := strings.TrimSpace(argString(args, "prompt"))
	title := strings.TrimSpace(argString(args, "title"))
	mode := strings.TrimSpace(argString(args, "mode"))
	model := strings.TrimSpace(argString(args, "model"))
	if project == "" || !s.cfg.CanAccessProject(project, p.ActorID, p.Role) {
		s.auditUserP(p, audit.ActionSessionStart, errUserMCPNotFound, map[string]any{
			"project": project, "origin": "user-mcp",
		})
		return nil, errUserMCPNotFound
	}
	if prompt == "" {
		return nil, errors.New("prompt is required")
	}
	caps := s.cfg.ResolveCapabilities(project, p.ActorID)
	if model != "" && !caps.CanShip() {
		err := errors.New("model selection requires ship-class caps")
		s.auditUserP(p, audit.ActionSessionStart, err, map[string]any{
			"project": project, "origin": "user-mcp",
		})
		return nil, err
	}
	if err := s.checkStartRateActor(p.ActorID); err != nil {
		s.auditUserP(p, audit.ActionSessionStart, err, map[string]any{
			"project": project, "origin": "user-mcp",
		})
		return nil, err
	}
	files, err := s.claimUserMCPUploads(p, args)
	if err != nil {
		return nil, err
	}
	paths, cleanup, stageErr := s.userMCPStageAttachments(args)
	if stageErr != nil {
		files.finish(stageErr)
		s.auditUserP(p, audit.ActionSessionStart, stageErr, map[string]any{
			"project": project, "origin": "user-mcp",
		})
		return nil, stageErr
	}
	attach := append(append([]string{}, files.paths...), paths...)
	res, startErr := s.bot.StartWebTask(bot.StartWebTaskOpts{
		Project:         project,
		Prompt:          prompt,
		Title:           title,
		Mode:            mode,
		Model:           model,
		Actor:           bot.Actor{ID: p.ActorID, DisplayName: p.DisplayName},
		AttachmentPaths: attach,
		// Discord-prefer: do not set WebNative.
	})
	files.finish(startErr)
	detail := map[string]any{"project": project, "mode": mode, "origin": "user-mcp", "attachments": len(attach)}
	if startErr == nil {
		detail["threadId"] = res.ThreadID
		detail["status"] = string(res.Status)
		detail["created"] = res.Created
	}
	s.auditUserP(p, audit.ActionSessionStart, startErr, detail)
	if startErr != nil {
		cleanup()
		return nil, startErr
	}
	return map[string]any{
		"sessionId":  res.ThreadID,
		"status":     string(res.Status),
		"queuePos":   res.QueuePos,
		"created":    res.Created,
		"url":        s.sessionPublicURL(res.ThreadID),
		"discordUrl": res.DiscordURL,
	}, nil
}

func (s *Server) userMCPSessionContinue(p userMCPPrincipal, args map[string]any) (map[string]any, error) {
	sessionID := strings.TrimSpace(argString(args, "sessionId"))
	prompt := strings.TrimSpace(argString(args, "prompt"))
	ent, project, err := s.userMCPLoadVisibleSession(p, sessionID)
	if err != nil {
		return nil, err
	}
	if prompt == "" {
		return nil, errors.New("prompt is required")
	}
	if ent.IsCaseClosed() {
		return nil, errors.New("case is closed — reopen first")
	}
	kind := userMCPContinueKind(args)
	auditKind := "continue"
	if kind == bot.KindStartFix {
		auditKind = "start_fix"
	}
	if err := s.checkStartRateActor(p.ActorID); err != nil {
		s.auditUserP(p, audit.ActionSessionStart, err, map[string]any{
			"kind": auditKind, "threadId": sessionID, "project": project, "origin": "user-mcp",
		})
		return nil, err
	}
	files, err := s.claimUserMCPUploads(p, args)
	if err != nil {
		return nil, err
	}
	paths, cleanup, stageErr := s.userMCPStageAttachments(args)
	if stageErr != nil {
		files.finish(stageErr)
		return nil, stageErr
	}
	attach := append(append([]string{}, files.paths...), paths...)
	res, startErr := s.bot.StartContinue(bot.ContinueOpts{
		ThreadID: sessionID, Project: project, Prompt: prompt,
		Actor: bot.Actor{ID: p.ActorID, DisplayName: p.DisplayName},
		Kind:  kind, AttachmentPaths: attach,
	})
	files.finish(startErr)
	s.auditUserP(p, audit.ActionSessionStart, startErr, map[string]any{
		"kind": auditKind, "attachments": len(attach), "threadId": sessionID, "project": project, "origin": "user-mcp",
	})
	if startErr != nil {
		cleanup()
		return nil, startErr
	}
	return map[string]any{
		"sessionId": sessionID,
		"status":    string(res.Status),
		"queuePos":  res.QueuePos,
		"url":       s.sessionPublicURL(sessionID),
	}, nil
}

// errProjectAgentBusyOnGrok stops the agent from messaging itself. On grok a chat
// also reaches the MCP servers in the host's grok login, and this one is often
// among them. Its own call always arrives while its turn runs.
var errProjectAgentBusyOnGrok = errors.New("the agent is still working, and while it runs on Grok it takes no messages over MCP: send this again when session_status shows idle")

// userMCPProjectAgentSend is postProjectAgent for an external agent.
func (s *Server) userMCPProjectAgentSend(p userMCPPrincipal, args map[string]any) (map[string]any, error) {
	project := strings.TrimSpace(argString(args, "project"))
	message := strings.TrimSpace(argString(args, "message"))
	res, err := func() (res bot.FixStartResult, err error) {
		if project == "" || !s.cfg.CanAccessProject(project, p.ActorID, p.Role) {
			return res, errUserMCPNotFound
		}
		if message == "" {
			return res, errors.New("message is required")
		}
		if chatID := s.bot.FindProjectAgent(project, p.ActorID); chatID != "" && s.bot.SessionRuntime(chatID).Running {
			if e, _ := s.sessions.Get(chatID); e.Agent == grokrun.AgentGrok.String() {
				return res, errProjectAgentBusyOnGrok
			}
		}
		if err := s.checkStartRateActor(p.ActorID); err != nil {
			return res, err
		}
		return s.bot.StartProjectAgent(bot.ProjectAgentOpts{
			Project: project, Prompt: message,
			Actor: bot.Actor{ID: p.ActorID, DisplayName: p.DisplayName},
		})
	}()
	s.auditUserP(p, audit.ActionProjectAgentMessage, err, map[string]any{
		"project": project, "threadId": res.ThreadID, "status": string(res.Status), "queuePos": res.QueuePos,
	})
	if err != nil {
		return nil, err
	}
	return map[string]any{
		"sessionId": res.ThreadID,
		"status":    string(res.Status),
		"queuePos":  res.QueuePos,
		"url":       s.sessionPublicURL(res.ThreadID),
	}, nil
}

func (s *Server) userMCPSessionCancel(p userMCPPrincipal, sessionID string) (map[string]any, error) {
	ent, _, err := s.userMCPLoadVisibleSession(p, sessionID)
	if err != nil {
		return nil, err
	}
	if !canControlSessionActor(p.ActorID, p.Role, ent) {
		s.auditUserP(p, audit.ActionSessionCancel, errControlForbidden, map[string]any{
			"threadId": sessionID, "origin": "user-mcp",
		})
		return nil, errControlForbidden
	}
	msg, ok := s.bot.CancelRun(sessionID, p.DisplayName)
	if !ok {
		s.auditUserP(p, audit.ActionSessionCancel, errors.New(msg), map[string]any{
			"threadId": sessionID, "origin": "user-mcp",
		})
		return nil, errors.New(msg)
	}
	s.auditUserP(p, audit.ActionSessionCancel, nil, map[string]any{
		"threadId": sessionID, "origin": "user-mcp",
	})
	return map[string]any{"ok": true, "message": msg}, nil
}

func argString(args map[string]any, key string) string {
	if args == nil {
		return ""
	}
	v, ok := args[key]
	if !ok || v == nil {
		return ""
	}
	switch t := v.(type) {
	case string:
		return t
	default:
		return fmt.Sprint(t)
	}
}
