package web

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/acoshift/grokwork/internal/audit"
	"github.com/acoshift/grokwork/internal/bot"
	"github.com/acoshift/grokwork/internal/clickup"
	"github.com/acoshift/grokwork/internal/config"
	"github.com/acoshift/grokwork/internal/errsrc"
	"github.com/acoshift/grokwork/internal/errsrc/deploys"
	sentrycli "github.com/acoshift/grokwork/internal/errsrc/sentry"
	"github.com/acoshift/grokwork/internal/ghpr"
	"github.com/acoshift/grokwork/internal/linear"
	"github.com/acoshift/grokwork/internal/sessionstore"
	"github.com/acoshift/grokwork/internal/usermcp"
)

var (
	errUserMCPLinearDisabled  = errors.New("Linear is not enabled for this project")
	errUserMCPClickUpDisabled = errors.New("ClickUp is not enabled for this project")
	errUserMCPErrorsDisabled  = errors.New("Error source not enabled")
)

// callUserMCPCasesIssues handles cases, issues, Linear, ClickUp, and errors.
func (s *Server) callUserMCPCasesIssues(p userMCPPrincipal, name string, args map[string]any) (any, error, bool) {
	switch name {
	case usermcp.ToolCasesList:
		out, err := s.userMCPCasesList(p, args)
		return out, err, true
	case usermcp.ToolCaseGet:
		out, err := s.userMCPCaseGet(p, args)
		return out, err, true
	case usermcp.ToolCaseCreate:
		out, err := s.userMCPCaseCreate(p, args)
		return out, err, true
	case usermcp.ToolCaseEscalate:
		out, err := s.userMCPCaseEscalate(p, args)
		return out, err, true
	case usermcp.ToolCaseAnswer:
		out, err := s.userMCPCaseAnswer(p, args)
		return out, err, true
	case usermcp.ToolCaseClose:
		out, err := s.userMCPCaseClose(p, args)
		return out, err, true
	case usermcp.ToolCaseReopen:
		out, err := s.userMCPCaseReopen(p, args)
		return out, err, true
	case usermcp.ToolCaseCustomerUpdate:
		out, err := s.userMCPCaseCustomerUpdate(p, args)
		return out, err, true
	case usermcp.ToolCaseLink:
		out, err := s.userMCPCaseLink(p, args, false)
		return out, err, true
	case usermcp.ToolCaseUnlink:
		out, err := s.userMCPCaseLink(p, args, true)
		return out, err, true
	case usermcp.ToolIssuesList:
		out, err := s.userMCPIssuesList(p, args)
		return out, err, true
	case usermcp.ToolIssueGet:
		out, err := s.userMCPIssueGet(p, args)
		return out, err, true
	case usermcp.ToolIssueCreate:
		out, err := s.userMCPIssueCreate(p, args)
		return out, err, true
	case usermcp.ToolIssueComment:
		out, err := s.userMCPIssueComment(p, args)
		return out, err, true
	case usermcp.ToolIssueClose:
		out, err := s.userMCPIssueClose(p, args)
		return out, err, true
	case usermcp.ToolIssueFix:
		out, err := s.userMCPIssueStart(p, args, false)
		return out, err, true
	case usermcp.ToolIssueImplement:
		out, err := s.userMCPIssueStart(p, args, true)
		return out, err, true
	case usermcp.ToolIssuePlan:
		out, err := s.userMCPIssuePlan(p, args)
		return out, err, true
	case usermcp.ToolIssueItemStart:
		out, err := s.userMCPIssueItemStart(p, args)
		return out, err, true
	case usermcp.ToolLinearList:
		out, err := s.userMCPLinearList(p, args)
		return out, err, true
	case usermcp.ToolLinearGet:
		out, err := s.userMCPLinearGet(p, args)
		return out, err, true
	case usermcp.ToolLinearFix:
		out, err := s.userMCPLinearFix(p, args)
		return out, err, true
	case usermcp.ToolClickUpList:
		out, err := s.userMCPClickUpList(p, args)
		return out, err, true
	case usermcp.ToolClickUpGet:
		out, err := s.userMCPClickUpGet(p, args)
		return out, err, true
	case usermcp.ToolClickUpFix:
		out, err := s.userMCPClickUpFix(p, args)
		return out, err, true
	case usermcp.ToolErrorsList:
		out, err := s.userMCPErrorsList(p, args)
		return out, err, true
	case usermcp.ToolErrorGet:
		out, err := s.userMCPErrorGet(p, args)
		return out, err, true
	case usermcp.ToolErrorInvestigate:
		out, err := s.userMCPErrorStart(p, args, bot.ErrorIntentInvestigate)
		return out, err, true
	case usermcp.ToolErrorFix:
		out, err := s.userMCPErrorStart(p, args, bot.ErrorIntentFix)
		return out, err, true
	case usermcp.ToolErrorResolve:
		out, err := s.userMCPErrorResolve(p, args)
		return out, err, true
	default:
		return nil, nil, false
	}
}

func (s *Server) userMCPCasesActor(p userMCPPrincipal) bot.Actor {
	name := strings.TrimSpace(p.DisplayName)
	if name == "" {
		name = p.ActorID
	}
	return bot.Actor{ID: p.ActorID, DisplayName: name, Via: p.actorVia()}
}

func (s *Server) userMCPCasesEnsureProject(p userMCPPrincipal, project string) error {
	project = strings.TrimSpace(project)
	if project == "" {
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

func (s *Server) userMCPCasesAttributeComment(p userMCPPrincipal, body string) string {
	login := ""
	if s.identity != nil {
		login, _, _ = s.identity.GitHubFor(p.ActorID)
	}
	return bot.OnBehalfOfCommentBody(p.DisplayName, login, body)
}

func (s *Server) userMCPCasesList(p userMCPPrincipal, args map[string]any) (map[string]any, error) {
	project := strings.TrimSpace(argString(args, "project"))
	if project != "" {
		if err := s.userMCPCasesEnsureProject(p, project); err != nil {
			return nil, err
		}
	}
	q := bot.CaseBoardQuery{
		Project:  project,
		Phase:    argString(args, "phase"),
		Severity: argString(args, "severity"),
		Scope:    argString(args, "scope"),
		Owner:    argString(args, "owner"),
		SLA:      argString(args, "sla"),
		ViewerID: p.ActorID,
	}
	if !config.RoleAtLeast(p.Role, config.WebRoleAdmin) {
		q.Among = s.cfg.ProjectsVisibleTo(p.ActorID, p.Role)
	}
	board := bot.CaseBoard{}
	if s.bot != nil {
		board = s.bot.ListCaseBoardQuery(q)
	}
	rows := []map[string]any{}
	for _, g := range board.Groups {
		for _, r := range g.Rows {
			rows = append(rows, userMCPCaseRowJSON(r, s.sessionPublicURL(r.ThreadID)))
		}
	}
	return map[string]any{
		"cases":       rows,
		"shown":       board.Shown,
		"openTotal":   board.OpenTotal,
		"total":       board.Total,
		"intake":      board.Intake,
		"investigate": board.Investigate,
		"answered":    board.Answered,
		"fixing":      board.Fixing,
		"shipping":    board.Shipping,
		"closed":      board.Closed,
		"mine":        board.Mine,
		"unassigned":  board.Unassigned,
		"breached":    board.Breached,
	}, nil
}

func userMCPCaseRowJSON(r bot.CaseRow, url string) map[string]any {
	return map[string]any{
		"sessionId":       r.ThreadID,
		"project":         r.Project,
		"caseKey":         r.CaseKey,
		"phase":           r.Phase,
		"severity":        r.Severity,
		"title":           r.Title,
		"customerRef":     r.CustomerRef,
		"ownerId":         r.OwnerID,
		"ownerName":       r.OwnerName,
		"engineerName":    r.EngineerName,
		"needsEngineer":   r.NeedsEngineer,
		"reporterName":    r.ReporterName,
		"origin":          r.Origin,
		"discordUrl":      r.DiscordURL,
		"running":         r.Running,
		"queue":           r.Queue,
		"customerUpdate":  r.CustomerUpdate,
		"dossierSummary":  r.DossierSummary,
		"resolution":      r.Resolution,
		"updatedAt":       r.UpdatedAt,
		"slaBreached":     r.SLABreached,
		"slaHeld":         r.SLAHeld,
		"slaBadge":        r.SLABadge,
		"slaDetail":       r.SLADetail,
		"prNumber":        r.PRNumber,
		"prState":         r.PRState,
		"prChecksFailing": r.PRChecksFailing,
		"url":             url,
	}
}

func (s *Server) userMCPCaseGet(p userMCPPrincipal, args map[string]any) (map[string]any, error) {
	key := sessionstore.NormalizeCaseKey(argString(args, "key"))
	sessionID := strings.TrimSpace(argString(args, "sessionId"))
	var threadID string
	var ent sessionstore.Entry
	if key != "" {
		if s.bot == nil {
			return nil, errUserMCPNotFound
		}
		id, e, ok := s.bot.FindCaseByKey(key)
		if !ok {
			return nil, errUserMCPNotFound
		}
		if e.Project != "" && !s.cfg.CanAccessProject(e.Project, p.ActorID, p.Role) {
			return nil, errUserMCPNotFound
		}
		threadID, ent = id, e
	} else {
		e, _, err := s.userMCPLoadVisibleSession(p, sessionID)
		if err != nil {
			return nil, err
		}
		if !e.IsCase() {
			return nil, errUserMCPNotFound
		}
		threadID, ent = sessionID, e
	}
	return s.userMCPCaseJSON(threadID, ent), nil
}

func (s *Server) userMCPCaseJSON(threadID string, ent sessionstore.Entry) map[string]any {
	out := s.userMCPSessionJSON(threadID, ent.Project, ent)
	out["caseKey"] = ent.CaseKey
	out["phase"] = ent.CasePhase()
	out["severity"] = ent.Severity
	out["customerTitle"] = ent.CustomerTitle
	out["customerRef"] = ent.CustomerRef
	out["customerUpdate"] = ent.CustomerUpdate
	out["resolution"] = ent.Resolution
	out["resolutionNote"] = ent.ResolutionNote
	out["reporterId"] = ent.ReporterID
	out["reporterName"] = ent.ReporterName
	out["engineerId"] = ent.EngineerID
	out["engineerName"] = ent.EngineerName
	out["closed"] = ent.IsCaseClosed()
	out["intakeSource"] = ent.IntakeSource
	if ent.Dossier != nil {
		out["dossier"] = map[string]any{
			"summary":      ent.Dossier.Summary,
			"reproSteps":   ent.Dossier.ReproSteps,
			"environment":  ent.Dossier.Environment,
			"evidence":     ent.Dossier.Evidence,
			"hypotheses":   ent.Dossier.Hypotheses,
			"knownBugHits": ent.Dossier.KnownBugHits,
			"nextActions":  ent.Dossier.NextActions,
			"updatedAt":    ent.Dossier.UpdatedAt,
		}
	}
	if s.bot != nil {
		sla := s.bot.CaseSLAFor(ent)
		out["sla"] = map[string]any{
			"active":   sla.Active,
			"breached": sla.Breached,
			"held":     sla.Held,
			"badge":    sla.Badge,
			"detail":   sla.Detail,
		}
		links := []map[string]any{}
		for _, l := range s.bot.RelatedCaseLinks(threadID) {
			links = append(links, map[string]any{
				"caseKey":   l.CaseKey,
				"sessionId": l.ThreadID,
				"project":   l.Project,
				"title":     l.Title,
				"phase":     l.Phase,
				"inbound":   l.Inbound,
			})
		}
		out["related"] = links
	}
	return out
}

func (s *Server) userMCPLoadCase(p userMCPPrincipal, sessionID string) (sessionstore.Entry, error) {
	ent, _, err := s.userMCPLoadVisibleSession(p, sessionID)
	if err != nil {
		return sessionstore.Entry{}, err
	}
	if !ent.IsCase() {
		return sessionstore.Entry{}, errors.New("this session is not a case")
	}
	return ent, nil
}

func (s *Server) userMCPCaseOpenCaps(p userMCPPrincipal, project string) (canOpen, canEscalate, canDraft bool) {
	caps := s.cfg.ResolveCapabilities(project, p.ActorID)
	return caps.Investigate || caps.FileEscalation || caps.StartSessions,
		bot.CanEscalateCaseCaps(caps),
		bot.CanDraftCaseCaps(caps)
}

func (s *Server) userMCPCaseCreate(p userMCPPrincipal, args map[string]any) (map[string]any, error) {
	project := strings.TrimSpace(argString(args, "project"))
	title := strings.TrimSpace(argString(args, "title"))
	severity := strings.TrimSpace(argString(args, "severity"))
	ref := strings.TrimSpace(cmp.Or(argString(args, "customerRef"), argString(args, "ref")))
	notes := strings.TrimSpace(argString(args, "notes"))
	if err := s.userMCPCasesEnsureProject(p, project); err != nil {
		s.auditUserP(p, audit.ActionSessionStart, err, map[string]any{
			"project": project, "origin": "user-mcp",
		})
		return nil, err
	}
	caps := s.cfg.ResolveCapabilities(project, p.ActorID)
	if !caps.Investigate && !caps.FileEscalation && !caps.StartSessions {
		err := errUserMCPForbidden
		s.auditUserP(p, audit.ActionSessionStart, err, map[string]any{
			"project": project, "origin": "user-mcp",
		})
		return nil, err
	}
	if title == "" {
		return nil, errors.New("customer-facing title is required")
	}
	if err := s.checkStartRateActor(p.ActorID); err != nil {
		s.auditUserP(p, audit.ActionSessionStart, err, map[string]any{
			"project": project, "origin": "user-mcp", "severity": severity,
		})
		return nil, err
	}
	if s.bot == nil {
		return nil, errors.New("bot unavailable")
	}
	files, err := s.claimUserMCPUploads(p, args)
	if err != nil {
		return nil, err
	}
	paths, cleanup, stageErr := s.userMCPStageAttachments(args)
	if stageErr != nil {
		files.finish(stageErr)
		s.auditUserP(p, audit.ActionSessionStart, stageErr, map[string]any{
			"project": project, "origin": "user-mcp", "severity": severity,
		})
		return nil, stageErr
	}
	attach := append(append([]string{}, files.paths...), paths...)
	investigate := notes != "" || len(attach) > 0
	res, startErr := s.bot.StartCase(bot.StartCaseOpts{
		Project: project, Title: title, Severity: severity, Ref: ref, Notes: notes,
		Actor: s.userMCPCasesActor(p), AttachmentPaths: attach,
	})
	files.finish(startErr)
	detail := map[string]any{
		"project": project, "origin": "user-mcp", "severity": severity, "ref": ref,
		"investigate": investigate, "attachments": len(attach),
	}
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
	out := map[string]any{
		"sessionId":  res.ThreadID,
		"status":     string(res.Status),
		"queuePos":   res.QueuePos,
		"created":    res.Created,
		"url":        s.sessionPublicURL(res.ThreadID),
		"discordUrl": res.DiscordURL,
	}
	if e, ok := s.sessions.Get(res.ThreadID); ok {
		out["caseKey"] = e.CaseKey
		out["phase"] = e.CasePhase()
	}
	return out, nil
}

func (s *Server) userMCPCaseEscalate(p userMCPPrincipal, args map[string]any) (map[string]any, error) {
	threadID := strings.TrimSpace(argString(args, "sessionId"))
	ent, err := s.userMCPLoadCase(p, threadID)
	if err != nil {
		return nil, err
	}
	if ent.IsCaseClosed() {
		return nil, bot.ErrCaseClosed
	}
	_, canEsc, _ := s.userMCPCaseOpenCaps(p, ent.Project)
	if !canEsc {
		s.auditUserP(p, audit.ActionCaseEscalate, bot.ErrCaseForbidden, map[string]any{
			"threadId": threadID,
		})
		return nil, errUserMCPForbidden
	}
	takes := s.cfg.ResolveCapabilities(ent.Project, p.ActorID).CanShip()
	out, escErr := s.bot.EscalateCase(bot.EscalateCaseOpts{
		ThreadID: threadID, Actor: s.userMCPCasesActor(p), Note: strings.TrimSpace(argString(args, "note")), TakeOwnership: takes,
	})
	s.auditUserP(p, audit.ActionCaseEscalate, escErr, map[string]any{
		"threadId": threadID, "project": ent.Project,
		"assigned": out.Assigned, "released": out.Released,
		"engineerId": out.EngineerID, "previousEngineerId": out.PreviousEngineerID,
	})
	if escErr != nil {
		return nil, escErr
	}
	return map[string]any{
		"ok": true, "sessionId": threadID, "assigned": out.Assigned,
		"engineerId": out.EngineerID, "url": s.sessionPublicURL(threadID),
	}, nil
}

func (s *Server) userMCPCaseAnswer(p userMCPPrincipal, args map[string]any) (map[string]any, error) {
	threadID := strings.TrimSpace(argString(args, "sessionId"))
	ent, err := s.userMCPLoadCase(p, threadID)
	if err != nil {
		return nil, err
	}
	if ent.IsCaseClosed() {
		return nil, bot.ErrCaseClosed
	}
	_, _, canDraft := s.userMCPCaseOpenCaps(p, ent.Project)
	if !canDraft {
		s.auditUserP(p, audit.ActionCaseAnswer, bot.ErrCaseForbidden, map[string]any{
			"threadId": threadID,
		})
		return nil, errUserMCPForbidden
	}
	ansErr := s.bot.AnswerCase(threadID, p.ActorID, strings.TrimSpace(argString(args, "note")))
	s.auditUserP(p, audit.ActionCaseAnswer, ansErr, map[string]any{"threadId": threadID})
	if ansErr != nil {
		return nil, ansErr
	}
	return map[string]any{"ok": true, "sessionId": threadID, "phase": sessionstore.PhaseAnswered}, nil
}

func (s *Server) userMCPCaseClose(p userMCPPrincipal, args map[string]any) (map[string]any, error) {
	threadID := strings.TrimSpace(argString(args, "sessionId"))
	ent, err := s.userMCPLoadCase(p, threadID)
	if err != nil {
		return nil, err
	}
	if ent.IsCaseClosed() {
		return nil, bot.ErrCaseClosed
	}
	if !canControlSessionActor(p.ActorID, p.Role, ent) {
		s.auditUserP(p, audit.ActionCaseClose, errControlForbidden, map[string]any{
			"threadId": threadID,
		})
		return nil, errControlForbidden
	}
	res := strings.TrimSpace(argString(args, "resolution"))
	note := strings.TrimSpace(argString(args, "note"))
	closeErr := s.bot.CloseCase(threadID, p.ActorID, res, note)
	s.auditUserP(p, audit.ActionCaseClose, closeErr, map[string]any{
		"threadId": threadID, "resolution": res,
	})
	if closeErr != nil {
		return nil, closeErr
	}
	return map[string]any{"ok": true, "sessionId": threadID, "phase": sessionstore.PhaseClosed}, nil
}

func (s *Server) userMCPCaseReopen(p userMCPPrincipal, args map[string]any) (map[string]any, error) {
	threadID := strings.TrimSpace(argString(args, "sessionId"))
	ent, err := s.userMCPLoadCase(p, threadID)
	if err != nil {
		return nil, err
	}
	if !ent.IsCaseClosed() {
		return nil, bot.ErrCaseNotClosed
	}
	canOpen, _, _ := s.userMCPCaseOpenCaps(p, ent.Project)
	if !canControlSessionActor(p.ActorID, p.Role, ent) && !canOpen {
		s.auditUserP(p, audit.ActionCaseReopen, bot.ErrCaseForbidden, map[string]any{
			"threadId": threadID,
		})
		return nil, errUserMCPForbidden
	}
	phase := strings.TrimSpace(argString(args, "phase"))
	reopenErr := s.bot.ReopenCase(threadID, p.ActorID, phase)
	s.auditUserP(p, audit.ActionCaseReopen, reopenErr, map[string]any{
		"threadId": threadID, "phase": phase, "project": ent.Project,
	})
	if reopenErr != nil {
		return nil, reopenErr
	}
	if e, ok := s.sessions.Get(threadID); ok && e.Phase != "" {
		phase = e.Phase
	}
	return map[string]any{"ok": true, "sessionId": threadID, "phase": phase}, nil
}

func (s *Server) userMCPCaseCustomerUpdate(p userMCPPrincipal, args map[string]any) (map[string]any, error) {
	threadID := strings.TrimSpace(argString(args, "sessionId"))
	ent, err := s.userMCPLoadCase(p, threadID)
	if err != nil {
		return nil, err
	}
	if ent.IsCaseClosed() {
		return nil, bot.ErrCaseClosed
	}
	_, _, canDraft := s.userMCPCaseOpenCaps(p, ent.Project)
	if !canDraft {
		s.auditUserP(p, audit.ActionCaseCustomerUpdate, bot.ErrCaseForbidden, map[string]any{
			"threadId": threadID,
		})
		return nil, errUserMCPForbidden
	}
	text := strings.TrimSpace(cmp.Or(argString(args, "body"), argString(args, "text")))
	if text == "" {
		return nil, errors.New("customer update text is required")
	}
	clean, hits, setErr := s.bot.SetCaseCustomerUpdate(threadID, text)
	s.auditUserP(p, audit.ActionCaseCustomerUpdate, setErr, map[string]any{
		"threadId": threadID, "redacted": hits, "len": len(clean),
	})
	if setErr != nil {
		return nil, setErr
	}
	return map[string]any{"ok": true, "sessionId": threadID, "redacted": hits}, nil
}

func (s *Server) userMCPCaseLink(p userMCPPrincipal, args map[string]any, unlink bool) (map[string]any, error) {
	threadID := strings.TrimSpace(argString(args, "sessionId"))
	ent, err := s.userMCPLoadCase(p, threadID)
	if err != nil {
		return nil, err
	}
	canOpen, _, _ := s.userMCPCaseOpenCaps(p, ent.Project)
	action := audit.ActionCaseLink
	if unlink {
		action = audit.ActionCaseUnlink
	}
	if !canOpen && !canControlSessionActor(p.ActorID, p.Role, ent) {
		s.auditUserP(p, action, errControlForbidden, map[string]any{"threadId": threadID})
		return nil, errUserMCPForbidden
	}
	key := strings.TrimSpace(argString(args, "key"))
	var linkErr error
	if unlink {
		linkErr = s.bot.UnlinkCase(threadID, key)
	} else {
		linkErr = s.bot.LinkCase(threadID, key)
	}
	s.auditUserP(p, action, linkErr, map[string]any{"threadId": threadID, "caseKey": key})
	if linkErr != nil {
		return nil, linkErr
	}
	return map[string]any{"ok": true, "sessionId": threadID, "caseKey": sessionstore.NormalizeCaseKey(key)}, nil
}

func (s *Server) userMCPResolveIssueRepo(p userMCPPrincipal, project, owner, repo string) (string, config.GitHubRepoRef, string, error) {
	if err := s.userMCPCasesEnsureProject(p, project); err != nil {
		return "", config.GitHubRepoRef{}, "", err
	}
	ctx := context.Background()
	catalog, err := s.cfg.ProjectRepoCatalogWith(ctx, project, nil)
	if err != nil {
		return "", config.GitHubRepoRef{}, "", err
	}
	active, pickErr := config.ResolveRepoPicker(catalog, owner, repo)
	if pickErr != nil {
		return "", config.GitHubRepoRef{}, "", pickErr
	}
	_, ref, cwd, resErr := s.resolveCatalogRepo(ctx, project, active.Owner, active.Repo)
	if resErr != nil {
		return "", config.GitHubRepoRef{}, "", resErr
	}
	return project, ref, cwd, nil
}

func (s *Server) userMCPIssuesList(p userMCPPrincipal, args map[string]any) (map[string]any, error) {
	project := strings.TrimSpace(argString(args, "project"))
	owner := strings.TrimSpace(argString(args, "owner"))
	repo := strings.TrimSpace(argString(args, "repo"))
	state := strings.TrimSpace(argString(args, "state"))
	if state == "" {
		state = defaultIssueListState
	}
	project, ref, path, err := s.userMCPResolveIssueRepo(p, project, owner, repo)
	if err != nil {
		return nil, err
	}
	ghState := state
	if state == "active" || state == "fixing" {
		ghState = "open"
	}
	cacheKey := project + "\x00" + ref.Owner + "\x00" + ref.Repo + "\x00" + ghState
	issues, listErr := s.cachedListIssues(context.Background(), cacheKey, path, ghpr.IssueListOpts{
		Owner: ref.Owner, Repo: ref.Repo, State: ghState, Limit: issueListLimit,
	})
	if listErr != nil {
		return nil, errors.New(userFacingErr(listErr))
	}
	issues = s.annotateGitHubIssueWorkState(project, ref.Owner, ref.Repo, issues)
	switch state {
	case "fixing":
		filtered := issues[:0]
		for _, iss := range issues {
			if iss.WorkState == bot.IssueWorkStateFixing {
				filtered = append(filtered, iss)
			}
		}
		issues = filtered
	case "open":
		filtered := issues[:0]
		for _, iss := range issues {
			if iss.WorkState != bot.IssueWorkStateFixing {
				filtered = append(filtered, iss)
			}
		}
		issues = filtered
	}
	rows := make([]map[string]any, 0, len(issues))
	for _, iss := range issues {
		rows = append(rows, userMCPIssueJSON(iss, false))
	}
	return map[string]any{
		"project": project, "owner": ref.Owner, "repo": ref.Repo, "state": state, "issues": rows,
	}, nil
}

func userMCPIssueJSON(iss ghpr.IssueInfo, detail bool) map[string]any {
	out := map[string]any{
		"number":    iss.Number,
		"url":       iss.URL,
		"title":     iss.Title,
		"state":     iss.State,
		"author":    iss.Author,
		"labels":    iss.Labels,
		"owner":     iss.Owner,
		"repo":      iss.Repo,
		"workState": iss.WorkState,
	}
	if iss.Labels == nil {
		out["labels"] = []string{}
	}
	out["createdAt"] = userMCPTimeJSON(iss.CreatedAt)
	out["updatedAt"] = userMCPTimeJSON(iss.UpdatedAt)
	linked := make([]map[string]any, 0, len(iss.LinkedPRs))
	for _, pr := range iss.LinkedPRs {
		linked = append(linked, map[string]any{
			"number": pr.Number, "url": pr.URL, "title": pr.Title,
			"state": pr.State, "isDraft": pr.IsDraft, "owner": pr.Owner, "repo": pr.Repo,
		})
	}
	out["linkedPRs"] = linked
	if detail {
		out["body"] = iss.Body
		out["truncated"] = iss.Truncated
		comments := make([]map[string]any, 0, len(iss.Comments))
		for _, c := range iss.Comments {
			comments = append(comments, map[string]any{
				"author": c.Author, "body": c.Body, "url": c.URL,
			})
		}
		out["comments"] = comments
	}
	return out
}

func (s *Server) userMCPIssueGet(p userMCPPrincipal, args map[string]any) (map[string]any, error) {
	project := strings.TrimSpace(argString(args, "project"))
	n := userMCPCasesArgInt(args, "number")
	if n <= 0 {
		return nil, errors.New("invalid issue number")
	}
	project, ref, path, err := s.userMCPResolveIssueRepo(p, project, argString(args, "owner"), argString(args, "repo"))
	if err != nil {
		return nil, err
	}
	info, viewErr := ghpr.ViewIssueWith(context.Background(), s.ghRun(), path, n, ref.Owner, ref.Repo)
	if viewErr != nil {
		return nil, errors.New(userFacingErr(viewErr))
	}
	annotated := s.annotateGitHubIssueWorkState(project, ref.Owner, ref.Repo, []ghpr.IssueInfo{info})
	if len(annotated) > 0 {
		info = annotated[0]
	}
	out := userMCPIssueJSON(info, true)
	out["project"] = project
	out["owner"] = ref.Owner
	out["repo"] = ref.Repo
	var history, fixHits []bot.IssueSessionHit
	if s.bot != nil {
		history = s.bot.FindByIssue(project, ref.Owner, ref.Repo, n, true)
		fixHits = s.bot.FindByIssue(project, ref.Owner, ref.Repo, n, false)
	}
	out["sessions"] = s.userMCPBoundSessionsJSON(history)
	out["fixHits"] = s.userMCPBoundSessionsJSON(fixHits)
	items := bot.ParseTasklist(info.Body)
	tasklist := make([]map[string]any, 0, len(items))
	for _, it := range items {
		tasklist = append(tasklist, map[string]any{
			"text": it.Text, "checked": it.Checked, "rawLine": it.RawLine, "sessionUrl": it.SessionURL, "threadId": it.ThreadID,
		})
	}
	out["tasklist"] = tasklist
	done, total := userMCPTasklistCounts(items)
	out["tasklistDone"] = done
	out["tasklistTotal"] = total
	out["plan"] = bot.HasPlanLabel(info.Labels)
	return out, nil
}

func userMCPTasklistCounts(items []bot.TasklistItem) (done, total int) {
	total = len(items)
	for _, it := range items {
		if it.Checked {
			done++
		}
	}
	return done, total
}

func (s *Server) userMCPIssueCreate(p userMCPPrincipal, args map[string]any) (map[string]any, error) {
	project := strings.TrimSpace(argString(args, "project"))
	kind := strings.TrimSpace(argString(args, "kind"))
	if kind != "feature" && kind != "bug" {
		return nil, errors.New("kind must be feature or bug")
	}
	title := strings.TrimSpace(argString(args, "title"))
	if title == "" {
		return nil, errors.New("title is required")
	}
	if err := s.userMCPCasesEnsureProject(p, project); err != nil {
		s.auditUserP(p, audit.ActionIssueCreate, err, map[string]any{
			"project": project, "kind": kind,
		})
		return nil, err
	}
	project, ref, cwd, err := s.userMCPResolveIssueRepo(p, project, argString(args, "owner"), argString(args, "repo"))
	if err != nil {
		return nil, err
	}
	detail := map[string]any{"project": project, "owner": ref.Owner, "repo": ref.Repo, "kind": kind}
	if !s.cfg.ResolveCapabilities(project, p.ActorID).GithubWrites {
		denied := errors.New("not allowed to create GitHub issues for this project")
		s.auditUserP(p, audit.ActionIssueCreate, denied, detail)
		return nil, denied
	}
	body := s.userMCPCasesAttributeComment(p, argString(args, "body"))
	n, url, createErr := ghpr.CreateIssueWith(context.Background(), s.ghRun(), cwd, ref.Owner, ref.Repo, ghpr.CreateIssueOpts{
		Title: title, Body: body, Labels: []string{kind},
	})
	detail["number"] = n
	s.auditUserP(p, audit.ActionIssueCreate, createErr, detail)
	if createErr != nil {
		return nil, errors.New(userFacingErr(createErr))
	}
	s.invalidateIssueListCache(project, ref.Owner, ref.Repo)
	return map[string]any{"number": n, "url": url, "owner": ref.Owner, "repo": ref.Repo, "kind": kind}, nil
}

func (s *Server) userMCPIssueComment(p userMCPPrincipal, args map[string]any) (map[string]any, error) {
	project := strings.TrimSpace(argString(args, "project"))
	n := userMCPCasesArgInt(args, "number")
	if n <= 0 {
		return nil, errors.New("invalid issue number")
	}
	body := strings.TrimSpace(argString(args, "body"))
	if body == "" {
		return nil, errors.New("comment body required")
	}
	project, ref, path, err := s.userMCPResolveIssueRepo(p, project, argString(args, "owner"), argString(args, "repo"))
	if err != nil {
		return nil, err
	}
	body = s.userMCPCasesAttributeComment(p, body)
	cErr := ghpr.CommentIssueWith(context.Background(), s.ghRun(), path, ref.Owner, ref.Repo, n, body)
	s.auditUserP(p, audit.ActionIssueComment, cErr, map[string]any{
		"project": project, "owner": ref.Owner, "repo": ref.Repo, "number": n,
	})
	if cErr != nil {
		return nil, errors.New(userFacingErr(cErr))
	}
	s.invalidateIssueListCache(project, ref.Owner, ref.Repo)
	return map[string]any{"ok": true, "number": n, "owner": ref.Owner, "repo": ref.Repo}, nil
}

func (s *Server) userMCPIssueClose(p userMCPPrincipal, args map[string]any) (map[string]any, error) {
	project := strings.TrimSpace(argString(args, "project"))
	n := userMCPCasesArgInt(args, "number")
	if n <= 0 {
		return nil, errors.New("invalid issue number")
	}
	body := strings.TrimSpace(argString(args, "body"))
	if body == "" {
		return nil, errors.New("comment body required to close")
	}
	project, ref, path, err := s.userMCPResolveIssueRepo(p, project, argString(args, "owner"), argString(args, "repo"))
	if err != nil {
		return nil, err
	}
	body = s.userMCPCasesAttributeComment(p, body)
	cErr := ghpr.CloseIssueWith(context.Background(), s.ghRun(), path, ref.Owner, ref.Repo, n, body)
	s.auditUserP(p, audit.ActionIssueClose, cErr, map[string]any{
		"project": project, "owner": ref.Owner, "repo": ref.Repo, "number": n, "withComment": true,
	})
	if cErr != nil {
		return nil, errors.New(userFacingErr(cErr))
	}
	s.invalidateIssueListCache(project, ref.Owner, ref.Repo)
	return map[string]any{"ok": true, "number": n, "owner": ref.Owner, "repo": ref.Repo}, nil
}

// viewIssueToStart reads the issue a session is about to work on. A failed read
// refuses the start: the number may not exist, and without its text the session
// would have nothing to go on.
func (s *Server) viewIssueToStart(p userMCPPrincipal, project, kind, path string, ref config.GitHubRepoRef, n int) (ghpr.IssueInfo, error) {
	info, err := ghpr.ViewIssueWith(context.Background(), s.ghRun(), path, n, ref.Owner, ref.Repo)
	if err != nil {
		s.auditUserP(p, audit.ActionSessionStart, err, map[string]any{
			"project": project, "kind": kind, "owner": ref.Owner, "repo": ref.Repo, "number": n,
		})
		return info, fmt.Errorf("could not read issue #%d: %s", n, userFacingErr(err))
	}
	return info, nil
}

func (s *Server) userMCPIssueStart(p userMCPPrincipal, args map[string]any, useGoal bool) (map[string]any, error) {
	project := strings.TrimSpace(argString(args, "project"))
	n := userMCPCasesArgInt(args, "number")
	if n <= 0 {
		return nil, errors.New("invalid issue number")
	}
	project, ref, path, err := s.userMCPResolveIssueRepo(p, project, argString(args, "owner"), argString(args, "repo"))
	if err != nil {
		return nil, err
	}
	kind := "github"
	if useGoal {
		kind = "implement_plan"
	}
	if err := s.checkStartRateActor(p.ActorID); err != nil {
		s.auditUserP(p, audit.ActionSessionStart, err, map[string]any{
			"project": project, "kind": kind, "owner": ref.Owner, "repo": ref.Repo, "number": n,
		})
		return nil, err
	}
	info, viewErr := s.viewIssueToStart(p, project, kind, path, ref, n)
	if viewErr != nil {
		return nil, viewErr
	}
	if useGoal && !bot.HasPlanLabel(info.Labels) {
		return nil, errors.New("Implement is only for issues labelled plan")
	}
	title := strings.TrimSpace(info.Title)
	issueURL := info.URL
	if issueURL == "" {
		issueURL = fmt.Sprintf("https://github.com/%s/%s/issues/%d", ref.Owner, ref.Repo, n)
	}
	model := strings.TrimSpace(argString(args, "model"))
	extra := ""
	if !useGoal {
		extra = argString(args, "extra")
	}
	if s.bot == nil {
		return nil, errors.New("bot unavailable")
	}
	res, startErr := s.bot.StartFix(bot.FixStartOpts{
		Kind: bot.FixKindGitHub, Project: project, Actor: s.userMCPCasesActor(p),
		ForceNew: userMCPCasesArgBool(args, "forceNew"), ThreadID: strings.TrimSpace(argString(args, "threadId")),
		Owner: ref.Owner, Repo: ref.Repo, Number: n, Title: title, URL: issueURL, Body: info.Body,
		ImageText: githubIssueImageText(info), Model: model, UseGoal: useGoal, Extra: extra,
	})
	return s.userMCPFixResult(p, startErr, res, project, kind, model, ref.Owner, ref.Repo, n, "")
}

func (s *Server) userMCPIssuePlan(p userMCPPrincipal, args map[string]any) (map[string]any, error) {
	project := strings.TrimSpace(argString(args, "project"))
	n := userMCPCasesArgInt(args, "number")
	if n <= 0 {
		return nil, errors.New("invalid issue number")
	}
	project, ref, cwd, err := s.userMCPResolveIssueRepo(p, project, argString(args, "owner"), argString(args, "repo"))
	if err != nil {
		return nil, err
	}
	if err := s.checkStartRateActor(p.ActorID); err != nil {
		s.auditUserP(p, audit.ActionSessionStart, err, map[string]any{
			"project": project, "kind": "feature_plan", "owner": ref.Owner, "repo": ref.Repo, "number": n,
		})
		return nil, err
	}
	info, viewErr := s.viewIssueToStart(p, project, "feature_plan", cwd, ref, n)
	if viewErr != nil {
		return nil, viewErr
	}
	title := strings.TrimSpace(info.Title)
	issueURL := strings.TrimSpace(info.URL)
	if issueURL == "" {
		issueURL = fmt.Sprintf("https://github.com/%s/%s/issues/%d", ref.Owner, ref.Repo, n)
	}
	model := strings.TrimSpace(argString(args, "model"))
	if s.bot == nil {
		return nil, errors.New("bot unavailable")
	}
	res, startErr := s.bot.StartFeaturePlan(bot.FeaturePlanOpts{
		Project: project, Actor: s.userMCPCasesActor(p), Owner: ref.Owner, Repo: ref.Repo, Number: n,
		Title: title, URL: issueURL, Body: info.Body, Model: model,
	})
	return s.userMCPFixResult(p, startErr, res, project, "feature_plan", model, ref.Owner, ref.Repo, n, "")
}

func (s *Server) userMCPIssueItemStart(p userMCPPrincipal, args map[string]any) (map[string]any, error) {
	project := strings.TrimSpace(argString(args, "project"))
	n := userMCPCasesArgInt(args, "number")
	if n <= 0 {
		return nil, errors.New("invalid issue number")
	}
	rawLine := argString(args, "item")
	if rawLine == "" {
		rawLine = argString(args, "rawLine")
	}
	project, ref, cwd, err := s.userMCPResolveIssueRepo(p, project, argString(args, "owner"), argString(args, "repo"))
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(rawLine) == "" {
		return nil, errors.New("missing checklist line")
	}
	if err := s.checkStartRateActor(p.ActorID); err != nil {
		s.auditUserP(p, audit.ActionSessionStart, err, map[string]any{
			"project": project, "kind": "checklist_item", "owner": ref.Owner, "repo": ref.Repo, "number": n,
		})
		return nil, err
	}
	info, viewErr := s.viewIssueToStart(p, project, "checklist_item", cwd, ref, n)
	if viewErr != nil {
		return nil, viewErr
	}
	items := bot.ParseTasklist(info.Body)
	var hit *bot.TasklistItem
	wantRaw := strings.TrimRight(rawLine, "\r\n")
	for i := range items {
		if items[i].RawLine == wantRaw || items[i].Text == strings.TrimSpace(rawLine) {
			hit = &items[i]
			break
		}
	}
	if hit == nil {
		return nil, errors.New("checklist item not found — the issue body may have changed; reload and try again")
	}
	if hit.SessionURL != "" {
		return nil, errors.New("this checklist item already has a session")
	}
	if hit.Checked {
		return nil, errors.New("this checklist item is already checked")
	}
	issueURL := strings.TrimSpace(info.URL)
	if issueURL == "" {
		issueURL = fmt.Sprintf("https://github.com/%s/%s/issues/%d", ref.Owner, ref.Repo, n)
	}
	model := strings.TrimSpace(argString(args, "model"))
	if s.bot == nil {
		return nil, errors.New("bot unavailable")
	}
	res, startErr := s.bot.StartChecklistItem(bot.ChecklistItemOpts{
		Project: project, Owner: ref.Owner, Repo: ref.Repo, Number: n,
		IssueTitle: strings.TrimSpace(info.Title), IssueURL: issueURL,
		ItemText: hit.Text, RawLine: hit.RawLine, Actor: s.userMCPCasesActor(p), Model: model,
	})
	return s.userMCPFixResult(p, startErr, res, project, "checklist_item", model, ref.Owner, ref.Repo, n, "")
}

func (s *Server) userMCPFixResult(p userMCPPrincipal, startErr error, res bot.FixStartResult, project, kind, model, owner, repo string, n int, identifier string) (map[string]any, error) {
	detail := map[string]any{
		"project": project, "kind": kind, "origin": "user-mcp",
		"threadId": res.ThreadID, "status": string(res.Status),
		"queuePos": res.QueuePos, "created": res.Created,
	}
	if model != "" {
		detail["model"] = model
	}
	if owner != "" {
		detail["owner"] = owner
		detail["repo"] = repo
		detail["number"] = n
	} else if identifier != "" {
		detail["identifier"] = identifier
	}
	s.auditUserP(p, audit.ActionSessionStart, startErr, detail)
	if startErr != nil {
		return nil, userMCPPickerError(p, startErr, res.Hits)
	}
	if owner != "" {
		s.invalidateIssueListCache(project, owner, repo)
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

func (s *Server) userMCPLinearReady(p userMCPPrincipal, project string) error {
	if err := s.userMCPCasesEnsureProject(p, project); err != nil {
		return err
	}
	if !s.cfg.ProjectLinearEnabled(project) {
		return errUserMCPLinearDisabled
	}
	return nil
}

func (s *Server) userMCPLinearList(p userMCPPrincipal, args map[string]any) (map[string]any, error) {
	project := strings.TrimSpace(argString(args, "project"))
	if err := s.userMCPLinearReady(p, project); err != nil {
		return nil, err
	}
	if !s.cfg.ProjectLinearCanResolve(project) {
		return nil, errors.New("Linear enabled but no API key configured")
	}
	team := s.cfg.ProjectLinearTeamKey(project)
	issues, listErr := s.linearClient(project).ListTeamIssues(context.Background(), team, 40)
	if listErr != nil {
		return nil, listErr
	}
	issues = s.annotateLinearIssueWorkState(project, issues)
	rows := make([]map[string]any, 0, len(issues))
	for _, iss := range issues {
		rows = append(rows, userMCPLinearJSON(iss))
	}
	return map[string]any{"project": project, "team": team, "issues": rows}, nil
}

func userMCPLinearJSON(iss linear.Issue) map[string]any {
	return map[string]any{
		"id": iss.ID, "identifier": iss.Identifier, "title": iss.Title, "url": iss.URL,
		"state": iss.State, "teamKey": iss.TeamKey, "description": iss.Description, "workState": iss.WorkState,
	}
}

func (s *Server) userMCPLinearGet(p userMCPPrincipal, args map[string]any) (map[string]any, error) {
	project := strings.TrimSpace(argString(args, "project"))
	id := strings.TrimSpace(argString(args, "identifier"))
	if err := s.userMCPLinearReady(p, project); err != nil {
		return nil, err
	}
	if id == "" {
		return nil, errors.New("identifier is required")
	}
	if !s.cfg.ProjectLinearCanResolve(project) {
		return nil, errors.New("Linear enabled but no API key configured")
	}
	issue, err := s.linearClient(project).GetByIdentifier(context.Background(), id)
	if err != nil {
		return nil, err
	}
	annotated := s.annotateLinearIssueWorkState(project, []linear.Issue{issue})
	if len(annotated) > 0 {
		issue = annotated[0]
	}
	out := userMCPLinearJSON(issue)
	out["project"] = project
	out["sessions"] = s.userMCPBoundSessionsJSON(s.botFindLinear(project, issue.Identifier, true))
	out["fixHits"] = s.userMCPBoundSessionsJSON(s.botFindLinear(project, issue.Identifier, false))
	return out, nil
}

func (s *Server) botFindLinear(project, identifier string, includeTerminal bool) []bot.IssueSessionHit {
	if s.bot == nil {
		return nil
	}
	return s.bot.FindByLinearIssue(project, identifier, includeTerminal)
}

// ticketUnread refuses a start because its ticket could not be read, for the
// reasons in viewIssueToStart. A project without an API key has no way to read
// one, and there the session starts from the id alone.
func (s *Server) ticketUnread(p userMCPPrincipal, project, kind, idKey, id string, err error) error {
	s.auditUserP(p, audit.ActionSessionStart, err, map[string]any{"project": project, "kind": kind, idKey: id})
	return fmt.Errorf("could not read %s: %w", id, err)
}

func (s *Server) userMCPLinearFix(p userMCPPrincipal, args map[string]any) (map[string]any, error) {
	project := strings.TrimSpace(argString(args, "project"))
	identifier := strings.TrimSpace(argString(args, "identifier"))
	if err := s.userMCPCasesEnsureProject(p, project); err != nil {
		return nil, err
	}
	if !s.cfg.ProjectLinearEnabled(project) {
		return nil, errUserMCPLinearDisabled
	}
	if err := s.checkStartRateActor(p.ActorID); err != nil {
		s.auditUserP(p, audit.ActionSessionStart, err, map[string]any{
			"project": project, "kind": "linear", "identifier": identifier,
		})
		return nil, err
	}
	title, body, issueURL, state, linearID := "", "", "", "", ""
	if s.cfg.ProjectLinearCanResolve(project) {
		iss, err := s.linearClient(project).GetByIdentifier(context.Background(), identifier)
		if err != nil {
			return nil, s.ticketUnread(p, project, "linear", "identifier", identifier, err)
		}
		title = iss.Title
		body = iss.Description
		issueURL = iss.URL
		state = iss.State
		linearID = iss.ID
		identifier = iss.Identifier
	}
	model := strings.TrimSpace(argString(args, "model"))
	if s.bot == nil {
		return nil, errors.New("bot unavailable")
	}
	res, startErr := s.bot.StartFix(bot.FixStartOpts{
		Kind: bot.FixKindLinear, Project: project, Actor: s.userMCPCasesActor(p),
		ForceNew: userMCPCasesArgBool(args, "forceNew"), ThreadID: strings.TrimSpace(argString(args, "threadId")),
		Identifier: identifier, LinearID: linearID, Title: title, URL: issueURL, Body: body, State: state,
		Model: model, Extra: argString(args, "extra"),
	})
	return s.userMCPFixResult(p, startErr, res, project, "linear", model, "", "", 0, identifier)
}

func (s *Server) userMCPClickUpReady(p userMCPPrincipal, project string) error {
	if err := s.userMCPCasesEnsureProject(p, project); err != nil {
		return err
	}
	if !s.cfg.ProjectClickUpEnabled(project) {
		return errUserMCPClickUpDisabled
	}
	return nil
}

func (s *Server) userMCPClickUpList(p userMCPPrincipal, args map[string]any) (map[string]any, error) {
	project := strings.TrimSpace(argString(args, "project"))
	if err := s.userMCPClickUpReady(p, project); err != nil {
		return nil, err
	}
	if !s.cfg.ProjectClickUpCanResolve(project) {
		return nil, errors.New("ClickUp enabled but no API key configured")
	}
	listID := s.cfg.ProjectClickUpListID(project)
	tasks, listErr := s.clickupClient(project).ListTasks(context.Background(), listID, 40)
	if listErr != nil {
		return nil, listErr
	}
	tasks = s.annotateClickUpTaskWorkState(project, tasks)
	rows := make([]map[string]any, 0, len(tasks))
	for _, task := range tasks {
		rows = append(rows, userMCPClickUpJSON(task))
	}
	return map[string]any{"project": project, "listId": listID, "tasks": rows}, nil
}

func userMCPClickUpJSON(task clickup.Task) map[string]any {
	return map[string]any{
		"id": task.ID, "customId": task.CustomID, "name": task.Name, "url": task.URL,
		"status": task.Status, "description": task.Description, "workState": task.WorkState,
	}
}

func (s *Server) userMCPClickUpGet(p userMCPPrincipal, args map[string]any) (map[string]any, error) {
	project := strings.TrimSpace(argString(args, "project"))
	id := strings.TrimSpace(argString(args, "id"))
	if err := s.userMCPClickUpReady(p, project); err != nil {
		return nil, err
	}
	if id == "" {
		return nil, errors.New("id is required")
	}
	if !s.cfg.ProjectClickUpCanResolve(project) {
		return nil, errors.New("ClickUp enabled but no API key configured")
	}
	opts := clickup.GetOpts{Markdown: true}
	if sessionstore.NormalizeClickUpCustomID(id) != "" && strings.Contains(id, "-") {
		if ws := s.cfg.ProjectClickUpWorkspaceID(project); ws != "" {
			opts.CustomTaskIDs = true
			opts.WorkspaceID = ws
		}
	}
	task, err := s.clickupClient(project).GetTask(context.Background(), id, opts)
	if err != nil {
		return nil, err
	}
	annotated := s.annotateClickUpTaskWorkState(project, []clickup.Task{task})
	if len(annotated) > 0 {
		task = annotated[0]
	}
	out := userMCPClickUpJSON(task)
	out["project"] = project
	out["sessions"] = s.userMCPBoundSessionsJSON(s.botFindClickUp(project, task, true))
	out["fixHits"] = s.userMCPBoundSessionsJSON(s.botFindClickUp(project, task, false))
	return out, nil
}

func (s *Server) botFindClickUp(project string, task clickup.Task, includeTerminal bool) []bot.IssueSessionHit {
	if s.bot == nil {
		return nil
	}
	return s.bot.FindByClickUpIssue(project, task.ID, task.CustomID, task.CustomID, includeTerminal)
}

func (s *Server) userMCPBoundSessionsJSON(hits []bot.IssueSessionHit) []map[string]any {
	sessions := make([]map[string]any, 0, len(hits))
	for _, hit := range hits {
		sessions = append(sessions, map[string]any{
			"sessionId": hit.ThreadID, "goal": hit.Goal, "label": hit.Label,
			"ownerId": hit.OwnerID, "ownerName": hit.OwnerName,
			"busy": hit.Busy, "queueLen": hit.QueueLen,
			"sessionKind": hit.SessionKind,
			"url":         s.sessionPublicURL(hit.ThreadID),
		})
	}
	return sessions
}

func (s *Server) userMCPClickUpFix(p userMCPPrincipal, args map[string]any) (map[string]any, error) {
	project := strings.TrimSpace(argString(args, "project"))
	id := strings.TrimSpace(argString(args, "id"))
	if err := s.userMCPCasesEnsureProject(p, project); err != nil {
		return nil, err
	}
	if !s.cfg.ProjectClickUpEnabled(project) {
		return nil, errUserMCPClickUpDisabled
	}
	if err := s.checkStartRateActor(p.ActorID); err != nil {
		s.auditUserP(p, audit.ActionSessionStart, err, map[string]any{
			"project": project, "kind": "clickup", "id": id,
		})
		return nil, err
	}
	title, body, issueURL, state, nativeID, customID := "", "", "", "", "", ""
	if s.cfg.ProjectClickUpCanResolve(project) {
		opts := clickup.GetOpts{Markdown: true}
		if strings.Contains(id, "-") {
			if ws := s.cfg.ProjectClickUpWorkspaceID(project); ws != "" {
				opts.CustomTaskIDs = true
				opts.WorkspaceID = ws
			}
		}
		task, err := s.clickupClient(project).GetTask(context.Background(), id, opts)
		if err != nil {
			return nil, s.ticketUnread(p, project, "clickup", "id", id, err)
		}
		title = task.Name
		body = task.Description
		issueURL = task.URL
		state = task.Status
		nativeID = task.ID
		customID = task.CustomID
	}
	if customID == "" && strings.Contains(id, "-") {
		customID = sessionstore.NormalizeClickUpCustomID(id)
	}
	if nativeID == "" && customID == "" {
		nativeID = id
	}
	model := strings.TrimSpace(argString(args, "model"))
	if s.bot == nil {
		return nil, errors.New("bot unavailable")
	}
	res, startErr := s.bot.StartFix(bot.FixStartOpts{
		Kind: bot.FixKindClickUp, Project: project, Actor: s.userMCPCasesActor(p),
		ForceNew: userMCPCasesArgBool(args, "forceNew"), ThreadID: strings.TrimSpace(argString(args, "threadId")),
		ClickUpID: nativeID, CustomID: customID, Identifier: customID,
		Title: title, URL: issueURL, Body: body, State: state, Model: model, Extra: argString(args, "extra"),
	})
	display := customID
	if display == "" {
		display = nativeID
	}
	if display == "" {
		display = id
	}
	return s.userMCPFixResult(p, startErr, res, project, "clickup", model, "", "", 0, display)
}

func (s *Server) userMCPErrorSrc(p userMCPPrincipal, project, src string) (string, error) {
	if err := s.userMCPCasesEnsureProject(p, project); err != nil {
		return "", err
	}
	src = strings.ToLower(strings.TrimSpace(src))
	if src == "" {
		tabs := s.errorTabs(project)
		if len(tabs) == 0 {
			return "", errUserMCPErrorsDisabled
		}
		// Same default as the web errors landing: the first enabled tab.
		src = tabs[0].Src
	}
	if !validErrorSrc(src) || !s.errorSrcEnabled(project, src) {
		return "", errUserMCPErrorsDisabled
	}
	return src, nil
}

func (s *Server) userMCPErrorsList(p userMCPPrincipal, args map[string]any) (map[string]any, error) {
	project := strings.TrimSpace(argString(args, "project"))
	src, err := s.userMCPErrorSrc(p, project, argString(args, "src"))
	if err != nil {
		return nil, err
	}
	status := strings.TrimSpace(argString(args, "status"))
	sort := strings.TrimSpace(argString(args, "sort"))
	ctx := context.Background()
	var groups []errsrc.Group
	var next string
	switch src {
	case errsrc.ProviderDeploys:
		if !s.cfg.ProjectDeploysErrorsCanResolve(project) {
			return nil, errors.New("deploys.app is enabled but no API token or Basic auth")
		}
		cfg := s.cfg.ProjectDeploysErrors(project)
		if cfg == nil || strings.TrimSpace(cfg.Project) == "" {
			return nil, errors.New("deploys.app is enabled but no deploys.app project is configured")
		}
		res, listErr := s.deploysClient(project).List(ctx, deploys.ListReq{
			Project: cfg.Project, Location: strings.TrimSpace(argString(args, "location")),
			Name: strings.TrimSpace(argString(args, "name")), Status: status, Sort: sort,
			Limit: errorListCap, Cursor: strings.TrimSpace(argString(args, "cursor")),
		})
		if listErr != nil {
			return nil, listErr
		}
		groups, next = res.Groups, res.NextCursor
	case errsrc.ProviderSentry:
		if !s.cfg.ProjectSentryCanResolve(project) {
			return nil, errors.New("Sentry is enabled but no auth token")
		}
		cfg := s.cfg.ProjectSentry(project)
		if cfg == nil || cfg.Org == "" || cfg.Project == "" {
			return nil, errors.New("Sentry is enabled but org/project is not configured")
		}
		res, listErr := s.sentryClient(project).List(ctx, errsrc.ListQuery{
			Status: status, Sort: sort, Limit: errorListCap, Cursor: strings.TrimSpace(argString(args, "cursor")),
		})
		if listErr != nil {
			return nil, listErr
		}
		groups, next = res.Groups, res.NextCursor
	case errsrc.ProviderGCP:
		if !s.cfg.ProjectGCPErrorsCanResolve(project) {
			return nil, errors.New("GCP Error Reporting is enabled but no project id is configured")
		}
		res, listErr := s.gcpClient(project).List(ctx, errsrc.ListQuery{
			TimeRange: strings.TrimSpace(argString(args, "period")), Sort: sort, Limit: errorListCap,
			Cursor: strings.TrimSpace(argString(args, "cursor")), Service: strings.TrimSpace(argString(args, "service")),
		})
		if listErr != nil {
			return nil, listErr
		}
		groups, next = res.Groups, res.NextCursor
	default:
		return nil, errors.New("this error source is enabled but not yet available on this host")
	}
	if len(groups) > errorListCap {
		groups = groups[:errorListCap]
	}
	rows := make([]map[string]any, 0, len(groups))
	for _, g := range groups {
		rows = append(rows, userMCPErrorGroupJSON(g))
	}
	return map[string]any{
		"project": project, "src": src, "errors": rows, "nextCursor": next,
		"sources": s.userMCPErrorSourcesJSON(project),
	}, nil
}

func (s *Server) userMCPErrorSourcesJSON(project string) []map[string]any {
	tabs := s.errorTabs(project)
	out := make([]map[string]any, 0, len(tabs))
	for _, tab := range tabs {
		out = append(out, map[string]any{"src": tab.Src, "label": tab.Label})
	}
	return out
}

func userMCPErrorGroupJSON(g errsrc.Group) map[string]any {
	out := map[string]any{
		"provider": g.Provider, "id": g.ID, "shortId": g.ShortID, "title": g.Title,
		"culprit": g.Culprit, "status": g.Status, "level": g.Level, "count": g.Count,
		"userCount": g.UserCount, "url": g.URL, "fingerprint": g.Fingerprint,
		"location": g.Location, "resource": g.Resource,
	}
	if !g.FirstSeen.IsZero() {
		out["firstSeen"] = g.FirstSeen.UTC().Format(time.RFC3339)
	}
	if !g.LastSeen.IsZero() {
		out["lastSeen"] = g.LastSeen.UTC().Format(time.RFC3339)
	}
	return out
}

func (s *Server) userMCPErrorGet(p userMCPPrincipal, args map[string]any) (map[string]any, error) {
	project := strings.TrimSpace(argString(args, "project"))
	src, err := s.userMCPErrorSrc(p, project, argString(args, "src"))
	if err != nil {
		return nil, err
	}
	id := strings.TrimSpace(argString(args, "id"))
	if id == "" {
		return nil, errUserMCPNotFound
	}
	loc := strings.TrimSpace(argString(args, "location"))
	name := strings.TrimSpace(argString(args, "name"))
	got, getErr := s.userMCPFetchError(project, src, id, loc, name, argString(args, "period"))
	if getErr != nil {
		return nil, getErr
	}
	out := userMCPErrorGroupJSON(got.Group)
	out["project"] = project
	out["src"] = src
	out["sample"] = got.Sample
	out["recent"] = userMCPErrorRecentJSON(got.Recent)
	var hits []bot.IssueSessionHit
	if s.bot != nil {
		hits = s.bot.FindByError(project, src, id, loc, name)
	}
	out["sessions"] = s.userMCPBoundSessionsJSON(hits)
	// Only sessions that can take the work come back, so these are the same list.
	out["fixHits"] = out["sessions"]
	if s.grokInvestigateLacksMCP(project, "") {
		out["investigateNote"] = errorGrokBannerCopy(s.cfg.ResolveCapabilities(project, p.ActorID).CanShip())
	}
	return out, nil
}

func userMCPErrorRecentJSON(events []errsrc.Event) []map[string]any {
	rows := make([]map[string]any, 0, len(events))
	for _, ev := range events {
		row := map[string]any{"message": ev.Message, "culprit": ev.Culprit, "extra": ev.Extra}
		if !ev.Timestamp.IsZero() {
			row["timestamp"] = ev.Timestamp.UTC().Format(time.RFC3339)
		}
		rows = append(rows, row)
	}
	return rows
}

func (s *Server) userMCPFetchError(project, src, id, loc, name, period string) (errsrc.GroupDetail, error) {
	ctx := context.Background()
	switch src {
	case errsrc.ProviderDeploys:
		if loc == "" || name == "" {
			return errsrc.GroupDetail{}, errors.New(errorDeploysLocator)
		}
		if !s.cfg.ProjectDeploysErrorsCanResolve(project) {
			return errsrc.GroupDetail{}, errors.New("deploys.app is enabled but no API token or Basic auth")
		}
		cfg := s.cfg.ProjectDeploysErrors(project)
		if cfg == nil || strings.TrimSpace(cfg.Project) == "" {
			return errsrc.GroupDetail{}, errors.New("deploys.app is enabled but no deploys.app project is configured")
		}
		got, err := s.deploysClient(project).Get(ctx, deploys.GetReq{
			Project: cfg.Project, Location: loc, Name: name, ID: id,
		})
		if err != nil {
			return errsrc.GroupDetail{}, errUserMCPNotFound
		}
		return got, nil
	case errsrc.ProviderSentry:
		if !s.cfg.ProjectSentryCanResolve(project) {
			return errsrc.GroupDetail{}, errors.New("Sentry is enabled but no auth token")
		}
		got, slug, err := s.sentryClient(project).Get(ctx, id)
		if err != nil {
			return errsrc.GroupDetail{}, errUserMCPNotFound
		}
		want := ""
		if cfg := s.cfg.ProjectSentry(project); cfg != nil {
			want = cfg.Project
		}
		if !sentrycli.MatchProject(slug, want) {
			return errsrc.GroupDetail{}, errUserMCPNotFound
		}
		return got, nil
	case errsrc.ProviderGCP:
		if !s.cfg.ProjectGCPErrorsCanResolve(project) {
			return errsrc.GroupDetail{}, errors.New("GCP Error Reporting is enabled but no project id is configured")
		}
		got, err := s.gcpClient(project).Get(ctx, id, strings.TrimSpace(period))
		if err != nil {
			return errsrc.GroupDetail{}, errUserMCPNotFound
		}
		return got, nil
	default:
		return errsrc.GroupDetail{}, errors.New("this error source is enabled but not yet available on this host")
	}
}

func (s *Server) userMCPErrorStart(p userMCPPrincipal, args map[string]any, intent bot.ErrorIntent) (map[string]any, error) {
	project := strings.TrimSpace(argString(args, "project"))
	src, err := s.userMCPErrorSrc(p, project, argString(args, "src"))
	if err != nil {
		return nil, err
	}
	id := strings.TrimSpace(argString(args, "id"))
	if id == "" {
		return nil, errUserMCPNotFound
	}
	loc := strings.TrimSpace(argString(args, "location"))
	name := strings.TrimSpace(argString(args, "name"))
	if src == errsrc.ProviderDeploys && (loc == "" || name == "") {
		return nil, errors.New(errorDeploysLocator)
	}
	if s.bot == nil {
		return nil, errors.New("bot unavailable")
	}
	if err := s.checkStartRateActor(p.ActorID); err != nil {
		s.auditUserP(p, audit.ActionSessionStart, err, map[string]any{
			"project": project, "provider": src, "errorId": id, "intent": string(intent),
		})
		return nil, err
	}
	opts := bot.ErrorStartOpts{
		Provider: src, Intent: intent, Project: project, Actor: s.userMCPCasesActor(p),
		ForceNew: userMCPCasesArgBool(args, "forceNew"), ThreadID: strings.TrimSpace(argString(args, "threadId")),
		ID: id, Location: loc, Resource: name, Model: strings.TrimSpace(argString(args, "model")),
	}
	if intent == bot.ErrorIntentFix {
		opts.Extra = argString(args, "extra")
	}
	if err := s.userMCPFillErrorStart(project, src, argString(args, "period"), &opts); err != nil {
		s.auditUserP(p, audit.ActionSessionStart, err, map[string]any{
			"project": project, "provider": src, "errorId": id, "intent": string(intent),
		})
		return nil, err
	}
	res, startErr := s.bot.StartError(opts)
	detail := map[string]any{
		"project": project, "provider": src, "errorId": id, "intent": string(intent), "origin": "user-mcp",
		"threadId": res.ThreadID, "status": string(res.Status), "queuePos": res.QueuePos, "created": res.Created,
	}
	s.auditUserP(p, audit.ActionSessionStart, startErr, detail)
	if startErr != nil {
		return nil, userMCPPickerError(p, startErr, res.Hits)
	}
	return map[string]any{
		"sessionId": res.ThreadID, "status": string(res.Status), "queuePos": res.QueuePos,
		"created": res.Created, "url": s.sessionPublicURL(res.ThreadID), "discordUrl": res.DiscordURL,
	}, nil
}

func (s *Server) userMCPFillErrorStart(project, src, period string, opts *bot.ErrorStartOpts) error {
	ctx := context.Background()
	switch src {
	case errsrc.ProviderDeploys:
		if !s.cfg.ProjectDeploysErrorsCanResolve(project) {
			return nil
		}
		cfg := s.cfg.ProjectDeploysErrors(project)
		if cfg == nil || strings.TrimSpace(cfg.Project) == "" {
			return nil
		}
		got, err := s.deploysClient(project).Get(ctx, deploys.GetReq{
			Project: cfg.Project, Location: opts.Location, Name: opts.Resource, ID: opts.ID,
		})
		if err != nil {
			return err
		}
		fillErrorOptsFromGroup(opts, got)
	case errsrc.ProviderSentry:
		if !s.cfg.ProjectSentryCanResolve(project) {
			return nil
		}
		got, slug, err := s.sentryClient(project).Get(ctx, opts.ID)
		if err != nil {
			return err
		}
		want := ""
		if cfg := s.cfg.ProjectSentry(project); cfg != nil {
			want = cfg.Project
		}
		if !sentrycli.MatchProject(slug, want) {
			return errors.New(errorNotFound)
		}
		fillErrorOptsFromGroup(opts, got)
		opts.ShortID = got.ShortID
	case errsrc.ProviderGCP:
		if !s.cfg.ProjectGCPErrorsCanResolve(project) {
			return nil
		}
		got, err := s.gcpClient(project).Get(ctx, opts.ID, strings.TrimSpace(period))
		if err != nil {
			return err
		}
		fillErrorOptsFromGroup(opts, got)
	}
	return nil
}

func (s *Server) userMCPErrorResolve(p userMCPPrincipal, args map[string]any) (map[string]any, error) {
	project := strings.TrimSpace(argString(args, "project"))
	src, err := s.userMCPErrorSrc(p, project, argString(args, "src"))
	if err != nil {
		denied := map[string]any{"project": project, "errorId": strings.TrimSpace(argString(args, "id"))}
		if raw := strings.ToLower(strings.TrimSpace(argString(args, "src"))); validErrorSrc(raw) {
			denied["provider"] = raw
		}
		s.auditUserP(p, audit.ActionErrorResolve, err, denied)
		return nil, err
	}
	id := strings.TrimSpace(argString(args, "id"))
	loc := strings.TrimSpace(argString(args, "location"))
	name := strings.TrimSpace(argString(args, "name"))
	status := strings.ToLower(strings.TrimSpace(argString(args, "status")))
	if status == "" {
		status = "resolved"
	}
	detail := map[string]any{"project": project, "provider": src, "errorId": id, "status": status}
	if id == "" {
		s.auditUserP(p, audit.ActionErrorResolve, errUserMCPNotFound, detail)
		return nil, errUserMCPNotFound
	}
	if status != "resolved" && status != "open" {
		err := errors.New("status must be resolved or open")
		s.auditUserP(p, audit.ActionErrorResolve, err, detail)
		return nil, err
	}
	if src == errsrc.ProviderDeploys && (loc == "" || name == "") {
		err := errors.New(errorDeploysLocator)
		s.auditUserP(p, audit.ActionErrorResolve, err, detail)
		return nil, err
	}
	if !s.cfg.ResolveCapabilities(project, p.ActorID).CanShip() {
		err := errors.New(errorCannotResolve)
		s.auditUserP(p, audit.ActionErrorResolve, err, detail)
		return nil, err
	}
	resErr := s.userMCPResolveErrorAtProvider(project, src, id, loc, name, status)
	s.auditUserP(p, audit.ActionErrorResolve, resErr, detail)
	if resErr != nil {
		return nil, resErr
	}
	return map[string]any{"ok": true, "project": project, "src": src, "id": id, "status": status}, nil
}

func (s *Server) userMCPResolveErrorAtProvider(project, src, id, loc, name, status string) error {
	ctx := context.Background()
	switch src {
	case errsrc.ProviderDeploys:
		if !s.cfg.ProjectDeploysErrorsCanResolve(project) {
			return errors.New("deploys.app is enabled but no API token or Basic auth")
		}
		cfg := s.cfg.ProjectDeploysErrors(project)
		if cfg == nil || strings.TrimSpace(cfg.Project) == "" {
			return errors.New("deploys.app is enabled but no deploys.app project is configured")
		}
		return s.deploysClient(project).Update(ctx, deploys.UpdateReq{
			Project: cfg.Project, Location: loc, Name: name, ID: id, Status: status,
		})
	case errsrc.ProviderSentry:
		if !s.cfg.ProjectSentryCanResolve(project) {
			return errors.New("Sentry is enabled but no auth token")
		}
		cli := s.sentryClient(project)
		got, slug, err := cli.Get(ctx, id)
		if err != nil {
			return errUserMCPNotFound
		}
		want := ""
		if c := s.cfg.ProjectSentry(project); c != nil {
			want = c.Project
		}
		if !sentrycli.MatchProject(slug, want) {
			return errUserMCPNotFound
		}
		writeID := got.ID
		if writeID == "" {
			writeID = id
		}
		return cli.UpdateStatus(ctx, writeID, status)
	case errsrc.ProviderGCP:
		if !s.cfg.ProjectGCPErrorsCanResolve(project) {
			return errors.New("GCP Error Reporting is enabled but no project id is configured")
		}
		return s.gcpClient(project).UpdateResolution(ctx, id, status)
	default:
		return errors.New("this error source is enabled but not yet available on this host")
	}
}

func userMCPCasesArgInt(args map[string]any, key string) int {
	if args == nil {
		return 0
	}
	v, ok := args[key]
	if !ok || v == nil {
		return 0
	}
	switch t := v.(type) {
	case int:
		return t
	case int32:
		return int(t)
	case int64:
		return int(t)
	case float64:
		return int(t)
	case float32:
		return int(t)
	case string:
		n, _ := strconv.Atoi(strings.TrimSpace(t))
		return n
	default:
		n, _ := strconv.Atoi(strings.TrimSpace(fmt.Sprint(t)))
		return n
	}
}

func userMCPCasesArgBool(args map[string]any, key string) bool {
	if args == nil {
		return false
	}
	v, ok := args[key]
	if !ok || v == nil {
		return false
	}
	switch t := v.(type) {
	case bool:
		return t
	case string:
		return formBool(t)
	default:
		return false
	}
}

// userFacingErr strips the "gh <args>: " prefix execRunner wraps around
// stderr so the modal shows GitHub's reason (required reviews, etc.).
func userFacingErr(err error) string {
	if err == nil {
		return ""
	}
	s := err.Error()
	if strings.HasPrefix(s, "gh ") {
		if i := strings.Index(s, ": "); i >= 0 {
			if rest := strings.TrimSpace(s[i+2:]); rest != "" {
				return rest
			}
		}
	}
	return s
}
