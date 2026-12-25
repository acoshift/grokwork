package config

import (
	"path/filepath"
	"slices"
	"strings"
)

// GitCeilingEnv stops git from searching parent folders for a repository.
const GitCeilingEnv = "GIT_CEILING_DIRECTORIES"

// GitCeilingDirs are the folders git must not search above. An empty project or
// session folder is often inside another repository, because data/ sits in the
// checkout grokwork runs from, and git would use that one.
func (c *Config) GitCeilingDirs() []string {
	if c == nil {
		return nil
	}
	c.mu.RLock()
	defer c.mu.RUnlock()
	var out []string
	add := func(dir string) {
		if strings.TrimSpace(dir) == "" {
			return
		}
		abs, err := filepath.Abs(dir)
		if err != nil {
			return
		}
		// Git compares with the resolved working directory.
		for _, d := range []string{abs, evalSymlinks(abs)} {
			if !slices.Contains(out, d) {
				out = append(out, d)
			}
		}
	}
	add(c.DataDir)
	add(c.reposRootLocked())
	add(c.worktreesRootLocked())
	return out
}

// GitCeilingValue is GitCeilingDirs as the value of GitCeilingEnv, after any
// value the host already set.
func (c *Config) GitCeilingValue(existing string) string {
	parts := filepath.SplitList(existing)
	for _, d := range c.GitCeilingDirs() {
		if !slices.Contains(parts, d) {
			parts = append(parts, d)
		}
	}
	return strings.Join(parts, string(filepath.ListSeparator))
}

// ProjectManaged reports whether grokwork made the project's folder, so nobody
// is expected to work in its checkouts by hand.
func (c *Config) ProjectManaged(project string) bool {
	if c == nil {
		return false
	}
	c.mu.RLock()
	defer c.mu.RUnlock()
	pc, ok := c.Projects[strings.TrimSpace(project)]
	return ok && c.managedPathLocked(pc.Path)
}

// ProjectRoot is the project's folder as configured.
func (c *Config) ProjectRoot(project string) (string, bool) {
	if c == nil {
		return "", false
	}
	c.mu.RLock()
	defer c.mu.RUnlock()
	pc, ok := c.Projects[strings.TrimSpace(project)]
	return pc.Path, ok
}

// ProjectFolder is the folder that holds a project's repositories and project
// files, for a project whose sessions get a worktree in each repository: one
// grokwork made, or one an admin turned that on for. ok is false for every other
// project, and for one whose folder is itself a repository.
func (c *Config) ProjectFolder(project string) (root string, ok bool) {
	if c == nil {
		return "", false
	}
	c.mu.RLock()
	pc, ok := c.Projects[strings.TrimSpace(project)]
	ok = ok && c.repoFolderLocked(pc)
	c.mu.RUnlock()
	if !ok || hasGitDir(pc.Path) {
		return "", false
	}
	return filepath.Clean(pc.Path), true
}

func (c *Config) repoFolderLocked(pc ProjectConfig) bool {
	return pc.RepoWorktrees != nil && *pc.RepoWorktrees || c.managedPathLocked(pc.Path)
}

func (c *Config) managedPathLocked(path string) bool {
	root := c.reposRootLocked()
	if root == "" || strings.TrimSpace(path) == "" {
		return false
	}
	if abs, err := filepath.Abs(root); err == nil {
		root = abs
	}
	parent := filepath.Dir(filepath.Clean(path))
	return parent == root || evalSymlinks(parent) == evalSymlinks(root)
}

func evalSymlinks(p string) string {
	if r, err := filepath.EvalSymlinks(p); err == nil {
		return r
	}
	return p
}

// ProjectCheckouts lists the main checkouts of a project folder: the folder
// itself when it is a repository, else the repositories directly inside it.
func ProjectCheckouts(path string) []string {
	if strings.TrimSpace(path) == "" {
		return nil
	}
	if hasGitDir(path) {
		return []string{path}
	}
	return childRepos(path)
}

// ProjectRepoAdded makes a repository that was just put in the project's folder
// part of its catalog. A catalog that is typed in is the limit of what members
// reach, so it is extended; a discovered one is only read again.
func (c *Config) ProjectRepoAdded(project string, ref GitHubRepoRef) error {
	return c.changeProjectRepos(project, ref, func(repos []GitHubRepoRef) []GitHubRepoRef { return append(repos, ref) })
}

// ProjectRepoRemoved is the reverse of ProjectRepoAdded.
func (c *Config) ProjectRepoRemoved(project string, ref GitHubRepoRef) error {
	return c.changeProjectRepos(project, ref, func(repos []GitHubRepoRef) []GitHubRepoRef { return repos })
}

func (c *Config) changeProjectRepos(project string, ref GitHubRepoRef, change func([]GitHubRepoRef) []GitHubRepoRef) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.invalidateCatalogCacheLocked(project)
	pc, ok := c.Projects[project]
	if !ok {
		return nil
	}
	repos := pc.GitHub.NormalizedRepos()
	if len(repos) == 0 || !ref.Valid() {
		return nil
	}
	repos = change(slices.DeleteFunc(repos, func(r GitHubRepoRef) bool { return strings.EqualFold(r.Slug(), ref.Slug()) }))
	pc.GitHub = nil
	if len(repos) > 0 {
		pc.GitHub = &ProjectGitHubConfig{Repos: repos}
	}
	c.Projects[project] = pc
	return c.saveLocked()
}
