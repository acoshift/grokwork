package web

import (
	"cmp"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/acoshift/grokwork/internal/apitoken"
	"github.com/acoshift/grokwork/internal/audit"
	"github.com/acoshift/grokwork/internal/bot"
	"github.com/acoshift/grokwork/internal/config"
	"github.com/acoshift/grokwork/internal/deploy"
	"github.com/acoshift/grokwork/internal/filestore"
	"github.com/acoshift/grokwork/internal/ghpr"
	"github.com/acoshift/grokwork/internal/gitworktree"
	"github.com/acoshift/grokwork/internal/usermcp"
)

const userMCPDeployListCap = 20

// callUserMCPOps handles deploy, Actions, files, cherry-pick, and admin tools.
func (s *Server) callUserMCPOps(ctx context.Context, p userMCPPrincipal, name string, args map[string]any) (any, error, bool) {
	switch name {
	case usermcp.ToolDeployList:
		out, err := s.userMCPDeployList(p, args)
		return out, err, true
	case usermcp.ToolDeployGet:
		out, err := s.userMCPDeployGet(p, args)
		return out, err, true
	case usermcp.ToolDeployLog:
		out, err := s.userMCPDeployLog(p, args)
		return out, err, true
	case usermcp.ToolDeployTrigger:
		out, err := s.userMCPDeployTrigger(p, args)
		return out, err, true
	case usermcp.ToolDeployCancel:
		out, err := s.userMCPDeployCancel(p, args)
		return out, err, true
	case usermcp.ToolDeployRedeploy:
		out, err := s.userMCPDeployRedeploy(p, args)
		return out, err, true
	case usermcp.ToolDeployGenerate:
		out, err := s.userMCPDeployGenerate(p, args)
		return out, err, true
	case usermcp.ToolActionsList:
		out, err := s.userMCPActionsList(p, args)
		return out, err, true
	case usermcp.ToolActionsRun:
		out, err := s.userMCPActionsRun(p, args)
		return out, err, true
	case usermcp.ToolActionsDispatch:
		out, err := s.userMCPActionsDispatch(p, args)
		return out, err, true
	case usermcp.ToolMemoryList:
		out, err := s.userMCPMemoryList(p, args)
		return out, err, true
	case usermcp.ToolMemoryRead:
		out, err := s.userMCPMemoryRead(p, args)
		return out, err, true
	case usermcp.ToolMemoryWrite:
		out, err := s.userMCPMemoryWrite(p, args)
		return out, err, true
	case usermcp.ToolMemoryDelete:
		out, err := s.userMCPMemoryDelete(p, args)
		return out, err, true
	case usermcp.ToolMemoryRestore:
		out, err := s.userMCPMemoryRestore(p, args)
		return out, err, true
	case usermcp.ToolFilesList:
		out, err := s.userMCPFilesList(p, args)
		return out, err, true
	case usermcp.ToolFilesDownload:
		if inline, _ := opsArgBool(args, "inline"); p.isUserMCP() && !inline {
			out, err := s.userMCPFilesLink(ctx, p, args)
			return out, err, true
		} else if p.isUserMCP() {
			out, err := s.userMCPFilesInline(p, args)
			return out, err, true
		}
		out, err := s.userMCPFilesDownload(p, args)
		return out, err, true
	case usermcp.ToolFilesUpload:
		out, err := s.userMCPFilesUpload(p, args)
		return out, err, true
	case usermcp.ToolFilesDelete:
		out, err := s.userMCPFilesDelete(p, args)
		return out, err, true
	case usermcp.ToolCommitsFetch:
		out, err := s.userMCPRepoFetch(p, args, "commits")
		return out, err, true
	case usermcp.ToolCodeFetch:
		out, err := s.userMCPRepoFetch(p, args, "code")
		return out, err, true
	case usermcp.ToolCommitRevert:
		out, err := s.userMCPCommitRevert(p, args)
		return out, err, true
	case usermcp.ToolCommitsCherryPick:
		out, err := s.userMCPCommitsCherryPick(p, args)
		return out, err, true
	case usermcp.ToolConfigGet:
		out, err := s.userMCPConfigGet(p, args)
		return out, err, true
	case usermcp.ToolConfigProjectDisabled:
		out, err := s.userMCPConfigProjectDisabled(p, args)
		return out, err, true
	case usermcp.ToolConfigProjectMembersAdd:
		out, err := s.userMCPConfigProjectMembersAdd(p, args)
		return out, err, true
	case usermcp.ToolConfigProjectMembersRemove:
		out, err := s.userMCPConfigProjectMembersRemove(p, args)
		return out, err, true
	case usermcp.ToolConfigProjectTeamSet:
		out, err := s.userMCPConfigProjectTeamSet(p, args)
		return out, err, true
	case usermcp.ToolConfigProjectTeamRemove:
		out, err := s.userMCPConfigProjectTeamRemove(p, args)
		return out, err, true
	case usermcp.ToolConfigProjectTeamMemberAdd:
		out, err := s.userMCPConfigProjectTeamMemberAdd(p, args)
		return out, err, true
	case usermcp.ToolConfigProjectTeamMemberRemove:
		out, err := s.userMCPConfigProjectTeamMemberRemove(p, args)
		return out, err, true
	case usermcp.ToolConfigProjectMode:
		out, err := s.userMCPConfigProjectMode(p, args)
		return out, err, true
	case usermcp.ToolConfigProjectShip:
		out, err := s.userMCPConfigProjectShip(p, args)
		return out, err, true
	case usermcp.ToolConfigProjectSafeTeam:
		out, err := s.userMCPConfigProjectSafeTeam(p, args)
		return out, err, true
	case usermcp.ToolConfigChannelAdd:
		out, err := s.userMCPConfigChannelAdd(p, args)
		return out, err, true
	case usermcp.ToolConfigChannelRemove:
		out, err := s.userMCPConfigChannelRemove(p, args)
		return out, err, true
	case usermcp.ToolConfigRun:
		out, err := s.userMCPConfigRun(p, args)
		return out, err, true
	case usermcp.ToolConfigUserMCP:
		out, err := s.userMCPConfigUserMCP(p, args)
		return out, err, true
	case usermcp.ToolWorktreesPrune:
		out, err := s.userMCPWorktreesPrune(p, args)
		return out, err, true
	case usermcp.ToolWorktreesPruneIdle:
		out, err := s.userMCPWorktreesPruneIdle(p)
		return out, err, true
	case usermcp.ToolAPITokensList:
		out, err := s.userMCPAPITokensList(p)
		return out, err, true
	case usermcp.ToolAPITokensMint:
		out, err := s.userMCPAPITokensMint(p, args)
		return out, err, true
	case usermcp.ToolAPITokensRevoke:
		out, err := s.userMCPAPITokensRevoke(p, args)
		return out, err, true
	default:
		return nil, nil, false
	}
}

func userMCPCtx() context.Context { return context.Background() }

func (s *Server) userMCPOpsProject(p userMCPPrincipal, project string) (string, error) {
	project = strings.TrimSpace(project)
	if project == "" || s.cfg == nil || !s.cfg.CanAccessProject(project, p.ActorID, p.Role) {
		return "", errUserMCPNotFound
	}
	if _, ok := s.cfg.ProjectPath(project); !ok {
		return "", errUserMCPNotFound
	}
	return project, nil
}

func (s *Server) userMCPRequireAdmin(p userMCPPrincipal) error {
	if !config.RoleAtLeast(p.Role, config.WebRoleAdmin) {
		return errUserMCPForbidden
	}
	return nil
}

func (s *Server) userMCPRequireTokenAdmin(p userMCPPrincipal) error {
	if err := s.userMCPRequireAdmin(p); err != nil {
		return err
	}
	if s.cfg == nil || !s.cfg.WebAuthEnabled() {
		return errUserMCPNotFound
	}
	return nil
}

func (s *Server) userMCPOpsRepo(p userMCPPrincipal, project, owner, repo string) (active config.GitHubRepoRef, cwd string, err error) {
	project, err = s.userMCPOpsProject(p, project)
	if err != nil {
		return config.GitHubRepoRef{}, "", err
	}
	root, err := s.projectPath(project)
	if err != nil {
		return config.GitHubRepoRef{}, "", errUserMCPNotFound
	}
	catalog, _ := s.cfg.ProjectRepoCatalogWith(userMCPCtx(), project, nil)
	active, pickErr := config.ResolveRepoPicker(catalog, owner, repo)
	if pickErr != nil {
		return config.GitHubRepoRef{}, "", pickErr
	}
	cwd, err = gitworktree.ResolveLocalRepo(userMCPCtx(), root, active.Owner, active.Repo)
	if err != nil {
		return config.GitHubRepoRef{}, "", err
	}
	return active, cwd, nil
}

func (s *Server) userMCPDeployRepo(p userMCPPrincipal, project, owner, repo string) (path, slug string, err error) {
	project, err = s.userMCPOpsProject(p, project)
	if err != nil {
		return "", "", err
	}
	root, err := s.projectPath(project)
	if err != nil {
		return "", "", errUserMCPNotFound
	}
	catalog, cErr := s.cfg.ProjectRepoCatalogWith(userMCPCtx(), project, nil)
	if cErr != nil || len(catalog) == 0 {
		if !gitworktree.IsRepo(root) {
			return "", "", errors.New("project path is not a git repository")
		}
		return root, "", nil
	}
	active, pErr := config.ResolveRepoPicker(catalog, owner, repo)
	if pErr != nil {
		return "", "", pErr
	}
	resolved, rErr := gitworktree.ResolveLocalRepo(userMCPCtx(), root, active.Owner, active.Repo)
	if rErr != nil {
		return "", "", rErr
	}
	return resolved, active.Owner + "/" + active.Repo, nil
}

func userMCPDeployRunJSON(run deploy.Run) map[string]any {
	steps := make([]map[string]any, 0, len(run.Steps))
	for _, st := range run.Steps {
		steps = append(steps, map[string]any{
			"name":      st.Name,
			"status":    st.Status,
			"startedAt": st.StartedAt,
			"endedAt":   st.EndedAt,
			"exitCode":  st.ExitCode,
			"timeoutMs": st.TimeoutMs,
			"logTrunc":  st.LogTrunc,
			"error":     st.Error,
		})
	}
	return map[string]any{
		"id":           run.ID,
		"project":      run.Project,
		"repo":         run.Repo,
		"service":      run.Service,
		"env":          run.Env,
		"ref":          run.Ref,
		"sha":          run.SHA,
		"shortSha":     run.ShortSHA,
		"subject":      run.Subject,
		"status":       run.Status,
		"steps":        steps,
		"currentStep":  run.CurrentStep,
		"actorId":      run.ActorID,
		"actorName":    run.ActorName,
		"queuedAt":     run.QueuedAt,
		"startedAt":    run.StartedAt,
		"endedAt":      run.EndedAt,
		"refCheck":     run.RefCheck,
		"redeployOf":   run.RedeployOf,
		"supersededBy": run.SupersededBy,
		"error":        run.Error,
	}
}

func (s *Server) userMCPLoadDeployRun(p userMCPPrincipal, project, runID string) (deploy.Run, error) {
	project, err := s.userMCPOpsProject(p, project)
	if err != nil {
		return deploy.Run{}, err
	}
	if s.deploys == nil {
		return deploy.Run{}, errors.New("deploy engine unavailable")
	}
	runID = strings.TrimSpace(runID)
	run, ok, err := s.deploys.Store().Get(runID)
	if err != nil || !ok || run.Project != project {
		return deploy.Run{}, errUserMCPNotFound
	}
	return run, nil
}

func (s *Server) userMCPDeployList(p userMCPPrincipal, args map[string]any) (map[string]any, error) {
	project, err := s.userMCPOpsProject(p, argString(args, "project"))
	if err != nil {
		return nil, err
	}
	if s.deploys == nil {
		return nil, errors.New("deploy engine unavailable")
	}
	runs, err := s.deploys.Store().List()
	if err != nil {
		return nil, err
	}
	out := make([]map[string]any, 0)
	for _, r := range runs {
		if r.Project != project {
			continue
		}
		s.fillDeployActorName(&r)
		out = append(out, userMCPDeployRunJSON(r))
		if len(out) >= userMCPDeployListCap {
			break
		}
	}
	envs := s.cfg.ProjectDeployEnvNames(project)
	if envs == nil {
		envs = []string{}
	}
	gated := map[string]bool{}
	envRows := make([]map[string]any, 0, len(envs))
	for _, env := range envs {
		needSHA := false
		if envCfg, ok := s.cfg.ProjectDeployEnv(project, env); ok && envCfg.RequireCapability != "" {
			needSHA = true
		}
		gated[env] = needSHA
		envRows = append(envRows, map[string]any{"name": env, "gated": needSHA, "expectSha": needSHA})
	}
	result := map[string]any{
		"project":          project,
		"deployEnabled":    s.cfg.ProjectDeployEnabled(project),
		"featureOn":        s.cfg.FeatureDeploy(),
		"environments":     envs,
		"environmentGates": envRows,
		"gated":            gated,
		"runs":             out,
		"canGenerate": s.cfg.FeatureStartSessions() &&
			config.RoleAtLeast(p.Role, config.WebRoleMember) &&
			s.cfg.ResolveCapabilities(project, p.ActorID).CanShip(),
	}
	s.userMCPAttachDeployPipeline(p, project, args, result)
	can := map[string]bool{}
	for _, env := range result["environments"].([]string) {
		can[env] = s.userMCPCanDeploy(p, project, env)
	}
	result["canDeploy"] = can
	return result, nil
}

// userMCPCanDeploy is what the trigger checks before it runs anything.
func (s *Server) userMCPCanDeploy(p userMCPPrincipal, project, env string) bool {
	if !s.cfg.FeatureDeploy() || !config.RoleAtLeast(p.Role, config.WebRoleMember) {
		return false
	}
	required := ""
	if policy, ok := s.cfg.ProjectDeployEnv(project, env); ok {
		required = policy.RequireCapability
	}
	return deploy.CapabilityAllows(s.cfg.ResolveCapabilities(project, p.ActorID), required)
}

// userMCPAttachDeployPipeline fills the selected catalog repo's service ×
// environment board, shown commit, and repo picker. Paths stay off the JSON.
func (s *Server) userMCPAttachDeployPipeline(p userMCPPrincipal, project string, args map[string]any, result map[string]any) {
	result["repos"] = []map[string]any{}
	result["rows"] = []map[string]any{}
	result["notConfigured"] = false
	result["manifestPath"] = userMCPDeployManifestPath(s.cfg, project)
	owner := strings.TrimSpace(argString(args, "owner"))
	repo := strings.TrimSpace(argString(args, "repo"))
	catalog, catErr := s.cfg.ProjectRepoCatalogWith(userMCPCtx(), project, nil)
	if catErr == nil && len(catalog) > 0 {
		result["repos"] = userMCPCatalogReposJSON(catalog)
	}
	repoPath, slug, repoErr := s.userMCPDeployRepo(p, project, owner, repo)
	if repoErr != nil {
		result["pipelineError"] = audit.ScrubPaths(repoErr.Error())
		return
	}
	if o, r, ok := strings.Cut(slug, "/"); ok {
		result["owner"] = o
		result["repo"] = r
	}
	s.fetchDeployRepo(userMCPCtx(), project, repoPath)
	pref := s.cfg.ProjectPrimaryBranch(project)
	ref := gitworktree.PrimaryStartRef(userMCPCtx(), repoPath, pref)
	result["ref"] = ref
	if sha, err := gitworktree.ResolveRefSHA(userMCPCtx(), repoPath, ref); err == nil {
		result["sha"] = sha
	}
	manifestPath := s.cfg.ProjectDeployManifestPath(project)
	m, err := deploy.LoadAt(userMCPCtx(), deploy.Runner(s.ghRun()), repoPath, ref, manifestPath)
	switch {
	case errors.Is(err, deploy.ErrNoManifest):
		result["notConfigured"] = true
		return
	case err != nil:
		result["pipelineError"] = audit.ScrubPaths(err.Error())
		return
	}
	if len(m.Environments) > 0 {
		result["environments"] = m.Environments
		gated := map[string]bool{}
		envRows := make([]map[string]any, 0, len(m.Environments))
		for _, env := range m.Environments {
			needSHA := false
			if envCfg, ok := s.cfg.ProjectDeployEnv(project, env); ok && envCfg.RequireCapability != "" {
				needSHA = true
			}
			gated[env] = needSHA
			envRows = append(envRows, map[string]any{"name": env, "gated": needSHA, "expectSha": needSHA})
		}
		result["gated"] = gated
		result["environmentGates"] = envRows
	}
	lanes, lanesErr := s.deployLanesOf(project)
	if lanesErr != nil {
		lanes.clipped = true // not known, which is not "nothing is live"
	}
	rows := make([]map[string]any, 0, len(m.Services))
	for _, name := range m.ServiceNames() {
		cells := make([]map[string]any, 0, len(m.Environments))
		for _, env := range m.Environments {
			cell := map[string]any{"env": env, "deployable": false}
			steps, resErr := m.Resolve(name, env)
			if resErr != nil {
				cell["reason"] = resErr.Error()
			} else {
				cell["deployable"] = true
				cell["steps"] = len(steps)
				planned := make([]map[string]any, 0, len(steps))
				for _, step := range steps {
					planned = append(planned, map[string]any{
						"name":      step.Name,
						"timeoutMs": step.TimeoutMs,
						"command":   step.Command,
					})
				}
				cell["planned"] = planned
			}
			lanes.add(cell, deploy.LaneKey(project, slug, name, env))
			cells = append(cells, cell)
		}
		rows = append(rows, map[string]any{"service": name, "dir": m.Dir(name), "cells": cells})
	}
	result["rows"] = rows
}

// fetchDeployRepo fetches, unless that was done a short time ago.
func (s *Server) fetchDeployRepo(ctx context.Context, project, dir string) {
	if mins := s.cfg.ProjectRepoFetchIntervalMinutes(project); mins > 0 {
		g := s.cfg.ProjectGrokOriginSettings(project)
		_, _ = gitworktree.MaybeFetchOpts(ctx, dir, time.Duration(mins)*time.Minute, gitworktree.FetchOpts{PreferGrokOrigin: g.Prefer, GrokOriginRepo: g.Repo})
	}
}

// userMCPDeployManifestPath is the repo-relative pipeline file the web Deploys
// subtitle prints. An absolute checkout path is dropped.
func userMCPDeployManifestPath(cfg *config.Config, project string) string {
	path := deploy.DefaultManifestPath
	if cfg != nil {
		if p := strings.TrimSpace(cfg.ProjectDeployManifestPath(project)); p != "" {
			path = p
		}
	}
	if filepath.IsAbs(path) {
		return deploy.DefaultManifestPath
	}
	return path
}

func (s *Server) userMCPDeployGet(p userMCPPrincipal, args map[string]any) (map[string]any, error) {
	run, err := s.userMCPLoadDeployRun(p, argString(args, "project"), argString(args, "runId"))
	if err != nil {
		return nil, err
	}
	s.fillDeployRunDisplay(p, &run)
	out := userMCPDeployRunJSON(run)
	out["canDeploy"] = s.userMCPCanDeploy(p, run.Project, run.Env)
	lanes, err := s.deployLanesOf(run.Project)
	if err != nil {
		lanes.clipped = true // the run is there, only what is live is not known
	}
	if st := lanes.lanes[run.Lane()]; st.HasCurrent {
		out["live"] = s.deployLiveJSON(st.Current)
	} else if lanes.clipped {
		out["liveUnknown"] = true
	}
	return out, nil
}

// fillDeployRunDisplay copies the commit subject and actor display name onto a
// run the engine stored without them. Trigger records the SHA and actor id;
// the phone title row is blank when subject is the empty string.
func (s *Server) fillDeployRunDisplay(p userMCPPrincipal, run *deploy.Run) {
	if run == nil {
		return
	}
	if strings.TrimSpace(run.Subject) == "" && strings.TrimSpace(run.SHA) != "" {
		owner, repo := "", ""
		if o, r, ok := strings.Cut(run.Repo, "/"); ok {
			owner, repo = o, r
		}
		if path, _, err := s.userMCPDeployRepo(p, run.Project, owner, repo); err == nil {
			if detail, showErr := ghpr.ShowCommitMetaWith(userMCPCtx(), s.ghRun(), path, run.SHA); showErr == nil {
				run.Subject = strings.TrimSpace(detail.Subject)
			}
		}
	}
	s.fillDeployActorName(run)
}

// fillDeployActorName replaces a missing actor name, or a name that is only
// the actor id, with the signed-in display name. List rows used to print 111
// for older runs whose records never stored Admin.
func (s *Server) fillDeployActorName(run *deploy.Run) {
	if run == nil {
		return
	}
	id := strings.TrimSpace(run.ActorID)
	name := strings.TrimSpace(run.ActorName)
	if id == "" {
		return
	}
	if name != "" && name != id {
		return
	}
	if resolved := s.displayNameFor(id); resolved != "" {
		run.ActorName = resolved
	}
}

func (s *Server) userMCPDeployLog(p userMCPPrincipal, args map[string]any) (map[string]any, error) {
	run, err := s.userMCPLoadDeployRun(p, argString(args, "project"), argString(args, "runId"))
	if err != nil {
		return nil, err
	}
	idx := run.CurrentStep
	if n, ok := opsArgInt(args, "step"); ok && n >= 0 && n < len(run.Steps) {
		idx = n
	}
	name := ""
	if idx >= 0 && idx < len(run.Steps) {
		name = run.Steps[idx].Name
	}
	full, _ := opsArgBool(args, "full")
	var chunk []byte
	clipped := false
	var logErr error
	if full {
		chunk, _, logErr = s.deploys.Store().ReadStepLog(run.ID, idx, name, 0)
	} else {
		chunk, clipped, logErr = s.deploys.Store().ReadStepLogTail(run.ID, idx, name, deploy.LiveLogTailBytes)
	}
	if logErr != nil {
		return nil, logErr
	}
	return map[string]any{
		"runId":   run.ID,
		"project": run.Project,
		"step":    idx,
		"name":    name,
		"log":     string(chunk),
		"clipped": clipped,
		"full":    full,
	}, nil
}

func (s *Server) userMCPDeployTrigger(p userMCPPrincipal, args map[string]any) (map[string]any, error) {
	if !s.cfg.FeatureDeploy() || !config.RoleAtLeast(p.Role, config.WebRoleMember) {
		return nil, errUserMCPNotFound
	}
	project, err := s.userMCPOpsProject(p, argString(args, "project"))
	if err != nil {
		return nil, err
	}
	env := strings.TrimSpace(argString(args, "env"))
	service := strings.TrimSpace(argString(args, "service"))
	services := opsArgStringSlice(args, "services")
	if len(services) > 0 && service != "" {
		return nil, errors.New("give service or services, not both")
	}
	ref := strings.TrimSpace(argString(args, "ref"))
	expect := strings.TrimSpace(cmp.Or(argString(args, "expectSha"), argString(args, "expect_sha")))
	if envCfg, ok := s.cfg.ProjectDeployEnv(project, env); ok && strings.TrimSpace(envCfg.RequireCapability) != "" && expect == "" {
		denied := errors.New("gated environment requires expectSha")
		s.auditUserP(p, "deploy.trigger", denied, deployTriggerDetail(project, service, services, env, ref))
		return nil, denied
	}
	repoPath, slug, err := s.userMCPDeployRepo(p, project, argString(args, "owner"), argString(args, "repo"))
	if err != nil {
		s.auditUserP(p, "deploy.trigger", err, deployTriggerDetail(project, service, services, env, ref))
		return nil, err
	}
	if s.deploys == nil {
		return nil, errors.New("deploy engine unavailable")
	}
	targets := services
	if len(targets) == 0 {
		targets = []string{service}
	}
	runs, trigErr := s.deploys.TriggerAll(userMCPCtx(), deploy.TriggerRequest{
		Project: project, Repo: slug, RepoPath: repoPath,
		Env: env, Ref: ref,
		ExpectSHA: expect,
		Actor:     deploy.Actor{ID: p.ActorID, Name: p.DisplayName},
		Caps:      s.cfg.ResolveCapabilities(project, p.ActorID),
	}, targets)
	// One row for each run, so a search for a service finds it whichever way it was
	// started. Runs that began before an error are here too.
	for _, run := range runs {
		s.auditUserP(p, "deploy.trigger", nil, map[string]any{
			"project": project, "service": run.Service, "env": env, "ref": ref, "sha": run.SHA, "runId": run.ID,
		})
	}
	if trigErr != nil {
		s.auditUserP(p, "deploy.trigger", trigErr, deployTriggerDetail(project, service, services, env, ref))
	}
	if errors.Is(trigErr, deploy.ErrNotEnabled) && p.isAgent() {
		// Only agents read tool names; the apps show this error to a person.
		return nil, fmt.Errorf("%w; it may deploy through GitHub Actions: see actions_list, and actions_dispatch if you have it", trigErr)
	}
	if trigErr != nil && len(runs) > 0 {
		return nil, fmt.Errorf("only %d of %d deploys started: %w", len(runs), len(targets), trigErr)
	}
	if trigErr != nil {
		return nil, trigErr
	}
	if len(services) == 0 {
		return userMCPDeployRunJSON(runs[0]), nil
	}
	rows := make([]map[string]any, 0, len(runs))
	for _, run := range runs {
		rows = append(rows, userMCPDeployRunJSON(run))
	}
	return map[string]any{"project": project, "env": env, "sha": runs[0].SHA, "runs": rows}, nil
}

func deployTriggerDetail(project, service string, services []string, env, ref string) map[string]any {
	d := map[string]any{"project": project, "service": service, "env": env, "ref": ref}
	if len(services) > 0 {
		d["service"] = strings.Join(services, ", ")
	}
	return d
}

func (s *Server) userMCPDeployCancel(p userMCPPrincipal, args map[string]any) (map[string]any, error) {
	if !s.cfg.FeatureDeploy() || !config.RoleAtLeast(p.Role, config.WebRoleMember) {
		return nil, errUserMCPNotFound
	}
	run, err := s.userMCPLoadDeployRun(p, argString(args, "project"), argString(args, "runId"))
	if err != nil {
		return nil, err
	}
	cancelErr := s.deploys.Cancel(run.ID)
	s.auditUserP(p, "deploy.cancel", cancelErr, map[string]any{
		"project": run.Project, "runId": run.ID,
	})
	if cancelErr != nil {
		return nil, cancelErr
	}
	return map[string]any{"ok": true, "runId": run.ID, "project": run.Project}, nil
}

func (s *Server) userMCPDeployRedeploy(p userMCPPrincipal, args map[string]any) (map[string]any, error) {
	if !s.cfg.FeatureDeploy() || !config.RoleAtLeast(p.Role, config.WebRoleMember) {
		return nil, errUserMCPNotFound
	}
	src, err := s.userMCPLoadDeployRun(p, argString(args, "project"), argString(args, "runId"))
	if err != nil {
		return nil, err
	}
	owner, repo := "", ""
	if o, r, found := strings.Cut(src.Repo, "/"); found {
		owner, repo = o, r
	}
	repoPath, slug, err := s.userMCPDeployRepo(p, src.Project, owner, repo)
	if err != nil {
		s.auditUserP(p, "deploy.redeploy", err, map[string]any{
			"project": src.Project, "sourceRunId": src.ID,
		})
		return nil, err
	}
	run, trigErr := s.deploys.Trigger(userMCPCtx(), deploy.TriggerRequest{
		Project: src.Project, Repo: slug, RepoPath: repoPath,
		Service: src.Service, Env: src.Env,
		Actor:      deploy.Actor{ID: p.ActorID, Name: p.DisplayName},
		Caps:       s.cfg.ResolveCapabilities(src.Project, p.ActorID),
		RedeployOf: src.ID,
	})
	s.auditUserP(p, "deploy.redeploy", trigErr, map[string]any{
		"project": src.Project, "service": src.Service, "env": src.Env,
		"sha": src.SHA, "sourceRunId": src.ID, "runId": run.ID, "refCheck": run.RefCheck,
	})
	if trigErr != nil {
		return nil, trigErr
	}
	return userMCPDeployRunJSON(run), nil
}

func (s *Server) userMCPDeployGenerate(p userMCPPrincipal, args map[string]any) (map[string]any, error) {
	if !s.cfg.FeatureStartSessions() || !config.RoleAtLeast(p.Role, config.WebRoleMember) {
		return nil, errUserMCPNotFound
	}
	project, err := s.userMCPOpsProject(p, argString(args, "project"))
	if err != nil {
		return nil, err
	}
	if !s.cfg.ResolveCapabilities(project, p.ActorID).CanShip() {
		denied := errors.New("you do not have permission to start sessions for this project")
		s.auditUserP(p, audit.ActionSessionStart, denied, map[string]any{
			"project": project, "kind": "deploy.manifest",
		})
		return nil, denied
	}
	if err := s.checkStartRateActor(p.ActorID); err != nil {
		s.auditUserP(p, audit.ActionSessionStart, err, map[string]any{
			"project": project, "kind": "deploy.manifest",
		})
		return nil, err
	}
	repoPath, _, err := s.userMCPDeployRepo(p, project, argString(args, "owner"), argString(args, "repo"))
	if err != nil {
		return nil, err
	}
	existing := ""
	manifestPath := s.cfg.ProjectDeployManifestPath(project)
	pref := s.cfg.ProjectPrimaryBranch(project)
	ref := gitworktree.PrimaryStartRef(userMCPCtx(), repoPath, pref)
	if raw, readErr := deploy.ReadRawManifestAt(userMCPCtx(), deploy.Runner(s.ghRun()), repoPath, ref, manifestPath); readErr == nil {
		existing = raw
	}
	envs := s.cfg.ProjectDeployEnvNames(project)
	envKeys := map[string][]string{}
	for _, env := range envs {
		if cfg, ok := s.cfg.ProjectDeployEnv(project, env); ok {
			envKeys[env] = slices.Collect(maps.Keys(cfg.Env))
		}
	}
	res, startErr := s.bot.StartDeployManifestDraft(bot.DeployManifestOpts{
		Project:      project,
		Actor:        bot.Actor{ID: p.ActorID, DisplayName: p.DisplayName},
		ManifestPath: manifestPath,
		Environments: envs,
		EnvKeys:      envKeys,
		Existing:     existing,
		Requirements: argString(args, "requirements"),
		Model:        strings.TrimSpace(argString(args, "model")),
	})
	s.auditUserP(p, audit.ActionSessionStart, startErr, map[string]any{
		"project": project, "kind": "deploy.manifest", "threadId": res.ThreadID,
		"existing": existing != "", "envs": len(envs),
	})
	if startErr != nil {
		return nil, startErr
	}
	return map[string]any{
		"sessionId": res.ThreadID,
		"status":    string(res.Status),
		"url":       s.sessionPublicURL(res.ThreadID),
	}, nil
}

func (s *Server) userMCPActionsList(p userMCPPrincipal, args map[string]any) (map[string]any, error) {
	project := argString(args, "project")
	active, cwd, err := s.userMCPOpsRepo(p, project, argString(args, "owner"), argString(args, "repo"))
	if err != nil {
		return nil, err
	}
	project, _ = s.userMCPOpsProject(p, project)
	workflows, wfErr := s.cachedListWorkflows(userMCPCtx(), project, active.Owner, active.Repo, cwd)
	if wfErr != nil {
		return nil, wfErr
	}
	workflowID := userMCPActionsWorkflowID(workflows, argString(args, "workflow"))
	runs, runErr := s.cachedListRuns(userMCPCtx(), project, active.Owner, active.Repo, cwd, ghpr.RunListOpts{
		WorkflowID: workflowID,
		Branch:     strings.TrimSpace(argString(args, "branch")),
	})
	if runErr != nil {
		return nil, runErr
	}
	remoteBranches, _ := ghpr.ListRemoteBranchesWith(userMCPCtx(), s.ghRun(), cwd)
	wfRows := make([]map[string]any, 0, len(workflows))
	pref := s.cfg.ProjectPrimaryBranch(project)
	primaryRef, refErr := ghpr.ResolveOriginPrimaryRef(userMCPCtx(), s.ghRun(), cwd, pref)
	for _, wf := range workflows {
		row := map[string]any{
			"id": wf.ID, "name": wf.Name, "path": wf.Path, "state": wf.State, "dispatchable": false,
		}
		if refErr == nil {
			if raw, readErr := ghpr.WorkflowFileAtRefWith(userMCPCtx(), s.ghRun(), cwd, primaryRef, wf.Path); readErr == nil {
				if spec, parseErr := ghpr.ParseWorkflowDispatch(raw); parseErr == nil && spec.Dispatchable {
					row["dispatchable"] = true
					row["inputs"] = userMCPDispatchInputsJSON(spec.Inputs)
				}
			}
		}
		branches, locked := s.cfg.ActionsDispatchBranches(project, active.Owner, active.Repo, wf.Path)
		row["locked"] = locked
		row["branches"] = userMCPActionsWorkflowBranches(locked, branches, remoteBranches)
		wfRows = append(wfRows, row)
	}
	runRows := make([]map[string]any, 0, len(runs))
	for _, r := range runs {
		runRows = append(runRows, map[string]any{
			"id": r.ID, "number": r.Number, "title": r.Title, "workflowName": r.WorkflowName,
			"branch": r.Branch, "headSha": r.HeadSHA, "event": r.Event, "status": r.Status,
			"conclusion": r.Conclusion, "url": r.URL, "createdAt": r.CreatedAt, "updatedAt": r.UpdatedAt,
		})
	}
	return map[string]any{
		"project": project, "owner": active.Owner, "repo": active.Repo,
		"workflows": wfRows, "runs": runRows,
	}, nil
}

func (s *Server) userMCPActionsRun(p userMCPPrincipal, args map[string]any) (map[string]any, error) {
	project := argString(args, "project")
	active, cwd, err := s.userMCPOpsRepo(p, project, argString(args, "owner"), argString(args, "repo"))
	if err != nil {
		return nil, err
	}
	runID, err := strconv.ParseInt(strings.TrimSpace(argString(args, "runId")), 10, 64)
	if err != nil || runID <= 0 {
		return nil, errors.New("invalid run id")
	}
	detail, err := ghpr.RunDetailWith(userMCPCtx(), s.ghRun(), cwd, runID)
	if err != nil {
		return nil, err
	}
	jobs := userMCPActionJobsJSON(detail.Jobs)
	out := map[string]any{
		"project": project, "owner": active.Owner, "repo": active.Repo,
		"id": detail.ID, "attempt": detail.Attempt, "title": detail.Title,
		"workflowName": detail.WorkflowName, "branch": detail.Branch, "headSha": detail.HeadSHA,
		"event": detail.Event, "status": detail.Status, "conclusion": detail.Conclusion,
		"url": detail.URL, "createdAt": detail.CreatedAt, "updatedAt": detail.UpdatedAt,
		"jobs":   jobs,
		"canFix": runFailed(detail) && slices.Contains(ownCodeEvents, detail.Event),
		"canRerun": detail.Status == "completed" && s.cfg.FeatureGitHubWrites() && config.RoleAtLeast(p.Role, config.WebRoleMember) &&
			s.cfg.ResolveCapabilities(strings.TrimSpace(project), p.ActorID).GithubWrites,
	}
	s.addActionsRunPR(out, strings.TrimSpace(project), active.Owner, active.Repo, detail)
	if jobID, ok := opsArgInt64(args, "jobId"); ok && jobID > 0 {
		logText, logErr := ghpr.JobLogWith(userMCPCtx(), s.ghRun(), cwd, runID, jobID, actionsJobLogMaxRunes)
		if logErr != nil {
			return nil, logErr
		}
		out["jobId"] = jobID
		out["jobLog"] = logText
		out["jobLogClipped"] = len([]rune(logText)) >= actionsJobLogMaxRunes
		images := []map[string]any{}
		for _, img := range ghpr.ExtractJobLogSummary(logText).Images {
			images = append(images, map[string]any{"ref": img.Ref, "digest": img.Digest})
		}
		out["jobLogImages"] = images
	}
	return out, nil
}

func userMCPActionJobsJSON(jobs []ghpr.RunJob) []map[string]any {
	out := make([]map[string]any, 0, len(jobs))
	for _, j := range jobs {
		steps := make([]map[string]any, 0, len(j.Steps))
		for _, st := range j.Steps {
			steps = append(steps, map[string]any{
				"name": st.Name, "status": st.Status, "conclusion": st.Conclusion, "number": st.Number,
			})
		}
		row := map[string]any{
			"id": j.ID, "name": j.Name, "status": j.Status, "conclusion": j.Conclusion, "url": j.URL,
			"steps": steps,
		}
		if !j.StartedAt.IsZero() {
			row["startedAt"] = userMCPTimeJSON(j.StartedAt)
			if !j.CompletedAt.IsZero() {
				row["completedAt"] = userMCPTimeJSON(j.CompletedAt)
			}
		}
		if st, ok := failedStep(j); ok {
			row["failedStep"] = map[string]any{"number": st.Number, "name": st.Name}
		}
		out = append(out, row)
	}
	return out
}

func (s *Server) userMCPActionsDispatch(p userMCPPrincipal, args map[string]any) (map[string]any, error) {
	if !s.cfg.FeatureGitHubWrites() || !config.RoleAtLeast(p.Role, config.WebRoleMember) {
		return nil, errUserMCPNotFound
	}
	project := strings.TrimSpace(argString(args, "project"))
	owner := strings.TrimSpace(argString(args, "owner"))
	repo := strings.TrimSpace(argString(args, "repo"))
	workflow := strings.TrimSpace(argString(args, "workflow"))
	ref := strings.TrimSpace(argString(args, "ref"))
	detail := map[string]any{"project": project, "owner": owner, "repo": repo, "workflow": workflow, "ref": ref}

	if _, err := s.userMCPOpsProject(p, project); err != nil {
		s.auditUserP(p, audit.ActionActionsDispatch, err, detail)
		return nil, err
	}
	active, cwd, err := s.userMCPOpsRepo(p, project, owner, repo)
	if err != nil {
		s.auditUserP(p, audit.ActionActionsDispatch, err, detail)
		return nil, err
	}
	owner, repo = active.Owner, active.Repo
	detail["owner"], detail["repo"] = owner, repo

	if !s.cfg.ResolveCapabilities(project, p.ActorID).GithubWrites {
		denied := errors.New("not allowed to dispatch workflows for this project")
		s.auditUserP(p, audit.ActionActionsDispatch, denied, detail)
		return nil, errUserMCPForbidden
	}
	if workflow == "" {
		bad := errors.New("workflow is required")
		s.auditUserP(p, audit.ActionActionsDispatch, bad, detail)
		return nil, bad
	}
	if ref == "" {
		bad := errors.New("branch (ref) is required")
		s.auditUserP(p, audit.ActionActionsDispatch, bad, detail)
		return nil, bad
	}

	workflows, listErr := s.cachedListWorkflows(userMCPCtx(), project, owner, repo, cwd)
	if listErr != nil {
		s.auditUserP(p, audit.ActionActionsDispatch, listErr, detail)
		return nil, listErr
	}
	var found *ghpr.WorkflowInfo
	wfBase := filepath.Base(workflow)
	for i := range workflows {
		w := &workflows[i]
		if w.Path == workflow || filepath.Base(w.Path) == wfBase ||
			strings.EqualFold(filepath.Base(w.Path), wfBase) ||
			strconv.FormatInt(w.ID, 10) == workflow {
			found = w
			break
		}
	}
	if found == nil {
		bad := fmt.Errorf("workflow %q not found", workflow)
		s.auditUserP(p, audit.ActionActionsDispatch, bad, detail)
		return nil, bad
	}
	detail["workflow"] = found.Path

	pref := s.cfg.ProjectPrimaryBranch(project)
	primaryRef, refErr := ghpr.ResolveOriginPrimaryRef(userMCPCtx(), s.ghRun(), cwd, pref)
	if refErr != nil {
		s.auditUserP(p, audit.ActionActionsDispatch, refErr, detail)
		return nil, refErr
	}
	raw, readErr := ghpr.WorkflowFileAtRefWith(userMCPCtx(), s.ghRun(), cwd, primaryRef, found.Path)
	if readErr != nil {
		s.auditUserP(p, audit.ActionActionsDispatch, readErr, detail)
		return nil, readErr
	}
	spec, parseErr := ghpr.ParseWorkflowDispatch(raw)
	if parseErr != nil || !spec.Dispatchable {
		bad := fmt.Errorf("workflow %q is not dispatchable", filepath.Base(found.Path))
		if parseErr != nil {
			bad = fmt.Errorf("workflow %q is not dispatchable: %w", filepath.Base(found.Path), parseErr)
		}
		s.auditUserP(p, audit.ActionActionsDispatch, bad, detail)
		return nil, bad
	}
	if branches, locked := s.cfg.ActionsDispatchBranches(project, owner, repo, found.Path); locked {
		if !slices.Contains(branches, ref) {
			denied := fmt.Errorf("ref %q is not allowed for this workflow (allowed: %s)",
				ref, strings.Join(branches, ", "))
			s.auditUserP(p, audit.ActionActionsDispatch, denied, detail)
			return nil, denied
		}
	}
	inputs, inputErr := userMCPDispatchInputs(args, spec)
	if inputErr != nil {
		s.auditUserP(p, audit.ActionActionsDispatch, inputErr, detail)
		return nil, inputErr
	}
	if len(inputs) > 0 {
		detail["inputs"] = len(inputs)
	}
	dispErr := ghpr.DispatchWorkflowWith(userMCPCtx(), s.ghRun(), cwd, owner, repo, found.Path, ref, inputs)
	s.auditUserP(p, audit.ActionActionsDispatch, dispErr, detail)
	s.invalidateActionsRunsCache(project, owner, repo)
	if dispErr != nil {
		return nil, dispErr
	}
	return map[string]any{
		"ok": true, "project": project, "owner": owner, "repo": repo,
		"workflow": found.Path, "ref": ref,
	}, nil
}

func userMCPActionsWorkflowID(workflows []ghpr.WorkflowInfo, raw string) int64 {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return 0
	}
	if id, err := strconv.ParseInt(raw, 10, 64); err == nil && id > 0 {
		return id
	}
	base := filepath.Base(raw)
	for _, wf := range workflows {
		if wf.Path == raw || wf.Name == raw || filepath.Base(wf.Path) == base || strings.EqualFold(filepath.Base(wf.Path), base) {
			return wf.ID
		}
	}
	return 0
}

func userMCPActionsWorkflowBranches(locked bool, ruleBranches, remote []string) []string {
	if locked {
		if ruleBranches == nil {
			return []string{}
		}
		return ruleBranches
	}
	if remote == nil {
		return []string{}
	}
	return remote
}

func userMCPDispatchInputsJSON(inputs []ghpr.DispatchInput) []map[string]any {
	rows := make([]map[string]any, 0, len(inputs))
	for _, inp := range inputs {
		row := map[string]any{
			"name": inp.Name, "description": inp.Description, "required": inp.Required,
			"default": inp.Default, "type": inp.Type,
		}
		if len(inp.Options) > 0 {
			row["options"] = inp.Options
		}
		rows = append(rows, row)
	}
	return rows
}

func userMCPDispatchInputs(args map[string]any, spec ghpr.DispatchSpec) (map[string]string, error) {
	if len(spec.Inputs) == 0 {
		return nil, nil
	}
	raw := map[string]any{}
	if args != nil {
		if v, ok := args["inputs"]; ok && v != nil {
			if m, ok := v.(map[string]any); ok {
				raw = m
			}
		}
	}
	out := make(map[string]string, len(spec.Inputs))
	for _, inp := range spec.Inputs {
		val, present := raw[inp.Name]
		typ := strings.ToLower(strings.TrimSpace(inp.Type))
		if typ == "boolean" {
			if present {
				switch t := val.(type) {
				case bool:
					if t {
						out[inp.Name] = "true"
					} else {
						out[inp.Name] = "false"
					}
				default:
					s := strings.TrimSpace(fmt.Sprint(val))
					if s == "1" || strings.EqualFold(s, "true") || strings.EqualFold(s, "on") {
						out[inp.Name] = "true"
					} else {
						out[inp.Name] = "false"
					}
				}
			} else if inp.Default != "" {
				out[inp.Name] = inp.Default
			} else {
				out[inp.Name] = "false"
			}
			continue
		}
		s := ""
		if present && val != nil {
			s = strings.TrimSpace(fmt.Sprint(val))
		}
		if !present || s == "" {
			if inp.Default != "" {
				out[inp.Name] = inp.Default
				continue
			}
			if inp.Required {
				return nil, fmt.Errorf("input %q is required", inp.Name)
			}
			continue
		}
		out[inp.Name] = s
	}
	return out, nil
}

func (s *Server) userMCPFilesTarget(p userMCPPrincipal, project string) (string, *config.StorageConfig, filestore.Backend, error) {
	project, err := s.userMCPOpsProject(p, project)
	if err != nil {
		return "", nil, nil, err
	}
	st := s.cfg.EffectiveStorage(project)
	if st == nil {
		return project, nil, nil, errors.New("file storage is not configured for this project")
	}
	be, err := s.filesBackend(storageTarget(st))
	if err != nil {
		return project, st, nil, err
	}
	return project, st, be, nil
}

func (s *Server) userMCPFilesList(p userMCPPrincipal, args map[string]any) (map[string]any, error) {
	project, err := s.userMCPOpsProject(p, argString(args, "project"))
	if err != nil {
		return nil, err
	}
	prefix := strings.Trim(strings.TrimSpace(cmp.Or(argString(args, "prefix"), argString(args, "path"))), "/")
	if prefix != "" {
		if err := filestore.ValidateObjectPath(prefix); err != nil {
			return nil, fmt.Errorf("invalid path: %w", err)
		}
	}
	raw := s.cfg.ProjectStorage(project)
	global := s.cfg.GlobalStorage()
	st := s.cfg.EffectiveStorage(project)
	disabled := raw != nil && raw.Disabled
	inherited := raw == nil && global != nil && !disabled
	notConfigured := st == nil && !disabled
	if st == nil {
		return map[string]any{
			"project": project, "configured": false, "files": []map[string]any{},
			"storageDisabled": disabled, "storageNotConfigured": notConfigured,
		}, nil
	}
	be, err := s.filesBackend(storageTarget(st))
	if err != nil {
		return nil, err
	}
	listing, err := be.List(userMCPCtx(), storageTarget(st), prefix)
	if err != nil {
		return nil, err
	}
	entries := listing.Entries
	clipped := false
	total := len(entries)
	if len(entries) > filesListCap {
		entries = entries[:filesListCap]
		clipped = true
	}
	rows := make([]map[string]any, 0, len(entries))
	for _, e := range entries {
		native := isGoogleNativeMIME(e.ContentType)
		downloadable := false
		if !e.IsDir {
			downloadable = !native || driveExportsPDF(st.Backend, e.ContentType)
		}
		_, kind := fileIconKind(e.Name, e.ContentType, e.IsDir)
		row := map[string]any{
			"name": e.Name, "isDir": e.IsDir, "size": e.Size, "contentType": e.ContentType,
			"kindLabel": kind, "nativeGoogle": native, "downloadable": downloadable,
		}
		if native && !downloadable {
			row["cannotDownload"] = true
		}
		if e.OpenURL != "" {
			row["openURL"] = e.OpenURL
		}
		if e.IsDir {
			row["path"] = filestore.AppendName(prefix, e.Name)
		} else {
			row["key"] = filestore.AppendName(prefix, e.Name)
		}
		if !e.Updated.IsZero() {
			row["updated"] = e.Updated.UTC().Format(time.RFC3339)
		}
		rows = append(rows, row)
	}
	out := map[string]any{
		"project": project, "configured": true, "prefix": prefix,
		"files": rows, "total": total, "clipped": clipped,
		"storageBackend": st.Backend, "storageInherited": inherited,
		"storageDisabled": false, "storageNotConfigured": false,
	}
	if st.GCSBucket != "" {
		out["storageBucket"] = st.GCSBucket
	}
	if st.Prefix != "" {
		out["storagePrefix"] = st.Prefix
	}
	if st.DriveFolderID != "" {
		out["storageDriveFolderId"] = st.DriveFolderID
	}
	if st.IsolationSegment != "" {
		out["storageIsolation"] = st.IsolationSegment
	}
	if listing.FolderOpenURL != "" {
		out["folderOpenURL"] = listing.FolderOpenURL
	}
	return out, nil
}

// storageFile is a project storage object in a temp file. The caller removes dir.
type storageFile struct {
	project, key, path, dir string
	name, contentType       string
	size                    int64
}

// describeStorageFile checks that the caller may download the object and that it
// can be. size is what the backend says, and unknown for a Google export.
func (s *Server) describeStorageFile(p userMCPPrincipal, project, object string) (storageFile, error) {
	_, _, out, err := s.statStorageFile(p, project, object)
	return out, err
}

func (s *Server) statStorageFile(p userMCPPrincipal, project, object string) (filestore.Backend, filestore.Target, storageFile, error) {
	var tgt filestore.Target
	project, st, be, err := s.userMCPFilesTarget(p, project)
	if err != nil {
		return nil, tgt, storageFile{}, err
	}
	object = strings.Trim(strings.TrimSpace(object), "/")
	if object == "" || filestore.ValidateObjectPath(object) != nil {
		return nil, tgt, storageFile{}, errors.New("invalid object name")
	}
	tgt = storageTarget(st)
	meta, exists, err := be.Describe(userMCPCtx(), tgt, object)
	if err != nil {
		return nil, tgt, storageFile{}, err
	}
	if !exists {
		return nil, tgt, storageFile{}, errUserMCPNotFound
	}
	exportPDF := driveExportsPDF(tgt.Backend, meta.ContentType)
	if isGoogleNativeMIME(meta.ContentType) && !exportPDF {
		return nil, tgt, storageFile{}, errors.New("Google file cannot be downloaded here")
	}
	if meta.Size > maxFileDownloadBytes {
		return nil, tgt, storageFile{}, fmt.Errorf("object is %s; max download is %s", formatFileBytes(meta.Size), formatFileBytes(maxFileDownloadBytes))
	}
	out := storageFile{
		project: project, key: object, size: meta.Size,
		name: cmp.Or(meta.Name, path.Base(object)), contentType: strings.TrimSpace(meta.ContentType),
	}
	if exportPDF {
		out.contentType, out.name = "application/pdf", withPDFExt(out.name)
	}
	return be, tgt, out, nil
}

func (s *Server) fetchStorageFile(p userMCPPrincipal, project, object string) (storageFile, error) {
	be, tgt, out, err := s.statStorageFile(p, project, object)
	if err != nil {
		return out, err
	}
	if out.dir, err = os.MkdirTemp("", "grokwork-mcp-download-*"); err != nil {
		return out, err
	}
	fail := func(err error) (storageFile, error) {
		os.RemoveAll(out.dir)
		return out, err
	}
	out.path = filepath.Join(out.dir, filestore.SanitizeFilename(path.Base(out.key)))
	if err := be.Download(userMCPCtx(), tgt, out.key, out.path); err != nil {
		return fail(err)
	}
	fi, err := os.Stat(out.path)
	if err != nil {
		return fail(err)
	}
	if out.size = fi.Size(); out.size > maxFileDownloadBytes {
		return fail(fmt.Errorf("object is %s; max download is %s", formatFileBytes(out.size), formatFileBytes(maxFileDownloadBytes)))
	}
	return out, nil
}

func (s *Server) userMCPFilesDownload(p userMCPPrincipal, args map[string]any) (map[string]any, error) {
	f, err := s.fetchStorageFile(p, argString(args, "project"), cmp.Or(argString(args, "key"), argString(args, "object")))
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(f.dir)
	raw, err := os.ReadFile(f.path)
	if err != nil {
		return nil, err
	}
	return map[string]any{
		"project": f.project, "key": f.key, "name": f.name,
		"contentType": f.contentType, "encoding": "base64",
		"content": base64.StdEncoding.EncodeToString(raw),
		"size":    len(raw),
	}, nil
}

func (s *Server) userMCPFilesPreview(p userMCPPrincipal, args map[string]any) (map[string]any, error) {
	out, err := s.userMCPFilesDownload(p, args)
	if err != nil {
		return nil, err
	}
	name, _ := out["name"].(string)
	ctype, _ := out["contentType"].(string)
	kind := filePreviewKind(name, ctype)
	if kind == "" {
		return nil, errors.New("this file type cannot be previewed")
	}
	out["previewKind"] = kind
	return out, nil
}

func (s *Server) userMCPFilesUpload(p userMCPPrincipal, args map[string]any) (map[string]any, error) {
	if !s.cfg.FeatureStorage() || !config.RoleAtLeast(p.Role, config.WebRoleMember) {
		return nil, errUserMCPNotFound
	}
	project, err := s.userMCPOpsProject(p, argString(args, "project"))
	if err != nil {
		return nil, err
	}
	if !s.cfg.ResolveCapabilities(project, p.ActorID).CanStorageWrite() {
		denied := errors.New("not allowed to upload files for this project")
		s.auditUserP(p, audit.ActionStorageUpload, denied, map[string]any{"project": project})
		return nil, errUserMCPForbidden
	}
	object := strings.Trim(strings.TrimSpace(cmp.Or(argString(args, "key"), argString(args, "object"))), "/")
	if object == "" || filestore.ValidateObjectPath(object) != nil {
		return nil, errors.New("invalid object name")
	}
	uploadID := strings.TrimSpace(argString(args, "upload"))
	content := argString(args, "content")
	if _, given := args["content"]; uploadID != "" && content != "" || uploadID == "" && !given {
		return nil, errors.New("give exactly one of upload and content")
	}
	st := s.cfg.EffectiveStorage(project)
	if st == nil {
		return nil, errors.New("file storage is not configured for this project")
	}
	be, err := s.filesBackend(storageTarget(st))
	if err != nil {
		return nil, err
	}
	var file userMCPFiles
	if uploadID != "" {
		file, err = s.claimUploadIDs(p, []string{uploadID})
	} else {
		file, err = stageStorageContent(content, argString(args, "encoding"))
	}
	if err != nil {
		return nil, err
	}
	defer file.cleanup()
	fi, err := os.Stat(file.paths[0])
	if err != nil {
		return nil, errors.New("could not read the file")
	}
	if fi.Size() > maxFileUploadBytes {
		return nil, fmt.Errorf("file exceeds %s limit", formatFileBytes(maxFileUploadBytes))
	}
	overwrite, _ := opsArgBool(args, "overwrite")
	upErr := be.Upload(userMCPCtx(), file.paths[0], storageTarget(st), object, overwrite)
	file.finish(upErr) // a refused one can be stored again without sending it again
	s.auditUserP(p, audit.ActionStorageUpload, upErr, storageAuditDetail(st, project, object, fi.Size(), true))
	if upErr != nil {
		return nil, upErr
	}
	return map[string]any{"ok": true, "project": project, "key": object, "size": fi.Size()}, nil
}

// stageStorageContent puts content from a tool argument in a temp file.
func stageStorageContent(content, encoding string) (userMCPFiles, error) {
	raw, err := userMCPDecodeContent(content, encoding)
	if err != nil {
		return userMCPFiles{}, err
	}
	tmp, err := os.CreateTemp("", "grokwork-mcp-upload-*")
	if err != nil {
		return userMCPFiles{}, err
	}
	cleanup := func() { _ = os.Remove(tmp.Name()) }
	_, err = tmp.Write(raw)
	if err = cmp.Or(err, tmp.Close()); err != nil {
		cleanup()
		return userMCPFiles{}, err
	}
	return userMCPFiles{paths: []string{tmp.Name()}, finish: func(error) {}, cleanup: cleanup}, nil
}

func (s *Server) userMCPFilesDelete(p userMCPPrincipal, args map[string]any) (map[string]any, error) {
	if !s.cfg.FeatureStorage() || !config.RoleAtLeast(p.Role, config.WebRoleMember) {
		return nil, errUserMCPNotFound
	}
	project, err := s.userMCPOpsProject(p, argString(args, "project"))
	if err != nil {
		return nil, err
	}
	if !s.cfg.ResolveCapabilities(project, p.ActorID).CanStorageWrite() {
		denied := errors.New("not allowed to delete files for this project")
		s.auditUserP(p, audit.ActionStorageDelete, denied, map[string]any{"project": project})
		return nil, errUserMCPForbidden
	}
	object := strings.Trim(strings.TrimSpace(cmp.Or(argString(args, "key"), argString(args, "object"))), "/")
	st := s.cfg.EffectiveStorage(project)
	if st == nil {
		return nil, errors.New("file storage is not configured for this project")
	}
	if object == "" || filestore.ValidateObjectPath(object) != nil {
		err := errors.New("invalid object name")
		s.auditUserP(p, audit.ActionStorageDelete, err, storageAuditDetail(st, project, object, 0, false))
		return nil, err
	}
	be, err := s.filesBackend(storageTarget(st))
	if err != nil {
		s.auditUserP(p, audit.ActionStorageDelete, err, storageAuditDetail(st, project, object, 0, false))
		return nil, err
	}
	delErr := be.Delete(userMCPCtx(), storageTarget(st), object)
	s.auditUserP(p, audit.ActionStorageDelete, delErr, storageAuditDetail(st, project, object, 0, false))
	if delErr != nil {
		return nil, delErr
	}
	return map[string]any{"ok": true, "project": project, "key": object}, nil
}

func userMCPDecodeContent(content, encoding string) ([]byte, error) {
	encoding = strings.ToLower(strings.TrimSpace(encoding))
	switch encoding {
	case "", "text", "utf8", "utf-8":
		return []byte(content), nil
	case "base64":
		raw, err := base64.StdEncoding.DecodeString(content)
		if err != nil {
			return nil, fmt.Errorf("invalid base64 content: %w", err)
		}
		return raw, nil
	default:
		return nil, fmt.Errorf("encoding must be text or base64")
	}
}

func (s *Server) userMCPRepoFetch(p userMCPPrincipal, args map[string]any, kind string) (map[string]any, error) {
	if !config.RoleAtLeast(p.Role, config.WebRoleMember) {
		return nil, errUserMCPForbidden
	}
	project := argString(args, "project")
	active, cwd, err := s.userMCPOpsRepo(p, project, argString(args, "owner"), argString(args, "repo"))
	if err != nil {
		return nil, err
	}
	project, _ = s.userMCPOpsProject(p, project)
	opts := gitworktree.FetchOpts{}
	g := s.cfg.ProjectGrokOriginSettings(project)
	opts.PreferGrokOrigin = g.Prefer
	opts.GrokOriginRepo = g.Repo
	fetchErr := ghpr.FetchWithOpts(userMCPCtx(), s.ghRun(), cwd, opts)
	s.auditUserP(p, audit.ActionGitFetch, fetchErr, map[string]any{
		"project": project, "owner": active.Owner, "repo": active.Repo, "kind": kind,
	})
	if fetchErr != nil {
		return nil, fetchErr
	}
	gitworktree.NoteFetched(cwd)
	return map[string]any{"ok": true, "project": project, "owner": active.Owner, "repo": active.Repo}, nil
}

func (s *Server) userMCPCommitsCherryPick(p userMCPPrincipal, args map[string]any) (map[string]any, error) {
	if !config.RoleAtLeast(p.Role, config.WebRoleMember) {
		return nil, errUserMCPForbidden
	}
	project, err := s.userMCPOpsProject(p, argString(args, "project"))
	if err != nil {
		return nil, err
	}
	target := strings.TrimSpace(argString(args, "target"))
	shas := opsArgStringSlice(args, "shas")
	detail := map[string]any{"project": project, "target": target}
	if !s.cfg.ResolveCapabilities(project, p.ActorID).CanShip() {
		denied := errors.New("not allowed to cherry-pick for this project")
		s.auditUserP(p, audit.ActionGitCherryPick, denied, detail)
		return nil, errUserMCPForbidden
	}
	active, cwd, err := s.userMCPOpsRepo(p, project, argString(args, "owner"), argString(args, "repo"))
	if err != nil {
		s.auditUserP(p, audit.ActionGitCherryPick, err, detail)
		return nil, err
	}
	detail["owner"], detail["repo"] = active.Owner, active.Repo
	allowed := s.userMCPCherryPickTargets(project, cwd)
	if target == "" || !slices.Contains(allowed, target) {
		denied := errors.New("cherry-pick target is not allowlisted")
		s.auditUserP(p, audit.ActionGitCherryPick, denied, detail)
		return nil, denied
	}
	if s.cfg.ProjectForcePushTargets(project) {
		denied := errors.New("this project force-pushes onto target branches; use Force-push")
		if p.isUserMCP() {
			denied = errors.New("this project force-pushes onto target branches; use " + usermcp.ToolCommitForcePush)
		}
		s.auditUserP(p, audit.ActionGitCherryPick, denied, detail)
		return nil, denied
	}
	conflictReply := func(id string, files []string) map[string]any {
		out := map[string]any{
			"ok": false, "conflict": true, "jobId": id, "project": project, "target": target,
			"files": files, "url": "/projects/" + project + "/cherrypick/" + id,
		}
		if p.isUserMCP() {
			out["next"] = cherryPickNextStep
		}
		return out
	}
	if open, ok := gitworktree.OpenJobForTarget(s.cfg.DataDir, project, cwd, target); ok {
		return conflictReply(open.ID, open.Files), nil
	}
	id := cherryPickNonce()
	checkout := gitworktree.CherryPickCheckoutPath(s.cfg.DataDir, project, id)
	res, pickErr := gitworktree.CherryPick(userMCPCtx(), gitworktree.CherryPickOpts{
		Repo:             cwd,
		Checkout:         checkout,
		Target:           target,
		SHAs:             shas,
		PreferredPrimary: s.cfg.ProjectPrimaryBranch(project),
	})
	if res.Picked != nil {
		detail["picked"] = res.Picked
	}
	if res.Skipped != nil {
		detail["skipped"] = res.Skipped
	}
	if res.FromSHA != "" {
		detail["from"] = shortSHA(res.FromSHA)
	}
	if res.ToSHA != "" {
		detail["to"] = shortSHA(res.ToSHA)
	}
	detail["noop"] = res.Noop
	if cerr, ok := errors.AsType[*gitworktree.ConflictError](pickErr); ok {
		now := time.Now().UTC()
		job := gitworktree.Job{
			ID:        id,
			Project:   project,
			Owner:     active.Owner,
			Repo:      active.Repo,
			RepoPath:  cwd,
			Checkout:  checkout,
			Target:    target,
			FromSHA:   res.FromSHA,
			Picked:    res.Picked,
			Skipped:   res.Skipped,
			Current:   cerr.SHA,
			Remaining: cerr.Remaining,
			Files:     cerr.Files,
			Status:    gitworktree.JobStatusConflict,
			ActorID:   p.ActorID,
			CreatedAt: now,
			UpdatedAt: now,
		}
		detail["job"] = id
		detail["files"] = len(cerr.Files)
		if saveErr := gitworktree.SaveJob(s.cfg.DataDir, job); saveErr != nil {
			_ = gitworktree.AbortCherryPick(userMCPCtx(), cwd, checkout)
			s.auditUserP(p, audit.ActionGitCherryPick, saveErr, detail)
			return nil, saveErr
		}
		s.auditUserP(p, audit.ActionGitCherryPick, nil, detail)
		return conflictReply(id, cerr.Files), nil
	}
	s.auditUserP(p, audit.ActionGitCherryPick, pickErr, detail)
	if pickErr != nil {
		return nil, pickErr
	}
	return map[string]any{
		"ok": true, "project": project, "target": target, "noop": res.Noop,
		"picked": res.Picked, "skipped": res.Skipped,
		"from": res.FromSHA, "to": res.ToSHA,
	}, nil
}

func (s *Server) userMCPCherryPickTargets(project, repoPath string) []string {
	targets := slices.Clone(s.cfg.ProjectCherryPickTargets(project))
	if repoPath != "" && gitworktree.IsRepo(repoPath) {
		pref := s.cfg.ProjectPrimaryBranch(project)
		if name, _, err := gitworktree.ResolvePrimaryBranch(userMCPCtx(), repoPath, pref); err == nil {
			targets = slices.DeleteFunc(targets, func(t string) bool { return t == name })
		}
	}
	return targets
}

func (s *Server) userMCPConfigGet(p userMCPPrincipal, args map[string]any) (map[string]any, error) {
	if err := s.userMCPRequireAdmin(p); err != nil {
		s.auditUserP(p, audit.ActionAccessDeny, err, map[string]any{
			"tool": usermcp.ToolConfigGet, "reason": "forbidden",
		})
		return nil, err
	}
	snap := s.cfg.Snapshot()
	want := strings.TrimSpace(argString(args, "project"))
	projects := make([]map[string]any, 0, len(snap.Projects))
	for _, item := range snap.Projects {
		if want != "" && item.Name != want {
			continue
		}
		projects = append(projects, userMCPProjectConfigJSON(item))
	}
	if want != "" && len(projects) == 0 {
		return nil, errUserMCPNotFound
	}
	channels := make([]map[string]any, 0, len(snap.Channels))
	for _, ch := range snap.Channels {
		channels = append(channels, map[string]any{"channelId": ch.ChannelID, "project": ch.Project})
	}
	return map[string]any{
		"quickReviewModel":        snap.QuickReviewModel,
		"quickReviewBackupModels": userMCPStringList(snap.QuickReviewBackupModels),

		"projectAgentCompactTokens": snap.ProjectAgentCompactTokens,

		"httpListen":             snap.HTTPListen,
		"model":                  snap.Model,
		"autoModel":              autoModelJSON(s.cfg),
		"grokBin":                snap.GrokBin,
		"claudeBin":              snap.ClaudeBin,
		"agyBin":                 snap.AgyBin,
		"summarizeModel":         snap.SummarizeModel,
		"reviewModel":            snap.ReviewModel,
		"askModel":               snap.AskModel,
		"summarizeBackupModels":  userMCPStringList(snap.SummarizeBackupModels),
		"reviewBackupModels":     userMCPStringList(snap.ReviewBackupModels),
		"askBackupModels":        userMCPStringList(snap.AskBackupModels),
		"projectAgentModel":      snap.ProjectAgentModel,
		"maxTurns":               snap.MaxTurns,
		"timeoutMs":              snap.TimeoutMs,
		"maxConcurrentRuns":      snap.MaxConcurrentRuns,
		"maxConcurrentRunsUser":  snap.MaxConcurrentRunsUser,
		"yolo":                   snap.Yolo,
		"worktreeIsolation":      snap.WorktreeIsolation,
		"worktreeDir":            snap.WorktreeDir,
		"worktreeIdleTTLDays":    snap.WorktreeIdleTTLDays,
		"terminalSessionTTLDays": snap.TerminalSessionTTLDays,
		"autoFixCI":              snap.AutoFixCI,
		"autoFixCIMax":           snap.AutoFixCIMax,
		"checks":                 s.checksSettingsJSON(),
		"maxConcurrentDeploys":   s.cfg.MaxConcurrentDeploysValue(),
		"deployPath":             userMCPStringList(s.cfg.DeployPathValue()),
		"boardStaleDays":         snap.BoardStaleDays,
		"boardDigestChannel":     snap.BoardDigestChannel,
		"notifyOnDone":           snap.NotifyOnDone,
		"notifyOnDoneLongMs":     s.cfg.NotifyOnDoneLongMsValue(),
		"webAuthEnabled":         snap.WebAuthEnabled,
		"webPublicBaseURL":       snap.WebPublicBaseURL,
		"discordGuildID":         snap.DiscordGuildID,
		"clientId":               snap.ClientID,
		"inviteURL":              snap.InviteURL,
		"inviteError":            snap.InviteError,
		"invitePermissions":      snap.InvitePermissions,
		"webMergeMethod":         snap.WebMergeMethod,
		"discordPRLink":          snap.DiscordPRLink,
		"apiEnabled":             s.cfg.APIEnabled(),
		"userMCPEnabled":         s.cfg.UserMCPEnabled(),
		"userAPIEnabled":         s.cfg.UserAPIEnabled(),
		"apns":                   userAPIAPNsJSON(s.cfg),
		"modelRates":             s.cfg.ModelRatesCopy(),
		"modelRateItems":         snap.ModelRates,
		"disabledModels":         s.cfg.DisabledModelNames(),
		"modelOptions":           s.modelOptionsJSON(),
		"resumeActiveRuns":       snap.ResumeActiveRuns,
		"riskyPathGlobs":         snap.RiskyPathGlobsText,
		"riskyPathUseDefault":    snap.RiskyPathUseDefault,
		"features": map[string]bool{
			"githubWrites":  s.cfg.FeatureGitHubWrites(),
			"merge":         s.cfg.FeatureMerge(),
			"startSessions": s.cfg.FeatureStartSessions(),
			"prReviews":     s.cfg.FeaturePRReviews(),
			"deploy":        s.cfg.FeatureDeploy(),
			"storage":       s.cfg.FeatureStorage(),
			"projectAgent":  s.cfg.FeatureProjectAgent(),
		},
		"storage": map[string]any{
			"configured":      snap.StorageConfigured,
			"backend":         snap.StorageBackend,
			"bucket":          snap.StorageBucket,
			"prefix":          snap.StoragePrefix,
			"folderId":        snap.StorageDriveFolderID,
			"credentialsFile": snap.StorageCredentialsFile,
		},
		"projects": projects,
		"channels": channels,
	}, nil
}

func userMCPProjectConfigJSON(item config.ProjectItem) map[string]any {
	envs := make([]map[string]any, 0, len(item.DeployEnvs))
	for _, env := range item.DeployEnvs {
		keys := make([]map[string]any, 0, len(env.Keys))
		for _, k := range env.Keys {
			keys = append(keys, map[string]any{"key": k.Key, "secret": k.Secret})
		}
		envs = append(envs, map[string]any{
			"name": env.Name, "requireCapability": env.RequireCapability,
			"allowedRefs": env.AllowedRefsText, "stepTimeoutMaxMs": env.StepTimeoutMaxMs,
			"keys": keys, "secretCount": env.SecretCount,
		})
	}
	return map[string]any{
		"name":                     item.Name,
		"disabled":                 item.Disabled,
		"directToPrimary":          item.DirectToPrimary,
		"linearEnabled":            item.LinearEnabled,
		"linearTeamKey":            item.LinearTeamKey,
		"linearAPIKeySet":          item.LinearAPIKeySet,
		"clickUpEnabled":           item.ClickUpEnabled,
		"clickUpWorkspaceId":       item.ClickUpWorkspaceID,
		"clickUpListId":            item.ClickUpListID,
		"clickUpCustomIdPrefix":    item.ClickUpCustomIdPrefix,
		"clickUpAPIKeySet":         item.ClickUpAPIKeySet,
		"claudeTokenSet":           item.ClaudeTokenSet,
		"secrets":                  secretsJSON(item.Secrets),
		"figmaEnabled":             item.FigmaEnabled,
		"figmaAccountLabel":        item.FigmaAccountLabel,
		"figmaAPIKeySet":           item.FigmaAPIKeySet,
		"githubRepos":              userMCPGitHubReposJSON(item.GitHubReposText),
		"gcpErrorsEnabled":         item.GCPErrorsEnabled,
		"gcpProjectId":             item.GCPProjectID,
		"gcpProjectNumber":         item.GCPProjectNumber,
		"gcpService":               item.GCPService,
		"gcpCredentialsFile":       item.GCPCredentialsFile,
		"sentryEnabled":            item.SentryEnabled,
		"sentryOrg":                item.SentryOrg,
		"sentryProject":            item.SentryProject,
		"sentryBaseURL":            item.SentryBaseURL,
		"sentryAuthTokenSet":       item.SentryAuthTokenSet,
		"deploysErrorsEnabled":     item.DeploysErrorsEnabled,
		"deploysErrorsProject":     item.DeploysErrorsProject,
		"deploysErrorsLocation":    item.DeploysErrorsLocation,
		"deploysErrorsDeployment":  item.DeploysErrorsName,
		"deploysAPITokenSet":       item.DeploysAPITokenSet,
		"errorWatchEnabled":        item.ErrorWatch.Enabled,
		"errorWatchLimit":          item.ErrorWatch.Limit(),
		"errorWatchOwner":          item.ErrorWatch.OwnerName,
		"errorWatchStopped":        item.ErrorWatch.Stopped,
		"discordChannelID":         item.DiscordChannelID,
		"discordGuildID":           item.DiscordGuildID,
		"allowedUserIds":           item.AllowedUserIDs,
		"memberIds":                item.MemberIDs,
		"repoFetchIntervalMinutes": item.RepoFetchIntervalMinutes,
		"preferGrokOrigin":         item.PreferGrokOrigin,
		"grokOriginRepo":           item.GrokOriginRepo,
		"safeTeamMode":             item.SafeTeamMode,
		"defaultMode":              item.DefaultMode,
		"caseKey":                  item.CaseKey,
		"primaryBranch":            item.PrimaryBranch,
		"cherryPickTargets":        item.CherryPickTargets,
		"forcePushTargets":         item.ForcePushTargets,
		"agentMCPAlways":           item.AgentMCPAlways,
		"quickReview":              item.QuickReview,
		"quickReviewModelSet":      item.QuickReviewModelSet,
		"sensitivePaths":           userMCPStringList(item.SensitivePaths),
		"retestBeforeMerge":        item.RetestBeforeMerge,
		"spendLimitUsd":            item.SpendLimit.MonthlyUSD,
		"spendLimitAction":         cmp.Or(item.SpendLimit.AtLimit, config.SpendLimitWarn),
		"checksEnabled":            item.Checks,
		"checksReport":             item.ChecksReport,
		"repoWorktrees":            item.RepoWorktrees,
		"repoFolder":               item.RepoFolder,
		"memoryEnabled":            item.MemoryEnabled,
		"safeTeamDefaultTemplate":  item.SafeTeamDefaultTemplate,
		"slaConfigured":            item.SLAConfigured,
		"sla":                      userMCPSlaJSON(item.SLA),
		"teams":                    userMCPTeamsJSON(item.Teams),
		"capabilityByUser":         userMCPCapabilityByUserJSON(item.CapabilityByUser),
		"deployEnabled":            item.DeployEnabled,
		"deployManifestPath":       item.DeployManifestPath,
		"deployEnvs":               envs,
		"storageSource":            item.StorageSource,
		"storageDisabled":          item.StorageDisabled,
		"storageInherited":         item.StorageInherited,
		"storageBackend":           item.StorageBackend,
		"storageBucket":            item.StorageBucket,
		"storagePrefix":            item.StoragePrefix,
		"storageDriveFolderId":     item.StorageDriveFolderID,
		"storageCredentialsFile":   item.StorageCredentialsFile,
		"actionsRules":             userMCPActionsRulesJSON(item.ActionsRules),
	}
}

// autoModelJSON is what Auto chooses from, with the limit that is in effect.
func autoModelJSON(cfg *config.Config) map[string]any {
	a := cfg.AutoModelSettings()
	return map[string]any{
		"classifierModel": a.ClassifierModel, "maxUsedPercent": cfg.AutoMaxUsedPercent(),
		"light": userMCPStringList(a.Light), "standard": userMCPStringList(a.Standard), "hard": userMCPStringList(a.Hard),
	}
}

func userMCPActionsRulesJSON(rules []config.ActionsDispatchRule) []map[string]any {
	out := make([]map[string]any, 0, len(rules))
	for _, rule := range rules {
		branches := slices.Clone(rule.Branches)
		if branches == nil {
			branches = []string{}
		}
		out = append(out, map[string]any{
			"repo": rule.Repo, "workflow": rule.Workflow, "branches": branches,
		})
	}
	return out
}

func userMCPGitHubReposJSON(text string) []map[string]any {
	out := []map[string]any{}
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimSpace(line)
		owner, repo, ok := strings.Cut(line, "/")
		if !ok || owner == "" || repo == "" || strings.Contains(repo, "/") {
			continue
		}
		out = append(out, map[string]any{"owner": owner, "repo": repo})
	}
	return out
}

func userMCPSlaJSON(rows []config.SLAItem) []map[string]any {
	out := make([]map[string]any, 0, len(rows))
	for _, row := range rows {
		out = append(out, map[string]any{
			"severity": row.Severity, "firstResponse": row.FirstResponse, "resolution": row.Resolution,
		})
	}
	return out
}

func userMCPTeamsJSON(teams []config.TeamItem) []map[string]any {
	out := make([]map[string]any, 0, len(teams))
	for _, team := range teams {
		out = append(out, map[string]any{
			"key": team.Key, "label": team.Label, "capabilities": team.Capabilities,
			"members": team.Members, "templateUnknown": team.TemplateUnknown,
		})
	}
	return out
}

func userMCPCapabilityByUserJSON(rows []config.CapabilityMapItem) []map[string]any {
	out := make([]map[string]any, 0, len(rows))
	for _, row := range rows {
		out = append(out, map[string]any{"id": row.ID, "template": row.Template})
	}
	return out
}

func userMCPConfigProjectName(args map[string]any) string {
	return strings.TrimSpace(cmp.Or(argString(args, "project"), argString(args, "name")))
}

func userMCPConfigActorID(args map[string]any) string {
	return strings.TrimSpace(cmp.Or(argString(args, "id"), argString(args, "userId")))
}

func (s *Server) userMCPRequireAdminConfig(p userMCPPrincipal, tool string) error {
	if err := s.userMCPRequireAdmin(p); err != nil {
		s.auditUserP(p, audit.ActionAccessDeny, err, map[string]any{
			"tool": tool, "reason": "forbidden",
		})
		return err
	}
	return nil
}

func (s *Server) userMCPProjectConfigItem(name string) (config.ProjectItem, bool) {
	if s.cfg == nil {
		return config.ProjectItem{}, false
	}
	for _, item := range s.cfg.Snapshot().Projects {
		if item.Name == name {
			return item, true
		}
	}
	return config.ProjectItem{}, false
}

func userMCPStringList(in []string) []string {
	if in == nil {
		return []string{}
	}
	return slices.Clone(in)
}

func (s *Server) userMCPConfigProjectDisabled(p userMCPPrincipal, args map[string]any) (map[string]any, error) {
	if err := s.userMCPRequireAdminConfig(p, usermcp.ToolConfigProjectDisabled); err != nil {
		return nil, err
	}
	name := userMCPConfigProjectName(args)
	disabled, ok := opsArgBool(args, "disabled")
	if !ok {
		err := errors.New("disabled is required")
		s.auditUserP(p, "config.set_project_disabled", err, map[string]any{
			"name": name,
		})
		return nil, err
	}
	err := s.cfg.SetProjectDisabled(name, disabled)
	s.auditUserP(p, "config.set_project_disabled", err, map[string]any{
		"name": name, "disabled": disabled,
	})
	if err != nil {
		return nil, err
	}
	return map[string]any{"ok": true, "project": name, "disabled": s.cfg.ProjectDisabled(name)}, nil
}

func (s *Server) userMCPConfigProjectMembersAdd(p userMCPPrincipal, args map[string]any) (map[string]any, error) {
	if err := s.userMCPRequireAdminConfig(p, usermcp.ToolConfigProjectMembersAdd); err != nil {
		return nil, err
	}
	name := userMCPConfigProjectName(args)
	id := userMCPConfigActorID(args)
	tpl := strings.TrimSpace(argString(args, "template"))
	err := s.cfg.AddProjectAllowedUser(name, id)
	if err == nil && tpl != "" {
		err = s.cfg.SetProjectCapabilityByUser(name, id, tpl)
	}
	s.auditUserP(p, "config.add_project_member", err, map[string]any{
		"project": name, "id": id, "template": tpl,
	})
	if err != nil {
		return nil, err
	}
	item, _ := s.userMCPProjectConfigItem(name)
	return map[string]any{
		"ok": true, "project": name, "id": id, "template": tpl,
		"allowedUserIds": userMCPStringList(item.AllowedUserIDs),
	}, nil
}

func (s *Server) userMCPConfigProjectMembersRemove(p userMCPPrincipal, args map[string]any) (map[string]any, error) {
	if err := s.userMCPRequireAdminConfig(p, usermcp.ToolConfigProjectMembersRemove); err != nil {
		return nil, err
	}
	name := userMCPConfigProjectName(args)
	id := userMCPConfigActorID(args)
	err := s.cfg.RemoveProjectAllowedUser(name, id)
	if err == nil {
		err = s.cfg.RemoveProjectCapabilityByUser(name, id)
	}
	s.auditUserP(p, audit.ActionConfigRemoveUser, err, map[string]any{
		"project": name, "id": id,
	})
	if err != nil {
		return nil, err
	}
	item, _ := s.userMCPProjectConfigItem(name)
	return map[string]any{
		"ok": true, "project": name, "id": id,
		"allowedUserIds": userMCPStringList(item.AllowedUserIDs),
	}, nil
}

func (s *Server) userMCPConfigProjectTeamSet(p userMCPPrincipal, args map[string]any) (map[string]any, error) {
	if err := s.userMCPRequireAdminConfig(p, usermcp.ToolConfigProjectTeamSet); err != nil {
		return nil, err
	}
	name := userMCPConfigProjectName(args)
	key := strings.TrimSpace(argString(args, "key"))
	label := strings.TrimSpace(argString(args, "label"))
	caps := strings.TrimSpace(argString(args, "capabilities"))
	if item, ok := s.userMCPProjectConfigItem(name); ok {
		for _, team := range item.Teams {
			if team.Key != strings.ToLower(key) {
				continue
			}
			if _, present := args["label"]; !present {
				label = team.Label
			}
			if _, present := args["capabilities"]; !present {
				caps = team.Capabilities
			}
			break
		}
	}
	err := s.cfg.SetProjectTeam(name, key, label, caps)
	s.auditUserP(p, audit.ActionConfigSetTeam, err, map[string]any{
		"project": name, "key": key, "label": label, "capabilities": caps,
	})
	if err != nil {
		return nil, err
	}
	return map[string]any{"ok": true, "project": name, "key": key, "label": label, "capabilities": caps}, nil
}

func (s *Server) userMCPConfigProjectTeamRemove(p userMCPPrincipal, args map[string]any) (map[string]any, error) {
	if err := s.userMCPRequireAdminConfig(p, usermcp.ToolConfigProjectTeamRemove); err != nil {
		return nil, err
	}
	name := userMCPConfigProjectName(args)
	key := strings.TrimSpace(argString(args, "key"))
	err := s.cfg.RemoveProjectTeam(name, key)
	s.auditUserP(p, audit.ActionConfigRemoveTeam, err, map[string]any{
		"project": name, "key": key,
	})
	if err != nil {
		return nil, err
	}
	return map[string]any{"ok": true, "project": name, "key": key}, nil
}

func (s *Server) userMCPConfigProjectTeamMemberAdd(p userMCPPrincipal, args map[string]any) (map[string]any, error) {
	if err := s.userMCPRequireAdminConfig(p, usermcp.ToolConfigProjectTeamMemberAdd); err != nil {
		return nil, err
	}
	name := userMCPConfigProjectName(args)
	key := strings.TrimSpace(argString(args, "key"))
	id := userMCPConfigActorID(args)
	err := s.cfg.AddProjectTeamMember(name, key, id)
	s.auditUserP(p, audit.ActionConfigAddTeamMember, err, map[string]any{
		"project": name, "key": key, "id": id,
	})
	if err != nil {
		return nil, err
	}
	return map[string]any{"ok": true, "project": name, "key": key, "id": id}, nil
}

func (s *Server) userMCPConfigProjectTeamMemberRemove(p userMCPPrincipal, args map[string]any) (map[string]any, error) {
	if err := s.userMCPRequireAdminConfig(p, usermcp.ToolConfigProjectTeamMemberRemove); err != nil {
		return nil, err
	}
	name := userMCPConfigProjectName(args)
	key := strings.TrimSpace(argString(args, "key"))
	id := userMCPConfigActorID(args)
	err := s.cfg.RemoveProjectTeamMember(name, key, id)
	s.auditUserP(p, audit.ActionConfigRemoveTeamMember, err, map[string]any{
		"project": name, "key": key, "id": id,
	})
	if err != nil {
		return nil, err
	}
	return map[string]any{"ok": true, "project": name, "key": key, "id": id}, nil
}

func (s *Server) userMCPConfigProjectMode(p userMCPPrincipal, args map[string]any) (map[string]any, error) {
	if err := s.userMCPRequireAdminConfig(p, usermcp.ToolConfigProjectMode); err != nil {
		return nil, err
	}
	name := userMCPConfigProjectName(args)
	mode := strings.TrimSpace(cmp.Or(argString(args, "defaultMode"), argString(args, "mode")))
	if _, hasDefault := args["defaultMode"]; !hasDefault {
		if _, hasMode := args["mode"]; !hasMode {
			mode = s.cfg.ProjectDefaultMode(name)
		}
	}
	err := s.cfg.SetProjectDefaultMode(name, mode)
	s.auditUserP(p, "config.set_project_mode", err, map[string]any{
		"name": name, "defaultMode": mode,
	})
	if err != nil {
		return nil, err
	}
	item, _ := s.userMCPProjectConfigItem(name)
	return map[string]any{"ok": true, "project": name, "defaultMode": item.DefaultMode}, nil
}

func (s *Server) userMCPConfigProjectShip(p userMCPPrincipal, args map[string]any) (map[string]any, error) {
	if err := s.userMCPRequireAdminConfig(p, usermcp.ToolConfigProjectShip); err != nil {
		return nil, err
	}
	name := userMCPConfigProjectName(args)
	enabled, ok := opsArgBool(args, "directToPrimary")
	if !ok {
		err := errors.New("directToPrimary is required")
		s.auditUserP(p, "config.set_project_ship", err, map[string]any{
			"name": name,
		})
		return nil, err
	}
	err := s.cfg.SetProjectDirectToPrimary(name, enabled)
	s.auditUserP(p, "config.set_project_ship", err, map[string]any{
		"name": name, "directToPrimary": enabled,
	})
	if err != nil {
		return nil, err
	}
	item, _ := s.userMCPProjectConfigItem(name)
	return map[string]any{"ok": true, "project": name, "directToPrimary": item.DirectToPrimary}, nil
}

func (s *Server) userMCPConfigProjectSafeTeam(p userMCPPrincipal, args map[string]any) (map[string]any, error) {
	if err := s.userMCPRequireAdminConfig(p, usermcp.ToolConfigProjectSafeTeam); err != nil {
		return nil, err
	}
	name := userMCPConfigProjectName(args)
	enabled, ok := opsArgBool(args, "safeTeamMode")
	if !ok {
		err := errors.New("safeTeamMode is required")
		s.auditUserP(p, "config.set_project_safe_team", err, map[string]any{
			"name": name,
		})
		return nil, err
	}
	defaultTpl := strings.TrimSpace(argString(args, "safeTeamDefaultTemplate"))
	if _, ok := args["safeTeamDefaultTemplate"]; !ok {
		if item, found := s.userMCPProjectConfigItem(name); found {
			defaultTpl = item.SafeTeamDefaultTemplate
		}
	}
	err := s.cfg.SetProjectSafeTeamPolicy(name, enabled, defaultTpl)
	s.auditUserP(p, "config.set_project_safe_team", err, map[string]any{
		"name": name, "safeTeamMode": enabled, "safeTeamDefaultTemplate": defaultTpl,
	})
	if err != nil {
		return nil, err
	}
	item, _ := s.userMCPProjectConfigItem(name)
	return map[string]any{
		"ok": true, "project": name, "safeTeamMode": item.SafeTeamMode,
		"safeTeamDefaultTemplate": item.SafeTeamDefaultTemplate,
	}, nil
}

func (s *Server) userMCPConfigChannelAdd(p userMCPPrincipal, args map[string]any) (map[string]any, error) {
	if err := s.userMCPRequireAdminConfig(p, usermcp.ToolConfigChannelAdd); err != nil {
		return nil, err
	}
	channelID := strings.TrimSpace(argString(args, "channelId"))
	project := userMCPConfigProjectName(args)
	err := s.cfg.AddChannel(channelID, project)
	s.auditUserP(p, audit.ActionConfigAddChannel, err, map[string]any{
		"channelId": channelID, "project": project,
	})
	if err != nil {
		return nil, err
	}
	return map[string]any{"ok": true, "channelId": channelID, "project": project}, nil
}

func (s *Server) userMCPConfigChannelRemove(p userMCPPrincipal, args map[string]any) (map[string]any, error) {
	if err := s.userMCPRequireAdminConfig(p, usermcp.ToolConfigChannelRemove); err != nil {
		return nil, err
	}
	channelID := strings.TrimSpace(argString(args, "channelId"))
	err := s.cfg.RemoveChannel(channelID)
	s.auditUserP(p, audit.ActionConfigRemoveChannel, err, map[string]any{
		"channelId": channelID,
	})
	if err != nil {
		return nil, err
	}
	return map[string]any{"ok": true, "channelId": channelID}, nil
}

func (s *Server) userMCPConfigRun(p userMCPPrincipal, args map[string]any) (map[string]any, error) {
	if err := s.userMCPRequireAdminConfig(p, usermcp.ToolConfigRun); err != nil {
		return nil, err
	}
	maxTurns := s.cfg.MaxTurnsValue()
	timeoutMs := s.cfg.TimeoutMsValue()
	changed := false
	if args == nil {
		args = map[string]any{}
	}
	if _, present := args["maxTurns"]; present {
		n, ok := opsArgInt(args, "maxTurns")
		if !ok {
			err := errors.New("maxTurns must be an integer")
			s.auditUserP(p, audit.ActionConfigSettings, err, map[string]any{"section": "run"})
			return nil, err
		}
		maxTurns = n
		changed = true
	}
	if raw, present := args["timeoutMs"]; present && raw != nil {
		// A JSON number is a float64, and Sprint writes a long one as 1.8e+06.
		text := strings.TrimSpace(fmt.Sprint(raw))
		if ms, ok := opsArgInt64(args, "timeoutMs"); ok {
			text = strconv.FormatInt(ms, 10)
		}
		n, err := parseTimeoutMs(text)
		if err != nil {
			s.auditUserP(p, audit.ActionConfigSettings, err, map[string]any{"section": "run"})
			return nil, err
		}
		timeoutMs = n
		changed = true
	}
	hostCap, hostSet, err := userMCPOptionalCap(args, "maxConcurrentRuns")
	if err != nil {
		s.auditUserP(p, audit.ActionConfigSettings, err, map[string]any{"section": "run"})
		return nil, err
	}
	userCap, userSet, err := userMCPOptionalCap(args, "maxConcurrentRunsUser")
	if err != nil {
		s.auditUserP(p, audit.ActionConfigSettings, err, map[string]any{"section": "run"})
		return nil, err
	}
	if hostSet || userSet {
		changed = true
	}
	if !changed {
		err := errors.New("at least one run limit is required")
		s.auditUserP(p, audit.ActionConfigSettings, err, map[string]any{"section": "run"})
		return nil, err
	}
	if !hostSet {
		if n := s.cfg.MaxConcurrentRunsValue(); n > 0 {
			hostCap = new(n)
		}
	}
	if !userSet {
		if n := s.cfg.MaxConcurrentRunsUserValue(); n > 0 {
			userCap = new(n)
		}
	}
	err = s.cfg.SetGrokRunLimits(maxTurns, timeoutMs)
	if err == nil {
		err = s.cfg.SetConcurrencyLimits(hostCap, userCap)
	}
	s.auditUserP(p, audit.ActionConfigSettings, err, map[string]any{"section": "run"})
	if err != nil {
		return nil, err
	}
	return map[string]any{
		"ok":                    true,
		"maxTurns":              s.cfg.MaxTurnsValue(),
		"timeoutMs":             s.cfg.TimeoutMsValue(),
		"maxConcurrentRuns":     s.cfg.MaxConcurrentRunsValue(),
		"maxConcurrentRunsUser": s.cfg.MaxConcurrentRunsUserValue(),
	}, nil
}

func userMCPOptionalCap(args map[string]any, key string) (*int, bool, error) {
	if args == nil {
		return nil, false, nil
	}
	v, ok := args[key]
	if !ok {
		return nil, false, nil
	}
	if v == nil {
		return nil, true, nil
	}
	if s, isStr := v.(string); isStr && strings.TrimSpace(s) == "" {
		return nil, true, nil
	}
	n, parsed := opsArgInt(args, key)
	if !parsed {
		return nil, true, fmt.Errorf("%s must be a whole number", key)
	}
	if n < 0 {
		return nil, true, fmt.Errorf("%s must be >= 0", key)
	}
	if n == 0 {
		return nil, true, nil
	}
	return new(n), true, nil
}

func (s *Server) userMCPConfigUserMCP(p userMCPPrincipal, args map[string]any) (map[string]any, error) {
	if err := s.userMCPRequireAdminConfig(p, usermcp.ToolConfigUserMCP); err != nil {
		return nil, err
	}
	enabled, ok := opsArgBool(args, "enabled")
	if !ok {
		err := errors.New("enabled is required")
		s.auditUserP(p, audit.ActionConfigSettings, err, map[string]any{
			"section": "userMCP",
		})
		return nil, err
	}
	err := s.cfg.SetUserMCPEnabled(enabled)
	s.auditUserP(p, audit.ActionConfigSettings, err, map[string]any{
		"section": "userMCP", "enabled": enabled,
	})
	if err != nil {
		return nil, err
	}
	return map[string]any{"ok": true, "userMCPEnabled": s.cfg.UserMCPEnabled()}, nil
}

func (s *Server) userMCPWorktreesPrune(p userMCPPrincipal, args map[string]any) (map[string]any, error) {
	if err := s.userMCPRequireAdmin(p); err != nil {
		s.auditUserP(p, audit.ActionWorktreePrune, err, map[string]any{
			"threadId": argString(args, "threadId"), "reason": "forbidden",
		})
		return nil, err
	}
	threadID := strings.TrimSpace(argString(args, "threadId"))
	project := strings.TrimSpace(argString(args, "project"))
	if threadID == "" {
		return nil, errors.New("thread id is required")
	}
	if project != "" {
		found := false
		if s.bot != nil {
			for _, wt := range s.bot.ListWorktrees() {
				if wt.ThreadID == threadID && wt.Project == project {
					found = true
					break
				}
			}
		}
		if !found {
			err := errUserMCPNotFound
			s.auditUserP(p, audit.ActionWorktreePrune, err, map[string]any{
				"threadId": threadID, "project": project,
			})
			return nil, err
		}
	}
	if s.bot == nil {
		return nil, errors.New("bot unavailable")
	}
	err := s.bot.PruneWorktree(threadID)
	s.auditUserP(p, audit.ActionWorktreePrune, err, map[string]any{
		"threadId": threadID, "project": project,
	})
	if err != nil {
		return nil, err
	}
	return map[string]any{"ok": true, "threadId": threadID, "project": project}, nil
}

func (s *Server) userMCPWorktreesPruneIdle(p userMCPPrincipal) (map[string]any, error) {
	if err := s.userMCPRequireAdmin(p); err != nil {
		s.auditUserP(p, audit.ActionWorktreePruneIdle, err, map[string]any{
			"reason": "forbidden",
		})
		return nil, err
	}
	if s.bot == nil {
		return nil, errors.New("bot unavailable")
	}
	n, kept, err := s.bot.PruneIdleNow()
	s.auditUserP(p, audit.ActionWorktreePruneIdle, err, map[string]any{"count": n, "kept": kept})
	if err != nil {
		return nil, err
	}
	return map[string]any{"ok": true, "count": n, "kept": kept}, nil
}

func userMCPAPITokenJSON(rec apitoken.Record) map[string]any {
	projects := rec.Projects
	if projects == nil {
		projects = []string{}
	}
	out := map[string]any{
		"id":       rec.ID,
		"label":    rec.Label,
		"actorId":  rec.ActorID,
		"projects": projects,
		"capabilities": map[string]bool{
			"investigate":   rec.Caps.Investigate,
			"startSessions": rec.Caps.StartSessions,
			"githubWrites":  rec.Caps.GithubWrites,
		},
		"createdBy": rec.CreatedBy,
	}
	if !rec.CreatedAt.IsZero() {
		out["createdAt"] = rec.CreatedAt.UTC().Format(time.RFC3339)
	}
	if !rec.ExpiresAt.IsZero() {
		out["expiresAt"] = rec.ExpiresAt.UTC().Format(time.RFC3339)
	}
	if !rec.LastUsedAt.IsZero() {
		out["lastUsedAt"] = rec.LastUsedAt.UTC().Format(time.RFC3339)
	}
	if !rec.RevokedAt.IsZero() {
		out["revokedAt"] = rec.RevokedAt.UTC().Format(time.RFC3339)
	}
	return out
}

func (s *Server) userMCPAPITokensList(p userMCPPrincipal) (map[string]any, error) {
	if err := s.userMCPRequireTokenAdmin(p); err != nil {
		return nil, err
	}
	rows := []map[string]any{}
	if s.apiTokens != nil {
		for _, rec := range s.apiTokens.List() {
			rows = append(rows, userMCPAPITokenJSON(rec))
		}
	}
	return map[string]any{"tokens": rows, "apiEnabled": s.cfg.APIEnabled()}, nil
}

func (s *Server) userMCPAPITokensMint(p userMCPPrincipal, args map[string]any) (map[string]any, error) {
	if err := s.userMCPRequireTokenAdmin(p); err != nil {
		return nil, err
	}
	if s.apiTokens == nil {
		return nil, errors.New("token store unavailable")
	}
	label := strings.TrimSpace(argString(args, "label"))
	if label == "" {
		label = "token"
	}
	projects := opsArgStringSlice(args, "projects")
	caps := apitoken.CapsMask{StartSessions: true}
	if gh, ok := opsArgBool(args, "githubWrites"); ok && gh {
		caps.GithubWrites = true
	}
	wire, rec, err := s.apiTokens.Mint(apitoken.MintOpts{
		Label:     label,
		Projects:  projects,
		Caps:      caps,
		CreatedBy: p.ActorID,
	})
	s.auditUserP(p, audit.ActionAPITokenMint, err, map[string]any{
		"tokenId": rec.ID, "label": label, "projects": rec.Projects,
	})
	if err != nil {
		return nil, err
	}
	out := userMCPAPITokenJSON(rec)
	out["secret"] = wire
	return out, nil
}

func (s *Server) userMCPAPITokensRevoke(p userMCPPrincipal, args map[string]any) (map[string]any, error) {
	if err := s.userMCPRequireTokenAdmin(p); err != nil {
		return nil, err
	}
	id := strings.TrimSpace(argString(args, "id"))
	var err error
	if s.apiTokens == nil {
		err = errors.New("token store unavailable")
	} else {
		err = s.apiTokens.Revoke(id)
	}
	s.auditUserP(p, audit.ActionAPITokenRevoke, err, map[string]any{"tokenId": id})
	if err != nil {
		return nil, err
	}
	return map[string]any{"ok": true, "id": id}, nil
}

func opsArgBool(args map[string]any, key string) (bool, bool) {
	if args == nil {
		return false, false
	}
	v, ok := args[key]
	if !ok || v == nil {
		return false, false
	}
	switch t := v.(type) {
	case bool:
		return t, true
	case string:
		switch strings.ToLower(strings.TrimSpace(t)) {
		case "1", "true", "on", "yes":
			return true, true
		case "0", "false", "off", "no", "":
			return false, true
		}
	}
	return false, false
}

func opsArgInt(args map[string]any, key string) (int, bool) {
	n, ok := opsArgInt64(args, key)
	return int(n), ok
}

func opsArgInt64(args map[string]any, key string) (int64, bool) {
	if args == nil {
		return 0, false
	}
	v, ok := args[key]
	if !ok || v == nil {
		return 0, false
	}
	switch t := v.(type) {
	case int:
		return int64(t), true
	case int64:
		return t, true
	case float64:
		return int64(t), true
	case json.Number:
		n, err := t.Int64()
		return n, err == nil
	case string:
		n, err := strconv.ParseInt(strings.TrimSpace(t), 10, 64)
		return n, err == nil
	default:
		n, err := strconv.ParseInt(strings.TrimSpace(fmt.Sprint(t)), 10, 64)
		return n, err == nil
	}
}

func opsArgStringSlice(args map[string]any, key string) []string {
	if args == nil {
		return nil
	}
	v, ok := args[key]
	if !ok || v == nil {
		return nil
	}
	switch t := v.(type) {
	case []string:
		return slices.Clone(t)
	case []any:
		out := make([]string, 0, len(t))
		for _, item := range t {
			s := strings.TrimSpace(fmt.Sprint(item))
			if s != "" {
				out = append(out, s)
			}
		}
		return out
	case string:
		s := strings.TrimSpace(t)
		if s == "" {
			return nil
		}
		return []string{s}
	default:
		return nil
	}
}
