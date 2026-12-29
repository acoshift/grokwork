package config

import (
	"cmp"
	"fmt"
	"strings"
	"time"
)

const (
	DefaultErrorWatchLimit = 5
	maxErrorWatchLimit     = 50
)

// ProjectErrorWatchConfig looks for new errors by itself and investigates them.
type ProjectErrorWatchConfig struct {
	Enabled bool `json:"enabled,omitzero"`
	// DailyLimit is how many investigations it may start in 24 hours. nil means
	// DefaultErrorWatchLimit.
	DailyLimit *int `json:"dailyLimit,omitempty"`
	// OwnerID is whose access the investigations have, and who hears about them: the
	// person who saved the setting last.
	OwnerID   string `json:"ownerId,omitempty"`
	OwnerName string `json:"ownerName,omitempty"`
	// Since is when it was turned on. Errors first seen before that are not new.
	Since time.Time `json:"since,omitzero"`
	// Stopped is why grokwork turned it off by itself.
	Stopped string `json:"stopped,omitempty"`
}

// Limit is the effective daily limit.
func (w ProjectErrorWatchConfig) Limit() int {
	if w.DailyLimit == nil {
		return DefaultErrorWatchLimit
	}
	return *w.DailyLimit
}

func (w ProjectErrorWatchConfig) empty() bool {
	return !w.Enabled && w.DailyLimit == nil && w.Stopped == ""
}

func cloneErrorWatch(w *ProjectErrorWatchConfig) *ProjectErrorWatchConfig {
	if w == nil {
		return nil
	}
	cp := *w
	if w.DailyLimit != nil {
		cp.DailyLimit = new(*w.DailyLimit)
	}
	return &cp
}

func normalizeErrorWatch(w *ProjectErrorWatchConfig) (*ProjectErrorWatchConfig, error) {
	if w == nil || w.empty() {
		return nil, nil
	}
	return w, checkErrorWatchLimit(w.Limit())
}

func checkErrorWatchLimit(n int) error {
	if n < 1 || n > maxErrorWatchLimit {
		return fmt.Errorf("the daily limit of the error watch must be between 1 and %d", maxErrorWatchLimit)
	}
	return nil
}

// ProjectErrorWatch returns the settings of a project's error watch. Enabled is false
// when no error source is on, because then there is nothing to watch.
func (c *Config) ProjectErrorWatch(name string) ProjectErrorWatchConfig {
	if c == nil {
		return ProjectErrorWatchConfig{}
	}
	c.mu.RLock()
	defer c.mu.RUnlock()
	errs := c.Projects[name].Errors
	if errs == nil || errs.Watch == nil {
		return ProjectErrorWatchConfig{}
	}
	w := *cloneErrorWatch(errs.Watch)
	w.Enabled = w.Enabled && errorsAnyEnabled(errs)
	return w
}

// SetProjectErrorWatch turns the error watch on or off and persists. The person who
// saves becomes its owner.
func (c *Config) SetProjectErrorWatch(name string, enabled bool, limit int, ownerID, ownerName string, now time.Time) error {
	name = strings.TrimSpace(name)
	if err := checkErrorWatchLimit(limit); err != nil {
		return err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	pc, ok := c.Projects[name]
	if !ok {
		return fmt.Errorf("project %q not found", name)
	}
	if enabled && !errorsAnyEnabled(pc.Errors) {
		return fmt.Errorf("turn on an error source first")
	}
	if enabled && strings.TrimSpace(ownerID) == "" {
		return fmt.Errorf("the error watch needs web login, because its investigations run with somebody's access")
	}
	errs := ensureProjectErrors(pc.Errors)
	w := cmp.Or(errs.Watch, &ProjectErrorWatchConfig{})
	next := &ProjectErrorWatchConfig{Enabled: enabled}
	if limit != DefaultErrorWatchLimit {
		next.DailyLimit = new(limit)
	}
	if enabled {
		next.OwnerID, next.OwnerName = strings.TrimSpace(ownerID), strings.TrimSpace(ownerName)
		next.Since = w.Since
		if !w.Enabled || w.Since.IsZero() {
			next.Since = now.UTC().Truncate(time.Second)
		}
	}
	if next.empty() {
		next = nil
	}
	errs.Watch = next
	pc.Errors = emptyProjectErrors(errs)
	c.Projects[name] = pc
	return c.saveLocked()
}

// StopProjectErrorWatch turns the error watch off by itself, for the reason why.
func (c *Config) StopProjectErrorWatch(name, why string) error {
	if c == nil {
		return nil
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	pc, ok := c.Projects[name]
	if !ok || pc.Errors == nil || pc.Errors.Watch == nil || !pc.Errors.Watch.Enabled {
		return nil
	}
	errs := ensureProjectErrors(pc.Errors)
	errs.Watch.Enabled, errs.Watch.Stopped = false, why
	pc.Errors = errs
	c.Projects[name] = pc
	return c.saveLocked()
}

// ErrorSourceTarget names what a project's error source reads. When it changes, what
// was known about the old one says nothing about the new one.
func (c *Config) ErrorSourceTarget(name, provider string) string {
	if c == nil {
		return ""
	}
	c.mu.RLock()
	defer c.mu.RUnlock()
	e := c.Projects[name].Errors
	switch {
	case e == nil:
	case provider == "gcp" && e.GCP != nil:
		return strings.Join([]string{e.GCP.ProjectID, e.GCP.Service}, "/")
	case provider == "sentry" && e.Sentry != nil:
		return strings.Join([]string{e.Sentry.BaseURL, e.Sentry.Org, e.Sentry.Project}, "/")
	case provider == "deploys" && e.Deploys != nil:
		return strings.Join([]string{e.Deploys.Project, e.Deploys.Location, e.Deploys.Deployment}, "/")
	}
	return ""
}
