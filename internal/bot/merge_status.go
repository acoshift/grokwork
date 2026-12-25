package bot

import (
	"context"
	"errors"
	"fmt"
	"log"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/acoshift/grokwork/internal/ghpr"
	"github.com/acoshift/grokwork/internal/gitworktree"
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

// refreshStoredMergeStatuses calculates merge status for open PRs from the
// head and base already stored on the session. It does not call gh. A disabled
// project, a busy thread, a terminal PR, or a PR missing either tip is skipped.
// A status already calculated for those tips is skipped. Returns how many
// calculations were started.
func (b *Bot) refreshStoredMergeStatuses(ctx context.Context) int {
	if b == nil || ctx.Err() != nil {
		return 0
	}
	b.mergeFillMu.Lock()
	defer b.mergeFillMu.Unlock()
	if ctx.Err() != nil {
		return 0
	}
	return b.runStoredMergeJobsLocked(ctx, b.storedMergeJobs())
}

// runStoredMergeJobs calculates the given jobs. Already-current tips are
// skipped. Safe to overlap a poll: the fill lock makes one pass wait.
func (b *Bot) runStoredMergeJobs(ctx context.Context, jobs []mergeStatusJob) int {
	if b == nil || len(jobs) == 0 || ctx.Err() != nil {
		return 0
	}
	b.mergeFillMu.Lock()
	defer b.mergeFillMu.Unlock()
	return b.runStoredMergeJobsLocked(ctx, jobs)
}

func (b *Bot) runStoredMergeJobsLocked(ctx context.Context, jobs []mergeStatusJob) int {
	if ctx.Err() != nil || len(jobs) == 0 {
		return 0
	}
	pending := make([]mergeStatusJob, 0, len(jobs))
	for _, job := range jobs {
		if b.mergeStatusCurrent(job) {
			continue
		}
		pending = append(pending, job)
	}
	if len(pending) == 0 {
		return 0
	}
	log.Printf("pr-status: merge status from stored tips count=%d", len(pending))
	ch := make(chan mergeStatusJob, len(pending))
	for _, job := range pending {
		ch <- job
	}
	close(ch)
	b.runMergeStatusJobs(ctx, ch)
	return len(pending)
}

// storedMergeJobs is every open PR whose stored head and base still need a
// merge status. Two sessions tracking one PR produce one job.
func (b *Bot) storedMergeJobs() []mergeStatusJob {
	if b == nil || b.sessions == nil {
		return nil
	}
	seen := map[string]struct{}{}
	var jobs []mergeStatusJob
	for _, listed := range b.sessions.List() {
		if b.isThreadBusy(listed.ThreadID) {
			continue
		}
		e := listed.Entry
		if b.cfg != nil && b.cfg.ProjectDisabled(e.Project) {
			continue
		}
		e.NormalizePRs()
		for _, pr := range e.PRs {
			if ghpr.IsTerminal(pr.State) {
				continue
			}
			pr.FillOwnerRepoFromURL()
			head := strings.TrimSpace(pr.HeadSHA)
			base := strings.TrimSpace(pr.BaseSHA)
			if pr.Number <= 0 || head == "" || base == "" || pr.Owner == "" || pr.Repo == "" {
				continue
			}
			key := mergeStatusKey(pr.Owner, pr.Repo, pr.Number)
			if _, ok := seen[key]; ok {
				continue
			}
			seen[key] = struct{}{}
			sel := prViewSelector(pr)
			if sel == "" {
				continue
			}
			job := mergeStatusJob{
				project: e.Project,
				// The worker resolves this to a checkout (mergeCheckout). Not
				// here: that runs git once per candidate folder, and bot.New
				// waits for this list before the web UI can listen.
				repoDir:  b.prViewCwd(e),
				selector: sel,
				info: ghpr.Info{
					Owner: pr.Owner, Repo: pr.Repo, Number: pr.Number,
					URL: pr.URL, HeadSHA: head, BaseRef: pr.BaseRef, BaseSHA: base, State: pr.State,
				},
				pr: pr,
			}
			if b.mergeStatusCurrent(job) {
				continue
			}
			jobs = append(jobs, job)
		}
	}
	return jobs
}

// mergeStatusCurrent reports a retained status calculated against this job's
// head and base. The poll uses it to skip a PR whose tips have not moved.
func (b *Bot) mergeStatusCurrent(job mergeStatusJob) bool {
	owner, repo, number := mergeJobIdentity(job)
	head, base := mergeJobTips(job)
	if number <= 0 || head == "" || base == "" {
		return false
	}
	_, ok := b.CurrentMergeStatus(owner, repo, number, head, base)
	return ok
}

func mergeJobIdentity(job mergeStatusJob) (owner, repo string, number int) {
	owner, repo, number = job.info.Owner, job.info.Repo, job.info.Number
	if owner == "" {
		owner = job.pr.Owner
	}
	if repo == "" {
		repo = job.pr.Repo
	}
	if number <= 0 {
		number = job.pr.Number
	}
	return owner, repo, number
}

func mergeJobTips(job mergeStatusJob) (head, base string) {
	head = strings.TrimSpace(job.info.HeadSHA)
	if head == "" {
		head = strings.TrimSpace(job.pr.HeadSHA)
	}
	base = strings.TrimSpace(job.info.BaseSHA)
	if base == "" {
		base = strings.TrimSpace(job.pr.BaseSHA)
	}
	return head, base
}

func mergeJobBaseRef(job mergeStatusJob) string {
	if ref := strings.TrimSpace(job.info.BaseRef); ref != "" {
		return ref
	}
	return strings.TrimSpace(job.pr.BaseRef)
}

// refreshTrackedMergeStatus decides DIRTY, BEHIND, or CLEAN for one open PR
// from the commits the poll already named. It does not call gh. Inactive
// projects are skipped. Merged and closed PRs are not passed here.
// acceptStale stores a base tip a merge already superseded; only the last
// attempt after a merge does that, so a sibling whose base never moved is
// not left on "calculating" until the next poll.
// Reviews and required checks stay on the poll's gh pr view and gh pr checks.
// The merge button does not ask GitHub for mergeability. Protection is
// enforced by the REST merge call.
func (b *Bot) refreshTrackedMergeStatus(ctx context.Context, project, repoDir, selector string, info ghpr.Info, pr sessionstore.TrackedPR, acceptStale bool, gen uint64) {
	if b == nil {
		return
	}
	if b.cfg != nil && b.cfg.ProjectDisabled(project) {
		return
	}
	job := mergeStatusJob{info: info, pr: pr}
	owner, repo, number := mergeJobIdentity(job)
	head, reported := mergeJobTips(job)
	if number <= 0 || strings.TrimSpace(owner) == "" || strings.TrimSpace(repo) == "" || head == "" || reported == "" {
		return
	}
	repoDir = b.mergeCheckout(ctx, project, repoDir, owner, repo)
	base := b.resolveMergeBase(ctx, repoDir, mergeJobBaseRef(job), reported)
	if base == "" {
		return
	}
	calculated, err := b.mergeCommitStatus(ctx, project, repoDir, base, head)
	if err != nil {
		log.Printf("pr-status: merge status pr=%s: %v", selector, err)
		return
	}
	if b.rememberMergeStatus(owner, repo, number, calculated, head, base, acceptStale, gen) && !sameMergeTip(base, reported) {
		b.stampTrackedBase(owner, repo, number, head, base)
	}
}

// resolveMergeBase is the commit merge status is calculated against.
// reported is GitHub's baseRefOid. GitHub leaves that oid at an older commit
// until it next updates the pull request. When that commit is an ancestor of
// the local origin/<branch> tip, the branch has moved and the tip is the base.
// A local checkout that is behind reported keeps reported: the fetch has not
// caught the branch yet, and substituting the older tip would hide that.
func (b *Bot) resolveMergeBase(ctx context.Context, repoDir, branch, reported string) string {
	reported = strings.TrimSpace(reported)
	branch = strings.TrimSpace(branch)
	repoDir = strings.TrimSpace(repoDir)
	if b == nil || branch == "" || repoDir == "" {
		return reported
	}
	tip, err := b.readBaseTip(ctx, repoDir, branch)
	tip = strings.TrimSpace(tip)
	if err != nil || tip == "" {
		return reported
	}
	if reported == "" || sameMergeTip(tip, reported) {
		return tip
	}
	older, err := b.baseIsAncestor(ctx, repoDir, reported, tip)
	if err != nil || !older {
		return reported
	}
	return tip
}

// AlignMergeBaseSHA is resolveMergeBase for a page that just read GitHub.
// repoDir may be empty; the catalog checkout is used when the session's
// project no longer names one.
func (b *Bot) AlignMergeBaseSHA(ctx context.Context, project, repoDir, owner, repo, branch, reported string) string {
	if b == nil {
		return strings.TrimSpace(reported)
	}
	dir := b.mergeCheckout(ctx, project, repoDir, owner, repo)
	return b.resolveMergeBase(ctx, dir, branch, reported)
}

// alignMergeBase rewrites info.BaseSHA when GitHub's baseRefOid is an older
// commit on the base branch. A merged or closed pull request keeps the oid
// GitHub reported: that base is history, not a branch to merge into.
func (b *Bot) alignMergeBase(ctx context.Context, project, repoDir string, info *ghpr.Info) {
	if b == nil || info == nil || ghpr.IsTerminal(info.State) {
		return
	}
	owner, repo := strings.TrimSpace(info.Owner), strings.TrimSpace(info.Repo)
	if owner == "" || repo == "" {
		if parsed := ghpr.ParseGitHubPRURLs(info.URL); len(parsed) > 0 {
			owner, repo = parsed[0].Owner, parsed[0].Repo
		}
	}
	info.BaseSHA = b.AlignMergeBaseSHA(ctx, project, repoDir, owner, repo, info.BaseRef, info.BaseSHA)
}

func (b *Bot) baseIsAncestor(ctx context.Context, repo, ancestor, descendant string) (bool, error) {
	if b != nil && b.commitAncestor != nil {
		return b.commitAncestor(ctx, repo, ancestor, descendant)
	}
	return gitworktree.IsAncestor(ctx, repo, ancestor, descendant)
}

// mergeCommitStatus merges head into base with git. When the commits are not
// in the checkout yet, it fetches once — Grok Origin first when that project
// prefers it — and retries. A test-injected merger is not fetched for.
func (b *Bot) mergeCommitStatus(ctx context.Context, project, repoDir, base, head string) (ghpr.MergeStatus, error) {
	st, err := b.mergeStatusFromGit(ctx, repoDir, base, head)
	if err != nil && b.mergeCommits == nil && errors.Is(err, gitworktree.ErrCommitsMissing) {
		b.fetchMergeRepoThrottled(ctx, project, repoDir)
		if again, err2 := b.mergeStatusFromGit(ctx, repoDir, base, head); err2 == nil {
			st, err = again, nil
		} else {
			err = err2
		}
	}
	return st, err
}

// mergeStatusFromGit merges the two commits with git and does not fetch.
// The poll fetches once and retries. The merge button does not: a missing
// object must not turn the click into a GitHub fetch.
func (b *Bot) mergeStatusFromGit(ctx context.Context, repoDir, base, head string) (ghpr.MergeStatus, error) {
	call := gitworktree.CommitMergeStatus
	if b != nil && b.mergeCommits != nil {
		call = b.mergeCommits
	}
	st, err := call(ctx, repoDir, base, head)
	if err != nil {
		return ghpr.MergeStatus{}, err
	}
	return ghpr.MergeStatus{
		HeadSHA:          head,
		BaseTip:          base,
		Mergeable:        st.Mergeable,
		MergeStateStatus: st.MergeStateStatus,
	}, nil
}

// OfflineMergeDetail is the merge button's picture of a pull request.
// It does not call gh. State, draft, review, and checks come from a tracked
// session. DIRTY, BEHIND, and CLEAN come from the git cache, or from git when
// the cache misses and both tips are known. A pull request we do not track
// is a zero detail, and the caller still runs the merge.
func (b *Bot) OfflineMergeDetail(ctx context.Context, project, repoDir, owner, repo string, number int) ghpr.PRDetail {
	var d ghpr.PRDetail
	if pr, ok := b.trackedMergePR(project, owner, repo, number); ok {
		d.Number = pr.Number
		d.URL = pr.URL
		d.Title = pr.Title
		d.State = pr.State
		d.IsDraft = pr.IsDraft
		d.ReviewDecision = pr.Review
		d.HeadSHA = pr.HeadSHA
		d.HeadRef = pr.HeadRef
		d.BaseRef = pr.BaseRef
		d.BaseSHA = pr.BaseSHA
		d.Checks = pr.Checks
		d.Owner = pr.Owner
		d.Repo = pr.Repo
		d.CreatedAt = pr.CreatedAt
	}
	if b == nil || number <= 0 {
		return d
	}
	head := strings.TrimSpace(d.HeadSHA)
	dir := b.mergeCheckout(ctx, project, repoDir, owner, repo)
	base := b.resolveMergeBase(ctx, dir, d.BaseRef, d.BaseSHA)
	d.BaseSHA = base
	repoDir = dir
	if st, ok := b.CurrentMergeStatus(owner, repo, number, head, base); ok {
		d.Mergeable = st.Mergeable
		d.MergeStateStatus = st.MergeStateStatus
		return d
	}
	if head == "" || base == "" {
		return d
	}
	gctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	st, err := b.mergeStatusFromGit(gctx, dir, base, head)
	if err != nil {
		return d
	}
	b.rememberMergeStatus(owner, repo, number, st, head, base, false, 0)
	d.Mergeable = st.Mergeable
	d.MergeStateStatus = st.MergeStateStatus
	return d
}

func (b *Bot) trackedMergePR(project, owner, repo string, number int) (sessionstore.TrackedPR, bool) {
	if b == nil || b.sessions == nil || number <= 0 {
		return sessionstore.TrackedPR{}, false
	}
	project = strings.TrimSpace(project)
	var found sessionstore.TrackedPR
	var have bool
	for _, listed := range b.sessions.List() {
		if project != "" && !strings.EqualFold(listed.Project, project) {
			continue
		}
		e := listed.Entry
		e.NormalizePRs()
		for _, pr := range e.PRs {
			pr.FillOwnerRepoFromURL()
			if pr.Number != number || !strings.EqualFold(pr.Owner, owner) || !strings.EqualFold(pr.Repo, repo) {
				continue
			}
			if !have || preferTrackedMergePR(found, pr) {
				found = pr
				have = true
			}
		}
	}
	return found, have
}

func preferTrackedMergePR(cur, next sessionstore.TrackedPR) bool {
	curOpen := !ghpr.IsTerminal(cur.State)
	nextOpen := !ghpr.IsTerminal(next.State)
	if nextOpen != curOpen {
		return nextOpen
	}
	curTips := strings.TrimSpace(cur.HeadSHA) != "" && strings.TrimSpace(cur.BaseSHA) != ""
	nextTips := strings.TrimSpace(next.HeadSHA) != "" && strings.TrimSpace(next.BaseSHA) != ""
	if nextTips != curTips {
		return nextTips
	}
	return strings.TrimSpace(cur.Checks) == "" && strings.TrimSpace(next.Checks) != ""
}

// mergeFetchGap is how often one checkout is fetched to fill commits the
// merge checker does not have yet.
const mergeFetchGap = 30 * time.Second

func (b *Bot) fetchMergeRepoThrottled(ctx context.Context, project, repoDir string) {
	repoDir = strings.TrimSpace(repoDir)
	if repoDir == "" {
		return
	}
	b.mergeFetchMu.Lock()
	if last, ok := b.mergeFetched[repoDir]; ok && time.Since(last) < mergeFetchGap {
		b.mergeFetchMu.Unlock()
		return
	}
	if b.mergeFetched == nil {
		b.mergeFetched = map[string]time.Time{}
	}
	b.mergeFetched[repoDir] = time.Now()
	b.mergeFetchMu.Unlock()
	if err := b.fetchMergeRepo(ctx, project, repoDir); err != nil && ctx.Err() == nil {
		log.Printf("pr-status: merge fetch project=%s: %v", project, err)
	}
}

func (b *Bot) fetchMergeRepo(ctx context.Context, project, repoDir string) error {
	repoDir = strings.TrimSpace(repoDir)
	if repoDir == "" {
		return fmt.Errorf("no checkout")
	}
	opts := gitworktree.FetchOpts{}
	if b.cfg != nil {
		g := b.cfg.GrokOriginSettingsForPath(repoDir)
		if strings.TrimSpace(project) != "" {
			g = b.cfg.ProjectGrokOriginSettings(project)
		}
		opts.PreferGrokOrigin = g.Prefer
		opts.GrokOriginRepo = g.Repo
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	_, err := runRepoFetch(ctx, repoDir, opts)
	return err
}

// mergeCheckout is the git directory merge-tree runs in. A session worktree
// wins. An imported PR has none, so a multi-repo project resolves to the
// catalog checkout instead of the folder that contains it.
func (b *Bot) mergeCheckout(ctx context.Context, project, dir, owner, repo string) string {
	if dirs := b.projectRepoDirs(project); len(dirs) > 1 {
		// The session's own checkout can be of another repository.
		if local := gitworktree.FindRepoCheckout(ctx, dirs, owner, repo); local != "" {
			return local
		}
	}
	if gitworktree.IsRepo(dir) {
		return dir
	}
	if b == nil || b.cfg == nil {
		return dir
	}
	if root, ok := b.cfg.ProjectPath(project); ok {
		local, err := gitworktree.ResolveLocalRepo(ctx, root, owner, repo)
		if err == nil && gitworktree.IsRepo(local) {
			return local
		}
	}
	// A session can outlive its project name (the checkout moved under
	// another project). An empty dir would run merge-tree in the bot's
	// own repository and stay on "calculating" forever.
	if local := gitworktree.FindRepoCheckout(ctx, b.projectCheckoutRoots(), owner, repo); local != "" {
		return local
	}
	return dir
}

func (b *Bot) projectCheckoutRoots() []string {
	if b == nil || b.cfg == nil {
		return nil
	}
	names := b.cfg.ProjectNames()
	roots := make([]string, 0, len(names))
	for _, name := range names {
		root, ok := b.cfg.ProjectPath(name)
		if !ok || strings.TrimSpace(root) == "" {
			continue
		}
		roots = append(roots, root)
	}
	return roots
}

func (b *Bot) readBaseTip(ctx context.Context, repo, branch string) (string, error) {
	if b != nil && b.baseRefTip != nil {
		return b.baseRefTip(ctx, repo, branch)
	}
	return gitworktree.LocalBaseTip(ctx, repo, branch)
}

const siblingMergeAttempts = 4

// siblingMergeRetry is the pause between reads while the local base ref still
// names the pre-merge tip. A merge returns before fetch updates origin/*.
// Tests set this to 0.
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
			dir := b.mergeCheckout(b.bgContext(), e.Project, b.prViewCwd(e), pr.Owner, pr.Repo)
			jobs = append(jobs, mergeStatusJob{
				project:  e.Project,
				repoDir:  dir,
				selector: sel,
				info: ghpr.Info{
					Owner: pr.Owner, Repo: pr.Repo, Number: pr.Number,
					URL: pr.URL, HeadSHA: pr.HeadSHA, BaseRef: pr.BaseRef, BaseSHA: pr.BaseSHA, State: pr.State,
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
	// One fetch per checkout so the base ref can move before the reads.
	// Tests inject the tip and skip this. A fetch failure still reads whatever
	// is already local; the retry loop is what waits for the ref.
	if b.baseRefTip == nil {
		seen := map[string]struct{}{}
		for _, job := range jobs {
			dir := strings.TrimSpace(job.repoDir)
			if dir == "" {
				continue
			}
			if _, ok := seen[dir]; ok {
				continue
			}
			seen[dir] = struct{}{}
			b.fetchMergeRepoThrottled(ctx, job.project, dir)
		}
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
		// when the local base ref has moved past it (a later merge). Returning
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
	var seen string
	for attempt := range siblingMergeAttempts {
		if ctx.Err() != nil {
			return
		}
		if attempt > 0 && !sleepCtx(ctx, siblingMergeRetry) {
			return
		}
		last := attempt == siblingMergeAttempts-1
		tip, err := b.observeBaseTip(ctx, job)
		if err != nil || tip == "" {
			if err != nil && ctx.Err() == nil {
				log.Printf("pr-status: sibling merge base pr=%s: %v", job.selector, err)
			}
			if !last {
				continue
			}
		} else {
			seen = tip
			if !last && b.mergeBaseSuperseded(owner, repo, number, seen) {
				continue
			}
		}
		if seen == "" {
			return
		}
		job.info.BaseSHA = seen
		if b.calculateSiblingMergeStatus(ctx, job, owner, repo, number, last) {
			return
		}
	}
}

// observeBaseTip reads the local origin tip of the job's base branch.
func (b *Bot) observeBaseTip(ctx context.Context, job mergeStatusJob) (string, error) {
	ref := mergeJobBaseRef(job)
	if ref == "" {
		return "", fmt.Errorf("no base branch")
	}
	pctx, cancel := context.WithTimeout(ctx, mergeStatusTimeout)
	defer cancel()
	tip, err := b.readBaseTip(pctx, job.repoDir, ref)
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(tip), nil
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

// siblingBaseAdvanced reports whether the local base ref has moved past the
// post-merge tip already cached for this PR. A probe that still names that
// tip is the same merge observed again. A superseded tip is a fetch that has
// not caught the merge yet.
func (b *Bot) siblingBaseAdvanced(ctx context.Context, job mergeStatusJob, owner, repo string, number int) bool {
	for attempt := range siblingMergeAttempts {
		if ctx.Err() != nil {
			return false
		}
		if attempt > 0 && !sleepCtx(ctx, siblingMergeRetry) {
			return false
		}
		tip, err := b.observeBaseTip(ctx, job)
		if err != nil || tip == "" {
			if err != nil && ctx.Err() == nil {
				log.Printf("pr-status: sibling merge base pr=%s: %v", job.selector, err)
			}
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
