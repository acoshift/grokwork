package web

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/acoshift/grokwork/internal/config"
)

func TestUserAPIAdminSentryTokenSetClearNoEcho(t *testing.T) {
	f := newAuthFixture(t, nil)
	enableUserAPI(t, f.cfg)
	admin := mintUserAPIAdminToken(t, f.srv)
	member := mintMemberLoginToken(t, f.srv)

	denied := userAPIReq(t, f.srv, http.MethodPost, "/api/user/v1/config/project-errors-sentry", member, "", `{
		"name":"proj","enabled":true,"org":"acme","sentryProject":"app","authToken":"sentry-secret-token"
	}`)
	if denied.Code != http.StatusForbidden {
		t.Fatalf("member sentry write status=%d body=%s", denied.Code, denied.Body.String())
	}

	set := userAPIReq(t, f.srv, http.MethodPost, "/api/user/v1/config/project-errors-sentry", admin, "", `{
		"name":"proj","enabled":true,"org":"acme","sentryProject":"app",
		"baseURL":"https://sentry.example","authToken":"sentry-secret-token"
	}`)
	if set.Code != http.StatusOK {
		t.Fatalf("sentry set status=%d body=%s", set.Code, set.Body.String())
	}
	if strings.Contains(set.Body.String(), "sentry-secret-token") {
		t.Fatalf("sentry write echoed token: %s", set.Body.String())
	}
	got := f.cfg.ProjectSentry("proj")
	if got == nil || got.AuthToken != "sentry-secret-token" {
		t.Fatalf("stored sentry token=%v", got)
	}

	keep := userAPIReq(t, f.srv, http.MethodPost, "/api/user/v1/config/project-errors-sentry", admin, "", `{
		"name":"proj","enabled":true,"org":"acme","sentryProject":"app","baseURL":"https://sentry.example"
	}`)
	if keep.Code != http.StatusOK {
		t.Fatalf("sentry keep status=%d body=%s", keep.Code, keep.Body.String())
	}
	got = f.cfg.ProjectSentry("proj")
	if got == nil || got.AuthToken != "sentry-secret-token" {
		t.Fatalf("empty sentry save cleared token: %v", got)
	}

	cfg := userAPIReq(t, f.srv, http.MethodGet, "/api/user/v1/config?project=proj", admin, "", "")
	if cfg.Code != http.StatusOK {
		t.Fatalf("config status=%d body=%s", cfg.Code, cfg.Body.String())
	}
	if strings.Contains(cfg.Body.String(), "sentry-secret-token") {
		t.Fatalf("config GET leaked sentry token: %s", cfg.Body.String())
	}

	clear := userAPIReq(t, f.srv, http.MethodPost, "/api/user/v1/config/project-errors-sentry", admin, "", `{
		"name":"proj","enabled":true,"org":"acme","sentryProject":"app","clearToken":true
	}`)
	if clear.Code != http.StatusOK {
		t.Fatalf("sentry clear status=%d body=%s", clear.Code, clear.Body.String())
	}
	got = f.cfg.ProjectSentry("proj")
	if got == nil || got.AuthToken != "" {
		t.Fatalf("sentry clear left token: %v", got)
	}
}

func TestUserAPIAdminDeploysTokenPasteClearNoEcho(t *testing.T) {
	f := newAuthFixture(t, nil)
	enableUserAPI(t, f.cfg)
	admin := mintUserAPIAdminToken(t, f.srv)
	member := mintMemberLoginToken(t, f.srv)

	denied := userAPIReq(t, f.srv, http.MethodPost, "/api/user/v1/config/project-errors-deploys", member, "", `{
		"name":"proj","enabled":true,"deploysProject":"acme","apiToken":"deploys-secret-token"
	}`)
	if denied.Code != http.StatusForbidden {
		t.Fatalf("member deploys write status=%d body=%s", denied.Code, denied.Body.String())
	}

	set := userAPIReq(t, f.srv, http.MethodPost, "/api/user/v1/config/project-errors-deploys", admin, "", `{
		"name":"proj","enabled":true,"deploysProject":"acme","location":"gke.cluster",
		"deployment":"api","apiToken":"deploys-secret-token"
	}`)
	if set.Code != http.StatusOK {
		t.Fatalf("deploys set status=%d body=%s", set.Code, set.Body.String())
	}
	if strings.Contains(set.Body.String(), "deploys-secret-token") {
		t.Fatalf("deploys write echoed token: %s", set.Body.String())
	}
	got := f.cfg.ProjectDeploysErrors("proj")
	if got == nil || got.APIToken != "deploys-secret-token" {
		t.Fatalf("stored deploys token=%v", got)
	}

	keep := userAPIReq(t, f.srv, http.MethodPost, "/api/user/v1/config/project-errors-deploys", admin, "", `{
		"name":"proj","enabled":true,"deploysProject":"acme","location":"gke.cluster","deployment":"api"
	}`)
	if keep.Code != http.StatusOK {
		t.Fatalf("deploys keep status=%d body=%s", keep.Code, keep.Body.String())
	}
	got = f.cfg.ProjectDeploysErrors("proj")
	if got == nil || got.APIToken != "deploys-secret-token" {
		t.Fatalf("empty deploys save cleared token: %v", got)
	}

	cfg := userAPIReq(t, f.srv, http.MethodGet, "/api/user/v1/config?project=proj", admin, "", "")
	if strings.Contains(cfg.Body.String(), "deploys-secret-token") {
		t.Fatalf("config GET leaked deploys token: %s", cfg.Body.String())
	}

	clear := userAPIReq(t, f.srv, http.MethodPost, "/api/user/v1/config/project-errors-deploys", admin, "", `{
		"name":"proj","enabled":true,"deploysProject":"acme","clearToken":true
	}`)
	if clear.Code != http.StatusOK {
		t.Fatalf("deploys clear status=%d body=%s", clear.Code, clear.Body.String())
	}
	got = f.cfg.ProjectDeploysErrors("proj")
	if got == nil || got.APIToken != "" {
		t.Fatalf("deploys clear left token: %v", got)
	}
}

func TestUserAPIAdminClearIntegrationKeysEmptySaveKeeps(t *testing.T) {
	f := newAuthFixture(t, nil)
	enableUserAPI(t, f.cfg)
	admin := mintUserAPIAdminToken(t, f.srv)
	member := mintMemberLoginToken(t, f.srv)

	denied := userAPIReq(t, f.srv, http.MethodPost, "/api/user/v1/config/project-linear", member, "", `{
		"name":"proj","enabled":true,"teamKey":"ENG","apiKey":"lin-secret"
	}`)
	if denied.Code != http.StatusForbidden {
		t.Fatalf("member linear write status=%d body=%s", denied.Code, denied.Body.String())
	}

	writes := []struct {
		path   string
		secret string
		set    string
		keep   string
		clr    string
		got    func() string
	}{
		{
			path:   "/api/user/v1/config/project-linear",
			secret: "lin-secret",
			set:    `{"name":"proj","enabled":true,"teamKey":"ENG","apiKey":"lin-secret"}`,
			keep:   `{"name":"proj","enabled":true,"teamKey":"ENG"}`,
			clr:    `{"name":"proj","enabled":true,"teamKey":"ENG","clearApiKey":true}`,
			got:    func() string { return f.cfg.ProjectLinearAPIKey("proj") },
		},
		{
			path:   "/api/user/v1/config/project-clickup",
			secret: "cu-secret",
			set:    `{"name":"proj","enabled":true,"workspaceId":"w","listId":"l","apiKey":"cu-secret"}`,
			keep:   `{"name":"proj","enabled":true,"workspaceId":"w","listId":"l"}`,
			clr:    `{"name":"proj","enabled":true,"workspaceId":"w","listId":"l","clearApiKey":true}`,
			got:    func() string { return f.cfg.ProjectClickUpAPIKey("proj") },
		},
		{
			path:   "/api/user/v1/config/project-figma",
			secret: "fig-secret",
			set:    `{"name":"proj","enabled":true,"accountLabel":"acme","apiKey":"fig-secret"}`,
			keep:   `{"name":"proj","enabled":true,"accountLabel":"acme"}`,
			clr:    `{"name":"proj","enabled":true,"accountLabel":"acme","clearApiKey":true}`,
			got:    func() string { return f.cfg.ProjectFigmaAPIKey("proj") },
		},
	}
	for _, tc := range writes {
		set := userAPIReq(t, f.srv, http.MethodPost, tc.path, admin, "", tc.set)
		if set.Code != http.StatusOK {
			t.Fatalf("%s set status=%d body=%s", tc.path, set.Code, set.Body.String())
		}
		if strings.Contains(set.Body.String(), tc.secret) {
			t.Fatalf("%s write echoed secret: %s", tc.path, set.Body.String())
		}
		keep := userAPIReq(t, f.srv, http.MethodPost, tc.path, admin, "", tc.keep)
		if keep.Code != http.StatusOK {
			t.Fatalf("%s keep status=%d body=%s", tc.path, keep.Code, keep.Body.String())
		}
		if got := tc.got(); got != tc.secret {
			t.Fatalf("%s empty save key=%q want stored", tc.path, got)
		}
		cfg := userAPIReq(t, f.srv, http.MethodGet, "/api/user/v1/config?project=proj", admin, "", "")
		if strings.Contains(cfg.Body.String(), tc.secret) {
			t.Fatalf("config GET leaked integration key: %s", cfg.Body.String())
		}
		clr := userAPIReq(t, f.srv, http.MethodPost, tc.path, admin, "", tc.clr)
		if clr.Code != http.StatusOK {
			t.Fatalf("%s clear status=%d body=%s", tc.path, clr.Code, clr.Body.String())
		}
		if got := tc.got(); got == tc.secret {
			t.Fatalf("%s clear left stored key", tc.path)
		}
	}
}

func TestUserAPIProjectStorageDisableAndClear(t *testing.T) {
	f := newAuthFixture(t, nil)
	enableUserAPI(t, f.cfg)
	admin := mintUserAPIAdminToken(t, f.srv)
	member := mintMemberLoginToken(t, f.srv)

	if err := f.cfg.SetGlobalStorage(config.StorageInput{
		Backend: "gcs", GCSBucket: "bucket-a", Prefix: "p",
	}); err != nil {
		t.Fatal(err)
	}
	if err := f.cfg.SetProjectStorage("proj", config.StorageInput{
		Backend: "gcs", GCSBucket: "bucket-b", Prefix: "proj",
	}); err != nil {
		t.Fatal(err)
	}

	denied := userAPIReq(t, f.srv, http.MethodPost, "/api/user/v1/config/project-storage", member, "", `{"name":"proj","action":"disable"}`)
	if denied.Code != http.StatusForbidden {
		t.Fatalf("member storage disable status=%d body=%s", denied.Code, denied.Body.String())
	}

	empty := userAPIReq(t, f.srv, http.MethodPost, "/api/user/v1/config/project-storage", admin, "", `{"name":"proj","gcsBucket":"","driveFolderId":""}`)
	if empty.Code != http.StatusBadRequest {
		t.Fatalf("empty identity save status=%d body=%s", empty.Code, empty.Body.String())
	}
	if st := f.cfg.ProjectStorage("proj"); st == nil || st.GCSBucket != "bucket-b" {
		t.Fatalf("empty save changed storage: %+v", st)
	}

	disable := userAPIReq(t, f.srv, http.MethodPost, "/api/user/v1/config/project-storage", admin, "", `{"name":"proj","action":"disable"}`)
	if disable.Code != http.StatusOK {
		t.Fatalf("disable status=%d body=%s", disable.Code, disable.Body.String())
	}
	st := f.cfg.ProjectStorage("proj")
	if st == nil || !st.Disabled {
		t.Fatalf("disable left storage=%+v", st)
	}

	clear := userAPIReq(t, f.srv, http.MethodPost, "/api/user/v1/config/project-storage", admin, "", `{"name":"proj","action":"clear"}`)
	if clear.Code != http.StatusOK {
		t.Fatalf("clear status=%d body=%s", clear.Code, clear.Body.String())
	}
	if st := f.cfg.ProjectStorage("proj"); st != nil {
		t.Fatalf("clear left override=%+v", st)
	}
	if got := f.cfg.EffectiveStorage("proj"); got == nil || got.GCSBucket != "bucket-a" {
		t.Fatalf("clear did not re-inherit: %+v", got)
	}

	unknown := userAPIReq(t, f.srv, http.MethodPost, "/api/user/v1/config/project-storage", admin, "", `{"name":"proj","action":"wipe"}`)
	if unknown.Code != http.StatusBadRequest {
		t.Fatalf("unknown action status=%d body=%s", unknown.Code, unknown.Body.String())
	}

	cfg := userAPIReq(t, f.srv, http.MethodGet, "/api/user/v1/config?project=proj", admin, "", "")
	var out map[string]any
	if err := json.Unmarshal(cfg.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	projects, _ := out["projects"].([]any)
	proj, _ := projects[0].(map[string]any)
	if proj["storageSource"] != "global" {
		t.Fatalf("storageSource=%v want global", proj["storageSource"])
	}
}

func TestUserAPIProjectDiscordSaveKeepsChannelMap(t *testing.T) {
	f := newAuthFixture(t, nil)
	enableUserAPI(t, f.cfg)
	admin := mintUserAPIAdminToken(t, f.srv)
	member := mintMemberLoginToken(t, f.srv)

	denied := userAPIReq(t, f.srv, http.MethodPost, "/api/user/v1/config/project-discord", member, "", `{
		"name":"proj","channelId":"ch","guildId":"guild-project"
	}`)
	if denied.Code != http.StatusForbidden {
		t.Fatalf("member discord write status=%d body=%s", denied.Code, denied.Body.String())
	}

	save := userAPIReq(t, f.srv, http.MethodPost, "/api/user/v1/config/project-discord", admin, "", `{
		"name":"proj","channelId":"ch","guildId":"guild-project"
	}`)
	if save.Code != http.StatusOK {
		t.Fatalf("discord save status=%d body=%s", save.Code, save.Body.String())
	}
	item, ok := f.srv.userMCPProjectConfigItem("proj")
	if !ok || item.DiscordChannelID != "ch" || item.DiscordGuildID != "guild-project" {
		t.Fatalf("discord save item=%+v ok=%v", item, ok)
	}
	if mapped := f.cfg.ChannelsForProject("proj"); len(mapped) != 1 || mapped[0] != "ch" {
		t.Fatalf("channel map changed: %v", mapped)
	}

	omit := userAPIReq(t, f.srv, http.MethodPost, "/api/user/v1/config/project-discord", admin, "", `{"name":"proj"}`)
	if omit.Code != http.StatusOK {
		t.Fatalf("discord omit status=%d body=%s", omit.Code, omit.Body.String())
	}
	item, _ = f.srv.userMCPProjectConfigItem("proj")
	if item.DiscordChannelID != "ch" || item.DiscordGuildID != "guild-project" {
		t.Fatalf("omit wiped discord settings: channel=%q guild=%q", item.DiscordChannelID, item.DiscordGuildID)
	}

	bad := userAPIReq(t, f.srv, http.MethodPost, "/api/user/v1/config/project-discord", admin, "", `{
		"name":"proj","channelId":"unmapped"
	}`)
	if bad.Code != http.StatusBadRequest {
		t.Fatalf("unmapped preferred channel status=%d body=%s", bad.Code, bad.Body.String())
	}

	add := userAPIReq(t, f.srv, http.MethodPost, "/api/user/v1/config/channel-add", admin, "", `{
		"channelId":"ch-2","project":"proj"
	}`)
	if add.Code != http.StatusOK {
		t.Fatalf("channel-add status=%d body=%s", add.Code, add.Body.String())
	}
	if mapped := f.cfg.ChannelsForProject("proj"); len(mapped) != 2 {
		t.Fatalf("channel-add map=%v", mapped)
	}

	clear := userAPIReq(t, f.srv, http.MethodPost, "/api/user/v1/config/project-discord", admin, "", `{
		"name":"proj","channelId":"","guildId":""
	}`)
	if clear.Code != http.StatusOK {
		t.Fatalf("discord clear status=%d body=%s", clear.Code, clear.Body.String())
	}
	item, _ = f.srv.userMCPProjectConfigItem("proj")
	if item.DiscordChannelID != "" || item.DiscordGuildID != "" {
		t.Fatalf("explicit empty did not clear: channel=%q guild=%q", item.DiscordChannelID, item.DiscordGuildID)
	}
	if mapped := f.cfg.ChannelsForProject("proj"); len(mapped) != 2 {
		t.Fatalf("clear preferred dropped mapped channels: %v", mapped)
	}

	remove := userAPIReq(t, f.srv, http.MethodPost, "/api/user/v1/config/channel-remove", admin, "", `{"channelId":"ch-2"}`)
	if remove.Code != http.StatusOK {
		t.Fatalf("channel-remove status=%d body=%s", remove.Code, remove.Body.String())
	}
}
