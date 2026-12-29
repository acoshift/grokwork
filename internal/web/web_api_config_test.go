package web

import (
	"fmt"
	"net/http"
	"path/filepath"
	"slices"
	"testing"

	"github.com/acoshift/grokwork/internal/config"
	"github.com/acoshift/grokwork/internal/grokrun"
	"github.com/acoshift/grokwork/internal/sessionstore"
)

// The values reach the running config, not only the reply.
func TestWebAPIConfigWritesApply(t *testing.T) {
	srv, cfg, dir := testServer(t)
	c := webAPIOpen(srv)
	added, trees := filepath.Join(dir, "added"), filepath.Join(t.TempDir(), "trees")
	for _, tc := range []struct {
		action string
		body   map[string]any
		ok     func() bool
	}{
		{"project-add", map[string]any{"name": "added", "path": added}, func() bool {
			p, ok := cfg.ProjectPath("added")
			return ok && p == added
		}},
		{"channel-add", map[string]any{"channelId": "ch-2", "project": "added"}, func() bool {
			p, ok := cfg.ChannelProject("ch-2")
			return ok && p == "added"
		}},
		{"channel-remove", map[string]any{"channelId": "ch-2"}, func() bool {
			_, ok := cfg.ChannelProject("ch-2")
			return !ok
		}},
		{"project-remove", map[string]any{"name": "added"}, func() bool {
			_, ok := cfg.ProjectPath("added")
			return !ok
		}},
		{"worktrees", map[string]any{"worktreeIdleTTLDays": 14, "terminalSessionTTLDays": 0, "worktreeDir": trees}, func() bool {
			return cfg.WorktreeIdleTTLDaysValue() == 14 && cfg.WorktreesRoot() == trees
		}},
		{"ci", map[string]any{"autoFixCI": true, "autoFixCIMax": 3}, func() bool {
			return cfg.AutoFixCIEnabled() && cfg.AutoFixCIMaxAttempts() == 3
		}},
		{"risky", map[string]any{"globs": "**/auth/**\n**/deploy/**", "useDefault": false}, func() bool {
			return slices.Equal(cfg.RiskyPathGlobsEffective(), []string{"**/auth/**", "**/deploy/**"})
		}},
		{"board", map[string]any{"boardStaleDays": 7, "boardDigestChannel": "999888777"}, func() bool {
			return cfg.BoardStaleDaysValue() == 7 && cfg.BoardDigestChannelValue() == "999888777"
		}},
		{"pr-links", map[string]any{"discordPRLink": "web"}, func() bool { return cfg.DiscordPRLinkValue() == config.DiscordPRLinkWeb }},
		{"project-fetch", map[string]any{"project": "proj", "repoFetchIntervalMinutes": 15, "preferGrokOrigin": true, "grokOriginRepo": "cursoruser/app.git"}, func() bool {
			return cfg.ProjectRepoFetchIntervalMinutes("proj") == 15 && cfg.ProjectPreferGrokOrigin("proj") && cfg.ProjectGrokOriginSettings("proj").Repo == "cursoruser/app"
		}},
		{"project-safe-team", map[string]any{"project": "proj", "safeTeamMode": true, "safeTeamDefaultTemplate": "investigator"}, func() bool {
			return cfg.SafeTeamMode("proj") && !cfg.ResolveCapabilities("proj", "nobody").CanShip()
		}},
		{"project-mode", map[string]any{"project": "proj", "defaultMode": "case"}, func() bool { return cfg.ProjectDefaultMode("proj") == "case" }},
		{"project-agent-mcp", map[string]any{"project": "proj", "enabled": true}, func() bool { return cfg.ProjectAgentMCPAlways("proj") }},
		{"agent", map[string]any{"quickReviewModel": "claude-haiku-5-5-high", "quickReviewBackupModels": []string{"grok-4.5-low"}}, func() bool {
			cli, ok := cfg.QuickReviewCLI()
			return ok && cli.Model == "claude-haiku-5-5-high" && slices.Equal(cli.Backups, []string{"grok-4.5-low"})
		}},
		{"project-quick-review", map[string]any{"project": "proj", "enabled": true, "sensitivePaths": []string{"**/pay/**"}}, func() bool {
			return cfg.ProjectQuickReview("proj") && slices.Equal(cfg.ProjectSensitivePaths("proj"), []string{"**/pay/**"})
		}},
		{"project-merge", map[string]any{"project": "proj", "retestBeforeMerge": true}, func() bool { return cfg.ProjectRetestBeforeMerge("proj") }},
		{"project-memory", map[string]any{"project": "proj", "enabled": false}, func() bool { return !cfg.ProjectMemoryEnabled("proj") }},
		{"project-verify", map[string]any{"project": "proj", "commands": []map[string]any{
			{"name": "unit", "command": "go test ./..."}, {"name": "lint", "command": "make lint", "timeoutMs": 300000},
		}}, func() bool {
			vc := cfg.ProjectVerifyCommands("proj")
			return len(vc) == 2 && vc[0].Name == "unit" && vc[1].Command == "make lint" && vc[1].TimeoutMs == 300000
		}},
	} {
		if got := c.post(t, "/config/"+tc.action, tc.body); got.code != http.StatusOK || !tc.ok() {
			t.Errorf("%s: status=%d applied=%v body=%s", tc.action, got.code, tc.ok(), got.raw)
		}
	}
}

func TestWebAPIConfigRunLimits(t *testing.T) {
	srv, cfg, _ := testServer(t)
	c := webAPIOpen(srv)
	save := func(code int, body map[string]any) {
		t.Helper()
		c.post(t, "/config/run", body).want(t, code)
	}
	save(200, map[string]any{"maxTurns": 55, "timeoutMs": "20m", "maxConcurrentRuns": 3, "maxConcurrentRunsUser": 1})
	if cfg.MaxTurnsValue() != 55 || cfg.TimeoutMsValue() != 1_200_000 || cfg.MaxConcurrentRunsValue() != 3 || cfg.MaxConcurrentRunsUserValue() != 1 {
		t.Fatalf("limits: %d %d %d %d", cfg.MaxTurnsValue(), cfg.TimeoutMsValue(), cfg.MaxConcurrentRunsValue(), cfg.MaxConcurrentRunsUserValue())
	}
	// Empty and 0 both mean no cap, and are stored as unset.
	save(200, map[string]any{"timeoutMs": "900000", "maxConcurrentRuns": "", "maxConcurrentRunsUser": 0})
	if cfg.TimeoutMsValue() != 900_000 || cfg.MaxConcurrentRuns != nil || cfg.MaxConcurrentRunsUser != nil {
		t.Fatalf("no caps: %d %v %v", cfg.TimeoutMsValue(), cfg.MaxConcurrentRuns, cfg.MaxConcurrentRunsUser)
	}
	// One bad field refuses the whole form.
	save(400, map[string]any{"maxTurns": 91, "maxConcurrentRuns": -1})
	if cfg.MaxTurnsValue() != 55 || cfg.MaxConcurrentRuns != nil {
		t.Fatalf("half saved: %d %v", cfg.MaxTurnsValue(), cfg.MaxConcurrentRuns)
	}
}

func TestWebAPIConfigAgentModels(t *testing.T) {
	srv, cfg, _ := testServer(t)
	c := webAPIOpen(srv)
	c.post(t, "/config/agent", map[string]any{
		"claudeBin": "/opt/claude", "model": "claude-opus-5-high", "summarizeModel": "claude-haiku-4-5-high",
		"reviewModel": "claude-sonnet-5-high", "askModel": "grok-4.6-high", "projectAgentModel": "claude-sonnet-5-6-low",
	}).want(t, http.StatusOK)
	check := func() {
		t.Helper()
		cli, snap := cfg.ResolveAgentCLI(""), cfg.Snapshot()
		if cli.Agent != grokrun.AgentClaude || cli.Bin != "/opt/claude" || cli.Model != "claude-opus-5-high" {
			t.Errorf("task CLI=%+v", cli)
		}
		if got := []string{cfg.ResolveSummarizeCLI("").Model, snap.ReviewModel, cfg.EffectiveAskModel(), cfg.ProjectAgentCLI().Model}; !slices.Equal(got, []string{"claude-haiku-4-5-high", "claude-sonnet-5-high", "grok-4.6-high", "claude-sonnet-5-6-low"}) {
			t.Errorf("models=%v", got)
		}
	}
	check()
	for _, field := range []string{"model", "askModel"} {
		c.post(t, "/config/agent", map[string]any{field: "not-a-model"}).want(t, http.StatusBadRequest)
	}
	check()
}

// A bad row refuses the save, and the catalog stays.
func TestWebAPIConfigGitHubRepos(t *testing.T) {
	srv, cfg, _ := testServer(t)
	c := webAPIOpen(srv)
	save := func(code int, repos ...[2]string) {
		t.Helper()
		rows := []map[string]any{}
		for _, r := range repos {
			rows = append(rows, map[string]any{"owner": r[0], "repo": r[1]})
		}
		c.post(t, "/config/project-github", map[string]any{"project": "proj", "repos": rows}).want(t, code)
		for _, p := range cfg.Snapshot().Projects {
			if p.Name == "proj" && p.GitHubReposText != "Acme/api\nACME/App\nacme/zebra\nZeta/lib" {
				t.Fatalf("repos=%q", p.GitHubReposText)
			}
		}
	}
	save(200, [2]string{"Zeta", "lib"}, [2]string{"acme", "zebra"}, [2]string{"Acme", "api"}, [2]string{"ACME", "App"}, [2]string{"acme", "app"})
	save(400, [2]string{"not-a-repo", ""}, [2]string{"zed", "last"})
}

func TestWebAPIConfigMembers(t *testing.T) {
	srv, cfg, _ := authOnServer(t)
	c := webAPIAs(t, srv, "admin-1", config.WebRoleAdmin)
	template := func(id string) string {
		for _, p := range cfg.Snapshot().Projects {
			for _, m := range p.CapabilityByUser {
				if p.Name == "proj" && m.ID == id {
					return m.Template
				}
			}
		}
		return ""
	}
	post := func(action, id, tpl string) {
		t.Helper()
		c.post(t, "/config/"+action, map[string]any{"project": "proj", "id": id, "userId": id, "template": tpl}).want(t, http.StatusOK)
	}
	post("project-members-add", "u-new", "builder")
	post("project-members-add", "u-plain", "")
	if !cfg.AccessAllowed("proj", "u-new") || template("u-new") != "builder" || !cfg.AccessAllowed("proj", "u-plain") || template("u-plain") != "" {
		t.Fatalf("templates: %q %q", template("u-new"), template("u-plain"))
	}
	post("project-capability-user", "u-new", "")
	if got := template("u-new"); got != "" {
		t.Fatalf("template after the reset=%q", got)
	}
	// Removing someone takes their role too: left behind, it would come back
	// with the next way in.
	post("project-capability-user", "u-new", "approver")
	post("project-members-remove", "u-new", "")
	if cfg.AccessAllowed("proj", "u-new") || template("u-new") != "" {
		t.Fatalf("still in: template=%q", template("u-new"))
	}

	// People are named from their sign-in, or from a session they own.
	if _, _, err := srv.LoginAs("u-plain", "Alice Example", config.WebRoleMember); err != nil {
		t.Fatal(err)
	}
	if err := cfg.AddProjectAllowedUser("proj", "u-owner"); err != nil {
		t.Fatal(err)
	}
	seedSessions(t, srv, map[string]sessionstore.Entry{"owned": {Project: "proj", OwnerID: "u-owner", OwnerName: "Owner Bob"}})
	// A role without a way in gives nothing, and the page says so.
	post("project-capability-user", "u-inert", "builder")
	rows := c.get(t, "/config?project=proj").want(t, http.StatusOK).rows("projects")
	if len(rows) != 1 {
		t.Fatalf("projects=%d", len(rows))
	}
	access, _ := rows[0]["access"].(map[string]any)
	members := map[string]string{}
	for _, m := range jsonRows(access["members"]) {
		members[fmt.Sprint(m["id"])] = fmt.Sprintf("%v inert=%v", m["name"], m["inert"])
	}
	if members["u-plain"] != "Alice Example inert=false" || members["u-owner"] != "Owner Bob inert=false" || members["u-inert"] != " inert=true" {
		t.Fatalf("members=%v", members)
	}
}
