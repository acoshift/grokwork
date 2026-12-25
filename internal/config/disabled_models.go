package config

import (
	"fmt"
	"slices"
	"strings"

	"github.com/acoshift/grokwork/internal/grokrun"
)

// ModelAllowed reports whether a new session may run on name. Empty is always
// allowed (the CLI picks). A name that is not on the denylist is allowed even
// when it is uncurated — RequestedAgentCLI still refuses uncurated names on its
// own, so this predicate does not have to.
func (c *Config) ModelAllowed(name string) bool {
	if c == nil {
		return true
	}
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.modelAllowedLocked(name)
}

func (c *Config) modelAllowedLocked(name string) bool {
	name = strings.TrimSpace(name)
	if name == "" {
		return true
	}
	return !slices.Contains(c.DisabledModels, name)
}

// DisabledModelNames is a copy of the denylist. Empty means none disabled.
func (c *Config) DisabledModelNames() []string {
	if c == nil {
		return nil
	}
	c.mu.RLock()
	defer c.mu.RUnlock()
	return slices.Clone(c.DisabledModels)
}

// SetDisabledModels replaces the whole denylist and persists it.
func (c *Config) SetDisabledModels(names []string) error {
	if c == nil {
		return fmt.Errorf("nil config")
	}
	clean := normalizeDisabledModels(names)
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(clean) == 0 {
		c.DisabledModels = nil
	} else {
		c.DisabledModels = clean
	}
	return c.saveLocked()
}

func normalizeDisabledModels(in []string) []string {
	seen := map[string]struct{}{}
	var out []string
	for _, name := range in {
		name = strings.TrimSpace(name)
		if name == "" || !grokrun.IsKnownModel(name) {
			continue
		}
		if _, ok := seen[name]; ok {
			continue
		}
		seen[name] = struct{}{}
		out = append(out, name)
	}
	slices.Sort(out)
	return out
}
