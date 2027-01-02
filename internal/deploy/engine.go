package deploy

import (
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/acoshift/grokwork/internal/config"
	"github.com/acoshift/grokwork/internal/gitworktree"
)

// StopTimeout bounds how long shutdown waits for in-flight steps to end.
const StopTimeout = 10 * time.Second

// dedupeWindow suppresses a duplicate trigger of the same commit on the same
// lane. Keyed on the SHA alone, not the actor: the motivating case is two
// operators clicking the same prod cell within seconds of each other.
const dedupeWindow = 10 * time.Second

var (
	// ErrShuttingDown mirrors the bot's claim gate.
	ErrShuttingDown = errors.New("deploy: shutting down")
	// ErrNotEnabled reports deploys off for the project.
	ErrNotEnabled = errors.New("deploy: deploys are not enabled for this project")
	// ErrForbidden reports a failed capability gate.
	ErrForbidden = errors.New("deploy: you do not have permission to deploy to this environment")
)

// Actor identifies who triggered a deploy.
type Actor struct {
	ID   string
	Name string
}

// MaxQueuePerLane bounds pending deploys behind an active one, mirroring the
// bot's per-thread follow-up cap.
const MaxQueuePerLane = 5

// ErrQueueFull reports the per-lane pending cap.
var ErrQueueFull = errors.New("deploy: too many deploys are already queued for this service and environment")

// laneState is one service+environment's in-memory claim.
//
// queued holds runs waiting behind activeID, FIFO, or for a free slot on the
// host when nothing is active. Unlike the bot's social queue this never replaces
// an entry by author: two deploys of one service at different commits are not
// interchangeable.
type laneState struct {
	activeID string
	cancel   context.CancelFunc
	queued   []queuedRun
}

// queuedRun is a run that waits. seq orders runs across lanes, and repoPath is
// the checkout it deploys from.
type queuedRun struct {
	id       string
	repoPath string
	seq      uint64
}

// Engine owns deploy execution: policy, lane claims, and the run goroutines.
type Engine struct {
	cfg   *config.Config
	store *Store
	git   Runner
	root  string // deploys root (checkouts live under it)
	host  string

	notifier   Notifier
	onFinished func(Run)
	publicBase string

	mu    sync.Mutex
	lanes map[string]*laneState
	seq   uint64

	// batches has the runs of one TriggerAll that have not ended, by run id.
	batchMu sync.Mutex
	batches map[string]*batch

	// rev advances on every durable transition so the SSE fingerprint changes
	// even when a run starts and finishes inside one 2s tick — otherwise a
	// passive viewer's board never refreshes for that deploy.
	rev      atomic.Uint64
	stopping atomic.Bool
	wg       sync.WaitGroup
}

// NewEngine builds an Engine over dataDir.
func NewEngine(cfg *config.Config, dataDir string) (*Engine, error) {
	store, err := NewStore(dataDir)
	if err != nil {
		return nil, err
	}
	host, _ := os.Hostname()
	return &Engine{
		cfg:     cfg,
		store:   store,
		root:    filepath.Join(dataDir, "deploys"),
		host:    host,
		lanes:   map[string]*laneState{},
		batches: map[string]*batch{},
	}, nil
}

// Store exposes the run store for read surfaces.
func (e *Engine) Store() *Store { return e.store }

// Rev is the monotonic revision, for live fingerprints.
func (e *Engine) Rev() uint64 { return e.rev.Load() }

func (e *Engine) bump() { e.rev.Add(1) }

// SetGitRunner injects a git runner (tests).
func (e *Engine) SetGitRunner(r Runner) { e.git = r }

// TriggerRequest is one deploy request.
type TriggerRequest struct {
	Project string
	// Repo is the "owner/repo" slug, or empty for a single-checkout project.
	Repo     string
	RepoPath string // resolved local checkout
	Service  string
	Env      string
	Ref      string
	Actor    Actor
	Caps     config.Capabilities
	// RedeployOf, when set, replays that run's frozen steps at its SHA and
	// waives the ref check (see CheckRefAllowed).
	RedeployOf string
	// ExpectSHA is the commit the operator was shown when they decided.
	//
	// Required for a protected environment: the trigger fetches before
	// resolving, so between page load and click the ref can legitimately move,
	// and "I reviewed that exact commit" is the whole point of a gate. Ignored
	// for ungated environments, where deploying the current tip is the intent.
	ExpectSHA string
}

// admit checks that this actor may deploy to this environment at all.
func (e *Engine) admit(req TriggerRequest) (*config.DeployEnvConfig, error) {
	if e.stopping.Load() {
		return nil, ErrShuttingDown
	}
	if !e.cfg.ProjectDeployEnabled(req.Project) {
		return nil, ErrNotEnabled
	}
	envCfg, ok := e.cfg.ProjectDeployEnv(req.Project, req.Env)
	if !ok {
		return nil, fmt.Errorf("deploy: environment %q is not configured for %s", req.Env, req.Project)
	}
	if !CapabilityAllows(req.Caps, envCfg.RequireCapability) {
		return nil, ErrForbidden
	}
	return envCfg, nil
}

// Trigger validates and starts a deploy of one service, returning the created run.
func (e *Engine) Trigger(ctx context.Context, req TriggerRequest) (Run, error) {
	var runs []Run
	var err error
	if req.RedeployOf != "" {
		runs, err = e.redeploy(ctx, req)
	} else {
		runs, err = e.TriggerAll(ctx, req, []string{req.Service})
	}
	if err != nil {
		return Run{}, err
	}
	return runs[0], nil
}

// redeploy replays exactly what ran, at the same commit. Re-resolving the manifest
// would defeat the point: the branch may have moved on. It never fetches, because
// its SHA is pinned.
func (e *Engine) redeploy(ctx context.Context, req TriggerRequest) ([]Run, error) {
	envCfg, err := e.admit(req)
	if err != nil {
		return nil, err
	}
	src, ok, err := e.store.Get(req.RedeployOf)
	if err != nil || !ok {
		return nil, fmt.Errorf("deploy: cannot redeploy unknown run %q", req.RedeployOf)
	}
	waived := src.Lane() == LaneKey(req.Project, req.Repo, req.Service, req.Env) && src.Status == StatusSucceeded
	if !waived {
		if err := e.checkRef(ctx, req, src.Ref); err != nil {
			return nil, err
		}
	}
	steps := make([]ResolvedStep, 0, len(src.Steps))
	for _, s := range src.Steps {
		steps = append(steps, ResolvedStep{Name: s.Name, Command: s.Command, TimeoutMs: s.TimeoutMs})
	}
	run, err := e.newRun(req, envCfg, req.Service, src.Ref, src.SHA, src.serviceDir(), steps)
	if err != nil {
		return nil, err
	}
	run.RedeployOf = req.RedeployOf
	if waived {
		run.RefCheck = "waived_redeploy"
	}
	return e.submit([]Run{run}, req.RepoPath)
}

// TriggerAll deploys several services to one environment, all at the same commit.
// req.Service is ignored. The ref is resolved once, so a push in between cannot
// split the services over two commits, and nothing starts unless every service can
// be deployed. Runs already created are returned beside an error.
func (e *Engine) TriggerAll(ctx context.Context, req TriggerRequest, services []string) ([]Run, error) {
	envCfg, err := e.admit(req)
	if err != nil {
		return nil, err
	}
	if len(services) == 0 {
		return nil, errors.New("deploy: name at least one service")
	}

	// Fetch before resolving. PrimaryStartRef and a bare "main" both resolve
	// through remote-tracking refs, which only move on fetch — so without
	// this, "deploy main" deploys whatever the last background fetch saw.
	// That is stale by up to repoFetchIntervalMinutes, and unbounded when an
	// operator has set it to 0. Silent, and always wrong in the stale
	// direction, which is the worst shape for a deploy.
	//
	// A failure is logged and not fatal: a rollback during a GitHub outage
	// still needs to work, and the resolved SHA is recorded on the run
	// either way.
	g := e.cfg.ProjectGrokOriginSettings(req.Project)
	fetchOpts := gitworktree.FetchOpts{PreferGrokOrigin: g.Prefer, GrokOriginRepo: g.Repo}
	if err := gitworktree.FetchOriginOpts(ctx, req.RepoPath, fetchOpts); err != nil {
		log.Printf("warn: deploy fetch %s: %v", req.Project, err)
	} else {
		gitworktree.NoteFetched(req.RepoPath)
	}
	ref := strings.TrimSpace(req.Ref)
	if ref == "" {
		ref = gitworktree.PrimaryStartRef(ctx, req.RepoPath, e.cfg.ProjectPrimaryBranch(req.Project))
	}
	if err := e.checkRef(ctx, req, ref); err != nil {
		return nil, err
	}
	sha, err := gitworktree.ResolveRefSHA(ctx, req.RepoPath, ref)
	if err != nil {
		return nil, fmt.Errorf("deploy: cannot resolve %s: %w", ref, err)
	}
	if err := checkExpectedSHA(envCfg, ref, sha, req.ExpectSHA); err != nil {
		return nil, err
	}
	// The manifest is read straight from the commit — no checkout needed to
	// know what would run, so a rejected request costs nothing on disk.
	m, err := LoadAt(ctx, e.gitRunner(), req.RepoPath, sha, e.cfg.ProjectDeployManifestPath(req.Project))
	if err != nil {
		return nil, err
	}
	if !slices.Contains(m.Environments, req.Env) {
		return nil, fmt.Errorf("deploy: the manifest at %s does not declare environment %q", shortRev(sha), req.Env)
	}
	runs := make([]Run, 0, len(services))
	for _, service := range services {
		if slices.ContainsFunc(runs, func(r Run) bool { return r.Service == service }) {
			continue
		}
		steps, err := m.Resolve(service, req.Env)
		if err != nil {
			return nil, err
		}
		run, err := e.newRun(req, envCfg, service, ref, sha, m.Dir(service), steps)
		if err != nil {
			return nil, err
		}
		runs = append(runs, run)
	}
	return e.submit(runs, req.RepoPath)
}

// newRun builds the record of a run that has not started.
func (e *Engine) newRun(req TriggerRequest, envCfg *config.DeployEnvConfig, service, ref, sha, dir string, steps []ResolvedStep) (Run, error) {
	if len(steps) == 0 {
		return Run{}, fmt.Errorf("deploy: nothing to run for %s/%s", service, req.Env)
	}
	run := Run{
		ID:         NewRunID(),
		Project:    req.Project,
		Repo:       req.Repo,
		Service:    service,
		Env:        req.Env,
		Ref:        ref,
		SHA:        sha,
		ShortSHA:   shortSHAOf(sha),
		ServiceDir: dir,
		Status:     StatusPending,
		ActorID:    req.Actor.ID,
		ActorName:  req.Actor.Name,
		QueuedAt:   nowStamp(),
		Host:       e.host,
	}
	// Honour the environment's ceiling over whatever the manifest asked for.
	ceiling := envCfg.StepTimeoutMaxMsValue()
	for _, s := range steps {
		run.Steps = append(run.Steps, StepRecord{
			Name: s.Name, Command: s.Command, TimeoutMs: min(s.TimeoutMs, ceiling), Status: StatusPending,
		})
	}
	return run, nil
}

// submit queues runs and starts those that can start now. A run whose commit is
// already on its way in the same lane is answered with that one.
//
// The durable write happens inside the lock and before the run is in memory, so a
// failed write cannot leave the two disagreeing about what is queued.
func (e *Engine) submit(runs []Run, repoPath string) ([]Run, error) {
	out := slices.Clone(runs)
	e.recentDuplicates(out)

	e.mu.Lock()
	defer e.mu.Unlock()
	if e.stopping.Load() {
		return nil, ErrShuttingDown
	}
	for i, run := range runs {
		if st := e.lanes[run.Lane()]; out[i].ID == run.ID && st != nil && len(st.queued) >= MaxQueuePerLane {
			return nil, fmt.Errorf("%w (%s to %s)", ErrQueueFull, run.Service, run.Env)
		}
	}
	defer e.bump()
	created := make([]string, 0, len(runs))
	var err error
	for i, run := range runs {
		if out[i].ID != run.ID {
			continue
		}
		if err = e.store.Create(run); err != nil {
			out = slices.DeleteFunc(out[:i], func(r Run) bool { return !slices.Contains(created, r.ID) })
			break
		}
		st := e.lanes[run.Lane()]
		if st == nil {
			st = &laneState{}
			e.lanes[run.Lane()] = st
		}
		e.seq++
		st.queued = append(st.queued, queuedRun{id: run.ID, repoPath: repoPath, seq: e.seq})
		created = append(created, run.ID)
	}
	e.trackBatch(created)
	e.dispatchLocked()
	return out, err
}

// dispatchLocked starts waiting runs, oldest first, while the host has room. A run
// waits while its own lane is busy, and over the host's cap it waits too: a release
// of ten services must not be refused at the fifth. e.mu is held.
func (e *Engine) dispatchLocked() {
	if e.stopping.Load() {
		return
	}
	running := 0
	for _, st := range e.lanes {
		if st.activeID != "" {
			running++
		}
	}
	for limit := e.cfg.MaxConcurrentDeploysValue(); running < limit; {
		lane := ""
		for key, st := range e.lanes {
			if st.activeID == "" && len(st.queued) > 0 &&
				(lane == "" || st.queued[0].seq < e.lanes[lane].queued[0].seq) {
				lane = key
			}
		}
		if lane == "" {
			return
		}
		st := e.lanes[lane]
		next := st.queued[0]
		st.queued = st.queued[1:]
		run, found, err := e.store.Get(next.id)
		if err != nil || !found || run.Status != StatusPending {
			// Cancel marks a run before it takes the lock, so it can arrive to
			// find the run gone from the queue. Ending it is then ours.
			e.endUnstarted(next.id)
			e.wg.Go(func() { e.settleBatch(next.id) })
			if len(st.queued) == 0 {
				delete(e.lanes, lane)
			}
			continue
		}
		ctx, cancel := context.WithCancel(context.Background())
		st.activeID, st.cancel = run.ID, cancel
		running++
		e.wg.Go(func() {
			defer cancel()
			e.execute(ctx, run, lane, next.repoPath)
		})
	}
}

// release frees a lane after its run and starts what waits.
func (e *Engine) release(lane, finishedID string) {
	e.mu.Lock()
	defer e.mu.Unlock()
	st, ok := e.lanes[lane]
	if !ok || st.activeID != finishedID {
		return
	}
	st.activeID, st.cancel = "", nil
	if len(st.queued) == 0 {
		delete(e.lanes, lane)
	}
	e.dispatchLocked()
	e.bump()
}

// endUnstarted ends the record of a run that was cancelled while it waited.
func (e *Engine) endUnstarted(runID string) {
	_ = e.store.Update(runID, func(r *Run) error {
		if r.Status.Terminal() {
			return ErrSkipUpdate
		}
		r.Status = StatusCancelled
		r.Error = "cancelled before it started"
		r.EndedAt = nowStamp()
		return nil
	})
}

// recentDuplicates replaces each run whose commit is already in flight on the same
// lane with that one.
func (e *Engine) recentDuplicates(runs []Run) {
	stored, err := e.store.List()
	if err != nil {
		return
	}
	cutoff := time.Now().UTC().Add(-dedupeWindow)
	for i, run := range runs {
		for _, r := range stored {
			if r.SHA == run.SHA && r.Lane() == run.Lane() && !r.Status.Terminal() && parseTime(r.QueuedAt).After(cutoff) {
				runs[i] = r
				break
			}
		}
	}
}

// checkRef enforces the per-environment ref allowlist. This is the control that
// stops someone pushing a branch that rewrites the pipeline and deploying it to
// production; the manifest limits only bound the blast radius.
func (e *Engine) checkRef(ctx context.Context, req TriggerRequest, ref string) error {
	envCfg, ok := e.cfg.ProjectDeployEnv(req.Project, req.Env)
	if !ok {
		return fmt.Errorf("deploy: environment %q is not configured", req.Env)
	}
	allowed := envCfg.AllowedRefs
	if len(allowed) == 0 {
		// Default: the project primary branch only.
		pref := ""
		if e.cfg != nil {
			pref = e.cfg.ProjectPrimaryBranch(req.Project)
		}
		primary, _, err := gitworktree.ResolvePrimaryBranch(ctx, req.RepoPath, pref)
		if err != nil || primary == "" {
			return fmt.Errorf("deploy: cannot determine the primary branch for %s", req.Project)
		}
		allowed = []string{primary, "origin/" + primary}
	}
	if RefAllowed(ref, allowed) {
		return nil
	}
	return fmt.Errorf("deploy: %q is not an allowed ref for %s (allowed: %s)", ref, req.Env, strings.Join(allowed, ", "))
}

// checkExpectedSHA enforces that a protected environment deploys the commit the
// operator actually reviewed.
//
// Fail-closed: a gated trigger with no expectation is refused rather than
// silently losing the protection, because the only caller that omits it is one
// that has not shown anyone a commit. Redeploys never reach here — their SHA is
// pinned, so there is nothing to drift.
func checkExpectedSHA(envCfg *config.DeployEnvConfig, ref, resolved, expect string) error {
	if envCfg == nil || strings.TrimSpace(envCfg.RequireCapability) == "" {
		return nil
	}
	expect = strings.TrimSpace(expect)
	if expect == "" {
		return fmt.Errorf("deploy: this environment requires the commit to be confirmed; reload the deploys page and try again")
	}
	if expect == resolved {
		return nil
	}
	return fmt.Errorf("deploy: %s moved from %s to %s since the page was loaded — reload to review the new commit",
		ref, shortSHAOf(expect), shortSHAOf(resolved))
}

// RefAllowed matches a ref against an allowlist, supporting a trailing "*".
func RefAllowed(ref string, allowed []string) bool {
	ref = strings.TrimSpace(ref)
	bare := strings.TrimPrefix(strings.TrimPrefix(ref, "refs/heads/"), "origin/")
	for _, pat := range allowed {
		pat = strings.TrimSpace(pat)
		if pat == "*" {
			return true
		}
		patBare := strings.TrimPrefix(strings.TrimPrefix(pat, "refs/heads/"), "origin/")
		if strings.HasSuffix(patBare, "*") {
			if strings.HasPrefix(bare, strings.TrimSuffix(patBare, "*")) {
				return true
			}
			continue
		}
		if bare == patBare {
			return true
		}
	}
	return false
}

// CapabilityAllows checks an actor against an environment's required capability.
// Empty means builder-class, matching every other money/risk gate in the product.
func CapabilityAllows(caps config.Capabilities, required string) bool {
	switch strings.TrimSpace(required) {
	case "":
		return caps.CanShip()
	case "approve":
		return caps.Approve
	case "adminProject":
		return caps.AdminProject
	case "safeOps":
		return caps.SafeOps
	case "merge":
		return caps.Merge
	}
	// An unknown requirement fails closed rather than silently degrading to the
	// builder gate.
	return false
}

// Cancel stops a running deploy.
func (e *Engine) Cancel(runID string) error {
	// Stamp the intent first, then cancel — the same ordering as the bot's
	// cancel, so a crash between the two still reads as "was being cancelled".
	err := e.store.Update(runID, func(r *Run) error {
		if r.Status.Terminal() {
			return ErrSkipUpdate
		}
		r.Status = StatusCancelling
		return nil
	})
	if err != nil {
		return err
	}
	e.mu.Lock()
	waiting := false
	for lane, st := range e.lanes {
		if st.activeID == runID && st.cancel != nil {
			st.cancel()
		}
		// A queued run has no goroutine to cancel: drop it from the lane and
		// mark it terminal, or it would later start something the operator
		// already stopped.
		if i := slices.IndexFunc(st.queued, func(q queuedRun) bool { return q.id == runID }); i >= 0 {
			waiting = true
			st.queued = slices.Delete(st.queued, i, i+1)
			if st.activeID == "" && len(st.queued) == 0 {
				delete(e.lanes, lane)
			}
			break
		}
	}
	e.mu.Unlock()
	if waiting {
		e.endUnstarted(runID)
		e.settleBatch(runID)
	}
	e.bump()
	return nil
}

// execute runs every step of a deploy, then cleans up.
func (e *Engine) execute(ctx context.Context, run Run, lane, repoPath string) {
	defer e.release(lane, run.ID)
	defer func() {
		if r := recover(); r != nil {
			log.Printf("error: panic in deploy %s: %v", run.ID, r)
			_ = e.store.Update(run.ID, func(rec *Run) error {
				rec.Status = StatusFailed
				rec.Error = fmt.Sprintf("internal error: %v", r)
				rec.EndedAt = nowStamp()
				return nil
			})
			e.settleBatch(run.ID)
			e.bump()
		}
	}()

	checkout := filepath.Join(e.root, "checkouts", sanitizeSegment(run.Project), run.ID)
	toolDir, toolErr := e.newToolDir(run.ID)
	// Context state first, exactly as in RunStep: a cancelled deploy kills
	// whatever git or shell command was in flight, and reporting that command's
	// failure would tell the operator the deploy broke when they stopped it.
	cleaned := false
	cleanup := func() {
		if !cleaned {
			cleaned = true
			e.cleanupCheckout(repoPath, checkout)
			if err := os.RemoveAll(toolDir); err != nil {
				log.Printf("warn: deploy tool settings remove %s: %v", toolDir, err)
			}
		}
	}
	// Cleanup runs before the terminal status is written, so a run is never
	// observable as finished while its checkout is still on disk.
	done := func(status Status, msg string) {
		cleanup()
		e.finishRun(run.ID, status, msg)
	}
	fail := func(msg string) {
		if ctx.Err() != nil {
			done(StatusCancelled, "cancelled")
			return
		}
		done(StatusFailed, msg)
	}

	_ = e.store.Update(run.ID, func(rec *Run) error {
		rec.Status = StatusRunning
		rec.StartedAt = nowStamp()
		rec.CheckoutPath = checkout
		return nil
	})
	e.bump()

	// Without its own settings a run would share the host's, so it does not start.
	if toolErr != nil {
		e.skipFrom(run.ID, 0)
		fail("tool settings: " + toolErr.Error())
		return
	}

	// A fresh detached checkout per run: the shared main checkout is routinely
	// dirty with other agents' edits, and a per-lane checkout reused across runs
	// would carry stale build output into a retry (AddDetached reuses a
	// matching-HEAD worktree with no cleanliness check).
	if err := gitworktree.AddDetached(ctx, repoPath, checkout, run.SHA); err != nil {
		e.skipFrom(run.ID, 0)
		fail("checkout " + shortRev(run.SHA) + ": " + err.Error())
		return
	}
	// Net for the panic path; the normal paths clean up via done/fail.
	defer cleanup()

	stepDir, err := StepDir(checkout, run.ServiceDir)
	if err != nil {
		e.skipFrom(run.ID, 0)
		fail(err.Error())
		return
	}

	envCfg, _ := e.cfg.ProjectDeployEnv(run.Project, run.Env)
	secrets := envCfg.SecretValues()
	envMap := map[string]string{}
	if envCfg != nil {
		envMap = envCfg.Env
	}

	for i := range run.Steps {
		step := run.Steps[i]
		_ = e.store.Update(run.ID, func(rec *Run) error {
			rec.CurrentStep = i
			rec.Steps[i].Status = StatusRunning
			rec.Steps[i].StartedAt = nowStamp()
			return nil
		})
		e.bump()

		logFile, err := e.store.CreateStepLog(run.ID, i, step.Name)
		if err != nil {
			fail("open step log: " + err.Error())
			return
		}
		vars := RunVars{
			Project: run.Project, Service: run.Service, Env: run.Env,
			Ref: run.Ref, SHA: run.SHA, RunID: run.ID, Step: step.Name, Actor: run.ActorName,
			ToolDir: toolDir, ExtraPath: e.cfg.DeployPathValue(),
		}
		res := RunStep(ctx, StepSpec{
			Name:      step.Name,
			Command:   step.Command,
			Dir:       stepDir,
			Env:       BuildEnv(vars, envMap),
			TimeoutMs: step.TimeoutMs,
		}, logFile, secrets, func(pid int) {
			_ = e.store.Update(run.ID, func(rec *Run) error { rec.PID = pid; return nil })
		})
		_ = logFile.Close()

		status := StatusSucceeded
		if !res.OK() {
			status = StatusFailed
		}
		_ = e.store.Update(run.ID, func(rec *Run) error {
			rec.PID = 0
			rec.Steps[i].Status = status
			rec.Steps[i].ExitCode = res.ExitCode
			rec.Steps[i].EndedAt = nowStamp()
			rec.Steps[i].LogBytes = res.LogBytes
			rec.Steps[i].LogTrunc = res.LogTrunc
			rec.Steps[i].Error = res.Err
			return nil
		})
		e.bump()

		if !res.OK() {
			// Fail fast, but record the untouched steps as skipped: a run whose
			// tail is still "pending" reads as though it might yet continue.
			e.skipFrom(run.ID, i+1)
			if res.Cancelled {
				done(StatusCancelled, "cancelled")
			} else {
				done(StatusFailed, fmt.Sprintf("step %q failed (exit %d)", step.Name, res.ExitCode))
			}
			return
		}
	}
	done(StatusSucceeded, "")
}

func (e *Engine) finishRun(runID string, status Status, msg string) {
	_ = e.store.Update(runID, func(rec *Run) error {
		rec.Status = status
		rec.Error = msg
		rec.EndedAt = nowStamp()
		rec.PID = 0
		return nil
	})
	if status == StatusSucceeded {
		e.markSuperseded(runID)
	}
	e.bump()
	// One notice per finished run, from the single place a run reaches a
	// terminal status. A delivery failure never fails the deploy.
	if r, ok, err := e.store.Get(runID); err == nil && ok {
		if e.onFinished != nil {
			e.onFinished(r)
		}
		if !e.settleBatch(runID) {
			e.notifyFinished(r)
		}
	}
}

// skipFrom marks every step from idx onward as skipped.
func (e *Engine) skipFrom(runID string, idx int) {
	_ = e.store.Update(runID, func(rec *Run) error {
		for i := idx; i < len(rec.Steps); i++ {
			if rec.Steps[i].Status == StatusPending {
				rec.Steps[i].Status = StatusSkipped
			}
		}
		return nil
	})
}

// markSuperseded flags older successful runs on the lane, so the board can show
// which commit is actually live.
func (e *Engine) markSuperseded(runID string) {
	run, ok, err := e.store.Get(runID)
	if err != nil || !ok {
		return
	}
	prior, err := e.store.ListForLane(run.Lane(), 0)
	if err != nil {
		return
	}
	for _, p := range prior {
		if p.ID == runID || p.Status != StatusSucceeded || p.SupersededBy != "" {
			continue
		}
		_ = e.store.Update(p.ID, func(rec *Run) error {
			rec.SupersededBy = runID
			return nil
		})
	}
}

// cleanupCheckout removes the ephemeral worktree.
//
// The checkout is detached, so it has no branch and gitworktree's managed-branch
// deletion guard never applies; it also lives outside worktreesRoot so the idle
// sweep cannot see it.
func (e *Engine) cleanupCheckout(repoPath, checkout string) {
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	if err := gitworktree.Remove(ctx, repoPath, checkout, ""); err != nil {
		log.Printf("warn: deploy checkout remove %s: %v", checkout, err)
	}
	// Unconditional: Remove is built around managed branches and a detached
	// checkout has none, so it can return nil having left the directory behind.
	if err := os.RemoveAll(checkout); err != nil {
		log.Printf("warn: deploy checkout rmdir %s: %v", checkout, err)
	}
}

// Stop cancels in-flight deploys and waits for them, then marks whatever is
// still non-terminal as interrupted.
//
// The stopping flag is set first so a trigger landing mid-shutdown is refused
// rather than starting work nothing waits on — the same ordering as Bot.Stop.
func (e *Engine) Stop(ctx context.Context) {
	e.stopping.Store(true)
	e.mu.Lock()
	for _, st := range e.lanes {
		if st.cancel != nil {
			st.cancel()
		}
	}
	e.mu.Unlock()

	done := make(chan struct{})
	go func() { defer close(done); e.wg.Wait() }()
	select {
	case <-done:
	case <-ctx.Done():
		log.Printf("warn: deploy shutdown timed out with runs in flight")
	}
	e.markInterrupted()
	e.flushBatches()
}

// markInterrupted stamps non-terminal runs of this host. A deploy is never
// auto-resumed: shell steps are not idempotent, so recovery is an explicit
// human redeploy with the step index visible.
func (e *Engine) markInterrupted() {
	runs, err := e.store.List()
	if err != nil {
		return
	}
	for _, r := range runs {
		if r.Status.Terminal() || (r.Host != "" && r.Host != e.host) {
			continue
		}
		_ = e.store.Update(r.ID, func(rec *Run) error {
			if rec.Status.Terminal() {
				return ErrSkipUpdate
			}
			if rec.Status == StatusPending {
				rec.Status = StatusCancelled
				rec.Error = "cancelled: process restarted before this run started"
			} else {
				rec.Status = StatusInterrupted
				rec.Error = "interrupted by process restart"
			}
			rec.EndedAt = nowStamp()
			rec.PID = 0
			return nil
		})
	}
	e.bump()
}

func (e *Engine) gitRunner() Runner {
	if e.git != nil {
		return e.git
	}
	return execRunner
}

// ActiveRun reports the running run id for a lane, if any.
func (e *Engine) ActiveRun(lane string) (string, bool) {
	e.mu.Lock()
	defer e.mu.Unlock()
	st, ok := e.lanes[lane]
	if !ok || st.activeID == "" {
		return "", false
	}
	return st.activeID, true
}

// QueueLen reports how many runs are waiting on a lane.
func (e *Engine) QueueLen(lane string) int {
	e.mu.Lock()
	defer e.mu.Unlock()
	if st, ok := e.lanes[lane]; ok {
		return len(st.queued)
	}
	return 0
}

// ActiveCount reports how many deploys are running.
func (e *Engine) ActiveCount() int {
	e.mu.Lock()
	defer e.mu.Unlock()
	n := 0
	for _, st := range e.lanes {
		if st.activeID != "" {
			n++
		}
	}
	return n
}

// ActiveCountFor is ActiveCount for one project.
func (e *Engine) ActiveCountFor(project string) int {
	e.mu.Lock()
	defer e.mu.Unlock()
	n := 0
	for lane, st := range e.lanes {
		if st.activeID != "" && strings.HasPrefix(lane, project+"/") {
			n++
		}
	}
	return n
}

func shortSHAOf(sha string) string {
	if len(sha) > 7 {
		return sha[:7]
	}
	return sha
}

// sanitizeSegment makes a project name safe as a path segment.
func sanitizeSegment(s string) string {
	out := strings.Map(func(r rune) rune {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '.', r == '_', r == '-':
			return r
		}
		return '_'
	}, s)
	if out == "" || out == "." || out == ".." {
		return "_unknown"
	}
	return out
}

// SeedRunForTest inserts a run record without executing anything.
//
// Used by tests and by the preview server (GROKWORK_WEB_PREVIEW) so the run
// page, live tail and confirm modal can be reviewed without running a command.
func (e *Engine) SeedRunForTest(r Run, stepLogs map[int]string) (Run, error) {
	if r.ID == "" {
		r.ID = NewRunID()
	}
	if r.Host == "" {
		r.Host = e.host
	}
	if err := e.store.Create(r); err != nil {
		return Run{}, err
	}
	for idx, body := range stepLogs {
		name := ""
		if idx >= 0 && idx < len(r.Steps) {
			name = r.Steps[idx].Name
		}
		f, err := e.store.CreateStepLog(r.ID, idx, name)
		if err != nil {
			return Run{}, err
		}
		if _, err := f.WriteString(body); err != nil {
			_ = f.Close()
			return Run{}, err
		}
		_ = f.Close()
	}
	e.bump()
	return r, nil
}
