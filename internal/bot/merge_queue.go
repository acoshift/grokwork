package bot

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log"
	"strings"
	"time"

	"github.com/acoshift/grokwork/internal/checks"
	"github.com/acoshift/grokwork/internal/ghpr"
	"github.com/acoshift/grokwork/internal/gitworktree"
	"github.com/acoshift/grokwork/internal/inbox"
)

// The merge queue. Merge jobs for one base branch of one repository take turns.
// The turn is a field of the job that has it (MergeJob.HeldAt), so it is saved and
// resumed with the job. A job asks for the turn only once it can use it: one that
// waits for checks or for a CI fix never blocks the others. Pull requests that can
// merge go before ones that conflict, and otherwise the oldest request goes first.

const (
	mergeWantMerge    = "merge"
	mergeWantConflict = "conflict"

	// mergeTurnMax is how long one job may keep the others waiting.
	mergeTurnMax = time.Hour
	// mergeChecksGrace is how long a new commit may go without checks before
	// "no checks" is believed.
	mergeChecksGrace     = 5 * time.Minute
	mergeMaxBranchUpdate = 5
	mergeMaxRetries      = 6
)

var (
	// ErrMergeNotQueued is returned when there is no merge to take back.
	ErrMergeNotQueued = errors.New("this pull request is not in the merge queue")
	// ErrMergeRunning is returned once GitHub has been asked to merge.
	ErrMergeRunning = errors.New("this pull request is already merging")
)

func (j MergeJob) hasTurn(now time.Time) bool {
	return !j.HeldAt.IsZero() && now.Sub(j.HeldAt) < mergeTurnMax
}

func (j *MergeJob) dropTurn() {
	j.HeldAt = time.Time{}
	j.KeepTurn = false
}

// pollInterval is how long the job waits before its next step. Only steps that ask
// GitHub are slow, because each one costs API points.
func (j MergeJob) pollInterval() time.Duration {
	switch {
	case j.Status == MergeJobWaitingChecks:
		return 15 * time.Second
	case j.Retries > 0:
		return 5 * time.Second
	default:
		return mergeJobDefaultTick
	}
}

// goesBefore orders jobs that wait for the same turn.
func (j MergeJob) goesBefore(o MergeJob) bool {
	rank := func(j MergeJob) int {
		if j.Want == mergeWantMerge {
			return 0
		}
		return 1
	}
	return cmp.Or(
		cmp.Compare(rank(j), rank(o)),
		j.StartedAt.Compare(o.StartedAt),
		cmp.Compare(j.Number, o.Number),
	) < 0
}

// sameMergeBranch reports whether two jobs merge into the same branch. A job whose
// base is not known yet waits for every branch of its repository.
func sameMergeBranch(a, b MergeJob) bool {
	return strings.EqualFold(a.Owner, b.Owner) && strings.EqualFold(a.Repo, b.Repo) &&
		(a.BaseRef == b.BaseRef || a.BaseRef == "" || b.BaseRef == "")
}

// runs reports whether job is still the one rt runs.
func (rt *mergeJobRuntime) runs(job MergeJob) bool {
	return rt != nil && rt.job.Active() && rt.job.StartedAt.Equal(job.StartedAt)
}

// mergeJobsAheadLocked counts the jobs that must finish before job gets the turn,
// and returns the next of them.
func (b *Bot) mergeJobsAheadLocked(key string, job MergeJob) (first MergeJob, n int) {
	now := time.Now()
	for k, rt := range b.mergeJobs {
		o := rt.job
		if k == key || !o.Active() || !sameMergeBranch(o, job) {
			continue
		}
		holds := o.hasTurn(now)
		if !holds && (o.Want == "" || !o.goesBefore(job)) {
			continue
		}
		n++
		if n == 1 || holds || !first.hasTurn(now) && o.goesBefore(first) {
			first = o
		}
	}
	return first, n
}

// takeMergeTurn gives job the turn, or stores that it waits for it. False means the
// step must end: the job waits, or it was taken out of the queue.
func (b *Bot) takeMergeTurn(key string, job *MergeJob, want string) bool {
	b.mergeJobsMu.Lock()
	rt := b.mergeJobs[key]
	if !rt.runs(*job) {
		b.mergeJobsMu.Unlock()
		return false
	}
	now := time.Now()
	taken := job.hasTurn(now)
	if !taken {
		job.Want = want
		first, n := b.mergeJobsAheadLocked(key, *job)
		if n == 0 {
			taken = true
			job.Want = ""
			job.HeldAt = now
		} else {
			job.Status = MergeJobQueued
			job.Phase = fmt.Sprintf("In the merge queue, after #%d", first.Number)
			job.Error = ""
		}
	}
	changed := b.setMergeJobLocked(rt, *job)
	b.mergeJobsMu.Unlock()
	if changed {
		b.persistMergeJobs()
	}
	return taken
}

// MergeJobsAhead is how many merges must finish before this one gets its turn.
func (b *Bot) MergeJobsAhead(job MergeJob) int {
	if b == nil || !job.Active() || job.Want == "" {
		return 0
	}
	b.mergeJobsMu.Lock()
	defer b.mergeJobsMu.Unlock()
	_, n := b.mergeJobsAheadLocked(mergeRequestKey(job.Owner, job.Repo, job.Number), job)
	return n
}

// CancelMerge takes a pull request out of the merge queue. A fix session that the
// merge started keeps running: it is ordinary work on the pull request.
func (b *Bot) CancelMerge(owner, repo string, number int) (MergeJob, error) {
	if b == nil {
		return MergeJob{}, ErrMergeNotQueued
	}
	b.mergeJobsMu.Lock()
	rt := b.mergeJobs[mergeRequestKey(owner, repo, number)]
	if rt == nil || !rt.job.Active() {
		b.mergeJobsMu.Unlock()
		return MergeJob{}, ErrMergeNotQueued
	}
	if rt.job.Status == MergeJobMerging {
		b.mergeJobsMu.Unlock()
		return MergeJob{}, ErrMergeRunning
	}
	job := rt.job
	job.dropTurn()
	job.Status = MergeJobCancelled
	job.Phase = "Removed from the merge queue"
	job.Error = ""
	job.Want = ""
	job.FixThreadID = ""
	b.setMergeJobLocked(rt, job)
	b.mergeJobsMu.Unlock()
	b.persistMergeJobs()
	return job, nil
}

// retryMergeJob stores another try, or reports false when there were enough.
func (b *Bot) retryMergeJob(key string, job MergeJob) bool {
	if job.Retries >= mergeMaxRetries {
		return false
	}
	job.Retries++
	job.Status = MergeJobQueued
	job.Phase = "GitHub is not ready to merge yet, trying again"
	job.Error = ""
	b.storeMergeJob(key, job)
	return true
}

// retestMergeJob makes sure the checks that passed ran on top of the latest base
// branch. When they did not, it updates the branch, and the job keeps its turn while
// the checks run again. done is stepMergeJob's result when ready is false.
func (b *Bot) retestMergeJob(ctx context.Context, key string, job MergeJob, run ghpr.Runner) (ready, done bool) {
	fail := func(err error) (bool, bool) {
		if b.retryMergeJob(key, job) {
			log.Printf("merge-job: retest %s: %v", key, err)
			return false, false
		}
		job.Error = err.Error()
		b.failMergeJob(key, job)
		return false, true
	}
	snap, err := ghpr.ViewPRBranchWith(ctx, run, job.CWD, job.Owner, job.Repo, job.Number)
	if err != nil {
		return fail(err)
	}
	if !strings.EqualFold(snap.HeadOID, job.HeadSHA) {
		// The checks that passed were for another commit.
		b.storeMergeJob(key, job)
		return false, false
	}
	behind, err := ghpr.BehindByWith(ctx, run, job.CWD, job.Owner, job.Repo, snap.BaseName, snap.HeadOID)
	if err != nil {
		return fail(err)
	}
	if behind == 0 {
		return true, false
	}
	if job.BranchUpdates >= mergeMaxBranchUpdate {
		job.Error = "the base branch keeps moving"
		b.failMergeJob(key, job)
		return false, true
	}
	if _, err := ghpr.UpdatePRBranchWith(ctx, run, job.CWD, snap, ghpr.BranchUpdateMerge, snap.HeadOID); err != nil {
		if mergeErrorConflict(err.Error()) {
			return false, b.mergeJobFixConflict(key, job, ghpr.PRDetail{})
		}
		return fail(err)
	}
	job.BranchUpdates++
	job.Retries = 0
	job.KeepTurn = true
	job.Status = MergeJobWaitingChecks
	job.Phase = "Testing on the latest " + snap.BaseName
	job.Error = ""
	b.storeMergeJob(key, job)
	return false, false
}

// retestServerChecks makes sure that the checks on this machine saw the latest base
// branch. When it moved since, they run again for the same commit, merged into it, and
// the job keeps its turn meanwhile. Only the checks that the new changes concern really
// run. done is stepMergeJob's result when ready is false.
func (b *Bot) retestServerChecks(ctx context.Context, key string, job MergeJob, detail ghpr.PRDetail) (ready, done bool) {
	if b.prChecks == nil || !b.cfg.ProjectChecksReport(job.Project) || detail.HeadSHA == "" || detail.BaseRef == "" {
		return true, false
	}
	last, ok := b.reportedRun(job.Owner, job.Repo, detail.HeadSHA)
	if !ok || last.Note == noteFork {
		return true, false
	}
	retry := func(err error) (bool, bool) {
		if b.retryMergeJob(key, job) {
			log.Printf("merge-job: retest %s: %v", key, err)
			return false, false
		}
		job.Error = "could not test it on the latest " + detail.BaseRef
		b.failMergeJob(key, job)
		return false, true
	}
	root, _ := b.cfg.ProjectPath(job.Project)
	gctx, cancel := context.WithTimeout(ctx, prChecksGitTimeout)
	defer cancel()
	repo, err := gitworktree.ResolveLocalRepo(gctx, root, job.Owner, job.Repo)
	if err == nil {
		err = gitworktree.FetchOriginOpts(gctx, repo, gitworktree.FetchOpts{})
	}
	if err != nil {
		return retry(err)
	}
	if tip := gitworktree.CommitOf(gctx, repo, originRef(detail.BaseRef)); tip == "" || tip == last.BaseSHA {
		return true, false
	}
	if job.BranchUpdates >= mergeMaxBranchUpdate {
		job.Error = "the base branch keeps moving"
		b.failMergeJob(key, job)
		return false, true
	}
	pr := checks.PR{Project: job.Project, Owner: job.Owner, Repo: job.Repo, Number: job.Number}
	b.prChecksStart.Lock()
	r, err := b.runPRChecks(pr, PRCommit{SHA: detail.HeadSHA, Branch: detail.HeadRef, Base: detail.BaseRef, Title: detail.Title}, "", true)
	b.prChecksStart.Unlock()
	if err != nil {
		return retry(err)
	}
	if r.Status == checks.Skipped {
		return true, false // there are no checks
	}
	job.BranchUpdates++
	job.KeepTurn = true
	job.Status = MergeJobWaitingChecks
	job.Phase = "Testing on the latest " + detail.BaseRef
	job.Error = ""
	b.storeMergeJob(key, job)
	return false, false
}

// notifyMergeFailed tells the person who asked for the merge, who has long left the
// pull request's page.
func (b *Bot) notifyMergeFailed(job MergeJob) {
	if strings.TrimSpace(job.ActorID) == "" {
		return
	}
	if err := b.QueueInbox(job.ActorID, inbox.KindMergeFailed,
		fmt.Sprintf("Merge failed · %s/%s#%d", job.Owner, job.Repo, job.Number),
		truncateRunes(job.Error, 200),
		inboxPRPath(job.Owner, job.Repo, job.Number, job.Project), "", job.Project); err != nil {
		log.Printf("warn: inbox merge failed actor=%s: %v", job.ActorID, err)
	}
}
