// Package readynotice keeps who asked to hear of every pull request of a project
// that is ready to merge, and what each of them knows already, in
// data/ready-notices.json.
//
// The record is per person. A pull request's own record of its notice
// (sessionstore.TrackedPR.ReadyNotifiedSHA) is for the people who worked on it, so
// what one person asks for never changes what another one gets.
package readynotice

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

const FileName = "ready-notices.json"

// State is what a person knows of one commit of a pull request.
type State string

const (
	// Sent means that they got the notice.
	Sent State = "sent"
	// Known means that no notice is due: it was ready when they asked.
	Known State = "known"
	// Unsure means that GitHub had not said yet whether it can merge when they asked.
	// If it can, that is not news.
	Unsure State = "unsure"
)

// Mark is one person's record of a pull request.
type Mark struct {
	SHA   string    `json:"sha"`
	State State     `json:"state"`
	At    time.Time `json:"at"`
}

// Marks are by pull request (see Key).
type Marks map[string]Mark

// People is project (see ProjectKey) → marks, by account id. A project that is there
// is on, also without marks.
type People map[string]map[string]Marks

// Key names a pull request.
func Key(owner, repo string, number int) string {
	return strings.ToLower(fmt.Sprintf("%s/%s#%d", owner, repo, number))
}

// ProjectKey is how a project is named in People.
func ProjectKey(project string) string { return strings.ToLower(strings.TrimSpace(project)) }

// ActorKey is how an account is named in People: the form that the rest of grokwork
// uses, where a Discord id has no prefix.
func ActorKey(id string) string {
	id = config.NormalizeActorID(id)
	if config.IsDiscordActor(id) {
		return config.ActorSubject(id)
	}
	return id
}

// Clone copies the marks too.
func (p People) Clone() People {
	out := make(People, len(p))
	for id, projects := range p {
		c := make(map[string]Marks, len(projects))
		for name, marks := range projects {
			if c[name] = maps.Clone(marks); c[name] == nil {
				c[name] = Marks{}
			}
		}
		out[id] = c
	}
	return out
}

type fileShape struct {
	People People `json:"people"`
}

// Store is safe for concurrent use. A nil Store has nobody and refuses writes.
type Store struct {
	mu     sync.Mutex
	path   string
	people People
}

// New loads the store. A file it cannot parse is an error, since starting empty
// would overwrite everyone's switches on the next save.
func New(dataDir string) (*Store, error) {
	s := &Store{path: filepath.Join(dataDir, FileName), people: People{}}
	raw, err := os.ReadFile(s.path)
	if errors.Is(err, fs.ErrNotExist) {
		return s, nil
	}
	if err != nil {
		return nil, err
	}
	var f fileShape
	if err := json.Unmarshal(raw, &f); err != nil {
		return nil, fmt.Errorf("%s: %w", FileName, err)
	}
	s.people = f.People.Clone()
	return s, nil
}

// On reports whether the account asked for the project's notices.
func (s *Store) On(actorID, project string) bool {
	if s == nil {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	_, on := s.people[ActorKey(actorID)][ProjectKey(project)]
	return on
}

// All returns a copy of everything.
func (s *Store) All() People {
	if s == nil {
		return People{}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.people.Clone()
}

// Update changes a copy, saves it, and only then adopts it, so a failed save changes
// nothing. change reports whether there is something to save.
func (s *Store) Update(change func(People) bool) error {
	if s == nil {
		return errors.New("ready notices cannot be saved here")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	next := s.people.Clone()
	if !change(next) {
		return nil
	}
	raw, err := json.Marshal(fileShape{People: next}, json.Deterministic(true))
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(s.path), 0o755); err != nil {
		return err
	}
	if err := atomicfile.Write(s.path, append(raw, '\n'), 0o600); err != nil {
		return err
	}
	s.people = next
	return nil
}

// RewriteActor moves a linked login's switches onto its account. Where both have one,
// the account knows what either knew.
func (s *Store) RewriteActor(alias, account string) error {
	from, to := ActorKey(alias), ActorKey(account)
	if s == nil || from == "" || to == "" || from == to {
		return nil
	}
	return s.Update(func(p People) bool {
		moved, ok := p[from]
		if !ok {
			return false
		}
		delete(p, from)
		if p[to] == nil {
			p[to] = map[string]Marks{}
		}
		for project, marks := range moved {
			have := p[to][project]
			if have == nil {
				p[to][project] = marks
				continue
			}
			for key, m := range marks {
				if old, ok := have[key]; !ok || m.At.After(old.At) {
					have[key] = m
				}
			}
		}
		return true
	})
}
