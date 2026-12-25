package web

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
	"time"

	"github.com/acoshift/grokwork/internal/audit"
	"github.com/acoshift/grokwork/internal/config"
	"github.com/acoshift/grokwork/internal/gitworktree"
)

const (
	cloneTimeout = 10 * time.Minute
	// maxClones bounds the clones that run at once on the host.
	maxClones = 2
	// maxProjectRepos is one until a session can work in several repositories
	// without sharing their checkouts.
	maxProjectRepos = 1
)

const (
	repoStateReady   = "ready"
	repoStateCloning = "cloning"
	repoStateFailed  = "failed"
)

// repoJob is a repository that is being cloned into a project, or could not be.
// Jobs live in memory: a restart drops the clone, and the repository is added again.
type repoJob struct {
	Name   string
	Remote gitworktree.CloneRemote
	Branch string
	Failed bool
	Error  string
}

type repoJobs struct {
	mu   sync.Mutex
	jobs map[string]map[string]*repoJob // project folder → repository folder
	// rev moves when a job ends, so open pages read the settings again.
	rev  int
	sem  chan struct{}
	ctx  context.Context
	stop context.CancelFunc
	wg   sync.WaitGroup
}

func newRepoJobs() *repoJobs {
	ctx, stop := context.WithCancel(context.Background())
	return &repoJobs{jobs: map[string]map[string]*repoJob{}, sem: make(chan struct{}, maxClones), ctx: ctx, stop: stop}
}

func (j *repoJobs) list(root string) []repoJob {
	j.mu.Lock()
	defer j.mu.Unlock()
	var out []repoJob
	for _, job := range j.jobs[root] {
		out = append(out, *job)
	}
	slices.SortFunc(out, func(a, b repoJob) int { return cmp.Compare(a.Name, b.Name) })
	return out
}

func (j *repoJobs) fingerprint() string {
	j.mu.Lock()
	defer j.mu.Unlock()
	running := 0
	for _, m := range j.jobs {
		running += len(m)
	}
	return fmt.Sprintf("repos|%d|%d", j.rev, running)
}

func (j *repoJobs) end(root, name string, err error) {
	j.mu.Lock()
	defer j.mu.Unlock()
	j.rev++
	job := j.jobs[root][name]
	if job == nil {
		return
	}
	if err != nil {
		job.Failed, job.Error = true, err.Error()
		return
	}
	delete(j.jobs[root], name)
}

// sweepIncoming removes clones that a restart cut off. The list is read before
// this process can start one of its own.
func sweepIncoming(reposRoot string) {
	incoming := filepath.Join(reposRoot, ".incoming")
	entries, err := os.ReadDir(incoming)
	if err != nil || len(entries) == 0 {
		return
	}
	go func() {
		for _, e := range entries {
			removeCloneDir(incoming, filepath.Join(incoming, e.Name()))
		}
	}()
}

// createProject makes a project's folder and registers it. A remote is cloned
// in the background, since a clone can outlast the request that asked for it.
func (s *Server) createProject(p userMCPPrincipal, name, remote, branch string) error {
	name = strings.TrimSpace(name)
	detail := map[string]any{"name": name, "via": "create"}
	var parsed gitworktree.CloneRemote
	err := func() error {
		if err := validCloneProjectName(name); err != nil {
			return err
		}
		if strings.TrimSpace(remote) != "" {
			var err error
			if parsed, err = gitworktree.ParseCloneRemote(remote); err != nil {
				return err
			}
			detail["remote"] = parsed.AuditLabel()
			if _, err := repoFolderName(parsed); err != nil {
				return err
			}
		}
		s.projectCreateMu.Lock()
		defer s.projectCreateMu.Unlock()
		if _, ok := s.cfg.ProjectRoot(name); ok {
			return fmt.Errorf("project %q already exists", name)
		}
		root, err := s.newProjectFolder(name)
		if err != nil {
			return err
		}
		if err := s.cfg.AddProject(name, root); err != nil {
			// Only when it is still empty, which os.Remove checks by itself.
			_ = os.Remove(root)
			return err
		}
		return nil
	}()
	s.auditUserP(p, audit.ActionConfigAddProject, err, detail)
	if err != nil || parsed.Spec == "" {
		return err
	}
	return s.addProjectRepo(p, name, remote, branch)
}

// newProjectFolder makes an empty folder for a project. A removed project's
// folder stays on the host, so its name can be taken: the next free one is used.
func (s *Server) newProjectFolder(name string) (string, error) {
	root, err := resolveReposRoot(s.cfg.ReposRoot())
	if err != nil {
		return "", err
	}
	if inside, err := dirInside(s.cfg.WorktreesRoot(), filepath.Join(root, name)); err != nil {
		return "", err
	} else if inside {
		return "", errors.New("the folder for projects is inside the worktree folder")
	}
	for n := 1; n < 1000; n++ {
		dir := name
		if n > 1 {
			dir = fmt.Sprintf("%s-%d", name, n)
		}
		dest := filepath.Join(root, dir)
		err := os.Mkdir(dest, 0o755)
		if err == nil {
			return dest, nil
		}
		if !errors.Is(err, os.ErrExist) {
			return "", errors.New("could not make the project folder")
		}
	}
	return "", errors.New("could not find a free folder name")
}

// repoFolderName is the folder a repository gets in its project. The project
// folder skips hidden names, and GitHub allows a repository called ".github".
func repoFolderName(r gitworktree.CloneRemote) (string, error) {
	name := strings.TrimLeft(r.Segments[len(r.Segments)-1], ".-")
	if err := validCloneProjectName(name); err != nil {
		return "", errors.New("the repository’s name cannot be used as a folder")
	}
	return name, nil
}

func (s *Server) projectFolder(project string) (string, error) {
	if _, ok := s.cfg.ProjectRoot(project); !ok {
		return "", errUserMCPNotFound
	}
	root, ok := s.cfg.ProjectFolder(project)
	if !ok || !s.cfg.ProjectManaged(project) {
		return "", errors.New("repositories can only be changed in a project folder made by Grok Work: create a new project instead")
	}
	return root, nil
}

// addProjectRepo starts cloning a repository into a project. Adding one that
// failed before tries it again.
func (s *Server) addProjectRepo(p userMCPPrincipal, project, remote, branch string) error {
	project = strings.TrimSpace(project)
	detail := map[string]any{"name": project}
	fail := func(err error) error {
		s.auditUserP(p, audit.ActionConfigAddProjectRepo, err, detail)
		return err
	}
	root, err := s.projectFolder(project)
	if err != nil {
		return fail(err)
	}
	parsed, err := gitworktree.ParseCloneRemote(remote)
	if err != nil {
		return fail(err)
	}
	detail["remote"] = parsed.AuditLabel()
	name, err := repoFolderName(parsed)
	if err != nil {
		return fail(err)
	}
	checkouts := config.ProjectCheckouts(root)
	for _, dir := range checkouts {
		if origin, err := gitworktree.OriginURL(s.repoJobs.ctx, dir); err == nil && gitworktree.OriginMatches(parsed, origin) == nil {
			return fail(errors.New("this repository is already in the project"))
		}
	}

	s.repoJobs.mu.Lock()
	active := len(checkouts)
	for _, job := range s.repoJobs.jobs[root] {
		if !job.Failed {
			active++
			if strings.EqualFold(job.Name, name) {
				s.repoJobs.mu.Unlock()
				return fail(errors.New("this repository is already being cloned"))
			}
		}
	}
	if active >= maxProjectRepos {
		s.repoJobs.mu.Unlock()
		return fail(errors.New("this project already has a repository"))
	}
	if _, err := os.Lstat(filepath.Join(root, name)); err == nil {
		s.repoJobs.mu.Unlock()
		return fail(fmt.Errorf("the project folder already has %q", name))
	}
	if s.repoJobs.jobs[root] == nil {
		s.repoJobs.jobs[root] = map[string]*repoJob{}
	}
	s.repoJobs.jobs[root][name] = &repoJob{Name: name, Remote: parsed, Branch: strings.TrimSpace(branch)}
	s.repoJobs.mu.Unlock()

	s.repoJobs.wg.Go(func() {
		err := s.cloneProjectRepo(project, root, name, parsed, branch)
		if err != nil {
			err = errors.New(cmp.Or(gitworktree.ScrubCloneText(err.Error()), "could not clone the repository"))
			log.Printf("error: clone project=%s repo=%s: %v", project, name, err)
		}
		s.repoJobs.end(root, name, err)
		s.auditUserP(p, audit.ActionConfigAddProjectRepo, err, detail)
	})
	return nil
}

func (s *Server) cloneProjectRepo(project, root, name string, remote gitworktree.CloneRemote, branch string) error {
	select {
	case s.repoJobs.sem <- struct{}{}:
		defer func() { <-s.repoJobs.sem }()
	case <-s.repoJobs.ctx.Done():
		return errors.New("the server is stopping")
	}
	// Beside the project folder, so agents never see half a repository and the
	// last step is a rename on one disk.
	incoming := filepath.Join(filepath.Dir(root), ".incoming")
	if err := os.MkdirAll(incoming, 0o755); err != nil {
		return errors.New("could not make a folder for the clone")
	}
	temp, err := os.MkdirTemp(incoming, "c-")
	if err != nil {
		return errors.New("could not make a folder for the clone")
	}
	defer removeCloneDir(incoming, temp)
	clone := s.cloneRepo
	if clone == nil {
		clone = gitworktree.CloneAt
	}
	ctx, cancel := context.WithTimeout(s.repoJobs.ctx, cloneTimeout)
	defer cancel()
	if err := clone(ctx, remote.Spec, temp, strings.TrimSpace(branch)); err != nil {
		if ctx.Err() == context.DeadlineExceeded {
			return fmt.Errorf("the clone took longer than %s", cloneTimeout)
		}
		return errors.New(strings.ReplaceAll(err.Error(), temp, name))
	}
	if st, err := os.Lstat(temp); err != nil || !st.IsDir() || !gitworktree.IsRepo(temp) {
		return errors.New("the clone did not produce a repository")
	}
	// The project can be removed while the clone runs.
	if now, ok := s.cfg.ProjectFolder(project); !ok || now != root {
		return errors.New("the project was removed")
	}
	dest := filepath.Join(root, name)
	if _, err := os.Lstat(dest); err == nil {
		return fmt.Errorf("the project folder already has %q", name)
	}
	if err := os.Rename(temp, dest); err != nil {
		return errors.New("could not move the clone into the project")
	}
	slug, _ := config.ParseGitHubRemoteURL("https://github.com/" + strings.Join(remote.Segments, "/"))
	if remote.Host != "" && !strings.EqualFold(strings.TrimPrefix(remote.Host, "www."), "github.com") {
		slug = config.GitHubRepoRef{}
	}
	return s.cfg.ProjectRepoAdded(project, slug)
}

// projectReposJSON lists a project's repositories with the ones on their way.
func (s *Server) projectReposJSON(ctx context.Context, project string) []map[string]any {
	root, ok := s.cfg.ProjectFolder(project)
	if !ok || !s.cfg.ProjectManaged(project) {
		return nil
	}
	out := []map[string]any{}
	for _, dir := range config.ProjectCheckouts(root) {
		row := map[string]any{"name": filepath.Base(dir), "state": repoStateReady}
		if origin, err := gitworktree.OriginURL(ctx, dir); err == nil {
			if r, err := gitworktree.ParseCloneRemote(origin); err == nil {
				row["remote"] = r.AuditLabel()
			}
		}
		out = append(out, row)
	}
	for _, job := range s.repoJobs.list(root) {
		row := map[string]any{"name": job.Name, "state": repoStateCloning, "remote": job.Remote.AuditLabel(), "spec": job.Remote.Spec, "branch": job.Branch}
		if job.Failed {
			row["state"], row["error"] = repoStateFailed, job.Error
		}
		out = append(out, row)
	}
	return out
}

// removeProjectRepo takes a repository out of a project. Its folder is moved
// away and never deleted: it may hold commits that are nowhere else.
func (s *Server) removeProjectRepo(p userMCPPrincipal, project, name string) error {
	project, name = strings.TrimSpace(project), strings.TrimSpace(name)
	err := s.doRemoveProjectRepo(project, name)
	s.auditUserP(p, audit.ActionConfigRemoveProjectRepo, err, map[string]any{"name": project, "repo": name})
	return err
}

func (s *Server) doRemoveProjectRepo(project, name string) error {
	root, err := s.projectFolder(project)
	if err != nil {
		return err
	}
	s.repoJobs.mu.Lock()
	job := s.repoJobs.jobs[root][name]
	if job != nil && job.Failed {
		delete(s.repoJobs.jobs[root], name)
		s.repoJobs.rev++
		s.repoJobs.mu.Unlock()
		return nil
	}
	s.repoJobs.mu.Unlock()
	if job != nil {
		return errors.New("wait until the clone ends")
	}
	dir := filepath.Join(root, name)
	if !slices.Contains(config.ProjectCheckouts(root), dir) {
		return errUserMCPNotFound
	}
	ctx, cancel := context.WithTimeout(s.repoJobs.ctx, time.Minute)
	defer cancel()
	n, err := gitworktree.LinkedWorktrees(ctx, dir)
	if err != nil {
		return errors.New("could not check the repository’s worktrees")
	}
	if n > 0 {
		return fmt.Errorf("%d of its worktrees are in use: finish those sessions or remove their worktrees first", n)
	}
	removed := filepath.Join(filepath.Dir(root), ".removed")
	if err := os.MkdirAll(removed, 0o755); err != nil {
		return errors.New("could not move the repository away")
	}
	dest := filepath.Join(removed, fmt.Sprintf("%s-%s-%s", filepath.Base(root), name, time.Now().UTC().Format("20060102-150405.000")))
	origin, _ := gitworktree.OriginURL(ctx, dir)
	if err := os.Rename(dir, dest); err != nil {
		return errors.New("could not move the repository away")
	}
	slug, _ := config.ParseGitHubRemoteURL(origin)
	s.repoJobs.mu.Lock()
	s.repoJobs.rev++
	s.repoJobs.mu.Unlock()
	return s.cfg.ProjectRepoRemoved(project, slug)
}
