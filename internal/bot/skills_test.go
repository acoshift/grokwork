package bot

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/acoshift/grokwork/internal/config"
)

func putSkill(t *testing.T, root, name, extra string) {
	t.Helper()
	dir := filepath.Join(root, name)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "SKILL.md"), []byte("---\nname: "+name+"\ndescription: About "+name+"\n"+extra+"---\n"), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestProjectSkills(t *testing.T) {
	home, repo, other := t.TempDir(), t.TempDir(), t.TempDir()
	t.Setenv("HOME", home)
	putSkill(t, filepath.Join(home, ".claude", "skills"), "review", "")
	putSkill(t, filepath.Join(home, ".claude", "skills"), "tidy", "")
	putSkill(t, filepath.Join(home, ".claude", "skills"), "quiet", "user-invocable: false\n")
	putSkill(t, filepath.Join(home, ".grok", "bundled", "skills"), "tidy", "")
	putSkill(t, filepath.Join(home, ".grok", "bundled", "skills"), "imagine", "")
	putSkill(t, filepath.Join(repo, ".claude", "skills"), "review", "")
	putSkill(t, filepath.Join(other, ".claude", "skills"), "hidden-plan", "")
	b := &Bot{cfg: &config.Config{Projects: map[string]config.ProjectConfig{"app": {Path: repo}, "other": {Path: other}}}}

	var got []string
	for _, s := range b.ProjectSkills("app") {
		got = append(got, s.Name+" "+s.From)
	}
	if g := strings.Join(got, ", "); g != "review Project, tidy Server, imagine Grok" {
		t.Fatalf("got %s", g)
	}

	p := b.skillsPrompt("app", "/review the change (/Tidy). Then open /imagine/list and a/tidy, and /hidden-plan /quiet", false)
	if !strings.Contains(p, "- `/review`: `.claude/skills/review/SKILL.md` in the repository\n- `/tidy`: `"+filepath.Join(home, ".claude", "skills", "tidy", "SKILL.md")+"`\nWhere") {
		t.Fatalf("prompt:\n%s", p)
	}
	for _, text := range []string{"", "no skill", "look at /imagine/x and src/review", "/hidden-plan", "/nothing"} {
		if p := b.skillsPrompt("app", text, false); p != "" {
			t.Fatalf("%q gave:\n%s", text, p)
		}
	}
	if p := b.skillsPrompt("app", "/tidy and /review", true); !strings.Contains(p, "<skill name=\"tidy\">\n---\nname: tidy") || strings.Contains(p, home) || !strings.Contains(p, "`.claude/skills/review/SKILL.md` in the repository") {
		t.Fatalf("inline prompt:\n%s", p)
	}
	// The chat reads no files, so it is told no path.
	if p := b.chatSkillsPrompt("app", "fix it with /tidy"); !strings.Contains(p, "`/tidy`") || strings.Contains(p, home) {
		t.Fatalf("chat prompt:\n%s", p)
	}
}
