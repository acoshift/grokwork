package web

import (
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/acoshift/grokwork/internal/audit"
	"github.com/acoshift/grokwork/internal/bot"
	"github.com/acoshift/grokwork/internal/config"
	"github.com/acoshift/grokwork/internal/projmemory"
)

// Suggested notes are for people. There is no MCP tool for them on purpose: an agent
// that could keep one would decide what every later agent believes.

func (s *Server) userAPISuggestedNotes(w http.ResponseWriter, r *http.Request, p userMCPPrincipal) {
	project, mem, err := s.userMCPMemory(p, r.PathValue("project"))
	if err != nil {
		s.writeUserAPIResult(w, err, nil)
		return
	}
	got, err := mem.Suggested(project)
	if err != nil {
		s.writeUserAPIResult(w, err, nil)
		return
	}
	rows := make([]map[string]any, len(got.Waiting))
	for i, x := range got.Waiting {
		sessions := []map[string]any{}
		for _, id := range x.Sessions {
			if e, ok := s.sessions.Get(id); ok && e.Project == project && !e.OwnerOnly() {
				sessions = append(sessions, map[string]any{"sessionId": id, "goal": strings.TrimSpace(e.Goal)})
			}
		}
		rows[i] = map[string]any{"id": x.ID, "name": x.Name, "description": x.Description, "body": x.Body, "sessions": sessions}
	}
	out := map[string]any{
		"project": project, "suggestions": rows, "running": s.bot.SuggestingNotes(project),
		"unread": s.bot.UnreadForNotes(project, got.Read), "error": got.Error,
	}
	if !got.At.IsZero() {
		out["at"] = got.At.Format(time.RFC3339)
	}
	s.writeUserAPIResult(w, nil, out)
}

type suggestedNotesChange func(r *http.Request, p userMCPPrincipal, project string, mem *projmemory.Store, args map[string]any) (map[string]any, error)

// userAPISuggestedNotesChange has the gates of a run that can ship: a note steers those.
func (s *Server) userAPISuggestedNotesChange(change suggestedNotesChange) userAPIHandler {
	return func(w http.ResponseWriter, r *http.Request, p userMCPPrincipal) {
		args, ok := s.userAPIBody(w, r)
		if !ok {
			return
		}
		name := r.PathValue("project")
		deny := func(err error, reason string) {
			s.auditUserP(p, audit.ActionAccessDeny, err, map[string]any{"reason": reason, "project": name})
			s.writeUserAPIResult(w, err, nil)
		}
		if !s.cfg.FeatureStartSessions() {
			deny(errUserMCPNotFound, "feature_off")
			return
		}
		if !config.RoleAtLeast(p.Role, config.WebRoleMember) {
			deny(errUserMCPForbidden, "forbidden")
			return
		}
		project, mem, err := s.userMCPMemory(p, name)
		if err != nil {
			s.writeUserAPIResult(w, err, nil)
			return
		}
		if !s.cfg.ResolveCapabilities(project, p.ActorID).CanShip() {
			deny(errUserMCPForbidden, "forbidden")
			return
		}
		out, err := change(r, p, project, mem, args)
		s.writeUserAPIResult(w, err, out)
	}
}

func (s *Server) suggestNotes(_ *http.Request, p userMCPPrincipal, project string, _ *projmemory.Store, args map[string]any) (map[string]any, error) {
	model := strings.TrimSpace(argString(args, "model"))
	err := errors.New("notes are turned off for this project")
	if s.cfg.ProjectMemoryEnabled(project) {
		if err = s.checkStartRateActor(p.ActorID); err == nil {
			err = s.bot.SuggestNotes(project, bot.Actor{ID: p.ActorID, DisplayName: p.DisplayName}, model)
		}
	}
	s.auditUserP(p, audit.ActionMemorySuggest, err, map[string]any{"project": project, "model": model})
	return map[string]any{"ok": err == nil}, err
}

func (s *Server) keepSuggestedNote(r *http.Request, p userMCPPrincipal, project string, mem *projmemory.Store, args map[string]any) (map[string]any, error) {
	name := argString(args, "name")
	n, err := mem.Keep(project, r.PathValue("id"), name, argString(args, "description"), argString(args, "body"), projmemory.By{ActorID: p.ActorID})
	detail := projmemory.AuditDetail(name, n)
	detail["project"], detail["suggested"] = project, true
	s.auditUserP(p, audit.ActionMemoryWrite, err, detail)
	return map[string]any{"ok": err == nil, "name": n.Name}, err
}

func (s *Server) rejectSuggestedNote(r *http.Request, p userMCPPrincipal, project string, mem *projmemory.Store, _ map[string]any) (map[string]any, error) {
	err := mem.Reject(project, r.PathValue("id"))
	s.auditUserP(p, audit.ActionMemoryReject, err, map[string]any{"project": project})
	return map[string]any{"ok": err == nil}, err
}
