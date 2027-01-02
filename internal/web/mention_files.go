package web

import (
	"cmp"
	"context"
	"log"
	"net/http"
	"path"
	"slices"
	"strings"
	"time"

	"github.com/acoshift/grokwork/internal/codetree"
	"github.com/acoshift/grokwork/internal/config"
	"github.com/acoshift/grokwork/internal/projfiles"
)

// The files that a message can name with @. Unlike the other lists this one is searched
// here, because a project can have more files than a phone should load.

const (
	maxMentionFiles     = 30
	mentionFilesTimeout = 10 * time.Second
)

// mentionFolder is a place with files: a repository, or the project's own files.
type mentionFolder struct {
	name  string // empty for the only repository
	files bool   // the project's own files, which are in no repository
	paths []string
	// recent are the files of the newest commits, the newest first.
	recent []string
}

func (s *Server) userAPIMentionFiles(w http.ResponseWriter, r *http.Request, p userMCPPrincipal) {
	project, err := s.userMCPOpsProject(p, r.PathValue("project"))
	if err != nil {
		s.writeUserAPIResult(w, err, nil)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), mentionFilesTimeout)
	defer cancel()
	q := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("q")))
	folders := s.mentionFolders(ctx, project, s.mentionWorktrees(p, project, r.URL.Query().Get("session")), q == "")
	s.writeUserAPIResult(w, nil, map[string]any{"rows": findMentionFiles(folders, q)})
}

// mentionWorktrees are the session's worktrees by the path of their main checkout, where
// the files are that the session has added.
func (s *Server) mentionWorktrees(p userMCPPrincipal, project, session string) map[string]string {
	e, ok := s.sessions.Get(strings.TrimSpace(session))
	if !ok || e.Project != project || !s.userMCPCanSee(p, e, project) {
		return nil
	}
	out := map[string]string{}
	for _, r := range e.WorkRepos() {
		if r.Cwd != "" {
			out[r.MainCwd] = r.Cwd
		}
	}
	return out
}

func (s *Server) mentionFolders(ctx context.Context, project string, worktrees map[string]string, recent bool) []mentionFolder {
	repos, err := s.cfg.ProjectRepoCatalogWith(ctx, project, nil)
	if err != nil || len(repos) == 0 {
		repos = []config.GitHubRepoRef{{}} // a repository without GitHub
	}
	var out []mentionFolder
	for _, want := range repos {
		_, dir, err := s.userMCPBrowseRepo(project, want.Owner, want.Repo)
		if err != nil {
			continue // not on this host
		}
		f := mentionFolder{}
		if len(repos) > 1 {
			// As the folder is called, which is where a session finds it.
			f.name = path.Base(dir)
		}
		oid := ""
		if wt := worktrees[dir]; wt != "" {
			if oid, err = codetree.ResolveCommit(ctx, s.codeRun(), wt, "HEAD"); err != nil {
				oid = "" // the worktree is gone
			}
		}
		if oid == "" {
			if _, oid, err = s.codeCommit(ctx, dir, "", ""); err != nil {
				continue // no commit yet
			}
		}
		if f.paths, err = codetree.ListPaths(ctx, s.codeRun(), dir, oid); err != nil {
			log.Printf("warn: files for a mention project=%s repo=%s: %v", project, want.Repo, err)
			continue
		}
		if recent {
			f.recent = s.recentFiles(ctx, dir, oid)
		}
		out = append(out, f)
	}
	if root, ok := s.cfg.ProjectFolder(project); ok && s.bot.ProjectFiles() != nil {
		items, _, _ := projfiles.List(root)
		f := mentionFolder{files: true}
		for _, it := range items {
			f.paths = append(f.paths, it.Path)
		}
		out = append(out, f)
	}
	return out
}

func (s *Server) recentFiles(ctx context.Context, dir, oid string) []string {
	run := s.codeRun()
	if run == nil {
		run = codetree.Run
	}
	out, err := run(ctx, dir, 1<<20, "log", "-n", "20", "--no-merges", "--format=", "--name-only", "-z", oid)
	if err != nil {
		return nil
	}
	return strings.FieldsFunc(string(out), func(r rune) bool { return r == 0 || r == '\n' })
}

// findMentionFiles ranks a match in the file's own name over one in its folders. Without
// a query it gives the files that were changed last.
func findMentionFiles(folders []mentionFolder, q string) []mentionRow {
	type hit struct {
		f     mentionFolder
		path  string
		score int
	}
	var hits []hit
	for _, f := range folders {
		if q == "" {
			left := make(map[string]bool, len(f.paths)) // files that are there and not listed yet
			for _, p := range f.paths {
				left[p] = true
			}
			for i, p := range f.recent {
				if left[p] {
					hits = append(hits, hit{f, p, i})
				}
				delete(left, p)
			}
			if f.files {
				for i, p := range f.paths {
					hits = append(hits, hit{f, p, i})
				}
			}
			continue
		}
		for _, p := range f.paths {
			full := strings.ToLower(path.Join(f.name, p))
			base := path.Base(full)
			stem, _, _ := strings.Cut(base, ".")
			score := 0
			switch {
			case base == q || stem == q || full == q:
			case strings.HasPrefix(base, q):
				score = 1
			case strings.Contains(base, q):
				score = 2
			case strings.HasPrefix(full, q):
				score = 3
			case strings.Contains(full, q):
				score = 4
			default:
				continue
			}
			hits = append(hits, hit{f, p, score})
		}
	}
	slices.SortStableFunc(hits, func(a, b hit) int {
		if q == "" {
			return cmp.Compare(a.score, b.score)
		}
		return cmp.Or(cmp.Compare(a.score, b.score), cmp.Compare(len(a.path), len(b.path)), strings.Compare(a.path, b.path))
	})
	rows := []mentionRow{}
	for _, h := range hits {
		full := path.Join(h.f.name, h.path)
		if strings.ContainsAny(full, "`\r\n") { // would end the code it is put in
			continue
		}
		row := mentionRow{Kind: "file", Insert: "`" + full + "`", Ref: path.Base(full)}
		if dir := path.Dir(full); dir != "." {
			row.Title = dir
		}
		if h.f.files {
			row.Insert += " (project files)"
			row.Status = "Project files"
		}
		if rows = append(rows, row); len(rows) == maxMentionFiles {
			break
		}
	}
	return rows
}
