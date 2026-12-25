package web

import (
	"context"
	"path"
	"strings"
	"time"

	"github.com/acoshift/grokwork/internal/ghpr"
)

// Diff review (commit / session / PR diffs): a client gets a file index first and
// then the hunks one file at a time, so caps apply per file and not per changeset.

// fileFragData is the hunks of one file.
type fileFragData struct {
	Path      string
	Hunks     []ghpr.RenderedHunk
	Truncated bool
	Err       string
}

var generatedBasenames = map[string]bool{
	"package-lock.json": true,
	"yarn.lock":         true,
	"bun.lock":          true,
	"pnpm-lock.yaml":    true,
	"go.sum":            true,
	"Cargo.lock":        true,
	"Gemfile.lock":      true,
	"composer.lock":     true,
	"poetry.lock":       true,
	"uv.lock":           true,
}

func isGeneratedPath(p string) bool {
	base := path.Base(p)
	if generatedBasenames[base] {
		return true
	}
	for _, suf := range []string{".pb.go", "_generated.go", ".gen.go", ".min.js", ".min.css"} {
		if strings.HasSuffix(base, suf) {
			return true
		}
	}
	for _, dir := range []string{"vendor/", "node_modules/", "dist/"} {
		if strings.HasPrefix(p, dir) || strings.Contains(p, "/"+dir) {
			return true
		}
	}
	return false
}

// cleanDiffPath validates a repo-relative file path from the query string.
// The path only ever follows a `--` pathspec separator, but reject traversal
// and pathspec magic anyway.
func cleanDiffPath(p string) (string, bool) {
	p = strings.TrimSpace(p)
	if p == "" || len(p) > 1024 {
		return "", false
	}
	if strings.HasPrefix(p, "/") || strings.HasPrefix(p, ":") {
		return "", false
	}
	for seg := range strings.SplitSeq(p, "/") {
		if seg == "" || seg == ".." {
			return "", false
		}
	}
	return p, true
}

// fileFragFromDiff picks the requested file out of a parsed per-file diff.
func fileFragFromDiff(diff ghpr.Diff, reqPath string) *fileFragData {
	frag := &fileFragData{Path: reqPath, Truncated: diff.Truncated}
	for _, f := range diff.Files {
		if f.PathNew == reqPath || (f.PathNew == "" && f.PathOld == reqPath) {
			frag.Hunks = ghpr.RenderHunks(f)
			return frag
		}
	}
	// A rename arrives under the new path; fall back to the only file.
	if len(diff.Files) == 1 {
		frag.Hunks = ghpr.RenderHunks(diff.Files[0])
	}
	return frag
}

// prPatch fetches a PR's raw patch with a short-TTL cache: the file index
// and each file (dozens per scroll) would otherwise re-download the
// entire patch from GitHub. Commit/session surfaces are local git and skip it.
const (
	prPatchTTL        = 60 * time.Second
	prPatchMaxEntries = 8
)

type prPatchEntry struct {
	raw []byte
	at  time.Time
}

func (s *Server) prPatch(ctx context.Context, cwd, selector string) ([]byte, error) {
	now := time.Now()
	s.prPatchMu.Lock()
	if e, ok := s.prPatches[selector]; ok && now.Sub(e.at) < prPatchTTL {
		raw := e.raw
		s.prPatchMu.Unlock()
		return raw, nil
	}
	s.prPatchMu.Unlock()

	raw, err := ghpr.PRPatchWith(ctx, s.ghRun(), cwd, selector)
	if err != nil {
		return nil, err
	}
	s.prPatchMu.Lock()
	if s.prPatches == nil {
		s.prPatches = map[string]prPatchEntry{}
	}
	for k, e := range s.prPatches {
		if now.Sub(e.at) >= prPatchTTL {
			delete(s.prPatches, k)
		}
	}
	if len(s.prPatches) >= prPatchMaxEntries {
		oldest, oldestAt := "", now
		for k, e := range s.prPatches {
			if e.at.Before(oldestAt) {
				oldest, oldestAt = k, e.at
			}
		}
		delete(s.prPatches, oldest)
	}
	s.prPatches[selector] = prPatchEntry{raw: raw, at: now}
	s.prPatchMu.Unlock()
	return raw, nil
}
