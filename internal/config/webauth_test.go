package config

import (
	"encoding/json"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestResolveWebRoleOrder(t *testing.T) {
	in := RoleResolveInput{
		AdminIDs:       []string{"admin-1"},
		MemberIDs:      []string{"member-1", "admin-1"}, // admin still wins
		ViewerIDs:      []string{"viewer-1"},
		ProjectUserIDs: []string{"allow-1"},
	}
	cases := []struct {
		id   string
		role WebRole
		ok   bool
	}{
		{"admin-1", WebRoleAdmin, true},
		{"member-1", WebRoleMember, true},
		{"viewer-1", WebRoleViewer, true},
		{"allow-1", WebRoleMember, true},
		{"unknown", WebRoleNone, false},
		{"", WebRoleNone, false},
	}
	for _, tc := range cases {
		role, ok := ResolveWebRole(tc.id, in)
		if role != tc.role || ok != tc.ok {
			t.Fatalf("id=%q got (%q,%v) want (%q,%v)", tc.id, role, ok, tc.role, tc.ok)
		}
	}
}

func TestResolveWebRoleAllowedUserSet(t *testing.T) {
	role, ok := ResolveWebRole("u9", RoleResolveInput{
		ProjectUserSet: map[string]struct{}{"u9": {}},
	})
	if !ok || role != WebRoleMember {
		t.Fatalf("got %q %v", role, ok)
	}
}

func TestRoleAtLeast(t *testing.T) {
	if !RoleAtLeast(WebRoleAdmin, WebRoleMember) {
		t.Fatal("admin should satisfy member")
	}
	if RoleAtLeast(WebRoleViewer, WebRoleMember) {
		t.Fatal("viewer should not satisfy member")
	}
	if !RoleAtLeast(WebRoleMember, WebRoleViewer) {
		t.Fatal("member should satisfy viewer")
	}
}

// writeStartConfig writes a config file with one project and the given settings, without
// anything from the environment of whoever runs the test.
func writeStartConfig(t *testing.T, settings map[string]any) string {
	t.Helper()
	for _, key := range []string{
		"DISCORD_BOT_TOKEN", "DISCORD_CLIENT_SECRET", "GROK_WORK_DISCORD_CLIENT_SECRET",
		"GITHUB_CLIENT_SECRET", "GROK_WORK_GITHUB_CLIENT_SECRET", "GOOGLE_CLIENT_SECRET", "GROK_WORK_GOOGLE_CLIENT_SECRET",
		"GROK_WORK_HTTP_LISTEN", "GROK_WORK_PUBLIC_BASE_URL", "GROK_WORK_BOOTSTRAP_ADMIN_DISCORD_ID",
	} {
		t.Setenv(key, "")
	}
	dir := t.TempDir()
	all := map[string]any{"projects": map[string]string{"p": dir}}
	maps.Copy(all, settings)
	raw, err := json.Marshal(all)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "config.json")
	if err := os.WriteFile(path, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GROK_WORK_CONFIG", path)
	return path
}

func TestLoginIsOnByDefault(t *testing.T) {
	login := map[string]any{"github": map[string]string{"clientId": "id", "clientSecret": "secret"}}
	for name, settings := range map[string]map[string]any{
		"no webAuth":      {},
		"null":            {"webAuth": nil},
		"without enabled": {"webAuth": map[string]any{"memberDiscordIds": []string{"1"}}},
	} {
		t.Run(name, func(t *testing.T) {
			writeStartConfig(t, settings)
			_, err := Load()
			if err == nil {
				t.Fatal("it started without a login")
			}
			if !containsAll(err.Error(), "webAuth.providers.github", "webPublicBaseURL", "adminDiscordIds", "docs/login.md", `"webAuth": {"enabled": false}`) {
				t.Fatalf("message: %v", err)
			}
		})
	}
	t.Run("set up without enabled", func(t *testing.T) {
		writeStartConfig(t, map[string]any{
			"webPublicBaseURL": "http://127.0.0.1:8787",
			"webAuth":          map[string]any{"adminDiscordIds": []string{"github:1"}, "providers": login},
		})
		cfg, err := Load()
		if err != nil {
			t.Fatal(err)
		}
		if !cfg.WebAuthEnabled() || cfg.DiscordEnabled() || cfg.OAuthProviderConfigured(ActorKindDiscord) {
			t.Fatal("want login on, with GitHub only, and no Discord")
		}
	})
}

// The app writes the whole file each time somebody saves a setting.
func TestLoginTurnedOffStaysOff(t *testing.T) {
	writeStartConfig(t, map[string]any{"webAuth": map[string]any{"enabled": false}})
	for range 2 {
		cfg, err := Load()
		if err != nil {
			t.Fatal(err)
		}
		if cfg.WebAuthEnabled() || cfg.Snapshot().WebAuthEnabled {
			t.Fatal("login is on")
		}
		if err := cfg.SetAutoFixCI(true, 3); err != nil {
			t.Fatal(err)
		}
	}
}

// Without a token the Discord client id cannot be read from it.
func TestDiscordLoginWithoutABot(t *testing.T) {
	settings := map[string]any{
		"discordClientSecret": "secret",
		"webPublicBaseURL":    "http://127.0.0.1:8787",
		"webAuth":             map[string]any{"adminDiscordIds": []string{"1"}},
	}
	writeStartConfig(t, settings)
	if _, err := Load(); err == nil || !strings.Contains(err.Error(), "discordClientId") {
		t.Fatalf("err=%v", err)
	}
	settings["discordClientId"] = "424242424242424242"
	writeStartConfig(t, settings)
	cfg, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.DiscordEnabled() || !cfg.OAuthProviderConfigured(ActorKindDiscord) {
		t.Fatal("login with Discord must work without the bot")
	}
}

func TestDiscordIsOffWithoutAToken(t *testing.T) {
	off := map[string]any{"enabled": false}
	channels := map[string]string{"c1": "p"}
	for _, tc := range []struct {
		name     string
		settings map[string]any
		env      string
		on       bool
		channels int
	}{
		{"no token and no channels", map[string]any{"webAuth": off}, "", false, 0},
		{"the sample token", map[string]any{"webAuth": off, "discordToken": "YOUR_BOT_TOKEN"}, "", false, 0},
		{"only spaces", map[string]any{"webAuth": off, "discordToken": "  "}, "", false, 0},
		{"channels without a token stay", map[string]any{"webAuth": off, "channels": channels}, "", false, 1},
		{"a token", map[string]any{"webAuth": off, "discordToken": "tok", "channels": channels}, "", true, 1},
		{"a token from the environment", map[string]any{"webAuth": off, "discordToken": "YOUR_BOT_TOKEN"}, "tok", true, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			writeStartConfig(t, tc.settings)
			t.Setenv("DISCORD_BOT_TOKEN", tc.env)
			cfg, err := Load()
			if err != nil {
				t.Fatal(err)
			}
			if cfg.DiscordEnabled() != tc.on || cfg.ChannelCount() != tc.channels {
				t.Fatalf("on=%v channels=%d", cfg.DiscordEnabled(), cfg.ChannelCount())
			}
		})
	}
}

func TestWebAuthEnabledRequiresFields(t *testing.T) {
	dir := t.TempDir()
	projDir := filepath.Join(dir, "p")
	if err := os.MkdirAll(projDir, 0o755); err != nil {
		t.Fatal(err)
	}
	cfgPath := filepath.Join(dir, "config.json")
	raw, _ := json.Marshal(map[string]any{
		"discordToken":    "test-token",
		"discordClientId": "111",
		"allowedUserIds":  []string{"u1"},
		"projects":        map[string]string{"p": projDir},
		"channels":        map[string]string{"c": "p"},
		"webAuth":         map[string]any{"enabled": true},
	})
	if err := os.WriteFile(cfgPath, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GROK_WORK_CONFIG", "")
	t.Setenv("GROK_WORK_CONFIG", cfgPath)
	t.Setenv("DISCORD_BOT_TOKEN", "")
	t.Setenv("DISCORD_CLIENT_SECRET", "")
	t.Setenv("GROK_WORK_DISCORD_CLIENT_SECRET", "")
	t.Setenv("GROK_WORK_SESSION_SECRET", "")
	t.Setenv("GROK_WORK_PUBLIC_BASE_URL", "")
	t.Setenv("GROK_WORK_BOOTSTRAP_ADMIN_DISCORD_ID", "")

	_, err := Load()
	if err == nil {
		t.Fatal("expected Load to fail when webAuth enabled without secrets")
	}
	if !containsAll(err.Error(), "discordClientSecret", "webPublicBaseURL", "adminDiscordIds") {
		t.Fatalf("error should list missing fields: %v", err)
	}
	if strings.Contains(err.Error(), "sessionSecret") {
		t.Fatalf("sessionSecret should be optional: %v", err)
	}
}

func TestWebAuthEnabledWithBootstrapEnv(t *testing.T) {
	dir := t.TempDir()
	projDir := filepath.Join(dir, "p")
	if err := os.MkdirAll(projDir, 0o755); err != nil {
		t.Fatal(err)
	}
	cfgPath := filepath.Join(dir, "config.json")
	raw, _ := json.Marshal(map[string]any{
		"discordToken":        "test-token",
		"discordClientId":     "424242424242424242",
		"discordClientSecret": "sec",
		"webPublicBaseURL":    "http://127.0.0.1:8787",
		"allowedUserIds":      []string{"u1"},
		"projects":            map[string]string{"p": projDir},
		"channels":            map[string]string{"c": "p"},
		"webAuth": map[string]any{
			"enabled":       true,
			"sessionSecret": "sess-secret-32chars-minimum!!!!",
		},
	})
	if err := os.WriteFile(cfgPath, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GROK_WORK_CONFIG", "")
	t.Setenv("GROK_WORK_CONFIG", cfgPath)
	t.Setenv("DISCORD_BOT_TOKEN", "")
	t.Setenv("GROK_WORK_BOOTSTRAP_ADMIN_DISCORD_ID", "admin-bootstrap")

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if !cfg.WebAuthEnabled() {
		t.Fatal("want enabled")
	}
	admins := cfg.WebAuthAdminIDs()
	if len(admins) != 1 || admins[0] != "admin-bootstrap" {
		t.Fatalf("admins=%v", admins)
	}
	role, ok := cfg.ResolveWebRoleForConfig("admin-bootstrap")
	if !ok || role != WebRoleAdmin {
		t.Fatalf("bootstrap admin role=%q ok=%v", role, ok)
	}
	// Persist round-trip keeps webAuth.
	if err := cfg.Save(); err != nil {
		t.Fatal(err)
	}
	disk, err := os.ReadFile(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	if !containsAll(string(disk), `"enabled": true`, "webPublicBaseURL") {
		t.Fatalf("save missing webAuth fields: %s", disk)
	}
}

func containsAll(s string, parts ...string) bool {
	for _, p := range parts {
		if !strings.Contains(s, p) {
			return false
		}
	}
	return true
}
