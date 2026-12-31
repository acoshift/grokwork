package agentapi

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"

	"github.com/acoshift/grokwork/internal/agentauth"
	"github.com/acoshift/grokwork/internal/codetree"
)

const (
	repoListMax       = 500
	repoSearchMax     = 200
	repoSearchTimeout = 20 * time.Second
)

// RepoFiles is one folder of the run's checkout.
type RepoFiles struct {
	Path string `json:"path"`
	// Entries are names. A folder's ends with a slash.
	Entries   []string `json:"entries"`
	Truncated bool     `json:"truncated,omitempty"`
}

// RepoMatch is one line that matched a search.
type RepoMatch struct {
	Path string `json:"path"`
	Line int    `json:"line"`
	Text string `json:"text"`
}

// RepoMatches is the answer to a search.
type RepoMatches struct {
	Matches   []RepoMatch `json:"matches"`
	Truncated bool        `json:"truncated,omitempty"`
}

// The repo_list and repo_search tools are for a CLI that cannot list or search files
// in a run without a shell. They read only the folder the run works in: the token
// decides which one, and a path cannot leave it.

func (s *Service) runFolder(token string) (agentauth.Cred, string, error) {
	cred, err := s.verify(token)
	if err != nil {
		return cred, "", err
	}
	if !cred.Caps.RepoRead {
		return cred, "", errors.New("forbidden: this run may not use the repository tools")
	}
	dir := ""
	if s.RunFolder != nil {
		dir = s.RunFolder(cred.ThreadID)
	}
	if dir == "" {
		return cred, "", errors.New("this run has no checkout")
	}
	return cred, dir, nil
}

func cleanRepoPath(name string) (string, error) {
	name = path.Clean(filepath.ToSlash(strings.TrimSpace(name)))
	if !filepath.IsLocal(name) {
		return "", errors.New("path must be inside the working directory, and relative to it")
	}
	for part := range strings.SplitSeq(name, "/") {
		if strings.EqualFold(part, ".git") {
			return "", errors.New("the .git folder cannot be read")
		}
	}
	return name, nil
}

// withoutLocalPath keeps a host path out of what the model is told.
func withoutLocalPath(err error) error {
	if pe, ok := errors.AsType[*fs.PathError](err); ok {
		return pe.Err
	}
	return err
}

// RepoList names what is in one folder.
func (s *Service) RepoList(token, name string) (RepoFiles, error) {
	_, dir, err := s.runFolder(token)
	if err != nil {
		return RepoFiles{}, err
	}
	if name, err = cleanRepoPath(name); err != nil {
		return RepoFiles{}, err
	}
	root, err := os.OpenRoot(dir) // a symlink that leads out of it is refused
	if err != nil {
		return RepoFiles{}, withoutLocalPath(err)
	}
	defer root.Close()
	entries, err := fs.ReadDir(root.FS(), name)
	if err != nil {
		return RepoFiles{}, fmt.Errorf("list %s: %w", name, withoutLocalPath(err))
	}
	out := RepoFiles{Path: name, Entries: []string{}}
	for _, e := range entries {
		if strings.EqualFold(e.Name(), ".git") {
			continue
		}
		if len(out.Entries) == repoListMax {
			out.Truncated = true
			break
		}
		label := e.Name()
		if e.IsDir() {
			label += "/"
		}
		out.Entries = append(out.Entries, label)
	}
	return out, nil
}

// RepoSearch finds lines in the files git does not ignore.
func (s *Service) RepoSearch(ctx context.Context, token, query, name string, regex bool) (RepoMatches, error) {
	_, dir, err := s.runFolder(token)
	if err != nil {
		return RepoMatches{}, err
	}
	if err := codetree.CheckQuery(query); err != nil {
		return RepoMatches{}, err
	}
	if name, err = cleanRepoPath(name); err != nil {
		return RepoMatches{}, err
	}
	ctx, cancel := context.WithTimeout(ctx, repoSearchTimeout)
	defer cancel()
	out := RepoMatches{Matches: []RepoMatch{}}
	for _, r := range checkoutsIn(dir) {
		sub := name
		if r.name != "" && name != "." {
			first, rest, _ := strings.Cut(name, "/")
			if first != r.name {
				continue
			}
			sub = path.Clean(rest)
		}
		found, more, err := codetree.Grep(ctx, r.dir, codetree.GrepOpts{
			Query: query, Regex: regex, Path: sub, Max: repoSearchMax - len(out.Matches),
		})
		if err != nil {
			if ctx.Err() != nil {
				return RepoMatches{}, errors.New("the search took too long: give a path or a longer query")
			}
			return RepoMatches{}, err
		}
		for _, m := range found {
			out.Matches = append(out.Matches, RepoMatch{Path: path.Join(r.name, m.Path), Line: m.Line, Text: m.Text})
		}
		if out.Truncated = more; more {
			break
		}
	}
	return out, nil
}

type checkout struct {
	name string // the folder below the run's own, or empty for that folder itself
	dir  string
}

// checkoutsIn is dir itself, or the repositories in it when a session has several.
func checkoutsIn(dir string) []checkout {
	if _, err := os.Lstat(filepath.Join(dir, ".git")); err == nil {
		return []checkout{{dir: dir}}
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	var out []checkout
	for _, e := range entries {
		sub := filepath.Join(dir, e.Name())
		if _, err := os.Lstat(filepath.Join(sub, ".git")); err == nil && e.IsDir() {
			out = append(out, checkout{name: e.Name(), dir: sub})
		}
	}
	return out
}
