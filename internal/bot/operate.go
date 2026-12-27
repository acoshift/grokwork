package bot

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"log"
	"maps"
	"net/url"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/acoshift/grokwork/internal/agentapi"
	"github.com/acoshift/grokwork/internal/agentauth"
	"github.com/acoshift/grokwork/internal/audit"
	"github.com/acoshift/grokwork/internal/config"
	"github.com/acoshift/grokwork/internal/deploy"
	"github.com/acoshift/grokwork/internal/ghpr"
	"github.com/acoshift/grokwork/internal/gitworktree"
)

// Operate runs deploys, Actions dispatches, cherry-picks, fast-forwards, and reverts through the same
// engines as the web UI. The coding CLI is file-read only: shell and GH_TOKEN
// stay off so a prompt cannot bypass cherry-pick allowlists, Actions branch
// locks, or a gated deploy's expectSha check.

const (
	opsWorkflowCap = 40
	opsLogDefault  = 15
	opsLogMax      = 30
	// opsDeployLogBytes is the end of a step log that one read returns.
	opsDeployLogBytes = 32 << 10
)

// SetDeploys installs the web server's deploy engine. Host methods read it
// at call time; initAgentPlane runs before the engine exists.
func (b *Bot) SetDeploys(e *deploy.Engine) {
	if b == nil {
		return
	}
	b.deploys = e
}

func (b *Bot) OpsCatalog(ctx context.Context, cred agentauth.Cred, owner, repo string) (agentapi.OpsCatalogResult, error) {
	if b == nil || b.cfg == nil {
		return agentapi.OpsCatalogResult{}, fmt.Errorf("operations are not available")
	}
	project := cred.Project
	repoPath, slug, gotOwner, gotRepo, err := b.operateRepo(ctx, project, owner, repo)
	if err != nil {
		return agentapi.OpsCatalogResult{}, b.scrubProject(project, err)
	}
	caps := b.cfg.ResolveCapabilities(project, cred.ActorID)
	out := agentapi.OpsCatalogResult{
		Project: project,
		Repo:    agentapi.OpsRepo{Owner: gotOwner, Repo: gotRepo, Slug: slug},
		Deploy: agentapi.OpsDeployInfo{
			Feature: b.cfg.FeatureDeploy(),
			Enabled: b.cfg.ProjectDeployEnabled(project),
		},
		CherryPick: agentapi.OpsCherryInfo{
			Targets:   b.operateCherryTargets(ctx, project, repoPath),
			ForcePush: b.cfg.ProjectForcePushTargets(project),
		},
		Actions: agentapi.OpsActionsInfo{Feature: b.cfg.FeatureGitHubWrites()},
	}
	for _, t := range b.RevertTargets(ctx, project, repoPath) {
		out.Revert.Targets = append(out.Revert.Targets, agentapi.OpsRevertTarget{Branch: t.Branch, PullRequest: t.PR})
	}
	if catalog, cErr := b.cfg.ProjectRepoCatalogWith(ctx, project, nil); cErr == nil {
		for _, r := range catalog {
			out.Repos = append(out.Repos, agentapi.OpsRepo{Owner: r.Owner, Repo: r.Repo, Slug: r.Slug()})
		}
	}
	for _, name := range b.cfg.ProjectDeployEnvNames(project) {
		env, ok := b.cfg.ProjectDeployEnv(project, name)
		if !ok || env == nil {
			continue
		}
		out.Deploy.Environments = append(out.Deploy.Environments, agentapi.OpsEnv{
			Name:         name,
			Gated:        strings.TrimSpace(env.RequireCapability) != "",
			AllowedRefs:  slices.Clone(env.AllowedRefs),
			ActorAllowed: deploy.CapabilityAllows(caps, env.RequireCapability),
		})
	}
	pref := b.cfg.ProjectPrimaryBranch(project)
	ref := gitworktree.PrimaryStartRef(ctx, repoPath, pref)
	sha, shaErr := gitworktree.ResolveRefSHA(ctx, repoPath, ref)
	if shaErr == nil && sha != "" {
		out.Tip = agentapi.OpsTip{Ref: ref, SHA: sha}
		m, lerr := deploy.LoadAt(ctx, b.deployRunner(), repoPath, sha, b.cfg.ProjectDeployManifestPath(project))
		if lerr == nil && m != nil {
			out.Deploy.Services = slices.Sorted(maps.Keys(m.Services))
		}
	}
	return out, nil
}

func (b *Bot) OpsWorkflows(ctx context.Context, cred agentauth.Cred, owner, repo string) (agentapi.OpsWorkflowsResult, error) {
	if b == nil || b.cfg == nil {
		return agentapi.OpsWorkflowsResult{}, fmt.Errorf("operations are not available")
	}
	repoPath, _, gotOwner, gotRepo, err := b.operateRepo(ctx, cred.Project, owner, repo)
	if err != nil {
		return agentapi.OpsWorkflowsResult{}, b.scrubProject(cred.Project, err)
	}
	list, err := ghpr.ListWorkflowsWith(ctx, b.ghRun(), repoPath)
	if err != nil {
		return agentapi.OpsWorkflowsResult{}, b.scrubProject(cred.Project, err, repoPath)
	}
	pref := b.cfg.ProjectPrimaryBranch(cred.Project)
	primaryRef, err := ghpr.ResolveOriginPrimaryRef(ctx, b.ghRun(), repoPath, pref)
	if err != nil {
		return agentapi.OpsWorkflowsResult{}, b.scrubProject(cred.Project, err, repoPath)
	}
	var found []agentapi.OpsWorkflow
	for _, w := range list {
		if !workflowRunnable(w.State) {
			continue
		}
		raw, readErr := ghpr.WorkflowFileAtRefWith(ctx, b.ghRun(), repoPath, primaryRef, w.Path)
		if readErr != nil {
			continue
		}
		spec, parseErr := ghpr.ParseWorkflowDispatch(raw)
		if parseErr != nil || !spec.Dispatchable {
			continue
		}
		item := agentapi.OpsWorkflow{ID: w.ID, Name: w.Name, Path: w.Path}
		for _, in := range spec.Inputs {
			item.Inputs = append(item.Inputs, agentapi.OpsWorkflowInput{
				Name: in.Name, Description: in.Description, Required: in.Required,
				Default: in.Default, Type: in.Type, Options: slices.Clone(in.Options),
			})
		}
		if branches, locked := b.cfg.ActionsDispatchBranches(cred.Project, gotOwner, gotRepo, w.Path); locked {
			item.Locked = true
			item.AllowedRefs = branches
		}
		found = append(found, item)
	}
	total := len(found)
	truncated := total > opsWorkflowCap
	if truncated {
		found = found[:opsWorkflowCap]
	}
	if found == nil {
		found = []agentapi.OpsWorkflow{}
	}
	return agentapi.OpsWorkflowsResult{
		Workflows: found, Total: total, Truncated: truncated, PrimaryRef: primaryRef,
	}, nil
}

func (b *Bot) OpsLog(ctx context.Context, cred agentauth.Cred, ref, owner, repo string, limit int) (agentapi.OpsLogResult, error) {
	if b == nil || b.cfg == nil {
		return agentapi.OpsLogResult{}, fmt.Errorf("operations are not available")
	}
	ref = strings.TrimSpace(ref)
	if err := rejectOpsRef(ref); err != nil {
		return agentapi.OpsLogResult{}, err
	}
	repoPath, _, _, _, err := b.operateRepo(ctx, cred.Project, owner, repo)
	if err != nil {
		return agentapi.OpsLogResult{}, b.scrubProject(cred.Project, err)
	}
	// Refs move only on a fetch, and a branch nobody fetched is not there at all.
	// A failure is not fatal: the log still helps while GitHub is down.
	fetchFailed := false
	if gitworktree.IsRepo(repoPath) {
		if err := b.fetchMergeRepo(ctx, cred.Project, repoPath); err != nil {
			log.Printf("warn: ops log fetch %s: %v", cred.Project, err)
			fetchFailed = true
		}
	}
	if ref == "" {
		ref = gitworktree.PrimaryStartRef(ctx, repoPath, b.cfg.ProjectPrimaryBranch(cred.Project))
	} else if remote := "origin/" + ref; gitworktree.IsRepo(repoPath) {
		// The shared checkout's local branches are stale or absent. A branch
		// name means the branch on origin, as it does for every operation.
		if sha, rerr := gitworktree.ResolveRefSHA(ctx, repoPath, "refs/remotes/"+remote); rerr == nil && sha != "" {
			ref = remote
		}
	}
	rows, err := ghpr.ListCommitsWith(ctx, b.ghRun(), repoPath, ghpr.CommitListOpts{Ref: ref, Limit: opsLogLimit(limit)})
	if err != nil {
		return agentapi.OpsLogResult{}, b.scrubProject(cred.Project, err, repoPath)
	}
	out := agentapi.OpsLogResult{Ref: ref, FetchFailed: fetchFailed, Commits: make([]agentapi.OpsCommit, 0, len(rows))}
	for _, c := range rows {
		out.Commits = append(out.Commits, agentapi.OpsCommit{
			SHA: c.SHA, Short: operateShort(c.SHA), Subject: c.Subject,
		})
	}
	return out, nil
}

func (b *Bot) OpsDeploy(ctx context.Context, cred agentauth.Cred, req agentapi.OpsDeployRequest) (agentapi.OpsDeployResult, error) {
	detail := map[string]any{
		"service": strings.TrimSpace(req.Service),
		"env":     strings.TrimSpace(req.Env),
		"ref":     strings.TrimSpace(req.Ref),
	}
	fail := func(err error) (agentapi.OpsDeployResult, error) {
		b.auditOperate("deploy.trigger", cred, err, detail)
		return agentapi.OpsDeployResult{}, b.scrubProject(cred.Project, err)
	}
	if b == nil || b.cfg == nil {
		return fail(fmt.Errorf("operations are not available"))
	}
	if strings.TrimSpace(req.Service) == "" || strings.TrimSpace(req.Env) == "" {
		return fail(fmt.Errorf("service and env are required"))
	}
	if !b.cfg.FeatureDeploy() {
		return fail(fmt.Errorf("deploys are not enabled"))
	}
	if b.deploys == nil {
		return fail(fmt.Errorf("deploys are not available"))
	}
	repoPath, slug, _, _, err := b.operateRepo(ctx, cred.Project, req.Owner, req.Repo)
	if err != nil {
		return fail(err)
	}
	run, err := b.deploys.Trigger(ctx, deploy.TriggerRequest{
		Project:   cred.Project,
		Repo:      slug,
		RepoPath:  repoPath,
		Service:   strings.TrimSpace(req.Service),
		Env:       strings.TrimSpace(req.Env),
		Ref:       strings.TrimSpace(req.Ref),
		ExpectSHA: strings.TrimSpace(req.ExpectSHA),
		Actor:     b.operateActor(cred),
		Caps:      b.cfg.ResolveCapabilities(cred.Project, cred.ActorID),
	})
	if run.SHA != "" {
		detail["sha"] = run.SHA
	}
	if run.ID != "" {
		detail["runId"] = run.ID
	}
	if err != nil {
		return fail(err)
	}
	b.auditOperate("deploy.trigger", cred, nil, detail)
	return agentapi.OpsDeployResult{
		RunID:   run.ID,
		SHA:     run.SHA,
		Short:   run.ShortSHA,
		Service: run.Service,
		Env:     run.Env,
		Ref:     run.Ref,
		URL:     b.operateURL(cred.Project, "/deploys/"+url.PathEscape(run.ID)),
	}, nil
}

// operateRun loads a deploy of the credential's project. A run of another
// project answers as a missing one.
func (b *Bot) operateRun(cred agentauth.Cred, runID string) (deploy.Run, error) {
	if b == nil || b.cfg == nil || b.deploys == nil || !b.cfg.FeatureDeploy() {
		return deploy.Run{}, fmt.Errorf("deploys are not available")
	}
	run, ok, err := b.deploys.Store().Get(strings.TrimSpace(runID))
	if err != nil || !ok || run.Project != cred.Project {
		return deploy.Run{}, fmt.Errorf("deploy run not found")
	}
	return run, nil
}

func (b *Bot) OpsDeployGet(ctx context.Context, cred agentauth.Cred, runID string, waitSeconds int) (agentapi.OpsDeployRun, error) {
	deadline := time.Now().Add(agentapi.WaitFor(waitSeconds))
	for {
		run, err := b.operateRun(cred, runID)
		if err != nil {
			return agentapi.OpsDeployRun{}, err
		}
		left := time.Until(deadline)
		if run.Status.Terminal() || left <= 0 {
			return b.operateDeployRun(cred.Project, run), nil
		}
		select {
		case <-ctx.Done():
			return agentapi.OpsDeployRun{}, ctx.Err()
		case <-time.After(min(left, time.Second)):
		}
	}
}

func (b *Bot) operateDeployRun(project string, run deploy.Run) agentapi.OpsDeployRun {
	out := agentapi.OpsDeployRun{
		RunID: run.ID, Service: run.Service, Env: run.Env, Ref: run.Ref, SHA: run.SHA,
		Status: string(run.Status), Done: run.Status.Terminal(), CurrentStep: run.CurrentStep,
		Steps:    make([]agentapi.OpsDeployStep, 0, len(run.Steps)),
		QueuedAt: run.QueuedAt, StartedAt: run.StartedAt, EndedAt: run.EndedAt, SupersededBy: run.SupersededBy,
		Error: b.scrubOpsText(project, run.Error, run.CheckoutPath),
		URL:   b.operateURL(project, "/deploys/"+url.PathEscape(run.ID)),
	}
	for i, st := range run.Steps {
		out.Steps = append(out.Steps, agentapi.OpsDeployStep{
			Index: i, Name: st.Name, Status: string(st.Status), ExitCode: st.ExitCode,
			Error: b.scrubOpsText(project, st.Error, run.CheckoutPath),
		})
	}
	return out
}

func (b *Bot) OpsDeployLog(_ context.Context, cred agentauth.Cred, runID string, step *int) (agentapi.OpsDeployLogResult, error) {
	run, err := b.operateRun(cred, runID)
	if err != nil {
		return agentapi.OpsDeployLogResult{}, err
	}
	idx := run.CurrentStep
	if step != nil {
		idx = *step
	}
	if idx < 0 || idx >= len(run.Steps) {
		return agentapi.OpsDeployLogResult{}, fmt.Errorf("step %d is out of range: this deploy has %d steps", idx, len(run.Steps))
	}
	name := run.Steps[idx].Name
	raw, clipped, err := b.deploys.Store().ReadStepLogTail(run.ID, idx, name, opsDeployLogBytes)
	if err != nil {
		return agentapi.OpsDeployLogResult{}, b.scrubProject(cred.Project, err)
	}
	return agentapi.OpsDeployLogResult{
		RunID: run.ID, Step: idx, Name: name, Clipped: clipped,
		Log: b.scrubOpsText(cred.Project, strings.ToValidUTF8(string(raw), ""), run.CheckoutPath),
	}, nil
}

// scrubOpsText takes host paths out of text that is not an error.
func (b *Bot) scrubOpsText(project, text string, extra ...string) string {
	if text == "" {
		return ""
	}
	return b.scrubProject(project, errors.New(text), extra...).Error()
}

// agentGitHubRepo picks the repository an in-session agent reads with gh. The
// catalog is the limit of what the host's login reaches for a project, so
// nothing outside it is accepted, and a project folder with several repositories
// has no default: the first one would answer for the wrong repository.
func (b *Bot) agentGitHubRepo(ctx context.Context, project, owner, repo string) (agentapi.GitHubRepo, error) {
	if b == nil || b.cfg == nil {
		return agentapi.GitHubRepo{}, fmt.Errorf("repositories are not available")
	}
	root, ok := b.cfg.ProjectPath(project)
	if !ok || strings.TrimSpace(root) == "" {
		return agentapi.GitHubRepo{}, fmt.Errorf("unknown project %q", project)
	}
	catalog, err := b.cfg.ProjectRepoCatalogWith(ctx, project, nil)
	if err != nil {
		return agentapi.GitHubRepo{}, b.scrubProject(project, err)
	}
	slugs := make([]string, 0, len(catalog))
	var named []config.GitHubRepoRef
	for _, r := range catalog {
		slugs = append(slugs, r.Slug())
		if strings.EqualFold(r.Repo, repo) {
			named = append(named, r)
		}
	}
	switch {
	case owner == "" && repo == "" && len(catalog) > 1 && !gitworktree.IsRepo(root):
		return agentapi.GitHubRepo{}, fmt.Errorf("this project has several repositories; pass repo: %s", strings.Join(slugs, ", "))
	case owner == "" && len(named) == 1:
		owner, repo = named[0].Owner, named[0].Repo
	}
	active, err := config.ResolveRepoPicker(catalog, owner, repo)
	if err != nil {
		if len(slugs) > 0 {
			err = fmt.Errorf("%w; it has %s", err, strings.Join(slugs, ", "))
		}
		return agentapi.GitHubRepo{}, err
	}
	return agentapi.GitHubRepo{Owner: active.Owner, Repo: active.Repo, Dir: root}, nil
}

func (b *Bot) OpsDispatch(ctx context.Context, cred agentauth.Cred, req agentapi.OpsDispatchRequest) (agentapi.OpsDispatchResult, error) {
	workflow := strings.TrimSpace(req.Workflow)
	ref := strings.TrimSpace(req.Ref)
	detail := map[string]any{"workflow": workflow, "ref": ref}
	fail := func(err error) (agentapi.OpsDispatchResult, error) {
		b.auditOperate(audit.ActionActionsDispatch, cred, err, detail)
		return agentapi.OpsDispatchResult{}, b.scrubProject(cred.Project, err)
	}
	if b == nil || b.cfg == nil {
		return fail(fmt.Errorf("operations are not available"))
	}
	if !b.cfg.FeatureGitHubWrites() {
		return fail(fmt.Errorf("github actions dispatch is not enabled"))
	}
	if !b.cfg.ResolveCapabilities(cred.Project, cred.ActorID).GithubWrites {
		return fail(fmt.Errorf("not allowed to dispatch workflows for this project"))
	}
	if workflow == "" {
		return fail(fmt.Errorf("workflow is required"))
	}
	if ref == "" {
		return fail(fmt.Errorf("branch (ref) is required"))
	}
	if err := rejectOpsRef(ref); err != nil {
		return fail(err)
	}
	repoPath, _, gotOwner, gotRepo, err := b.operateRepo(ctx, cred.Project, req.Owner, req.Repo)
	if err != nil {
		return fail(err)
	}
	detail["owner"] = gotOwner
	detail["repo"] = gotRepo
	list, err := ghpr.ListWorkflowsWith(ctx, b.ghRun(), repoPath)
	if err != nil {
		return fail(err)
	}
	found := ghpr.FindWorkflow(list, workflow)
	if found == nil {
		return fail(fmt.Errorf("workflow %q not found", workflow))
	}
	if !workflowRunnable(found.State) {
		return fail(fmt.Errorf("workflow %q is disabled", filepath.Base(found.Path)))
	}
	detail["workflow"] = found.Path
	pref := b.cfg.ProjectPrimaryBranch(cred.Project)
	primaryRef, err := ghpr.ResolveOriginPrimaryRef(ctx, b.ghRun(), repoPath, pref)
	if err != nil {
		return fail(err)
	}
	raw, err := ghpr.WorkflowFileAtRefWith(ctx, b.ghRun(), repoPath, primaryRef, found.Path)
	if err != nil {
		return fail(err)
	}
	spec, parseErr := ghpr.ParseWorkflowDispatch(raw)
	if parseErr != nil || !spec.Dispatchable {
		bad := fmt.Errorf("workflow %q is not dispatchable", filepath.Base(found.Path))
		if parseErr != nil {
			bad = fmt.Errorf("workflow %q is not dispatchable: %w", filepath.Base(found.Path), parseErr)
		}
		return fail(bad)
	}
	if branches, locked := b.cfg.ActionsDispatchBranches(cred.Project, gotOwner, gotRepo, found.Path); locked {
		if !slices.Contains(branches, ref) {
			return fail(fmt.Errorf("ref %q is not allowed for this workflow (allowed: %s)", ref, strings.Join(branches, ", ")))
		}
	}
	inputs, err := normalizeDispatchInputs(spec, req.Inputs)
	if err != nil {
		return fail(err)
	}
	if len(inputs) > 0 {
		detail["inputs"] = len(inputs)
	}
	if err := ghpr.DispatchWorkflowWith(ctx, b.ghRun(), repoPath, gotOwner, gotRepo, found.Path, ref, inputs); err != nil {
		return fail(err)
	}
	b.auditOperate(audit.ActionActionsDispatch, cred, nil, detail)
	return agentapi.OpsDispatchResult{Status: "dispatched", Workflow: found.Path, Ref: ref}, nil
}

func (b *Bot) OpsCherryPick(ctx context.Context, cred agentauth.Cred, req agentapi.OpsCherryPickRequest) (agentapi.OpsCherryPickResult, error) {
	target := strings.TrimSpace(req.Target)
	shas := cleanSHAs(req.SHAs)
	detail := map[string]any{"target": target}
	fail := func(err error, extra ...string) (agentapi.OpsCherryPickResult, error) {
		b.auditOperate(audit.ActionGitCherryPick, cred, err, detail)
		return agentapi.OpsCherryPickResult{}, b.scrubProject(cred.Project, err, extra...)
	}
	if b == nil || b.cfg == nil {
		return fail(fmt.Errorf("operations are not available"))
	}
	if target == "" {
		return fail(fmt.Errorf("cherry-pick target is required"))
	}
	if len(shas) == 0 {
		return fail(fmt.Errorf("at least one commit is required"))
	}
	if !b.cfg.ResolveCapabilities(cred.Project, cred.ActorID).CanShip() {
		return fail(fmt.Errorf("not allowed to cherry-pick for this project"))
	}
	// Allowlist before any git call. Primary is dropped after the repo resolves.
	if !slices.Contains(b.cfg.ProjectCherryPickTargets(cred.Project), target) {
		return fail(fmt.Errorf("cherry-pick target is not allowlisted"))
	}
	if b.cfg.ProjectForcePushTargets(cred.Project) {
		return fail(fmt.Errorf("this project force-pushes onto target branches; cherry-pick is refused (ops_fast_forward moves a target to one commit)"))
	}
	repoPath, _, gotOwner, gotRepo, err := b.operateRepo(ctx, cred.Project, req.Owner, req.Repo)
	if err != nil {
		return fail(err)
	}
	detail["owner"] = gotOwner
	detail["repo"] = gotRepo
	if !slices.Contains(b.operateCherryTargets(ctx, cred.Project, repoPath), target) {
		return fail(fmt.Errorf("refuse to cherry-pick onto project primary %q", target), repoPath)
	}
	dataDir := strings.TrimSpace(b.cfg.DataDir)
	if dataDir == "" {
		return fail(fmt.Errorf("operations are not available"), repoPath)
	}
	if open, ok := gitworktree.OpenJobForTarget(dataDir, cred.Project, repoPath, target); ok {
		return agentapi.OpsCherryPickResult{
			Status:   gitworktree.JobStatusConflict,
			Target:   target,
			JobID:    open.ID,
			URL:      b.operateURL(cred.Project, "/cherrypick/"+url.PathEscape(open.ID)),
			Files:    operatePublicFiles(open.Files),
			Existing: true,
		}, nil
	}
	id, err := operateJobID()
	if err != nil {
		return fail(err, repoPath)
	}
	checkout := gitworktree.CherryPickCheckoutPath(dataDir, cred.Project, id)
	res, err := gitworktree.CherryPick(ctx, gitworktree.CherryPickOpts{
		Repo:             repoPath,
		Checkout:         checkout,
		Target:           target,
		SHAs:             shas,
		PreferredPrimary: b.cfg.ProjectPrimaryBranch(cred.Project),
	})
	if res.Picked != nil {
		detail["picked"] = res.Picked
	}
	if res.Skipped != nil {
		detail["skipped"] = res.Skipped
	}
	if res.FromSHA != "" {
		detail["from"] = operateShort(res.FromSHA)
	}
	if res.ToSHA != "" {
		detail["to"] = operateShort(res.ToSHA)
	}
	detail["noop"] = res.Noop
	if cerr, ok := errors.AsType[*gitworktree.ConflictError](err); ok {
		now := time.Now().UTC()
		job := gitworktree.Job{
			ID: id, Project: cred.Project, Owner: gotOwner, Repo: gotRepo,
			RepoPath: repoPath, Checkout: checkout, Target: target,
			FromSHA: res.FromSHA, Picked: res.Picked, Skipped: res.Skipped,
			Current: cerr.SHA, Remaining: cerr.Remaining, Files: cerr.Files,
			Status: gitworktree.JobStatusConflict, ActorID: cred.ActorID,
			CreatedAt: now, UpdatedAt: now,
		}
		detail["job"] = id
		detail["files"] = len(cerr.Files)
		if saveErr := gitworktree.SaveJob(dataDir, job); saveErr != nil {
			_ = gitworktree.AbortCherryPick(ctx, repoPath, checkout)
			return fail(saveErr, repoPath, checkout)
		}
		b.auditOperate(audit.ActionGitCherryPick, cred, nil, detail)
		return agentapi.OpsCherryPickResult{
			Status:  gitworktree.JobStatusConflict,
			Target:  target,
			From:    res.FromSHA,
			To:      res.ToSHA,
			Picked:  slices.Clone(res.Picked),
			Skipped: slices.Clone(res.Skipped),
			JobID:   id,
			URL:     b.operateURL(cred.Project, "/cherrypick/"+url.PathEscape(id)),
			Files:   operatePublicFiles(cerr.Files),
		}, nil
	}
	if err != nil {
		return fail(err, repoPath, checkout)
	}
	b.auditOperate(audit.ActionGitCherryPick, cred, nil, detail)
	status := "pushed"
	if res.Noop {
		status = "noop"
	}
	return agentapi.OpsCherryPickResult{
		Status:  status,
		Target:  target,
		From:    res.FromSHA,
		To:      res.ToSHA,
		Picked:  slices.Clone(res.Picked),
		Skipped: slices.Clone(res.Skipped),
	}, nil
}

// OpsFastForward is the web UI's point-a-branch-at-one-SHA operation without
// its lease path: an agent never discards commits from a target branch.
func (b *Bot) OpsFastForward(ctx context.Context, cred agentauth.Cred, req agentapi.OpsFastForwardRequest) (agentapi.OpsFastForwardResult, error) {
	target := strings.TrimSpace(req.Target)
	sha := strings.TrimSpace(req.SHA)
	detail := map[string]any{"target": target, "ffOnly": true}
	fail := func(err error, extra ...string) (agentapi.OpsFastForwardResult, error) {
		b.auditOperate(audit.ActionGitForcePush, cred, err, detail)
		return agentapi.OpsFastForwardResult{}, b.scrubProject(cred.Project, err, extra...)
	}
	if b == nil || b.cfg == nil {
		return fail(fmt.Errorf("operations are not available"))
	}
	if target == "" {
		return fail(fmt.Errorf("fast-forward target is required"))
	}
	if sha == "" {
		return fail(fmt.Errorf("commit sha is required"))
	}
	if !b.cfg.ResolveCapabilities(cred.Project, cred.ActorID).CanShip() {
		return fail(fmt.Errorf("not allowed to update target branches for this project"))
	}
	if !slices.Contains(b.cfg.ProjectCherryPickTargets(cred.Project), target) {
		return fail(fmt.Errorf("fast-forward target is not allowlisted"))
	}
	if !b.cfg.ProjectForcePushTargets(cred.Project) {
		return fail(fmt.Errorf("this project cherry-picks onto target branches; fast-forward is refused (use ops_cherry_pick)"))
	}
	repoPath, _, gotOwner, gotRepo, err := b.operateRepo(ctx, cred.Project, req.Owner, req.Repo)
	if err != nil {
		return fail(err)
	}
	detail["owner"] = gotOwner
	detail["repo"] = gotRepo
	if !slices.Contains(b.operateCherryTargets(ctx, cred.Project, repoPath), target) {
		return fail(fmt.Errorf("refuse to fast-forward project primary %q", target), repoPath)
	}
	if open, ok := gitworktree.OpenJobForTarget(strings.TrimSpace(b.cfg.DataDir), cred.Project, repoPath, target); ok {
		return fail(fmt.Errorf("a cherry-pick onto %s is waiting for conflict resolution: %s",
			target, b.operateURL(cred.Project, "/cherrypick/"+url.PathEscape(open.ID))), repoPath)
	}
	res, err := gitworktree.ForcePush(ctx, gitworktree.ForcePushOpts{
		Repo:             repoPath,
		Target:           target,
		SHA:              sha,
		PreferredPrimary: b.cfg.ProjectPrimaryBranch(cred.Project),
		FastForwardOnly:  true,
		ExpectFrom:       req.ExpectFrom,
	})
	if res.FromSHA != "" {
		detail["from"] = operateShort(res.FromSHA)
	}
	if res.ToSHA != "" {
		detail["to"] = operateShort(res.ToSHA)
	}
	detail["noop"] = res.Noop
	detail["created"] = res.Created
	if err != nil {
		return fail(err, repoPath)
	}
	b.auditOperate(audit.ActionGitForcePush, cred, nil, detail)
	status := "pushed"
	switch {
	case res.Noop:
		status = "noop"
	case res.Created:
		status = "created"
	}
	return agentapi.OpsFastForwardResult{Status: status, Target: target, From: res.FromSHA, To: res.ToSHA}, nil
}

// OpsRevert is the commit page's Revert.
func (b *Bot) OpsRevert(ctx context.Context, cred agentauth.Cred, req agentapi.OpsRevertRequest) (agentapi.OpsRevertResult, error) {
	sha := strings.TrimSpace(req.SHA)
	out := RevertOutcome{Target: strings.TrimSpace(req.Target)}
	var owner, repo string
	finish := func(err error, extra ...string) error {
		detail := out.AuditDetail(sha)
		detail["owner"], detail["repo"] = owner, repo
		b.auditOperate(audit.ActionGitRevert, cred, err, detail)
		return b.scrubProject(cred.Project, err, extra...)
	}
	if b == nil || b.cfg == nil {
		return agentapi.OpsRevertResult{}, finish(fmt.Errorf("operations are not available"))
	}
	if !b.cfg.ResolveCapabilities(cred.Project, cred.ActorID).CanShip() {
		return agentapi.OpsRevertResult{}, finish(ErrCannotRevert)
	}
	repoPath, _, owner, repo, err := b.operateRepo(ctx, cred.Project, req.Owner, req.Repo)
	if err != nil {
		return agentapi.OpsRevertResult{}, finish(err)
	}
	out, err = b.RevertCommit(ctx, RevertOpts{
		Project: cred.Project, RepoPath: repoPath, Owner: owner, Repo: repo,
		SHA: sha, Target: req.Target,
		ActorID: cred.ActorID, ActorName: b.operateActor(cred).Name, Runner: b.ghRun(),
	})
	if err := finish(err, repoPath); err != nil {
		return agentapi.OpsRevertResult{}, err
	}
	return agentapi.OpsRevertResult{
		Status: out.Status, Target: out.Target, SHA: out.SHA,
		From: out.FromSHA, To: out.ToSHA, Branch: out.Branch, PullRequest: out.PR.URL,
	}, nil
}

// normalizeDispatchInputs matches the web form: unknown names are dropped,
// required inputs with no value and no default fail, booleans accept true/1/on,
// and a choice must be one of its options.
func normalizeDispatchInputs(spec ghpr.DispatchSpec, raw map[string]string) (map[string]string, error) {
	if len(spec.Inputs) == 0 {
		return nil, nil
	}
	out := make(map[string]string, len(spec.Inputs))
	for _, inp := range spec.Inputs {
		rawVal, present := "", false
		if raw != nil {
			rawVal, present = raw[inp.Name]
		}
		typ := strings.ToLower(strings.TrimSpace(inp.Type))
		if typ == "boolean" {
			if !present || strings.TrimSpace(rawVal) == "" {
				if inp.Default != "" {
					out[inp.Name] = inp.Default
				} else {
					out[inp.Name] = "false"
				}
				continue
			}
			v := strings.TrimSpace(rawVal)
			if v == "1" || strings.EqualFold(v, "true") || strings.EqualFold(v, "on") {
				out[inp.Name] = "true"
			} else {
				out[inp.Name] = "false"
			}
			continue
		}
		val := strings.TrimSpace(rawVal)
		if !present || val == "" {
			if inp.Default != "" {
				out[inp.Name] = inp.Default
				continue
			}
			if inp.Required {
				return nil, fmt.Errorf("input %q is required", inp.Name)
			}
			continue
		}
		if typ == "choice" && len(inp.Options) > 0 && !slices.Contains(inp.Options, val) {
			return nil, fmt.Errorf("input %q must be one of %s", inp.Name, strings.Join(inp.Options, ", "))
		}
		out[inp.Name] = val
	}
	return out, nil
}

func (b *Bot) operateRepo(ctx context.Context, project, owner, repo string) (path, slug, gotOwner, gotRepo string, err error) {
	if b == nil || b.cfg == nil {
		return "", "", "", "", fmt.Errorf("operations are not available")
	}
	project = strings.TrimSpace(project)
	root, ok := b.cfg.ProjectPath(project)
	if !ok || strings.TrimSpace(root) == "" {
		return "", "", "", "", fmt.Errorf("unknown project %q", project)
	}
	catalog, cErr := b.cfg.ProjectRepoCatalogWith(ctx, project, nil)
	if cErr != nil || len(catalog) == 0 {
		if !gitworktree.IsRepo(root) {
			return "", "", "", "", fmt.Errorf("project path is not a git repository")
		}
		return root, "", "", "", nil
	}
	active, pErr := config.ResolveRepoPicker(catalog, owner, repo)
	if pErr != nil {
		return "", "", "", "", pErr
	}
	resolved, rErr := gitworktree.ResolveLocalRepo(ctx, root, active.Owner, active.Repo)
	if rErr != nil {
		return "", "", "", "", rErr
	}
	return resolved, active.Slug(), active.Owner, active.Repo, nil
}

func (b *Bot) operateCherryTargets(ctx context.Context, project, repoPath string) []string {
	if b == nil || b.cfg == nil {
		return nil
	}
	targets := slices.Clone(b.cfg.ProjectCherryPickTargets(project))
	if repoPath != "" && gitworktree.IsRepo(repoPath) {
		if name, _, err := gitworktree.ResolvePrimaryBranch(ctx, repoPath, b.cfg.ProjectPrimaryBranch(project)); err == nil && name != "" {
			targets = slices.DeleteFunc(targets, func(t string) bool { return t == name })
		}
	}
	return targets
}

func (b *Bot) operateActor(cred agentauth.Cred) deploy.Actor {
	name := ""
	if b != nil && b.sessions != nil {
		if e, ok := b.sessions.Get(cred.ThreadID); ok && e.CreatedBy == cred.ActorID {
			name = e.CreatedByName
		}
	}
	return deploy.Actor{ID: cred.ActorID, Name: name}
}

func (b *Bot) deployRunner() deploy.Runner {
	if r := b.ghRun(); r != nil {
		return deploy.Runner(r)
	}
	return nil
}

func (b *Bot) operateURL(project, rest string) string {
	rel := "/projects/" + url.PathEscape(project) + rest
	base := ""
	if b != nil && b.cfg != nil {
		base = strings.TrimRight(strings.TrimSpace(b.cfg.WebPublicBaseURLValue()), "/")
	}
	if base == "" {
		return rel
	}
	return base + rel
}

func (b *Bot) auditOperate(action string, cred agentauth.Cred, err error, detail map[string]any) {
	if b == nil || b.audit == nil {
		return
	}
	d := make(map[string]any, len(detail)+3)
	for k, v := range detail {
		if v == nil || v == "" {
			continue
		}
		d[k] = v
	}
	d["source"] = "agent"
	if cred.ThreadID != "" {
		d["threadId"] = cred.ThreadID
	}
	if cred.Project != "" {
		d["project"] = cred.Project
	}
	ev := audit.Event{Action: action, Actor: cred.ActorID, Detail: d, OK: err == nil}
	if err != nil {
		ev.Error = err.Error()
		ev.OK = false
	}
	_ = b.audit.Append(ev)
}

func (b *Bot) scrubProject(project string, err error, extra ...string) error {
	if err == nil {
		return nil
	}
	if b != nil && b.cfg != nil {
		if root, ok := b.cfg.ProjectPath(project); ok {
			extra = append(extra, root)
		}
	}
	return b.scrubOps(err, extra...)
}

func (b *Bot) scrubOps(err error, extra ...string) error {
	if err == nil {
		return nil
	}
	msg := err.Error()
	var roots []string
	if b != nil && b.cfg != nil {
		if d := strings.TrimSpace(b.cfg.DataDir); d != "" {
			roots = append(roots, d)
		}
	}
	roots = append(roots, extra...)
	changed := false
	for _, p := range roots {
		p = strings.TrimSpace(p)
		if len(p) < 2 {
			continue
		}
		// A relative "data" is an ordinary word in a log. What a tool prints is
		// the absolute path.
		if abs, err := filepath.Abs(p); err == nil {
			p = abs
		}
		if strings.Contains(msg, p) {
			msg = strings.ReplaceAll(msg, p, "[path]")
			changed = true
		}
	}
	if !changed {
		return err
	}
	return errors.New(msg)
}

func workflowRunnable(state string) bool {
	state = strings.TrimSpace(state)
	return state == "" || strings.EqualFold(state, "active")
}

// rejectOpsRef refuses a revision git or gh would parse as a flag.
// ops_log and workflow dispatch pass the ref as its own argv.
func rejectOpsRef(ref string) error {
	if ref == "" {
		return nil
	}
	if strings.HasPrefix(ref, "-") || strings.HasPrefix(ref, "/") || strings.ContainsAny(ref, " \t\r\n\x00") {
		return fmt.Errorf("invalid ref %q", ref)
	}
	return nil
}

func cleanSHAs(in []string) []string {
	var out []string
	for _, s := range in {
		s = strings.TrimSpace(s)
		if s != "" {
			out = append(out, s)
		}
	}
	return out
}

func operateJobID() (string, error) {
	var buf [16]byte
	if _, err := rand.Read(buf[:]); err != nil {
		return "", err
	}
	return "cp_" + hex.EncodeToString(buf[:]), nil
}

func operateShort(sha string) string {
	sha = strings.TrimSpace(sha)
	if len(sha) <= 7 {
		return sha
	}
	return sha[:7]
}

func operatePublicFiles(files []string) []string {
	var out []string
	for _, f := range files {
		f = strings.TrimSpace(f)
		if f == "" || filepath.IsAbs(f) || strings.Contains(f, "..") {
			continue
		}
		out = append(out, filepath.ToSlash(f))
	}
	return out
}

func opsLogLimit(n int) int {
	if n <= 0 {
		return opsLogDefault
	}
	return min(n, opsLogMax)
}
