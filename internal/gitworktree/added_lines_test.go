package gitworktree

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestAddedLines(t *testing.T) {
	t.Parallel()
	repo := t.TempDir()
	git := func(args ...string) string {
		t.Helper()
		out, err := exec.Command("git", append([]string{"-C", repo, "-c", "user.name=t", "-c", "user.email=t@example.com"}, args...)...).CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	commit := func(message string, files map[string]string) string {
		t.Helper()
		for name, text := range files {
			p := filepath.Join(repo, name)
			if text == "" {
				if err := os.Remove(p); err != nil {
					t.Fatal(err)
				}
				continue
			}
			if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(p, []byte(text), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		git("add", "-A")
		git("commit", "-qm", message)
		return git("rev-parse", "HEAD")
	}
	git("init", "-q", "-b", "main")
	commit("one", map[string]string{"old.txt": "in the base\n", "shared.txt": "base\n"})
	git("branch", "work")
	commit("main moves", map[string]string{"shared.txt": "of main\n", "main.txt": "only in main\n"})
	git("checkout", "-q", "work")
	added := commit("add it\n\nsubject of the body", map[string]string{"api/ไฟล์ one.go": "secret line\n++ plus\n", "shared.txt": "of work\n"})
	gone := commit("take it out", map[string]string{"api/ไฟล์ one.go": ""})
	cmd := exec.Command("git", "-C", repo, "-c", "user.name=t", "-c", "user.email=t@example.com", "merge", "-q", "main")
	_ = cmd.Run() // it conflicts
	if err := os.WriteFile(filepath.Join(repo, "shared.txt"), []byte("of the merge\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	git("add", "-A")
	git("commit", "-qm", "merge main")

	var got []string
	if err := AddedLines(t.Context(), repo, "main", "work", func(l AddedLine) {
		name := map[string]string{added: "added", gone: "gone"}[l.Commit]
		got = append(got, name+"|"+l.File+"|"+string(l.Text))
	}); err != nil {
		t.Fatal(err)
	}
	want := []string{
		"|shared.txt|of the merge", "||merge main", "gone||take it out",
		"added||add it", "added||subject of the body", "added|api/ไฟล์ one.go|secret line", "added|api/ไฟล์ one.go|++ plus", "added|shared.txt|of work",
	}
	slices.Sort(got)
	slices.Sort(want)
	if !slices.Equal(got, want) {
		t.Fatalf("got\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	for _, bad := range [][2]string{{"", "work"}, {"--output=x", "work"}, {"nothing", "work"}} {
		if err := AddedLines(t.Context(), repo, bad[0], bad[1], func(AddedLine) {}); err == nil {
			t.Errorf("%q: no error", bad)
		}
	}
}
