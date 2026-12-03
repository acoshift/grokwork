package bot

import (
	"context"
	"log"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/acoshift/grokwork/internal/ghpr"
	"github.com/acoshift/grokwork/internal/sessionstore"
)

const (
	// mergeStatusParallel is how many mergeability queries run at once.
	// Each one waits on GitHub. Running them inline in the PR poll left
	// every later open PR on "calculating" until that queue drained.
	mergeStatusParallel = 8
	// mergeStatusTimeout bounds one PR. The calculation must not share the
	// session view's 90s budget, and one slow PR must not cancel the rest.
	mergeStatusTimeout = 60 * time.Second
)

// mergeStatusJob is one open PR whose mergeability the poll still owes.
// gen is set only for a post-merge recalculation. The poll leaves it 0.
// sessionBases are the base tips sessions currently store for this PR.
// confirmFresh means a post-merge status is already cached: probe before
// dropping it, so a second observation of the same merge is not a new one.
type mergeStatusJob struct {
	project      string
	repoDir      string
	selector     string
	info         ghpr.Info
	pr           sessionstore.TrackedPR
	sessionBases []string
	gen          uint64
	confirmFresh bool
}

// CurrentMergeStatus returns the retained merge status for a PR when it was
// calculated against head and baseTip. The PR detail page is the reader.
// A miss, or a status calculated against a different commit, is not current.
func (b *Bot) CurrentMergeStatus(owner, repo string, number int, head, baseTip string) (ghpr.MergeStatus, bool) {
	if b == nil || number <= 0 {
		return ghpr.MergeStatus{}, false
	}
	b.mergeMu.Lock()
	st, ok := b.mergeStatus[mergeStatusKey(owner, repo, number)]
	b.mergeMu.Unlock()
	if !ok || !st.Current(head, baseTip) {
		return ghpr.MergeStatus{}, false
	}
	return st, true
}

// RememberMergeStatus retains st for owner/repo#number when st was calculated
// against head and baseTip. A result whose head or base tip differs is dropped.
// An empty calculation is dropped too: it is not a resolved status.
// A base tip that a merge on this repo has superseded is dropped: it is the
// pre-merge answer, and a poll already in flight must not write it back.
func (b *Bot) RememberMergeStatus(owner, repo string, number int, st ghpr.MergeStatus, head, baseTip string) bool {
	return b.rememberMergeStatus(owner, repo, number, st, head, baseTip, false, 0)
}

func (b *Bot) rememberMergeStatus(owner, repo string, number int, st ghpr.MergeStatus, head, baseTip string, acceptStale bool, gen uint64) bool {
	if b == nil || number <= 0 || !st.Current(head, baseTip) {
		return false
	}
	if strings.TrimSpace(st.Mergeable) == "" && strings.TrimSpace(st.MergeStateStatus) == "" {
		return false
	}
	key := mergeStatusKey(owner, repo, number)
	b.mergeMu.Lock()
	defer b.mergeMu.Unlock()
	if gen != 0 && b.mergeGen[key] != gen {
		return false
	}
	// acceptStale lets the last attempt restore a PR whose base never moved.
	// It must not replace a tip this merge has already accepted: that is the
	// post-merge answer, and a late read of the old base would undo it.
	if staleTip := mergeBaseIsStale(b.mergeStale, key, st.BaseTip); staleTip {
		if !acceptStale {
			return false
		}
		if prev, had := b.mergeStatus[key]; had && !mergeBaseIsStale(b.mergeStale, key, prev.BaseTip) {
			return false
		}
	}
	if b.mergeStatus == nil {
		b.mergeStatus = make(map[string]ghpr.MergeStatus)
	}
	prev, had := b.mergeStatus[key]
	b.mergeStatus[key] = st
	if !had || prev != st {
		b.mergeRev++
	}
	return true
}

// MergeStatusRev changes when a retained status is stored or replaced.
// The ship live fingerprint includes it so an open PR page leaves
// "calculating" on the next tick. An identical recalculation does not move it.
func (b *Bot) MergeStatusRev() uint64 {
	if b == nil {
		return 0
	}
	b.mergeMu.Lock()
	defer b.mergeMu.Unlock()
	return b.mergeRev
}

func mergeStatusKey(owner, repo string, number int) string {
	return strings.ToLower(strings.TrimSpace(owner)) + "/" + strings.ToLower(strings.TrimSpace(repo)) + "#" + strconv.Itoa(number)
}

// runMergeStatusJobs calculates merge status for each job until jobs is closed.
// Workers share no session timeout: each PR gets mergeStatusTimeout.
func (b *Bot) runMergeStatusJobs(ctx context.Context, jobs <-chan mergeStatusJob) {
	if b == nil {
		return
	}
	var wg sync.WaitGroup
	for range mergeStatusParallel {
		wg.Go(func() {
			for job := range jobs {
				if ctx.Err() != nil {
					continue
				}
				jctx, cancel := context.WithTimeout(ctx, mergeStatusTimeout)
				b.refreshTrackedMergeStatus(jctx, job.project, job.repoDir, job.selector, job.info, job.pr, false, 0)
				cancel()
			}
		})
	}
	wg.Wait()
}

// mergeStatusUnresolved reports a GitHub answer that is still computing.
// The first mergeable read is often UNKNOWN; a second read usually is not.
func mergeStatusUnresolved(st ghpr.MergeStatus) bool {
	pending := func(v string) bool {
		v = strings.ToUpper(strings.TrimSpace(v))
		return v == "" || v == "UNKNOWN"
	}
	return pending(st.MergeStateStatus) && pending(st.Mergeable)
}

// refreshTrackedMergeStatus calculates merge status for one open PR and
// retains it only when the head and base tip are unchanged across the
// calculation. Inactive projects are skipped. Merged and closed PRs are not
// passed here. acceptStale stores a base tip a merge already superseded;
// only the last attempt after a merge does that, so a sibling whose base
// never moved is not left on "calculating" until the next poll.
func (b *Bot) refreshTrackedMergeStatus(ctx context.Context, project, repoDir, selector string, info ghpr.Info, pr sessionstore.TrackedPR, acceptStale bool, gen uint64) {
	if b == nil || strings.TrimSpace(selector) == "" {
		return
	}
	if b.cfg != nil && b.cfg.ProjectDisabled(project) {
		return
	}
	owner, repo, number := info.Owner, info.Repo, info.Number
	if owner == "" {
		owner = pr.Owner
	}
	if repo == "" {
		repo = pr.Repo
	}
	if number <= 0 {
		number = pr.Number
	}
	if number <= 0 || strings.TrimSpace(owner) == "" || strings.TrimSpace(repo) == "" {
		return
	}
	run := b.ghRun()
	before, err := ghpr.ViewUpstreamWith(ctx, run, repoDir, selector)
	if err != nil {
		log.Printf("pr-status: merge upstream pr=%s: %v", selector, err)
		return
	}
	if strings.TrimSpace(before.HeadSHA) == "" || strings.TrimSpace(before.BaseTip) == "" {
		return
	}
	calculated, err := ghpr.ViewMergeStatusWith(ctx, run, repoDir, selector)
	if err != nil {
		log.Printf("pr-status: merge status pr=%s: %v", selector, err)
		return
	}
	// GitHub starts the mergeability job on the first read and often answers
	// UNKNOWN. One more read in this attempt is what turns "calculating" into
	// a status, instead of waiting for the next poll.
	if mergeStatusUnresolved(calculated) {
		again, retryErr := ghpr.ViewMergeStatusWith(ctx, run, repoDir, selector)
		if retryErr != nil {
			log.Printf("pr-status: merge status retry pr=%s: %v", selector, retryErr)
		} else {
			calculated = again
		}
	}
	after, err := ghpr.ViewUpstreamWith(ctx, run, repoDir, selector)
	if err != nil {
		log.Printf("pr-status: merge upstream pr=%s: %v", selector, err)
		return
	}
	// A move during the calculation means the result is not the current
	// upstream, even when the response names the commits it saw.
	if !calculated.Current(before.HeadSHA, before.BaseTip) || !calculated.Current(after.HeadSHA, after.BaseTip) {
		return
	}
	b.rememberMergeStatus(owner, repo, number, calculated, after.HeadSHA, after.BaseTip, acceptStale, gen)
}

const siblingMergeAttempts = 4

// siblingMergeRetry is the pause between checks while GitHub still reports
// the pre-merge base tip. The merge API returns before every other open PR's
// baseRefOid moves. Tests set this to 0.
var siblingMergeRetry = time.Second

// scheduleSiblingMergeStatus recalculates mergeability for other open PRs on
// owner/repo after merged landed. The cache for those PRs is dropped first:
// it still matches the stored base tip, so the ship board would keep showing
// the pre-merge answer until the next poll. The work does not block the
// caller. Closing a PR does not call this.
func (b *Bot) scheduleSiblingMergeStatus(owner, repo string, merged int) {
	if b == nil || merged <= 0 {
		return
	}
	jobs := b.siblingMergeJobs(owner, repo, merged)
	if len(jobs) == 0 {
		return
	}
	for i := range jobs {
		o, r, n := jobs[i].info.Owner, jobs[i].info.Repo, jobs[i].info.Number
		// Another session (or the poller, racing the web button) can observe
		// the same merge after the first pass stored the new tip. Dropping
		// that tip and then giving up would clear the superseded-base set.
		if b.postMergeCached(o, r, n) {
			jobs[i].confirmFresh = true
			continue
		}
		jobs[i].gen = b.supersedeMergeStatus(o, r, n, jobs[i].sessionBases, false)
	}
	log.Printf("pr-status: %s/%s#%d merged; recalculating %d other open PR(s)", owner, repo, merged, len(jobs))
	b.drainWG.Go(func() {
		b.refreshSiblingMergeStatuses(b.bgContext(), jobs)
	})
}

func (b *Bot) siblingMergeJobs(owner, repo string, merged int) []mergeStatusJob {
	if b == nil || b.sessions == nil {
		return nil
	}
	owner = strings.TrimSpace(owner)
	repo = strings.TrimSpace(repo)
	if owner == "" || repo == "" || merged <= 0 {
		return nil
	}
	index := map[string]int{}
	var jobs []mergeStatusJob
	for _, listed := range b.sessions.List() {
		e, ok := b.sessions.Get(listed.ThreadID)
		if !ok {
			continue
		}
		if b.cfg != nil && b.cfg.ProjectDisabled(e.Project) {
			continue
		}
		e.NormalizePRs()
		for _, pr := range e.PRs {
			if ghpr.IsTerminal(pr.State) {
				continue
			}
			pr.FillOwnerRepoFromURL()
			if pr.Number <= 0 || pr.Number == merged {
				continue
			}
			if !strings.EqualFold(pr.Owner, owner) || !strings.EqualFold(pr.Repo, repo) {
				continue
			}
			key := mergeStatusKey(pr.Owner, pr.Repo, pr.Number)
			if i, ok := index[key]; ok {
				if base := strings.TrimSpace(pr.BaseSHA); base != "" {
					jobs[i].sessionBases = append(jobs[i].sessionBases, base)
				}
				continue
			}
			sel := prViewSelector(pr)
			if sel == "" {
				continue
			}
			var bases []string
			if base := strings.TrimSpace(pr.BaseSHA); base != "" {
				bases = append(bases, base)
			}
			index[key] = len(jobs)
			jobs = append(jobs, mergeStatusJob{
				project:  e.Project,
				repoDir:  b.prViewCwd(e),
				selector: sel,
				info: ghpr.Info{
					Owner: pr.Owner, Repo: pr.Repo, Number: pr.Number,
					URL: pr.URL, HeadSHA: pr.HeadSHA, BaseSHA: pr.BaseSHA, State: pr.State,
				},
				pr:           pr,
				sessionBases: bases,
			})
		}
	}
	return jobs
}

func (b *Bot) refreshSiblingMergeStatuses(ctx context.Context, jobs []mergeStatusJob) {
	if b == nil || len(jobs) == 0 || ctx.Err() != nil {
		return
	}
	ch := make(chan mergeStatusJob, len(jobs))
	for _, job := range jobs {
		ch <- job
	}
	close(ch)
	var wg sync.WaitGroup
	for range min(len(jobs), mergeStatusParallel) {
		wg.Go(func() {
			for job := range ch {
				b.refreshSiblingMergeStatus(ctx, job)
			}
		})
	}
	wg.Wait()
}

func (b *Bot) refreshSiblingMergeStatus(ctx context.Context, job mergeStatusJob) {
	owner, repo, number := job.info.Owner, job.info.Repo, job.info.Number
	if number <= 0 {
		owner, repo, number = job.pr.Owner, job.pr.Repo, job.pr.Number
	}
	if job.confirmFresh {
		// The cached tip is already a post-merge answer. Invalidate it only
		// when GitHub's base has moved past it (a later merge). Returning
		// here must not release: this pass has not superseded anything.
		if !b.siblingBaseAdvanced(ctx, job, owner, repo, number) {
			return
		}
		job.gen = b.supersedeMergeStatus(owner, repo, number, job.sessionBases, true)
	}
	// Drop the superseded-tip set once this pass finishes, unless a post-merge
	// tip is cached. Leaving it set after a failed or unchanged pass would
	// reject every later poll of that same tip and the row would stay on
	// "calculating". A pass that stored a new tip keeps the set so a poll
	// that sampled the pre-merge base cannot overwrite it.
	defer b.releaseMergeStale(owner, repo, number, job.gen)
	if !b.hasStaleMergeBase(owner, repo, number) {
		b.calculateSiblingMergeStatus(ctx, job, owner, repo, number, false)
		return
	}
	for attempt := range siblingMergeAttempts {
		if ctx.Err() != nil {
			return
		}
		if attempt > 0 && !sleepCtx(ctx, siblingMergeRetry) {
			return
		}
		last := attempt == siblingMergeAttempts-1
		if !last {
			pctx, cancel := context.WithTimeout(ctx, mergeStatusTimeout)
			up, err := ghpr.ViewUpstreamWith(pctx, b.ghRun(), job.repoDir, job.selector)
			cancel()
			if err != nil {
				log.Printf("pr-status: sibling merge upstream pr=%s: %v", job.selector, err)
				continue
			}
			if b.mergeBaseSuperseded(owner, repo, number, up.BaseTip) {
				continue
			}
		}
		if b.calculateSiblingMergeStatus(ctx, job, owner, repo, number, last) {
			return
		}
	}
}

// calculateSiblingMergeStatus runs one calculation and, when it is retained,
// writes the base tip onto sessions that still have this head. acceptStale
// keeps a tip a merge superseded so the last attempt can restore a PR whose
// base did not move. It reports whether a status was retained.
func (b *Bot) calculateSiblingMergeStatus(ctx context.Context, job mergeStatusJob, owner, repo string, number int, acceptStale bool) bool {
	if job.gen != 0 && !b.mergeGenIs(owner, repo, number, job.gen) {
		return false
	}
	jctx, cancel := context.WithTimeout(ctx, mergeStatusTimeout)
	defer cancel()
	b.refreshTrackedMergeStatus(jctx, job.project, job.repoDir, job.selector, job.info, job.pr, acceptStale, job.gen)
	if job.gen != 0 && !b.mergeGenIs(owner, repo, number, job.gen) {
		return false
	}
	st, ok := b.storedMergeStatus(owner, repo, number)
	if !ok {
		return false
	}
	if !acceptStale && b.mergeBaseSuperseded(owner, repo, number, st.BaseTip) {
		return false
	}
	b.stampTrackedBase(owner, repo, number, st.HeadSHA, st.BaseTip)
	log.Printf("pr-status: merge status after merge pr=%s/%s#%d base=%s status=%s",
		owner, repo, number, st.BaseTip, st.MergeStateStatus)
	return true
}

// siblingBaseAdvanced reports whether GitHub's base has moved past the
// post-merge tip already cached for this PR. A probe that still names that
// tip is the same merge observed again. A superseded tip is GitHub lag.
func (b *Bot) siblingBaseAdvanced(ctx context.Context, job mergeStatusJob, owner, repo string, number int) bool {
	for attempt := range siblingMergeAttempts {
		if ctx.Err() != nil {
			return false
		}
		if attempt > 0 && !sleepCtx(ctx, siblingMergeRetry) {
			return false
		}
		pctx, cancel := context.WithTimeout(ctx, mergeStatusTimeout)
		up, err := ghpr.ViewUpstreamWith(pctx, b.ghRun(), job.repoDir, job.selector)
		cancel()
		if err != nil {
			log.Printf("pr-status: sibling merge upstream pr=%s: %v", job.selector, err)
			continue
		}
		tip := strings.TrimSpace(up.BaseTip)
		if tip == "" {
			continue
		}
		st, ok := b.storedMergeStatus(owner, repo, number)
		if !ok {
			return true
		}
		if sameMergeTip(tip, st.BaseTip) && !b.mergeBaseSuperseded(owner, repo, number, st.BaseTip) {
			return false
		}
		if !b.mergeBaseSuperseded(owner, repo, number, tip) {
			return true
		}
	}
	return false
}

// supersedeMergeStatus drops a cached merge status and records the tips a
// later calculation must not treat as current. The cached tip and every
// session tip are recorded: the board can be matching either. An empty tip
// is not a superseded base. force drops a tip this merge already accepted,
// used when GitHub's base has moved past it. Without force, that tip stays
// so a second observation of the same merge cannot tombstone the answer and
// then clear the superseded-base set.
// The returned generation is what this pass must present to store a result.
func (b *Bot) supersedeMergeStatus(owner, repo string, number int, sessionBases []string, force bool) uint64 {
	if b == nil || number <= 0 {
		return 0
	}
	key := mergeStatusKey(owner, repo, number)
	b.mergeMu.Lock()
	defer b.mergeMu.Unlock()
	if b.mergeGen == nil {
		b.mergeGen = map[string]uint64{}
	}
	b.mergeGen[key]++
	gen := b.mergeGen[key]
	hadStale := len(b.mergeStale[key]) > 0
	mark := func(base string) {
		base = strings.ToLower(strings.TrimSpace(base))
		if base == "" {
			return
		}
		if b.mergeStale == nil {
			b.mergeStale = map[string]map[string]struct{}{}
		}
		set := b.mergeStale[key]
		if set == nil {
			set = map[string]struct{}{}
			b.mergeStale[key] = set
		}
		set[base] = struct{}{}
	}
	kept := ""
	if st, ok := b.mergeStatus[key]; ok {
		drop := force || !hadStale || strings.TrimSpace(st.BaseTip) == "" || mergeBaseIsStale(b.mergeStale, key, st.BaseTip)
		if drop {
			mark(st.BaseTip)
			delete(b.mergeStatus, key)
			b.mergeRev++
		} else {
			kept = st.BaseTip
		}
	}
	for _, base := range sessionBases {
		if kept != "" && sameMergeTip(base, kept) {
			continue
		}
		mark(base)
	}
	return gen
}

func (b *Bot) releaseMergeStale(owner, repo string, number int, gen uint64) {
	if b == nil || number <= 0 || gen == 0 {
		return
	}
	key := mergeStatusKey(owner, repo, number)
	b.mergeMu.Lock()
	defer b.mergeMu.Unlock()
	if b.mergeGen[key] != gen {
		return
	}
	if st, ok := b.mergeStatus[key]; ok && !mergeBaseIsStale(b.mergeStale, key, st.BaseTip) {
		return
	}
	delete(b.mergeStale, key)
}

// postMergeCached reports a stored status whose base this merge has not
// superseded. The stale set being non-empty is what makes it post-merge:
// the first observation has nothing superseded yet and must still drop it.
func (b *Bot) postMergeCached(owner, repo string, number int) bool {
	if b == nil || number <= 0 {
		return false
	}
	key := mergeStatusKey(owner, repo, number)
	b.mergeMu.Lock()
	defer b.mergeMu.Unlock()
	st, ok := b.mergeStatus[key]
	if !ok || len(b.mergeStale[key]) == 0 {
		return false
	}
	return !mergeBaseIsStale(b.mergeStale, key, st.BaseTip)
}

func (b *Bot) mergeGenIs(owner, repo string, number int, gen uint64) bool {
	if b == nil || number <= 0 {
		return false
	}
	b.mergeMu.Lock()
	defer b.mergeMu.Unlock()
	return b.mergeGen[mergeStatusKey(owner, repo, number)] == gen
}

func (b *Bot) hasStaleMergeBase(owner, repo string, number int) bool {
	if b == nil || number <= 0 {
		return false
	}
	b.mergeMu.Lock()
	defer b.mergeMu.Unlock()
	return len(b.mergeStale[mergeStatusKey(owner, repo, number)]) > 0
}

func (b *Bot) mergeBaseSuperseded(owner, repo string, number int, base string) bool {
	if b == nil || number <= 0 {
		return false
	}
	b.mergeMu.Lock()
	defer b.mergeMu.Unlock()
	return mergeBaseIsStale(b.mergeStale, mergeStatusKey(owner, repo, number), base)
}

func sameMergeTip(a, b string) bool {
	a = strings.TrimSpace(a)
	b = strings.TrimSpace(b)
	return a != "" && strings.EqualFold(a, b)
}

func mergeBaseIsStale(stale map[string]map[string]struct{}, key, base string) bool {
	base = strings.ToLower(strings.TrimSpace(base))
	if base == "" || len(stale[key]) == 0 {
		return false
	}
	_, ok := stale[key][base]
	return ok
}

func (b *Bot) storedMergeStatus(owner, repo string, number int) (ghpr.MergeStatus, bool) {
	if b == nil || number <= 0 {
		return ghpr.MergeStatus{}, false
	}
	b.mergeMu.Lock()
	defer b.mergeMu.Unlock()
	st, ok := b.mergeStatus[mergeStatusKey(owner, repo, number)]
	return st, ok
}

// stampTrackedBase writes base onto every session tracking owner/repo#number
// whose head is still head. A session whose head moved keeps its own tip.
// UpdatedAt is left alone: this is not a turn.
func (b *Bot) stampTrackedBase(owner, repo string, number int, head, base string) {
	if b == nil || b.sessions == nil || number <= 0 {
		return
	}
	head = strings.TrimSpace(head)
	base = strings.TrimSpace(base)
	if head == "" || base == "" {
		return
	}
	for _, listed := range b.sessions.List() {
		e, ok := b.sessions.Get(listed.ThreadID)
		if !ok {
			continue
		}
		e.NormalizePRs()
		var key string
		for _, pr := range e.PRs {
			if !prMatches(pr, owner, repo, number) {
				continue
			}
			if !strings.EqualFold(strings.TrimSpace(pr.HeadSHA), head) ||
				strings.EqualFold(strings.TrimSpace(pr.BaseSHA), base) {
				break
			}
			key = pr.PRKey()
			break
		}
		if key == "" {
			continue
		}
		id := listed.ThreadID
		wantHead, wantBase := head, base
		if _, _, err := b.sessions.Patch(id, func(ent *sessionstore.Entry) {
			ent.NormalizePRs()
			ent.PatchPR(key, func(p *sessionstore.TrackedPR) {
				if strings.EqualFold(strings.TrimSpace(p.HeadSHA), wantHead) {
					p.BaseSHA = wantBase
				}
			})
		}); err != nil {
			log.Printf("pr-status: stamp base %s/%s#%d thread=%s: %v", owner, repo, number, id, err)
		}
	}
}
