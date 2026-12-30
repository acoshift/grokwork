package web

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net/url"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/acoshift/grokwork/internal/codetree"
	"github.com/acoshift/grokwork/internal/config"
)

// How agents find and read code: code_search and code_read. Both read a commit on
// origin's main branch, never a working tree.

const (
	codeSearchMax = 200
	// codeSearchMinPerRepo keeps the first of many repositories from using up the
	// whole answer.
	codeSearchMinPerRepo = 40
	codeSearchTimeout    = 20 * time.Second

	// One code_read answers with at most this much, because it all stays in the
	// agent's context.
	codeReadMaxLines = 1000
	codeReadMaxBytes = 60_000
)

// userMCPCodeSearch finds lines in the project's repositories, or in the one named.
func (s *Server) userMCPCodeSearch(p userMCPPrincipal, args map[string]any) (map[string]any, error) {
	project := strings.TrimSpace(argString(args, "project"))
	if err := s.userMCPBrowseEnsureProject(p, project); err != nil {
		return nil, err
	}
	query := argString(args, "query")
	if err := codetree.CheckQuery(query); err != nil {
		return nil, err
	}
	dir, err := codetree.CleanPath(argString(args, "path"))
	if err != nil {
		return nil, errors.New("invalid path")
	}
	regex, _ := opsArgBool(args, "regex")
	ctx, cancel := context.WithTimeout(context.Background(), codeSearchTimeout)
	defer cancel()

	// The catalog is the limit of what a member reaches, so a name outside it is
	// refused, here and again in userMCPBrowseRepo.
	repos := []config.GitHubRepoRef{{Owner: strings.TrimSpace(argString(args, "owner")), Repo: strings.TrimSpace(argString(args, "repo"))}}
	if repos[0] == (config.GitHubRepoRef{}) {
		catalog, err := s.cfg.ProjectRepoCatalogWith(ctx, project, nil)
		if err != nil {
			return nil, err
		}
		if len(catalog) > 0 {
			repos = catalog
		}
	}
	share := max(codeSearchMax/len(repos), codeSearchMinPerRepo)
	rows, truncated := []map[string]any{}, false
	for _, want := range repos {
		row, more, err := s.codeSearchRepo(ctx, project, want, share, codetree.GrepOpts{Query: query, Regex: regex, Path: dir})
		switch {
		case ctx.Err() != nil:
			return nil, errors.New("the search took too long: give a repo, a path, or a longer query")
		case err != nil && (len(repos) == 1 || errors.Is(err, codetree.ErrBadPattern)):
			return nil, err
		case err != nil:
			// Said, not skipped: "nothing found" would read as an answer.
			row = map[string]any{"owner": want.Owner, "repo": want.Repo, "error": "this repository could not be searched"}
			log.Printf("warn: code search project=%s repo=%s/%s: %v", project, want.Owner, want.Repo, err)
		}
		truncated = truncated || more
		rows = append(rows, row)
	}
	return map[string]any{"project": project, "query": query, "repos": rows, "truncated": truncated}, nil
}

func (s *Server) codeSearchRepo(ctx context.Context, project string, want config.GitHubRepoRef, limit int, opts codetree.GrepOpts) (map[string]any, bool, error) {
	active, repoPath, err := s.userMCPBrowseRepo(project, want.Owner, want.Repo)
	if err != nil {
		return nil, false, err
	}
	ref, oid, err := s.codeCommit(ctx, repoPath, "", "")
	if err != nil {
		return nil, false, err
	}
	opts.Commit, opts.Max = oid, limit
	found, more, err := codetree.Grep(ctx, repoPath, opts)
	if err != nil {
		return nil, false, err
	}
	// git lists a file's lines together.
	files := []map[string]any{}
	last := ""
	for _, m := range found {
		if len(files) == 0 || m.Path != last {
			files = append(files, map[string]any{"path": m.Path, "url": s.codePublicURL(project, active, m.Path), "lines": []map[string]any{}})
			last = m.Path
		}
		f := files[len(files)-1]
		f["lines"] = append(f["lines"].([]map[string]any), map[string]any{"line": m.Line, "text": m.Text})
	}
	return map[string]any{
		"owner": active.Owner, "repo": active.Repo, "ref": ref, "commit": oid,
		"files": files, "truncated": more,
	}, more, nil
}

// codePublicURL is the page of one file. #L12 or #L12-L20 after it marks lines.
func (s *Server) codePublicURL(project string, repo config.GitHubRepoRef, file string) string {
	q := url.Values{"file": {file}}
	if repo.Repo != "" {
		q.Set("repo", repo.Owner+"/"+repo.Repo)
	}
	return strings.TrimRight(s.cfg.WebPublicBaseURLValue(), "/") + "/projects/" + url.PathEscape(project) + "/code?" + q.Encode()
}

// userMCPCodeReadLines is code_read for agents: lines from to to, and never more
// than the limits above, so one big file does not fill the conversation. The code
// page asks for whole files through userMCPCodeRead.
func (s *Server) userMCPCodeReadLines(p userMCPPrincipal, args map[string]any) (map[string]any, error) {
	from, hasFrom := browseArgInt(args, "from")
	to, hasTo := browseArgInt(args, "to")
	if hasFrom && from < 1 || hasTo && to < max(from, 1) {
		return nil, errors.New("from and to are line numbers, counted from 1")
	}
	out, body, err := s.userMCPCodeBody(p, args)
	if err != nil {
		return nil, err
	}
	owner, _ := out["owner"].(string)
	repo, _ := out["repo"].(string)
	file, _ := out["path"].(string)
	out["url"] = s.codePublicURL(argString(out, "project"), config.GitHubRepoRef{Owner: owner, Repo: repo}, file)
	if body == "" {
		return out, nil
	}
	lines := strings.Split(strings.TrimSuffix(body, "\n"), "\n")
	from = max(from, 1)
	if from > len(lines) {
		return nil, fmt.Errorf("the file has %d lines", len(lines))
	}
	if !hasTo {
		to = len(lines)
	}
	to = min(to, len(lines))
	end := min(to, from+codeReadMaxLines-1)
	size := 0
	for i, line := range lines[from-1 : end] {
		if size += len(line) + 1; size <= codeReadMaxBytes {
			continue
		}
		if i == 0 {
			// Even one line can be a whole minified file.
			cut := codeReadMaxBytes
			for !utf8.RuneStart(line[cut]) {
				cut--
			}
			lines[from-1], end = line[:cut], from
			out["lineCut"] = true
		} else {
			end = from + i - 1
		}
		break
	}
	out["content"] = strings.Join(lines[from-1:end], "\n")
	out["lines"], out["from"], out["to"] = len(lines), from, end
	out["clipped"] = end < to
	return out, nil
}
