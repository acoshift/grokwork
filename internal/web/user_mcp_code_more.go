package web

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log"
	"path"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/acoshift/grokwork/internal/codetree"
	"github.com/acoshift/grokwork/internal/config"
)

// The first look at a project's code (code_overview), and the history of a file or
// some lines of it (commits_list with path).

const (
	codeHistoryTimeout  = 20 * time.Second
	codeOverviewTimeout = 20 * time.Second

	codeOverviewFolders = 40 // of one repository
	codeOverviewDocs    = 20
	codeOverviewReadme  = 4000 // bytes
	// With several repositories each one is a short entry.
	codeOverviewFoldersEach = 8
	codeOverviewDocsEach    = 4
)

// codeHistory is what commits_list is asked about, empty for the whole branch.
type codeHistory struct {
	path     string
	from, to int
}

func codeHistoryArgs(args map[string]any) (codeHistory, error) {
	file, err := codetree.CleanPath(argString(args, "path"))
	if err != nil {
		return codeHistory{}, errors.New("invalid path")
	}
	h := codeHistory{path: file}
	from, hasFrom := browseArgInt(args, "from")
	to, hasTo := browseArgInt(args, "to")
	if !hasFrom && !hasTo {
		return h, nil
	}
	if h.from, h.to = from, to; !hasFrom {
		h.from = 1
	}
	if !hasTo {
		h.to = h.from
	}
	if file == "" || h.from < 1 || h.to < h.from {
		return codeHistory{}, errors.New("from and to are line numbers of the file in path, counted from 1")
	}
	return h, nil
}

var gitFileHasLines = regexp.MustCompile(`has only (\d+) lines?`)

// check turns a history that git could not give, or that is empty, into an answer. n
// is how many commits there are up to this page.
func (h codeHistory) check(ctx context.Context, err error, n int) error {
	switch {
	case ctx.Err() != nil:
		return errors.New("reading the history took too long: ask for the whole file, without from and to")
	case err != nil:
		if m := gitFileHasLines.FindStringSubmatch(err.Error()); m != nil {
			return fmt.Errorf("the file has %s lines", m[1])
		}
		if h.from > 0 {
			return fmt.Errorf("there is no history of these lines: check that %q is a file on this branch", h.path)
		}
		log.Printf("warn: history: %v", err)
		return errors.New("could not read the history")
	case n == 0:
		return fmt.Errorf("no commit on this branch touches %q", h.path)
	}
	return nil
}

// userMCPCodeOverview says what is where: for the one repository that is named, or in
// short for all of the project's.
func (s *Server) userMCPCodeOverview(p userMCPPrincipal, args map[string]any) (map[string]any, error) {
	project := strings.TrimSpace(argString(args, "project"))
	if err := s.userMCPBrowseEnsureProject(p, project); err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), codeOverviewTimeout)
	defer cancel()
	ref := argString(args, "ref")
	repos := []config.GitHubRepoRef{{Owner: strings.TrimSpace(argString(args, "owner")), Repo: strings.TrimSpace(argString(args, "repo"))}}
	if strings.TrimSpace(ref) != "" {
		if err := s.agentMustNameRepo(project, repos[0].Owner, repos[0].Repo); err != nil {
			return nil, err
		}
	}
	if repos[0] == (config.GitHubRepoRef{}) {
		catalog, err := s.cfg.ProjectRepoCatalogWith(ctx, project, nil)
		if err != nil {
			return nil, err
		}
		if len(catalog) > 0 {
			repos = catalog
		}
	}
	rows := make([]map[string]any, 0, len(repos))
	for _, want := range repos {
		row, err := s.codeOverviewRepo(ctx, project, ref, want, len(repos) == 1)
		switch {
		case ctx.Err() != nil:
			return nil, errors.New("the overview took too long: name one repository")
		case err != nil && len(repos) == 1:
			return nil, err
		case err != nil:
			row = map[string]any{"owner": want.Owner, "repo": want.Repo, "error": "this repository could not be read"}
			log.Printf("warn: code overview project=%s repo=%s/%s: %v", project, want.Owner, want.Repo, err)
		}
		rows = append(rows, row)
	}
	return map[string]any{"project": project, "repos": rows}, nil
}

type codeCount struct {
	Path  string `json:"path"`
	Files int    `json:"files"`
}

func (s *Server) codeOverviewRepo(ctx context.Context, project, wantRef string, want config.GitHubRepoRef, whole bool) (map[string]any, error) {
	active, repoPath, err := s.userMCPBrowseRepo(project, want.Owner, want.Repo)
	if err != nil {
		return nil, err
	}
	branch, commit, err := s.agentCodeRef(ctx, repoPath, wantRef, "")
	if err != nil {
		return nil, err
	}
	ref, oid, err := s.codeCommit(ctx, repoPath, branch, commit)
	if err != nil {
		return nil, err
	}
	paths, err := codetree.ListPaths(ctx, s.codeRun(), repoPath, oid)
	if errors.Is(err, codetree.ErrOutputCapped) {
		return nil, errors.New("this repository has too many files for an overview: use code_list")
	}
	if err != nil {
		return nil, err
	}
	foldersMax, docsMax := codeOverviewFoldersEach, codeOverviewDocsEach
	if whole {
		foldersMax, docsMax = codeOverviewFolders, codeOverviewDocs
	}
	folders, more := codeFolders(paths, whole, foldersMax)
	docs := codeDocs(paths)
	out := map[string]any{
		"owner": active.Owner, "repo": active.Repo, "ref": ref, "commit": oid,
		"files": len(paths), "folders": folders, "types": codeTypes(paths),
		"docs": docs[:min(len(docs), docsMax)],
	}
	if more > 0 {
		out["moreFolders"] = more
	}
	if !whole || len(docs) == 0 {
		return out, nil
	}
	at := codeAt{}
	if strings.TrimSpace(wantRef) != "" {
		at = codeAt{ref: ref, commit: oid}
	}
	if text, cut := s.codeDocStart(ctx, repoPath, oid, docs[0]); text != "" {
		out["start"] = map[string]any{"path": docs[0], "content": text, "clipped": cut, "url": s.codePublicURL(project, active, docs[0], at)}
	}
	return out, nil
}

// codeDocStart is the first part of a text file.
func (s *Server) codeDocStart(ctx context.Context, repoPath, oid, file string) (text string, cut bool) {
	node, err := codetree.Read(ctx, s.codeRun(), repoPath, oid, file)
	if err != nil || !node.File {
		return "", false
	}
	body, err := codetree.ReadBlob(ctx, s.codeRun(), repoPath, node.Entry.OID, node.Entry.Size, codetree.MaxBlobBytes)
	if err != nil || codetree.Binary(body) {
		return "", false
	}
	if len(body) <= codeOverviewReadme {
		return string(body), false
	}
	end := codeOverviewReadme
	for !utf8.RuneStart(body[end]) {
		end--
	}
	return string(body[:end]), true
}

// codeFolders counts the files in each top folder, and with deep also in the folders
// below one that holds a tenth of all files. It returns up to most of them, in the
// order of their names, and how many it left out, which are the smallest.
func codeFolders(paths []string, deep bool, most int) (folders []codeCount, more int) {
	top, below := map[string]int{}, map[string]int{}
	for _, p := range paths {
		first, rest, ok := strings.Cut(p, "/")
		if !ok {
			continue
		}
		top[first]++
		if second, _, ok := strings.Cut(rest, "/"); ok {
			below[first+"/"+second]++
		}
	}
	folders = []codeCount{}
	for name, n := range top {
		folders = append(folders, codeCount{Path: name, Files: n})
	}
	if deep {
		for name, n := range below {
			if first, _, _ := strings.Cut(name, "/"); top[first]*10 >= len(paths) {
				folders = append(folders, codeCount{Path: name, Files: n})
			}
		}
	}
	slices.SortFunc(folders, func(a, b codeCount) int {
		return cmp.Or(cmp.Compare(b.Files, a.Files), cmp.Compare(a.Path, b.Path))
	})
	if len(folders) > most {
		folders, more = folders[:most], len(folders)-most
	}
	slices.SortFunc(folders, func(a, b codeCount) int { return cmp.Compare(a.Path, b.Path) })
	return folders, more
}

// codeTypes are the most common kinds of files, by the end of their names.
func codeTypes(paths []string) []codeCount {
	count := map[string]int{}
	for _, p := range paths {
		if ext := path.Ext(p); len(ext) > 1 && ext != path.Base(p) {
			count["*"+strings.ToLower(ext)]++
		}
	}
	out := []codeCount{}
	for ext, n := range count {
		out = append(out, codeCount{Path: ext, Files: n})
	}
	slices.SortFunc(out, func(a, b codeCount) int {
		return cmp.Or(cmp.Compare(b.Files, a.Files), cmp.Compare(a.Path, b.Path))
	})
	return out[:min(len(out), 8)]
}

// codeDocs are the files that explain a repository, the most general first.
func codeDocs(paths []string) []string {
	rank := func(p string) int {
		name := strings.ToLower(path.Base(p))
		if ext := path.Ext(name); ext != "" && ext != ".md" && ext != ".mdx" && ext != ".txt" && ext != ".rst" {
			return 0
		}
		switch name, _, _ := strings.Cut(name, "."); name {
		case "readme":
			return 1
		case "agents", "claude", "architecture":
			return 2
		case "contributing":
			return 3
		}
		return 0
	}
	docs := []string{}
	for _, p := range paths {
		if rank(p) > 0 {
			docs = append(docs, p)
		}
	}
	slices.SortStableFunc(docs, func(a, b string) int {
		return cmp.Or(cmp.Compare(strings.Count(a, "/"), strings.Count(b, "/")), cmp.Compare(rank(a), rank(b)))
	})
	return docs
}
