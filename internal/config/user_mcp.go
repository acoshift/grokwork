package config

import "fmt"

// UserMCPConfig is the external-agent MCP flag. Login tokens themselves live
// in data/login-tokens.json, not here. Independent of api.enabled and agentMCP.
type UserMCPConfig struct {
	Enabled bool `json:"enabled"`
}

// UserMCPEnabled reports whether POST /mcp/user should accept grokwork-user MCP.
// Nil or omitted config is off (fail-closed).
func (c *Config) UserMCPEnabled() bool {
	if c == nil {
		return false
	}
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.UserMCP != nil && c.UserMCP.Enabled
}

// SetUserMCPEnabled persists userMCP.enabled. Used by tests and (later) admin UI.
func (c *Config) SetUserMCPEnabled(on bool) error {
	if c == nil {
		return fmt.Errorf("nil config")
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.UserMCP == nil {
		c.UserMCP = &UserMCPConfig{}
	}
	c.UserMCP.Enabled = on
	return c.saveLocked()
}

func cloneUserMCP(u *UserMCPConfig) *UserMCPConfig {
	if u == nil {
		return nil
	}
	out := *u
	return &out
}
