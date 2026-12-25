package web

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/acoshift/grokwork/internal/sessionstore"
)

// A session that works in several repositories shows one of them at a time.
func TestSessionDiffSeveralRepos(t *testing.T) {
	srv, _, _ := testServer(t)
	srv.ghRunner = nil
	root := t.TempDir()
	e := sessionstore.Entry{Project: "proj", MainCwd: root}
	for _, name := range []string{"api", "ui"} {
		dir := filepath.Join(root, name)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		runGitWeb(t, dir, "init", "-q", "-b", "main")
		runGitWeb(t, dir, "-c", "user.name=t", "-c", "user.email=t@example.com", "commit", "-q", "--allow-empty", "-m", "base")
		runGitWeb(t, dir, "checkout", "-q", "-b", "grokwork/s1")
		e.SetRepo(sessionstore.SessionRepo{Name: name, MainCwd: dir, Cwd: dir, Branch: "grokwork/s1"})
	}
	ui := filepath.Join(root, "ui")
	if err := os.WriteFile(filepath.Join(ui, "page.txt"), []byte("hello\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGitWeb(t, ui, "add", "page.txt")
	runGitWeb(t, ui, "-c", "user.name=t", "-c", "user.email=t@example.com", "commit", "-q", "-m", "page")
	if err := srv.sessions.Set("s1", e); err != nil {
		t.Fatal(err)
	}
	p := userMCPPrincipal{Role: "admin"}
	out, err := srv.userMCPSessionDiff(p, map[string]any{"sessionId": "s1"})
	if err != nil {
		t.Fatal(err)
	}
	// It opens the one with changes.
	if files := out["files"].([]map[string]any); out["repo"] != "ui" || !slices.Equal(out["repos"].([]string), []string{"api", "ui"}) || len(files) != 1 {
		t.Fatalf("%v", out)
	}
	if _, err := srv.userMCPSessionDiff(p, map[string]any{"sessionId": "s1", "path": "page.txt"}); err == nil {
		t.Fatal("a path alone does not say which repository")
	}
	if out, err := srv.userMCPSessionDiff(p, map[string]any{"sessionId": "s1", "repo": "ui", "path": "page.txt"}); err != nil || out["error"] != nil {
		t.Fatalf("%v %v", out, err)
	}
	if _, err := srv.userMCPSessionDiff(p, map[string]any{"sessionId": "s1", "repo": "../ui"}); err == nil {
		t.Fatal("took a path for a repository")
	}
}
