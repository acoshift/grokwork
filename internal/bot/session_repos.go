package bot

import (
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/acoshift/grokwork/internal/agentapi"
	"github.com/acoshift/grokwork/internal/config"
	"github.com/acoshift/grokwork/internal/gitworktree"
	"github.com/acoshift/grokwork/internal/sessionstore"
)

// projectRepoDirs lists the main checkouts sessions of a project can open, or
// nothing when its repositories are not grokwork's to manage.
func (b *Bot) projectRepoDirs(project string) []string {
	if b == nil || b.cfg == nil || !b.cfg.WorktreeIsolationEnabled() {
		return nil
	}
	root, ok := b.cfg.ProjectFolder(project)
	if !ok {
		return nil
	}
	return config.ProjectCheckouts(root)
}

// startsInFolder reports a session that starts in its own folder and not in one
// repository's worktree, because its project has several. All of its work is in
// Entry.Repos: Cwd and WorktreeBranch stay empty, so nothing that cleans up a
// worktree takes the folder for one.
func (b *Bot) startsInFolder(proj projectRef) bool {
	if b == nil || b.cfg == nil || !b.cfg.WorktreeIsolationEnabled() {
		return false
	}
	root, ok := b.cfg.ProjectFolder(proj.Name)
	return ok && samePath(proj.Cwd, root)
}

// sessionFolder makes the folder such a session starts in. The path never
// changes, since claude finds a conversation by it.
func (b *Bot) sessionFolder(threadID, project string) (string, error) {
	dir, err := filepath.Abs(gitworktree.SessionReposPath(b.cfg.DataDir, project, threadID))
	if err != nil {
		return "", err
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", errors.New("could not make the session's folder")
	}
	// A web session is given a branch name before it is known where it starts.
	_, _, err = b.sessions.Patch(threadID, func(ent *sessionstore.Entry) { ent.Cwd, ent.WorktreeBranch = "", "" })
	return dir, err
}

// openedReposDir is where the session's opened repositories go, made if needed,
// or nothing when the project has no others.
func (b *Bot) openedReposDir(threadID, project string) string {
	if len(b.projectRepoDirs(project)) < 2 {
		return ""
	}
	dir, err := filepath.Abs(gitworktree.SessionReposPath(b.cfg.DataDir, project, threadID))
	if err != nil || os.MkdirAll(dir, 0o755) != nil {
		return ""
	}
	return dir
}

// restoreSessionRepos makes the worktrees of open repositories that are missing,
// and opens all of them when all is set, for a run that cannot open its own.
func (b *Bot) restoreSessionRepos(ctx context.Context, threadID, project string, all bool) error {
	e, ok := b.sessions.Get(threadID)
	if !ok {
		return nil
	}
	want := map[string]bool{}
	for _, r := range e.Repos {
		if r.Branch != "" {
			want[r.Name] = true
		}
	}
	for _, dir := range b.projectRepoDirs(project) {
		if !want[filepath.Base(dir)] && !all {
			continue
		}
		if _, err := b.openSessionRepo(ctx, threadID, project, filepath.Base(dir)); err != nil {
			return fmt.Errorf("open repository %s: %w", filepath.Base(dir), err)
		}
	}
	return nil
}

// sessionReposPrompt lists the project's repositories and marks the open ones.
func (b *Bot) sessionReposPrompt(threadID, project, primary string, folder, ship, direct, canOpen bool) string {
	dirs := b.projectRepoDirs(project)
	e, ok := b.sessions.Get(threadID)
	if !ok || !folder && len(dirs) < 2 {
		return ""
	}
	var sb strings.Builder
	sb.WriteString("This project has several repositories:\n")
	for _, dir := range dirs {
		line := "- " + filepath.Base(dir) + ": not open"
		for _, r := range e.WorkRepos() {
			if samePath(r.MainCwd, dir) && r.Cwd != "" {
				line = fmt.Sprintf("- %s: open at %s on branch %s", r.Name, r.Cwd, r.Branch)
			}
		}
		sb.WriteString(line + "\n")
	}
	if !ship {
		sb.WriteString("This run is read-only: read the main checkouts in the project folder.\n\n")
		return sb.String()
	}
	if canOpen {
		sb.WriteString("Call repo_open before you change a repository that is not open, and work in the path it returns. Never run git worktree add, and never change a main checkout.\n")
	}
	if folder {
		sb.WriteString("Your working directory is this session's own folder and not a repository. The rules above about the worktree and its branch apply in each repository you open.\n")
	}
	sb.WriteString("Read a repository's own AGENTS.md or CLAUDE.md before you change it.\n")
	if direct {
		sb.WriteString("Commit in every repository you change and leave each one clean. Do not push and do not open pull requests: the host ships all of them after this run")
		if primary != "" {
			sb.WriteString(" to " + primary)
		}
		sb.WriteString(".\n\n")
		return sb.String()
	}
	sb.WriteString("Push and open one pull request in each repository you change, link each one to the others in its description, and put every URL in your final reply. Open none for a repository you did not change.\n\n")
	return sb.String()
}

const openRepoTimeout = 5 * time.Minute

func (b *Bot) openRepoForAgent(ctx context.Context, threadID, project, name string) (agentapi.OpenedRepo, error) {
	ctx, cancel := context.WithTimeout(ctx, openRepoTimeout)
	defer cancel()
	r, err := b.openSessionRepo(ctx, threadID, project, name)
	if err != nil {
		return agentapi.OpenedRepo{}, err
	}
	base, _, err := gitworktree.ResolvePrimaryBranch(ctx, r.MainCwd, b.cfg.ProjectPrimaryBranch(project))
	if err != nil {
		log.Printf("warn: primary branch thread=%s repo=%s: %v", threadID, r.Name, err)
	}
	return agentapi.OpenedRepo{Repo: r.Name, Path: r.Cwd, Branch: r.Branch, Base: base}, nil
}

// openSessionRepo gives the session a worktree in one of its project's
// repositories, on the session's own branch. Opening one again returns the same
// worktree, or makes a new one from the primary branch if it was cleaned up.
func (b *Bot) openSessionRepo(ctx context.Context, threadID, project, name string) (sessionstore.SessionRepo, error) {
	name = strings.TrimSpace(name)
	var main string
	var names []string
	for _, dir := range b.projectRepoDirs(project) {
		names = append(names, filepath.Base(dir))
		if strings.EqualFold(filepath.Base(dir), name) {
			main = dir
		}
	}
	switch {
	case len(names) == 0:
		return sessionstore.SessionRepo{}, errors.New("this project has no repositories to open")
	case main == "":
		// Names only: the name can be anything the agent read somewhere.
		return sessionstore.SessionRepo{}, fmt.Errorf("no such repository in this project: it has %s", strings.Join(names, ", "))
	}

	defer b.lockSessionRepos(threadID)()
	e, ok := b.sessions.Get(threadID)
	if !ok || e.Project != project {
		return sessionstore.SessionRepo{}, errors.New("session not found")
	}
	for _, r := range e.WorkRepos() {
		if filepath.Clean(r.MainCwd) == main && r.Cwd != "" && gitworktree.IsRepo(r.Cwd) {
			return r, nil
		}
	}

	opts := b.ensureOptsForUnit(threadID)
	opts.PreferredPrimary = b.cfg.ProjectPrimaryBranch(project)
	g := b.cfg.GrokOriginSettingsForPath(main)
	opts.PreferGrokOrigin, opts.GrokOriginRepo = g.Prefer, g.Repo
	opts.Path = filepath.Join(gitworktree.SessionReposPath(b.cfg.DataDir, project, threadID), filepath.Base(main))
	tree, err := gitworktree.EnsureWith(ctx, main, b.cfg.WorktreesRoot(), project, threadID, opts)
	if err != nil {
		log.Printf("error: open repository thread=%s repo=%s: %v", threadID, filepath.Base(main), err)
		return sessionstore.SessionRepo{}, err
	}
	r := sessionstore.SessionRepo{Name: filepath.Base(main), MainCwd: main, Cwd: tree.Path, Branch: tree.Branch}
	_, _, err = b.sessions.Patch(threadID, func(ent *sessionstore.Entry) { ent.SetRepo(r) })
	return r, err
}
