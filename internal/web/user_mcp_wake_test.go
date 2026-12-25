package web

import (
	"strings"
	"testing"

	"github.com/acoshift/grokwork/internal/config"
	"github.com/acoshift/grokwork/internal/sessionstore"
)

func TestUserMCPSessionWake(t *testing.T) {
	const agent = "bc-00000000-0000-0000-0000-000000000001"
	srv, cfg, _ := fixEnabledServer(t)
	enableUserMCP(t, cfg)
	secret := mintMemberLoginToken(t, srv)
	if err := srv.sessions.Set("w_wake", sessionstore.Entry{Project: "proj"}); err != nil {
		t.Fatal(err)
	}
	if err := srv.sessions.Set("w_hidden", sessionstore.Entry{Project: "not-visible"}); err != nil {
		t.Fatal(err)
	}
	listed := func() bool {
		return strings.Contains(mcpRPC(t, srv, secret, "tools/list", nil).Body.String(), `"session_wake"`)
	}
	args := map[string]any{"sessionId": "w_wake", "agentId": agent}

	// Off, then on for somebody else: the tool does not exist.
	for _, hook := range []*config.GrokBuildHookConfig{nil, {Enabled: true, APIKey: "test-key", UserIDs: []string{"someone-else"}}} {
		cfg.GrokBuildHook = hook
		if _, isErr, _ := mcpTool(t, srv, secret, "session_wake", args); !isErr || listed() {
			t.Fatalf("session_wake offered with hook=%+v", hook)
		}
	}
	if e, _ := srv.sessions.Get("w_wake"); e.WakeAgentID != "" {
		t.Fatal("a refused call set the wake")
	}

	cfg.GrokBuildHook = &config.GrokBuildHookConfig{Enabled: true, APIKey: "test-key", UserIDs: []string{"member-1"}}
	if !listed() {
		t.Fatal("session_wake not listed")
	}
	out, isErr, w := mcpTool(t, srv, secret, "session_wake", args)
	if isErr || out["wake"] != true || out["idle"] != true {
		t.Fatalf("out=%v body=%s", out, w.Body.String())
	}
	if e, _ := srv.sessions.Get("w_wake"); e.WakeAgentID != agent || e.WakeActorID != "member-1" {
		t.Fatalf("entry=%+v", e)
	}
	for _, bad := range []map[string]any{
		{"sessionId": "w_wake", "agentId": "../../v1/me"},
		{"sessionId": "w_hidden", "agentId": agent},
		{"sessionId": "w_missing", "agentId": agent},
	} {
		if _, isErr, _ := mcpTool(t, srv, secret, "session_wake", bad); !isErr {
			t.Fatalf("accepted %v", bad)
		}
	}
	if _, isErr, _ := mcpTool(t, srv, secret, "session_wake", map[string]any{"sessionId": "w_wake"}); isErr {
		t.Fatal("clear refused")
	}
	if e, _ := srv.sessions.Get("w_wake"); e.WakeAgentID != "" || e.WakeActorID != "" {
		t.Fatalf("not cleared: %+v", e)
	}
}
