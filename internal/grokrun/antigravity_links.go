package grokrun

import (
	"net/url"
	"path/filepath"
	"regexp"
	"strings"
)

// Gemini names files with links to the local disk: [calc.go](file:///srv/…/calc.go#L4).
// Replies go to Discord, where a local path must never appear, and nobody can open
// such a link anyway, so they become `calc.go:4`.
var (
	antigravityLinkRE     = regexp.MustCompile(`\[([^\[\]\n]*)\]\(<?file://((?:[^()\n]|\([^()\n]*\))*)\)`)
	antigravityFileURLRE  = regexp.MustCompile("file://[^\\s()<>\\[\\]\"'`|]+")
	antigravityLineRE     = regexp.MustCompile(`^L(\d+)(?:-L?(\d+))?$`)
	antigravityOpenLinkRE = regexp.MustCompile(`(?:\[[^\[\]\n]*(?:\](?:\((?:[^()\n]|\([^()\n]*\)?)*(?:\)\S*)?)?)?|\S+)$`)
)

// antigravityMaxHeld bounds the text kept back while a link may still be arriving.
const antigravityMaxHeld = 8 << 10

// antigravityLinks rewrites those links in text that arrives in pieces.
type antigravityLinks struct{ held string }

// add passes delta on, except an end that may be the start of a link.
func (l *antigravityLinks) add(delta string, acc *streamAccum) {
	if delta == "" {
		return
	}
	text := l.held + delta
	cut := len(text)
	if loc := antigravityOpenLinkRE.FindStringIndex(text); loc != nil && cut-loc[0] <= antigravityMaxHeld {
		cut = loc[0]
	}
	l.held = text[cut:]
	acc.delta(withoutFileLinks(text[:cut], acc.cb.cwd))
}

// flush passes on what add kept back. Call it where no more text of a step can come.
func (l *antigravityLinks) flush(acc *streamAccum) {
	text := l.held
	l.held = ""
	acc.delta(withoutFileLinks(text, acc.cb.cwd))
}

func withoutFileLinks(text, cwd string) string {
	if !strings.Contains(text, "file://") {
		return text
	}
	text = antigravityLinkRE.ReplaceAllStringFunc(text, func(link string) string {
		m := antigravityLinkRE.FindStringSubmatch(link)
		ref := fileURLRef(strings.TrimSuffix(m[2], ">"), cwd)
		label := strings.Trim(m[1], "` ")
		file, _, _ := strings.Cut(ref, ":")
		if label == "" || label == file || !strings.Contains(label, " ") && strings.HasPrefix(label, filepath.Base(file)) {
			return "`" + ref + "`"
		}
		return label + " (`" + ref + "`)"
	})
	return antigravityFileURLRE.ReplaceAllStringFunc(text, func(u string) string {
		return fileURLRef(strings.TrimPrefix(u, "file://"), cwd)
	})
}

// fileURLRef names the file of a file:// link, given without the scheme: relative to
// cwd, or only by its name when it is somewhere else.
func fileURLRef(target, cwd string) string {
	path, fragment, _ := strings.Cut(target, "#")
	if p, err := url.PathUnescape(path); err == nil {
		path = p
	}
	if i := strings.IndexByte(path, '/'); i > 0 {
		path = path[i:] // a host, such as localhost
	}
	ref := relativizeToolDetail(filepath.Clean(path), cwd)
	if filepath.IsAbs(ref) {
		ref = filepath.Base(ref)
	}
	if m := antigravityLineRE.FindStringSubmatch(fragment); m != nil {
		ref += ":" + m[1]
		if m[2] != "" {
			ref += "-" + m[2]
		}
	}
	return ref
}
