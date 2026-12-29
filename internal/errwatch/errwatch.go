// Package errwatch keeps what the error watch knows: when each source was last read,
// which errors it has seen, and what it found. It reads no source and starts nothing
// itself (internal/bot does).
package errwatch

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/acoshift/grokwork/internal/atomicfile"
	"github.com/acoshift/grokwork/internal/errsrc"
	"github.com/acoshift/grokwork/internal/sessionstore"
)

const (
	maxFound   = 200
	maxDeploys = 20
	// seenFor is how long an error that is no longer listed is remembered.
	seenFor = 30 * 24 * time.Hour
	// late is how far back an error may have started and still be new. A source can
	// report one late, or not answer for a while.
	late = 24 * time.Hour
	// DeployWindow is how long after a deploy a new error is put next to it.
	DeployWindow = time.Hour
)

// NoteCutOff is an investigation that was written down, and never got a session
// because the process ended. It is not tried again: it may have started.
const NoteCutOff = "a restart cut it off"

// Project is what is known about one project.
type Project struct {
	// TriedAt is the last check, whether or not the sources answered.
	TriedAt time.Time          `json:"triedAt,omitzero"`
	Sources map[string]*Source `json:"sources,omitempty"`
	// Found and Deploys are oldest first.
	Found   []Found  `json:"found,omitempty"`
	Deploys []Deploy `json:"deploys,omitempty"`
	// LimitNotedAt is when the owner last heard that the daily limit was reached.
	LimitNotedAt time.Time `json:"limitNotedAt,omitzero"`
}

// Source is one error source of a project.
type Source struct {
	// Target is what was read. Another one starts from nothing.
	Target string `json:"target"`
	// Since is the first check. What it listed is not new.
	Since time.Time `json:"since"`
	// CheckedAt is the last time the source answered.
	CheckedAt time.Time `json:"checkedAt"`
	// Error is why it did not answer the last time.
	Error string `json:"error,omitempty"`
	// ErrorNoted is set once the owner heard that it does not answer.
	ErrorNoted bool `json:"errorNoted,omitzero"`
	// Seen is when each error was last listed.
	Seen map[string]time.Time `json:"seen,omitempty"`
}

// Found is one new error.
type Found struct {
	Error     sessionstore.TrackedError `json:"error"`
	FirstSeen time.Time                 `json:"firstSeen,omitzero"`
	FoundAt   time.Time                 `json:"foundAt"`
	// StartedAt is when its investigation was started. It is written first.
	StartedAt time.Time `json:"startedAt,omitzero"`
	SessionID string    `json:"sessionId,omitempty"`
	// Note is why there is no investigation.
	Note string `json:"note,omitempty"`
	// Cause is what the investigation found. Reported is set once it has ended.
	Cause    string `json:"cause,omitempty"`
	Reported bool   `json:"reported,omitzero"`
	// Deploy is the one the error came after, if there was one shortly before.
	Deploy *Deploy `json:"deploy,omitempty"`
}

// Pending reports whether nobody has looked at the error yet.
func (f Found) Pending() bool { return f.StartedAt.IsZero() && f.SessionID == "" && f.Note == "" }

// Deploy is a deploy that ended well.
type Deploy struct {
	RunID     string    `json:"runId"`
	Service   string    `json:"service,omitempty"`
	Env       string    `json:"env,omitempty"`
	ShortSHA  string    `json:"shortSha,omitempty"`
	StartedAt time.Time `json:"startedAt"`
	EndedAt   time.Time `json:"endedAt"`
	// PRs are the pull requests that were not in the deploy before it.
	PRs []PR `json:"prs,omitempty"`
}

// PR names a pull request.
type PR struct {
	Owner  string `json:"owner"`
	Repo   string `json:"repo"`
	Number int    `json:"number"`
}

func (p Project) clone() Project {
	p.Sources = maps.Clone(p.Sources)
	for k, src := range p.Sources {
		cp := *src
		cp.Seen = maps.Clone(src.Seen)
		p.Sources[k] = &cp
	}
	p.Deploys = slices.Clone(p.Deploys)
	for i := range p.Deploys {
		p.Deploys[i].PRs = slices.Clone(p.Deploys[i].PRs)
	}
	p.Found = slices.Clone(p.Found)
	for i, f := range p.Found {
		if f.Deploy != nil {
			d := *f.Deploy
			d.PRs = slices.Clone(d.PRs)
			p.Found[i].Deploy = &d
		}
	}
	return p
}

// StartedSince counts the investigations started after t.
func (p Project) StartedSince(t time.Time) int {
	n := 0
	for _, f := range p.Found {
		if f.StartedAt.After(t) {
			n++
		}
	}
	return n
}

// Find returns the entry of an error, or nil.
func (p Project) Find(e sessionstore.TrackedError) *Found {
	for i := range p.Found {
		if sessionstore.SameError(p.Found[i].Error, e) {
			return &p.Found[i]
		}
	}
	return nil
}

// Tracked is a listed error as a session keeps it.
func Tracked(g errsrc.Group) sessionstore.TrackedError {
	e := sessionstore.TrackedError{
		Provider: g.Provider, ID: g.ID, ShortID: g.ShortID, Title: g.Title, URL: g.URL, Status: g.Status,
		Count: g.Count, Fingerprint: g.Fingerprint, Location: g.Location, Resource: g.Resource,
	}
	if !g.LastSeen.IsZero() {
		e.LastSeen = g.LastSeen.UTC().Format(time.RFC3339)
	}
	return e
}

func closed(status string) bool {
	switch strings.ToLower(status) {
	case "resolved", "ignored", "muted", "closed":
		return true
	}
	return false
}

// Fresh reports whether the page after the one with g may have new errors too.
// byActivity is for a source that lists by last seen, and not by first seen.
func (s *Source) Fresh(g errsrc.Group, byActivity bool) bool {
	if byActivity {
		return g.LastSeen.After(s.CheckedAt.Add(-time.Hour))
	}
	_, seen := s.Seen[Tracked(g).ErrorKey()]
	return !seen && g.FirstSeen.After(s.CheckedAt.Add(-late))
}

// Add records what a source listed at now, and returns how many of the errors are new.
// target is what was read. The first answer for a target only says what is there
// already.
func (p *Project) Add(provider, target string, groups []errsrc.Group, now time.Time) int {
	now = now.UTC()
	src := p.Sources[provider]
	first := src == nil || src.Target != target
	if first {
		src = &Source{Target: target, Since: now}
	}
	if src.Seen == nil {
		src.Seen = map[string]time.Time{}
	}
	// Older than this is known, or was there before the watch.
	after := src.CheckedAt.Add(-late)
	if after.Before(src.Since) {
		after = src.Since
	}
	n := 0
	for _, g := range groups {
		e := Tracked(g)
		key := e.ErrorKey()
		_, seen := src.Seen[key]
		src.Seen[key] = now
		if first || seen || closed(g.Status) || !g.FirstSeen.IsZero() && !g.FirstSeen.After(after) || p.Find(e) != nil {
			continue
		}
		f := Found{Error: e, FirstSeen: g.FirstSeen, FoundAt: now}
		f.Deploy = p.deployBefore(g.FirstSeen)
		p.Found = append(p.Found, f)
		n++
	}
	maps.DeleteFunc(src.Seen, func(_ string, at time.Time) bool { return now.Sub(at) > seenFor })
	src.CheckedAt, src.Error, src.ErrorNoted = now, "", false
	if p.Sources == nil {
		p.Sources = map[string]*Source{}
	}
	p.Sources[provider] = src
	p.trim(now)
	return n
}

// Fail records that a source did not answer.
func (p *Project) Fail(provider, target, why string, now time.Time) {
	if p.Sources == nil {
		p.Sources = map[string]*Source{}
	}
	src := p.Sources[provider]
	if src == nil || src.Target != target {
		// No baseline yet: Add starts one at the first answer, because the target
		// is still empty.
		src = &Source{Since: now.UTC(), CheckedAt: now.UTC()}
		p.Sources[provider] = src
	}
	src.Error = why
}

func (p *Project) deployBefore(t time.Time) *Deploy {
	if t.IsZero() {
		return nil
	}
	for _, d := range slices.Backward(p.Deploys) {
		if !t.Before(d.StartedAt) && !t.After(d.EndedAt.Add(DeployWindow)) {
			d.PRs = slices.Clone(d.PRs)
			return &d
		}
	}
	return nil
}

// AddDeploy records a deploy. An error may have been found before the deploy ended.
func (p *Project) AddDeploy(d Deploy) {
	p.Deploys = append(p.Deploys, d)
	p.Deploys = p.Deploys[max(0, len(p.Deploys)-maxDeploys):]
	for i, f := range p.Found {
		if f.Deploy == nil {
			p.Found[i].Deploy = p.deployBefore(f.FirstSeen)
		}
	}
}

// Watching reports whether a deploy ended so shortly before now that errors are looked
// for more often.
func (p Project) Watching(now time.Time) bool {
	return slices.ContainsFunc(p.Deploys, func(d Deploy) bool { return now.Sub(d.EndedAt) < DeployWindow })
}

// trim drops the oldest finds, but none that the daily limit still counts.
func (p *Project) trim(now time.Time) {
	for over := len(p.Found) - maxFound; over > 0; over-- {
		i := slices.IndexFunc(p.Found, func(f Found) bool { return now.Sub(f.StartedAt) > 24*time.Hour })
		if i < 0 {
			return
		}
		p.Found = slices.Delete(p.Found, i, i+1)
	}
}

// Store is data/error-watch.json.
type Store struct {
	mu   sync.Mutex
	path string
	all  map[string]Project
}

// New loads the store. A file it cannot read is an error and stays as it is: a new one
// would start investigations that were already made.
func New(dataDir string) (*Store, error) {
	s := &Store{path: filepath.Join(dataDir, "error-watch.json"), all: map[string]Project{}}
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
	for _, p := range s.all {
		for i, f := range p.Found {
			if !f.StartedAt.IsZero() && f.SessionID == "" && f.Note == "" {
				p.Found[i].Note = NoteCutOff
			}
		}
	}
	return s, nil
}

// Get returns what is known about a project.
func (s *Store) Get(project string) Project {
	if s == nil {
		return Project{}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.all[project].clone()
}

// Update changes a project's record with fn and saves it. Nothing changes when fn or
// the save fails.
func (s *Store) Update(project string, fn func(*Project) error) error {
	if s == nil {
		return errors.New("the error watch is unavailable on this server")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	p := s.all[project].clone()
	if err := fn(&p); err != nil {
		return err
	}
	next := maps.Clone(s.all)
	next[project] = p
	raw, err := json.Marshal(next, jsontext.WithIndent("  "), json.Deterministic(true))
	if err != nil {
		return err
	}
	if err := atomicfile.Write(s.path, raw, 0o600); err != nil {
		return err
	}
	s.all = next
	return nil
}

// BySession finds the error that a session investigates.
func (s *Store) BySession(sessionID string) (project string, f Found, ok bool) {
	if s == nil || sessionID == "" {
		return "", Found{}, false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for name, p := range s.all {
		if i := slices.IndexFunc(p.Found, func(f Found) bool { return f.SessionID == sessionID }); i >= 0 {
			return name, p.clone().Found[i], true
		}
	}
	return "", Found{}, false
}
