package web

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/moonrhythm/hime"

	"github.com/acoshift/grokwork/internal/audit"
	"github.com/acoshift/grokwork/internal/bot"
	"github.com/acoshift/grokwork/internal/config"
	"github.com/acoshift/grokwork/internal/gitworktree"
)

// postCommitRevert reverts one commit from its detail page. The bot owns the
// target rules, so an operate session gets the same answer.
func (s *Server) postCommitRevert(ctx *hime.Context) error {
	project := strings.TrimSpace(ctx.PathValue("project"))
	if err := s.ensureProjectAccess(ctx, project); err != nil {
		return ctx.Status(http.StatusForbidden).Error(err.Error())
	}
	sha := strings.TrimSpace(ctx.PathValue("sha"))
	owner := strings.TrimSpace(ctx.PostFormValue("owner"))
	repo := strings.TrimSpace(ctx.PostFormValue("repo"))
	out := bot.RevertOutcome{Target: strings.TrimSpace(ctx.PostFormValue("target"))}
	auditRevert := func(err error) {
		detail := out.AuditDetail(sha)
		detail["project"], detail["owner"], detail["repo"] = project, owner, repo
		s.auditAction(ctx, audit.ActionGitRevert, err, detail)
	}
	back := func(okMsg string, err error) error {
		return s.cherryPickRedirect(ctx, project, owner, repo, "", "", []string{sha}, okMsg, err)
	}

	userID, name := s.sessionDisplay(ctx)
	if !s.cfg.ResolveCapabilities(project, userID).CanShip() {
		auditRevert(bot.ErrCannotRevert)
		return ctx.Status(http.StatusForbidden).Error("forbidden: " + bot.ErrCannotRevert.Error())
	}
	root, err := s.projectPath(project)
	if err != nil {
		return back("", err)
	}
	catalog, _ := s.cfg.ProjectRepoCatalogWith(ctx.Context(), project, nil)
	active, err := config.ResolveRepoPicker(catalog, owner, repo)
	if err != nil {
		return back("", err)
	}
	owner, repo = active.Owner, active.Repo
	path, err := gitworktree.ResolveLocalRepo(ctx.Context(), root, owner, repo)
	if err != nil {
		return back("", err)
	}

	out, err = s.bot.RevertCommit(ctx.Context(), bot.RevertOpts{
		Project: project, RepoPath: path, Owner: owner, Repo: repo,
		SHA: sha, Target: out.Target,
		ActorID: userID, ActorName: name, Runner: s.ghRun(),
	})
	auditRevert(err)
	if err != nil {
		return back("", err)
	}
	switch out.Status {
	case bot.RevertStatusPROpened:
		return s.prRedirect(ctx, out.PR.Owner, out.PR.Repo, out.PR.Number, project,
			fmt.Sprintf("Opened a pull request that reverts %s on %s.", shortSHA(out.SHA), out.Target), nil)
	case bot.RevertStatusPRExists:
		return s.prRedirect(ctx, out.PR.Owner, out.PR.Repo, out.PR.Number, project,
			fmt.Sprintf("This pull request already reverts %s on %s.", shortSHA(out.SHA), out.Target), nil)
	case bot.RevertStatusNoop:
		return back(fmt.Sprintf("%s no longer has this commit's changes. Nothing pushed.", out.Target), nil)
	}
	return back(fmt.Sprintf("Reverted on %s (%s → %s).", out.Target, shortSHA(out.FromSHA), shortSHA(out.ToSHA)), nil)
}

// revertTargetsFor is where actorID may revert a commit. The caller checks the
// web role.
func (s *Server) revertTargetsFor(ctx context.Context, project, repoPath, actorID string) []bot.RevertTarget {
	if !s.cfg.ResolveCapabilities(project, actorID).CanShip() {
		return nil
	}
	return s.bot.RevertTargets(ctx, project, repoPath)
}

func (s *Server) userMCPCommitRevert(p userMCPPrincipal, args map[string]any) (map[string]any, error) {
	if !config.RoleAtLeast(p.Role, config.WebRoleMember) {
		return nil, errUserMCPForbidden
	}
	project, err := s.userMCPOpsProject(p, argString(args, "project"))
	if err != nil {
		return nil, err
	}
	sha := strings.TrimSpace(argString(args, "sha"))
	if sha == "" {
		return nil, errors.New("sha is required")
	}
	out := bot.RevertOutcome{Target: strings.TrimSpace(argString(args, "target"))}
	var active config.GitHubRepoRef
	auditRevert := func(err error) {
		detail := out.AuditDetail(sha)
		detail["project"], detail["owner"], detail["repo"] = project, active.Owner, active.Repo
		s.auditUserP(p, audit.ActionGitRevert, err, detail)
	}
	if !s.cfg.ResolveCapabilities(project, p.ActorID).CanShip() {
		auditRevert(bot.ErrCannotRevert)
		return nil, errUserMCPForbidden
	}
	active, path, err := s.userMCPOpsRepo(p, project, argString(args, "owner"), argString(args, "repo"))
	if err != nil {
		auditRevert(err)
		return nil, err
	}
	out, err = s.bot.RevertCommit(userMCPCtx(), bot.RevertOpts{
		Project: project, RepoPath: path, Owner: active.Owner, Repo: active.Repo,
		SHA: sha, Target: out.Target,
		ActorID: p.ActorID, ActorName: strings.TrimSpace(p.DisplayName), Runner: s.ghRun(),
	})
	auditRevert(err)
	if err != nil {
		return nil, err
	}
	res := map[string]any{
		"ok": true, "project": project, "status": out.Status, "target": out.Target, "sha": out.SHA,
		"from": out.FromSHA, "to": out.ToSHA, "branch": out.Branch,
	}
	if out.PR.Number > 0 {
		res["number"] = out.PR.Number
		res["pullRequest"] = out.PR.URL
		res["url"] = fmt.Sprintf("/prs/%s/%s/%d", out.PR.Owner, out.PR.Repo, out.PR.Number)
	}
	return res, nil
}
