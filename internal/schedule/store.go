// Package schedule keeps the tasks that a project runs at set times. It knows when
// one is due and what happened to it, and starts nothing itself (internal/bot does).
package schedule

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/acoshift/grokwork/internal/atomicfile"
)

const (
	MaxPerProject = 50
	maxName       = 80
	maxPrompt     = 20_000
	// maxRuns covers a month of an hourly schedule, which the spending limit adds up.
	maxRuns = 800
)

// ErrNotFound means the project has no such schedule.
var ErrNotFound = errors.New("there is no such schedule")

// errCutOff is a run that was written down, and never got a session because the
// process ended. It is not tried again: it may have started.
const errCutOff = "a restart cut it off"

// Schedule is one task that runs at set times.
type Schedule struct {
	ID      string  `json:"id"`
	Project string  `json:"project"`
	Name    string  `json:"name"`
	Prompt  string  `json:"prompt"`
	Mode    string  `json:"mode,omitempty"`
	Model   string  `json:"model,omitempty"`
	When    Cadence `json:"when"`
	// LimitUSD stops new runs once this month's sessions cost that much. 0 is no limit.
	LimitUSD float64 `json:"limitUsd,omitzero"`

	// OwnerID is whose access the runs have: the person who saved it last. Another
	// person's prompt must never run with it.
	OwnerID   string `json:"ownerId"`
	OwnerName string `json:"ownerName,omitempty"`

	Paused bool `json:"paused,omitzero"`
	// Stopped is why grokwork paused it by itself.
	Stopped string `json:"stopped,omitempty"`
	// NextAt is when it is due. It stays in the past while grokwork is down, so what
	// was missed runs once at the next start.
	NextAt time.Time `json:"nextAt,omitzero"`

	CreatedAt time.Time `json:"createdAt"`
	UpdatedAt time.Time `json:"updatedAt"`
	// Runs are oldest first.
	Runs []Run `json:"runs,omitempty"`
}

// Run is one time it was due, or started by hand.
type Run struct {
	At        time.Time `json:"at"`
	SessionID string    `json:"sessionId,omitempty"`
	// By is who started it by hand.
	By string `json:"by,omitempty"`
	// Skipped is why it did not start, when that is no failure.
	Skipped string `json:"skipped,omitempty"`
	Error   string `json:"error,omitempty"`
}

// LastSession is the newest session of the schedule, or "".
func (s Schedule) LastSession() string {
	for _, r := range slices.Backward(s.Runs) {
		if r.SessionID != "" {
			return r.SessionID
		}
	}
	return ""
}

func (s Schedule) clone() Schedule {
	s.When.Days = slices.Clone(s.When.Days)
	s.Runs = slices.Clone(s.Runs)
	return s
}

// Store is data/schedules.json.
type Store struct {
	mu   sync.Mutex
	path string
	all  []Schedule
	rev  uint64
}

// New loads the store. A file it cannot read is an error and stays as it is: a new
// one would forget every schedule.
func New(dataDir string) (*Store, error) {
	s := &Store{path: filepath.Join(dataDir, "schedules.json")}
	raw, err := os.ReadFile(s.path)
	if errors.Is(err, fs.ErrNotExist) {
		return s, nil
	}
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal(raw, &s.all); err != nil {
		return nil, fmt.Errorf("%s: %w", filepath.Base(s.path), err)
	}
	for i := range s.all {
		for j, r := range s.all[i].Runs {
			if r.SessionID == "" && r.Skipped == "" && r.Error == "" {
				s.all[i].Runs[j].Error = errCutOff
			}
		}
	}
	return s, nil
}

func (s *Store) save() error {
	raw, err := json.Marshal(s.all, jsontext.WithIndent("  "))
	if err != nil {
		return err
	}
	s.rev++
	return atomicfile.Write(s.path, raw, 0o600)
}

// Rev changes with every write.
func (s *Store) Rev() uint64 {
	if s == nil {
		return 0
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.rev
}

// List returns the schedules of a project by name.
func (s *Store) List(project string) []Schedule {
	return s.filter(func(x Schedule) bool { return x.Project == project })
}

// Due returns the schedules whose time has come, the longest overdue first.
func (s *Store) Due(now time.Time) []Schedule {
	out := s.filter(func(x Schedule) bool { return !x.Paused && !x.NextAt.IsZero() && !x.NextAt.After(now) })
	slices.SortStableFunc(out, func(a, b Schedule) int { return a.NextAt.Compare(b.NextAt) })
	return out
}

func (s *Store) filter(keep func(Schedule) bool) []Schedule {
	if s == nil {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []Schedule
	for _, x := range s.all {
		if keep(x) {
			out = append(out, x.clone())
		}
	}
	slices.SortStableFunc(out, func(a, b Schedule) int { return strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name)) })
	return out
}

// Get returns one schedule of project.
func (s *Store) Get(project, id string) (Schedule, error) {
	if s == nil {
		return Schedule{}, ErrNotFound
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if i := s.index(project, id); i >= 0 {
		return s.all[i].clone(), nil
	}
	return Schedule{}, ErrNotFound
}

func (s *Store) index(project, id string) int {
	return slices.IndexFunc(s.all, func(x Schedule) bool { return x.ID == id && x.Project == project })
}

// Draft is what a person sets.
type Draft struct {
	Name     string
	Prompt   string
	Mode     string
	Model    string
	When     Cadence
	LimitUSD float64
}

func (d Draft) clean() (Draft, error) {
	d.Name = strings.Join(strings.Fields(d.Name), " ")
	d.Prompt = strings.TrimSpace(d.Prompt)
	d.Mode, d.Model = strings.TrimSpace(d.Mode), strings.TrimSpace(d.Model)
	switch {
	case d.Name == "":
		return d, errors.New("give the schedule a name")
	case len([]rune(d.Name)) > maxName:
		return d, fmt.Errorf("the name is too long: %d characters is the limit", maxName)
	case d.Prompt == "":
		return d, errors.New("say what should be done")
	case len(d.Prompt) > maxPrompt:
		return d, fmt.Errorf("the task is too long: %d bytes is the limit", maxPrompt)
	case !(d.LimitUSD >= 0) || d.LimitUSD > 1e6: // also NaN
		return d, errors.New("the spending limit must be 0 or more")
	}
	var err error
	d.When, err = d.When.Clean()
	return d, err
}

// Save creates a schedule, or changes the one with id. The person who saves becomes
// the owner. A changed schedule is due at its next time, not for one it missed.
func (s *Store) Save(project, id string, d Draft, ownerID, ownerName string, now time.Time) (Schedule, error) {
	d, err := d.clean()
	if err != nil {
		return Schedule{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	x := Schedule{Project: project, CreatedAt: now.UTC()}
	i := -1
	if id != "" {
		if i = s.index(project, id); i < 0 {
			return Schedule{}, ErrNotFound
		}
		x = s.all[i].clone()
	} else {
		n := 0
		for _, o := range s.all {
			if o.Project == project {
				n++
			}
		}
		if n >= MaxPerProject {
			return Schedule{}, fmt.Errorf("a project can have %d schedules", MaxPerProject)
		}
		var b [6]byte
		_, _ = rand.Read(b[:])
		x.ID = "sch_" + hex.EncodeToString(b[:])
	}
	x.Name, x.Prompt, x.Mode, x.Model, x.When, x.LimitUSD = d.Name, d.Prompt, d.Mode, d.Model, d.When, d.LimitUSD
	x.OwnerID, x.OwnerName = ownerID, ownerName
	if x.Stopped != "" {
		// It was stopped because of its owner, and now it has another one.
		x.Paused, x.Stopped = false, ""
	}
	x.NextAt = d.When.Next(now)
	x.UpdatedAt = now.UTC()
	return x.clone(), s.put(i, x)
}

func (s *Store) put(i int, x Schedule) error {
	before := s.all
	s.all = slices.Clone(s.all)
	if i < 0 {
		s.all = append(s.all, x)
	} else {
		s.all[i] = x
	}
	if err := s.save(); err != nil {
		s.all = before
		return err
	}
	return nil
}

// Update changes one schedule under the lock. An error from fn changes nothing.
func (s *Store) Update(project, id string, fn func(*Schedule) error) (Schedule, error) {
	if s == nil {
		return Schedule{}, ErrNotFound
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	i := s.index(project, id)
	if i < 0 {
		return Schedule{}, ErrNotFound
	}
	x := s.all[i].clone()
	if err := fn(&x); err != nil {
		return Schedule{}, err
	}
	if n := len(x.Runs) - maxRuns; n > 0 {
		x.Runs = slices.Clone(x.Runs[n:])
	}
	return x.clone(), s.put(i, x)
}

// Delete removes a schedule. Its sessions stay.
func (s *Store) Delete(project, id string) error {
	if s == nil {
		return ErrNotFound
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	i := s.index(project, id)
	if i < 0 {
		return ErrNotFound
	}
	before := s.all
	s.all = slices.Delete(slices.Clone(s.all), i, i+1)
	if err := s.save(); err != nil {
		s.all = before
		return err
	}
	return nil
}

// RewriteActor moves the schedules of an account to the one it was linked to.
func (s *Store) RewriteActor(same func(id string) bool, to string) error {
	if s == nil {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	before, changed := s.all, false
	s.all = slices.Clone(s.all)
	for i := range s.all {
		if same(s.all[i].OwnerID) {
			s.all[i].OwnerID, changed = to, true
		}
	}
	if !changed {
		return nil
	}
	if err := s.save(); err != nil {
		s.all = before
		return err
	}
	return nil
}

// AddRun appends r. A skip for the same reason as the one before replaces it, or an
// hourly schedule would push everything else out of the list.
func (s *Schedule) AddRun(r Run) {
	if n := len(s.Runs); n > 0 && r.Skipped != "" && s.Runs[n-1].Skipped == r.Skipped {
		s.Runs[n-1] = r
		return
	}
	s.Runs = append(s.Runs, r)
}
