package projmemory

import (
	"encoding/json/v2"
	"log"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/acoshift/grokwork/internal/atomicfile"
)

// Reads is how often agents have opened a note.
type Reads struct {
	Count  int       `json:"count"`
	LastAt time.Time `json:"lastAt"`
	// Created tells this note from an older one that had the same name.
	Created time.Time `json:"created"`
}

// readsFile is beside the notes and not in them: a read must not touch a revision that
// somebody may be editing, and a damaged count must not cost a note.
type readsFile struct {
	Project string           `json:"project"`
	Since   time.Time        `json:"since"`
	Notes   map[string]Reads `json:"notes"`
}

// NoteRead counts that an agent opened n. What goes wrong is logged: the agent has
// its note.
func (s *Store) NoteRead(project string, n Note) {
	s.readsMu.Lock()
	defer s.readsMu.Unlock()
	project = strings.TrimSpace(project)
	now := s.now().UTC()
	f := s.loadReads(project)
	if f.Since.IsZero() {
		f.Since = now
	}
	r := f.Notes[n.Name]
	if !r.Created.Equal(n.CreatedAt) {
		r = Reads{Created: n.CreatedAt}
	}
	r.Count++
	r.LastAt = now
	f.Notes[n.Name] = r
	err := s.saveReads(project, f)
	if err != nil {
		log.Printf("warn: project memory project=%s: count a read: %v", project, err)
	}
}

// Reads returns the counts by name for notes, and when counting began. That time is
// zero while no agent has opened a note, and then nothing is known.
func (s *Store) Reads(project string, notes []Note) (map[string]Reads, time.Time) {
	s.readsMu.Lock()
	defer s.readsMu.Unlock()
	f := s.loadReads(strings.TrimSpace(project))
	out := map[string]Reads{}
	for _, n := range notes {
		if r, ok := f.Notes[n.Name]; ok && r.Created.Equal(n.CreatedAt) {
			out[n.Name] = r
		}
	}
	return out, f.Since
}

func (s *Store) readsPath(project string) (string, error) {
	p, err := s.path(project)
	if err != nil {
		return "", err
	}
	return filepath.Join(s.root, "reads", filepath.Base(p)), nil
}

// loadReads starts at zero when the file is missing or damaged.
func (s *Store) loadReads(project string) readsFile {
	f := readsFile{}
	if p, err := s.readsPath(project); err == nil {
		if raw, err := os.ReadFile(p); err == nil && (json.Unmarshal(raw, &f) != nil || f.Project != project) {
			f = readsFile{}
		}
	}
	f.Project = project
	if f.Notes == nil {
		f.Notes = map[string]Reads{}
	}
	return f
}

func (s *Store) saveReads(project string, f readsFile) error {
	p, err := s.readsPath(project)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		return err
	}
	raw, err := json.Marshal(f)
	if err != nil {
		return err
	}
	return atomicfile.Write(p, raw, 0o600)
}

// dropReads forgets the counts of a project that was removed.
func (s *Store) dropReads(project string) {
	s.readsMu.Lock()
	defer s.readsMu.Unlock()
	if p, err := s.readsPath(project); err == nil {
		_ = os.Remove(p)
	}
}
