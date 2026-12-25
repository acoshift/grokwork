package web

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/acoshift/grokwork/internal/audit"
	"github.com/acoshift/grokwork/internal/config"
	"github.com/acoshift/grokwork/internal/gitworktree"
	"github.com/acoshift/grokwork/internal/usermcp"
)

const cherryPickNextStep = "Read the files with cherrypick_get (id is jobId), resolve each with cherrypick_resolve, then call cherrypick_continue. cherrypick_abort stops it. Nothing is pushed until then."

func (s *Server) callUserMCPGit(ctx context.Context, p userMCPPrincipal, name string, args map[string]any) (any, error) {
	var out map[string]any
	var err error
	// A client that hangs up must not stop git between a commit and its push.
	ctx = context.WithoutCancel(ctx)
	switch name {
	case usermcp.ToolCherryPickGet:
		out, err = s.userMCPCherryPickGet(ctx, p, args)
	case usermcp.ToolCherryPickResolve:
		out, err = s.userMCPCherryPickResolve(ctx, p, args)
	case usermcp.ToolCherryPickContinue:
		out, err = s.userMCPCherryPickContinue(ctx, p, args)
	case usermcp.ToolCherryPickAbort:
		out, err = s.userMCPCherryPickAbort(ctx, p, args)
	case usermcp.ToolCherryPickSuggest:
		var text string
		if text, err = s.suggestCherryPick(ctx, p, strings.TrimSpace(argString(args, "project")), strings.TrimSpace(argString(args, "id"))); err == nil {
			out = map[string]any{"ok": true, "text": text}
		}
	case usermcp.ToolCommitForcePush:
		out, err = s.userMCPForcePush(ctx, p, args)
	default:
		return nil, fmt.Errorf("unknown tool %q", name)
	}
	if err != nil {
		return nil, s.userMCPGitErr(argString(args, "project"), err)
	}
	return out, nil
}

// userMCPGitErr is err as the MCP caller reads it, without local paths.
func (s *Server) userMCPGitErr(project string, err error) error {
	if errors.Is(err, errUserMCPNotFound) || errors.Is(err, errUserMCPForbidden) {
		return err
	}
	msg := err.Error()
	if ref, ok := errors.AsType[*gitRefusal](err); ok && ref.mcp != "" {
		msg = ref.mcp
	}
	root, _ := s.cfg.ProjectPath(strings.TrimSpace(project))
	for _, dir := range []string{s.cfg.DataDir, root} {
		if dir != "" {
			msg = strings.ReplaceAll(msg, dir, "[path]")
		}
	}
	return errors.New(audit.ScrubPaths(msg))
}

func cherryPickArgs(args map[string]any) (project, id string) {
	return strings.TrimSpace(argString(args, "project")), strings.TrimSpace(argString(args, "id"))
}

func (s *Server) userMCPCherryPickGet(ctx context.Context, p userMCPPrincipal, args map[string]any) (map[string]any, error) {
	project, id := cherryPickArgs(args)
	j, err := s.loadCherryPickJob(p, project, id)
	if err != nil {
		return nil, err
	}
	return cherryPickJobJSON(ctx, j), nil
}

func (s *Server) userMCPCherryPickResolve(ctx context.Context, p userMCPPrincipal, args map[string]any) (map[string]any, error) {
	project, id := cherryPickArgs(args)
	j, err := s.openCherryPickJob(p, project, id, audit.ActionGitCherryPick)
	if err != nil {
		return nil, err
	}
	path := strings.TrimSpace(argString(args, "path"))
	side := strings.TrimSpace(argString(args, "side"))
	how := side
	content, hasContent := args["content"].(string)
	switch {
	case args["content"] != nil && !hasContent:
		err = errors.New("content must be a string")
	case hasContent == (side != ""):
		err = errors.New("give exactly one of side and content")
	case side != "" && side != "ours" && side != "theirs":
		how = "side"
		err = errors.New("side must be ours or theirs")
	case len(content) > cherryPickFileLimit:
		err = errors.New("content is larger than 512 KiB, which a cherry-pick cannot continue with")
	default:
		err = s.resolveCherryPickFile(ctx, j, path, side, content)
	}
	if hasContent {
		how = "content"
	}
	s.auditUserP(p, audit.ActionGitCherryPick, err, map[string]any{"project": project, "job": j.ID, "target": j.Target, "resolve": how})
	if err != nil {
		return nil, err
	}
	// These still hold conflict markers, this one included if content kept any.
	unresolved := append([]string{}, gitworktree.UnresolvedFiles(ctx, j.Checkout)...)
	return map[string]any{"ok": true, "id": j.ID, "path": path, "unresolved": unresolved}, nil
}

func (s *Server) userMCPCherryPickContinue(ctx context.Context, p userMCPPrincipal, args map[string]any) (map[string]any, error) {
	project, id := cherryPickArgs(args)
	j, res, err := s.continueCherryPickJob(ctx, p, project, id)
	if cerr, ok := errors.AsType[*gitworktree.ConflictError](err); ok {
		return map[string]any{
			"ok": false, "status": "conflict", "conflict": true, "pushed": false, "jobId": j.ID, "project": j.Project, "target": j.Target,
			"current": j.Current, "files": cerr.Files, "picked": len(j.Picked), "remaining": len(j.Remaining), "next": cherryPickNextStep,
		}, nil
	}
	switch {
	case errors.Is(err, gitworktree.ErrUnresolvedConflicts):
		return nil, fmt.Errorf("%w: resolve it with cherrypick_resolve, then continue again", err)
	case errors.Is(err, gitworktree.ErrTargetMoved):
		return nil, fmt.Errorf("%w: nothing was pushed; stop it with cherrypick_abort and pick again", err)
	case err != nil && j.Status == gitworktree.JobStatusFailed:
		return nil, fmt.Errorf("%w (the cherry-pick failed; stop it with cherrypick_abort and pick again)", err)
	case err != nil:
		return nil, err
	}
	status := "pushed"
	if res.Noop {
		status = "nothing_to_push"
	}
	return map[string]any{
		"ok": true, "status": status, "conflict": false, "pushed": !res.Noop, "jobId": j.ID, "project": j.Project, "target": j.Target,
		"from": res.FromSHA, "to": res.ToSHA, "picked": j.Picked, "skipped": j.Skipped,
	}, nil
}

func (s *Server) userMCPCherryPickAbort(ctx context.Context, p userMCPPrincipal, args map[string]any) (map[string]any, error) {
	project, id := cherryPickArgs(args)
	j, err := s.abortCherryPickJob(ctx, p, project, id)
	if err != nil {
		return nil, err
	}
	return map[string]any{"ok": true, "status": j.Status, "id": j.ID, "project": j.Project, "target": j.Target}, nil
}

func (s *Server) userMCPForcePush(ctx context.Context, p userMCPPrincipal, args map[string]any) (map[string]any, error) {
	if !config.RoleAtLeast(p.Role, config.WebRoleMember) {
		return nil, errUserMCPForbidden
	}
	return s.forcePushTarget(ctx, p, strings.TrimSpace(argString(args, "project")), args, true)
}

// userMCPTargetBranches is where each target pointed when origin was last fetched.
// A branch that origin does not have carries no sha.
func userMCPTargetBranches(ctx context.Context, repoPath string, targets []string) []map[string]any {
	out := make([]map[string]any, 0, len(targets))
	for _, t := range targets {
		row := map[string]any{"branch": t}
		if sha := gitworktree.RemoteBranchSHA(ctx, repoPath, t); sha != "" {
			row["sha"] = sha
		}
		out = append(out, row)
	}
	return out
}
