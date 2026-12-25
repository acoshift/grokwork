package config

import (
	"errors"
	"net/url"
	"slices"
	"strings"
)

// SessionWebhookConfig lets people have grokwork POST to a URL of theirs each
// time a session goes idle. Nil means off.
//
// AllowedHosts limits where this host will send: "hooks.example.com" (with
// ":port" when it is not 443) or "*.example.com" for every name below it.
// Without the list any member could make the server call internal services, so
// an empty one allows nothing.
type SessionWebhookConfig struct {
	Enabled      bool     `json:"enabled"`
	AllowedHosts []string `json:"allowedHosts,omitempty"`
}

// SessionWebhookEnabled reports whether session webhooks can be set.
func (c *Config) SessionWebhookEnabled() bool {
	if c == nil {
		return false
	}
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.SessionWebhook.on()
}

func (h *SessionWebhookConfig) on() bool {
	return h != nil && h.Enabled && len(h.AllowedHosts) > 0
}

// CheckSessionWebhookURL returns why raw may not be called, or nil. Its errors
// never quote the URL, which can hold a secret.
func (c *Config) CheckSessionWebhookURL(raw string) error {
	c.mu.RLock()
	defer c.mu.RUnlock()
	if !c.SessionWebhook.on() {
		return errors.New("session webhooks are off")
	}
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || u.Fragment != "" || len(raw) > 2000 {
		return errors.New("url must be an https URL without a user name or fragment")
	}
	host := strings.TrimSuffix(strings.ToLower(u.Host), ":443")
	if !slices.ContainsFunc(c.SessionWebhook.AllowedHosts, func(allowed string) bool {
		allowed = strings.TrimSuffix(strings.ToLower(strings.TrimSpace(allowed)), ":443")
		if below, ok := strings.CutPrefix(allowed, "*."); ok {
			return below != "" && strings.HasSuffix(host, "."+below)
		}
		return allowed != "" && host == allowed
	}) {
		return errors.New("this server may not send to that host: an admin must add it to sessionWebhook.allowedHosts")
	}
	return nil
}

func cloneSessionWebhook(h *SessionWebhookConfig) *SessionWebhookConfig {
	if h == nil {
		return nil
	}
	out := *h
	out.AllowedHosts = slices.Clone(h.AllowedHosts)
	return &out
}
