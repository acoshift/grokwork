// Package quota remembers how much of each coding CLI account's plan is used.
//
// Readings live in memory only. They come from the CLIs as they run, so a fresh
// process soon has them again, and an old one would describe a window that may
// have been reset since.
package quota

import (
	"cmp"
	"maps"
	"slices"
	"strings"
	"sync"
	"time"
)

// defaultBlock is how long a refusal with no reset time counts.
const defaultBlock = 15 * time.Minute

// downFor is how long an account or model that did not answer is passed over. After
// that it is tried again.
const downFor = 10 * time.Minute

// Window is one limit of a plan, such as the weekly one.
type Window struct {
	Name        string
	UsedPercent float64
	// ResetsAt is zero when the CLI did not say.
	ResetsAt time.Time
}

// Update is what one message from a CLI said. Windows it does not name keep the
// value they had.
type Update struct {
	Windows []Window
	// Refused means the provider turned a request away.
	Refused bool
	// RefusedUntil is when a refusal ends. Zero when the CLI did not say.
	RefusedUntil time.Time
	// ModelOnly means the refusal is for the model that ran, not the account.
	ModelOnly bool
	// Asked means the CLI was asked about the plan. No request to a model went
	// through, so a refusal that holds stays.
	Asked bool
}

// Reading is what is known about an account at one moment.
type Reading struct {
	Windows    []Window
	ObservedAt time.Time

	refusedUntil time.Time
	models       map[string]time.Time
	// down holds until when a model counts as not answering. The empty name is the
	// whole account.
	down map[string]time.Time
}

// Known reports whether any limit has a current value.
func (r Reading) Known() bool { return len(r.Windows) > 0 }

// Fullest is the window with the most used. The zero Window means none is known.
func (r Reading) Fullest() Window {
	if len(r.Windows) == 0 {
		return Window{}
	}
	return slices.MaxFunc(r.Windows, func(a, b Window) int { return cmp.Compare(a.UsedPercent, b.UsedPercent) })
}

// Blocked reports whether the account's plan has nothing left for model, and when
// that ends (zero when unknown). A window at 100% counts even if the account can
// go on for extra money. An empty model asks about the account alone.
func (r Reading) Blocked(model string) (until time.Time, blocked bool) {
	add := func(t time.Time) {
		if !blocked || t.IsZero() || (!until.IsZero() && t.After(until)) {
			until = t
		}
		blocked = true
	}
	if !r.refusedUntil.IsZero() {
		add(r.refusedUntil)
	}
	if t, ok := r.models[model]; ok && model != "" {
		add(t)
	}
	for _, w := range r.Windows {
		if w.UsedPercent >= 100 {
			add(w.ResetsAt)
		}
	}
	return until, blocked
}

// Down reports whether model, or the whole account, did not answer a short while ago.
// An empty model asks about the account alone.
func (r Reading) Down(model string) bool {
	_, account := r.down[""]
	_, one := r.down[model]
	return account || one
}

// Store holds the latest reading of each account. The zero value is ready to use.
type Store struct {
	mu       sync.Mutex
	accounts map[string]Reading
}

// Record folds u into the account's reading. model is the model that ran, without
// its effort level.
func (s *Store) Record(account, model string, u Update, now time.Time) {
	account = strings.TrimSpace(account)
	if s == nil || account == "" {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	r := s.accounts[account].at(now)
	for _, w := range u.Windows {
		if w.Name == "" {
			continue
		}
		if i := slices.IndexFunc(r.Windows, func(old Window) bool { return old.Name == w.Name }); i >= 0 {
			r.Windows[i] = w
		} else {
			r.Windows = append(r.Windows, w)
		}
	}
	until := u.RefusedUntil
	if !until.After(now) {
		until = now.Add(defaultBlock)
	}
	switch {
	case u.Refused && u.ModelOnly:
		if model != "" {
			if r.models == nil {
				r.models = map[string]time.Time{}
			}
			r.models[model] = until
		}
	case u.Refused:
		r.refusedUntil = until
	case u.Asked:
	default:
		// The request went through, so neither refusal holds any more.
		r.refusedUntil = time.Time{}
		delete(r.models, model)
	}
	r.ObservedAt = now
	if s.accounts == nil {
		s.accounts = map[string]Reading{}
	}
	s.accounts[account] = r
}

// MarkDown records that model did not answer. An empty model means that no model of
// the account can.
func (s *Store) MarkDown(account, model string, now time.Time) {
	s.setDown(account, func(down map[string]time.Time) { down[model] = now.Add(downFor) }, now)
}

// MarkUp records that model answered, and so that the account works.
func (s *Store) MarkUp(account, model string, now time.Time) {
	s.setDown(account, func(down map[string]time.Time) {
		delete(down, "")
		delete(down, model)
	}, now)
}

func (s *Store) setDown(account string, change func(map[string]time.Time), now time.Time) {
	account = strings.TrimSpace(account)
	if s == nil || account == "" {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	r := s.accounts[account].at(now)
	if r.down == nil {
		r.down = map[string]time.Time{}
	}
	change(r.down)
	if s.accounts == nil {
		s.accounts = map[string]Reading{}
	}
	s.accounts[account] = r
}

// Get returns what is known about an account at now. Limits that have been reset
// since they were read are left out: their use is unknown, not zero.
func (s *Store) Get(account string, now time.Time) Reading {
	if s == nil {
		return Reading{}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.accounts[account].at(now)
}

// at is a detached copy of r without what has expired by now.
func (r Reading) at(now time.Time) Reading {
	r.Windows = slices.DeleteFunc(slices.Clone(r.Windows), func(w Window) bool {
		return !w.ResetsAt.IsZero() && !w.ResetsAt.After(now)
	})
	if !r.refusedUntil.After(now) {
		r.refusedUntil = time.Time{}
	}
	r.models = maps.Clone(r.models)
	expired := func(_ string, until time.Time) bool { return !until.After(now) }
	maps.DeleteFunc(r.models, expired)
	r.down = maps.Clone(r.down)
	maps.DeleteFunc(r.down, expired)
	return r
}
