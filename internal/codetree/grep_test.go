package codetree

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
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
