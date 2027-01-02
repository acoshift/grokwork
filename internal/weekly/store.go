package weekly

import (
	"encoding/json/v2"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/acoshift/grokwork/internal/atomicfile"
	"github.com/acoshift/grokwork/internal/readynotice"
)

const fileName = "weekly-summary.json"

// State is who gets the weekly notice, and since when the times of merges are stored.
type State struct {
	Since time.Time `json:"since"`
	// Filled means that the times of older merges were looked up once.
	Filled bool `json:"filled,omitzero"`
	// People has the start of the last week that each account knows, by
	// readynotice.ActorKey. An account that is there gets the notice.
	People map[string]time.Time `json:"people"`
}

func (s State) clone() State {
	if s.People = maps.Clone(s.People); s.People == nil {
		s.People = map[string]time.Time{}
	}
	return s
}

// Store is safe for concurrent use. A nil Store has nobody and refuses writes.
type Store struct {
	mu    sync.Mutex
	path  string
	state State
}

// Open loads the store, or begins one at now. A file it cannot read is an error: the
// next save would otherwise forget everyone's choice.
func Open(dataDir string, now time.Time) (*Store, error) {
	s := &Store{path: filepath.Join(dataDir, fileName)}
	raw, err := os.ReadFile(s.path)
	if errors.Is(err, fs.ErrNotExist) {
		return s, s.Update(func(st *State) bool { st.Since = now.UTC(); return true })
	}
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal(raw, &s.state); err != nil {
		return nil, fmt.Errorf("%s: %w", fileName, err)
	}
	return s, nil
}

// State returns a copy.
func (s *Store) State() State {
	if s == nil {
		return State{}.clone()
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.state.clone()
}

// Update changes a copy, saves it, and only then adopts it, so a failed save changes
// nothing. change reports whether there is something to save.
func (s *Store) Update(change func(*State) bool) error {
	if s == nil {
		return errors.New("the weekly summary cannot be saved here")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	next := s.state.clone()
	if !change(&next) {
		return nil
	}
	raw, err := json.Marshal(next, json.Deterministic(true))
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(s.path), 0o755); err != nil {
		return err
	}
	if err := atomicfile.Write(s.path, append(raw, '\n'), 0o600); err != nil {
		return err
	}
	s.state = next
	return nil
}

// RewriteActor moves a linked login's choice onto its account.
func (s *Store) RewriteActor(alias, account string) error {
	from, to := readynotice.ActorKey(alias), readynotice.ActorKey(account)
	if s == nil || from == "" || to == "" || from == to {
		return nil
	}
	return s.Update(func(st *State) bool {
		week, ok := st.People[from]
		if !ok {
			return false
		}
		delete(st.People, from)
		if week.After(st.People[to]) {
			st.People[to] = week
		}
		return true
	})
}
