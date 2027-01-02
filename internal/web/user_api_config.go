package web

import (
	"cmp"
	"errors"
	"math"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/acoshift/grokwork/internal/audit"
	"github.com/acoshift/grokwork/internal/config"
	"github.com/acoshift/grokwork/internal/grokrun"
)

// userAPIConfigGet is config_get plus what the settings pages need to explain a
// value: names, effective roles, and where the server keeps things. The MCP tool
// does not carry those.
func (s *Server) userAPIConfigGet(w http.ResponseWriter, r *http.Request, p userMCPPrincipal) {
	args := userAPIQueryArgs(r)
	out, err := s.userMCPConfigGet(p, args)
	if err != nil {
		s.writeUserAPIResult(w, err, nil)
		return
	}
	snap := s.cfg.Snapshot()
	out["worktreesRoot"] = snap.WorktreesRoot
	out["projectAgentRuns"] = snap.ProjectAgentRuns
	out["storageInheritCount"] = s.cfg.CountInheritingStorageProjects()
	out["quotas"] = s.quotasJSON()
	if strings.TrimSpace(argString(args, "project")) == "" {
		s.bot.RefreshProjectQuotas()
	}
	out["githubApp"] = s.globalGitHubAppJSON()
	out["discordEnabled"] = s.cfg.DiscordEnabled()
	out["discordConnected"] = s.bot.DiscordConnected()
	if used, err := s.bot.ModelsUsed(time.Now()); err == nil {
		out["modelsUsed"] = used
	}
	// Names come from Discord when nothing here knows them, so they are looked up
	// for the one project a page shows and never for all of them.
	one := strings.TrimSpace(argString(args, "project")) != ""
	rows, _ := out["projects"].([]map[string]any)
	for _, row := range rows {
		i := slices.IndexFunc(snap.Projects, func(it config.ProjectItem) bool { return it.Name == row["name"] })
		if i < 0 {
			continue
		}
		item := snap.Projects[i]
		row["path"] = item.Path
		if one {
			s.addProjectSettingsJSON(row, &item)
		}
	}
	writeUserAPIJSON(w, http.StatusOK, out)
}

// quotasJSON lists the agent accounts and what is known of their limits. A
// project's own account is listed even before its first run.
func (s *Server) quotasJSON() []map[string]any {
	out := []map[string]any{}
	now := time.Now()
	stamp := func(t time.Time) string {
		if t.IsZero() {
			return ""
		}
		return t.UTC().Format(time.RFC3339)
	}
	for _, a := range s.cfg.QuotaAccounts() {
		r := s.bot.AccountQuota(a.Key, now)
		windows := make([]map[string]any, 0, len(r.Windows))
		for _, w := range r.Windows {
			windows = append(windows, map[string]any{
				"name": w.Name, "usedPercent": math.Round(w.UsedPercent*10) / 10, "resetsAt": stamp(w.ResetsAt),
			})
		}
		until, blocked := r.Blocked("")
		out = append(out, map[string]any{
			"account": a.Key, "agent": a.Agent.Label(), "projects": userMCPStringList(a.Projects),
			"windows": windows, "observedAt": stamp(r.ObservedAt),
			"blocked": blocked, "blockedUntil": stamp(until), "down": r.Down(""),
			"signedOut": a.Agent == grokrun.AgentAntigravity && s.bot.AntigravitySignedOut(),
		})
	}
	return out
}

func (s *Server) addProjectSettingsJSON(row map[string]any, item *config.ProjectItem) {
	if repos := s.projectReposJSON(userMCPCtx(), item.Name); repos != nil {
		row["repositories"] = repos
	}
	row["primaryBranchInvalid"] = item.PrimaryBranchInvalid
	row["cherryPickTargetsText"] = item.CherryPickTargetsText
	row["cherryPickTargetsInvalid"] = item.CherryPickTargetsInvalid
	row["linearEnvHint"] = item.LinearEnvHint
	row["clickUpEnvHint"] = item.ClickUpEnvHint
	row["figmaEnvHint"] = item.FigmaEnvHint
	row["sentryEnvHint"] = item.SentryEnvHint
	row["deploysEnvHint"] = item.DeploysEnvHint
	row["storageEffective"] = map[string]any{
		"backend": item.StorageEffectiveBackend, "bucket": item.StorageEffectiveBucket,
		"prefix": item.StorageEffectivePrefix, "driveFolderId": item.StorageEffectiveDriveFolderID,
		"isolation": item.StorageEffectiveIsolation,
	}
	row["errorWatchWorkflows"] = s.actionsDeploysJSON(item.Name)
	row["storageWarning"] = s.projectStorageWarning(item.Name)
	row["githubApp"] = s.projectGitHubAppJSON(item.Name)

	names := s.projectMemberNames(item)
	members := []map[string]any{}
	for _, m := range s.buildMemberRoster(item, names) {
		members = append(members, map[string]any{
			"id": m.ID, "name": m.Name, "template": m.Template, "templateUnknown": m.TemplateUnknown,
			"direct": m.Direct, "via": m.Via, "inert": m.Inert, "can": userMCPStringList(m.Caps),
		})
	}
	teams := []map[string]any{}
	for _, t := range s.buildTeamRoster(item, names) {
		people := []map[string]any{}
		for _, m := range t.Members {
			people = append(people, map[string]any{"id": m.ID, "name": m.Name})
		}
		teams = append(teams, map[string]any{
			"key": t.Key, "label": t.Label, "capabilities": t.Capabilities,
			"templateUnknown": t.TemplateUnknown, "can": userMCPStringList(t.Caps), "people": people,
		})
	}
	templates := []map[string]any{}
	for _, name := range item.CapabilityTemplateNames {
		caps, ok := s.cfg.ResolveTemplate(item.Name, name)
		if !ok {
			continue
		}
		templates = append(templates, map[string]any{"name": name, "can": userMCPStringList(capChips(caps))})
	}
	row["access"] = map[string]any{
		"members": members, "teams": teams, "templates": templates,
		"defaultTemplate": defaultRoleFallback(item),
	}
}

// userAPIConfigAudit names the audit row for a config write whose handler does
// not write its own, or "" when it does. The detail says what was set and never
// holds a key, a variable's value, or a local path.
func userAPIConfigAudit(action, project string, args map[string]any) (string, map[string]any) {
	detail := map[string]any{"name": project}
	flag := func(key string) {
		if on, ok := opsArgBool(args, key); ok {
			detail[key] = on
		}
	}
	// text copies args[key]; as renames it to the name older rows use.
	text := func(key, as string) {
		if _, ok := args[key]; ok {
			detail[as] = strings.TrimSpace(argString(args, key))
		}
	}
	section := func(name string) (string, map[string]any) {
		delete(detail, "name")
		detail["section"] = name
		return audit.ActionConfigSettings, detail
	}
	storage := func() {
		text("backend", "backend")
		text("gcsBucket", "bucket")
		text("prefix", "prefix")
		text("driveFolderId", "folderId")
		if _, ok := args["credentialsFile"]; ok {
			detail["credentialsFileSet"] = strings.TrimSpace(argString(args, "credentialsFile")) != ""
		}
	}
	switch action {
	case "project-remove":
		return audit.ActionConfigRemoveProject, detail
	case "guild":
		delete(detail, "name")
		text("discordGuildId", "guildId")
		return "config.set_guild", detail
	case "project-case-key":
		text("caseKey", "caseKey")
		return "config.set_project_case_key", detail
	case "project-primary-branch":
		text("primaryBranch", "primaryBranch")
		return audit.ActionConfigSetProjectPrimaryBranch, detail
	case "project-cherry-pick-targets":
		if _, ok := args["targets"]; ok {
			detail["n"] = len(opsArgStringSlice(args, "targets"))
		}
		flag("forcePush")
		return audit.ActionConfigSetProjectCherryPickTargets, detail
	case "project-capability-user":
		text("id", "id")
		text("template", "template")
		return "config.set_project_capability_user", detail
	case "project-capability-user-remove":
		text("id", "id")
		return "config.remove_project_capability_user", detail
	case "project-linear":
		flag("enabled")
		return audit.ActionConfigSetLinear, detail
	case "project-clickup":
		flag("enabled")
		return audit.ActionConfigSetClickUp, detail
	case "project-figma":
		flag("enabled")
		text("accountLabel", "accountLabel")
		// People paste the token into the wrong box.
		if label, _ := detail["accountLabel"].(string); strings.Contains(strings.ToLower(label), "figd_") {
			detail["accountLabel"] = "[redacted]"
		}
		return audit.ActionConfigSetFigma, detail
	case "project-claude":
		clear, _ := opsArgBool(args, "clearToken")
		detail["cleared"] = clear
		detail["tokenSet"] = !clear && strings.TrimSpace(argString(args, "token")) != ""
		return audit.ActionConfigSetProjectClaude, detail
	case "project-secret", "project-secret-remove":
		// Somebody can paste the value into the field for the name.
		if name := strings.TrimSpace(argString(args, "key")); config.ValidateSecretName(name) == nil {
			detail["key"] = name
		}
		if action == "project-secret-remove" {
			return audit.ActionConfigRemoveProjectSecret, detail
		}
		return audit.ActionConfigSetProjectSecret, detail
	case "project-github":
		if raw, ok := args["repos"].([]any); ok {
			detail["count"] = len(raw)
		}
		return "config.set_project_github", detail
	case "project-fetch":
		if n, ok := opsArgInt(args, "repoFetchIntervalMinutes"); ok {
			detail["repoFetchIntervalMinutes"] = n
		}
		flag("preferGrokOrigin")
		text("grokOriginRepo", "grokOriginRepo")
		return "config.set_project_fetch", detail
	case "project-agent-mcp":
		if on, ok := opsArgBool(args, "enabled"); ok {
			detail["agentMCPAlways"] = on
		}
		return "config.set_project_agent_mcp", detail
	case "project-quick-review":
		flag("enabled")
		if _, ok := args["sensitivePaths"]; ok {
			detail["sensitivePaths"] = len(opsArgStringSlice(args, "sensitivePaths"))
		}
		return audit.ActionConfigSetProjectQuickReview, detail
	case "project-merge":
		flag("retestBeforeMerge")
		return audit.ActionConfigSetProjectMerge, detail
	case "project-spend-limit":
		if usd, ok := args["monthlyUsd"].(float64); ok {
			detail["monthlyUsd"] = usd
		} else if v, ok := args["monthlyUsd"]; ok && v == nil {
			detail["cleared"] = true
		}
		text("atLimit", "atLimit")
		return audit.ActionConfigSetProjectSpendLimit, detail
	case "project-repo-worktrees":
		flag("enabled")
		return audit.ActionConfigSetProjectRepoWorktrees, detail
	case "project-memory":
		flag("enabled")
		return audit.ActionConfigSetProjectMemory, detail
	case "project-deploy-enabled":
		flag("enabled")
		return "config.set_project_deploy_enabled", detail
	case "project-deploy-env":
		text("env", "env")
		text("requireCapability", "requireCapability")
		if _, ok := args["allowedRefs"]; ok {
			detail["refs"] = len(opsArgStringSlice(args, "allowedRefs"))
		}
		return "config.set_project_deploy_env", detail
	case "project-deploy-env-remove":
		text("env", "env")
		return "config.remove_project_deploy_env", detail
	case "project-deploy-var":
		text("env", "env")
		text("key", "key")
		flag("secret")
		return "config.set_project_deploy_env_var", detail
	case "project-deploy-var-remove":
		text("env", "env")
		text("key", "key")
		return "config.remove_project_deploy_env_var", detail
	case "project-sla":
		raw, _ := args["sla"].(map[string]any)
		detail["severities"] = len(raw)
		return "config.set_project_sla", detail
	case "project-errors-gcp":
		flag("enabled")
		text("projectId", "projectId")
		return audit.ActionConfigSetErrorsGCP, detail
	case "project-checks":
		flag("enabled")
		flag("report")
		return audit.ActionConfigSetProjectChecks, detail
	case "github-app":
		delete(detail, "name")
		clear, _ := opsArgBool(args, "clear")
		detail["cleared"], detail["keySet"] = clear, strings.TrimSpace(argString(args, "privateKey")) != ""
		return audit.ActionConfigSetGitHubApp, detail
	case "project-github-app":
		text("mode", "mode")
		detail["keySet"] = strings.TrimSpace(argString(args, "privateKey")) != ""
		return audit.ActionConfigSetProjectGitHubApp, detail
	case "project-errors-watch":
		flag("enabled")
		if n, ok := browseArgInt(args, "dailyLimit"); ok {
			detail["dailyLimit"] = n
		}
		return audit.ActionConfigSetErrorWatch, detail
	case "project-errors-watch-workflow", "project-errors-watch-workflow-remove":
		text("repo", "repo")
		text("workflow", "workflow")
		text("env", "env")
		if _, ok := args["branches"]; ok {
			detail["branches"] = len(opsArgStringSlice(args, "branches"))
		}
		detail["removed"] = action == "project-errors-watch-workflow-remove"
		return audit.ActionConfigSetErrorWatchWorkflow, detail
	case "project-errors-sentry":
		flag("enabled")
		text("org", "org")
		return audit.ActionConfigSetErrorsSentry, detail
	case "project-errors-deploys":
		flag("enabled")
		text("deploysProject", "deploysProject")
		return audit.ActionConfigSetErrorsDeploys, detail
	case "project-storage":
		storage()
		detail["action"] = strings.ToLower(cmp.Or(strings.TrimSpace(argString(args, "action")), "save"))
		return audit.ActionConfigSetProjectStorage, detail
	case "storage":
		delete(detail, "name")
		storage()
		return audit.ActionConfigSetGlobalStorage, detail
	case "project-discord":
		text("channelId", "channelId")
		text("guildId", "guildId")
		return "config.set_project_channel", detail
	case "project-actions-rule", "project-actions-rule-remove":
		text("workflow", "workflow")
		text("repo", "repo")
		if action == "project-actions-rule-remove" {
			return "config.remove_project_actions_rule", detail
		}
		if _, ok := args["branches"]; ok {
			detail["branches"] = len(opsArgStringSlice(args, "branches"))
		}
		return "config.set_project_actions_rule", detail
	case "notify":
		text("notifyOnDone", "notifyOnDone")
		if n, ok := opsArgInt(args, "notifyOnDoneLongMs"); ok {
			detail["longMs"] = n
		}
		return section("notify")
	case "models":
		if _, ok := args["disabled"]; ok {
			detail["disabled"] = len(opsArgStringSlice(args, "disabled"))
		}
		return section("disabledModels")
	case "model-add", "model-remove":
		text("agent", "agent")
		text("model", "model")
		if efforts := opsArgStringSlice(args, "efforts"); len(efforts) > 0 {
			detail["efforts"] = strings.Join(efforts, ", ")
		}
		if models := opsArgStringSlice(args, "models"); len(models) > 0 {
			detail["models"] = strings.Join(models, ", ")
		}
		return section(action)
	case "pr-links":
		return section("discordPRLink")
	case "worktrees":
		return section("worktree")
	case "deploys":
		detail["n"] = len(opsArgStringSlice(args, "path"))
		return section(action)
	case "agent", "resume", "ci", "board", "risky", "checks":
		return section(action)
	}
	return "", nil
}

func (s *Server) auditConfigWrite(p userMCPPrincipal, action, project string, args map[string]any, err error) {
	name, detail := userAPIConfigAudit(action, project, args)
	if name == "" {
		return
	}
	if name == audit.ActionConfigSetGlobalStorage {
		detail["cleared"] = err == nil && s.cfg.GlobalStorage() == nil
		detail["inheritProjectCount"] = s.cfg.CountInheritingStorageProjects()
	}
	s.auditUserP(p, name, err, detail)
}

// userAPIProjectRepoAction runs the config actions that make a project and change
// its repositories. They write their own audit rows. ok is false for any other action.
func (s *Server) userAPIProjectRepoAction(p userMCPPrincipal, action string, args map[string]any) (out map[string]any, ok bool, err error) {
	project := strings.TrimSpace(cmp.Or(argString(args, "project"), argString(args, "name")))
	switch action {
	case "project-create", "project-clone":
		// project-clone is the older name, from when a project needed a repository.
		if action == "project-clone" && strings.TrimSpace(argString(args, "remote")) == "" {
			return nil, true, errors.New("repository is required")
		}
		err = s.createProject(p, project, argString(args, "remote"), argString(args, "branch"))
	case "project-repo-add":
		err = s.addProjectRepo(p, project, argString(args, "remote"), argString(args, "branch"))
	case "project-repo-remove":
		err = s.removeProjectRepo(p, project, argString(args, "repo"))
	default:
		return nil, false, nil
	}
	if err != nil {
		return nil, true, err
	}
	return map[string]any{"ok": true, "project": project}, true, nil
}

// sortGitHubRepos puts repos in name order: the first one is the default on pages
// that do not name a repo. Stable so the first typed spelling of a duplicate wins.
func sortGitHubRepos(repos []config.GitHubRepoRef) {
	slices.SortStableFunc(repos, func(a, b config.GitHubRepoRef) int {
		return cmp.Or(
			cmp.Compare(strings.ToLower(a.Owner), strings.ToLower(b.Owner)),
			cmp.Compare(strings.ToLower(a.Repo), strings.ToLower(b.Repo)),
		)
	})
}

// projectStorageWarning says when a project's own GCS target can see other
// projects' files: the global bucket, without this project's folder.
func (s *Server) projectStorageWarning(name string) string {
	st, g := s.cfg.ProjectStorage(name), s.cfg.GlobalStorage()
	if st == nil || g == nil || st.Backend != config.StorageBackendGCS || st.GCSBucket == "" || st.GCSBucket != g.GCSBucket {
		return ""
	}
	prefix := strings.TrimSpace(st.Prefix)
	if prefix == "" || prefix == strings.TrimSpace(g.Prefix) {
		return ""
	}
	want, err := config.JoinStoragePrefix(g.Prefix, name)
	if err != nil || prefix == want || strings.HasPrefix(prefix, want+"/") {
		return ""
	}
	return "Warning: this project uses the same bucket as the global default without the isolated prefix " + want + ". Other projects may see the same objects."
}

// projectMemberNames looks up a name for everyone the project's access lists hold.
// The name directory is keyed by bare Discord snowflake, so every id asked about is
// reduced to its subject and non-Discord actors are not asked about at all.
func (s *Server) projectMemberNames(item *config.ProjectItem) map[string]string {
	var ids []string
	want := func(id string) {
		if config.IsDiscordActor(id) {
			ids = append(ids, config.ActorSubject(id))
		}
	}
	for _, id := range item.MemberIDs {
		want(id)
	}
	for _, m := range item.CapabilityByUser {
		want(m.ID)
	}
	return s.resolveDiscordUserNames(ids)
}
