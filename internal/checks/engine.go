package checks

import (
	"cmp"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/acoshift/grokwork/internal/deploy"
	"github.com/acoshift/grokwork/internal/gitworktree"
)

// Limits are what checks may use of this machine. They are read again all the time.
type Limits struct {
	// Parallel is how many checks run at once. 0 starts none.
	Parallel int
	// CPUs are shared by the checks that run.
	CPUs int
	// CacheBytes is how large the caches may grow.
	CacheBytes int64
	// MinFreeBytes is the disk space that must be free, or no check starts.
	MinFreeBytes int64
}

// Engine runs checks.
type Engine struct {
	store  *Store
	work   string
	cache  string
	limits func() Limits
	slots  *slots
	// tempPrefix marks the temporary folders of this engine, in the system's own. A path
	// in the data folder is too long for the sockets that tests open.
	tempPrefix string

	// gitMu is held while a worktree is added or removed.
	gitMu sync.Mutex
	// cacheMu is held for reading by each check, and for writing while caches shrink.
	cacheMu  sync.RWMutex
	shrunkAt time.Time

	mu      sync.Mutex
	cancels map[string]context.CancelCauseFunc

	free func(dir string) (int64, error)

	onChange func()
	secrets  func(project string) Secrets
}

// Secrets are environment variables for the checks of a project. Their values are taken
// out of the logs.
type Secrets struct {
	// Rev differs after every change.
	Rev    int
	Env    []string // NAME=value
	Values []string
}

// SetSecrets says where they come from. Set it before the first Start.
func (e *Engine) SetSecrets(fn func(project string) Secrets) { e.secrets = fn }

func (e *Engine) secretsOf(project string) Secrets {
	if e.secrets == nil {
		return Secrets{}
	}
	return e.secrets(project)
}

// OnChange has fn called when a run starts or ends, or a check of it ends. It must
// return at once. Set it before the first Start.
func (e *Engine) OnChange(fn func()) { e.onChange = fn }

func (e *Engine) changed() {
	if e.onChange != nil {
		e.onChange()
	}
}

// New opens dataDir/checks.
func New(dataDir string, limits func() Limits) (*Engine, error) {
	// A check gets some of these paths, and does not run in this folder.
	root, err := filepath.Abs(filepath.Join(dataDir, "checks"))
	if err != nil {
		return nil, err
	}
	store, err := newStore(filepath.Join(root, "runs"))
	if err != nil {
		return nil, err
	}
	e := &Engine{
		store: store, work: filepath.Join(root, "work"), cache: filepath.Join(root, "cache"),
		limits: limits, cancels: map[string]context.CancelCauseFunc{}, free: freeDisk,
		// Another grokwork on this machine must not take them for its own leftovers.
		tempPrefix: fmt.Sprintf("gwcheck-%x-", sha256.Sum256([]byte(root)))[:16],
	}
	e.slots = &slots{limit: func() int {
		if e.LowDisk() {
			return 0
		}
		return e.limits().Parallel
	}}
	return e, nil
}

// Store has the runs and their logs.
func (e *Engine) Store() *Store {
	if e == nil {
		return nil
	}
	return e.store
}

// LowDisk reports whether too little disk space is free to start a check.
func (e *Engine) LowDisk() bool {
	free, err := e.free(e.store.dir)
	return err == nil && free < e.limits().MinFreeBytes
}

// Recover cleans up after a process that ended with checks running. Call it once,
// before the first Start.
func (e *Engine) Recover() {
	for _, r := range e.store.List(func(r Run) bool { return !r.Status.Ended() }) {
		if _, err := e.store.update(r.ID, func(r *Run) { r.end(Interrupted, "a restart cut it off") }); err != nil {
			log.Printf("warn: checks: recover %s: %v", r.ID, err)
		}
	}
	// Nothing else is ever in here, and no check runs now.
	if err := removeAll(e.work); err != nil {
		log.Printf("warn: checks: clean up the work folder: %v", err)
	}
	left, _ := filepath.Glob(filepath.Join(os.TempDir(), e.tempPrefix+"*"))
	for _, dir := range left {
		if err := removeAll(dir); err != nil {
			log.Printf("warn: checks: clean up a temporary folder: %v", err)
		}
	}
	e.store.prune(time.Now())
}

// end stops everything in r that has not ended.
func (r *Run) end(s Status, note string) {
	now := time.Now().UTC()
	for i := range r.Checks {
		if c := &r.Checks[i]; !c.Status.Ended() {
			c.Status = s
			if !c.StartedAt.IsZero() {
				c.EndedAt = now
			}
		}
	}
	r.Status, r.Note, r.EndedAt = s, note, now
}

// Record keeps a run that has nothing to do, so that its commit is not looked at again.
func (e *Engine) Record(r Run) error {
	r.ID, r.QueuedAt = newRunID(), time.Now().UTC()
	r.EndedAt = r.QueuedAt
	e.stopOlder(r)
	defer e.changed()
	return e.store.add(r)
}

var (
	errReplaced = errors.New("a newer commit replaced it")
	errStopped  = errors.New("somebody stopped it")
)

// Start runs the checks that the changed files need, from the commit r.SHA of the
// repository at repo. Older runs of the pull request are stopped. The returned function
// does the work and returns when all is over.
func (e *Engine) Start(ctx context.Context, r Run, repo string, specs []Spec, changed []string) (Run, func(), error) {
	r.ID, r.QueuedAt, r.Status = newRunID(), time.Now().UTC(), Queued
	r.Checks, r.SecretsRev = nil, e.secretsOf(r.Project).Rev
	for _, s := range specs {
		c := Check{Name: s.Name, Dir: s.Dir, Run: s.Run, TimeoutMs: int(s.timeout / time.Millisecond), Status: Queued}
		if !s.Wants(changed) {
			c.Status = Skipped
		}
		r.Checks = append(r.Checks, c)
	}
	if r.Reuse {
		e.reuse(ctx, &r, repo, specs)
	}
	e.stopOlder(r)
	if err := e.store.add(r); err != nil {
		return Run{}, nil, err
	}
	e.changed()
	ctx, cancel := context.WithCancelCause(ctx)
	e.mu.Lock()
	e.cancels[r.ID] = cancel
	e.mu.Unlock()
	return r, func() {
		defer func() {
			e.mu.Lock()
			delete(e.cancels, r.ID)
			e.mu.Unlock()
			cancel(nil)
		}()
		e.run(ctx, r, repo)
	}, nil
}

// reuseFor limits how old a result may be: what a check downloads can change too.
const reuseFor = 24 * time.Hour

// usesCommitRe finds scripts whose result can differ between two commits with the same
// files.
var usesCommitRe = regexp.MustCompile(`GW_(SHA|BRANCH|BASE|PR)\b|\bgit\b`)

// reuseLook is how many earlier runs are compared.
const reuseLook = 30

// reuse takes over what passed with the same script and the same secrets when no file has
// changed since that the check depends on: none at all, or none that its paths name. A
// failure runs again, since it may have been bad luck.
func (e *Engine) reuse(ctx context.Context, r *Run, repo string, specs []Spec) {
	if r.Tree == "" {
		return
	}
	earlier := e.store.List(func(x Run) bool {
		return x.Tree != "" && x.Project == r.Project && x.SecretsRev == r.SecretsRev && strings.EqualFold(x.Owner, r.Owner) && strings.EqualFold(x.Repo, r.Repo) &&
			r.QueuedAt.Sub(x.QueuedAt) < reuseFor
	})
	earlier = earlier[:min(len(earlier), reuseLook)]
	differ := map[string][]string{}
	same := func(x Run, s Spec) bool {
		if x.Tree == r.Tree {
			return true
		}
		if len(s.globs) == 0 {
			return false
		}
		files, ok := differ[x.Tree]
		if !ok {
			var err error
			if files, err = gitworktree.FilesDiffering(ctx, repo, x.Tree, r.Tree); err != nil {
				files = []string{Path} // git has removed that tree, so nothing is known
			}
			differ[x.Tree] = files
		}
		return !s.Wants(files)
	}
	for i := range r.Checks {
		c := &r.Checks[i]
		if c.Status != Queued || usesCommitRe.MatchString(c.Run) {
			continue
		}
		for _, x := range earlier {
			j := slices.IndexFunc(x.Checks, func(old Check) bool {
				return old.Status == Passed && old.Name == c.Name && old.Dir == c.Dir && old.Run == c.Run && r.QueuedAt.Sub(old.EndedAt) < reuseFor
			})
			if j >= 0 && same(x, specs[i]) {
				*c = x.Checks[j]
				c.From = cmp.Or(c.From, x.ID)
				break
			}
		}
	}
}

// CleanLog takes the check's own checkout out of the paths in a log, which leaves them
// as they are in the repository.
func (e *Engine) CleanLog(r Run, c Check, text string) string {
	return strings.ReplaceAll(text, filepath.Join(e.work, cmp.Or(c.From, r.ID), c.Name)+string(filepath.Separator), "")
}

func (e *Engine) stopOlder(r Run) {
	for _, old := range e.store.List(func(x Run) bool { return r.replaces(x) && !x.Status.Ended() }) {
		e.cancel(old.ID, errReplaced)
	}
}

func (e *Engine) cancel(id string, why error) bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	cancel, ok := e.cancels[id]
	if ok {
		cancel(why)
	}
	return ok
}

// Cancel stops a run.
func (e *Engine) Cancel(id string) error {
	r, err := e.store.Get(id)
	if err != nil {
		return err
	}
	if r.Status.Ended() || !e.cancel(id, errStopped) {
		return errors.New("these checks have ended already")
	}
	return nil
}

func (e *Engine) run(ctx context.Context, r Run, repo string) {
	var wg sync.WaitGroup
	for _, c := range r.Checks {
		if c.Status == Queued {
			wg.Go(func() { e.check(ctx, r, c, repo) })
		}
	}
	wg.Wait()
	got, err := e.store.update(r.ID, func(r *Run) {
		if ctx.Err() != nil {
			switch why := context.Cause(ctx); {
			case errors.Is(why, errReplaced), errors.Is(why, errStopped):
				r.end(Cancelled, why.Error())
			default:
				r.end(Interrupted, "a restart cut it off")
			}
			return
		}
		status := Passed
		if slices.ContainsFunc(r.Checks, func(c Check) bool { return c.Status != Passed && c.Status != Skipped }) {
			status = Failed
		}
		r.end(status, "")
	})
	if err != nil {
		log.Printf("error: checks: record the end of %s: %v", r.ID, err)
	}
	e.changed()
	if err := os.RemoveAll(filepath.Join(e.work, r.ID)); err != nil {
		log.Printf("warn: checks: remove the folder of %s: %v", r.ID, err)
	}
	log.Printf("checks: %s/%s#%d project=%s sha=%.7s run=%s %s in %s", r.Owner, r.Repo, r.Number, r.Project, r.SHA, r.ID, got.Status, got.EndedAt.Sub(r.QueuedAt).Round(time.Second))
	e.Tidy(time.Now())
}

func (e *Engine) check(ctx context.Context, r Run, c Check, repo string) {
	if !e.slots.take(ctx) {
		return
	}
	defer e.slots.give()
	e.cacheMu.RLock()
	defer e.cacheMu.RUnlock()
	set := func(fn func(*Check)) {
		if _, err := e.store.update(r.ID, func(r *Run) {
			if i := slices.IndexFunc(r.Checks, func(x Check) bool { return x.Name == c.Name }); i >= 0 {
				fn(&r.Checks[i])
			}
			if r.Status == Queued {
				r.Status, r.StartedAt = Running, time.Now().UTC()
			}
		}); err != nil {
			log.Printf("error: checks: record %s of %s: %v", c.Name, r.ID, err)
		}
	}
	set(func(c *Check) { c.Status, c.StartedAt = Running, time.Now().UTC() })
	res, err := e.exec(ctx, r, c, repo)
	if ctx.Err() != nil {
		return // run says how it ended
	}
	set(func(c *Check) {
		c.EndedAt, c.ExitCode, c.Error, c.LogCut = time.Now().UTC(), res.ExitCode, res.Err, res.LogTrunc
		switch {
		case err != nil:
			c.Status, c.Error = Failed, err.Error()
		case res.OK():
			c.Status = Passed
		default:
			c.Status = Failed
		}
	})
	e.changed()
}

// exec runs one check in a checkout of its own, as a new machine would. Nothing of it
// stays: no file, and no process that it started.
func (e *Engine) exec(ctx context.Context, r Run, c Check, repo string) (deploy.StepResult, error) {
	src := filepath.Join(e.work, r.ID, c.Name)
	tmp, err := os.MkdirTemp("", e.tempPrefix)
	if err != nil {
		return deploy.StepResult{}, errors.New("could not make a temporary folder")
	}
	defer func() {
		e.removeCheckout(repo, src)
		if err := removeAll(tmp); err != nil {
			log.Printf("warn: checks: remove a temporary folder of %s: %v", r.ID, err)
		}
	}()
	e.gitMu.Lock()
	err = gitworktree.AddDetached(ctx, repo, src, cmp.Or(r.Commit, r.SHA))
	e.gitMu.Unlock()
	if err != nil {
		log.Printf("warn: checks: checkout for %s: %v", r.ID, err)
		return deploy.StepResult{}, errors.New("could not check out the commit")
	}
	dir, err := deploy.StepDir(src, c.Dir)
	if err != nil {
		return deploy.StepResult{}, fmt.Errorf("dir %q: %w", c.Dir, err)
	}
	if st, err := os.Stat(dir); err != nil || !st.IsDir() {
		return deploy.StepResult{}, fmt.Errorf("the repository has no folder %q", c.Dir)
	}
	logFile, err := e.store.createLog(r.ID, c.Name)
	if err != nil {
		return deploy.StepResult{}, errors.New("could not make the log file")
	}
	defer logFile.Close()
	pid := 0
	// Read now, so that nothing but the running check has them.
	secrets := e.secretsOf(r.Project)
	res := deploy.RunStep(ctx, deploy.StepSpec{
		Name: c.Name, Dir: dir, Env: append(e.env(r, c, tmp), secrets.Env...), TimeoutMs: c.TimeoutMs,
		// People work on this machine too.
		Command: "renice -n 10 $$ >/dev/null 2>&1\nset -e\n" + c.Run,
	}, logFile, secrets.Values, func(p int) { pid = p })
	// What the script left running in the background would go on for ever.
	deploy.KillGroup(pid)
	return res, nil
}

func (e *Engine) removeCheckout(repo, src string) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	e.gitMu.Lock()
	defer e.gitMu.Unlock()
	if err := gitworktree.Remove(ctx, repo, src, ""); err != nil {
		log.Printf("warn: checks: remove a checkout: %v", err)
	}
	if err := removeAll(src); err != nil {
		log.Printf("warn: checks: remove a checkout: %v", err)
	}
}

// removeAll also removes folders without write permission, which the Go module cache
// has.
func removeAll(dir string) error {
	if err := os.RemoveAll(dir); err == nil {
		return nil
	}
	_ = filepath.WalkDir(dir, func(p string, d os.DirEntry, err error) error {
		if d != nil && d.IsDir() {
			_ = os.Chmod(p, 0o700)
		}
		return nil
	})
	return os.RemoveAll(dir)
}

// hostEnv are the variables that a check gets from this process. Tokens and the SSH
// agent are not among them.
var hostEnv = []string{"PATH", "HOME", "USER", "LOGNAME", "SHELL", "LANG", "LC_ALL", "TZ"}

func (e *Engine) env(r Run, c Check, tmp string) []string {
	lim := e.limits()
	cpus := max(1, lim.CPUs/max(1, lim.Parallel))
	in := func(name string) string { return filepath.Join(e.cache, name) }
	env := map[string]string{
		"CI": "true", "TERM": "dumb", "GIT_TERMINAL_PROMPT": "0",
		"TMPDIR": tmp, "GOTMPDIR": tmp,
		"GOMAXPROCS": strconv.Itoa(cpus),

		"GOCACHE":               in("go-build"),
		"GOMODCACHE":            in("go-mod"),
		"GOLANGCI_LINT_CACHE":   in("golangci-lint"),
		"BUN_INSTALL_CACHE_DIR": in("bun"),
		"npm_config_cache":      in("npm"),
		"XDG_CACHE_HOME":        in("other"),

		"GW_PROJECT": r.Project, "GW_CHECK": c.Name, "GW_SHA": r.SHA, "GW_BRANCH": r.Branch, "GW_BASE": r.Base,
		"GW_PR": strconv.Itoa(r.Number), "GW_CPUS": strconv.Itoa(cpus),
	}
	for _, name := range hostEnv {
		if v, ok := os.LookupEnv(name); ok {
			env[name] = v
		}
	}
	out := make([]string, 0, len(env))
	for k, v := range env {
		out = append(out, k+"="+v)
	}
	slices.Sort(out)
	return out
}

// Tidy removes old runs, and makes the caches smaller when they are too large. That
// waits until no check runs, and happens at most once an hour.
func (e *Engine) Tidy(now time.Time) {
	e.store.prune(now)
	if !e.cacheMu.TryLock() {
		return
	}
	defer e.cacheMu.Unlock()
	if now.Sub(e.shrunkAt) < time.Hour && !e.LowDisk() {
		return
	}
	e.shrunkAt = now
	limit := e.limits().CacheBytes
	if e.LowDisk() {
		limit = 0
	}
	if freed := shrinkCache(e.cache, limit); freed > 0 {
		log.Printf("checks: removed %d MB from the caches", freed>>20)
	}
}

// slots limits how many checks run at once. The limit can change at any time.
type slots struct {
	limit func() int
	mu    sync.Mutex
	used  int
	freed chan struct{}
}

// slotsRetry is how soon a changed limit, or freed disk space, is seen.
const slotsRetry = 5 * time.Second

func (s *slots) take(ctx context.Context) bool {
	for ctx.Err() == nil {
		limit := s.limit()
		s.mu.Lock()
		if s.used < limit {
			s.used++
			s.mu.Unlock()
			return true
		}
		if s.freed == nil {
			s.freed = make(chan struct{})
		}
		freed := s.freed
		s.mu.Unlock()
		select {
		case <-ctx.Done():
		case <-freed:
		case <-time.After(slotsRetry):
		}
	}
	return false
}

func (s *slots) give() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.used--
	if s.freed != nil {
		close(s.freed)
		s.freed = nil
	}
}

// DefaultCPUs is half of the machine.
func DefaultCPUs() int { return max(1, runtime.NumCPU()/2) }

// Load reads the checks file of a commit. It returns nil, nil when there is none.
func Load(ctx context.Context, repo, sha string) ([]Spec, error) {
	raw, err := deploy.ReadRawManifestAt(ctx, nil, repo, sha, Path)
	if errors.Is(err, deploy.ErrNoManifest) {
		return nil, nil
	}
	if err != nil {
		return nil, errors.New(strings.TrimPrefix(err.Error(), "deploy: "))
	}
	return Parse([]byte(raw))
}
