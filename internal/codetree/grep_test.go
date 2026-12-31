package codetree

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestGrepReadsTheCommit(t *testing.T) {
	dir := t.TempDir()
	run := func(args ...string) string {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", dir, "-c", "user.name=t", "-c", "user.email=t@example.com"}, args...)...)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v: %s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	write := func(name, data string) {
		t.Helper()
		p := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(data), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	run("init", "-q")
	// A setting on the host that would add a field to each match.
	run("config", "grep.column", "true")
	write("shop/fee.go", "package shop\n\n// Late fee is 5%\nconst lateFee = 5\n")
	write("a:b.txt", "late fee\n")
	write("bin", "late fee\x00\n")
	run("add", ".")
	run("commit", "-qm", "one")
	oid := run("rev-parse", "HEAD")
	write("shop/fee.go", "late fee changed, not committed\n")
	write("new.txt", "late fee\n")

	show := func(m []Match) string {
		var out []string
		for _, x := range m {
			out = append(out, fmt.Sprintf("%s:%d:%s", x.Path, x.Line, x.Text))
		}
		return strings.Join(out, "|")
	}
	for _, tt := range []struct {
		name string
		opts GrepOpts
		want string
		more bool
	}{
		{"text", GrepOpts{Query: "late fee", Max: 9}, "a:b.txt:1:late fee|shop/fee.go:3:// Late fee is 5%", false},
		{"regex", GrepOpts{Query: `late ?fee.*[0-9]`, Regex: true, Max: 9}, "shop/fee.go:3:// Late fee is 5%|shop/fee.go:4:const lateFee = 5", false},
		{"folder", GrepOpts{Query: "fee", Path: "shop", Max: 1}, "shop/fee.go:3:// Late fee is 5%", true},
		{"a pattern is text here", GrepOpts{Query: "late.*fee", Max: 9}, "", false},
		{"no path magic", GrepOpts{Query: "fee", Path: "*.go", Max: 9}, "", false},
		{"an option is text here", GrepOpts{Query: "--open-files-in-pager=touch x", Max: 9}, "", false},
	} {
		tt.opts.Commit = oid
		got, more, err := Grep(t.Context(), dir, tt.opts)
		if err != nil || show(got) != tt.want || more != tt.more {
			t.Errorf("%s: %q more=%v err=%v", tt.name, show(got), more, err)
		}
	}
	for _, bad := range []GrepOpts{{Commit: "HEAD", Query: "x", Max: 1}, {Commit: oid, Query: " ", Max: 1}, {Commit: oid, Query: "a\nb", Max: 1}} {
		if _, _, err := Grep(t.Context(), dir, bad); err == nil {
			t.Errorf("%+v was accepted", bad)
		}
	}
	if _, _, err := Grep(t.Context(), dir, GrepOpts{Commit: oid, Query: "(", Regex: true, Max: 1}); !errors.Is(err, ErrBadPattern) {
		t.Errorf("bad pattern: %v", err)
	}
}

func TestBlocksShowTheLinesAroundAMatch(t *testing.T) {
	dir := t.TempDir()
	run := func(args ...string) string {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", dir, "-c", "user.name=t", "-c", "user.email=t@example.com"}, args...)...)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v: %s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	run("init", "-q")
	files := map[string]string{
		"a.go":         "package a // hit\n\nfunc one() {\n\tx := 1\n\ty := 2\n\tz := 3\n\thit()\n\tw := 4\n\thit()\n}\n\nfunc two() {\n\ta()\n\tb()\n\tc()\n\td()\n\thit()\n}",
		"b.md":         "# Fees\ntext\n## Late\nSome text\nmore\nand more\nhit",
		"big.txt":      "hit\n" + strings.Repeat("x\n", MaxBlobBytes),
		"c.txt":        strings.Repeat("ก", 2*GrepLineMax) + "\nhit\r\nend\n",
		"d.go":         strings.Repeat("hit\n", 5) + "last\n",
		"new\nline.go": "x\nhit\n",
	}
	for name, data := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(data), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	run("add", ".")
	run("commit", "-qm", "one")
	oid := run("rev-parse", "HEAD")
	matches, more, err := Grep(t.Context(), dir, GrepOpts{Commit: oid, Query: "hit", Max: 99, PerFile: 4})
	if err != nil || more {
		t.Fatalf("more=%v err=%v", more, err)
	}
	found, err := Blocks(t.Context(), dir, oid, matches, 2)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string][]Block{}
	for _, f := range found {
		got[f.Path] = f.Blocks
		if want := map[string]int{"d.go": 1}[f.Path]; f.More != want {
			t.Errorf("%q: more=%d, want %d", f.Path, f.More, want)
		}
	}
	long := strings.Repeat("ก", GrepLineMax) + "…"
	for name, want := range map[string][]Block{
		"a.go": {
			{From: 1, Text: "1:package a // hit\n2-\n3-func one() {"},
			{From: 5, In: "func one() {", Text: "5-\ty := 2\n6-\tz := 3\n7:\thit()\n8-\tw := 4\n9:\thit()\n10-}\n11-"},
			{From: 15, In: "func two() {", Text: "15-\tc()\n16-\td()\n17:\thit()\n18-}"},
		},
		"b.md":         {{From: 5, In: "## Late", Text: "5-more\n6-and more\n7:hit"}},
		"big.txt":      {{From: 1, Text: "1:hit"}},
		"c.txt":        {{From: 1, Text: "1-" + long + "\n2:hit\n3-end"}},
		"d.go":         {{From: 1, Text: "1:hit\n2:hit\n3:hit\n4:hit\n5-hit\n6-last"}},
		"new\nline.go": {{From: 2, Text: "2:hit"}},
	} {
		if !slices.Equal(got[name], want) {
			t.Errorf("%q:\n got %+v\nwant %+v", name, got[name], want)
		}
	}
	// A file that is named has no limit.
	if one, _, err := Grep(t.Context(), dir, GrepOpts{Commit: oid, Query: "hit", Path: "d.go", Max: 99, PerFile: 4}); err != nil || len(one) != 5 {
		t.Errorf("one file: %d matches, err=%v", len(one), err)
	}
	// Without lines around it, a match is all there is.
	if bare, err := Blocks(t.Context(), dir, oid, matches[:1], 0); err != nil || bare[0].Blocks[0].Text != "1:package a // hit" {
		t.Errorf("bare: %v err=%v", bare, err)
	}
}

func TestGlobList(t *testing.T) {
	for in, want := range map[string]string{
		"":                           "",
		"*.go":                       "*.go",
		"*.ts, *.svelte ,":           "*.ts|*.svelte",
		"*.{ts,svelte}":              "*.ts|*.svelte",
		"{web,api}/**/*.{ts,go},x":   "web/**/*.ts|web/**/*.go|api/**/*.ts|api/**/*.go|x",
		"./web/*.ts,/api/x.go,docs/": "web/*.ts|api/x.go|docs",
		"a{b,c{d,e}}":                "ab|acd|ace",
	} {
		if got, err := GlobList(in); err != nil || strings.Join(got, "|") != want {
			t.Errorf("%q: %q err=%v", in, got, err)
		}
	}
	for _, bad := range []string{"../x", "a/../../b", "a{b", "a}b", "a\nb", "{a,b}{a,b}{a,b}{a,b}{a,b}{a,b}", strings.Repeat("x,", 41)} {
		if got, err := GlobList(bad); err == nil {
			t.Errorf("%q was accepted: %q", bad, got)
		}
	}
}

func TestGrepFilters(t *testing.T) {
	dir := t.TempDir()
	run := func(args ...string) string {
		t.Helper()
		out, err := exec.Command("git", append([]string{"-C", dir, "-c", "user.name=t", "-c", "user.email=t@example.com"}, args...)...).CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v: %s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	run("init", "-q")
	for _, name := range []string{"a.go", "a_test.go", "a/x.go", "vendor/v.go", "web/[id]/p.ts", "web/[id]/p.go", "web/i/p.ts", "web/vendor/q.ts"} {
		p := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte("Fee\nfee\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	run("add", ".")
	run("commit", "-qm", "one")
	oid := run("rev-parse", "HEAD")
	for _, tt := range []struct {
		name string
		opts GrepOpts
		want string
		more bool
	}{
		{"all, in the order of paths", GrepOpts{Max: 99}, "a.go a/x.go a_test.go vendor/v.go web/[id]/p.go web/[id]/p.ts web/i/p.ts web/vendor/q.ts", false},
		{"file name in any folder", GrepOpts{Max: 99, Only: []string{"*.go"}}, "a.go a/x.go a_test.go vendor/v.go web/[id]/p.go", false},
		{"without some", GrepOpts{Max: 99, Only: []string{"*.go"}, Except: []string{"*_test.go", "vendor"}}, "a.go a/x.go web/[id]/p.go", false},
		{"in a folder with a pattern's signs", GrepOpts{Max: 99, Path: "web/[id]", Only: []string{"*.ts"}}, "web/[id]/p.ts", false},
		{"path from the top", GrepOpts{Max: 99, Only: []string{"web/**/*.ts"}, Except: []string{"web/vendor"}}, "web/[id]/p.ts web/i/p.ts", false},
		{"a named file and a pattern it fits", GrepOpts{Max: 99, Path: "a.go", Only: []string{"*.go"}}, "a.go", false},
		{"page one", GrepOpts{Max: 2}, "a.go a/x.go", true},
		{"page two", GrepOpts{Max: 2, After: "a/x.go"}, "a_test.go vendor/v.go", true},
		{"last page", GrepOpts{Max: 9, After: "web/i/p.ts"}, "web/vendor/q.ts", false},
	} {
		o := tt.opts
		o.Commit, o.Query = oid, "fee"
		files, more, err := GrepFiles(t.Context(), dir, o)
		var names []string
		for _, f := range files {
			names = append(names, f.Path)
			if f.Lines != 2 {
				t.Errorf("%s: %s has %d lines", tt.name, f.Path, f.Lines)
			}
		}
		if got := strings.Join(names, " "); err != nil || got != tt.want || more != tt.more {
			t.Errorf("%s: %q more=%v err=%v", tt.name, got, more, err)
		}
		if tt.more {
			continue
		}
		// The search for lines agrees.
		o.PerFile = 1
		matches, _, err := Grep(t.Context(), dir, o)
		names = nil
		for _, m := range matches {
			names = append(names, m.Path)
		}
		if got := strings.Join(slices.Compact(names), " "); err != nil || got != tt.want {
			t.Errorf("%s, lines: %q err=%v", tt.name, got, err)
		}
	}
	files, _, err := GrepFiles(t.Context(), dir, GrepOpts{Commit: oid, Query: "Fee", MatchCase: true, Path: "a.go", Max: 9})
	if err != nil || len(files) != 1 || files[0].Lines != 1 {
		t.Errorf("letter case: %v err=%v", files, err)
	}
	if files, more, err := GrepFiles(t.Context(), dir, GrepOpts{Commit: oid, Query: "nothing", Max: 9}); err != nil || more || len(files) != 0 {
		t.Errorf("nothing: %v err=%v", files, err)
	}
	if _, _, err := GrepFiles(t.Context(), dir, GrepOpts{Commit: oid, Query: "(", Regex: true, Max: 9}); !errors.Is(err, ErrBadPattern) {
		t.Errorf("bad pattern: %v", err)
	}
}
