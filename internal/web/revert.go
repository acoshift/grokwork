package web

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/acoshift/grokwork/internal/audit"
	"github.com/acoshift/grokwork/internal/bot"
	"github.com/acoshift/grokwork/internal/config"
)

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
