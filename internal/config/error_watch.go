package config

import (
	"cmp"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode"
)

const (
	DefaultErrorWatchLimit = 5
	maxErrorWatchLimit     = 50
	// maxActionsDeploys limits what one check asks GitHub.
	maxActionsDeploys = 10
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
	// ActionsDeploys are the GitHub Actions workflows whose good runs count as deploys.
	ActionsDeploys []ActionsDeploy `json:"actionsDeploys,omitempty"`
}

// ActionsDeploy is a GitHub Actions workflow that deploys to one environment. A
// workflow that deploys to several has one entry for each.
type ActionsDeploy struct {
	// Repo is owner/name.
	Repo string `json:"repo"`
	// Workflow is the name of its file, such as deploy.yml.
	Workflow string `json:"workflow"`
	// Env is what people here call the environment. GitHub need not know it.
	Env string `json:"env"`
	// Branches limits it to runs on these branches or tags, which may end in *. Empty
	// means the main branch.
	Branches []string `json:"branches,omitempty"`
	// Title limits it to runs with this in their title, for a workflow that is started by
	// hand and told the environment.
	Title string `json:"title,omitempty"`
}

// Key names the entry. Deploys with the same key follow each other.
func (d ActionsDeploy) Key() string {
	return strings.ToLower(d.Repo + "/" + d.Workflow + " " + d.Env)
}

var (
	repoSlugRe     = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9-]*/[A-Za-z0-9._-]+$`)
	workflowFileRe = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9._ -]*\.ya?ml$`)
)

func (d ActionsDeploy) normalize() (ActionsDeploy, error) {
	d.Repo, d.Workflow = strings.TrimSpace(d.Repo), strings.TrimPrefix(strings.TrimSpace(d.Workflow), ".github/workflows/")
	d.Env, d.Title, d.Branches = strings.TrimSpace(d.Env), strings.TrimSpace(d.Title), cleanIDList(d.Branches)
	short := func(s string) bool { return len([]rune(s)) <= 100 && !strings.ContainsFunc(s, unicode.IsControl) }
	switch {
	case !repoSlugRe.MatchString(d.Repo):
		return d, fmt.Errorf("repository %q should be written as owner/name", d.Repo)
	case !workflowFileRe.MatchString(d.Workflow) || !short(d.Workflow):
		return d, fmt.Errorf("%q is not the name of a workflow file, such as deploy.yml", d.Workflow)
	case d.Env == "" || !short(d.Env):
		return d, errors.New("name the environment, in at most 100 characters")
	case !short(d.Title) || len(d.Branches) > 20 || slices.ContainsFunc(d.Branches, func(b string) bool { return !short(b) }):
		return d, errors.New("a branch or title is too long, or there are too many branches")
	}
	return d, nil
}

// Limit is the effective daily limit.
func (w ProjectErrorWatchConfig) Limit() int {
	if w.DailyLimit == nil {
		return DefaultErrorWatchLimit
	}
	return *w.DailyLimit
}

func (w ProjectErrorWatchConfig) empty() bool {
	return !w.Enabled && w.DailyLimit == nil && w.Stopped == "" && len(w.ActionsDeploys) == 0
}

func cloneErrorWatch(w *ProjectErrorWatchConfig) *ProjectErrorWatchConfig {
	if w == nil {
		return nil
	}
	cp := *w
	if w.DailyLimit != nil {
		cp.DailyLimit = new(*w.DailyLimit)
	}
	cp.ActionsDeploys = slices.Clone(w.ActionsDeploys)
	for i := range cp.ActionsDeploys {
		cp.ActionsDeploys[i].Branches = slices.Clone(cp.ActionsDeploys[i].Branches)
	}
	return &cp
}

func normalizeErrorWatch(w *ProjectErrorWatchConfig) (*ProjectErrorWatchConfig, error) {
	if w == nil || w.empty() {
		return nil, nil
	}
	if len(w.ActionsDeploys) > maxActionsDeploys {
		return nil, fmt.Errorf("the error watch takes at most %d workflows that deploy", maxActionsDeploys)
	}
	keys := map[string]bool{}
	for i, d := range w.ActionsDeploys {
		d, err := d.normalize()
		if err != nil {
			return nil, fmt.Errorf("error watch, workflow %d: %w", i+1, err)
		}
		if keys[d.Key()] {
			return nil, fmt.Errorf("error watch: %s is listed twice for %s", d.Workflow, d.Env)
		}
		keys[d.Key()], w.ActionsDeploys[i] = true, d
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
	next := &ProjectErrorWatchConfig{Enabled: enabled, ActionsDeploys: w.ActionsDeploys}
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

// SetActionsDeploy adds a workflow that deploys to the error watch of a project, or
// replaces the one with the same key. The caller checks that the repository is one of
// the project's. It changes neither the switch nor the owner of the watch.
func (c *Config) SetActionsDeploy(name string, d ActionsDeploy) error {
	d, err := d.normalize()
	if err != nil {
		return err
	}
	return c.editActionsDeploys(name, func(list []ActionsDeploy) ([]ActionsDeploy, error) {
		if i := slices.IndexFunc(list, func(x ActionsDeploy) bool { return x.Key() == d.Key() }); i >= 0 {
			list[i] = d
			return list, nil
		}
		if len(list) >= maxActionsDeploys {
			return nil, fmt.Errorf("the error watch takes at most %d workflows that deploy", maxActionsDeploys)
		}
		return append(list, d), nil
	})
}

// RemoveActionsDeploy removes the entry with the same key as d.
func (c *Config) RemoveActionsDeploy(name string, d ActionsDeploy) error {
	return c.editActionsDeploys(name, func(list []ActionsDeploy) ([]ActionsDeploy, error) {
		return slices.DeleteFunc(list, func(x ActionsDeploy) bool { return x.Key() == d.Key() }), nil
	})
}

func (c *Config) editActionsDeploys(name string, edit func([]ActionsDeploy) ([]ActionsDeploy, error)) error {
	name = strings.TrimSpace(name)
	c.mu.Lock()
	defer c.mu.Unlock()
	pc, ok := c.Projects[name]
	if !ok {
		return fmt.Errorf("project %q not found", name)
	}
	errs := ensureProjectErrors(pc.Errors)
	w := cmp.Or(errs.Watch, &ProjectErrorWatchConfig{})
	list, err := edit(w.ActionsDeploys)
	if err != nil {
		return err
	}
	if w.ActionsDeploys = list; w.empty() {
		w = nil
	}
	errs.Watch = w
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
