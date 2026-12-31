package web

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log"
	"maps"
	"net/url"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/acoshift/grokwork/internal/codetree"
	"github.com/acoshift/grokwork/internal/config"
	"github.com/acoshift/grokwork/internal/gitworktree"
)

// How agents find and read code: code_search and code_read. Both read a commit, the
// newest on origin's main branch unless ref names another, never a working tree.

const (
	codeSearchMax = 1000
	// codeSearchMinPerRepo keeps the first of many repositories from using up the
	// whole answer.
	codeSearchMinPerRepo = 100
	// codeSearchPerFile keeps a common word in one file from hiding the others.
	codeSearchPerFile = 10
	// codeSearchWidePerFile is the same for a search that finds too much to show.
	codeSearchWidePerFile = 3
	// Lines before and after a match: as a rule, and at most.
	codeSearchContext    = 2
	codeSearchContextMax = 10
	codeSearchMaxBytes   = 40_000
	codeSearchAlsoIn     = 60 // names of further files, for each repository
	codeSearchTimeout    = 20 * time.Second

	// One code_read answers with at most this much, because it all stays in the
	// agent's context.
	codeReadMaxLines = 1000
	codeReadMaxBytes = 60_000
	codeReadMaxFiles = 10
)

// userMCPCodeSearch finds lines in the project's repositories, or in the one named,
// and shows each match with the lines around it.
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
	around, chosen := browseArgInt(args, "context")
	if !chosen {
		around = codeSearchContext
	}
	if around < 0 {
		return nil, errors.New("context is a number of lines")
	}
	regex, _ := opsArgBool(args, "regex")
	matchCase, _ := opsArgBool(args, "matchCase")
	filesOnly, _ := opsArgBool(args, "filesOnly")
	only, except, err := codeGlobs(argString(args, "glob"), argString(args, "exclude"))
	if err != nil {
		return nil, err
	}
	after := strings.TrimSpace(argString(args, "after"))
	ctx, cancel := context.WithTimeout(context.Background(), codeSearchTimeout)
	defer cancel()

	// The catalog is the limit of what a member reaches, so a name outside it is
	// refused, here and again in userMCPBrowseRepo.
	ref := strings.TrimSpace(argString(args, "ref"))
	repos := []config.GitHubRepoRef{{Owner: strings.TrimSpace(argString(args, "owner")), Repo: strings.TrimSpace(argString(args, "repo"))}}
	if ref != "" || after != "" {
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
	search := codeSearch{
		project: project, ref: ref, around: min(around, codeSearchContextMax), filesOnly: filesOnly,
		grep: codetree.GrepOpts{
			Query: query, Regex: regex, MatchCase: matchCase, Path: dir, PerFile: codeSearchPerFile,
			Only: only, Except: except, After: after,
			Max: max(codeSearchMax/len(repos), codeSearchMinPerRepo),
		},
	}
	var found []*codeHits
	rows, without := []map[string]any{}, []string{}
	for _, want := range repos {
		hits, err := s.codeSearchRepo(ctx, search, want)
		switch {
		case ctx.Err() != nil:
			return nil, errors.New("the search took too long: give a repo, a path, or a longer query")
		case err != nil && (len(repos) == 1 || errors.Is(err, codetree.ErrBadPattern)):
			return nil, err
		case err != nil:
			// Said, not skipped: "nothing found" would read as an answer.
			rows = append(rows, map[string]any{"owner": want.Owner, "repo": want.Repo, "error": "this repository could not be searched"})
			log.Printf("warn: code search project=%s repo=%s/%s: %v", project, want.Owner, want.Repo, err)
		case len(hits.files)+len(hits.counts) == 0 && len(repos) > 1:
			without = append(without, want.Owner+"/"+want.Repo)
		default:
			found = append(found, hits)
			rows = append(rows, hits.row)
		}
	}
	out := map[string]any{"project": project, "query": query, "repos": rows}
	if len(without) > 0 {
		out["noMatchIn"] = without
	}
	if filesOnly {
		truncated := false
		shareCodeHits(found, codeSearchMaxBytes)
		for _, h := range found {
			h.row["files"], h.row["truncated"] = h.counts, h.more
			if h.more && len(h.counts) > 0 {
				h.row["next"] = h.counts[len(h.counts)-1].Path
			}
			truncated = truncated || h.more
		}
		out["truncated"] = truncated
		return out, nil
	}
	total := 0
	for _, h := range found {
		total += h.size()
	}
	if total > codeSearchMaxBytes && !chosen && around > 0 {
		// A search this wide is a first look: more files say more than more lines.
		// Links would take as much room as the matches, and code_read gives them.
		around = 0
		for _, h := range found {
			h.url = func(string) string { return "" }
			if len(h.files) != 1 || h.files[0].Path != dir { // not when the file was named
				h.keepPerFile(codeSearchWidePerFile)
			}
			if err := h.setFiles(ctx, 0); err != nil {
				return nil, err
			}
		}
	}
	shareCodeHits(found, codeSearchMaxBytes)
	truncated := false
	for _, h := range found {
		h.row["files"], h.row["truncated"] = h.files, h.more
		if len(h.alsoIn) > 0 {
			h.row["alsoIn"] = h.alsoIn
		}
		if h.more {
			h.row["next"] = h.next()
		}
		truncated = truncated || h.more
	}
	out["context"], out["truncated"] = min(around, codeSearchContextMax), truncated
	return out, nil
}

// codeGlobs reads the two lists of file patterns. One in glob that starts with "!" is
// a pattern to leave out, as other search tools have it.
func codeGlobs(glob, exclude string) (only, except []string, err error) {
	if only, err = codetree.GlobList(glob); err != nil {
		return nil, nil, err
	}
	if except, err = codetree.GlobList(exclude); err != nil {
		return nil, nil, err
	}
	only = slices.DeleteFunc(only, func(g string) bool {
		g, not := strings.CutPrefix(g, "!")
		if not {
			except = append(except, strings.TrimPrefix(g, "/"))
		}
		return not
	})
	return only, except, nil
}

// codeSearch is one search, the same for every repository.
type codeSearch struct {
	project string
	ref     string // as the caller gave it, empty for the main branch
	around  int
	grep    codetree.GrepOpts
	// filesOnly asks for the names of the files, not for their lines.
	filesOnly bool
}

// codeHits is what a search found in one repository.
type codeHits struct {
	row    map[string]any
	files  []codeFileHits
	counts []codetree.FileCount // in place of files, when only names were asked for
	alsoIn []string             // files with matches that had no room
	more   bool                 // matches that are not in files or counts
	// partial says that the last of files has matches that were left out because the
	// answer was full.
	partial bool

	repoPath, commit string
	matches          []codetree.Match
	url              func(file string) string
}

// keepPerFile drops all but the first n matches of each file, and counts them.
func (h *codeHits) keepPerFile(n int) {
	var kept []codetree.Match
	inFile := 0
	for _, m := range h.matches {
		last := len(kept) - 1
		if last < 0 || kept[last].Path != m.Path {
			inFile = 0
		}
		if inFile++; inFile <= n {
			kept = append(kept, m)
		} else {
			kept[last].More += 1 + m.More
		}
	}
	h.matches = kept
}

// setFiles puts the matches in files, with that many lines around each.
func (h *codeHits) setFiles(ctx context.Context, around int) error {
	files, err := codetree.Blocks(ctx, h.repoPath, h.commit, h.matches, around)
	if err != nil {
		return err
	}
	h.files = make([]codeFileHits, 0, len(files))
	for _, f := range files {
		hit := codeFileHits{Path: f.Path, URL: h.url(f.Path), More: f.More}
		for _, b := range f.Blocks {
			hit.Blocks = append(hit.Blocks, codeBlockHits(b))
		}
		h.files = append(h.files, hit)
	}
	return nil
}

// next is where to go on: the last file that needs no second look.
func (h *codeHits) next() string {
	i := len(h.files) - 1
	if h.partial && i > 0 {
		i--
	}
	if i < 0 {
		return ""
	}
	return h.files[i].Path
}

func (h *codeHits) size() (n int) {
	for _, f := range h.counts {
		n += len(f.Path) + 24
	}
	for _, f := range h.files {
		n += f.size()
	}
	return n
}

type codeFileHits struct {
	Path   string          `json:"path"`
	URL    string          `json:"url,omitempty"`
	Blocks []codeBlockHits `json:"blocks"`
	More   int             `json:"moreInFile,omitzero"`
}

func (f codeFileHits) size() int {
	n := len(f.Path) + len(f.URL) + 40
	for _, b := range f.Blocks {
		n += b.size()
	}
	return n
}

type codeBlockHits struct {
	From int    `json:"from"`
	In   string `json:"in,omitempty"`
	Text string `json:"text"`
}

// size is about what the block takes in the answer.
func (b codeBlockHits) size() int { return len(b.In) + len(b.Text) + 40 }

func (s *Server) codeSearchRepo(ctx context.Context, search codeSearch, want config.GitHubRepoRef) (*codeHits, error) {
	active, repoPath, err := s.userMCPBrowseRepo(search.project, want.Owner, want.Repo)
	if err != nil {
		return nil, err
	}
	branch, commit, err := s.agentCodeRef(ctx, repoPath, search.ref, "")
	if err != nil {
		return nil, err
	}
	ref, oid, err := s.codeCommit(ctx, repoPath, branch, commit)
	if err != nil {
		return nil, err
	}
	search.grep.Commit = oid
	row := map[string]any{"owner": active.Owner, "repo": active.Repo, "ref": ref, "commit": oid}
	if search.filesOnly {
		counts, more, err := codetree.GrepFiles(ctx, repoPath, search.grep)
		if counts == nil {
			counts = []codetree.FileCount{}
		}
		return &codeHits{row: row, counts: counts, more: more}, err
	}
	matches, more, err := codetree.Grep(ctx, repoPath, search.grep)
	if err != nil {
		return nil, err
	}
	at := codeAt{}
	if search.ref != "" {
		at = codeAt{ref: ref, commit: oid}
	}
	out := &codeHits{
		row: row, more: more, partial: more, matches: matches, repoPath: repoPath, commit: oid,
		url: func(file string) string { return s.codePublicURL(search.project, active, file, at) },
	}
	return out, out.setFiles(ctx, search.around)
}

// shareCodeHits leaves out what does not fit in most bytes. Repositories with little
// to show keep all of it, and the others share the rest.
func shareCodeHits(found []*codeHits, most int) {
	bySize := slices.Clone(found)
	slices.SortStableFunc(bySize, func(a, b *codeHits) int { return cmp.Compare(a.size(), b.size()) })
	for i, h := range bySize {
		h.cut(most / (len(bySize) - i))
		most -= h.size()
	}
}

// cut keeps the first blocks that fit in most bytes, and always a part of the first.
func (h *codeHits) cut(most int) {
	for i, f := range h.counts {
		if most -= len(f.Path) + 24; most < 0 {
			h.counts, h.more = h.counts[:max(i, 1)], true
			return
		}
	}
	for i := range h.files {
		f := &h.files[i]
		most -= len(f.Path) + len(f.URL) + 40
		for j, b := range f.Blocks {
			if most -= b.size(); most >= 0 {
				continue
			}
			h.more = true
			if i == 0 && j == 0 {
				text := b.Text[:max(len(b.Text)+most, 0)]
				if n := strings.LastIndexByte(text, '\n'); n > 0 {
					text = text[:n]
				} else {
					text, _, _ = strings.Cut(b.Text, "\n")
				}
				f.Blocks[0].Text = text
				j = 1
			}
			f.Blocks = f.Blocks[:j]
			h.partial = j > 0
			if j > 0 {
				i++
			}
			for _, rest := range h.files[i:min(len(h.files), i+codeSearchAlsoIn)] {
				h.alsoIn = append(h.alsoIn, rest.Path)
			}
			h.files = h.files[:i]
			return
		}
	}
}

// codeAt names what a code page shows when it is not the main branch.
type codeAt struct{ ref, commit string }

// codePublicURL is the page of one file. #L12 or #L12-L20 after it marks lines.
func (s *Server) codePublicURL(project string, repo config.GitHubRepoRef, file string, at codeAt) string {
	q := url.Values{"file": {file}}
	if repo.Repo != "" {
		q.Set("repo", repo.Owner+"/"+repo.Repo)
	}
	if at.ref != "" {
		q.Set("ref", at.ref)
	}
	if at.commit != "" {
		q.Set("commit", at.commit)
	}
	return strings.TrimRight(s.cfg.WebPublicBaseURLValue(), "/") + "/projects/" + url.PathEscape(project) + "/code?" + q.Encode()
}

// agentMustNameRepo refuses a call that leaves open which of several repositories it
// is about. The code page shows the first one then, and says so on screen.
func (s *Server) agentMustNameRepo(project, owner, repo string) error {
	if strings.TrimSpace(owner) != "" || strings.TrimSpace(repo) != "" {
		return nil
	}
	catalog, err := s.cfg.ProjectRepoCatalogWith(context.Background(), project, nil)
	if err != nil || len(catalog) < 2 {
		return err
	}
	names := make([]string, len(catalog))
	for i, r := range catalog {
		names[i] = r.Owner + "/" + r.Repo
	}
	return fmt.Errorf("the project has several repositories: give owner and repo, one of %s", strings.Join(names, ", "))
}

// agentCodeRef finds the branch, tag, or commit that an agent means by ref, which may
// be a branch without "origin/". One that is not here is refused, because the main
// branch in its place would be read as the answer. Both results are empty for the
// main branch.
func (s *Server) agentCodeRef(ctx context.Context, repoPath, ref, commit string) (branch, oid string, err error) {
	ref, commit = strings.TrimSpace(ref), strings.TrimSpace(commit)
	if ref != "" && ref != "HEAD" {
		branches, err := gitworktree.OriginTrackingRefs(ctx, repoPath)
		if err != nil {
			return "", "", errors.New("could not list the branches")
		}
		tags, err := codetree.TagRefs(ctx, s.codeRun(), repoPath)
		if err != nil {
			return "", "", errors.New("could not list the tags")
		}
		name := ref
		for _, prefix := range []string{"refs/heads/", "refs/remotes/"} {
			name = strings.TrimPrefix(name, prefix)
		}
		for _, try := range []string{name, "origin/" + name, "refs/tags/" + name} {
			if rev := pickCodeRef(branches, tags, try, ""); rev.Ref == try {
				branch = rev.Ref
				break
			}
		}
		switch {
		case branch != "":
		case commit == "" && commitHex.MatchString(strings.ToLower(ref)):
			commit = ref
		default:
			return "", "", unknownRefError(ref, name, append(branches, tags...))
		}
	}
	if commit == "" {
		return branch, "", nil
	}
	want, err := normalizeCommit(commit)
	if err != nil {
		return "", "", err
	}
	if oid, err = codetree.ResolveCommit(ctx, s.codeRun(), repoPath, want); err != nil {
		return "", "", fmt.Errorf("commit %q is not in this copy of the repository, which is as of the last fetch", commit)
	}
	return branch, oid, nil
}

func unknownRefError(ref, name string, known []string) error {
	_, short, ok := strings.CutLast(name, "/")
	if !ok {
		short = name
	}
	short = strings.ToLower(short)
	var near []string
	for _, k := range known {
		_, last, _ := strings.CutLast(k, "/")
		last = strings.ToLower(last)
		if len(near) < 5 && short != "" && (strings.Contains(strings.ToLower(k), short) || len(last) > 2 && strings.Contains(short, last)) {
			near = append(near, k)
		}
	}
	msg := fmt.Sprintf("there is no branch or tag %q, as of the last fetch", ref)
	if len(near) > 0 {
		msg += ". Close names: " + strings.Join(near, ", ")
	}
	return errors.New(msg + ". Leave ref out for the main branch")
}

// userMCPCodeReadLines is code_read for agents: one place, or the several in files.
func (s *Server) userMCPCodeReadLines(p userMCPPrincipal, args map[string]any) (map[string]any, error) {
	list, given := args["files"].([]any)
	if !given || len(list) == 0 {
		return s.codeReadPlace(p, args, codeReadMaxBytes)
	}
	project := strings.TrimSpace(argString(args, "project"))
	if err := s.userMCPBrowseEnsureProject(p, project); err != nil {
		return nil, err
	}
	switch {
	case strings.TrimSpace(argString(args, "path")) != "":
		return nil, errors.New("give path or files, not both")
	case len(list) > codeReadMaxFiles:
		return nil, fmt.Errorf("files takes at most %d places", codeReadMaxFiles)
	}
	left := codeReadMaxBytes
	rows := make([]map[string]any, len(list))
	for i, v := range list {
		place, _ := v.(map[string]any)
		one := map[string]any{"project": project, "path": place["path"], "from": place["from"], "to": place["to"]}
		if file, ok := v.(string); ok {
			one["path"] = file
		}
		// What the call says once counts for each place that does not say it.
		one["owner"], one["repo"], one["ref"], one["commit"] = place["owner"], place["repo"], place["ref"], place["commit"]
		if argString(one, "owner")+argString(one, "repo") == "" {
			one["owner"], one["repo"] = args["owner"], args["repo"]
		}
		if argString(one, "ref")+argString(one, "commit") == "" {
			one["ref"], one["commit"] = args["ref"], args["commit"]
		}
		row, err := s.codeReadPlace(p, one, left)
		if err != nil {
			// The others are still answered.
			row = map[string]any{"path": one["path"], "owner": one["owner"], "repo": one["repo"], "error": err.Error()}
			maps.DeleteFunc(row, func(_ string, v any) bool { return v == nil || v == "" })
		}
		for _, k := range []string{"project", "blob", "mode"} {
			delete(row, k)
		}
		content, _ := row["content"].(string)
		left -= len(content)
		rows[i] = row
	}
	return map[string]any{"project": project, "files": rows}, nil
}

// codeReadPlace is lines from to to of one file, at most codeReadMaxLines of them and
// maxBytes, so one big file does not fill the conversation. The code page asks for
// whole files through userMCPCodeRead.
func (s *Server) codeReadPlace(p userMCPPrincipal, args map[string]any, maxBytes int) (map[string]any, error) {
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
	at := codeAt{}
	if argString(args, "ref")+argString(args, "commit") != "" {
		at = codeAt{ref: argString(out, "ref"), commit: argString(out, "commit")}
	}
	out["url"] = s.codePublicURL(argString(out, "project"), config.GitHubRepoRef{Owner: owner, Repo: repo}, file, at)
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
		if size += len(line) + 1; size <= maxBytes {
			continue
		}
		if i == 0 && maxBytes < codeReadMaxBytes {
			// The places before this one used up the answer.
			out["lines"], out["from"], out["clipped"] = len(lines), from, true
			return out, nil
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
