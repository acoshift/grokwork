package config

import (
	"encoding/json/v2"
)

// GrokBuildHookConfig lets grokwork wake a Grok Build agent when a session it
// follows goes idle. Each person's wakes use the Cursor API key they saved, so
// it needs no list of people. Nil, here or in Enabled, means on.
type GrokBuildHookConfig struct {
	Enabled *bool `json:"enabled,omitempty"`
}

// GrokBuildHookEnabled reports whether the hook is on. It says nothing about a
// key; see bot.GrokBuildWakeAllowed.
func (c *Config) GrokBuildHookEnabled() bool {
	if c == nil {
		return false
	}
	c.mu.RLock()
	defer c.mu.RUnlock()
	h := c.GrokBuildHook
	return h == nil || h.Enabled == nil || *h.Enabled
}

func cloneGrokBuildHook(h *GrokBuildHookConfig) *GrokBuildHookConfig {
	if h == nil {
		return nil
	}
	return &GrokBuildHookConfig{Enabled: cloneBoolPtr(h.Enabled)}
}

// legacyGrokBuildHookSettings names the removed host key and user list settings
// that are still set. It reads the raw bytes because Config has no such fields.
func legacyGrokBuildHookSettings(raw []byte) []string {
	var top struct {
		Hook struct {
			APIKey  string   `json:"apiKey"`
			UserIDs []string `json:"userIds"`
		} `json:"grokBuildHook"`
	}
	_ = json.Unmarshal(raw, &top) // the real parse already reported a bad file
	var out []string
	if top.Hook.APIKey != "" {
		out = append(out, "grokBuildHook.apiKey")
	}
	if len(top.Hook.UserIDs) > 0 {
		out = append(out, "grokBuildHook.userIds")
	}
	if EnvWork("CURSOR_API_KEY") != "" {
		out = append(out, "GROK_WORK_CURSOR_API_KEY")
	}
	return out
}
