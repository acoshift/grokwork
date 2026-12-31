package config

import (
	"errors"
	"fmt"
	"math"
	"strings"
)

// What happens when a project reaches its spending limit.
const (
	SpendLimitWarn = "warn"
	SpendLimitStop = "stop"
)

// ProjectSpendLimit is what the agents of a project may cost in one UTC month.
type ProjectSpendLimit struct {
	// MonthlyUSD is a pointer because no limit and a limit of nothing are different.
	// nil is no limit.
	MonthlyUSD *float64 `json:"monthlyUsd,omitempty"`
	// AtLimit is SpendLimitWarn or SpendLimitStop. Empty means SpendLimitWarn.
	AtLimit string `json:"atLimit,omitempty"`
}

// Stops reports whether new agent work is refused at the limit.
func (l ProjectSpendLimit) Stops() bool { return l.AtLimit == SpendLimitStop }

// value is a copy of l, and the zero value for no limit.
func (l *ProjectSpendLimit) value() ProjectSpendLimit {
	if l == nil {
		return ProjectSpendLimit{}
	}
	return *cloneSpendLimit(l)
}

func cloneSpendLimit(l *ProjectSpendLimit) *ProjectSpendLimit {
	if l == nil {
		return nil
	}
	return &ProjectSpendLimit{MonthlyUSD: cloneFloatPtr(l.MonthlyUSD), AtLimit: l.AtLimit}
}

// normalizeSpendLimit returns nil when no amount is set. A bad value is an error and
// not ignored: a limit that does nothing looks just like one that is not reached.
func normalizeSpendLimit(l *ProjectSpendLimit) (*ProjectSpendLimit, error) {
	if l == nil {
		return nil, nil
	}
	out := ProjectSpendLimit{MonthlyUSD: cloneFloatPtr(l.MonthlyUSD), AtLimit: strings.ToLower(strings.TrimSpace(l.AtLimit))}
	switch out.AtLimit {
	case "", SpendLimitWarn, SpendLimitStop:
	default:
		return nil, fmt.Errorf("spendLimit.atLimit must be %q or %q, not %q", SpendLimitWarn, SpendLimitStop, l.AtLimit)
	}
	if out.MonthlyUSD == nil {
		return nil, nil
	}
	if v := *out.MonthlyUSD; v <= 0 || math.IsNaN(v) || math.IsInf(v, 0) {
		return nil, errors.New("the spending limit must be more than 0 dollars: leave it empty for no limit")
	}
	return &out, nil
}

// ProjectSpendLimit returns the spending limit of a project. ok is false when it has
// none, and then nothing about its spending is checked.
func (c *Config) ProjectSpendLimit(name string) (limit ProjectSpendLimit, ok bool) {
	if c == nil {
		return limit, false
	}
	c.mu.RLock()
	defer c.mu.RUnlock()
	l := c.Projects[strings.TrimSpace(name)].SpendLimit
	if l == nil || l.MonthlyUSD == nil {
		return limit, false
	}
	return l.value(), true
}

// SetProjectSpendLimit sets the limit and persists it. A nil amount removes it.
func (c *Config) SetProjectSpendLimit(name string, monthlyUSD *float64, atLimit string) error {
	name = strings.TrimSpace(name)
	limit, err := normalizeSpendLimit(&ProjectSpendLimit{MonthlyUSD: monthlyUSD, AtLimit: atLimit})
	if err != nil {
		return err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	pc, ok := c.Projects[name]
	if !ok {
		return fmt.Errorf("project %q not found", name)
	}
	pc.SpendLimit = limit
	c.Projects[name] = pc
	return c.saveLocked()
}
