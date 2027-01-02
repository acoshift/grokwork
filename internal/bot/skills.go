package bot

import (
	"cmp"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/acoshift/grokwork/internal/config"
	"github.com/acoshift/grokwork/internal/skills"
)

// Skills that a person names with a slash, such as /scrutinize. A CLI looks for that only
// at the start of its prompt, where the rules of grokwork are, and every CLI knows other
// folders. So the prompt says where the skill is, and each of them can use all of them.

// ProjectSkill is a skill that a message in a project can name.
type ProjectSkill struct {
	Name        string
	Description string
	From        string // Project or the repository, Server, the plugin, or Grok
	where       string // its file, as an agent is told
	file        string // its path, when it is in no repository
}

const (
	maxNamedSkills = 5
	maxSkillText   = 40 << 10
)

var (
	skillNameRe = regexp.MustCompile(`^[A-Za-z0-9][\w:.-]*$`)
	// An address or a folder goes on with another slash. What is left is checked against
	// the list of skills.
	skillRefRe = regexp.MustCompile(`(?:^|[\s(])/([A-Za-z0-9][\w:.-]*)(/?)`)
)

// ProjectSkills lists the skills for a project: its own first, then those of this host's
// user, of plugins, and the ones that come with Grok. Of two with one name, the first counts.
func (b *Bot) ProjectSkills(project string) []ProjectSkill {
	if b == nil || b.cfg == nil {
		return nil
	}
	dirs := map[string]string{}
	folder, several := b.cfg.ProjectFolder(project)
	if several {
		dirs["."] = folder
		for _, dir := range config.ProjectCheckouts(folder) {
			dirs[filepath.Base(dir)] = dir
		}
	} else if dir, ok := b.cfg.ProjectPath(project); ok {
		dirs["."] = dir
	}
	type ranked struct {
		ProjectSkill
		rank int
	}
	var all []ranked
	for _, sk := range skills.List(skills.ListOpts{Projects: dirs}) {
		if sk.Hidden || !skillNameRe.MatchString(sk.Name) || strings.ContainsAny(sk.Path, "`\r\n") {
			continue
		}
		r := ranked{ProjectSkill{Name: sk.Name, Description: sk.Description, From: "Server", where: "`" + sk.Path + "`", file: sk.Path}, 1}
		if key, ok := strings.CutPrefix(sk.Source, "project:"); ok {
			// Not the path of the main checkout: a session has a worktree of its own.
			rel, err := filepath.Rel(dirs[key], sk.Path)
			if err != nil {
				continue
			}
			r.rank, r.From = 0, "Project"
			r.where, r.file = "`"+filepath.ToSlash(rel)+"` in the repository", ""
			switch {
			case several && key == ".":
				r.where, r.file = "`"+sk.Path+"`", sk.Path
			case several:
				r.From, r.where = key, r.where+" "+key
			}
		} else if name, ok := strings.CutPrefix(sk.Source, "plugin:"); ok {
			r.rank, r.From = 2, name
		} else if strings.HasPrefix(sk.Source, "bundled") {
			r.rank, r.From = 3, "Grok"
		}
		all = append(all, r)
	}
	slices.SortStableFunc(all, func(a, b ranked) int { return cmp.Compare(a.rank, b.rank) })
	out := make([]ProjectSkill, 0, len(all))
	seen := map[string]bool{}
	for _, r := range all {
		if key := strings.ToLower(r.Name); !seen[key] {
			seen[key] = true
			out = append(out, r.ProjectSkill)
		}
	}
	return out
}

// namedSkills finds the skills that a message names with a slash.
func (b *Bot) namedSkills(project, text string) []ProjectSkill {
	var names []string
	for _, m := range skillRefRe.FindAllStringSubmatch(text, -1) {
		if name := strings.ToLower(strings.TrimRight(m[1], ".:-")); m[2] == "" && !slices.Contains(names, name) {
			names = append(names, name)
		}
	}
	if len(names) == 0 {
		return nil
	}
	var out []ProjectSkill
	all := b.ProjectSkills(project)
	for _, name := range names {
		i := slices.IndexFunc(all, func(s ProjectSkill) bool { return strings.ToLower(s.Name) == name })
		if i >= 0 && len(out) < maxNamedSkills {
			out = append(out, all[i])
		}
	}
	return out
}

// skillsPrompt tells a run about the skills that its task names. inline gives the text of
// those outside the repository, for a run that may not read there.
func (b *Bot) skillsPrompt(project, text string, inline bool) string {
	named := b.namedSkills(project, text)
	if len(named) == 0 {
		return ""
	}
	var sb strings.Builder
	sb.WriteString("The task names these skills with a slash:\n")
	var texts strings.Builder
	for _, s := range named {
		if inline && s.file != "" {
			body, err := os.ReadFile(s.file)
			if err != nil || len(body) > maxSkillText {
				sb.WriteString("- `/" + s.Name + "`: not available in this run. Say so in your reply.\n")
				continue
			}
			sb.WriteString("- `/" + s.Name + "`: its text is below. Do not open other files that it names outside the repository.\n")
			fmt.Fprintf(&texts, "<skill name=%q>\n%s\n</skill>\n\n", s.Name, strings.TrimSpace(string(body)))
			continue
		}
		sb.WriteString("- `/" + s.Name + "`: " + s.where + "\n")
	}
	sb.WriteString("Where the task means the skill, and not an address or a folder with that name, use it: load it with your skill tool, or read that file when you have no such tool or it does not know the skill. Then follow it, with the rest of the task as its input. Where a skill asks for something that the other rules here forbid, leave out that part. Do not put the path of a skill's file in a reply, a commit, or a pull request.\n\n")
	sb.WriteString(texts.String())
	return sb.String()
}

// chatSkillsPrompt is for the project agent, which has no files and only passes them on.
func (b *Bot) chatSkillsPrompt(project, text string) string {
	named := b.namedSkills(project, text)
	if len(named) == 0 {
		return ""
	}
	names := make([]string, len(named))
	for i, s := range named {
		names[i] = "`/" + s.Name + "`"
	}
	return "The message names skills with a slash: " + strings.Join(names, ", ") + ". Skills are instructions that a session loads, and you cannot load one yourself. When you start or continue a session for this, write the name with its slash in its prompt, and Grok Work shows the session where the skill is.\n\n"
}
