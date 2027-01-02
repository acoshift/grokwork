package web

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/acoshift/grokwork/internal/audit"
	"github.com/acoshift/grokwork/internal/config"
)

func configAPI(t *testing.T, f *authFixture, token, action, body string) (int, map[string]any) {
	t.Helper()
	w := userAPIReq(t, f.srv, http.MethodPost, "/api/user/v1/config/"+action, token, "", body)
	var out map[string]any
	_ = json.Unmarshal(w.Body.Bytes(), &out)
	return w.Code, out
}

// Every config write leaves a row, and no row holds a key, a value, or a path.
func TestUserAPIConfigWritesAudit(t *testing.T) {
	f := newAuthFixture(t, nil)
	enableUserAPI(t, f.cfg)
	admin := mintUserAPIAdminToken(t, f.srv)
	settings := audit.ActionConfigSettings
	for _, c := range []struct {
		action, body, want string
		detail             map[string]any
	}{
		{"guild", `{"discordGuildId":"123456789012345678"}`, "config.set_guild", map[string]any{"guildId": "123456789012345678"}},
		{"project-case-key", `{"project":"proj","caseKey":"ACME"}`, "config.set_project_case_key", map[string]any{"name": "proj", "caseKey": "ACME"}},
		{"project-primary-branch", `{"project":"proj","primaryBranch":"trunk"}`, audit.ActionConfigSetProjectPrimaryBranch, map[string]any{"primaryBranch": "trunk"}},
		{"project-cherry-pick-targets", `{"project":"proj","targets":["prod"],"forcePush":true}`, audit.ActionConfigSetProjectCherryPickTargets, map[string]any{"n": 1.0, "forcePush": true}},
		{"project-capability-user", `{"project":"proj","id":"member-1","template":"builder"}`, "config.set_project_capability_user", map[string]any{"id": "member-1", "template": "builder"}},
		{"project-capability-user-remove", `{"project":"proj","id":"member-1"}`, "config.remove_project_capability_user", map[string]any{"id": "member-1"}},
		{"project-linear", `{"project":"proj","enabled":true,"teamKey":"T","apiKey":"SECRET"}`, audit.ActionConfigSetLinear, map[string]any{"enabled": true}},
		{"project-clickup", `{"project":"proj","enabled":true,"apiKey":"SECRET"}`, audit.ActionConfigSetClickUp, map[string]any{"enabled": true}},
		{"project-figma", `{"project":"proj","enabled":false,"accountLabel":"design","apiKey":"SECRET"}`, audit.ActionConfigSetFigma, map[string]any{"accountLabel": "design"}},
		{"project-claude", `{"project":"proj","token":"sk-ant-oat01-SECRET"}`, audit.ActionConfigSetProjectClaude, map[string]any{"tokenSet": true}},
		{"project-claude", `{"project":"proj","clearToken":true}`, audit.ActionConfigSetProjectClaude, map[string]any{"cleared": true, "tokenSet": false}},
		{"project-secret", `{"project":"proj","key":"TEST_KEY","value":"long-SECRET"}`, audit.ActionConfigSetProjectSecret, map[string]any{"key": "TEST_KEY"}},
		{"project-secret-remove", `{"project":"proj","key":"TEST_KEY"}`, audit.ActionConfigRemoveProjectSecret, map[string]any{"key": "TEST_KEY"}},
		{"project-github", `{"project":"proj","repos":[{"owner":"a","repo":"b"}]}`, "config.set_project_github", map[string]any{"count": 1.0}},
		{"project-fetch", `{"project":"proj","repoFetchIntervalMinutes":0}`, "config.set_project_fetch", map[string]any{"repoFetchIntervalMinutes": 0.0}},
		{"project-agent-mcp", `{"project":"proj","enabled":true}`, "config.set_project_agent_mcp", map[string]any{"agentMCPAlways": true}},
		{"project-quick-review", `{"project":"proj","sensitivePaths":["**/pay/**","**/auth/**"]}`, audit.ActionConfigSetProjectQuickReview, map[string]any{"sensitivePaths": 2.0}},
		{"project-merge", `{"project":"proj","retestBeforeMerge":true}`, audit.ActionConfigSetProjectMerge, map[string]any{"retestBeforeMerge": true}},
		{"project-memory", `{"project":"proj","enabled":false}`, audit.ActionConfigSetProjectMemory, map[string]any{"enabled": false}},
		{"deploys", `{"path":[]}`, settings, map[string]any{"section": "deploys", "n": 0.0}},
		{"project-deploy-enabled", `{"project":"proj","enabled":true}`, "config.set_project_deploy_enabled", map[string]any{"enabled": true}},
		{"project-deploy-env", `{"project":"proj","env":"prod","requireCapability":"approve","allowedRefs":["main"]}`, "config.set_project_deploy_env", map[string]any{"env": "prod", "requireCapability": "approve", "refs": 1.0}},
		{"project-deploy-var", `{"project":"proj","env":"prod","key":"TOKEN","value":"SECRET","secret":true}`, "config.set_project_deploy_env_var", map[string]any{"env": "prod", "key": "TOKEN", "secret": true}},
		{"project-deploy-var-remove", `{"project":"proj","env":"prod","key":"TOKEN"}`, "config.remove_project_deploy_env_var", map[string]any{"key": "TOKEN"}},
		{"project-deploy-env-remove", `{"project":"proj","env":"prod"}`, "config.remove_project_deploy_env", map[string]any{"env": "prod"}},
		{"project-sla", `{"project":"proj","sla":{"high":{"firstResponseMinutes":30}}}`, "config.set_project_sla", map[string]any{"severities": 1.0}},
		{"project-errors-gcp", `{"project":"proj","enabled":true,"projectId":"acme-prod","credentialsFile":"/SECRET/key.json"}`, audit.ActionConfigSetErrorsGCP, map[string]any{"projectId": "acme-prod"}},
		{"project-errors-sentry", `{"project":"proj","enabled":true,"org":"acme","sentryProject":"app","authToken":"SECRET"}`, audit.ActionConfigSetErrorsSentry, map[string]any{"org": "acme"}},
		{"project-errors-deploys", `{"project":"proj","enabled":true,"deploysProject":"acme","apiToken":"SECRET"}`, audit.ActionConfigSetErrorsDeploys, map[string]any{"deploysProject": "acme"}},
		{"project-checks", `{"project":"proj","enabled":true}`, audit.ActionConfigSetProjectChecks, map[string]any{"enabled": true}},
		{"checks", `{"paused":true,"maxParallel":3}`, settings, map[string]any{"section": "checks"}},
		{"project-errors-watch", `{"project":"proj","enabled":false,"dailyLimit":3}`, audit.ActionConfigSetErrorWatch, map[string]any{"enabled": false, "dailyLimit": 3.0}},
		{"project-errors-watch-workflow-remove", `{"project":"proj","repo":"acme/app","workflow":"deploy.yml","env":"prod"}`, audit.ActionConfigSetErrorWatchWorkflow, map[string]any{"workflow": "deploy.yml", "env": "prod", "removed": true}},
		{"storage", `{"backend":"gcs","gcsBucket":"bucket-a","credentialsFile":"/SECRET/key.json"}`, audit.ActionConfigSetGlobalStorage, map[string]any{"bucket": "bucket-a", "credentialsFileSet": true, "cleared": false, "inheritProjectCount": 1.0}},
		{"project-storage", `{"project":"proj","gcsBucket":"bucket-b"}`, audit.ActionConfigSetProjectStorage, map[string]any{"bucket": "bucket-b", "action": "save"}},
		{"project-storage", `{"project":"proj","action":"disable"}`, audit.ActionConfigSetProjectStorage, map[string]any{"action": "disable"}},
		{"storage", `{"backend":"","gcsBucket":"","prefix":"","driveFolderId":"","credentialsFile":""}`, audit.ActionConfigSetGlobalStorage, map[string]any{"cleared": true}},
		{"project-discord", `{"project":"proj","channelId":"ch","guildId":"123456789012345678"}`, "config.set_project_channel", map[string]any{"channelId": "ch"}},
		{"project-actions-rule", `{"project":"proj","workflow":"release.yml","branches":["main"]}`, "config.set_project_actions_rule", map[string]any{"workflow": "release.yml", "branches": 1.0}},
		{"project-actions-rule-remove", `{"project":"proj","workflow":"release.yml"}`, "config.remove_project_actions_rule", map[string]any{"workflow": "release.yml"}},
		{"notify", `{"notifyOnDone":"always"}`, settings, map[string]any{"section": "notify", "notifyOnDone": "always"}},
		{"resume", `{"enabled":false}`, settings, map[string]any{"section": "resume"}},
		{"ci", `{"autoFixCI":true,"autoFixCIMax":2}`, settings, map[string]any{"section": "ci"}},
		{"pr-links", `{"discordPRLink":"web"}`, settings, map[string]any{"section": "discordPRLink"}},
		{"worktrees", `{"worktreeIdleTTLDays":3}`, settings, map[string]any{"section": "worktree"}},
		{"board", `{"boardStaleDays":4}`, settings, map[string]any{"section": "board"}},
		{"agent", `{"grokBin":"/SECRET/grok"}`, settings, map[string]any{"section": "agent"}},
		{"models", `{"disabled":[]}`, settings, map[string]any{"section": "disabledModels"}},
		{"risky", `{"useDefault":true}`, settings, map[string]any{"section": "risky"}},
		{"project-add", `{"name":"two","path":"` + t.TempDir() + `"}`, audit.ActionConfigAddProject, map[string]any{"name": "two", "via": "path"}},
		{"project-remove", `{"name":"two"}`, audit.ActionConfigRemoveProject, map[string]any{"name": "two"}},
	} {
		before, err := f.srv.audit.ReadDay(time.Now())
		if err != nil {
			t.Fatal(err)
		}
		if code, out := configAPI(t, f, admin, c.action, c.body); code != http.StatusOK {
			t.Fatalf("%s: status=%d %v", c.action, code, out)
		}
		after, err := f.srv.audit.ReadDay(time.Now())
		if err != nil {
			t.Fatal(err)
		}
		if len(after) != len(before)+1 {
			t.Fatalf("%s wrote %d rows, want 1", c.action, len(after)-len(before))
		}
		ev := after[len(after)-1]
		if ev.Action != c.want || !ev.OK || ev.Actor != "admin-1" {
			t.Fatalf("%s: row=%+v want action %q", c.action, ev, c.want)
		}
		for k, v := range c.detail {
			if ev.Detail[k] != v {
				t.Fatalf("%s: detail[%s]=%v want %v in %v", c.action, k, ev.Detail[k], v, ev.Detail)
			}
		}
		if raw, _ := json.Marshal(ev); strings.Contains(string(raw), "SECRET") {
			t.Fatalf("%s: row leaks: %s", c.action, raw)
		}
	}

	if code, _ := configAPI(t, f, admin, "project-case-key", `{"project":"proj","caseKey":"no good!"}`); code == http.StatusOK {
		t.Fatal("bad case key was accepted")
	}
	evs, _ := f.srv.audit.ReadDay(time.Now())
	if ev := evs[len(evs)-1]; ev.Action != "config.set_project_case_key" || ev.OK {
		t.Fatalf("refused write row=%+v", ev)
	}
	configAPI(t, f, admin, "project-figma", `{"project":"proj","accountLabel":"figd_SECRET"}`)
	evs, _ = f.srv.audit.ReadDay(time.Now())
	if ev := evs[len(evs)-1]; ev.OK || ev.Detail["accountLabel"] != "[redacted]" || strings.Contains(ev.Error, "SECRET") {
		t.Fatalf("token in the wrong box: row=%+v", ev)
	}
	member := mintMemberLoginToken(t, f.srv)
	if code, _ := configAPI(t, f, member, "guild", `{"discordGuildId":"1"}`); code != http.StatusForbidden {
		t.Fatalf("member write status=%d", code)
	}
	evs, _ = f.srv.audit.ReadDay(time.Now())
	if ev := evs[len(evs)-1]; ev.Action != audit.ActionAccessDeny || ev.OK || ev.Detail["config"] != "guild" {
		t.Fatalf("denied row=%+v", ev)
	}
}

func TestUserAPIProjectClone(t *testing.T) {
	f := newAuthFixture(t, nil)
	enableUserAPI(t, f.cfg)
	calls := 0
	f.srv.cloneRepo = func(_ context.Context, remote, dest, branch string) error {
		calls++
		if remote != "acoshift/grokwork" || branch != "dev" {
			t.Fatalf("clone %q %q", remote, branch)
		}
		return os.Mkdir(filepath.Join(dest, ".git"), 0o755)
	}
	member := mintMemberLoginToken(t, f.srv)
	const body = `{"name":"app","remote":"acoshift/grokwork","branch":" dev "}`
	if code, _ := configAPI(t, f, member, "project-clone", body); code != http.StatusForbidden || calls != 0 {
		t.Fatalf("member clone status=%d calls=%d", code, calls)
	}
	admin := mintUserAPIAdminToken(t, f.srv)
	code, out := configAPI(t, f, admin, "project-clone", body)
	f.srv.repoJobs.wg.Wait()
	if code != http.StatusOK || calls != 1 {
		t.Fatalf("clone status=%d calls=%d %v", code, calls, out)
	}
	if _, ok := f.cfg.ProjectPath("app"); !ok {
		t.Fatal("project was not added")
	}
	evs, _ := f.srv.audit.ReadDay(time.Now())
	if ev := evs[len(evs)-1]; ev.Action != audit.ActionConfigAddProjectRepo || !ev.OK || ev.Detail["remote"] != "acoshift/grokwork" {
		t.Fatalf("row=%+v", ev)
	}
	for _, bad := range []string{
		`{"name":"app","remote":"acoshift/grokwork"}`,
		`{"name":"../x","remote":"acoshift/grokwork"}`,
		`{"name":"x","remote":"file:///etc"}`,
	} {
		if code, _ := configAPI(t, f, admin, "project-clone", bad); code == http.StatusOK || calls != 1 {
			t.Fatalf("%s: status=%d calls=%d", bad, code, calls)
		}
	}
}

func TestUserAPIProjectGitHubSortsRepos(t *testing.T) {
	f := newAuthFixture(t, nil)
	enableUserAPI(t, f.cfg)
	admin := mintUserAPIAdminToken(t, f.srv)
	if code, out := configAPI(t, f, admin, "project-github", `{"project":"proj","repos":[{"owner":"z","repo":"a"},{"owner":"A","repo":"web"},{"owner":"a","repo":"API"}]}`); code != http.StatusOK {
		t.Fatalf("status=%d %v", code, out)
	}
	item, _ := f.srv.userMCPProjectConfigItem("proj")
	if got := strings.Fields(item.GitHubReposText); strings.Join(got, " ") != "a/API A/web z/a" {
		t.Fatalf("repos=%q", got)
	}
}

func TestUserAPIConfigGetProjectAccess(t *testing.T) {
	f := newAuthFixture(t, func(cfg *config.Config) {
		pc := cfg.Projects["proj"]
		pc.Teams = map[string]config.TeamConfig{"eng": {Capabilities: "builder", Members: []string{"google:9", "discord:77"}}}
		pc.CapabilityByUser = map[string]string{"77": "admin", "88": "builder", "member-1": "nope"}
		cfg.Projects["proj"] = pc
	})
	enableUserAPI(t, f.cfg)
	admin := mintUserAPIAdminToken(t, f.srv)
	w := userAPIReq(t, f.srv, http.MethodGet, "/api/user/v1/config?project=proj", admin, "", "")
	var out struct {
		Projects []struct {
			Path   string
			Access struct {
				DefaultTemplate string
				Members         []struct {
					ID, Template, Via              string
					Direct, Inert, TemplateUnknown bool
					Can                            []string
				}
				Teams []struct {
					Key    string
					Can    []string
					People []struct{ ID string }
				}
				Templates []struct{ Name string }
			}
		}
	}
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil || len(out.Projects) != 1 {
		t.Fatalf("err=%v body=%s", err, w.Body.String())
	}
	p := out.Projects[0]
	if p.Path == "" || p.Access.DefaultTemplate != "builder" || len(p.Access.Templates) == 0 {
		t.Fatalf("project=%+v", p)
	}
	seen := 0
	for _, m := range p.Access.Members {
		switch m.ID {
		case "member-1":
			seen++
			if !m.Direct || !m.TemplateUnknown || len(m.Can) != 0 {
				t.Fatalf("member-1=%+v", m)
			}
		case "77", "discord:77":
			seen++
			if m.Direct || m.Inert || m.Via != "via team eng" || len(m.Can) == 0 {
				t.Fatalf("77=%+v", m)
			}
		case "88", "discord:88":
			seen++
			if !m.Inert || len(m.Can) != 0 {
				t.Fatalf("88=%+v", m)
			}
		}
	}
	if seen != 3 {
		t.Fatalf("members=%+v", p.Access.Members)
	}
	if len(p.Access.Teams) != 1 || len(p.Access.Teams[0].People) != 2 || len(p.Access.Teams[0].Can) == 0 {
		t.Fatalf("teams=%+v", p.Access.Teams)
	}
	if w := userAPIReq(t, f.srv, http.MethodGet, "/api/user/v1/config?project=gone", admin, "", ""); w.Code != http.StatusNotFound {
		t.Fatalf("unknown project status=%d", w.Code)
	}
	if w := userAPIReq(t, f.srv, http.MethodGet, "/api/user/v1/config", mintMemberLoginToken(t, f.srv), "", ""); w.Code != http.StatusForbidden {
		t.Fatalf("member status=%d", w.Code)
	}
}
