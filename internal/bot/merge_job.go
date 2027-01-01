package bot

import (
	"cmp"
	"context"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"
	"time"

	jsonv2 "encoding/json/v2"

	"github.com/acoshift/grokwork/internal/atomicfile"
	"github.com/acoshift/grokwork/internal/audit"
	prchecks "github.com/acoshift/grokwork/internal/checks"
	"github.com/acoshift/grokwork/internal/ghpr"
)

const (
	MergeJobQueued         = "queued"
	MergeJobWaitingChecks  = "waiting_checks"
	MergeJobFixingCI       = "fixing_ci"
	MergeJobFixingConflict = "fixing_conflict"
	MergeJobMerging        = "merging"
	MergeJobMerged         = "merged"
	MergeJobFailed         = "failed"
	MergeJobCancelled      = "cancelled"

	mergeJobMaxFixes    = 3
	mergeJobDefaultTick = 2 * time.Second
	mergeJobFileName    = "merge-jobs.json"
	mergeNotifyKeep     = 400
)

// MergeJob is one human-requested pull-request merge running in the background.
type MergeJob struct {
	Project       string    `json:"project"`
	Owner         string    `json:"owner"`
	Repo          string    `json:"repo"`
	Number        int       `json:"number"`
	CWD           string    `json:"cwd,omitempty"`
	Method        string    `json:"method"`
	ActorID       string    `json:"actorId,omitempty"`
	ActorName     string    `json:"actorName,omitempty"`
	Title         string    `json:"title,omitempty"`
	URL           string    `json:"url,omitempty"`
	HeadRef       string    `json:"headRef,omitempty"`
	BaseRef       string    `json:"baseRef,omitempty"`
	HeadSHA       string    `json:"headSHA,omitempty"`
	Status        string    `json:"status"`
	Phase         string    `json:"phase,omitempty"`
	Error         string    `json:"error,omitempty"`
	FixThreadID   string    `json:"fixThreadId,omitempty"`
	CIFixes       int       `json:"ciFixes,omitzero"`
	ConflictFixes int       `json:"conflictFixes,omitzero"`
	StartedAt     time.Time `json:"startedAt,omitzero"`
	UpdatedAt     time.Time `json:"updatedAt,omitzero"`

	// The rest is for the merge queue (merge_queue.go).

	// Want is what the job waits for its turn to do. Empty when it does not wait.
	Want string `json:"want,omitempty"`
	// HeldAt is when the job got the turn. Zero when it does not have it.
	HeldAt time.Time `json:"heldAt,omitzero"`
	// KeepTurn keeps the turn while checks run on a commit made for this merge.
	KeepTurn bool `json:"keepTurn,omitzero"`
	// HadChecks says GitHub has reported checks on this pull request, so "no
	// checks" on a commit pushed since HeadSince means they have not started.
	HadChecks     bool      `json:"hadChecks,omitzero"`
	HeadSince     time.Time `json:"headSince,omitzero"`
	BranchUpdates int       `json:"branchUpdates,omitzero"`
	Retries       int       `json:"retries,omitzero"`

	// AgentUnit is the project-agent chat that asked for the merge. Only FollowMerge
	// sets it: a step works on a copy that may be older.
	AgentUnit string `json:"agentUnit,omitempty"`
}

// Active reports whether the job is still trying to merge.
func (j MergeJob) Active() bool {
	switch j.Status {
	case MergeJobMerged, MergeJobFailed, MergeJobCancelled, "":
		return false
	default:
		return true
	}
}

// StartMergeOpts queues a background merge from the PR detail page.
type StartMergeOpts struct {
	Project string
	Owner   string
	Repo    string
	Number  int
	CWD     string
	Method  ghpr.MergeMethod
	Actor   Actor
	Runner  ghpr.Runner
}

type mergeJobRuntime struct {
	job    MergeJob
	runner ghpr.Runner
}

type mergeJobFile struct {
	Jobs     []MergeJob `json:"jobs"`
	Notified []string   `json:"notified,omitempty"`
}

func mergeRequestKey(owner, repo string, number int) string {
	return mergeStatusKey(owner, repo, number)
}

func (b *Bot) mergeJobsPath() string {
	if b == nil || b.cfg == nil || strings.TrimSpace(b.cfg.DataDir) == "" {
		return ""
	}
	return filepath.Join(b.cfg.DataDir, mergeJobFileName)
}

func (b *Bot) mergeTick() time.Duration {
	if b != nil && b.mergeJobTick > 0 {
		return b.mergeJobTick
	}
	return mergeJobDefaultTick
}

// MergeJobFor returns the current or last merge job for a pull request.
func (b *Bot) MergeJobFor(owner, repo string, number int) (MergeJob, bool) {
	if b == nil || number <= 0 {
		return MergeJob{}, false
	}
	b.mergeJobsMu.Lock()
	defer b.mergeJobsMu.Unlock()
	rt, ok := b.mergeJobs[mergeRequestKey(owner, repo, number)]
	if !ok {
		return MergeJob{}, false
	}
	return rt.job, true
}

// MergeJobRev changes when a merge job is stored or updated so the PR page
// can leave "OPEN" for "MERGING" on the next ship tick.
func (b *Bot) MergeJobRev() uint64 {
	if b == nil {
		return 0
	}
	b.mergeJobsMu.Lock()
	defer b.mergeJobsMu.Unlock()
	return b.mergeJobRev
}

// StartMerge records a background merge and returns immediately. The job waits
// for checks and for its turn in the merge queue, starts a fix session on failure
// or conflict, then merges.
func (b *Bot) StartMerge(opts StartMergeOpts) (MergeJob, error) {
	if b == nil {
		return MergeJob{}, fmt.Errorf("bot is nil")
	}
	opts.Project = strings.TrimSpace(opts.Project)
	opts.Owner = strings.TrimSpace(opts.Owner)
	opts.Repo = strings.TrimSpace(opts.Repo)
	opts.CWD = strings.TrimSpace(opts.CWD)
	if opts.Project == "" {
		return MergeJob{}, ErrProjectRequired
	}
	if opts.Number <= 0 || opts.Owner == "" || opts.Repo == "" {
		return MergeJob{}, ErrInvalidPR
	}
	if opts.CWD == "" {
		if cwd, ok := b.cfg.ProjectPath(opts.Project); ok {
			opts.CWD = cwd
		}
	}
	method := ghpr.NormalizeMergeMethod(string(opts.Method))
	key := mergeRequestKey(opts.Owner, opts.Repo, opts.Number)
	baseRef := ""
	if pr, ok := b.trackedMergePR(opts.Project, opts.Owner, opts.Repo, opts.Number); ok {
		baseRef = strings.TrimSpace(pr.BaseRef)
	}

	b.mergeJobsMu.Lock()
	if b.mergeJobs == nil {
		b.mergeJobs = map[string]*mergeJobRuntime{}
	}
	if rt, ok := b.mergeJobs[key]; ok && rt.job.Active() {
		job := rt.job
		b.mergeJobsMu.Unlock()
		return job, nil
	}
	now := time.Now()
	job := MergeJob{
		Project:   opts.Project,
		Owner:     opts.Owner,
		Repo:      opts.Repo,
		Number:    opts.Number,
		CWD:       opts.CWD,
		Method:    string(method),
		ActorID:   opts.Actor.ID,
		ActorName: opts.Actor.DisplayName,
		Status:    MergeJobWaitingChecks,
		Phase:     "Waiting for checks",
		StartedAt: now,
		UpdatedAt: now,
		BaseRef:   baseRef,
	}
	b.mergeJobs[key] = &mergeJobRuntime{job: job, runner: opts.Runner}
	b.mergeJobRev++
	b.mergeJobsMu.Unlock()
	b.persistMergeJobs()
	b.spawnMergeJob(key, now)
	return job, nil
}

// spawnMergeJob runs the job started at started. A job taken out of the queue and
// asked for again has the same key, and its first goroutine must not run the new one.
func (b *Bot) spawnMergeJob(key string, started time.Time) {
	if b == nil || b.stopping.Load() {
		return
	}
	b.drainWG.Go(func() { b.runMergeJob(key, started) })
}

func (b *Bot) resumeMergeJobs() {
	if b == nil {
		return
	}
	path := b.mergeJobsPath()
	resume := map[string]time.Time{}
	if path != "" {
		raw, err := os.ReadFile(path)
		if err != nil && !os.IsNotExist(err) {
			log.Printf("merge-job: load: %v", err)
		}
		if err == nil {
			var file mergeJobFile
			if err := jsonv2.Unmarshal(raw, &file); err != nil {
				log.Printf("merge-job: parse: %v", err)
			} else {
				b.mergeJobsMu.Lock()
				if b.mergeJobs == nil {
					b.mergeJobs = map[string]*mergeJobRuntime{}
				}
				if b.mergeNotified == nil {
					b.mergeNotified = map[string]struct{}{}
				}
				for _, key := range file.Notified {
					key = strings.TrimSpace(key)
					if key != "" {
						b.mergeNotified[key] = struct{}{}
					}
				}
				for _, job := range file.Jobs {
					if job.Number <= 0 || job.Owner == "" || job.Repo == "" {
						continue
					}
					key := mergeRequestKey(job.Owner, job.Repo, job.Number)
					b.mergeJobs[key] = &mergeJobRuntime{job: job}
					if job.Active() {
						resume[key] = job.StartedAt
					}
				}
				b.mergeJobsMu.Unlock()
			}
		}
	}
	b.seedMergedPRNotifications()
	b.persistMergeJobs()
	for key, started := range resume {
		log.Printf("merge-job: resume %s", key)
		b.spawnMergeJob(key, started)
	}
}

func (b *Bot) persistMergeJobs() {
	path := b.mergeJobsPath()
	if path == "" {
		return
	}
	b.mergePersistMu.Lock()
	defer b.mergePersistMu.Unlock()
	b.mergeJobsMu.Lock()
	file := mergeJobFile{}
	for _, rt := range b.mergeJobs {
		file.Jobs = append(file.Jobs, rt.job)
	}
	for key := range b.mergeNotified {
		file.Notified = append(file.Notified, key)
	}
	b.mergeJobsMu.Unlock()
	raw, err := jsonv2.Marshal(file)
	if err != nil {
		log.Printf("merge-job: marshal: %v", err)
		return
	}
	if err := atomicfile.Write(path, append(raw, '\n'), 0o600); err != nil {
		log.Printf("merge-job: persist: %v", err)
	}
}

func (b *Bot) runMergeJob(key string, started time.Time) {
	ctx := b.bgContext()
	for {
		if b.stopping.Load() || ctx.Err() != nil {
			return
		}
		if rt := b.mergeRuntime(key); rt == nil || !rt.job.StartedAt.Equal(started) {
			return
		}
		if b.stepMergeJob(ctx, key) {
			return
		}
		wait := b.mergeTick()
		if rt := b.mergeRuntime(key); rt != nil && b.mergeJobTick <= 0 {
			wait = rt.job.pollInterval()
		}
		if !sleepCtx(ctx, wait) {
			return
		}
	}
}

func (b *Bot) stepMergeJob(ctx context.Context, key string) bool {
	rt := b.mergeRuntime(key)
	if rt == nil || !rt.job.Active() {
		return true
	}
	job := rt.job
	run := rt.runner
	if run == nil {
		run = b.ghRun()
	}
	if !job.HeldAt.IsZero() && !job.hasTurn(time.Now()) {
		log.Printf("merge-job: %s kept the queue waiting for %s, so others go first", key, mergeTurnMax)
		job.dropTurn()
	}
	// Neither a wait for the turn nor a fix session needs GitHub.
	if job.FixThreadID != "" {
		if b.isThreadBusy(job.FixThreadID) {
			b.storeMergeJob(key, job)
			return false
		}
		job.FixThreadID = ""
	}
	if job.Want != "" {
		if !b.takeMergeTurn(key, &job, job.Want) {
			return false
		}
		// The merge this job waited for moved the base branch.
		if job.CWD != "" {
			b.repoFetch(job.Project, job.CWD, "merge-queue "+key)
		}
	}
	selector := fmt.Sprintf("https://github.com/%s/%s/pull/%d", job.Owner, job.Repo, job.Number)
	detail, viewErr := ghpr.ViewPRDetailOpts(ctx, run, job.CWD, selector, ghpr.PRDetailOptions{})
	if viewErr == nil {
		job.Title = detail.Title
		job.URL = detail.URL
		job.HeadRef = detail.HeadRef
		job.BaseRef = detail.BaseRef
		if job.HeadSHA != "" && detail.HeadSHA != "" && !strings.EqualFold(job.HeadSHA, detail.HeadSHA) {
			job.HeadSince = time.Now()
		}
		job.HeadSHA = detail.HeadSHA
		if ghpr.IsTerminal(detail.State) {
			if strings.EqualFold(detail.State, "MERGED") {
				b.finishMergeJob(key, job, nil)
				return true
			}
			job.Error = "PR is not OPEN (state=" + detail.State + ")"
			b.failMergeJob(key, job)
			return true
		}
		if detail.IsDraft {
			job.Error = "PR is a draft"
			b.failMergeJob(key, job)
			return true
		}
	}

	offline := b.OfflineMergeDetail(ctx, job.Project, job.CWD, job.Owner, job.Repo, job.Number)
	// The tracked commit can be older than the one GitHub last named. Its checks
	// and its conflicts say nothing about the new one.
	head := cmp.Or(detail.HeadSHA, job.HeadSHA)
	if head != "" && offline.HeadSHA != "" && !strings.EqualFold(head, offline.HeadSHA) {
		offline.Checks, offline.Mergeable, offline.MergeStateStatus = "", "", ""
	}
	if viewErr != nil && strings.TrimSpace(offline.Checks) != "" {
		detail.Checks = offline.Checks
	}
	if detail.HeadRef == "" {
		detail.HeadRef = offline.HeadRef
		job.HeadRef = offline.HeadRef
	}
	if detail.BaseRef == "" {
		detail.BaseRef = cmp.Or(offline.BaseRef, job.BaseRef)
		job.BaseRef = detail.BaseRef
	}
	if detail.Title == "" {
		detail.Title = offline.Title
		job.Title = offline.Title
	}
	if detail.URL == "" {
		detail.URL = offline.URL
		job.URL = offline.URL
	}
	if detail.HeadSHA == "" {
		detail.HeadSHA = cmp.Or(head, offline.HeadSHA)
		job.HeadSHA = detail.HeadSHA
	}

	checks := cmp.Or(strings.TrimSpace(detail.Checks), strings.TrimSpace(offline.Checks))
	noChecks := strings.EqualFold(checks, "none")
	if checks != "" && !noChecks {
		job.HadChecks = true
	}

	if mergeDetailConflict(detail) || mergeDetailConflict(offline) {
		return b.mergeJobFixConflict(key, job, detail)
	}

	// What GitHub says can be older than a commit whose checks run here.
	server := ServerChecksNone
	if detail.HeadSHA != "" {
		pr := prchecks.PR{Project: job.Project, Owner: job.Owner, Repo: job.Repo, Number: job.Number}
		if server = b.serverChecks(pr, detail.HeadSHA); server == ServerChecksMissing || server == ServerChecksStopped {
			b.restartPRChecks(pr, PRCommit{SHA: detail.HeadSHA, Branch: detail.HeadRef, Base: detail.BaseRef, Title: detail.Title}, server)
			server = ServerChecksRunning
		}
	}
	notStarted := noChecks && job.HadChecks && !job.HeadSince.IsZero() && time.Since(job.HeadSince) < mergeChecksGrace
	if checks == "" || notStarted || ghpr.ChecksPending(checks) && server != ServerChecksFailed || server == ServerChecksRunning {
		if !job.KeepTurn {
			job.dropTurn()
		}
		job.Status = MergeJobWaitingChecks
		job.Phase = "Waiting for checks"
		job.Error = ""
		b.storeMergeJob(key, job)
		return false
	}
	if ghpr.ChecksFailing(checks) || server == ServerChecksFailed {
		job.dropTurn()
		return b.mergeJobFixCI(key, job, detail, checks)
	}

	if !b.takeMergeTurn(key, &job, mergeWantMerge) {
		return false
	}
	if b.cfg.ProjectRetestBeforeMerge(job.Project) {
		if ready, done := b.retestMergeJob(ctx, key, job, run); !ready {
			return done
		}
	}

	if ready, done := b.retestServerChecks(ctx, key, job, detail); !ready {
		return done
	}

	job.Status = MergeJobMerging
	job.Phase = "Merging"
	job.Error = ""
	if !b.storeMergeJob(key, job) {
		return true
	}

	err := ghpr.MergePRWith(ctx, run, job.CWD, job.Owner, job.Repo, job.Number, ghpr.MergeOpts{
		Method: ghpr.NormalizeMergeMethod(job.Method),
	})
	if err == nil {
		b.finishMergeJob(key, job, nil)
		return true
	}
	msg := err.Error()
	if mergeErrorConflict(msg) {
		return b.mergeJobFixConflict(key, job, detail)
	}
	if mergeErrorChecks(msg) {
		job.dropTurn()
		return b.mergeJobFixCI(key, job, detail, checks)
	}
	if mergeErrorTransient(msg) && b.retryMergeJob(key, job) {
		return false
	}
	job.Error = msg
	b.failMergeJob(key, job)
	return true
}

func mergeDetailConflict(d ghpr.PRDetail) bool {
	status := strings.ToUpper(strings.TrimSpace(d.MergeStateStatus))
	return status == "DIRTY" || strings.EqualFold(strings.TrimSpace(d.Mergeable), "CONFLICTING")
}

func mergeErrorConflict(msg string) bool {
	m := strings.ToLower(msg)
	return strings.Contains(m, "conflict")
}

func mergeErrorChecks(msg string) bool {
	m := strings.ToLower(msg)
	return strings.Contains(m, "check") || strings.Contains(m, "status") && strings.Contains(m, "fail")
}

// mergeErrorTransient reports a refusal GitHub gives for a moment after the base
// branch moved, which is what a queue does all the time.
func mergeErrorTransient(msg string) bool {
	m := strings.ToLower(msg)
	return strings.Contains(m, "base branch was modified") || strings.Contains(m, "is not mergeable")
}

func mergeJobUserError(msg string) string {
	msg = strings.TrimSpace(msg)
	if strings.HasPrefix(msg, "gh ") {
		if _, rest, ok := strings.Cut(msg, ": "); ok && strings.TrimSpace(rest) != "" {
			return strings.TrimSpace(rest)
		}
	}
	return msg
}

func (b *Bot) mergeJobFixConflict(key string, job MergeJob, detail ghpr.PRDetail) bool {
	if job.ConflictFixes >= mergeJobMaxFixes {
		job.Error = "PR has merge conflicts"
		b.failMergeJob(key, job)
		return true
	}
	// One conflict at a time, and nothing merges meanwhile, or the base moves
	// again and the fix is wasted.
	if !b.takeMergeTurn(key, &job, mergeWantConflict) {
		return false
	}
	job.KeepTurn = true
	job.Status = MergeJobFixingConflict
	job.Phase = "Resolving conflicts"
	job.ConflictFixes++
	threadID, err := b.startMergeConflictFix(job, detail)
	if err != nil {
		job.Error = err.Error()
		if job.ConflictFixes >= mergeJobMaxFixes || IsSpendLimit(err) {
			b.failMergeJob(key, job)
			return true
		}
		b.storeMergeJob(key, job)
		return false
	}
	job.FixThreadID = threadID
	job.Error = ""
	b.storeMergeJob(key, job)
	return false
}

func (b *Bot) mergeJobFixCI(key string, job MergeJob, detail ghpr.PRDetail, checks string) bool {
	if job.CIFixes >= mergeJobMaxFixes {
		job.Error = "checks failing"
		b.failMergeJob(key, job)
		return true
	}
	job.Status = MergeJobFixingCI
	job.Phase = "Fixing failing checks"
	job.CIFixes++
	threadID, err := b.startMergeCIFix(job, detail, checks)
	if err != nil {
		job.Error = err.Error()
		if job.CIFixes >= mergeJobMaxFixes || IsSpendLimit(err) {
			b.failMergeJob(key, job)
			return true
		}
		b.storeMergeJob(key, job)
		return false
	}
	job.FixThreadID = threadID
	job.Error = ""
	b.storeMergeJob(key, job)
	return false
}

func (b *Bot) startMergeConflictFix(job MergeJob, detail ghpr.PRDetail) (string, error) {
	if b.mergeFixConflictHook != nil {
		return b.mergeFixConflictHook(job)
	}
	res, err := b.StartResolveConflicts(ResolveConflictsOpts{
		Project: job.Project,
		Actor:   Actor{ID: job.ActorID, DisplayName: job.ActorName, Via: ViaMergeQueue},
		Owner:   job.Owner,
		Repo:    job.Repo,
		Number:  job.Number,
		Title:   cmp.Or(detail.Title, job.Title),
		URL:     cmp.Or(detail.URL, job.URL),
		State:   "OPEN",
		HeadSHA: cmp.Or(detail.HeadSHA, job.HeadSHA),
		HeadRef: cmp.Or(detail.HeadRef, job.HeadRef),
		BaseRef: cmp.Or(detail.BaseRef, job.BaseRef),
	})
	if err != nil {
		return "", err
	}
	return res.ThreadID, nil
}

func (b *Bot) startMergeCIFix(job MergeJob, detail ghpr.PRDetail, checks string) (string, error) {
	if b.mergeFixCIHook != nil {
		return b.mergeFixCIHook(job)
	}
	opts := AddressCIOpts{
		Project: job.Project,
		Actor:   Actor{ID: job.ActorID, DisplayName: job.ActorName, Via: ViaMergeQueue},
		Owner:   job.Owner,
		Repo:    job.Repo,
		Number:  job.Number,
		Title:   cmp.Or(detail.Title, job.Title),
		URL:     cmp.Or(detail.URL, job.URL),
		State:   "OPEN",
		HeadSHA: cmp.Or(detail.HeadSHA, job.HeadSHA),
		HeadRef: cmp.Or(detail.HeadRef, job.HeadRef),
		Checks:  checks,
	}
	res, err := b.StartAddressCI(opts)
	if err == ErrPickerRequired {
		opts.ForceNew = true
		res, err = b.StartAddressCI(opts)
	}
	if err != nil {
		return "", err
	}
	return res.ThreadID, nil
}

func (b *Bot) mergeRuntime(key string) *mergeJobRuntime {
	b.mergeJobsMu.Lock()
	defer b.mergeJobsMu.Unlock()
	rt, ok := b.mergeJobs[key]
	if !ok {
		return nil
	}
	cp := *rt
	return &cp
}

// storeMergeJob writes a step's result. It reports false, and writes nothing, when
// the job was taken out of the queue or started again while the step ran.
func (b *Bot) storeMergeJob(key string, job MergeJob) bool {
	b.mergeJobsMu.Lock()
	rt := b.mergeJobs[key]
	if !rt.runs(job) {
		b.mergeJobsMu.Unlock()
		return false
	}
	changed := b.setMergeJobLocked(rt, job)
	b.mergeJobsMu.Unlock()
	if changed {
		b.persistMergeJobs()
	}
	return true
}

// setMergeJobLocked skips a step that changed nothing: a waiting job is stored on
// every tick, and each write is an fsync and a refresh of every open page.
func (b *Bot) setMergeJobLocked(rt *mergeJobRuntime, job MergeJob) bool {
	job.UpdatedAt, job.AgentUnit = rt.job.UpdatedAt, rt.job.AgentUnit
	if job == rt.job {
		return false
	}
	job.UpdatedAt = time.Now()
	rt.job = job
	b.mergeJobRev++
	return true
}

func (b *Bot) finishMergeJob(key string, job MergeJob, _ error) {
	if !b.storeMergeJob(key, job) {
		return
	}
	defer b.mergeEnded(key)
	threads := b.ApplyPRTerminalState(job.Owner, job.Repo, job.Number, "MERGED")
	job.Status = MergeJobMerged
	job.Phase = "Merged"
	job.Error = ""
	job.FixThreadID = ""
	b.storeMergeJob(key, job)
	if job.CWD != "" {
		b.ScheduleRepoFetch(job.Project, job.CWD, fmt.Sprintf("project=%s %s/%s", job.Project, job.Owner, job.Repo))
	}
	b.notePRMerged(job.Project, job.Owner, job.Repo, job.Number, job.Title, job.URL)
	if b.audit != nil {
		_ = b.audit.Append(audit.Event{
			Action: audit.ActionPRMerge,
			Actor:  job.ActorID,
			OK:     true,
			Detail: map[string]any{
				"owner": job.Owner, "repo": job.Repo, "number": job.Number,
				"method": job.Method, "project": job.Project, "phase": "merged",
				"threads": threads, "source": "merge-job",
			},
		})
	}
}

func (b *Bot) failMergeJob(key string, job MergeJob) {
	job.Status = MergeJobFailed
	job.Phase = "Merge failed"
	job.FixThreadID = ""
	job.Error = mergeJobUserError(job.Error)
	if !b.storeMergeJob(key, job) {
		return
	}
	b.notifyMergeFailed(job)
	defer b.mergeEnded(key)
	if b.audit != nil {
		_ = b.audit.Append(audit.Event{
			Action: audit.ActionPRMerge,
			Actor:  job.ActorID,
			OK:     false,
			Error:  job.Error,
			Detail: map[string]any{
				"owner": job.Owner, "repo": job.Repo, "number": job.Number,
				"method": job.Method, "project": job.Project, "phase": "failed",
				"source": "merge-job",
			},
		})
	}
}

// SetMergeJobTickForTest shortens the background merge poll. Tests only.
func SetMergeJobTickForTest(b *Bot, d time.Duration) {
	if b == nil {
		return
	}
	b.mergeJobTick = d
}

// SetMergeFixHooksForTest replaces auto-fix session starts. Tests only.
func SetMergeFixHooksForTest(b *Bot, ci, conflict func(MergeJob) (string, error)) {
	if b == nil {
		return
	}
	b.mergeFixCIHook = ci
	b.mergeFixConflictHook = conflict
}

// SetProjectSendHookForTest observes Discord project-channel posts. Tests only.
func SetProjectSendHookForTest(b *Bot, fn func(project, content string) error) {
	if b == nil {
		return
	}
	b.projectSendHook = fn
}

// WaitMergeJobForTest blocks until the job is terminal or the timeout hits.
func WaitMergeJobForTest(b *Bot, owner, repo string, number int, timeout time.Duration) (MergeJob, bool) {
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		job, ok := b.MergeJobFor(owner, repo, number)
		if ok && !job.Active() {
			return job, true
		}
		time.Sleep(15 * time.Millisecond)
	}
	job, ok := b.MergeJobFor(owner, repo, number)
	return job, ok && !job.Active()
}
