package web

import (
	"strings"
	"testing"
)

// The Coding agent row must render for either CLI: templates resolve fields at
// execution time, so a bad field inside a claude-only branch panics only once
// the default model is a Claude one.
func TestConfigHubShowsDefaultAgentAndModel(t *testing.T) {
	for _, tc := range []struct{ name, model, want string }{
		{"claude", "claude-opus-5-6-high", `<span class="drill-v">Claude · claude-opus-5-6-high</span>`},
		{"grok", "grok-4.6", `<span class="drill-v">Grok · grok-4.6</span>`},
		{"not set", "", `<span class="drill-v">No task model</span>`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv, cfg, _ := testServer(t)
			cfg.Model = tc.model
			hub := getBody(t, srv.Handler(), "/config")
			row := markupBetween(t, hub, `<a class="drill" href="/config/agent">`, "</a>")
			if !strings.Contains(row, tc.want) {
				t.Fatalf("coding agent row missing %q: %s", tc.want, row)
			}
		})
	}
}
