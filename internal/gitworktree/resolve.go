package gitworktree

import (
	"context"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
)

// ResolveLocalRepo finds the local git checkout for a GitHub owner/repo under a
// project path. Single-repo projects return projectPath when it is a git root.
// Multi-repo folders (no .git at the root, children are checkouts) resolve to
// projectPath/<repo> when that directory is a git root, or to a child whose
// origin remote parses as owner/repo.
//
// owner/repo are used for remote matching; the named-child path uses repo only
// (common layout: …/deploys-app/api for deploys-app/api).
//
// repo names one directory *directly inside* the project, so it must be a
// single clean path element and is rejected otherwise. The guard lives here
// rather than in each caller because repo arrives from a `?repo=` query string
// on every web path that reaches this function, and the only check upstream is
// the catalog lookup in config.ResolveRepoPicker, which a caller could miss.
// Without it, `../other-project` joins to a checkout outside the
// project — a git log the viewer's project ACL was never asked about, because
// the ACL only ever sees the project that was *named*.
func ResolveLocalRepo(ctx context.Context, projectPath, owner, repo string) (string, error) {
	projectPath = strings.TrimSpace(projectPath)
	owner = strings.TrimSpace(owner)
	repo = strings.TrimSpace(repo)
	if projectPath == "" {
		return "", fmt.Errorf("empty project path")
	}
	// Checked before the single-repo early return so the answer cannot depend on
	// whether this project happens to be a layout that reads repo at all: a
	// malformed name is malformed everywhere. GitHub repo names contain no
	// separator, so nothing legitimate is turned away.
	if repo != "" && (repo != filepath.Base(repo) || repo == "." || repo == "..") {
		return "", fmt.Errorf("invalid repo name %q: must be a single path element", repo)
	}
	if IsRepo(projectPath) {
		return projectPath, nil
	}
	// A folder can have the right name and hold another owner's repository, so
	// the name alone wins only when its origin agrees or no origin does. The last
	// case is a repository that was renamed, or one with no GitHub origin.
	named := ""
	if repo != "" {
		cand := filepath.Join(projectPath, repo)
		if IsRepo(cand) {
			slug, ok := originSlug(ctx, cand)
			if !ok || owner == "" || strings.EqualFold(slug, owner+"/"+repo) {
				return cand, nil
			}
			named = cand
		}
	}
	// Scan immediate children for a matching origin remote (layout where the
	// folder name differs from the GitHub repo name).
	if owner != "" && repo != "" {
		if found, err := findChildByRemote(ctx, projectPath, owner, repo); err == nil && found != "" {
			return found, nil
		}
	}
	if named != "" {
		return named, nil
	}
	if repo != "" {
		return "", fmt.Errorf("no local checkout for %s/%s under %s (expected subdirectory %q)", owner, repo, projectPath, repo)
	}
	return "", fmt.Errorf("project path %s is not a git repository and no repo name was provided", projectPath)
}

func findChildByRemote(ctx context.Context, projectPath, owner, repo string) (string, error) {
	entries, err := os.ReadDir(projectPath)
	if err != nil {
		return "", err
	}
	want := strings.ToLower(owner + "/" + repo)
	for _, e := range entries {
		if !e.IsDir() || strings.HasPrefix(e.Name(), ".") {
			continue
		}
		cand := filepath.Join(projectPath, e.Name())
		if !IsRepo(cand) {
			continue
		}
		raw, err := gitOutput(ctx, cand, "remote", "get-url", "origin")
		if err != nil {
			continue
		}
		if r, ok := parseGitHubRemote(raw); ok {
			if strings.EqualFold(r, want) {
				return cand, nil
			}
		}
	}
	return "", fmt.Errorf("not found")
}

// FindRepoCheckout returns a checkout of owner/repo under one of roots.
// A root that is itself a repository counts only when its origin is that
// GitHub repo. A root that is a directory of checkouts resolves like
// ResolveLocalRepo, and a child whose origin is a different repo is skipped.
// A child with no readable origin is kept: the directory name was the match.
func FindRepoCheckout(ctx context.Context, roots []string, owner, repo string) string {
	owner = strings.TrimSpace(owner)
	repo = strings.TrimSpace(repo)
	if owner == "" || repo == "" {
		return ""
	}
	want := owner + "/" + repo
	for _, root := range roots {
		root = strings.TrimSpace(root)
		if root == "" {
			continue
		}
		if IsRepo(root) {
			if slug, ok := originSlug(ctx, root); ok && strings.EqualFold(slug, want) {
				return root
			}
			continue
		}
		local, err := ResolveLocalRepo(ctx, root, owner, repo)
		if err != nil || !IsRepo(local) {
			continue
		}
		if slug, ok := originSlug(ctx, local); ok && !strings.EqualFold(slug, want) {
			continue
		}
		return local
	}
	return ""
}

// OriginSlug is the owner/repo of a checkout whose origin is on GitHub.
func OriginSlug(ctx context.Context, dir string) (string, bool) { return originSlug(ctx, dir) }

func originSlug(ctx context.Context, dir string) (string, bool) {
	raw, err := gitOutput(ctx, dir, "remote", "get-url", "origin")
	if err != nil {
		return "", false
	}
	return parseGitHubRemote(raw)
}

// parseGitHubRemote extracts "owner/repo" from common GitHub remote URL forms.
// Kept local so this package does not depend on config.
func parseGitHubRemote(remote string) (string, bool) {
	remote = strings.TrimSpace(remote)
	remote = strings.TrimRight(remote, "/")
	low := strings.ToLower(remote)
	var rest string
	switch {
	case strings.HasPrefix(low, "git@github.com:"):
		rest = remote[len("git@github.com:"):]
	case strings.HasPrefix(low, "ssh://git@github.com/"):
		rest = remote[len("ssh://git@github.com/"):]
	case strings.HasPrefix(low, "https://github.com/"):
		rest = remote[len("https://github.com/"):]
	case strings.HasPrefix(low, "http://github.com/"):
		rest = remote[len("http://github.com/"):]
	case strings.HasPrefix(low, "https://www.github.com/"):
		rest = remote[len("https://www.github.com/"):]
	case strings.HasPrefix(low, "http://www.github.com/"):
		rest = remote[len("http://www.github.com/"):]
	default:
		// git get-url applies insteadOf rewrites, which can inject userinfo
		// (https://x-access-token:...@github.com/owner/repo). Parse the host
		// rather than requiring a bare github.com prefix.
		u, err := url.Parse(remote)
		if err != nil || u.Host == "" {
			return "", false
		}
		host := strings.ToLower(u.Hostname())
		if host != "github.com" && host != "www.github.com" {
			return "", false
		}
		rest = strings.TrimPrefix(u.Path, "/")
	}
	rest = strings.TrimSuffix(rest, ".git")
	parts := strings.Split(rest, "/")
	if len(parts) < 2 || parts[0] == "" || parts[1] == "" {
		return "", false
	}
	return parts[0] + "/" + parts[1], true
}
