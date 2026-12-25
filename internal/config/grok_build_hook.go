package config

import (
	"slices"
	"strings"
)

// GrokBuildHookConfig lets grokwork wake a Grok Build agent when a session it
// follows goes idle. Nil means off.
//
// APIKey is the host's key, used for accounts that saved none of their own. It
// can message every agent its owner has, so UserIDs names who may set a wake.
// An empty list allows nobody.
type GrokBuildHookConfig struct {
	Enabled bool     `json:"enabled"`
	APIKey  string   `json:"apiKey,omitempty"`
	UserIDs []string `json:"userIds,omitempty"`
}

// GrokBuildAPIKey returns the host's Cursor API key: config, else
// GROK_WORK_CURSOR_API_KEY. Agent children never see that name, because
// grokrun strips GROK_WORK_*.
func (c *Config) GrokBuildAPIKey() string {
	if c == nil {
		return ""
	}
	c.mu.RLock()
	defer c.mu.RUnlock()
	if c.GrokBuildHook != nil {
		if k := strings.TrimSpace(c.GrokBuildHook.APIKey); k != "" {
			return k
		}
	}
	return EnvWork("CURSOR_API_KEY")
}

// GrokBuildHookAllowed reports whether the hook is on for this account. It says
// nothing about a key; see bot.GrokBuildWakeAllowed.
func (c *Config) GrokBuildHookAllowed(actorID string) bool {
	if c == nil || strings.TrimSpace(actorID) == "" {
		return false
	}
	c.mu.RLock()
	defer c.mu.RUnlock()
	h := c.GrokBuildHook
	return h != nil && h.Enabled && containsID(h.UserIDs, actorID)
}

func cloneGrokBuildHook(h *GrokBuildHookConfig) *GrokBuildHookConfig {
	if h == nil {
		return nil
	}
	out := *h
	out.UserIDs = slices.Clone(h.UserIDs)
	return &out
}
