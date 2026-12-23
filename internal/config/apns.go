package config

import (
	"fmt"
	"strings"
)

// APNsConfig is token-based Apple Push Notification service credentials.
// The operator holds the .p8; KeyFile is a host path, never the key bytes.
// Nil/omitted/disabled means no push. Default off.
type APNsConfig struct {
	Enabled  bool   `json:"enabled"`
	TeamID   string `json:"teamId,omitempty"`
	KeyID    string `json:"keyId,omitempty"`
	BundleID string `json:"bundleId,omitempty"`
	KeyFile  string `json:"keyFile,omitempty"`
	Sandbox  bool   `json:"sandbox,omitempty"`
}

// APNsEnabled reports whether the host should send APNs. Incomplete
// credentials count as off so a half-filled block cannot start pushing.
func (c *Config) APNsEnabled() bool {
	cfg := c.APNsSnapshot()
	return cfg.Enabled && cfg.TeamID != "" && cfg.KeyID != "" && cfg.BundleID != "" && cfg.KeyFile != ""
}

// APNsSnapshot returns a copy of the APNs block (including KeyFile path).
// Callers that render config to a client must drop KeyFile contents and
// treat the path as operator-only; the user API GET omits the path.
func (c *Config) APNsSnapshot() APNsConfig {
	if c == nil {
		return APNsConfig{}
	}
	c.mu.RLock()
	defer c.mu.RUnlock()
	if c.APNs == nil {
		return APNsConfig{}
	}
	return *c.APNs
}

// SetAPNs persists the APNs block. Empty KeyFile keeps the previous path
// so an admin form can rotate team/key/bundle without re-pasting the path.
func (c *Config) SetAPNs(in APNsConfig) error {
	if c == nil {
		return fmt.Errorf("nil config")
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	prev := APNsConfig{}
	if c.APNs != nil {
		prev = *c.APNs
	}
	in.TeamID = strings.TrimSpace(in.TeamID)
	in.KeyID = strings.TrimSpace(in.KeyID)
	in.BundleID = strings.TrimSpace(in.BundleID)
	in.KeyFile = strings.TrimSpace(in.KeyFile)
	if in.KeyFile == "" {
		in.KeyFile = prev.KeyFile
	}
	c.APNs = &in
	return c.saveLocked()
}

func cloneAPNs(a *APNsConfig) *APNsConfig {
	if a == nil {
		return nil
	}
	out := *a
	return &out
}
