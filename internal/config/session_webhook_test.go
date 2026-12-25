package config

import "testing"

func TestCheckSessionWebhookURL(t *testing.T) {
	c := &Config{SessionWebhook: &SessionWebhookConfig{Enabled: true, AllowedHosts: []string{"hooks.example.com", "alt.example.com:8443", "*.example.net", "*.", ""}}}
	for raw, want := range map[string]bool{
		"https://hooks.example.com/x?t=1":      true,
		"https://HOOKS.example.com:443/x":      true,
		"https://alt.example.com:8443/":        true,
		"https://a.b.example.net/":             true,
		"https://alt.example.com/":             false,
		"https://hooks.example.com:22/":        false,
		"https://a.example.net:22/":            false,
		"https://example.net/":                 false,
		"https://badexample.net/":              false,
		"https://hooks.example.com.evil.io/":   false,
		"http://hooks.example.com/":            false,
		"https://hooks.example.com@evil.io/":   false,
		"https://u:p@hooks.example.com/":       false,
		"https://127.0.0.1/":                   false,
		"https://evil.io/hooks.example.com":    false,
		"https://evil.io\\@hooks.example.com/": false,
		"file:///etc/passwd":                   false,
		"":                                     false,
	} {
		if err := c.CheckSessionWebhookURL(raw); (err == nil) != want {
			t.Errorf("%q: %v", raw, err)
		}
	}
	for _, h := range []*SessionWebhookConfig{nil, {Enabled: true}, {AllowedHosts: []string{"hooks.example.com"}}} {
		c.SessionWebhook = h
		if c.SessionWebhookEnabled() || c.CheckSessionWebhookURL("https://hooks.example.com/") == nil {
			t.Errorf("on with %+v", h)
		}
	}
}
