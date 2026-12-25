// Package cursorkey keeps each account's own Cursor API key, in
// data/cursor-keys.json (0600, plain text like the other host credentials).
//
// Key is for the code that calls Cursor. Everything shown to a person uses
// SavedAt, so a page or an API can say that a key is set and nothing more.
package cursorkey

import (
	"encoding/json/v2"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/acoshift/grokwork/internal/atomicfile"
	"github.com/acoshift/grokwork/internal/config"
)

const (
	FileName  = "cursor-keys.json"
	maxKeyLen = 512
)

var (
	ErrEmpty   = errors.New("paste a Cursor API key first")
	ErrInvalid = errors.New("that does not look like an API key: it has spaces, line breaks, or other characters a key cannot have, or is too long")
)

type record struct {
	Key     string    `json:"key"`
	SavedAt time.Time `json:"savedAt"`
}

type fileShape struct {
	Keys map[string]record `json:"keys"` // by config.NormalizeActorID
}

// Store is safe for concurrent use. A nil Store holds no keys and refuses writes.
type Store struct {
	mu   sync.Mutex
	path string
	keys map[string]record
}

// New loads the store. A file it cannot parse is an error, since starting empty
// would overwrite everyone's keys on the next save. The error leaves out the
// parser's text, which can quote the file.
func New(dataDir string) (*Store, error) {
	s := &Store{path: filepath.Join(dataDir, FileName), keys: map[string]record{}}
	raw, err := os.ReadFile(s.path)
	if errors.Is(err, fs.ErrNotExist) {
		return s, nil
	}
	if err != nil {
		return nil, err
	}
	var f fileShape
	if json.Unmarshal(raw, &f) != nil {
		return nil, fmt.Errorf("%s is not valid JSON", FileName)
	}
	for id, rec := range f.Keys {
		if id = config.NormalizeActorID(id); id != "" && rec.Key != "" {
			s.keys[id] = rec
		}
	}
	return s, nil
}

// Set saves or replaces the account's key.
func (s *Store) Set(actorID, key string) (replaced bool, err error) {
	id := config.NormalizeActorID(actorID)
	if s == nil || id == "" {
		return false, errors.New("Cursor API keys cannot be saved here")
	}
	key = strings.TrimSpace(key)
	if key == "" {
		return false, ErrEmpty
	}
	if len(key) > maxKeyLen || strings.ContainsFunc(key, func(r rune) bool { return r <= ' ' || r > '~' }) {
		return false, ErrInvalid
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	_, replaced = s.keys[id]
	next := maps.Clone(s.keys)
	next[id] = record{Key: key, SavedAt: time.Now().UTC().Truncate(time.Second)}
	return replaced, s.saveLocked(next)
}

// Clear removes the account's key.
func (s *Store) Clear(actorID string) (had bool, err error) {
	if s == nil {
		return false, nil
	}
	id := config.NormalizeActorID(actorID)
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, had = s.keys[id]; !had {
		return false, nil
	}
	next := maps.Clone(s.keys)
	delete(next, id)
	return true, s.saveLocked(next)
}

// Key returns the account's key, or "" when none is set.
func (s *Store) Key(actorID string) string {
	if s == nil {
		return ""
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.keys[config.NormalizeActorID(actorID)].Key
}

// SavedAt reports whether the account has a key and when it was saved.
func (s *Store) SavedAt(actorID string) (at time.Time, ok bool) {
	if s == nil {
		return time.Time{}, false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	rec, ok := s.keys[config.NormalizeActorID(actorID)]
	return rec.SavedAt, ok
}

// RewriteActor moves a linked login's key onto its account. The account's own
// key wins; the alias's is then dropped, since nobody can reach it any more.
func (s *Store) RewriteActor(alias, account string) error {
	from, to := config.NormalizeActorID(alias), config.NormalizeActorID(account)
	if s == nil || from == "" || to == "" || from == to {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	rec, ok := s.keys[from]
	if !ok {
		return nil
	}
	next := maps.Clone(s.keys)
	delete(next, from)
	if _, has := next[to]; !has {
		next[to] = rec
	}
	return s.saveLocked(next)
}

// saveLocked writes next and only then adopts it, so a failed save changes
// nothing in memory either.
func (s *Store) saveLocked(next map[string]record) error {
	raw, err := json.Marshal(fileShape{Keys: next})
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(s.path), 0o755); err != nil {
		return err
	}
	if err := atomicfile.Write(s.path, append(raw, '\n'), 0o600); err != nil {
		return err
	}
	s.keys = next
	return nil
}
