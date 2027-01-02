// Package projmemory keeps the notes agents leave for later sessions on the same
// project.
package projmemory

import (
	"cmp"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/acoshift/grokwork/internal/atomicfile"
)

const (
	MaxNameLen          = 64
	MaxDescriptionRunes = 160
	MaxBodyBytes        = 8 << 10
	MaxNotes            = 100
	MaxTrash            = 50
	TrashTTL            = 30 * 24 * time.Hour
)

// ErrNoNote means the project has no note with that name.
var ErrNoNote = errors.New("there is no note with that name")

// ConflictError refuses a change made against an old copy of a note.
type ConflictError struct {
	Name string
	// Revision is the note's revision now.
	Revision int64
}

func (e *ConflictError) Error() string {
	return fmt.Sprintf("note %q is at revision %d: read it, and send that revision with your change", e.Name, e.Revision)
}

// By is who made a change.
type By struct {
	ActorID string `json:"actorId,omitempty"`
	// SessionID is the session whose agent made it. Empty for a person's change.
	SessionID string `json:"sessionId,omitempty"`
}

// Note is one fact. A list leaves Body out.
type Note struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	Body        string `json:"body,omitempty"`
	// Revision comes from one counter per project, so a name that is deleted
	// and used again never repeats a revision someone may still hold.
	Revision  int64     `json:"revision"`
	CreatedAt time.Time `json:"createdAt"`
	CreatedBy By        `json:"createdBy"`
	UpdatedAt time.Time `json:"updatedAt"`
	UpdatedBy By        `json:"updatedBy"`
	DeletedAt time.Time `json:"deletedAt,omitzero"`
	DeletedBy By        `json:"deletedBy,omitzero"`
}

// file is one project's notes on disk.
type file struct {
	// Project guards against two names that a case-insensitive disk takes for one.
	Project string `json:"project"`
	Seq     int64  `json:"seq"`
	Notes   []Note `json:"notes"`
	Trash   []Note `json:"trash,omitempty"`

	Suggested Suggested `json:"suggested,omitzero"`
}

// Store holds one file per project under data/memory. A note, its revision, and
// the trash therefore change in one atomic write.
type Store struct {
	root string
	mu   sync.Mutex
	// readsMu is for the counts of reads only (reads.go), and is never held with mu.
	readsMu sync.Mutex
	rev     atomic.Int64
	now     func() time.Time
}

// New returns the store under dataDir/memory.
func New(dataDir string) (*Store, error) {
	root := filepath.Join(dataDir, "memory")
	if err := os.MkdirAll(root, 0o700); err != nil {
		return nil, err
	}
	s := &Store{root: root, now: time.Now}
	// A restart must not repeat a revision that an open page has seen.
	s.rev.Store(time.Now().UnixNano())
	return s, nil
}

// Rev moves on every change to any project's notes.
func (s *Store) Rev() int64 {
	if s == nil {
		return 0
	}
	return s.rev.Load()
}

// List returns the notes without their bodies, last changed first.
func (s *Store) List(project string) ([]Note, error) {
	return s.list(project, func(f *file) []Note { return f.Notes })
}

// ListTrash returns the deleted notes without their bodies, last deleted first.
func (s *Store) ListTrash(project string) ([]Note, error) {
	return s.list(project, func(f *file) []Note { return f.Trash })
}

func (s *Store) list(project string, pick func(*file) []Note) ([]Note, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	f, err := s.load(project)
	if err != nil {
		return nil, err
	}
	s.pruneTrash(f)
	out := pick(f)
	if out == nil {
		out = []Note{} // a JSON list, not null
	}
	for i := range out {
		out[i].Body = ""
	}
	slices.SortFunc(out, func(a, b Note) int { return cmp.Compare(b.Revision, a.Revision) })
	return out, nil
}

// Get returns one note.
func (s *Store) Get(project, name string) (Note, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	f, err := s.load(project)
	if err != nil {
		return Note{}, err
	}
	i := index(f.Notes, name)
	if i < 0 {
		return Note{}, ErrNoNote
	}
	return f.Notes[i], nil
}

// GetTrashed returns the deleted note with that revision.
func (s *Store) GetTrashed(project, name string, revision int64) (Note, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	f, err := s.load(project)
	if err != nil {
		return Note{}, err
	}
	s.pruneTrash(f)
	i := indexRevision(f.Trash, name, revision)
	if i < 0 {
		return Note{}, ErrNoNote
	}
	return f.Trash[i], nil
}

// Write creates a note when revision is 0, and otherwise replaces the note that
// has that revision.
func (s *Store) Write(project, name, description, body string, revision int64, by By) (Note, error) {
	name, description, body = trim(name), oneLine(description), trim(body)
	if err := check(name, description, body); err != nil {
		return Note{}, err
	}
	var out Note
	err := s.change(project, func(f *file, now time.Time) error {
		var err error
		out, err = f.write(name, description, body, revision, by, now)
		return err
	})
	return out, err
}

func trim(s string) string { return strings.TrimSpace(s) }

// check reports why a note cannot be saved. Its text must be trimmed already.
func check(name, description, body string) error {
	if err := validName(name); err != nil {
		return err
	}
	switch {
	case description == "":
		return errors.New("a note needs a description: one line that says what it is about")
	case utf8.RuneCountInString(description) > MaxDescriptionRunes:
		return fmt.Errorf("the description is longer than %d characters", MaxDescriptionRunes)
	case body == "":
		return errors.New("a note needs a body")
	case len(body) > MaxBodyBytes:
		return fmt.Errorf("the body is %d bytes, and the limit is %d: keep what a later session needs", len(body), MaxBodyBytes)
	case !utf8.ValidString(description) || !utf8.ValidString(body):
		return errors.New("the note is not valid UTF-8 text")
	case hasSecret(description) || hasSecret(body):
		return errors.New("the note looks like it holds a key or token: every later session would read it, so leave the secret out")
	}
	return nil
}

func (f *file) write(name, description, body string, revision int64, by By, now time.Time) (Note, error) {
	i := index(f.Notes, name)
	if i < 0 {
		if revision != 0 {
			return Note{}, ErrNoNote
		}
		if err := roomFor(f); err != nil {
			return Note{}, err
		}
		f.Notes = append(f.Notes, Note{Name: name, CreatedAt: now, CreatedBy: by})
		i = len(f.Notes) - 1
	} else if f.Notes[i].Revision != revision {
		return Note{}, &ConflictError{Name: name, Revision: f.Notes[i].Revision}
	}
	n := &f.Notes[i]
	n.Description, n.Body = description, body
	n.Revision, n.UpdatedAt, n.UpdatedBy = f.Seq, now, by
	return *n, nil
}

// Delete moves a note to the trash. The result carries the revision Restore takes.
func (s *Store) Delete(project, name string, revision int64, by By) (Note, error) {
	var out Note
	err := s.change(project, func(f *file, now time.Time) error {
		i := index(f.Notes, name)
		if i < 0 {
			return ErrNoNote
		}
		if f.Notes[i].Revision != revision {
			return &ConflictError{Name: name, Revision: f.Notes[i].Revision}
		}
		out = f.Notes[i]
		out.Revision, out.DeletedAt, out.DeletedBy = f.Seq, now, by
		f.Notes = slices.Delete(f.Notes, i, i+1)
		f.Trash = append(f.Trash, out)
		return nil
	})
	return out, err
}

// Restore brings back the deleted note with that revision.
func (s *Store) Restore(project, name string, revision int64, by By) (Note, error) {
	var out Note
	err := s.change(project, func(f *file, now time.Time) error {
		i := indexRevision(f.Trash, name, revision)
		if i < 0 {
			return ErrNoNote
		}
		if index(f.Notes, name) >= 0 {
			return fmt.Errorf("another note is named %q now: delete that one first", name)
		}
		if err := roomFor(f); err != nil {
			return err
		}
		out = f.Trash[i]
		out.DeletedAt, out.DeletedBy = time.Time{}, By{}
		out.Revision, out.UpdatedAt, out.UpdatedBy = f.Seq, now, by
		f.Trash = slices.Delete(f.Trash, i, i+1)
		f.Notes = append(f.Notes, out)
		return nil
	})
	return out, err
}

// Archive sets a removed project's notes aside, so a later project with the same
// name does not start with them.
func (s *Store) Archive(project string) error {
	if s == nil {
		return nil
	}
	s.dropReads(project)
	s.mu.Lock()
	defer s.mu.Unlock()
	p, err := s.path(project)
	if err != nil {
		return err
	}
	if _, err := os.Stat(p); errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	dir := filepath.Join(s.root, "removed")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	base := strings.TrimSuffix(filepath.Base(p), ".json")
	s.rev.Add(1)
	return os.Rename(p, filepath.Join(dir, fmt.Sprintf("%s-%d.json", base, s.now().UnixNano())))
}

// change runs fn on the project's notes and saves them when it succeeds.
func (s *Store) change(project string, fn func(f *file, now time.Time) error) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	f, err := s.load(project)
	if err != nil {
		return err
	}
	f.Seq++
	if err := fn(f, s.now().UTC()); err != nil {
		return err
	}
	s.pruneTrash(f)
	raw, err := json.Marshal(f, jsontext.WithIndent("  "))
	if err != nil {
		return err
	}
	p, err := s.path(project)
	if err != nil {
		return err
	}
	if err := atomicfile.Write(p, raw, 0o600); err != nil {
		return err
	}
	s.rev.Add(1)
	return nil
}

func (s *Store) path(project string) (string, error) {
	if project = strings.TrimSpace(project); project == "" {
		return "", errors.New("project is required")
	}
	// Escaping leaves no separator, and the suffix keeps "." and ".." harmless.
	return filepath.Join(s.root, url.PathEscape(project)+".json"), nil
}

// load reads the project's file fresh, so the caller owns the result. A file it
// cannot read is an error and never an empty list: the next write would erase it.
func (s *Store) load(project string) (*file, error) {
	project = strings.TrimSpace(project)
	p, err := s.path(project)
	if err != nil {
		return nil, err
	}
	raw, err := os.ReadFile(p)
	if errors.Is(err, fs.ErrNotExist) {
		return &file{Project: project}, nil
	}
	if err != nil {
		return nil, errors.New("this project's memory file cannot be read")
	}
	var f file
	if err := json.Unmarshal(raw, &f); err != nil {
		return nil, fmt.Errorf("this project's memory file is damaged: %w", err)
	}
	if f.Project != project {
		return nil, fmt.Errorf("this project's memory file belongs to project %q", f.Project)
	}
	return &f, nil
}

func (s *Store) pruneTrash(f *file) {
	old := s.now().Add(-TrashTTL)
	f.Trash = slices.DeleteFunc(f.Trash, func(n Note) bool { return n.DeletedAt.Before(old) })
	// Notes are appended as they are deleted, so the oldest come first.
	f.Trash = f.Trash[max(0, len(f.Trash)-MaxTrash):]
}

func roomFor(f *file) error {
	if len(f.Notes) >= MaxNotes {
		return fmt.Errorf("this project has %d notes, which is the limit: merge or delete some first", MaxNotes)
	}
	return nil
}

func index(notes []Note, name string) int {
	return slices.IndexFunc(notes, func(n Note) bool { return n.Name == name })
}

func indexRevision(notes []Note, name string, revision int64) int {
	return slices.IndexFunc(notes, func(n Note) bool { return n.Name == name && n.Revision == revision })
}

func validName(name string) error {
	ok := name != "" && len(name) <= MaxNameLen && !strings.HasPrefix(name, "-") && !strings.HasSuffix(name, "-")
	for _, r := range name {
		ok = ok && (r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '-')
	}
	if !ok {
		return fmt.Errorf("a note's name is up to %d lowercase letters, digits, and dashes, such as test-database-setup", MaxNameLen)
	}
	return nil
}

// oneLine keeps a description from adding lines of its own to a prompt.
func oneLine(s string) string {
	s = strings.Join(strings.Fields(s), " ")
	return strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) && r != '\u200c' && r != '\u200d' {
			return -1
		}
		return r
	}, s)
}

// secretShapes are tokens that can be told apart from prose. This catches an
// accident, not somebody who tries.
var secretShapes = regexp.MustCompile(`-----BEGIN [A-Z ]*PRIVATE KEY-----` +
	`|\bgh[opsur]_[A-Za-z0-9]{20,}|\bgithub_pat_[A-Za-z0-9_]{20,}|\bglpat-[A-Za-z0-9_-]{20,}` +
	`|\bsk-[A-Za-z0-9_-]{20,}|\bAKIA[0-9A-Z]{16}\b|\bAIza[A-Za-z0-9_-]{30,}` +
	`|\bxox[abeprs]-[A-Za-z0-9-]{10,}|\blin_api_[A-Za-z0-9]{20,}|\bfigd_[A-Za-z0-9_-]{20,}` +
	`|\bg[lrw]_[A-Za-z0-9]{6,}_[A-Za-z0-9_-]{16,}`)

func hasSecret(s string) bool { return secretShapes.MatchString(s) }

// AuditDetail names a note for the audit log and never holds its text. A refused
// name can be any text an agent sent, so only a valid one is recorded.
func AuditDetail(name string, n Note) map[string]any {
	d := map[string]any{}
	if name = strings.TrimSpace(name); validName(name) == nil {
		d["name"] = name
	}
	if n.Revision != 0 {
		d["revision"], d["size"] = n.Revision, len(n.Body)
	}
	return d
}
