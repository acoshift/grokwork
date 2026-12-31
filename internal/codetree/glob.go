package codetree

import (
	"errors"
	"path"
	"strings"
)

// globMax is the most patterns that one list may stand for.
const globMax = 40

var errBadGlob = errors.New("give file patterns such as *.go, web/**/*.ts, or *.{ts,svelte}")

// GlobList reads a list of file patterns: separated by commas, with "{a,b}" for a
// choice, which git does not know. A pattern without a slash fits a file name in any
// folder, and one with a slash starts at the top of the repository.
func GlobList(list string) ([]string, error) {
	var out []string
	for _, g := range splitGlobs(list) {
		if g = strings.TrimSpace(g); g == "" {
			continue
		}
		all, err := expandBraces(g, globMax-len(out))
		if err != nil {
			return nil, err
		}
		for _, g := range all {
			g = strings.TrimSuffix(strings.TrimPrefix(strings.TrimPrefix(g, "./"), "/"), "/")
			if g == "" || strings.ContainsAny(g, "\x00\n") || path.Clean(g) != g || strings.HasPrefix(g, "..") {
				return nil, errBadGlob
			}
			out = append(out, g)
		}
	}
	return out, nil
}

// splitGlobs cuts at the commas that are not between braces.
func splitGlobs(s string) []string {
	var out []string
	depth, from := 0, 0
	for i, r := range s {
		switch {
		case r == '{':
			depth++
		case r == '}':
			depth--
		case r == ',' && depth == 0:
			out = append(out, s[from:i])
			from = i + 1
		}
	}
	return append(out, s[from:])
}

func expandBraces(g string, most int) ([]string, error) {
	open := strings.IndexByte(g, '{')
	if open < 0 {
		if strings.ContainsRune(g, '}') || most < 1 {
			return nil, errBadGlob
		}
		return []string{g}, nil
	}
	end, depth := -1, 0
	for i := open; i < len(g) && end < 0; i++ {
		switch g[i] {
		case '{':
			depth++
		case '}':
			if depth--; depth == 0 {
				end = i
			}
		}
	}
	if end < 0 {
		return nil, errBadGlob
	}
	var out []string
	for _, choice := range splitGlobs(g[open+1 : end]) {
		more, err := expandBraces(g[:open]+choice+g[end+1:], most-len(out))
		if err != nil {
			return nil, err
		}
		out = append(out, more...)
	}
	return out, nil
}

// globBelow is pattern g for the files in dir, as a git pathspec with glob magic.
func globBelow(dir, g string) string {
	if !strings.Contains(g, "/") {
		g = "**/" + g
	}
	if dir == "" {
		return g
	}
	// A folder name can hold what a pattern gives a meaning, such as "[id]".
	return strings.NewReplacer(`\`, `\\`, "*", `\*`, "?", `\?`, "[", `\[`).Replace(dir) + "/" + g
}
