package bot

import (
	"context"
	"errors"
	"log"
	"maps"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/acoshift/grokwork/internal/config"
	"github.com/acoshift/grokwork/internal/gitworktree"
	"github.com/acoshift/grokwork/internal/projfiles"
	"github.com/acoshift/grokwork/internal/sessionstore"
)

// ErrNoProjectRepo refuses work in a project that has nothing to work on yet.
var ErrNoProjectRepo = errors.New("this project has no repository yet: an admin can add one in the project's settings")

// ProjectFiles is the store of project file history, shared with the web pages.
func (b *Bot) ProjectFiles() *projfiles.Store {
	if b == nil {
		return nil
	}
	return b.projectFiles
}

// requireNewWork is what a project needs before a session or a thread is made for new
// work, so that a refusal leaves nothing behind.
func (b *Bot) requireNewWork(project string) error {
	if err := b.requireProjectRepo(project); err != nil {
		return err
	}
	return b.requireSpend(project)
}

func (b *Bot) requireProjectRepo(project string) error {
	if b == nil || b.cfg == nil {
		return nil
	}
	if root, ok := b.cfg.ProjectFolder(project); ok && len(config.ProjectCheckouts(root)) == 0 {
		return ErrNoProjectRepo
	}
	return nil
}

// requireCanRun is what every run needs before it starts. A project-agent chat
// has no checkout, so it also works in a project with no repository.
func (b *Bot) requireCanRun(threadID, project string) error {
	if !b.isProjectAgentUnit(threadID) {
		if err := b.requireProjectRepo(project); err != nil {
			return err
		}
	}
	if err := b.requireSpend(project); err != nil {
		return err
	}
	return b.requireTaskModel(threadID)
}

// sessionProject keeps a session in the repository it started in. ProjectPath
// answers with the folder once a second repository is added, and a session that
// moved would lose its worktree and, on claude, its conversation.
func (b *Bot) sessionProject(threadID string, proj projectRef) projectRef {
	root, ok := b.cfg.ProjectFolder(proj.Name)
	if !ok || b.isProjectAgentUnit(threadID) {
		return proj
	}
	e, ok := b.sessions.Get(threadID)
	if !ok {
		return proj
	}
	main := strings.TrimSpace(e.MainCwd)
	if main == "" {
		if !gitworktree.IsRepo(proj.Cwd) {
			// Work on one pull request starts in its repository.
			if dir := b.prRepoOf(e, root); dir != "" {
				proj.Cwd = dir
			}
		}
		// Before the run, so a crash cannot leave the choice open.
		_, _, _ = b.sessions.Patch(threadID, func(ent *sessionstore.Entry) {
			if ent.MainCwd == "" {
				ent.MainCwd = proj.Cwd
			}
		})
		return proj
	}
	if main == filepath.Clean(root) || filepath.Dir(main) == filepath.Clean(root) && gitworktree.IsRepo(main) {
		proj.Cwd = main
	}
	return proj
}

// prRepoOf is the main checkout of the pull request a session was started for.
func (b *Bot) prRepoOf(e sessionstore.Entry, root string) string {
	owner, repo, _, ok := sessionstore.ParseAskPRKey(e.AskPRKey)
	if !ok {
		e.NormalizePRs()
		pr, found := e.PrimaryPR()
		if !found {
			return ""
		}
		pr.FillOwnerRepoFromURL()
		owner, repo = pr.Owner, pr.Repo
	}
	return gitworktree.FindRepoCheckout(b.bgContext(), []string{root}, owner, repo)
}

// runProjectFiles is what one run may do with the project's own files.
type runProjectFiles struct {
	root  string
	write bool
	// base is the newest recorded change when the run began, if tracked.
	base    string
	tracked bool
}

// projectFilesForRun gives a run the project folder. Explain runs write for
// customers, so they are not told about it, like project memory.
func (b *Bot) projectFilesForRun(threadID, project string, pol RunPolicy) runProjectFiles {
	switch pol.PrefixKind {
	case "explain", "chat", "none":
		return runProjectFiles{}
	}
	if pol.Mode == ModeExplain || b.cfg == nil {
		return runProjectFiles{}
	}
	root, ok := b.cfg.ProjectFolder(project)
	if !ok {
		return runProjectFiles{}
	}
	f := runProjectFiles{root: root, write: pol.PrefixKind == "remote" && (pol.AllowPR || pol.AllowDirectShip)}
	// A review runs with the ship tools but reads what other people wrote, and
	// these files reach every later session.
	if e, ok := b.sessions.Get(threadID); ok && e.SessionKind == sessionstore.SessionKindPRReview {
		f.write = false
	}
	return f
}

func (f runProjectFiles) dirs() []string {
	if f.root == "" {
		return nil
	}
	return []string{f.root}
}

// maxPromptFiles bounds the listing in the prompt.
const maxPromptFiles = 60

// prompt tells the run about the folder. cwd is where it runs, which is a main
// checkout itself when worktrees are off.
func (f runProjectFiles) prompt(cwd string) string {
	if f.root == "" {
		return ""
	}
	var sb strings.Builder
	sb.WriteString("Project folder (in scope besides your working directory): " + f.root + "\n")
	sb.WriteString("Never write this path in a reply, a commit, or a pull request.\n")
	top := projfiles.Top(f.root)
	if len(top) > 0 {
		shown := top[:min(len(top), maxPromptFiles)]
		sb.WriteString("Project files there, in no repository and shared by every session: " + strings.Join(shown, ", "))
		if len(top) > len(shown) {
			sb.WriteString(", and more")
		}
		sb.WriteString(".\n")
		if slices.Contains(top, "AGENTS.md") {
			sb.WriteString("Read its AGENTS.md first.\n")
		}
	}
	var repos []string
	for _, r := range config.ProjectCheckouts(f.root) {
		if r == cwd {
			continue
		}
		repos = append(repos, filepath.Base(r))
	}
	if len(repos) > 0 {
		sb.WriteString("Repositories there: " + strings.Join(repos, ", ") + ". Read these main checkouts if you need to, and never change them: your changes go in your own worktree.\n")
	}
	if f.write {
		sb.WriteString("You may change project files in place, without a commit or a pull request. A change is live for other sessions at once, and they may be editing too: read a file again just before you change it, keep changes small, and delete a file only when the task needs it.\n")
	} else {
		sb.WriteString("Do not change anything in the project folder in this run.\n")
	}
	sb.WriteByte('\n')
	return sb.String()
}

// ProjectFileRuns lists the running sessions that can change the files of root.
func (b *Bot) ProjectFileRuns(root string) []string { return b.otherFileRuns(root, "") }

const projectFilesTimeout = 2 * time.Minute

// projectFilesRunStart records what people changed on the host since the last
// snapshot, so it is not taken for this run's work, and remembers where this
// run's own changes begin.
func (b *Bot) projectFilesRunStart(threadID string, f runProjectFiles) runProjectFiles {
	if !f.write || b.projectFiles == nil {
		return f
	}
	note := projfiles.Note{Kind: projfiles.KindOutside, Others: b.otherFileRuns(f.root, threadID)}
	ctx, cancel := context.WithTimeout(context.Background(), projectFilesTimeout)
	defer cancel()
	if _, err := b.projectFiles.Snapshot(ctx, f.root, note); err != nil {
		log.Printf("error: project files snapshot thread=%s: %v", threadID, err)
	} else {
		f.base, f.tracked = b.projectFiles.Head(ctx, f.root), true
	}
	b.fileRunsMu.Lock()
	defer b.fileRunsMu.Unlock()
	if b.fileRuns == nil {
		b.fileRuns = map[string]map[string]bool{}
	}
	if b.fileRuns[f.root] == nil {
		b.fileRuns[f.root] = map[string]bool{}
	}
	b.fileRuns[f.root][threadID] = true
	return f
}

// changedFiles are the project files that changed while a run was going. Shared
// is set when another session could have made some of them.
type changedFiles struct {
	Paths  []string
	Shared bool
}

// projectFilesRunEnd records what changed during the run. It lists everything
// since the run began and not only the last snapshot: a session that started in
// between has recorded this run's earlier changes already.
func (b *Bot) projectFilesRunEnd(threadID string, f runProjectFiles, actor Actor) changedFiles {
	if !f.write || b.projectFiles == nil {
		return changedFiles{}
	}
	b.fileRunsMu.Lock()
	delete(b.fileRuns[f.root], threadID)
	b.fileRunsMu.Unlock()
	// Not the run's context: a cancelled run still changed files.
	ctx, cancel := context.WithTimeout(context.Background(), projectFilesTimeout)
	defer cancel()
	_, err := b.projectFiles.Snapshot(ctx, f.root, projfiles.Note{
		Kind: projfiles.KindRun, Session: threadID, Actor: actor.ID, Others: b.otherFileRuns(f.root, threadID),
	})
	if err != nil {
		log.Printf("error: project files snapshot thread=%s: %v", threadID, err)
		return changedFiles{}
	}
	if !f.tracked {
		return changedFiles{}
	}
	changes, err := b.projectFiles.Since(ctx, f.root, f.base)
	if err != nil {
		log.Printf("error: project files history thread=%s: %v", threadID, err)
		return changedFiles{}
	}
	var out changedFiles
	for _, c := range changes {
		if c.Kind == projfiles.KindPerson {
			continue
		}
		out.Shared = out.Shared || c.Session != threadID || len(c.Others) > 0
		for _, file := range c.Files {
			out.Paths = append(out.Paths, file.Path)
		}
	}
	slices.Sort(out.Paths)
	out.Paths = slices.Compact(out.Paths)
	return out
}

func (b *Bot) otherFileRuns(root, threadID string) []string {
	b.fileRunsMu.Lock()
	defer b.fileRunsMu.Unlock()
	return slices.DeleteFunc(slices.Sorted(maps.Keys(b.fileRuns[root])), func(id string) bool { return id == threadID })
}
