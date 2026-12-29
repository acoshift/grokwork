package web

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/acoshift/grokwork/internal/audit"
	"github.com/acoshift/grokwork/internal/bot"
	"github.com/acoshift/grokwork/internal/config"
	"github.com/acoshift/grokwork/internal/sessionstore"
	"github.com/acoshift/grokwork/internal/usermcp"
)

// callUserMCPSessionGit handles the session tools that mirror Discord's thread
// commands.
func (s *Server) callUserMCPSessionGit(ctx context.Context, p userMCPPrincipal, name string, args map[string]any) (any, error) {
	var (
		action string
		ship   bool // a member who may ship may use it on a session of someone else
		run    func(id string, ent sessionstore.Entry, detail map[string]any) (map[string]any, error)
	)
	actor := bot.Actor{ID: p.ActorID, DisplayName: p.DisplayName}
	switch name {
	case usermcp.ToolSessionHandOff:
		action = audit.ActionSessionHandOff
		run = func(id string, ent sessionstore.Entry, detail map[string]any) (map[string]any, error) {
			to, err := s.handOffTarget(ent.Project, argString(args, "to"))
			if err != nil {
				return nil, err
			}
			detail["toId"] = to.ID
			if err := s.bot.HandOffSession(id, actor, to); err != nil {
				return nil, err
			}
			return map[string]any{"ownerId": to.ID, "ownerName": to.DisplayName}, nil
		}
	case usermcp.ToolSessionCheckpoint:
		action, ship = audit.ActionGitCheckpoint, true
		run = func(id string, _ sessionstore.Entry, detail map[string]any) (map[string]any, error) {
			cp, err := s.bot.CheckpointSession(id, actor, argString(args, "label"))
			if err != nil {
				return nil, err
			}
			detail["checkpointId"], detail["sha"] = cp.ID, shortSHA(cp.SHA)
			return map[string]any{"checkpoint": checkpointJSON(cp)}, nil
		}
	case usermcp.ToolSessionRestore:
		action, ship = audit.ActionGitCheckpointRestore, true
		run = func(id string, ent sessionstore.Entry, detail map[string]any) (map[string]any, error) {
			force, _ := opsArgBool(args, "force")
			detail["force"] = force
			cp, err := s.bot.RestoreSession(id, strings.TrimSpace(argString(args, "checkpointId")), force)
			if cp.ID != "" {
				detail["checkpointId"], detail["sha"] = cp.ID, shortSHA(cp.SHA)
			}
			if err != nil {
				return nil, err
			}
			out := map[string]any{"checkpoint": checkpointJSON(cp)}
			if names := bot.CheckpointUnchanged(ent, cp); len(names) > 0 {
				out["unchangedRepos"] = names // opened after the checkpoint
			}
			return out, nil
		}
	case usermcp.ToolSessionSync:
		action, ship = audit.ActionGitSync, true
		run = func(id string, _ sessionstore.Entry, detail map[string]any) (map[string]any, error) {
			res, err := s.bot.SyncSession(ctx, id)
			detail["base"], detail["head"], detail["conflicts"] = res.Base, shortSHA(res.Head), len(res.Conflicts)
			if err != nil {
				return nil, err
			}
			out := map[string]any{"base": res.Base, "head": res.Head, "conflict": len(res.Conflicts) > 0}
			if len(res.Conflicts) > 0 {
				out["ok"], out["files"] = false, res.Conflicts
				out["next"] = "Nothing was changed. Ask the session to merge origin/" + res.Base + " and resolve these files, with session_continue and intent fix."
			}
			return out, nil
		}
	case usermcp.ToolSessionVerify:
		action, ship = audit.ActionVerifyRun, true
		run = func(id string, ent sessionstore.Entry, _ map[string]any) (map[string]any, error) {
			names, err := s.bot.StartVerify(id, argString(args, "name"), p.ActorID, func(names []string, err error) {
				s.auditUserP(p, audit.ActionVerifyRun, err, map[string]any{"threadId": id, "project": ent.Project, "names": names})
			})
			if err != nil {
				return nil, err
			}
			return map[string]any{"started": names}, nil
		}
	case usermcp.ToolSessionIssueLink:
		action = audit.ActionSessionIssueLink
		run = func(id string, _ sessionstore.Entry, detail map[string]any) (map[string]any, error) {
			linked, err := s.bot.LinkIssue(id, argString(args, "ref"))
			if err != nil {
				return nil, err
			}
			rows, refs := []map[string]any{}, []string{}
			for _, iss := range linked {
				refs = append(refs, iss.DisplayRef())
				rows = append(rows, map[string]any{"ref": iss.DisplayRef(), "keyword": iss.EffectiveKeyword(), "title": iss.Title, "url": iss.URL})
			}
			detail["refs"] = refs
			return map[string]any{"linked": rows}, nil
		}
	case usermcp.ToolSessionIssueUnlink:
		action = audit.ActionSessionIssueUnlink
		run = func(id string, _ sessionstore.Entry, detail map[string]any) (map[string]any, error) {
			ref, err := s.bot.UnlinkIssue(id, argString(args, "ref"))
			if err != nil {
				return nil, err
			}
			detail["ref"] = ref
			return map[string]any{"unlinked": ref}, nil
		}
	default:
		return nil, fmt.Errorf("unknown tool %q", name)
	}

	id := strings.TrimSpace(argString(args, "sessionId"))
	ent, project, err := s.userMCPLoadVisibleSession(p, id)
	if err != nil {
		return nil, err
	}
	detail := map[string]any{"threadId": id, "project": project}
	if !canControlSessionActor(p.ActorID, p.Role, ent) && !(ship && s.cfg.ResolveCapabilities(project, p.ActorID).CanShip()) {
		s.auditUserP(p, action, errControlForbidden, detail)
		return nil, errControlForbidden
	}
	out, err := run(id, ent, detail)
	if name != usermcp.ToolSessionVerify || err != nil { // a verify that started is audited when it ends
		s.auditUserP(p, action, err, detail)
	}
	if err != nil {
		return nil, errors.New(audit.ScrubPaths(err.Error()))
	}
	out["sessionId"] = id
	if _, set := out["ok"]; !set {
		out["ok"] = true
	}
	return out, nil
}

func checkpointJSON(cp sessionstore.CheckpointMeta) map[string]any {
	return map[string]any{"id": cp.ID, "sha": cp.SHA, "label": cp.Label, "createdAt": cp.CreatedAt}
}

// handOffTarget finds the person to by account id, among those who may work on
// the project. The refusal lists them: a member has no other way to look them up.
func (s *Server) handOffTarget(project, to string) (bot.Actor, error) {
	to = strings.TrimSpace(to)
	if to != "" {
		if s.identity != nil {
			to = s.identity.Canonical(to)
		}
		role, _ := s.cfg.ResolveWebRoleForConfig(to)
		if config.RoleAtLeast(role, config.WebRoleMember) && s.cfg.CanAccessProject(project, to, role) {
			return bot.Actor{ID: to, DisplayName: s.displayNameFor(to)}, nil
		}
	}
	var people []string
	for _, id := range s.cfg.ProjectActorIDs(project) {
		if name := s.displayNameFor(id); name != "" && name != id {
			id += " (" + name + ")"
		}
		people = append(people, id)
	}
	return bot.Actor{}, fmt.Errorf("to must be the account id of a member of this project: %s", strings.Join(people, ", "))
}
