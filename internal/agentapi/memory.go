package agentapi

import (
	"errors"

	"github.com/acoshift/grokwork/internal/agentauth"
	"github.com/acoshift/grokwork/internal/audit"
	"github.com/acoshift/grokwork/internal/projmemory"
)

func (s *Service) memoryCred(token string, allowed func(agentauth.Caps) bool) (agentauth.Cred, error) {
	cred, err := s.verify(token)
	switch {
	case err != nil:
		return cred, err
	case !allowed(cred.Caps):
		return cred, errors.New("forbidden: this run may not do that with the project's notes")
	case s.Memory == nil || s.MemoryEnabled == nil || !s.MemoryEnabled(cred.Project):
		return cred, errors.New("notes are turned off for this project")
	}
	return cred, nil
}

func memoryRead(c agentauth.Caps) bool  { return c.MemoryRead }
func memoryWrite(c agentauth.Caps) bool { return c.MemoryWrite }

// MemoryList lists the project's notes without their bodies.
func (s *Service) MemoryList(token string) ([]projmemory.Note, error) {
	cred, err := s.memoryCred(token, memoryRead)
	if err != nil {
		return nil, err
	}
	return s.Memory.List(cred.Project)
}

// MemoryRead returns one note.
func (s *Service) MemoryRead(token, name string) (projmemory.Note, error) {
	cred, err := s.memoryCred(token, memoryRead)
	if err != nil {
		return projmemory.Note{}, err
	}
	n, err := s.Memory.Get(cred.Project, name)
	if err == nil {
		s.Memory.NoteRead(cred.Project, n)
	}
	return n, err
}

// MemoryWrite creates a note (revision 0) or replaces the one at revision.
func (s *Service) MemoryWrite(token, name, description, body string, revision int64) (projmemory.Note, error) {
	cred, err := s.memoryCred(token, memoryWrite)
	var n projmemory.Note
	if err == nil {
		n, err = s.Memory.Write(cred.Project, name, description, body, revision, memoryBy(cred))
	}
	s.auditMemory(cred, audit.ActionAgentMemoryWrite, name, n, err)
	// The agent just sent the body.
	n.Body = ""
	return n, err
}

// MemoryDelete moves a note to the trash, where a person can restore it.
func (s *Service) MemoryDelete(token, name string, revision int64) error {
	cred, err := s.memoryCred(token, memoryWrite)
	var n projmemory.Note
	if err == nil {
		n, err = s.Memory.Delete(cred.Project, name, revision, memoryBy(cred))
	}
	s.auditMemory(cred, audit.ActionAgentMemoryDelete, name, n, err)
	return err
}

func memoryBy(cred agentauth.Cred) projmemory.By {
	return projmemory.By{ActorID: cred.ActorID, SessionID: cred.ThreadID}
}

func (s *Service) auditMemory(cred agentauth.Cred, action, name string, n projmemory.Note, err error) {
	if cred.ID == "" {
		return // no valid token, so nobody to name
	}
	s.deny(cred, action, err, projmemory.AuditDetail(name, n))
}
