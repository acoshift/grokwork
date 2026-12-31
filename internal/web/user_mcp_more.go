package web

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/acoshift/grokwork/internal/config"
	"github.com/acoshift/grokwork/internal/spend"
	"github.com/acoshift/grokwork/internal/usermcp"
)

// userMCPSpendSessionCap bounds the session rows of spend_get. They come
// costliest first, and the reply goes into a model's context.
const userMCPSpendSessionCap = 20

func (s *Server) callUserMCPMore(_ context.Context, p userMCPPrincipal, name string, args map[string]any) (any, error) {
	switch name {
	case usermcp.ToolModelsList:
		return s.userMCPModelsList(p, args)
	case usermcp.ToolInboxRead:
		return s.userMCPInboxRead(p, args)
	case usermcp.ToolIssuesBulkFix:
		return s.userMCPIssuesBulkFix(p, args)
	case usermcp.ToolSpendGet:
		return s.userMCPSpendGet(p, args)
	case usermcp.ToolDeploysBoard:
		return s.userMCPDeploysBoard(p, args)
	case usermcp.ToolProjectAgentNew:
		return s.userMCPProjectAgentNew(p, args)
	default:
		return nil, fmt.Errorf("unknown tool %q", name)
	}
}

func (s *Server) userMCPModelsList(p userMCPPrincipal, args map[string]any) (any, error) {
	project := strings.TrimSpace(argString(args, "project"))
	if err := s.userMCPBrowseEnsureProject(p, project); err != nil {
		return nil, err
	}
	out := s.userModelsJSON(p, project)
	reason := ""
	switch {
	case !config.RoleAtLeast(p.Role, config.WebRoleMember):
		reason = "your web role cannot start sessions"
	case !s.cfg.FeatureStartSessions():
		reason = "starting sessions is turned off on this server"
	case !s.cfg.ResolveCapabilities(project, p.ActorID).CanShip():
		reason = "your role on this project does not include choosing a model: leave model out to use the default"
	}
	out["canChoose"] = reason == ""
	if reason != "" {
		// The picker is empty here, and its blank defaults would read as unset.
		delete(out, "defaults")
	} else if groups, _ := out["groups"].([]map[string]any); len(groups) == 0 {
		reason = "every model is disabled on this server"
	}
	if reason != "" {
		out["reason"] = reason
	}
	return out, nil
}

func (s *Server) userMCPInboxRead(p userMCPPrincipal, args map[string]any) (any, error) {
	all, _ := opsArgBool(args, "all")
	seq, hasSeq := opsArgInt64(args, "seq")
	if all == hasSeq {
		return nil, errors.New("give exactly one of seq or all")
	}
	if s.bot == nil || s.bot.Inbox() == nil {
		return nil, errUserMCPNotFound
	}
	if !all {
		// The store ignores a seq it does not have, which would read as success.
		list, err := s.userMCPInboxList(p)
		if err != nil {
			return nil, err
		}
		items, _ := list["items"].([]map[string]any)
		if !slices.ContainsFunc(items, func(it map[string]any) bool { return it["seq"] == seq }) {
			return nil, fmt.Errorf("no inbox item with seq %d", seq)
		}
	}
	err := s.userInboxMarkRead(p, seq, all)
	s.auditUserP(p, "inbox.read", err, nil)
	if err != nil {
		return nil, errors.New("could not update your inbox")
	}
	return map[string]any{"ok": true}, nil
}

func (s *Server) userMCPSpendGet(p userMCPPrincipal, args map[string]any) (any, error) {
	project := strings.TrimSpace(argString(args, "project"))
	if project != "" {
		if err := s.userMCPBrowseEnsureProject(p, project); err != nil {
			return nil, err
		}
	}
	rep, err := s.userSpendReport(p, project, "")
	if err != nil {
		return nil, errors.New("spend rollup failed")
	}
	sessions := len(rep.BySession)
	rep.BySession = rep.BySession[:min(sessions, userMCPSpendSessionCap)]
	out := spendReportJSON(rep)
	markSpendCost(out["total"].(map[string]any), rep.Total)
	for key, rows := range map[string][]spend.Row{
		"byProject": rep.ByProject, "byActor": rep.ByActor, "bySession": rep.BySession, "byMonth": rep.ByMonth,
	} {
		for i, row := range out[key].([]map[string]any) {
			markSpendCost(row, rows[i])
		}
	}
	// False when no turn has a rate at all, which reads as a complete figure.
	// The total's cost says it instead.
	delete(out, "partial")
	out["sessionCount"] = sessions
	if project != "" {
		if err := s.addSpendLimitJSON(out, project); err != nil {
			return nil, errors.New("spend rollup failed")
		}
	}
	return out, nil
}

// markSpendCost says what a row's dollars mean. Without any rate there is no
// figure, so the zero is left out: it would read as free.
func markSpendCost(out map[string]any, r spend.Row) {
	switch {
	case r.Partial():
		out["cost"] = "at_least"
	case r.Unpriced > 0:
		out["cost"] = "unknown"
		delete(out, "dollars")
	default:
		out["cost"] = "exact"
	}
}

func (s *Server) userMCPDeploysBoard(p userMCPPrincipal, args map[string]any) (any, error) {
	project := strings.TrimSpace(argString(args, "project"))
	if project != "" {
		if err := s.userMCPBrowseEnsureProject(p, project); err != nil {
			return nil, err
		}
	}
	out, err := s.userDeploysBoard(p, project)
	if err != nil {
		return nil, errors.New("deploy board failed")
	}
	return out, nil
}

func (s *Server) userMCPProjectAgentNew(p userMCPPrincipal, args map[string]any) (any, error) {
	project := strings.TrimSpace(argString(args, "project"))
	if err := s.userMCPBrowseEnsureProject(p, project); err != nil {
		return nil, err
	}
	chatID, err := s.userProjectAgentReset(p, project)
	if err != nil {
		return nil, err
	}
	if chatID == "" {
		return map[string]any{
			"ok": true, "started": false,
			"message": "you have no chat with this project's agent yet, so there was nothing to reset: " + usermcp.ToolProjectAgentSend + " starts one",
		}, nil
	}
	return map[string]any{"ok": true, "started": true, "sessionId": chatID, "url": s.sessionPublicURL(chatID)}, nil
}
