package web

import (
	"errors"
	"regexp"
	"strings"

	"github.com/acoshift/grokwork/internal/codetree"
)

const (
	codeListCap  = 2000
	codeMaxLines = 10000
	codeFindCap  = 200
)

// commitHex is a Git object name, short or full, SHA-1 or SHA-256.
// Anything else, including a leading dash, never reaches git.
var commitHex = regexp.MustCompile(`^[0-9a-f]{7,64}$`)

type codeLine struct {
	N      int
	Tokens []codeToken
}

type codeRev struct {
	// Ref is the dropdown value (origin/main, refs/tags/v1, or HEAD).
	Ref string
	// Qualified is what rev-parse receives. It is built from a listed ref,
	// never from the query string.
	Qualified string
}

func (s *Server) codeRun() codetree.Runner {
	if s != nil && s.codeRunner != nil {
		return s.codeRunner
	}
	return nil
}

func filterCodePaths(paths []string, q string) ([]string, int) {
	q = strings.ToLower(strings.TrimSpace(q))
	if q == "" {
		return nil, 0
	}
	var shown []string
	total := 0
	for _, p := range paths {
		if !strings.Contains(strings.ToLower(p), q) {
			continue
		}
		total++
		if len(shown) < codeFindCap {
			shown = append(shown, p)
		}
	}
	return shown, total
}

func pickCodeRef(branches, tags []string, requested, fallback string) codeRev {
	if rev, ok := matchBranch(branches, requested); ok {
		return rev
	}
	if rev, ok := matchTag(tags, requested); ok {
		return rev
	}
	if rev, ok := matchBranch(branches, fallback); ok {
		return rev
	}
	return codeRev{Ref: "HEAD", Qualified: "HEAD"}
}

func matchBranch(branches []string, want string) (codeRev, bool) {
	want = strings.TrimSpace(want)
	if want == "" {
		return codeRev{}, false
	}
	for _, b := range branches {
		if b != want {
			continue
		}
		rest, ok := strings.CutPrefix(b, "origin/")
		if !ok || rest == "" || strings.Contains(rest, "..") || strings.ContainsAny(rest, " \t\n\r^:~\\?*[") {
			return codeRev{}, false
		}
		return codeRev{Ref: b, Qualified: "refs/remotes/" + b}, true
	}
	return codeRev{}, false
}

func matchTag(tags []string, want string) (codeRev, bool) {
	want = strings.TrimSpace(want)
	if want == "" {
		return codeRev{}, false
	}
	for _, tag := range tags {
		if tag != want {
			continue
		}
		rest, ok := strings.CutPrefix(tag, "refs/tags/")
		if !ok || rest == "" || strings.Contains(rest, "..") || strings.ContainsAny(rest, " \t\n\r^:~\\?*[") {
			continue
		}
		return codeRev{Ref: tag, Qualified: tag}, true
	}
	return codeRev{}, false
}

func normalizeCommit(s string) (string, error) {
	s = strings.ToLower(strings.TrimSpace(s))
	if s == "" {
		return "", nil
	}
	if !commitHex.MatchString(s) {
		return "", errors.New("invalid commit")
	}
	return s, nil
}

func shortOID(s string) string {
	if len(s) >= 7 {
		return s[:7]
	}
	return s
}

func splitCodeLines(body string) ([]string, bool) {
	body = strings.TrimSuffix(body, "\n")
	if body == "" {
		return nil, false
	}
	n := strings.Count(body, "\n") + 1
	if n > codeMaxLines {
		return nil, true
	}
	return strings.Split(body, "\n"), false
}
