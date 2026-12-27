package web

import (
	"encoding/json"
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"github.com/acoshift/grokwork/internal/apitoken"
	"github.com/acoshift/grokwork/internal/config"
	"github.com/acoshift/grokwork/internal/deploy"
)

func mintAdminLoginToken(t *testing.T, srv *Server) string {
	t.Helper()
	sid, _, err := srv.LoginAs("admin-1", "Admin", config.WebRoleAdmin)
	if err != nil {
		t.Fatal(err)
	}
	h := srv.Handler()
	return createLoginToken(t, h, sid, csrfFor(t, h, sid), "")
}

func TestUserMCPMemberCannotConfigProjectDisabled(t *testing.T) {
	f := newAuthFixture(t, nil)
	enableUserMCP(t, f.cfg)
	secret := mintMemberLoginToken(t, f.srv)

	list := mcpRPC(t, f.srv, secret, "tools/list", nil)
	if list.Code != 200 {
		t.Fatalf("tools/list status=%d body=%s", list.Code, list.Body.String())
	}
	if strings.Contains(list.Body.String(), `"config_project_disabled"`) {
		t.Fatalf("member tools/list leaked config_project_disabled: %s", list.Body.String())
	}

	out, isErr, w := mcpTool(t, f.srv, secret, "config_project_disabled", map[string]any{
		"project": "proj", "disabled": true,
	})
	if w.Code != 200 {
		t.Fatalf("config_project_disabled HTTP status=%d", w.Code)
	}
	if !isErr {
		t.Fatalf("member config_project_disabled succeeded: %v", out)
	}
	if errText, _ := out["error"].(string); errText != "forbidden" {
		t.Fatalf("member config_project_disabled error=%q want forbidden", errText)
	}
	if f.cfg.ProjectDisabled("proj") {
		t.Fatal("member call must not toggle project disabled")
	}
}

func TestUserMCPAdminCanToggleProjectDisabled(t *testing.T) {
	f := newAuthFixture(t, nil)
	enableUserMCP(t, f.cfg)
	secret := mintAdminLoginToken(t, f.srv)

	list := mcpRPC(t, f.srv, secret, "tools/list", nil)
	if list.Code != 200 {
		t.Fatalf("tools/list status=%d body=%s", list.Code, list.Body.String())
	}
	if !strings.Contains(list.Body.String(), `"config_project_disabled"`) {
		t.Fatalf("admin tools/list missing config_project_disabled: %s", list.Body.String())
	}

	if f.cfg.ProjectDisabled("proj") {
		t.Fatal("fixture project must start enabled")
	}
	out, isErr, w := mcpTool(t, f.srv, secret, "config_project_disabled", map[string]any{
		"project": "proj", "disabled": true,
	})
	if w.Code != 200 || isErr {
		t.Fatalf("admin disable status=%d err=%v body=%s out=%v", w.Code, isErr, w.Body.String(), out)
	}
	if !f.cfg.ProjectDisabled("proj") {
		t.Fatal("admin config_project_disabled did not set disabled")
	}
	if disabled, _ := out["disabled"].(bool); !disabled {
		t.Fatalf("result disabled=%v", out["disabled"])
	}

	out, isErr, w = mcpTool(t, f.srv, secret, "config_project_disabled", map[string]any{
		"project": "proj", "disabled": false,
	})
	if w.Code != 200 || isErr {
		t.Fatalf("admin enable status=%d err=%v body=%s out=%v", w.Code, isErr, w.Body.String(), out)
	}
	if f.cfg.ProjectDisabled("proj") {
		t.Fatal("admin config_project_disabled did not clear disabled")
	}

	text := auditText(t, f.srv.audit.Dir())
	if !strings.Contains(text, `"source":"user-mcp"`) {
		t.Fatalf("audit missing source=user-mcp: %s", text)
	}
	if !strings.Contains(text, "config.set_project_disabled") {
		t.Fatalf("audit missing config.set_project_disabled: %s", text)
	}
	if strings.Contains(text, f.cfg.Projects["proj"].Path) {
		t.Fatalf("audit leaked project path: %s", text)
	}
}

func TestUserMCPMemberCannotConfigGet(t *testing.T) {
	f := newAuthFixture(t, nil)
	enableUserMCP(t, f.cfg)
	secret := mintMemberLoginToken(t, f.srv)

	list := mcpRPC(t, f.srv, secret, "tools/list", nil)
	if list.Code != 200 {
		t.Fatalf("tools/list status=%d body=%s", list.Code, list.Body.String())
	}
	if strings.Contains(list.Body.String(), `"config_get"`) {
		t.Fatalf("member tools/list leaked config_get: %s", list.Body.String())
	}

	out, isErr, w := mcpTool(t, f.srv, secret, "config_get", nil)
	if w.Code != 200 {
		t.Fatalf("config_get HTTP status=%d", w.Code)
	}
	if !isErr {
		t.Fatalf("member config_get succeeded: %v", out)
	}
	if errText, _ := out["error"].(string); errText != "forbidden" {
		t.Fatalf("member config_get error=%q want forbidden", errText)
	}
}

func TestUserMCPAdminCanConfigGet(t *testing.T) {
	const discordSecret = "discord-secret-xyz-never-return"
	const clientSecret = "oauth-client-secret-never-return"
	f := newAuthFixture(t, func(cfg *config.Config) {
		cfg.DiscordToken = discordSecret
		cfg.DiscordClientSecret = clientSecret
	})
	enableUserMCP(t, f.cfg)
	secret := mintAdminLoginToken(t, f.srv)

	out, isErr, w := mcpTool(t, f.srv, secret, "config_get", nil)
	if w.Code != 200 || isErr {
		t.Fatalf("admin config_get status=%d err=%v body=%s out=%v", w.Code, isErr, w.Body.String(), out)
	}
	raw, err := json.Marshal(out)
	if err != nil {
		t.Fatal(err)
	}
	body := string(raw)
	for _, leak := range []string{discordSecret, clientSecret, "discordToken", "discordClientSecret", "sessionSecret", "tokenHash"} {
		if strings.Contains(body, leak) {
			t.Fatalf("config_get leaked %q: %s", leak, body)
		}
	}
	projects, _ := out["projects"].([]any)
	if len(projects) == 0 {
		t.Fatalf("admin config_get missing projects: %v", out)
	}
	first, _ := projects[0].(map[string]any)
	if first["name"] != "proj" {
		t.Fatalf("project name=%v", first["name"])
	}
	if _, hasPath := first["path"]; hasPath {
		t.Fatalf("config_get included project path: %v", first)
	}
}

func TestUserMCPDeployTriggerHiddenWhenFeatureOff(t *testing.T) {
	f := newAuthFixture(t, nil)
	enableUserMCP(t, f.cfg)
	if f.cfg.FeatureDeploy() {
		t.Fatal("fixture must start with deploy feature off")
	}
	secret := mintMemberLoginToken(t, f.srv)

	list := mcpRPC(t, f.srv, secret, "tools/list", nil)
	if list.Code != 200 {
		t.Fatalf("tools/list status=%d body=%s", list.Code, list.Body.String())
	}
	if strings.Contains(list.Body.String(), `"deploy_trigger"`) {
		t.Fatalf("deploy_trigger visible while feature off: %s", list.Body.String())
	}

	out, isErr, w := mcpTool(t, f.srv, secret, "deploy_trigger", map[string]any{
		"project": "proj",
		"env":     "dev",
		"service": "web",
	})
	if w.Code != 200 {
		t.Fatalf("deploy_trigger HTTP status=%d", w.Code)
	}
	if !isErr {
		t.Fatalf("deploy_trigger succeeded with feature off: %v", out)
	}
	if errText, _ := out["error"].(string); errText != "not found" {
		t.Fatalf("deploy_trigger error=%q want not found", errText)
	}
}

func TestUserMCPAPITokensListHasNoTokenHash(t *testing.T) {
	f := newAuthFixture(t, nil)
	enableUserMCP(t, f.cfg)
	wire, rec := mintAPIToken(t, f.srv, apitoken.CapsMask{StartSessions: true})
	secret := mintAdminLoginToken(t, f.srv)

	out, isErr, w := mcpTool(t, f.srv, secret, "api_tokens_list", nil)
	if w.Code != 200 || isErr {
		t.Fatalf("api_tokens_list status=%d err=%v body=%s out=%v", w.Code, isErr, w.Body.String(), out)
	}
	raw, err := json.Marshal(out)
	if err != nil {
		t.Fatal(err)
	}
	body := string(raw)
	if strings.Contains(body, "tokenHash") || strings.Contains(body, "token_hash") {
		t.Fatalf("api_tokens_list included tokenHash: %s", body)
	}
	if strings.Contains(body, wire) {
		t.Fatalf("api_tokens_list leaked wire secret: %s", body)
	}
	tokens, _ := out["tokens"].([]any)
	if len(tokens) == 0 {
		t.Fatalf("expected minted token %s in list: %v", rec.ID, out)
	}
	found := false
	for _, row := range tokens {
		m, _ := row.(map[string]any)
		if m["id"] == rec.ID {
			found = true
			if _, ok := m["tokenHash"]; ok {
				t.Fatalf("token row has tokenHash: %v", m)
			}
			if _, ok := m["secret"]; ok {
				t.Fatalf("token row has secret: %v", m)
			}
		}
	}
	if !found {
		t.Fatalf("minted id %s missing from %v", rec.ID, tokens)
	}
}

func TestDeployTriggerNotEnabledPointsAgentsToActions(t *testing.T) {
	f := projectAgentFixture(t)
	if err := execGitInit(t, filepath.Join(f.cfg.Projects["proj"].Path, "app")); err != nil {
		t.Fatal(err)
	}
	for _, tt := range []struct {
		source string
		hint   bool
	}{{"", true}, {projectAgentSource, true}, {"user-api", false}} {
		p := mcpAs("allow-user", config.WebRoleMember)
		p.Source = tt.source
		_, err := f.srv.userMCPDeployTrigger(p, map[string]any{"project": "proj", "env": "prod"})
		if !errors.Is(err, deploy.ErrNotEnabled) {
			t.Fatalf("source %q: err=%v, want ErrNotEnabled", tt.source, err)
		}
		if got := strings.Contains(err.Error(), "actions_list"); got != tt.hint {
			t.Errorf("source %q: hint=%v, want %v: %v", tt.source, got, tt.hint, err)
		}
	}
}
