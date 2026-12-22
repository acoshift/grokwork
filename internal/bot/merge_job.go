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
	"github.com/acoshift/grokwork/internal/ghpr"
)

const (
	MergeJobWaitingChecks  = "waiting_checks"
	MergeJobFixingCI       = "fixing_ci"
	MergeJobFixingConflict = "fixing_conflict"
	MergeJobMerging        = "merging"
	MergeJobMerged         = "merged"
	MergeJobFailed         = "failed"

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
}

// Active reports whether the job is still trying to merge.
func (j MergeJob) Active() bool {
	switch j.Status {
	case MergeJobMerged, MergeJobFailed, "":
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
// for checks, starts a fix session on failure or conflict, then merges.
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
	}
	b.mergeJobs[key] = &mergeJobRuntime{job: job, runner: opts.Runner}
	b.mergeJobRev++
	b.mergeJobsMu.Unlock()
	b.persistMergeJobs()
	b.spawnMergeJob(key)
	return job, nil
}

func (b *Bot) spawnMergeJob(key string) {
	if b == nil || b.stopping.Load() {
		return
	}
	b.drainWG.Go(func() { b.runMergeJob(key) })
}

func (b *Bot) resumeMergeJobs() {
	if b == nil {
		return
	}
	path := b.mergeJobsPath()
	var resume []string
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
						resume = append(resume, key)
					}
				}
				b.mergeJobsMu.Unlock()
			}
		}
	}
	b.seedMergedPRNotifications()
	b.persistMergeJobs()
	for _, key := range resume {
		log.Printf("merge-job: resume %s", key)
		b.spawnMergeJob(key)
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

func (b *Bot) runMergeJob(key string) {
	ctx := b.bgContext()
	for {
		if b.stopping.Load() || ctx.Err() != nil {
			return
		}
		done := b.stepMergeJob(ctx, key)
		if done {
			return
		}
		if !sleepCtx(ctx, b.mergeTick()) {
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
	selector := fmt.Sprintf("https://github.com/%s/%s/pull/%d", job.Owner, job.Repo, job.Number)
	detail, viewErr := ghpr.ViewPRDetailOpts(ctx, run, job.CWD, selector, ghpr.PRDetailOptions{})
	if viewErr == nil {
		job.Title = detail.Title
		job.URL = detail.URL
		job.HeadRef = detail.HeadRef
		job.BaseRef = detail.BaseRef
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
	if viewErr != nil && strings.TrimSpace(offline.Checks) != "" {
		detail.Checks = offline.Checks
	}
	if detail.HeadRef == "" {
		detail.HeadRef = offline.HeadRef
		job.HeadRef = offline.HeadRef
	}
	if detail.BaseRef == "" {
		detail.BaseRef = offline.BaseRef
		job.BaseRef = offline.BaseRef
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
		detail.HeadSHA = offline.HeadSHA
		job.HeadSHA = offline.HeadSHA
	}

	if job.FixThreadID != "" && b.isThreadBusy(job.FixThreadID) {
		b.storeMergeJob(key, job)
		return false
	}
	if job.FixThreadID != "" && !b.isThreadBusy(job.FixThreadID) {
		job.FixThreadID = ""
	}

	conflict := mergeDetailConflict(offline) || mergeDetailConflict(detail)
	if conflict {
		return b.mergeJobFixConflict(key, job, detail)
	}

	checks := strings.TrimSpace(detail.Checks)
	if checks == "" {
		checks = strings.TrimSpace(offline.Checks)
	}
	if checks == "" || ghpr.ChecksPending(checks) {
		job.Status = MergeJobWaitingChecks
		job.Phase = "Waiting for checks"
		job.Error = ""
		b.storeMergeJob(key, job)
		return false
	}
	if ghpr.ChecksFailing(checks) {
		return b.mergeJobFixCI(key, job, detail, checks)
	}
	if !ghpr.ChecksReadyToMerge(checks) {
		job.Status = MergeJobWaitingChecks
		job.Phase = "Waiting for checks"
		b.storeMergeJob(key, job)
		return false
	}

	job.Status = MergeJobMerging
	job.Phase = "Merging"
	job.Error = ""
	b.storeMergeJob(key, job)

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
		return b.mergeJobFixCI(key, job, detail, checks)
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
	job.Status = MergeJobFixingConflict
	job.Phase = "Resolving conflicts"
	job.ConflictFixes++
	threadID, err := b.startMergeConflictFix(job, detail)
	if err != nil {
		job.Error = err.Error()
		if job.ConflictFixes >= mergeJobMaxFixes {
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
		if job.CIFixes >= mergeJobMaxFixes {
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
		Actor:   Actor{ID: job.ActorID, DisplayName: job.ActorName},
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
		Actor:   Actor{ID: job.ActorID, DisplayName: job.ActorName},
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

func (b *Bot) storeMergeJob(key string, job MergeJob) {
	job.UpdatedAt = time.Now()
	b.mergeJobsMu.Lock()
	if b.mergeJobs == nil {
		b.mergeJobs = map[string]*mergeJobRuntime{}
	}
	rt, ok := b.mergeJobs[key]
	if !ok {
		rt = &mergeJobRuntime{}
		b.mergeJobs[key] = rt
	}
	rt.job = job
	b.mergeJobRev++
	b.mergeJobsMu.Unlock()
	b.persistMergeJobs()
}

func (b *Bot) finishMergeJob(key string, job MergeJob, _ error) {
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
	b.storeMergeJob(key, job)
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
