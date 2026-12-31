package agentapi

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/acoshift/grokwork/internal/agentauth"
	"github.com/acoshift/grokwork/internal/codetree"
)

func repoReadService(t *testing.T, dir string, caps agentauth.Caps) (*Service, string) {
	t.Helper()
	svc := &Service{Auth: agentauth.NewStore(), RunFolder: func(id string) string {
		if id == "t1" {
			return dir
		}
		return ""
	}}
	tok, _, err := svc.Auth.Mint("t1", "app", "u1", "", caps, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	return svc, tok
}

func writeRepo(t *testing.T, dir string, files map[string]string) {
	t.Helper()
	for name, data := range files {
		p := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(data), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if out, err := exec.Command("git", "init", "-q", dir).CombinedOutput(); err != nil {
		t.Fatalf("git init: %v: %s", err, out)
	}
}

func TestRepoListAndSearch(t *testing.T) {
	outside := t.TempDir()
	if err := os.WriteFile(filepath.Join(outside, "secret.txt"), []byte("needle outside"), 0o644); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(t.TempDir(), "repo")
	writeRepo(t, dir, map[string]string{
		"main.go":        "package main\n// Needle one\n",
		"pkg/a.go":       "package pkg\n\nfunc needle(x int) {}\n",
		"pkg/long.txt":   "needle " + strings.Repeat("x", 5000) + "\nneedle two\n",
		".gitignore":     "build/\n",
		"build/out.txt":  "needle built\n",
		"-odd name.txt":  "needle odd\n",
		"pkg/a.b/c.d.go": "nothing\n",
	})
	if err := os.Symlink(outside, filepath.Join(dir, "link")); err != nil {
		t.Fatal(err)
	}
	svc, tok := repoReadService(t, dir, agentauth.Caps{RepoRead: true})

	top, err := svc.RepoList(tok, "")
	if err != nil || !slices.Equal(top.Entries, []string{"-odd name.txt", ".gitignore", "build/", "link", "main.go", "pkg/"}) {
		t.Fatalf("top=%+v err=%v", top, err)
	}
	if sub, err := svc.RepoList(tok, "pkg/"); err != nil || !slices.Equal(sub.Entries, []string{"a.b/", "a.go", "long.txt"}) {
		t.Errorf("sub=%+v err=%v", sub, err)
	}
	for _, bad := range []string{"..", "../x", outside, "/", "link", ".git", "pkg/../.git/hooks", "missing"} {
		if got, err := svc.RepoList(tok, bad); err == nil {
			t.Errorf("listed %q: %+v", bad, got)
		} else if strings.Contains(err.Error(), dir) {
			t.Errorf("%q: a local path is in the error: %v", bad, err)
		}
	}

	paths := func(m RepoMatches) string {
		var out []string
		for _, x := range m.Matches {
			out = append(out, fmt.Sprintf("%s:%d", x.Path, x.Line))
		}
		return strings.Join(out, " ")
	}
	search := func(q, p string, re bool) RepoMatches {
		t.Helper()
		m, err := svc.RepoSearch(t.Context(), tok, q, p, re)
		if err != nil {
			t.Fatalf("search %q in %q: %v", q, p, err)
		}
		return m
	}
	all := search("needle", "", false)
	if got := paths(all); got != "-odd name.txt:1 main.go:2 pkg/a.go:3 pkg/long.txt:1 pkg/long.txt:2" {
		t.Errorf("matches=%s", got)
	}
	if n := len([]rune(all.Matches[3].Text)); n != codetree.GrepLineMax+1 {
		t.Errorf("a long line came back with %d characters", n)
	}
	if got := paths(search(`needle\(.*int`, "pkg", true)); got != "pkg/a.go:3" {
		t.Errorf("regex=%s", got)
	}
	if got := paths(search("needle(x", "pkg/a.go", false)); got != "pkg/a.go:3" {
		t.Errorf("literal=%s", got)
	}
	if m := search("no such text", "", false); m.Matches == nil || len(m.Matches) != 0 {
		t.Errorf("none=%+v", m)
	}
	if m := search("--open-files-in-pager=touch x", "", false); len(m.Matches) != 0 {
		t.Errorf("option=%+v", m)
	}
	for _, c := range []struct{ q, p string }{{"", ""}, {"a\nb", ""}, {"needle", "../"}, {"needle", outside}} {
		if m, err := svc.RepoSearch(t.Context(), tok, c.q, c.p, false); err == nil {
			t.Errorf("%+v: %+v", c, m)
		}
	}
	if _, err := svc.RepoSearch(t.Context(), tok, "(", "", true); err == nil || !strings.Contains(err.Error(), "regular expression") {
		t.Errorf("bad regex: %v", err)
	}

	many := filepath.Join(dir, "many.txt")
	if err := os.WriteFile(many, []byte(strings.Repeat("lots\n", 5000)), 0o644); err != nil {
		t.Fatal(err)
	}
	if m := search("lots", "", false); len(m.Matches) != repoSearchMax || !m.Truncated {
		t.Errorf("matches=%d truncated=%v", len(m.Matches), m.Truncated)
	}
}

func TestRepoToolsAcrossSeveralRepositories(t *testing.T) {
	dir := t.TempDir()
	writeRepo(t, filepath.Join(dir, "api"), map[string]string{"x.go": "needle\n"})
	writeRepo(t, filepath.Join(dir, "web"), map[string]string{"src/y.ts": "needle\n"})
	svc, tok := repoReadService(t, dir, agentauth.Caps{RepoRead: true})
	m, err := svc.RepoSearch(t.Context(), tok, "needle", "", false)
	if err != nil || len(m.Matches) != 2 || m.Matches[0].Path != "api/x.go" || m.Matches[1].Path != "web/src/y.ts" {
		t.Fatalf("m=%+v err=%v", m, err)
	}
	m, err = svc.RepoSearch(t.Context(), tok, "needle", "web/src", false)
	if err != nil || len(m.Matches) != 1 || m.Matches[0].Path != "web/src/y.ts" {
		t.Fatalf("m=%+v err=%v", m, err)
	}
}

func TestRepoToolsNeedTheirCapability(t *testing.T) {
	dir := t.TempDir()
	writeRepo(t, dir, map[string]string{"x.go": "needle\n"})
	for name, caps := range map[string]agentauth.Caps{"ship": agentauth.DefaultShipCaps(), "investigate": agentauth.DefaultInvestigateCaps()} {
		svc, tok := repoReadService(t, dir, caps)
		if _, err := svc.RepoList(tok, ""); err == nil {
			t.Errorf("%s: listed", name)
		}
		if _, err := svc.RepoSearch(t.Context(), tok, "needle", "", false); err == nil {
			t.Errorf("%s: searched", name)
		}
	}
}
