package ghpr

import (
	"cmp"
	"path"
	"strings"
)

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

// IsGeneratedPath reports whether a changed file is one that tools write, which
// nobody reads line by line.
func IsGeneratedPath(p string) bool {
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

// FilePatch is the part of a patch about one file.
type FilePatch struct {
	Path string
	// Text is empty when the patch says only that a binary file differs.
	Text string
}

// SplitPatch splits a unified patch by file, in one pass.
func SplitPatch(patch []byte) []FilePatch {
	const marker = "diff --git "
	text := strings.ReplaceAll(string(patch), "\r\n", "\n")
	var out []FilePatch
	for i, part := range strings.Split("\n"+text, "\n"+marker) {
		if i == 0 {
			continue // what comes before the first file
		}
		part = marker + part
		header, _, _ := strings.Cut(part, "\n")
		oldPath, newPath := parseDiffGitHeader(header)
		// Paths with spaces do not survive the header, and the lines below it say
		// them in full.
		for line := range strings.SplitSeq(part, "\n") {
			if strings.HasPrefix(line, "@@") {
				break
			}
			if p, ok := strings.CutPrefix(line, "+++ b/"); ok {
				newPath = strings.TrimRight(p, "\t")
			} else if p, ok := strings.CutPrefix(line, "--- a/"); ok {
				oldPath = strings.TrimRight(p, "\t")
			} else if line == "+++ /dev/null" {
				newPath = oldPath
			}
		}
		f := FilePatch{Path: cmp.Or(newPath, oldPath), Text: part}
		if !strings.Contains(part, "\n@@") {
			f.Text = ""
		}
		out = append(out, f)
	}
	return out
}
