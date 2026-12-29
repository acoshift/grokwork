package config

import (
	"cmp"
	"fmt"
	"runtime"
)

// ChecksConfig is what the checks of pull requests may use of this machine. Which
// projects have them is projects.<name>.checks.
type ChecksConfig struct {
	// Paused starts no new check. The ones that run go on.
	Paused bool `json:"paused,omitzero"`
	// MaxParallel is how many checks run at once. 0 means DefaultChecksParallel.
	MaxParallel int `json:"maxParallel,omitzero"`
	// CPUs are shared by the checks that run. 0 means half of the machine.
	CPUs int `json:"cpus,omitzero"`
	// CacheMaxGB is how large their build caches may grow. 0 means DefaultChecksCacheGB.
	CacheMaxGB int `json:"cacheMaxGB,omitzero"`
	// MinFreeGB is the disk space that must be free, or no check starts. 0 means
	// DefaultChecksMinFreeGB.
	MinFreeGB int `json:"minFreeGB,omitzero"`
}

const (
	DefaultChecksParallel  = 2
	DefaultChecksCacheGB   = 50
	DefaultChecksMinFreeGB = 20
)

func (c ChecksConfig) effective() ChecksConfig {
	c.MaxParallel = cmp.Or(c.MaxParallel, DefaultChecksParallel)
	c.CPUs = cmp.Or(c.CPUs, max(1, runtime.NumCPU()/2))
	c.CacheMaxGB = cmp.Or(c.CacheMaxGB, DefaultChecksCacheGB)
	c.MinFreeGB = cmp.Or(c.MinFreeGB, DefaultChecksMinFreeGB)
	return c
}

func (c ChecksConfig) check() error {
	for _, f := range []struct {
		label  string
		n, max int
	}{
		{"checks at once", c.MaxParallel, 32}, {"processor cores", c.CPUs, 1024},
		{"cache size", c.CacheMaxGB, 10_000}, {"free disk space", c.MinFreeGB, 100_000},
	} {
		if f.n < 1 || f.n > f.max {
			return fmt.Errorf("%s must be between 1 and %d", f.label, f.max)
		}
	}
	return nil
}

// ChecksSettings returns the limits in use.
func (c *Config) ChecksSettings() ChecksConfig {
	if c == nil {
		return ChecksConfig{}.effective()
	}
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.Checks.effective()
}

// SetChecksSettings sets the limits and persists.
func (c *Config) SetChecksSettings(in ChecksConfig) error {
	if err := in.check(); err != nil {
		return err
	}
	// What equals a default is not stored, so that it follows the default.
	def := ChecksConfig{}.effective()
	for _, f := range []struct{ v, def *int }{
		{&in.MaxParallel, &def.MaxParallel}, {&in.CPUs, &def.CPUs}, {&in.CacheMaxGB, &def.CacheMaxGB}, {&in.MinFreeGB, &def.MinFreeGB},
	} {
		if *f.v == *f.def {
			*f.v = 0
		}
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.Checks = in
	return c.saveLocked()
}

// ProjectChecks reports whether this machine runs the checks of the project's pull
// requests.
func (c *Config) ProjectChecks(name string) bool {
	if c == nil {
		return false
	}
	c.mu.RLock()
	defer c.mu.RUnlock()
	pc, ok := c.Projects[name]
	return ok && pc.Checks != nil && *pc.Checks
}

// ProjectChecksReport reports whether GitHub hears of the results of the project's
// checks on this machine.
func (c *Config) ProjectChecksReport(name string) bool {
	if c == nil {
		return false
	}
	c.mu.RLock()
	defer c.mu.RUnlock()
	pc, ok := c.Projects[name]
	return ok && pc.Checks != nil && *pc.Checks && pc.ChecksReport != nil && *pc.ChecksReport
}

// SetProjectChecks turns them on or off, and says whether GitHub hears of the results.
func (c *Config) SetProjectChecks(name string, enabled, report bool) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	pc, ok := c.Projects[name]
	if !ok {
		return fmt.Errorf("project %q not found", name)
	}
	pc.Checks, pc.ChecksReport = nil, nil
	if enabled {
		pc.Checks = new(true)
	}
	if report {
		pc.ChecksReport = new(true)
	}
	c.Projects[name] = pc
	return c.saveLocked()
}
