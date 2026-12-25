package web

import (
	"context"
	"fmt"
	"strings"

	"github.com/acoshift/grokwork/internal/config"
	"github.com/acoshift/grokwork/internal/gitworktree"
)

// ResolveProjectRepo is the cookie-free catalog picker for API + web issue create.
func (s *Server) ResolveProjectRepo(ctx context.Context, project, owner, repo, actorID string) (config.GitHubRepoRef, string, error) {
	project = strings.TrimSpace(project)
	owner = strings.TrimSpace(owner)
	repo = strings.TrimSpace(repo)
	if project == "" || !s.cfg.AccessAllowed(project, actorID) {
		return config.GitHubRepoRef{}, "", errAPI(404, "not_found", "not found")
	}
	root, err := s.projectPath(project)
	if err != nil {
		return config.GitHubRepoRef{}, "", errAPI(400, "validation", err.Error())
	}
	cat, err := s.cfg.ProjectRepoCatalogWith(ctx, project, nil)
	if err != nil {
		return config.GitHubRepoRef{}, "", errAPI(400, "validation", err.Error())
	}
	if owner == "" && repo == "" && len(cat) > 1 {
		return config.GitHubRepoRef{}, "", errAPI(400, "validation", "owner and repo are required")
	}
	ref, err := config.ResolveRepoPicker(cat, owner, repo)
	if err != nil {
		return config.GitHubRepoRef{}, "", errAPI(400, "validation", err.Error())
	}
	if local, lErr := gitworktree.ResolveLocalRepo(ctx, root, ref.Owner, ref.Repo); lErr == nil {
		return ref, local, nil
	}
	return ref, root, nil
}

func (s *Server) projectPath(name string) (string, error) {
	path, ok := s.cfg.ProjectPath(name)
	if !ok {
		return "", fmt.Errorf("unknown project %q", name)
	}
	return path, nil
}

// resolveCatalogRepo ensures owner/repo is in the project's GitHub catalog (authorization boundary).
// If project is empty, finds the first project whose catalog contains the repo.
// cwd is the local git checkout for that repo (project root for single-repo projects;
// project root/<repo> for multi-repo folder layouts).
func (s *Server) resolveCatalogRepo(ctx context.Context, project, owner, repo string) (proj string, ref config.GitHubRepoRef, cwd string, err error) {
	owner = strings.TrimSpace(owner)
	repo = strings.TrimSpace(repo)
	project = strings.TrimSpace(project)
	if owner == "" || repo == "" {
		return "", config.GitHubRepoRef{}, "", fmt.Errorf("owner and repo are required")
	}
	if project != "" {
		root, pErr := s.projectPath(project)
		if pErr != nil {
			return "", config.GitHubRepoRef{}, "", pErr
		}
		cat, cErr := s.cfg.ProjectRepoCatalogWith(ctx, project, nil)
		if cErr != nil {
			return "", config.GitHubRepoRef{}, "", cErr
		}
		ref, err = config.ResolveRepoPicker(cat, owner, repo)
		if err != nil {
			return "", config.GitHubRepoRef{}, "", fmt.Errorf("repository %s/%s is not in project %q catalog", owner, repo, project)
		}
		// Prefer the local checkout for the selected repo (multi-repo folder
		// layout). Fall back to the project root so gh --repo callers still work
		// when a child checkout is missing or the path is not a git root.
		if local, lErr := gitworktree.ResolveLocalRepo(ctx, root, ref.Owner, ref.Repo); lErr == nil {
			return project, ref, local, nil
		}
		return project, ref, root, nil
	}
	for _, name := range s.cfg.ProjectNames() {
		cat, cErr := s.cfg.ProjectRepoCatalogWith(ctx, name, nil)
		if cErr != nil || len(cat) == 0 {
			continue
		}
		r, rErr := config.ResolveRepoPicker(cat, owner, repo)
		if rErr != nil {
			continue
		}
		root, pErr := s.projectPath(name)
		if pErr != nil {
			continue
		}
		local, lErr := gitworktree.ResolveLocalRepo(ctx, root, r.Owner, r.Repo)
		if lErr != nil {
			// Catalog match is enough for authorization; fall back to project root
			// so gh --repo callers still work when the local checkout is missing.
			return name, r, root, nil
		}
		return name, r, local, nil
	}
	return "", config.GitHubRepoRef{}, "", fmt.Errorf("repository %s/%s is not in any project catalog", owner, repo)
}
