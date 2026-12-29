package projmemory

import (
	"errors"
	"maps"
	"slices"
	"strconv"
	"time"
)

const (
	// MaxSuggested bounds the suggestions that wait for a person.
	MaxSuggested = 40
	maxRejected  = 200
)

// ErrNoSuggestion means that the suggestion is gone: somebody kept or rejected it.
var ErrNoSuggestion = errors.New("somebody has already answered this suggestion")

// Suggestion is a note that a model wrote from past sessions. Agents never see it: it
// becomes a note only when a person keeps it.
type Suggestion struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Description string `json:"description"`
	Body        string `json:"body"`
	// Sessions are where it comes from.
	Sessions []string `json:"sessions,omitempty"`
}

// Suggested is what is known about a project's suggestions.
type Suggested struct {
	Waiting []Suggestion `json:"waiting,omitempty"`
	// Rejected are the descriptions that nobody wants to see again.
	Rejected []string `json:"rejected,omitempty"`
	// Read is how many turns of each session were read already.
	Read map[string]int `json:"read,omitempty"`
	// At is the last time that worked, and FailedAt the last one that did not, when
	// that was later.
	At       time.Time `json:"at,omitzero"`
	FailedAt time.Time `json:"failedAt,omitzero"`
	Error    string    `json:"error,omitempty"`
}

// Suggested returns a project's suggestions.
func (s *Store) Suggested(project string) (Suggested, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	f, err := s.load(project)
	if err != nil {
		return Suggested{}, err
	}
	return f.Suggested, nil
}

// Suggest adds suggestions and records what was read for them. One with the name of a
// note or of another suggestion is dropped, and so is one that Write would refuse.
// It returns how many were added.
func (s *Store) Suggest(project string, list []Suggestion, read map[string]int) (int, error) {
	added := 0
	err := s.change(project, func(f *file, now time.Time) error {
		g := &f.Suggested
		for i, x := range list {
			x.Description, x.Body = oneLine(x.Description), trim(x.Body)
			if len(g.Waiting) >= MaxSuggested || check(x.Name, x.Description, x.Body) != nil || index(f.Notes, x.Name) >= 0 ||
				slices.ContainsFunc(g.Waiting, func(y Suggestion) bool { return y.Name == x.Name }) {
				continue
			}
			x.ID = "sg_" + strconv.FormatInt(f.Seq, 36) + "_" + strconv.Itoa(i)
			g.Waiting = append(g.Waiting, x)
			added++
		}
		if g.Read == nil {
			g.Read = map[string]int{}
		}
		maps.Copy(g.Read, read)
		g.At, g.FailedAt, g.Error = now, time.Time{}, ""
		return nil
	})
	return added, err
}

// SuggestFailed records why there are no new suggestions.
func (s *Store) SuggestFailed(project, why string) error {
	return s.change(project, func(f *file, now time.Time) error {
		f.Suggested.FailedAt, f.Suggested.Error = now, why
		return nil
	})
}

// Keep makes a note of a suggestion, with the text as the person left it.
func (s *Store) Keep(project, id, name, description, body string, by By) (Note, error) {
	var out Note
	name, description, body = trim(name), oneLine(description), trim(body)
	if err := check(name, description, body); err != nil {
		return Note{}, err
	}
	err := s.change(project, func(f *file, now time.Time) error {
		if err := f.answer(id); err != nil {
			return err
		}
		var err error
		out, err = f.write(name, description, body, 0, by, now)
		return err
	})
	return out, err
}

// Reject drops a suggestion for good.
func (s *Store) Reject(project, id string) error {
	return s.change(project, func(f *file, _ time.Time) error {
		i := slices.IndexFunc(f.Suggested.Waiting, func(x Suggestion) bool { return x.ID == id })
		if i >= 0 {
			r := append(f.Suggested.Rejected, f.Suggested.Waiting[i].Description)
			f.Suggested.Rejected = r[max(0, len(r)-maxRejected):]
		}
		return f.answer(id)
	})
}

func (f *file) answer(id string) error {
	n := len(f.Suggested.Waiting)
	f.Suggested.Waiting = slices.DeleteFunc(f.Suggested.Waiting, func(x Suggestion) bool { return x.ID == id })
	if len(f.Suggested.Waiting) == n {
		return ErrNoSuggestion
	}
	return nil
}

// Touch tells open pages to read again, when work on suggestions starts or ends.
func (s *Store) Touch() { s.rev.Add(1) }

// HasSecret reports whether text looks like it holds a key or token.
func HasSecret(text string) bool { return hasSecret(text) }
