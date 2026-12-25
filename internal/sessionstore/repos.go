package sessionstore

import (
	"path/filepath"
	"slices"
	"strings"
)

// SessionRepo is one repository a session works in.
type SessionRepo struct {
	// Name is the repository's folder in the project.
	Name string `json:"name"`
	// MainCwd is its main checkout, and Cwd the session's worktree, empty once
	// that is removed.
	MainCwd string `json:"mainCwd"`
	Cwd     string `json:"cwd,omitempty"`
	Branch  string `json:"branch,omitempty"`
	// ShippedSHA is the commit a direct ship pushed last, so a second try can
	// skip this repository.
	ShippedSHA string `json:"shippedSha,omitempty"`
}

// WorkRepos lists every repository the session has a worktree in. A session with
// only the older fields gives the one they describe.
func (e Entry) WorkRepos() []SessionRepo {
	var out []SessionRepo
	if e.WorktreeBranch != "" {
		out = append(out, SessionRepo{
			Name: filepath.Base(filepath.Clean(e.MainCwd)), MainCwd: e.MainCwd, Cwd: e.Cwd,
			Branch: e.WorktreeBranch, ShippedSHA: e.ShippedSHA,
		})
	}
	for _, r := range e.Repos {
		if r.Branch != "" {
			out = append(out, r)
		}
	}
	return out
}

// SetRepo adds a repository, or replaces the one with its name.
func (e *Entry) SetRepo(r SessionRepo) {
	i := slices.IndexFunc(e.Repos, func(x SessionRepo) bool { return strings.EqualFold(x.Name, r.Name) })
	if i < 0 {
		e.Repos = append(e.Repos, r)
		return
	}
	e.Repos[i] = r
}
