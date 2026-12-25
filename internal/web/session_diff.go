package web

import (
	"context"
	"strings"

	"github.com/acoshift/grokwork/internal/ghpr"
	"github.com/acoshift/grokwork/internal/gitworktree"
	"github.com/acoshift/grokwork/internal/sessionstore"
)

// sessionDiffBase resolves the diff base ref.
// Priority: ?base= query → tracked PR baseRefName → closest local base
// (fewest commits from merge-base to HEAD) → HEAD.
// Hardcoding origin/main is wrong for backports (e.g. → prod): the worktree
// then looks like it adds/removes hundreds of unrelated files.
func (s *Server) sessionDiffBase(ctx context.Context, ent sessionstore.Entry, cwd, requested string) string {
	if b := strings.TrimSpace(requested); b != "" {
		if cwd != "" {
			return ghpr.PreferOriginRef(ctx, s.ghRun(), cwd, b)
		}
		return b
	}
	preferred := s.sessionPRBaseName(ctx, ent, cwd)
	if preferred == "" && s.cfg != nil && ent.Project != "" {
		preferred = s.cfg.ProjectPrimaryBranch(ent.Project)
	}
	if cwd != "" {
		return ghpr.ResolveDiffBaseRef(ctx, s.ghRun(), cwd, preferred)
	}
	if preferred != "" {
		// No repo to probe origin/*; keep the PR's short name.
		return preferred
	}
	return "HEAD"
}

// sessionPRBaseName returns the GitHub PR base branch short name when known
// (e.g. "prod"), without origin/ prefix.
func (s *Server) sessionPRBaseName(ctx context.Context, ent sessionstore.Entry, cwd string) string {
	ent.NormalizePRs()
	pr, ok := ent.PrimaryPR()
	if !ok {
		return ""
	}
	sel := pr.Selector()
	if sel == "" {
		return ""
	}
	// Prefer worktree cwd so gh uses the right repo; fall back to main checkout.
	repoDir := strings.TrimSpace(cwd)
	if repoDir == "" {
		repoDir = strings.TrimSpace(ent.MainCwd)
	}
	if repoDir == "" && ent.Project != "" {
		repoDir, _ = s.cfg.ProjectPath(ent.Project)
	}
	if repoDir == "" {
		return ""
	}
	base, err := ghpr.PRBaseRefWith(ctx, s.ghRun(), repoDir, sel)
	if err != nil {
		return ""
	}
	return base
}

// resolveSessionDiffCwd picks the session's on-disk git worktree for the
// worktree-diff page. It never falls back to the main project checkout or the
// bot process cwd — a removed/pruned worktree returns empty so the UI can show
// an error instead of an empty or misleading main-branch diff.
//
// A multi-repo project path is not itself a git checkout. When the session's
// PR branch is checked out in one child repo, that child is the diff root.
// A sibling sitting on a different branch is not.
func (s *Server) resolveSessionDiffCwd(ctx context.Context, ent sessionstore.Entry, threadID string) (cwd, project string) {
	project = strings.TrimSpace(ent.Project)
	mainCwd := strings.TrimSpace(ent.MainCwd)
	if mainCwd == "" && project != "" {
		if p, ok := s.cfg.ProjectPath(project); ok {
			mainCwd = p
		}
	}

	// Canonical / healed worktree under worktrees root (requires real git root).
	if path, onDisk := gitworktree.ResolveSessionWorktreePath(s.cfg.WorktreesRoot(), project, threadID, ent.Cwd, mainCwd); onDisk {
		return path, project
	}

	// Session metadata may have lost project/cwd while the worktree still exists.
	if d, ok := gitworktree.FindOnDiskByUnitID(s.cfg.WorktreesRoot(), threadID); ok && gitworktree.IsRepo(d.Path) {
		if project == "" {
			project = d.Project
		}
		return d.Path, project
	}

	// Live session cwd (includes worktreeIsolation=false where cwd is the main
	// checkout). Do not invent mainCwd when ent.Cwd is gone — that path is the
	// "worktree already removed" case and must surface as an error.
	if c := strings.TrimSpace(ent.Cwd); gitworktree.IsRepo(c) {
		return c, project
	}
	if child := nestedDiffCheckout(ctx, ent, mainCwd); child != "" {
		return child, project
	}
	return "", project
}

// nestedDiffCheckout is the child repo of a multi-repo project whose HEAD is
// the session's PR branch. A project path that is itself a git repo returns
// empty so a pruned worktree cannot fall back to that checkout.
func nestedDiffCheckout(ctx context.Context, ent sessionstore.Entry, projectPath string) string {
	projectPath = strings.TrimSpace(projectPath)
	if projectPath == "" || gitworktree.IsRepo(projectPath) {
		return ""
	}
	ent.NormalizePRs()
	if len(ent.PRs) == 0 {
		return ""
	}
	ordered := make([]sessionstore.TrackedPR, 0, len(ent.PRs)+1)
	if pr, ok := ent.PrimaryPR(); ok {
		ordered = append(ordered, pr)
	}
	ordered = append(ordered, ent.PRs...)
	seen := map[string]bool{}
	for _, pr := range ordered {
		pr.FillOwnerRepoFromURL()
		branch := gitworktree.NormalizeAdoptBranch(pr.HeadRef)
		if branch == "" || pr.Repo == "" {
			continue
		}
		key := pr.Owner + "/" + pr.Repo + "@" + branch
		if seen[key] {
			continue
		}
		seen[key] = true
		local, err := gitworktree.ResolveLocalRepo(ctx, projectPath, pr.Owner, pr.Repo)
		if err != nil || !gitworktree.IsRepo(local) {
			continue
		}
		if gitworktree.HeadBranch(ctx, local) == branch {
			return local
		}
	}
	return ""
}
