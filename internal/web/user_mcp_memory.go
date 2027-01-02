package web

import (
	"errors"
	"net/http"
	"time"

	"github.com/acoshift/grokwork/internal/audit"
	"github.com/acoshift/grokwork/internal/projmemory"
	"github.com/acoshift/grokwork/internal/usermcp"
)

// Project notes: what agents keep for later sessions (internal/projmemory).
// Anyone on the project reads them. Changing one steers runs that can ship, so it
// takes the same capability as starting such a run.

// userMCPMemory resolves the project and the store for one call.
func (s *Server) userMCPMemory(p userMCPPrincipal, name string) (string, *projmemory.Store, error) {
	project, err := s.userMCPOpsProject(p, name)
	if err != nil {
		return "", nil, err
	}
	mem := s.bot.Memory()
	if mem == nil {
		return "", nil, errors.New("project notes are unavailable on this server")
	}
	// Off hides the notes from agents. A person still manages them on the page.
	agent := p.isAgent()
	if agent && !s.cfg.ProjectMemoryEnabled(project) {
		return "", nil, errors.New("notes are turned off for this project")
	}
	return project, mem, nil
}

// changeMemory runs one change and records it, refusals included.
func (s *Server) changeMemory(p userMCPPrincipal, project, name, action string, change func(mem *projmemory.Store, project string, by projmemory.By) (projmemory.Note, error)) (map[string]any, error) {
	project, mem, err := s.userMCPMemory(p, project)
	if err != nil {
		return nil, err
	}
	var n projmemory.Note
	if s.cfg.ResolveCapabilities(project, p.ActorID).CanShip() {
		n, err = change(mem, project, projmemory.By{ActorID: p.ActorID})
	} else {
		err = errUserMCPForbidden
	}
	detail := projmemory.AuditDetail(name, n)
	detail["project"] = project
	s.auditUserP(p, action, err, detail)
	if err != nil {
		return nil, err
	}
	return map[string]any{"ok": true, "project": project, "name": n.Name, "revision": n.Revision}, nil
}

func (s *Server) userMCPMemoryList(p userMCPPrincipal, args map[string]any) (map[string]any, error) {
	project, mem, err := s.userMCPMemory(p, argString(args, "project"))
	if err != nil {
		return nil, err
	}
	list := mem.List
	if trash, _ := opsArgBool(args, "trash"); trash {
		list = mem.ListTrash
	}
	notes, err := list(project)
	if err != nil {
		return nil, err
	}
	reads, since := mem.Reads(project, notes)
	rows := make([]map[string]any, len(notes))
	for i, n := range notes {
		rows[i] = s.memoryRow(n)
		addMemoryReads(rows[i], reads[n.Name], since)
	}
	out := map[string]any{
		"project": project, "notes": rows, "limit": projmemory.MaxNotes,
		"enabled": s.cfg.ProjectMemoryEnabled(project),
	}
	if !since.IsZero() {
		out["readsSince"] = since
	}
	return out, nil
}

// addMemoryReads says how often agents opened a note. Nothing is counted from before
// since, so without it the number is left out.
func addMemoryReads(row map[string]any, r projmemory.Reads, since time.Time) {
	if since.IsZero() {
		return
	}
	row["reads"] = r.Count
	if r.Count > 0 {
		row["lastReadAt"] = r.LastAt
	}
}

func (s *Server) userMCPMemoryRead(p userMCPPrincipal, args map[string]any) (map[string]any, error) {
	project, mem, err := s.userMCPMemory(p, argString(args, "project"))
	if err != nil {
		return nil, err
	}
	var n projmemory.Note
	if trash, _ := opsArgBool(args, "trash"); trash {
		revision, _ := opsArgInt64(args, "revision")
		n, err = mem.GetTrashed(project, argString(args, "name"), revision)
	} else {
		n, err = mem.Get(project, argString(args, "name"))
		if err == nil && p.isAgent() {
			mem.NoteRead(project, n)
		}
	}
	if err != nil {
		return nil, err
	}
	out := s.memoryRow(n)
	reads, since := mem.Reads(project, []projmemory.Note{n})
	addMemoryReads(out, reads[n.Name], since)
	out["project"], out["body"] = project, n.Body
	return out, nil
}

func (s *Server) userMCPMemoryWrite(p userMCPPrincipal, args map[string]any) (map[string]any, error) {
	name := argString(args, "name")
	revision, _ := opsArgInt64(args, "revision")
	description, body := argString(args, "description"), argString(args, "body")
	return s.changeMemory(p, argString(args, "project"), name, audit.ActionMemoryWrite, func(mem *projmemory.Store, project string, by projmemory.By) (projmemory.Note, error) {
		return mem.Write(project, name, description, body, revision, by)
	})
}

func (s *Server) userMCPMemoryDelete(p userMCPPrincipal, args map[string]any) (map[string]any, error) {
	name := argString(args, "name")
	revision, _ := opsArgInt64(args, "revision")
	return s.changeMemory(p, argString(args, "project"), name, audit.ActionMemoryDelete, func(mem *projmemory.Store, project string, by projmemory.By) (projmemory.Note, error) {
		return mem.Delete(project, name, revision, by)
	})
}

func (s *Server) userMCPMemoryRestore(p userMCPPrincipal, args map[string]any) (map[string]any, error) {
	name := argString(args, "name")
	revision, _ := opsArgInt64(args, "revision")
	return s.changeMemory(p, argString(args, "project"), name, audit.ActionMemoryRestore, func(mem *projmemory.Store, project string, by projmemory.By) (projmemory.Note, error) {
		return mem.Restore(project, name, revision, by)
	})
}

func (s *Server) memoryRow(n projmemory.Note) map[string]any {
	by := func(b projmemory.By) map[string]any {
		out := map[string]any{"actorId": b.ActorID}
		out["name"], _ = s.loginTokenProfile(b.ActorID)
		if b.SessionID != "" {
			out["sessionId"] = b.SessionID
		}
		return out
	}
	row := map[string]any{
		"name": n.Name, "description": n.Description, "revision": n.Revision,
		"createdAt": n.CreatedAt, "createdBy": by(n.CreatedBy),
		"updatedAt": n.UpdatedAt, "updatedBy": by(n.UpdatedBy),
	}
	if !n.DeletedAt.IsZero() {
		row["deletedAt"], row["deletedBy"] = n.DeletedAt, by(n.DeletedBy)
	}
	return row
}

func (s *Server) userAPIMemoryList(w http.ResponseWriter, r *http.Request, p userMCPPrincipal) {
	args := userAPIQueryArgs(r)
	args["project"] = r.PathValue("project")
	s.userAPICall(w, r, p, usermcp.ToolMemoryList, args)
}

func (s *Server) userAPIMemoryRead(w http.ResponseWriter, r *http.Request, p userMCPPrincipal) {
	args := userAPIQueryArgs(r)
	args["project"], args["name"] = r.PathValue("project"), r.PathValue("name")
	s.userAPICall(w, r, p, usermcp.ToolMemoryRead, args)
}

func (s *Server) userAPIMemoryChange(tool string) userAPIHandler {
	return func(w http.ResponseWriter, r *http.Request, p userMCPPrincipal) {
		args, ok := s.userAPIBody(w, r)
		if !ok {
			return
		}
		args["project"], args["name"] = r.PathValue("project"), r.PathValue("name")
		s.userAPICall(w, r, p, tool, args)
	}
}
