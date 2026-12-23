package config

import "fmt"

// UserAPIConfig is the signed-in human JSON API flag. Login tokens themselves
// live in data/login-tokens.json, not here. Independent of userMCP.enabled
// and api.enabled: the iOS app speaks REST, not MCP.
type UserAPIConfig struct {
	Enabled bool `json:"enabled"`
}

// UserAPIEnabled reports whether /api/user/v1 should accept gl_ Bearer.
// Nil or omitted config is off (fail-closed). webAuth is checked by the
// HTTP gate, not here.
func (c *Config) UserAPIEnabled() bool {
	if c == nil {
		return false
	}
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.UserAPI != nil && c.UserAPI.Enabled
}

// SetUserAPIEnabled persists userAPI.enabled.
func (c *Config) SetUserAPIEnabled(on bool) error {
	if c == nil {
		return fmt.Errorf("nil config")
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.UserAPI == nil {
		c.UserAPI = &UserAPIConfig{}
	}
	c.UserAPI.Enabled = on
	return c.saveLocked()
}

func cloneUserAPI(u *UserAPIConfig) *UserAPIConfig {
	if u == nil {
		return nil
	}
	out := *u
	return &out
}
