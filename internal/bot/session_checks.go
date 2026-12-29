package bot

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"

	"github.com/acoshift/grokwork/internal/audit"
	"github.com/acoshift/grokwork/internal/checks"
	"github.com/acoshift/grokwork/internal/config"
	"github.com/acoshift/grokwork/internal/ghpr"
	"github.com/acoshift/grokwork/internal/gitworktree"
	"github.com/acoshift/grokwork/internal/sessionstore"
)

// The checks of a session are those of its pull request, on the files that it has now
// (gitworktree.Snapshot): same file, same clean checkout, same limits. A repository
// without a checks file falls back to the commands of the project's settings, which run
// in the session's own worktree.

// preparedVerify is ready to run.
type preparedVerify struct {
	names []string
	// runID is the run with the whole logs, or empty.
	runID string
	run   func() []verifyResult
}

var errNoChecks = errors.New("there are no checks to run: add " + checks.Path + " to the repository, or commands in the project's settings")

func (b *Bot) prepareVerify(threadID string, e sessionstore.Entry, want, by string) (preparedVerify, error) {
	if noChecksFor(e) {
		return preparedVerify{}, errNoWorktree
	}
	ctx, cancel := context.WithTimeout(b.bgContext(), prChecksGitTimeout)
	defer cancel()
	runs, err := b.startSessionChecks(ctx, threadID, e, want, by)
	if err != nil {
		return preparedVerify{}, err
	}
	if len(runs) > 0 {
		return b.verifyOfRuns(runs), nil
	}
	cmds := b.cfg.ProjectVerifyCommands(e.Project)
	if len(cmds) == 0 {
		return preparedVerify{}, errNoChecks
	}
	all := want == "" || strings.EqualFold(want, "all")
	run := filterVerifyCmds(cmds, want)
	if len(run) == 0 {
		var known []string
		for _, c := range cmds {
			known = append(known, c.Name)
		}
		return preparedVerify{}, noSuchCheck(want, known)
	}
	run, dirs, err := b.verifyDirs(e, run, !all)
	if err != nil {
		return preparedVerify{}, err
	}
	v := preparedVerify{run: func() []verifyResult {
		var out []verifyResult
		for i, c := range run {
			out = append(out, b.runOneVerify(dirs[i], c))
		}
		return out
	}}
	for _, c := range run {
		v.names = append(v.names, c.Name)
	}
	return v, nil
}

func noSuchCheck(want string, known []string) error {
	return fmt.Errorf("there is no check named %q: there are %s", want, strings.Join(known, ", "))
}

// sessionRun is the checks of one repository of a session, not begun yet.
type sessionRun struct {
	run  checks.Run
	repo string // set when the session has several
	work func()
}

// sessionRepos are the places a session works in.
func sessionRepos(e sessionstore.Entry) []sessionstore.SessionRepo {
	if repos := liveRepos(e); len(repos) > 0 {
		return repos
	}
	if dirExists(e.Cwd) {
		return []sessionstore.SessionRepo{{Name: filepath.Base(e.Cwd), Cwd: e.Cwd, MainCwd: e.Cwd}}
	}
	return nil
}

// noChecksFor reports a session without work of its own. A question on a pull request
// has the files of that pull request, which can be from a fork.
func noChecksFor(e sessionstore.Entry) bool { return e.OwnerOnly() || e.AskPRKey != "" }

// fromFork reports whether a session works on a pull request from a fork. Those have
// their branch in the fork, so origin does not know it.
func fromFork(ctx context.Context, e sessionstore.Entry, repo, owner, name string) bool {
	e.NormalizePRs()
	return slices.ContainsFunc(e.PRs, func(pr sessionstore.TrackedPR) bool {
		return strings.EqualFold(pr.Owner, owner) && strings.EqualFold(pr.Repo, name) && pr.HeadRef != "" &&
			!ghpr.IsTerminal(pr.State) && !gitworktree.OnOrigin(ctx, repo, pr.HeadRef)
	})
}

func hasChecksFile(dir string) bool {
	st, err := os.Lstat(filepath.Join(dir, filepath.FromSlash(checks.Path)))
	return err == nil && st.Mode().IsRegular()
}

// CanVerify reports whether a session has checks to run.
func (b *Bot) CanVerify(e sessionstore.Entry) bool {
	repos := sessionRepos(e)
	return len(repos) > 0 && !noChecksFor(e) &&
		(len(b.cfg.ProjectVerifyCommands(e.Project)) > 0 || b.prChecks != nil && slices.ContainsFunc(repos, func(r sessionstore.SessionRepo) bool { return hasChecksFile(r.Cwd) }))
}

// startSessionChecks gets the checks of every repository with a checks file ready. It
// returns none when there is no such file.
func (b *Bot) startSessionChecks(ctx context.Context, threadID string, e sessionstore.Entry, want, by string) ([]sessionRun, error) {
	if b.prChecks == nil {
		return nil, nil
	}
	repos := slices.DeleteFunc(sessionRepos(e), func(r sessionstore.SessionRepo) bool { return !hasChecksFile(r.Cwd) })
	if len(repos) == 0 {
		return nil, nil
	}
	// They would wait, and the session with them.
	if b.cfg.ChecksSettings().Paused {
		return nil, errors.New("checks are paused in Settings")
	}
	if b.prChecks.LowDisk() {
		return nil, fmt.Errorf("the server has less than %d GB of free disk space, so no check starts", b.cfg.ChecksSettings().MinFreeGB)
	}
	if strings.EqualFold(want, "all") {
		want = ""
	}
	type ready struct {
		repo    sessionstore.SessionRepo
		run     checks.Run
		specs   []checks.Spec
		changed []string
	}
	var list []ready
	var known []string
	for _, r := range repos {
		sha, err := gitworktree.Snapshot(ctx, r.Cwd)
		if err != nil {
			log.Printf("warn: checks: snapshot thread=%s: %v", threadID, err)
			return nil, errors.New("could not take a copy of the session's files")
		}
		specs, err := checks.Load(ctx, r.Cwd, sha)
		if err != nil {
			return nil, err
		}
		x := ready{repo: r, run: checks.Run{
			PR: checks.PR{Project: e.Project, Repo: r.Name}, Session: threadID, Title: truncateRunes(strings.TrimSpace(e.Goal), 200),
			Branch: r.Branch, SHA: sha, By: by,
		}}
		if slug, ok := gitworktree.OriginSlug(ctx, r.Cwd); ok {
			x.run.Owner, x.run.Repo, _ = strings.Cut(slug, "/")
			if fromFork(ctx, e, r.Cwd, x.run.Owner, x.run.Repo) {
				return nil, errors.New("this session works on a pull request from a fork, and those never run here")
			}
		}
		// Without a base, or a change, there is nothing to choose by, so all run.
		x.changed = []string{checks.Path}
		if base, err := detectBaseRef(ctx, r.Cwd, b.cfg.ProjectPrimaryBranch(e.Project)); err == nil {
			x.run.Base = strings.TrimPrefix(base, "origin/")
			if files, err := gitworktree.FilesBetween(ctx, r.Cwd, base, sha); err == nil && len(files) > 0 {
				x.changed = files
				x.run.OwnFile = slices.Contains(files, checks.Path)
			}
		}
		for _, s := range specs {
			name := s.Name
			if len(repos) > 1 {
				name = r.Name + "/" + s.Name
			}
			known = append(known, name)
			if want == "" || strings.EqualFold(want, name) || strings.EqualFold(want, s.Name) {
				x.specs = append(x.specs, s)
			}
		}
		if want != "" {
			x.changed = []string{checks.Path} // the one that was asked for runs
		}
		if len(x.specs) > 0 {
			list = append(list, x)
		}
	}
	if len(list) == 0 {
		return nil, noSuchCheck(want, known)
	}
	var out []sessionRun
	for _, x := range list {
		run, work, err := b.prChecks.Start(b.bgContext(), x.run, cmp.Or(x.repo.MainCwd, x.repo.Cwd), x.specs, x.changed)
		if err != nil {
			return nil, err
		}
		s := sessionRun{run: run, work: work}
		if len(repos) > 1 {
			s.repo = x.repo.Name
		}
		out = append(out, s)
	}
	return out, nil
}

// verifyOfRuns runs them, and gives the result in the form of the settings' commands.
func (b *Bot) verifyOfRuns(runs []sessionRun) preparedVerify {
	v := preparedVerify{names: []string{}, runID: runs[0].run.ID}
	name := func(s sessionRun, c checks.Check) string {
		if s.repo != "" {
			return s.repo + "/" + c.Name
		}
		return c.Name
	}
	for _, s := range runs {
		for _, c := range s.run.Checks {
			if c.Status != checks.Skipped {
				v.names = append(v.names, name(s, c))
			}
		}
	}
	v.run = func() []verifyResult {
		var wg sync.WaitGroup
		for _, s := range runs {
			wg.Go(s.work)
		}
		wg.Wait()
		var out []verifyResult
		for _, s := range runs {
			r, err := b.prChecks.Store().Get(s.run.ID)
			if err != nil {
				continue
			}
			for _, c := range r.Checks {
				if c.Status == checks.Skipped {
					continue
				}
				res := verifyResult{Name: name(s, c), Command: c.Run, OK: c.Status == checks.Passed, ExitCode: c.ExitCode, Err: audit.ScrubPaths(c.Error)}
				if !c.StartedAt.IsZero() {
					res.Elapsed = c.EndedAt.Sub(c.StartedAt)
				}
				if !res.OK {
					if c.Status != checks.Failed {
						res.Err, res.ExitCode = "stopped", -1
					}
					if text, _, err := b.prChecks.Store().ReadLog(r.ID, c.Name, maxVerifyLogBytes); err == nil {
						res.Log = strings.ToValidUTF8(string(text), "")
					}
				}
				out = append(out, res)
			}
		}
		if len(out) == 0 {
			out = []verifyResult{{Name: "checks", OK: true, Log: "This change needs none of the checks."}}
		}
		return out
	}
	return v
}

// ChecksFile is what a repository's main branch says about its checks.
type ChecksFile struct {
	Repo  string
	Specs []checks.Spec
	// Error is why the file cannot be used. Without one and without Specs there is none.
	Error string
}

// checksRepos are the checkouts of a project, by folder name.
func (b *Bot) checksRepos(project string) []string {
	root, ok := b.cfg.ProjectPath(project)
	if !ok {
		return nil
	}
	if gitworktree.IsRepo(root) {
		return []string{root}
	}
	return config.ProjectCheckouts(root)
}

// ChecksFiles reads the checks file of each repository of a project, from its main
// branch as the last fetch saw it.
func (b *Bot) ChecksFiles(ctx context.Context, project string) []ChecksFile {
	out := []ChecksFile{}
	for _, dir := range b.checksRepos(project) {
		f := ChecksFile{Repo: filepath.Base(dir)}
		ref := gitworktree.PrimaryStartRef(ctx, dir, b.cfg.ProjectPrimaryBranch(project))
		specs, err := checks.Load(ctx, dir, ref)
		if err != nil {
			f.Error = truncateRunes(audit.ScrubPaths(err.Error()), 500)
		}
		f.Specs = specs
		out = append(out, f)
	}
	return out
}

// StartChecksFile starts a session that writes the checks file of a repository.
func (b *Bot) StartChecksFile(project, repo, model string, actor Actor) (FixStartResult, error) {
	dirs := b.checksRepos(project)
	i := slices.IndexFunc(dirs, func(d string) bool { return filepath.Base(d) == repo })
	if i < 0 {
		return FixStartResult{}, errors.New("the project has no such repository")
	}
	var cmds []string
	for _, c := range b.cfg.ProjectVerifyCommands(project) {
		cmds = append(cmds, c.Name+": "+c.Command)
	}
	name := ""
	if len(dirs) > 1 {
		name = repo
	}
	return b.StartWebTask(StartWebTaskOpts{
		Project: project, Prompt: checks.FilePrompt(name, cmds), Title: "Write " + checks.Path, Mode: ModeFix, Model: model, Actor: actor, WebNative: true,
	})
}
