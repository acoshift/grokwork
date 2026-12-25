package grokrun

import (
	"strings"
	"testing"
)

func TestShortenAddedDirs(t *testing.T) {
	const dir = "/srv/data/repos/shop"
	for in, want := range map[string]string{
		"Read: /srv/data/repos/shop/design/a.md": "Read: shop/design/a.md",
		"Read: /srv/data/rep…":                   "Read: shop/…",
		"Read: internal/a.go":                    "Read: internal/a.go",
		"Bash: ls internal/web…":                 "Bash: ls internal/web…",
	} {
		if got := shortenAddedDirs(in, []string{dir}); got != want {
			t.Errorf("%q: got %q want %q", in, got, want)
		}
	}
}

func TestAddDirsReachBothCLIs(t *testing.T) {
	opt := Options{Prompt: "x", Cwd: "/w", AddDirs: []string{"/a", "/b"}}
	claude := strings.Join(claudeDriver{}.args(argInput{opt: opt}), " ")
	if !strings.Contains(claude, "--add-dir=/a --add-dir=/b") {
		t.Errorf("claude args=%q", claude)
	}
	grok := strings.Join(grokDriver{}.args(argInput{opt: opt}), " ")
	if !strings.Contains(grok, "--add-dir /a --add-dir /b") {
		t.Errorf("grok args=%q", grok)
	}
}
