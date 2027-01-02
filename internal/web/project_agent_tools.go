package web

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"net/url"
	"slices"
	"strings"

	"github.com/acoshift/grokwork/internal/agentauth"
	"github.com/acoshift/grokwork/internal/agentmcp"
	"github.com/acoshift/grokwork/internal/audit"
	"github.com/acoshift/grokwork/internal/config"
	"github.com/acoshift/grokwork/internal/deploy"
	"github.com/acoshift/grokwork/internal/sessionstore"
	"github.com/acoshift/grokwork/internal/usermcp"
)

// The project agent's tools are the user MCP's, called as the person in the
// chat. This file is the boundary around them: which tools exist, which project
// they may touch, and the capabilities the shared handlers leave to the caller.

// projectAgentSource is audit detail.source for calls made from a chat.
const projectAgentSource = "project-agent"

// projectAgentNeed is a project capability a tool needs on top of the web role
// and feature flag. Merging, closing, and commenting check only those two in the
// shared handlers; an agent that acts without a confirm step checks the
// project's own grant as well.
type projectAgentNeed uint8

const (
	needsNothingMore projectAgentNeed = iota
	needsGitHubWrites
	needsMerge
	// readsOnly tools change nothing. They are all that a report turn gets.
	readsOnly
	// opensCase is the one way to act that a person who only asks questions has
	// (Capabilities.AsksOnly).
	opensCase
	// writesPeople is the messages between people. Somebody who only asks questions
	// asks colleagues too, but a turn that nobody asked for gets none of it.
	writesPeople
)

// projectAgentTools is every tool the agent may call. A tool added to the user
// MCP is not offered here until it is listed. Left out on purpose: GitHub and
// team review verdicts, which are a person's to give; cherry-pick, revert,
// force-push, and workflow dispatch; restoring a deleted note; waiting for a session, which would hold the
// chat's turn (reports do that job); abandoning or claiming a session; files; config, members, and tokens;
// and messaging a project agent, which would be itself.
var projectAgentTools = map[string]projectAgentNeed{
	usermcp.ToolProjectGet:    readsOnly,
	usermcp.ToolSessionsList:  readsOnly,
	usermcp.ToolSessionGet:    readsOnly,
	usermcp.ToolSessionStatus: readsOnly,
	usermcp.ToolSessionDiff:   readsOnly,
	usermcp.ToolSearch:        readsOnly,
	usermcp.ToolCasesList:     readsOnly,
	usermcp.ToolCaseGet:       readsOnly,
	usermcp.ToolIssuesList:    readsOnly,
	usermcp.ToolIssueGet:      readsOnly,
	usermcp.ToolLinearList:    readsOnly,
	usermcp.ToolLinearGet:     readsOnly,
	usermcp.ToolClickUpList:   readsOnly,
	usermcp.ToolClickUpGet:    readsOnly,
	usermcp.ToolErrorsList:    readsOnly,
	usermcp.ToolErrorGet:      readsOnly,
	usermcp.ToolPRGet:         readsOnly,
	usermcp.ToolPRDiff:        readsOnly,
	usermcp.ToolCommitsList:   readsOnly,
	usermcp.ToolCommitGet:     readsOnly,
	usermcp.ToolCommitDiff:    readsOnly,
	usermcp.ToolCodeList:      readsOnly,
	usermcp.ToolCodeRead:      readsOnly,
	usermcp.ToolCodeSearch:    readsOnly,
	usermcp.ToolCodeOverview:  readsOnly,
	usermcp.ToolTodayList:     readsOnly,
	usermcp.ToolShipList:      readsOnly,
	usermcp.ToolReviewsList:   readsOnly,
	usermcp.ToolDeployList:    readsOnly,
	usermcp.ToolDeployGet:     readsOnly,
	usermcp.ToolDeployLog:     readsOnly,
	usermcp.ToolActionsList:   readsOnly,
	usermcp.ToolActionsRun:    readsOnly,
	usermcp.ToolModelsList:    readsOnly,
	usermcp.ToolMemoryList:    readsOnly,
	usermcp.ToolMemoryRead:    readsOnly,
	// Only a person makes or changes a schedule. The chat reads text that others
	// wrote, and what it did because of that must not repeat for ever.
	usermcp.ToolSchedulesList: readsOnly,

	// These start or steer work. Their handlers check who may do so.
	usermcp.ToolSessionStart:       needsNothingMore,
	usermcp.ToolSessionContinue:    needsNothingMore,
	usermcp.ToolSessionCancel:      needsNothingMore,
	usermcp.ToolSessionAnswer:      needsNothingMore,
	usermcp.ToolSessionLabel:       needsNothingMore,
	usermcp.ToolSessionGoal:        needsNothingMore,
	usermcp.ToolCaseCreate:         opensCase,
	usermcp.ToolCaseEscalate:       needsNothingMore,
	usermcp.ToolCaseAnswer:         needsNothingMore,
	usermcp.ToolCaseClose:          needsNothingMore,
	usermcp.ToolCaseReopen:         needsNothingMore,
	usermcp.ToolCaseCustomerUpdate: needsNothingMore,
	usermcp.ToolCaseLink:           needsNothingMore,
	usermcp.ToolIssueFix:           needsNothingMore,
	usermcp.ToolIssueImplement:     needsNothingMore,
	usermcp.ToolIssuePlan:          needsNothingMore,
	usermcp.ToolIssueItemStart:     needsNothingMore,
	usermcp.ToolLinearFix:          needsNothingMore,
	usermcp.ToolClickUpFix:         needsNothingMore,
	usermcp.ToolErrorInvestigate:   needsNothingMore,
	usermcp.ToolErrorFix:           needsNothingMore,
	usermcp.ToolPRAddressCI:        needsNothingMore,
	usermcp.ToolPRAddressReview:    needsNothingMore,
	usermcp.ToolPRAgentReview:      needsNothingMore,
	usermcp.ToolPRQuickReview:      needsNothingMore,
	usermcp.ToolPRFixFindings:      needsNothingMore,
	usermcp.ToolPRResolveConflicts: needsNothingMore,
	usermcp.ToolPRReviewRequest:    needsNothingMore,
	usermcp.ToolCommitReview:       needsNothingMore,
	usermcp.ToolDeployTrigger:      needsNothingMore,
	usermcp.ToolDeployCancel:       needsNothingMore,
	usermcp.ToolDeployRedeploy:     needsNothingMore,
	usermcp.ToolMemoryWrite:        needsNothingMore,
	usermcp.ToolMemoryDelete:       needsNothingMore,

	usermcp.ToolPeopleList:    writesPeople,
	usermcp.ToolMessagesList:  writesPeople,
	usermcp.ToolMessageGet:    writesPeople,
	usermcp.ToolMessageSend:   writesPeople,
	usermcp.ToolHandOverOffer: writesPeople,

	usermcp.ToolIssueCreate:    needsGitHubWrites,
	usermcp.ToolIssueComment:   needsGitHubWrites,
	usermcp.ToolIssueClose:     needsGitHubWrites,
	usermcp.ToolPRComment:      needsGitHubWrites,
	usermcp.ToolPRClose:        needsGitHubWrites,
	usermcp.ToolPRUpdateBranch: needsGitHubWrites,
	usermcp.ToolPRMerge:        needsMerge,
	usermcp.ToolPRMergeCancel:  needsMerge,
}

// projectAgentStarts are the tools whose result names a session they started or
// continued. That session becomes one of the chat's tasks.
var projectAgentStarts = map[string]bool{
	usermcp.ToolSessionStart:       true,
	usermcp.ToolSessionContinue:    true,
	usermcp.ToolSessionAnswer:      true,
	usermcp.ToolCaseCreate:         true,
	usermcp.ToolIssueFix:           true,
	usermcp.ToolIssueImplement:     true,
	usermcp.ToolIssuePlan:          true,
	usermcp.ToolIssueItemStart:     true,
	usermcp.ToolLinearFix:          true,
	usermcp.ToolClickUpFix:         true,
	usermcp.ToolErrorInvestigate:   true,
	usermcp.ToolErrorFix:           true,
	usermcp.ToolPRAddressCI:        true,
	usermcp.ToolPRAddressReview:    true,
	usermcp.ToolPRFixFindings:      true,
	usermcp.ToolPRAgentReview:      true,
	usermcp.ToolPRResolveConflicts: true,
	usermcp.ToolCommitReview:       true,
}

// errFor returns why caps do not cover the need, or nil. It names the grant so
// the person can ask for it.
func (n projectAgentNeed) errFor(cred agentauth.Cred, caps config.Capabilities) error {
	switch {
	case cred.Caps.ProjectAgentReadOnly && n != readsOnly:
		return errors.New("this turn only reports on sessions that ended, so it can read but not change anything: suggest what to do instead")
	case caps.AsksOnly() && n != readsOnly && n != opensCase && n != writesPeople:
		return errors.New("your role on this project is for questions: here it can read, open a case, and write to colleagues, but not start or change anything else")
	case n == needsMerge && !caps.Merge:
		return errors.New("your role on this project does not include the merge capability")
	case n == needsGitHubWrites && !caps.GithubWrites:
		return errors.New("your role on this project does not include GitHub writes")
	}
	return nil
}

// projectAgentPrincipal is the person in the chat, with the role and access they
// hold now rather than when the turn started. The principal it returns names the
// actor even on refusal, so the refusal can be audited.
func (s *Server) projectAgentPrincipal(cred agentauth.Cred) (userMCPPrincipal, error) {
	p := userMCPPrincipal{ActorID: strings.TrimSpace(cred.ActorID), Source: projectAgentSource}
	if !cred.Caps.ProjectAgent || p.ActorID == "" {
		return p, errUserMCPForbidden
	}
	if !s.cfg.FeatureProjectAgent() {
		return p, errors.New("the project agent is not enabled")
	}
	role, ok := s.cfg.ResolveWebRoleForConfig(p.ActorID)
	if !ok || !s.cfg.CanAccessProject(cred.Project, p.ActorID, role) {
		return p, errUserMCPForbidden
	}
	p.Role = role
	p.DisplayName, _ = s.loginTokenProfile(p.ActorID)
	return p, nil
}

// ProjectAgentTools lists what the person in the chat may do now. Hiding a tool
// is not authorization: ProjectAgentCall checks everything again.
func (s *Server) ProjectAgentTools(cred agentauth.Cred) ([]agentmcp.ToolDef, error) {
	p, err := s.projectAgentPrincipal(cred)
	if err != nil {
		return nil, err
	}
	caps := s.cfg.ResolveCapabilities(cred.Project, p.ActorID)
	var out []agentmcp.ToolDef
	for _, d := range usermcp.ToolsFor(s.userMCPGates(p)) {
		need, ok := projectAgentTools[d.Name]
		if !ok || need.errFor(cred, caps) != nil || strings.HasPrefix(d.Name, "memory_") && !s.cfg.ProjectMemoryEnabled(cred.Project) {
			continue
		}
		out = append(out, agentmcp.ToolDef{
			Name:        d.Name,
			Description: d.Description,
			InputSchema: withChatFilesArg(d.Name, withoutProjectArg(d.InputSchema)),
		})
	}
	out = append(out, chatFileTool())
	return append(out, nextStepTools(cred, caps, out)...), nil
}

// withoutProjectArg drops the project argument: a chat has exactly one. It also
// drops uploads: a chat has no shell to send a file with, and passes on its own files
// instead (withChatFilesArg).
func withoutProjectArg(schema map[string]any) map[string]any {
	out := maps.Clone(schema)
	if props, ok := out["properties"].(map[string]any); ok {
		props = maps.Clone(props)
		delete(props, "project")
		delete(props, "uploads")
		out["properties"] = props
	}
	if req, ok := out["required"].([]string); ok {
		out["required"] = slices.DeleteFunc(slices.Clone(req), func(k string) bool { return k == "project" })
	}
	return out
}

// ProjectAgentCall runs one tool as the person in the chat, on the chat's project.
func (s *Server) ProjectAgentCall(ctx context.Context, cred agentauth.Cred, name string, args map[string]any) (any, error) {
	return s.projectAgentCall(ctx, cred, "", name, args)
}

// projectAgentCall is ProjectAgentCall for a turn of the chat, or with via for a step
// that was written down before (next_steps.go).
func (s *Server) projectAgentCall(ctx context.Context, cred agentauth.Cred, via, name string, args map[string]any) (any, error) {
	p, err := s.projectAgentPrincipal(cred)
	p.via = via
	deny := func(reason string, err error) (any, error) {
		s.auditUserP(p, audit.ActionAccessDeny, err, map[string]any{
			"tool": name, "project": cred.Project, "reason": reason,
		})
		return nil, err
	}
	if err != nil {
		return deny("forbidden", err)
	}
	need, ok := projectAgentTools[name]
	if isNextStepTool(name) && via == "" {
		return s.nextStepCall(p, cred, name, args)
	}
	if name == toolChatFileRead && via == "" {
		return s.chatFileRead(cred, args)
	}
	if !ok {
		return deny("not_offered", fmt.Errorf("the project agent has no tool %q", name))
	}
	if err := need.errFor(cred, s.cfg.ResolveCapabilities(cred.Project, p.ActorID)); err != nil {
		return deny("capability", err)
	}
	// Refused rather than replaced: acting on this project when another one was
	// named would be the wrong issue, pull request, or deploy.
	if other := strings.TrimSpace(argString(args, "project")); other != "" && !strings.EqualFold(other, cred.Project) {
		return deny("other_project", fmt.Errorf("this agent works on project %q only", cred.Project))
	}
	if args = maps.Clone(args); args == nil {
		args = map[string]any{}
	}
	args["project"] = cred.Project
	delete(args, "uploads") // not offered
	files, err := chatFileIDs(args)
	if err == nil && len(files) > 0 && (!takesChatFiles[name] || via != "") {
		err = fmt.Errorf("%s cannot take files along", name)
	}
	if err != nil {
		return nil, err
	}
	p.chatID, p.chatFiles = cred.ThreadID, files
	if err := s.projectAgentScope(p, cred.Project, name, args); err != nil {
		return deny("scope", err)
	}
	if name == usermcp.ToolMessageSend || name == usermcp.ToolHandOverOffer {
		giveBack, err := s.bot.TakeAgentMessage(cred)
		if err != nil {
			return deny("limit", err)
		}
		out, err := s.callUserMCPToolOnce(ctx, p, name, args)
		if err != nil {
			giveBack()
		}
		return out, err
	}
	if !projectAgentStarts[name] {
		out, err := s.callUserMCPToolOnce(ctx, p, name, args)
		if err == nil {
			s.followForChat(cred.ThreadID, name, args, out)
		}
		return out, err
	}
	var out any
	s.bot.LinkProjectAgentTask(cred.ThreadID, func() string {
		out, err = s.callUserMCPToolOnce(ctx, p, name, args)
		res, _ := out.(map[string]any)
		return argString(res, "sessionId")
	})
	return out, err
}

// followForChat has the chat hear how the merge or deploy that it started ends.
func (s *Server) followForChat(chatID, name string, args map[string]any, out any) {
	switch name {
	case usermcp.ToolPRMerge:
		s.bot.FollowMerge(argString(args, "owner"), argString(args, "repo"), userMCPPRInt(args, "number"), chatID)
	case usermcp.ToolDeployTrigger, usermcp.ToolDeployRedeploy:
		res, _ := out.(map[string]any)
		started := []map[string]any{res}
		if runs, ok := res["runs"].([]map[string]any); ok {
			started = runs // several services at once
		}
		for _, r := range started {
			id := argString(r, "id")
			if id == "" {
				continue
			}
			s.deployChats.Store(id, chatID)
			if run, ok, err := s.deploys.Store().Get(id); err == nil && ok && run.Status.Terminal() {
				s.tellDeployAsker(run) // it ended before this
			}
		}
	}
}

func (s *Server) tellDeployAsker(run deploy.Run) {
	v, ok := s.deployChats.LoadAndDelete(run.ID)
	chatID, _ := v.(string)
	if !ok || run.Status != deploy.StatusSucceeded && run.Status != deploy.StatusFailed {
		return // a person stopped it, or a restart did
	}
	text := fmt.Sprintf("%s to %s at %s: %s", run.Service, run.Env, run.ShortSHA, run.Status)
	s.bot.TellAgentChat(chatID, fmt.Sprintf("Deploy %s of %s", run.ID, text),
		fmt.Sprintf("[Deploy](/projects/%s/deploys/%s) of %s", url.PathEscape(run.Project), url.PathEscape(run.ID), text))
}

// projectAgentScope keeps references that do not carry a project — session ids
// and case keys — inside the chat's project. The person may see more than that,
// but this chat may not. Private units are refused even when they are the
// person's own: the agent must not drive its own chat.
func (s *Server) projectAgentScope(p userMCPPrincipal, project, name string, args map[string]any) error {
	for _, key := range []string{"sessionId", "threadId"} {
		id := strings.TrimSpace(argString(args, key))
		if id == "" {
			continue
		}
		ent, owner, err := s.userMCPLoadVisibleSession(p, id)
		if err != nil {
			return err
		}
		if !strings.EqualFold(owner, project) || ent.OwnerOnly() {
			return errUserMCPNotFound
		}
	}
	if id := strings.TrimSpace(argString(args, "conversationId")); id != "" {
		if c, err := s.bot.Conversation(id, p.ActorID); err != nil || !strings.EqualFold(c.Project, project) {
			return errUserMCPNotFound
		}
	}
	ref := ""
	switch name {
	case usermcp.ToolMessageSend:
		ref = argString(args, "caseKey")
	case usermcp.ToolCaseGet:
		ref = argString(args, "key")
	case usermcp.ToolSearch:
		ref = argString(args, "q") // an exact case key opens that case
	}
	if key := sessionstore.NormalizeCaseKey(ref); key != "" {
		if _, ent, ok := s.bot.FindCaseByKey(key); ok && !strings.EqualFold(ent.Project, project) {
			return errUserMCPNotFound
		}
	}
	return nil
}
