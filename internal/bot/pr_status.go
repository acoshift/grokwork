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
	"sync/atomic"
	"time"

	"github.com/bwmarrin/discordgo"

	"github.com/acoshift/grokwork/internal/config"
	"github.com/acoshift/grokwork/internal/ghpr"
	"github.com/acoshift/grokwork/internal/gitworktree"
	"github.com/acoshift/grokwork/internal/sessionstore"
	"github.com/acoshift/grokwork/internal/timeline"
)

// prStatusPollInterval is how often open-PR sessions are refreshed via gh.
const prStatusPollInterval = 90 * time.Second

// prImportInterval is how often the poller lists GitHub for PRs grokwork did
// not open. New human PRs can wait a few minutes; the 90s tick is for CI on
// PRs we already track.
const prImportInterval = 10 * time.Minute

// startPRStatusPoller starts the PR poller once. Uses live b.Discord() each cycle
// so web-native cleanup works before (or without) gateway ready.
func (b *Bot) startPRStatusPoller() {
	if b == nil {
		return
	}
	b.prStatusOnce.Do(func() {
		log.Printf("bg: starting pr-status poller interval=%s initial_delay=45s", prStatusPollInterval)
		// Snapshot before the goroutine. New() calls this after sessions are
		// loaded and before it returns, so a restart fills from that store
		// during the stagger. A test store is still empty here.
		initial := b.storedMergeJobs()
		go b.runPRStatusPoller(initial)
	})
}

func (b *Bot) runPRStatusPoller(initial []mergeStatusJob) {
	ctx := b.bgContext()
	log.Printf("bg: pr-status poller running (waiting 45s before first poll)")
	// Local merge status does not need GitHub. Fill the snapshotted tips
	// during the stagger so a restart is not stuck on "calculating".
	if len(initial) > 0 {
		b.drainWG.Go(func() {
			b.runStoredMergeJobs(ctx, initial)
		})
	}
	// Stagger after idle sweeper so ready is not flooded.
	if !sleepCtx(ctx, 45*time.Second) {
		log.Printf("bg: pr-status poller stopped before first poll")
		return
	}
	b.runPRStatusPollCycle("initial")

	ticker := time.NewTicker(prStatusPollInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			log.Printf("bg: pr-status poller stopped")
			return
		case <-ticker.C:
			b.runPRStatusPollCycle("tick")
		}
	}
}

func (b *Bot) runPRStatusPollCycle(reason string) {
	log.Printf("bg: pr-status poll start reason=%s", reason)
	start := time.Now()
	// Every cycle, not only the 10-minute import: a merged PR is no longer
	// listed, so a shadow of it would otherwise stay forever.
	if n := b.dropShadowImportedPRs(); n > 0 {
		log.Printf("bg: pr-status dropped %d shadow imported PR session(s)", n)
	}
	if !b.checksPollPaused() {
		b.considerGitHubBudget(b.bgContext())
	}
	imported := 0
	if !b.checksPollPaused() && b.shouldImportOpenPRs(reason, start) {
		imported = b.importOpenGitHubPRs()
		b.notePRImport(start)
	}
	stats := b.pollPRStatuses(b.Discord())
	log.Printf("bg: pr-status poll done reason=%s imported=%d sessions=%d with_pr=%d open=%d busy=%d updated=%d viewed=%d checks=%d reused=%d merge_status=%d elapsed=%s",
		reason, imported, stats.Sessions, stats.WithPR, stats.Open, stats.Busy, stats.Updated, stats.Viewed, stats.Checks, stats.Reused, stats.Merge,
		time.Since(start).Round(time.Millisecond))
	b.startQuickReviews()
	b.notifyReadyPRs()
	b.startPRChecks(time.Now())
	b.tellPREvents()
}

func (b *Bot) shouldImportOpenPRs(reason string, now time.Time) bool {
	if b == nil {
		return false
	}
	if reason == "initial" {
		return true
	}
	last := b.lastPRImportUnix.Load()
	if last == 0 {
		return true
	}
	return now.Sub(time.Unix(0, last)) >= prImportInterval
}

func (b *Bot) notePRImport(now time.Time) {
	if b == nil || now.IsZero() {
		return
	}
	b.lastPRImportUnix.Store(now.UnixNano())
}

// prPollStats summarizes one pollPRStatuses pass.
type prPollStats struct {
	Sessions int
	WithPR   int
	Open     int
	Busy     int
	Updated  int
	Viewed   int // gh pr view calls
	Checks   int // gh pr checks calls
	Reused   int // open PRs served from the last snapshot
	Merge    int // open PRs whose merge status was calculated or queued this cycle
}

// ghPollBudget is one PR poll cycle. checksStopped is set after the first
// GitHub rate-limit error so the rest of the cycle does not call gh.
// The error also starts the background pause. Later cycles stay off GitHub
// until that deadline, instead of spending the refill on the same poll.
type ghPollBudget struct {
	checksStopped atomic.Bool
	checksCalls   atomic.Int32
}

// githubRateLimitCooldown is the fallback pause when GitHub says the GraphQL
// budget is already spent and this process has not seen the window reset.
// A probe that learned resetAt pauses until then instead.
var githubRateLimitCooldown = 15 * time.Minute

// checksSettledInterval is how long a checks rollup is reused for one head.
// Pending checks (the rollup contains …) are still eligible every poll, but
// only pollChecksPerCycle of them run. A rerun on the same commit shows up
// on the next interval.
var checksSettledInterval = 10 * time.Minute

// prViewInterval is how long a successful gh pr view is reused. Pending CI
// still re-reads the pull request every poll so a new head is not stuck
// behind the interval.
var prViewInterval = 10 * time.Minute

// pollChecksPerCycle caps gh pr checks in one poll. Pending rollups go first.
var pollChecksPerCycle = 5

// githubPollReserve is the GraphQL points left for reviews, update-branch,
// and page loads. Merges use the REST core bucket and do not draw on this.
// Background polling stops until the window resets when a probe sees fewer
// than this.
const githubPollReserve = 400

type checksStamp struct {
	head string
	at   time.Time
}

func githubAPIRateLimited(err error) bool {
	if err == nil {
		return false
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "rate limit") || strings.Contains(msg, "rate-limit")
}

func (b *Bot) noteGitHubRateLimit(budget *ghPollBudget, err error) {
	if !githubAPIRateLimited(err) {
		return
	}
	until := time.Now().Add(githubRateLimitCooldown)
	if b != nil {
		if resetNano := b.githubResetUnix.Load(); resetNano > 0 {
			if reset := time.Unix(0, resetNano); reset.After(until) {
				until = reset
			}
		}
	}
	extended := b != nil && b.pauseGitHubPoll(until)
	stopped := budget != nil && budget.checksStopped.CompareAndSwap(false, true)
	if !extended && !stopped {
		return
	}
	left := githubRateLimitCooldown
	if b != nil {
		if d := b.checksPauseLeft(); d > 0 {
			left = d
		}
	}
	log.Printf("pr-status: GitHub rate limit hit; pausing background gh for %s: %v",
		left.Round(time.Second), err)
}

// pauseGitHubPoll holds background gh calls until until. A later call does not
// shorten a pause that already lasts longer. Reports whether the deadline moved.
func (b *Bot) pauseGitHubPoll(until time.Time) bool {
	if b == nil || !until.After(time.Now()) {
		return false
	}
	next := until.UnixNano()
	for {
		cur := b.githubLimitedUntil.Load()
		if cur != 0 && cur >= next {
			return false
		}
		if b.githubLimitedUntil.CompareAndSwap(cur, next) {
			return true
		}
	}
}

// allowChecks reports whether this cycle may start another gh pr checks.
// A nil budget is a direct call, outside the poll cap.
func (g *ghPollBudget) allowChecks() bool {
	if g == nil {
		return true
	}
	if g.checksStopped.Load() {
		return false
	}
	for {
		n := g.checksCalls.Load()
		if int(n) >= pollChecksPerCycle {
			return false
		}
		if g.checksCalls.CompareAndSwap(n, n+1) {
			return true
		}
	}
}

func (b *Bot) checksPauseLeft() time.Duration {
	if b == nil {
		return 0
	}
	until := b.githubLimitedUntil.Load()
	if until == 0 {
		return 0
	}
	d := time.Until(time.Unix(0, until))
	if d < 0 {
		return 0
	}
	return d
}

func (b *Bot) checksPollPaused() bool {
	return b.checksPauseLeft() > 0
}

// considerGitHubBudget reads the GraphQL window once per poll. Below the
// reserve, background gh waits until resetAt so a merge still fits.
func (b *Bot) considerGitHubBudget(ctx context.Context) {
	if b == nil || b.checksPollPaused() {
		return
	}
	rem, reset, err := ghpr.ReadGraphQLBudget(ctx, b.ghRun())
	if err != nil {
		if githubAPIRateLimited(err) {
			b.noteGitHubRateLimit(nil, err)
		} else {
			log.Printf("pr-status: graphql budget: %v", err)
		}
		return
	}
	if reset.After(time.Now()) {
		b.githubResetUnix.Store(reset.UnixNano())
	}
	if rem >= githubPollReserve {
		return
	}
	until := reset
	if !until.After(time.Now()) {
		until = time.Now().Add(githubRateLimitCooldown)
	}
	if b.pauseGitHubPoll(until) {
		log.Printf("pr-status: GitHub budget %d points left; pausing background gh for %s",
			rem, b.checksPauseLeft().Round(time.Second))
	}
}

// NotePRViewed records a successful gh pr view so the next polls and the PR
// page can reuse it until prViewInterval elapses.
func (b *Bot) NotePRViewed(owner, repo string, number int) {
	if b == nil || number <= 0 || strings.TrimSpace(owner) == "" || strings.TrimSpace(repo) == "" {
		return
	}
	b.viewMu.Lock()
	defer b.viewMu.Unlock()
	if b.viewAt == nil {
		b.viewAt = map[string]time.Time{}
	}
	b.viewAt[mergeStatusKey(owner, repo, number)] = time.Now()
}

func (b *Bot) viewFresh(owner, repo string, number int) bool {
	if b == nil || number <= 0 {
		return false
	}
	b.viewMu.Lock()
	at, ok := b.viewAt[mergeStatusKey(owner, repo, number)]
	b.viewMu.Unlock()
	return ok && time.Since(at) < prViewInterval
}

// carriedChecks is what is known of a commit whose checks were not read. The result of
// another commit says nothing about it.
func carriedChecks(stored sessionstore.TrackedPR, head string) string {
	if head != "" && stored.HeadSHA != "" && !strings.EqualFold(head, stored.HeadSHA) && !checksPending(stored.Checks) {
		return ""
	}
	return stored.Checks
}

func checksPending(checks string) bool {
	return strings.Contains(checks, "…")
}

func (b *Bot) checksAttempt(owner, repo string, number int, head string) (time.Time, bool) {
	if b == nil || number <= 0 || strings.TrimSpace(head) == "" {
		return time.Time{}, false
	}
	b.checksMu.Lock()
	defer b.checksMu.Unlock()
	st, ok := b.checksAt[mergeStatusKey(owner, repo, number)]
	if !ok || !strings.EqualFold(st.head, strings.TrimSpace(head)) {
		return time.Time{}, false
	}
	return st.at, true
}

// checksWanted is true when this poll should try gh pr checks, before the
// per-cycle cap. Pending CI is always wanted. A recent attempt, including an
// empty rollup, waits out checksSettledInterval.
func (b *Bot) checksWanted(owner, repo string, number int, head, checks string) bool {
	if checksPending(checks) {
		return true
	}
	if b.checksFresh(owner, repo, number, head, checks) {
		return false
	}
	if at, ok := b.checksAttempt(owner, repo, number, head); ok && time.Since(at) < checksSettledInterval {
		return false
	}
	return true
}

// checksSettled is true when another read cannot change the badge until the
// head moves or the interval passes. Empty means this process has not read
// checks yet. "none" means GitHub reported no checks.
func checksSettled(checks string) bool {
	c := strings.TrimSpace(checks)
	if c == "" {
		return false
	}
	if strings.EqualFold(c, "none") {
		return true
	}
	return !strings.Contains(c, "…")
}

func (b *Bot) checksFresh(owner, repo string, number int, head, checks string) bool {
	if b == nil || !checksSettled(checks) || number <= 0 {
		return false
	}
	head = strings.TrimSpace(head)
	if head == "" {
		return false
	}
	b.checksMu.Lock()
	st, ok := b.checksAt[mergeStatusKey(owner, repo, number)]
	b.checksMu.Unlock()
	if !ok || !strings.EqualFold(st.head, head) {
		return false
	}
	return time.Since(st.at) < checksSettledInterval
}

func (b *Bot) noteChecksFetched(owner, repo string, number int, head string) {
	if b == nil || number <= 0 || strings.TrimSpace(head) == "" {
		return
	}
	b.checksMu.Lock()
	defer b.checksMu.Unlock()
	if b.checksAt == nil {
		b.checksAt = map[string]checksStamp{}
	}
	b.checksAt[mergeStatusKey(owner, repo, number)] = checksStamp{
		head: strings.TrimSpace(head),
		at:   time.Now(),
	}
}

// fillPollChecks loads the checks rollup. The caller already decided this PR
// is due and fits in the cycle cap. A failed call keeps the checks already
// stored on the session and stamps the attempt so an empty rollup is not
// retried on the next 90s tick. The returned list is nil when nothing was read.
func (b *Bot) fillPollChecks(ctx context.Context, repoDir string, info *ghpr.Info, stored sessionstore.TrackedPR, budget *ghPollBudget) ([]ghpr.Check, bool) {
	if info == nil {
		return nil, false
	}
	if b.checksPollPaused() || (budget != nil && budget.checksStopped.Load()) {
		info.Checks = carriedChecks(stored, info.HeadSHA)
		return nil, false
	}
	owner, repo, number := info.Owner, info.Repo, info.Number
	if owner == "" {
		owner = stored.Owner
	}
	if repo == "" {
		repo = stored.Repo
	}
	if number <= 0 {
		number = stored.Number
	}
	head := strings.TrimSpace(info.HeadSHA)
	if head == "" {
		head = strings.TrimSpace(stored.HeadSHA)
	}
	sel := strings.TrimSpace(info.URL)
	if sel == "" {
		sel = prViewSelector(stored)
	}
	if sel == "" {
		return nil, false
	}
	list, err := ghpr.ListChecksWith(ctx, b.ghRun(), repoDir, sel)
	if err != nil {
		b.noteChecksFetched(owner, repo, number, head)
		b.noteGitHubRateLimit(budget, err)
		info.Checks = carriedChecks(stored, head)
		return nil, false
	}
	info.Checks = ghpr.SummarizeChecks(list)
	b.noteChecksFetched(owner, repo, number, head)
	b.noteTestChecks(owner, repo, number, head, list)
	return list, true
}

// pollPRStatuses refreshes session PR state (and Discord cards when s != nil).
// s may be nil: terminal cleanup and gh View still run for web-native units.
// Aborts early when the bot background context is cancelled (Stop).
func (b *Bot) pollPRStatuses(s *discordgo.Session) prPollStats {
	var stats prPollStats
	if b == nil || b.sessions == nil {
		return stats
	}
	bg := b.bgContext()
	// Tips already stored are calculated before any gh call. A rate-limited
	// view must not leave those rows on "calculating".
	stats.Merge += b.refreshStoredMergeStatuses(bg)
	budget := &ghPollBudget{}
	if left := b.checksPauseLeft(); left > 0 {
		log.Printf("pr-status: GitHub background calls paused for %s", left.Round(time.Second))
	}
	list := b.sessions.List()
	stats.Sessions = len(list)
	// A view that moved head or base is queued beside the rest of this poll,
	// outside each session's 90s view budget.
	var (
		mergeJobs chan mergeStatusJob
		mergeDone chan struct{}
		mergeSeen = map[string]struct{}{}
	)
	defer func() {
		if mergeJobs != nil {
			close(mergeJobs)
			<-mergeDone
		}
	}()
	enqueueMerge := func(job mergeStatusJob) {
		key := mergeJobKey(job.info, job.pr)
		if key == "" {
			return
		}
		if _, ok := mergeSeen[key]; ok {
			return
		}
		mergeSeen[key] = struct{}{}
		// The view that just ran already named this head and base. A cached
		// status for those commits is still the answer, so this cycle does
		// not merge the trees again. A merge on the repo drops that cache
		// first, which is what makes the sibling pass run.
		if b.mergeStatusCurrent(job) {
			return
		}
		if mergeJobs == nil {
			mergeJobs = make(chan mergeStatusJob, mergeStatusParallel)
			mergeDone = make(chan struct{})
			go func() {
				b.runMergeStatusJobs(bg, mergeJobs)
				close(mergeDone)
			}()
		}
		stats.Merge++
		mergeJobs <- job
	}
	var (
		work   []pollWork
		seen   = map[string]*pollShared{}
		stopGH bool
	)
	for _, listed := range list {
		if bg.Err() != nil {
			log.Printf("pr-status: poll aborted (stopping) after %d with_pr=%d updated=%d",
				stats.Sessions, stats.WithPR, stats.Updated)
			break
		}
		e := listed.Entry
		e.NormalizePRs()
		threadID := listed.ThreadID
		if e.HasAnyPR() {
			if n := b.dropOffCatalogPRs(threadID); n > 0 {
				e2, ok := b.sessions.Get(threadID)
				if !ok {
					continue
				}
				e = e2
				e.NormalizePRs()
			}
		}
		if !e.HasAnyPR() {
			continue
		}
		stats.WithPR++
		if b.isThreadBusy(threadID) {
			stats.Busy++
			continue
		}

		// All PRs terminal: eager worktree/session cleanup. Skip once the
		// worktree is already gone — the session is kept, so a naive loop
		// re-ran git show-ref / gh / Patch on every historical merged PR.
		if e.AllPRsTerminal() {
			if !b.worktreeCleanupPending(threadID, e) {
				continue
			}
			if err := b.cleanupWhenAllPRsDone(threadID); err != nil {
				log.Printf("pr-status: terminal cleanup thread=%s: %v", threadID, err)
				continue
			}
			stats.Updated++
			continue
		}
		// Terminal cleanup above is local for a disabled project. Open PRs are
		// not viewed or checked, so CI auto-fix does not run. The next cycle
		// includes the project once the flag is cleared.
		if b.cfg != nil && b.cfg.ProjectDisabled(e.Project) {
			continue
		}
		stats.Open++
		if stopGH || b.checksPollPaused() {
			continue
		}

		// Prefer a real git worktree; fall back to project/session path so full
		// PR URLs still work when the configured project root is a multi-repo
		// folder without its own .git (gh pr view <url> does not need a repo).
		repoDir := b.prViewCwd(e)
		for _, pr := range e.PRs {
			if stopGH {
				break
			}
			if ghpr.IsTerminal(pr.State) {
				continue // keep terminal cards as-is until all done
			}
			sel := prViewSelector(pr)
			if sel == "" {
				log.Printf("pr-status: skip thread=%s: no PR selector (need URL or number)", threadID)
				continue
			}
			sh, hitLimit := b.resolvePollPR(bg, repoDir, sel, pr, budget, seen, &stats)
			if hitLimit {
				stopGH = true
				break
			}
			if sh == nil {
				continue
			}
			work = append(work, pollWork{
				threadID: threadID,
				project:  e.Project,
				repoDir:  repoDir,
				sel:      sel,
				stored:   pr,
				shared:   sh,
			})
		}
	}
	b.runPollChecks(bg, work, budget, &stats)
	b.finishPollWork(s, bg, work, budget, enqueueMerge, &stats)
	return stats
}

// pollShared is one GitHub pull request inside a poll, shared by every session
// that tracks it so the cycle reads it once.
type pollShared struct {
	info       ghpr.Info
	stored     sessionstore.TrackedPR
	pending    bool
	triedAt    time.Time
	viewed     bool
	wantChecks bool
	fetched    bool
	checks     []ghpr.Check
	repoDir    string
	sel        string
}

type pollWork struct {
	threadID string
	project  string
	repoDir  string
	sel      string
	stored   sessionstore.TrackedPR
	shared   *pollShared
}

// resolvePollPR returns the shared snapshot for pr. hitLimit is true when
// GitHub refused the view and the rest of the cycle must stay off gh.
func (b *Bot) resolvePollPR(ctx context.Context, repoDir, sel string, pr sessionstore.TrackedPR, budget *ghPollBudget, seen map[string]*pollShared, stats *prPollStats) (*pollShared, bool) {
	pr.FillOwnerRepoFromURL()
	key := strictPRID(pr)
	if key != "" {
		if sh, ok := seen[key]; ok {
			stats.Reused++
			return sh, false
		}
	}
	if b.checksPollPaused() || (budget != nil && budget.checksStopped.Load()) {
		return nil, true
	}
	pending := checksPending(pr.Checks)
	var info ghpr.Info
	viewed := false
	if b.viewFresh(pr.Owner, pr.Repo, pr.Number) && !pending {
		info = infoFromStored(pr)
		stats.Reused++
	} else {
		callCtx, cancel := context.WithTimeout(ctx, 45*time.Second)
		var err error
		info, err = ghpr.ViewSnapshotWith(callCtx, b.ghRun(), repoDir, sel)
		cancel()
		if err != nil {
			b.noteGitHubRateLimit(budget, err)
			log.Printf("pr-status: poll pr=%s cwd=%q: %v", sel, repoDir, err)
			return nil, githubAPIRateLimited(err)
		}
		viewed = true
		stats.Viewed++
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
		b.NotePRViewed(owner, repo, number)
		if info.Owner == "" {
			info.Owner = pr.Owner
		}
		if info.Repo == "" {
			info.Repo = pr.Repo
		}
	}
	head := strings.TrimSpace(info.HeadSHA)
	if head == "" {
		head = strings.TrimSpace(pr.HeadSHA)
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
	sh := &pollShared{
		info:       info,
		stored:     pr,
		pending:    pending,
		viewed:     viewed,
		wantChecks: b.checksWanted(owner, repo, number, head, pr.Checks),
		repoDir:    repoDir,
		sel:        sel,
	}
	if at, ok := b.checksAttempt(owner, repo, number, head); ok {
		sh.triedAt = at
	}
	if key == "" {
		key = strictPRID(sessionstore.TrackedPR{Owner: owner, Repo: repo, Number: number})
	}
	if key != "" {
		seen[key] = sh
	}
	return sh, false
}

func (b *Bot) runPollChecks(ctx context.Context, work []pollWork, budget *ghPollBudget, stats *prPollStats) {
	var due []*pollShared
	seen := map[*pollShared]struct{}{}
	for _, w := range work {
		sh := w.shared
		if sh == nil || !sh.wantChecks {
			continue
		}
		if _, ok := seen[sh]; ok {
			continue
		}
		seen[sh] = struct{}{}
		due = append(due, sh)
	}
	slices.SortStableFunc(due, func(a, b *pollShared) int {
		ar, br := 1, 1
		if a.pending {
			ar = 0
		}
		if b.pending {
			br = 0
		}
		if ar != br {
			return cmp.Compare(ar, br)
		}
		return a.triedAt.Compare(b.triedAt)
	})
	for _, sh := range due {
		if b.checksPollPaused() || (budget != nil && budget.checksStopped.Load()) {
			break
		}
		if budget != nil && !budget.allowChecks() {
			break
		}
		callCtx, cancel := context.WithTimeout(ctx, 45*time.Second)
		list, ok := b.fillPollChecks(callCtx, sh.repoDir, &sh.info, sh.stored, budget)
		cancel()
		if ok {
			sh.fetched = true
			sh.checks = list
			stats.Checks++
		}
	}
}

func (b *Bot) finishPollWork(s *discordgo.Session, ctx context.Context, work []pollWork, budget *ghPollBudget, enqueue func(mergeStatusJob), stats *prPollStats) {
	threads := map[string]struct{}{}
	for _, w := range work {
		sh := w.shared
		if sh == nil {
			continue
		}
		if !sh.fetched {
			sh.info.Checks = carriedChecks(sh.stored, sh.info.HeadSHA)
		}
		b.alignMergeBase(ctx, w.project, w.repoDir, &sh.info)
		if err := b.applyPRInfo(s, w.threadID, sh.info); err != nil {
			if !errors.Is(err, errPREnded) {
				log.Printf("pr-status: apply thread=%s: %v", w.threadID, err)
			}
			continue
		}
		stats.Updated++
		if !ghpr.IsTerminal(sh.info.State) {
			var pre *[]ghpr.Check
			if sh.fetched {
				copied := slices.Clone(sh.checks)
				pre = &copied
			}
			b.maybeHandleCIFailure(s, w.threadID, sh.info, budget, pre)
			if sh.viewed {
				enqueue(mergeStatusJob{
					project:  w.project,
					repoDir:  b.mergeCheckout(ctx, w.project, w.repoDir, sh.info.Owner, sh.info.Repo),
					selector: w.sel,
					info:     sh.info,
					pr:       w.stored,
				})
			}
		}
		threads[w.threadID] = struct{}{}
	}
	for threadID := range threads {
		e2, ok := b.sessions.Get(threadID)
		if !ok {
			continue
		}
		e2.NormalizePRs()
		if e2.AllPRsTerminal() && !b.isThreadBusy(threadID) {
			if err := b.cleanupWhenAllPRsDone(threadID); err != nil {
				log.Printf("pr-status: cleanup after poll thread=%s: %v", threadID, err)
			}
		}
	}
}

func infoFromStored(pr sessionstore.TrackedPR) ghpr.Info {
	pr.FillOwnerRepoFromURL()
	return ghpr.Info{
		Number:         pr.Number,
		URL:            pr.URL,
		Title:          pr.Title,
		State:          pr.State,
		IsDraft:        pr.IsDraft,
		ReviewDecision: pr.Review,
		HeadSHA:        pr.HeadSHA,
		HeadRef:        pr.HeadRef,
		BaseRef:        pr.BaseRef,
		BaseSHA:        pr.BaseSHA,
		Checks:         pr.Checks,
		Owner:          pr.Owner,
		Repo:           pr.Repo,
		CreatedAt:      pr.CreatedAt,
		EndedAt:        pr.EndedAt,
	}
}

// refreshPRAfterTask discovers/updates PR state after a Grok run.
// Supports multiple PR URLs in the reply plus the worktree branch PR.
// s may be nil (web-native / Discord offline): session bind still runs; cards soft-skip.
// started is when the run began, which tells a PR it opened from one it only names.
func (b *Bot) refreshPRAfterTask(s *discordgo.Session, threadID, repoDir, branch, replyText string, started time.Time) {
	if threadID == "" {
		return
	}
	var prev sessionstore.Entry
	if e, ok := b.sessions.Get(threadID); ok {
		prev = e
		prev.NormalizePRs()
		if branch == "" {
			branch = e.WorktreeBranch
		}
		if repoDir == "" {
			repoDir = b.prViewCwd(e)
		}
	}
	// A citation of an upstream PR is not this project's work. Drop any that
	// an earlier run already bound before this refresh looks at the reply.
	if n := b.dropOffCatalogPRs(threadID); n > 0 {
		if e, ok := b.sessions.Get(threadID); ok {
			prev = e
			prev.NormalizePRs()
		} else {
			prev = sessionstore.Entry{}
		}
	}
	// Branch discovery needs a real git worktree; URL refreshes do not.
	if repoDir == "" && branch == "" && !prev.HasAnyPR() && strings.TrimSpace(replyText) == "" {
		return
	}

	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()

	infos := b.discoverPRInfos(ctx, repoDir, prev, branch, replyText, started)
	if len(infos) == 0 {
		if !prev.HasAnyPR() {
			log.Printf("pr-status: no PR yet thread=%s", threadID)
			return
		}
		// Refresh already-tracked open PRs even if this reply had no URL.
		for _, pr := range prev.PRs {
			if ghpr.IsTerminal(pr.State) {
				continue
			}
			sel := prViewSelector(pr)
			if sel == "" {
				continue
			}
			info, err := ghpr.ViewWith(ctx, b.ghRun(), repoDir, sel)
			if err != nil {
				log.Printf("pr-status: refresh tracked %s cwd=%q: %v", sel, repoDir, err)
				continue
			}
			infos = append(infos, info)
		}
	}
	for _, info := range infos {
		if err := b.applyPRInfo(s, threadID, info); err != nil {
			log.Printf("pr-status: apply after task thread=%s pr=#%d: %v", threadID, info.Number, err)
		}
	}
}

// discoverPRInfos collects PRs from reply URLs and optional worktree branch.
func (b *Bot) discoverPRInfos(ctx context.Context, repoDir string, prev sessionstore.Entry, branch, replyText string, started time.Time) []ghpr.Info {
	seen := map[string]struct{}{}
	var out []ghpr.Info
	add := func(info ghpr.Info) {
		if info.Number <= 0 && info.URL == "" {
			return
		}
		key := strings.ToLower(strings.TrimRight(info.URL, "/"))
		if key == "" {
			key = fmt.Sprintf("%s/%s#%d", info.Owner, info.Repo, info.Number)
		}
		if _, ok := seen[key]; ok {
			return
		}
		seen[key] = struct{}{}
		out = append(out, info)
	}

	// 1) PR URLs in the model reply (multi-PR / multi-repo).
	// A reply also cites upstream library PRs ("see oven-sh/bun#45631").
	// The catalog's GitHub owner is the boundary: sibling repos in that org
	// are still this project's (hah-platform tracks hah-webadmin from a
	// platform checkout), a different owner is not. An empty catalog stays
	// open so a failed remote discovery cannot drop real PRs.
	catalog, catalogKnown := b.projectRepoCatalog(prev.Project)
	if replyText != "" {
		for _, u := range ghpr.ParseGitHubPRURLs(replyText) {
			if catalogKnown && !ownerInCatalog(catalog, u.Owner) {
				log.Printf("pr-status: skip off-catalog url %s/%s#%d project=%s", u.Owner, u.Repo, u.Number, prev.Project)
				continue
			}
			info, err := ghpr.ViewWith(ctx, b.ghRun(), repoDir, u.URL)
			if err != nil {
				log.Printf("pr-status: view by URL %s: %v", u.URL, err)
				// Still track minimally from the URL so we can retry later.
				add(ghpr.Info{
					Number: u.Number,
					URL:    u.URL,
					Owner:  u.Owner,
					Repo:   u.Repo,
					State:  "OPEN",
				})
				continue
			}
			if onlyNamesPR(ctx, info, prev, repoDir, branch, started) {
				log.Printf("pr-status: skip %s/%s#%d: the reply names it, but this session did not work on it", u.Owner, u.Repo, u.Number)
				continue
			}
			add(info)
		}
	}

	// 2) Worktree branch PR (primary project repo) — requires a git worktree.
	branch = strings.TrimSpace(branch)
	if branch == "" {
		branch = strings.TrimSpace(prev.WorktreeBranch)
	}
	if branch != "" && repoDir != "" && gitworktree.IsRepo(repoDir) {
		if info, err := ghpr.ViewByHeadWith(ctx, b.ghRun(), repoDir, branch); err == nil {
			add(info)
		}
	}

	// The session's branch in each other repository it opened.
	for _, r := range prev.Repos {
		if r.Branch == "" || !gitworktree.IsRepo(r.Cwd) {
			continue
		}
		if info, err := ghpr.ViewByHeadWith(ctx, b.ghRun(), r.Cwd, r.Branch); err == nil {
			add(info)
		}
	}

	// 3) Already-tracked PRs not rediscovered (refresh).
	for _, pr := range prev.PRs {
		sel := prViewSelector(pr)
		if sel == "" {
			continue
		}
		key := strings.ToLower(strings.TrimRight(pr.URL, "/"))
		if key == "" {
			key = pr.PRKey()
		}
		if _, ok := seen[key]; ok {
			continue
		}
		if info, err := ghpr.ViewWith(ctx, b.ghRun(), repoDir, sel); err == nil {
			add(info)
		}
	}
	return out
}

// onlyNamesPR reports that a PR in a reply is not this session's work. Agents link the
// pull requests they write about, and one that is bound here would be polled, shown on
// Ship as this session's, and, once merged, end its worktree. The session's own are
// those it tracks already, those on its branch, those opened since the run started, and
// open ones whose commits its checkouts have. A PR that says too little stays bound.
func onlyNamesPR(ctx context.Context, info ghpr.Info, prev sessionstore.Entry, repoDir, branch string, started time.Time) bool {
	// GitHub's clock may be behind ours.
	if started.IsZero() || info.CreatedAt.IsZero() || info.CreatedAt.After(started.Add(-2*time.Minute)) {
		return false
	}
	pr := sessionstore.TrackedPR{Owner: info.Owner, Repo: info.Repo, Number: info.Number, URL: info.URL}
	if entryBindsPR(prev, pr) {
		return false
	}
	branches, dirs := []string{branch, prev.WorktreeBranch}, []string{repoDir}
	for _, r := range prev.Repos {
		branches, dirs = append(branches, r.Branch), append(dirs, r.Cwd)
	}
	for _, own := range branches {
		if own = strings.TrimSpace(own); own != "" && strings.HasPrefix(info.HeadRef, own) {
			return false
		}
	}
	return ghpr.IsTerminal(info.State) || !slices.ContainsFunc(dirs, func(dir string) bool {
		return dir != "" && gitworktree.HeadContains(ctx, dir, info.HeadSHA)
	})
}

// projectRepoCatalog returns the project's GitHub repos.
// known is false when the catalog is missing or empty, so callers do not
// treat "we could not tell" as "this repo is foreign".
func (b *Bot) projectRepoCatalog(project string) ([]config.GitHubRepoRef, bool) {
	if b == nil || b.cfg == nil {
		return nil, false
	}
	project = strings.TrimSpace(project)
	if project == "" {
		return nil, false
	}
	refs, err := b.cfg.ProjectRepoCatalogWith(b.bgContext(), project, nil)
	if err != nil || len(refs) == 0 {
		return nil, false
	}
	return refs, true
}

// ownerInCatalog reports whether owner matches any repo in catalog.
// Match is the GitHub owner, not the repo name: one project tracks several
// repos under the same org, and a library PR is a different owner.
func ownerInCatalog(catalog []config.GitHubRepoRef, owner string) bool {
	owner = strings.TrimSpace(owner)
	if owner == "" {
		return false
	}
	return slices.ContainsFunc(catalog, func(r config.GitHubRepoRef) bool {
		return strings.EqualFold(r.Owner, owner)
	})
}

// prOutsideProjectCatalog reports that pr's owner is not in a known catalog.
// Unknown owner, or an empty catalog, is not outside.
func (b *Bot) prOutsideProjectCatalog(project string, pr sessionstore.TrackedPR) bool {
	pr.FillOwnerRepoFromURL()
	if pr.Owner == "" {
		return false
	}
	catalog, known := b.projectRepoCatalog(project)
	if !known {
		return false
	}
	return !ownerInCatalog(catalog, pr.Owner)
}

// dropOffCatalogPRs removes tracked PRs whose GitHub owner is outside the
// project's catalog. A citation bound on an earlier run (oven-sh/bun on
// deploys) stops being polled, shown on Ship, and offered to /fix-ci.
func (b *Bot) dropOffCatalogPRs(threadID string) int {
	if b == nil || b.sessions == nil || threadID == "" {
		return 0
	}
	e, ok := b.sessions.Get(threadID)
	if !ok {
		return 0
	}
	e.NormalizePRs()
	if len(e.PRs) == 0 {
		return 0
	}
	catalog, known := b.projectRepoCatalog(e.Project)
	if !known {
		return 0
	}
	project := e.Project
	outside := func(pr sessionstore.TrackedPR) bool {
		pr.FillOwnerRepoFromURL()
		if pr.Owner == "" {
			return false
		}
		return !ownerInCatalog(catalog, pr.Owner)
	}
	if !slices.ContainsFunc(e.PRs, outside) {
		return 0
	}
	var dropped int
	_, _, err := b.sessions.Patch(threadID, func(ent *sessionstore.Entry) {
		dropped = ent.DropPRs(outside)
	})
	if err != nil {
		log.Printf("pr-status: drop off-catalog thread=%s: %v", threadID, err)
		return 0
	}
	if dropped > 0 {
		log.Printf("pr-status: dropped %d off-catalog PR(s) thread=%s project=%s", dropped, threadID, project)
	}
	return dropped
}

// tryCleanupTerminalPR removes worktree/session when idle and all tracked PRs are terminal.
func (b *Bot) tryCleanupTerminalPR(threadID string) {
	e, ok := b.sessions.Get(threadID)
	if !ok {
		return
	}
	e.NormalizePRs()
	if !e.AllPRsTerminal() {
		if e.HasOpenPR() {
			return
		}
		// No PRs at all — nothing to do on this path.
		return
	}
	if b.isThreadBusy(threadID) {
		log.Printf("pr-status: defer terminal cleanup (busy) thread=%s", threadID)
		return
	}
	if err := b.cleanupWhenAllPRsDone(threadID); err != nil {
		log.Printf("pr-status: tryCleanup thread=%s: %v", threadID, err)
	}
}

// applyPRInfo upserts one PR into the session and updates its Discord card.
// On poller/task refresh it also posts a short PR event timeline when state
// transitions (approve, changes requested, CI green, merged/closed).
func (b *Bot) applyPRInfo(s *discordgo.Session, threadID string, info ghpr.Info) error {
	if info.Number <= 0 && info.URL == "" {
		return fmt.Errorf("empty PR info")
	}

	e, ok := b.sessions.Get(threadID)
	if ok {
		b.alignMergeBase(b.bgContext(), e.Project, b.prViewCwd(e), &info)
	}
	if !ok {
		e = sessionstore.Entry{}
	}
	e.NormalizePRs()

	pr := trackedFromInfo(info)
	if b.prOutsideProjectCatalog(e.Project, pr) {
		if ok {
			b.dropOffCatalogPRs(threadID)
		}
		log.Printf("pr-status: ignore off-catalog %s/%s#%d project=%s thread=%s", pr.Owner, pr.Repo, pr.Number, e.Project, threadID)
		return nil
	}
	var prevSnap ghpr.Snapshot
	if existing, found := e.FindPR(pr.Selector()); found {
		prevSnap = ghpr.Snapshot{
			State:  existing.State,
			Review: existing.Review,
			Checks: existing.Checks,
		}
		pr.StatusMsgID = existing.StatusMsgID
		pr.CINotifiedSHA = existing.CINotifiedSHA
		pr.CIAutoFixCount = existing.CIAutoFixCount
		pr.CIAutoFixSHA = existing.CIAutoFixSHA
		// A view that omitted createdAt must not clear a stamp already stored.
		if pr.CreatedAt.IsZero() {
			pr.CreatedAt = existing.CreatedAt
		}
		if prPollUnchanged(existing, pr) {
			baseSame := strings.EqualFold(strings.TrimSpace(existing.BaseSHA), strings.TrimSpace(pr.BaseSHA))
			refSame := strings.TrimSpace(pr.BaseRef) == "" || strings.EqualFold(strings.TrimSpace(existing.BaseRef), strings.TrimSpace(pr.BaseRef))
			endSame := pr.EndedAt.IsZero() || existing.EndedAt.Equal(pr.EndedAt)
			if existing.CreatedAt.Equal(pr.CreatedAt) && baseSame && refSame && endSame {
				return nil
			}
			// Created time, the base branch, and the base tip are not on the
			// card. Learning any of them must not repost the status message
			// or re-run labels and the timeline. The ship table matches merge
			// status against the base tip, so a move still has to be stored.
			_, _, pErr := b.sessions.Patch(threadID, func(ent *sessionstore.Entry) {
				ent.NormalizePRs()
				ent.UpsertPR(pr)
			})
			return pErr
		}
	}

	if prevSnap.State != "" && b.beforeItsEnd(prevSnap.State, info) {
		return errPREnded
	}
	card := ghpr.FormatCard(b.withDiscordPRURL(info))
	msgID, err := b.upsertPRStatusMessage(s, threadID, pr.StatusMsgID, card)
	if err != nil {
		log.Printf("pr-status: card thread=%s: %v", threadID, err)
	} else {
		pr.StatusMsgID = msgID
	}

	if ok {
		ended := false
		if _, _, pErr := b.sessions.Patch(threadID, func(ent *sessionstore.Entry) {
			ent.NormalizePRs()
			// Again, since it can end while the card is sent.
			if now, found := ent.FindPR(pr.Selector()); found && b.beforeItsEnd(now.State, info) {
				ended = true
				return
			}
			ent.UpsertPR(pr)
			if !ent.IsImportedPR() {
				ent.ApplyAutoLabel(ent.SuggestAutoLabel(false))
			}
		}); pErr != nil {
			return pErr
		}
		if ended {
			return errPREnded
		}
	} else if e.Project != "" || e.SessionID != "" {
		e.UpsertPR(pr)
		if !e.IsImportedPR() {
			e.ApplyAutoLabel(e.SuggestAutoLabel(false))
		}
		if sErr := b.sessions.Set(threadID, e); sErr != nil {
			return sErr
		}
	} else {
		return nil
	}

	// The creator just recorded this PR. Drop imported shells the poller
	// minted for it while the run was still in flight.
	b.dropShadowsIfCreator(threadID)

	b.syncReviewStoreFromPR(info)
	b.announcePRTimeline(s, threadID, prevSnap, info)
	// A merge observed on the poll (merged on GitHub, not only the web
	// button) moves the base for every other open PR on that repo.
	if strings.EqualFold(info.State, "MERGED") {
		pr.FillOwnerRepoFromURL()
		if !strings.EqualFold(prevSnap.State, "MERGED") {
			b.scheduleSiblingMergeStatus(pr.Owner, pr.Repo, pr.Number)
		}
		// Notify on every merged observation. notePRMerged is idempotent
		// after a successful send, and a failed send unmarks the key so
		// the next poll retries. Historical merges are seeded at boot.
		project := ""
		if e, ok := b.sessions.Get(threadID); ok {
			project = e.Project
		}
		b.notePRMerged(project, pr.Owner, pr.Repo, pr.Number, info.Title, info.URL)
	}
	return nil
}

// syncReviewStoreFromPR stamps head/state on the team review bucket and
// obsoletes pending requests when the PR is terminal.
func (b *Bot) syncReviewStoreFromPR(info ghpr.Info) {
	if b == nil || b.reviews == nil {
		return
	}
	owner, repo := strings.TrimSpace(info.Owner), strings.TrimSpace(info.Repo)
	if (owner == "" || repo == "") && info.URL != "" {
		if parsed := ghpr.ParseGitHubPRURLs(info.URL); len(parsed) > 0 {
			owner, repo = parsed[0].Owner, parsed[0].Repo
		}
	}
	if owner == "" || repo == "" || info.Number <= 0 {
		return
	}
	if ghpr.IsTerminal(info.State) {
		if _, err := b.reviews.ObsoletePendingForPR(owner, repo, info.Number, info.State, info.HeadSHA); err != nil {
			log.Printf("pr-status: obsolete reviews %s/%s#%d: %v", owner, repo, info.Number, err)
		}
		return
	}
	if err := b.reviews.TouchPRHead(owner, repo, info.Number, info.HeadSHA, info.State); err != nil {
		log.Printf("pr-status: touch review head %s/%s#%d: %v", owner, repo, info.Number, err)
	}
}

// announcePRTimeline posts discrete PR lifecycle events when the poller (or
// post-task refresh) detects a transition. Quiet on first seed except terminal.
// Posts as a Discord rich embed (color-coded by event kind).
func (b *Bot) announcePRTimeline(s *discordgo.Session, threadID string, prev ghpr.Snapshot, info ghpr.Info) {
	if threadID == "" {
		return
	}
	events := ghpr.DiffTimeline(prev, ghpr.SnapshotFromInfo(info))
	if len(events) == 0 {
		return
	}
	// PR lifecycle transitions are recorded for every unit; only the embeds below
	// need a thread. A web-native unit tracked PR *state* but had no history of
	// how it got there.
	for _, ev := range events {
		text := string(ev.Kind)
		if ev.Detail != "" {
			text += " · " + ev.Detail
		}
		b.appendTimeline(threadID, timeline.KindPRStatus, timeline.Notice{Text: text})
	}
	if s == nil || !b.hasDiscordSurface(threadID) {
		return
	}
	// Display URL only (GitHub for gh/session stays on info).
	emb, ok := ghpr.FormatTimelineEmbed(b.withDiscordPRURL(info), events)
	if !ok {
		return
	}
	if ghpr.HasTerminalTimeline(events) {
		if e2, ok := b.sessions.Get(threadID); ok {
			e2.NormalizePRs()
			if e2.AllPRsTerminal() {
				emb.Description += "\n\nWorktree will be cleaned when this thread is idle (all PRs finished)."
			} else if n := len(e2.OpenPRs()); n > 0 {
				emb.Description += fmt.Sprintf("\n\n%d other PR(s) still open on this thread.", n)
			}
		}
	}
	if _, sendErr := discordSendEmbed(s, threadID, &discordgo.MessageEmbed{
		Title:       emb.Title,
		Description: emb.Description,
		URL:         emb.URL,
		Color:       emb.Color,
	}); sendErr != nil {
		// Embed Links may be missing; fall back to plain text with same body.
		log.Printf("pr-status: timeline embed thread=%s: %v — text fallback", threadID, sendErr)
		plain := emb.Title
		if emb.Description != "" {
			plain += "\n" + emb.Description
		}
		if emb.URL != "" && !strings.Contains(plain, emb.URL) {
			plain += "\n" + emb.URL
		}
		if _, textErr := discordSend(s, threadID, plain); textErr != nil {
			log.Printf("pr-status: timeline thread=%s: %v", threadID, textErr)
			return
		}
	}
	kinds := make([]string, 0, len(events))
	for _, ev := range events {
		kinds = append(kinds, string(ev.Kind))
	}
	log.Printf("pr-status: timeline thread=%s pr=#%d events=%s", threadID, info.Number, strings.Join(kinds, ","))
}

// prPollUnchanged is the poller's "gh returned the same surface" check.
// CI debounce fields are copied onto next before this runs, so they match.
// CreatedAt is not part of the surface: learning it is stored without
// reposting the card.
func prPollUnchanged(prev, next sessionstore.TrackedPR) bool {
	return prev.Number == next.Number &&
		prev.State == next.State &&
		prev.Title == next.Title &&
		prev.Checks == next.Checks &&
		prev.Review == next.Review &&
		prev.HeadSHA == next.HeadSHA &&
		prev.HeadRef == next.HeadRef &&
		prev.IsDraft == next.IsDraft &&
		prev.URL == next.URL &&
		prev.Owner == next.Owner &&
		prev.Repo == next.Repo
}

func trackedFromInfo(info ghpr.Info) sessionstore.TrackedPR {
	pr := sessionstore.TrackedPR{
		URL:       info.URL,
		Number:    info.Number,
		State:     info.State,
		Title:     info.Title,
		Checks:    info.Checks,
		Review:    info.ReviewDecision,
		HeadSHA:   info.HeadSHA,
		HeadRef:   info.HeadRef,
		BaseRef:   info.BaseRef,
		BaseSHA:   info.BaseSHA,
		IsDraft:   info.IsDraft,
		Owner:     info.Owner,
		Repo:      info.Repo,
		CreatedAt: info.CreatedAt,
		EndedAt:   info.EndedAt,
	}
	pr.FillOwnerRepoFromURL()
	return pr
}

func (b *Bot) upsertPRStatusMessage(s *discordgo.Session, threadID, msgID, content string) (string, error) {
	content = strings.TrimSpace(content)
	if content == "" {
		return msgID, fmt.Errorf("empty card content")
	}
	// Web-native units have no channel — never post cards there.
	if !b.hasDiscordSurface(threadID) {
		return msgID, nil
	}
	if s == nil {
		return msgID, fmt.Errorf("discord session nil")
	}
	b.appendTimeline(threadID, timeline.KindPRStatus, timeline.Notice{Text: content})
	if msgID != "" {
		if err := discordEdit(s, threadID, msgID, content); err == nil {
			return msgID, nil
		} else {
			log.Printf("pr-status: edit card %s: %v — posting new", msgID, err)
		}
	}
	msg, err := discordSend(s, threadID, content)
	if err != nil {
		return "", err
	}
	return msg.ID, nil
}

// cleanupWhenAllPRsDone removes the worktree after every tracked PR is terminal.
// The session entry is always kept so PR links/state remain visible in the web
// sessions list and detail (and case lifecycle can still close after eng ship).
// Redeploy re-runs the PR poller; deleting the entry would wipe that history.
//
// Open (non-closed) cases are skipped: historical terminal PRs must not keep
// tearing down a reopened unit's worktree. Cleanup runs again after /close.
// worktreeCleanupPending is true when a terminal-PR session still has a
// worktree to free (session fields or an on-disk tree). Historical merged
// units stay in the store, so this is what keeps the 90s poller from
// re-running git/gh against them forever.
func (b *Bot) worktreeCleanupPending(threadID string, e sessionstore.Entry) bool {
	if reposCleanupPending(e) {
		return true
	}
	if keepsPrimaryWork(b.bgContext(), e) {
		return false
	}
	if sessionHasWorktree(e) {
		return true
	}
	if b == nil || b.cfg == nil {
		return false
	}
	project := strings.TrimSpace(e.Project)
	if project == "" || strings.TrimSpace(threadID) == "" {
		return false
	}
	_, onDisk := gitworktree.ResolveSessionWorktreePath(
		b.cfg.WorktreesRoot(), project, threadID, e.Cwd, e.MainCwd,
	)
	return onDisk
}

func (b *Bot) cleanupWhenAllPRsDone(threadID string) error {
	if b.isThreadBusy(threadID) {
		return fmt.Errorf("thread busy")
	}
	e, ok := b.sessions.Get(threadID)
	if !ok {
		return nil
	}
	e.NormalizePRs()
	if e.HasOpenPR() {
		return fmt.Errorf("open PRs remain")
	}

	// Checklist edits and CleanupIfPRDoneWith talk to GitHub (issue view/edit,
	// gh pr list, and the remote-branch delete). Skip them while the project
	// is disabled. The local worktree remove below still runs. An open case
	// returns before that remove, so skipping the checklist is what keeps
	// the next poll off GitHub. A GitHub pause leaves the worktree in place
	// so the cleanup can talk to GitHub once the pause ends.
	if b.checksPollPaused() {
		return nil
	}
	disabled := b.cfg != nil && b.cfg.ProjectDisabled(e.Project)
	if !disabled {
		b.syncEpicChecklist(threadID, e)
	}

	if e.IsCase() && !e.IsCaseClosed() {
		return nil
	}

	if err := b.removeSessionRepos(threadID, true); err != nil {
		log.Printf("pr-status: repositories thread=%s: %v", threadID, err)
	}
	if keepsPrimaryWork(b.bgContext(), e) {
		log.Printf("pr-status: keep unsaved work thread=%s", threadID)
		return nil
	}

	mainCwd := e.MainCwd
	if mainCwd == "" {
		mainCwd = e.Cwd
	}
	branch := e.WorktreeBranch
	if branch == "" {
		branch = gitworktree.BranchNameForUnit(threadID)
	}
	path, onDisk := gitworktree.ResolveSessionWorktreePath(b.cfg.WorktreesRoot(), e.Project, threadID, e.Cwd, mainCwd)
	if onDisk && e.Cwd != "" && e.Cwd != path {
		b.healSessionWorktreeCwd(threadID, path)
	}

	if mainCwd != "" && gitworktree.IsRepo(mainCwd) {
		ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
		if disabled {
			if rmErr := gitworktree.Remove(ctx, mainCwd, path, branch); rmErr != nil {
				log.Printf("pr-status: Remove thread=%s: %v", threadID, rmErr)
			}
		} else {
			opts := gitworktree.EnsureOpts{BranchPrefix: gitworktree.PrefixForUnitID(threadID)}
			if p := gitworktree.PrefixFromBranch(branch); p != "" {
				opts.BranchPrefix = p
			}
			cleaned, state, err := gitworktree.CleanupIfPRDoneWith(ctx, mainCwd, b.cfg.WorktreesRoot(), e.Project, threadID, opts)
			if err != nil {
				log.Printf("pr-status: CleanupIfPRDone thread=%s: %v — trying Remove", threadID, err)
				if rmErr := gitworktree.Remove(ctx, mainCwd, path, branch); rmErr != nil {
					log.Printf("pr-status: Remove thread=%s: %v", threadID, rmErr)
				}
			} else if cleaned {
				log.Printf("pr-status: cleaned worktree after PR %s thread=%s", state, threadID)
			} else {
				if rmErr := gitworktree.Remove(ctx, mainCwd, path, branch); rmErr != nil {
					log.Printf("pr-status: Remove (fallback) thread=%s: %v", threadID, rmErr)
				} else {
					log.Printf("pr-status: removed worktree (fallback) thread=%s prs=%d", threadID, len(e.PRs))
				}
			}
		}
		cancel()
	}

	// Clear worktree pointers so the UI does not claim an on-disk tree we removed.
	// Keep PRs, label, mode/phase, resolution, and MainCwd for PR view / audit.
	if e.Cwd != "" || e.WorktreeBranch != "" {
		_, _, _ = b.sessions.Patch(threadID, func(ent *sessionstore.Entry) {
			ent.Cwd = ""
			ent.WorktreeBranch = ""
		})
	}
	log.Printf("pr-status: session kept after all PRs terminal thread=%s prs=%d label=%s phase=%s",
		threadID, len(e.PRs), e.EffectiveLabel(), e.CasePhase())
	return nil
}

// prRepoDir is any checkout gh can run in. Callers name the pull request by URL.
func prRepoDir(e sessionstore.Entry) string {
	if e.Cwd != "" && gitworktree.IsRepo(e.Cwd) {
		return e.Cwd
	}
	if e.MainCwd != "" && gitworktree.IsRepo(e.MainCwd) {
		return e.MainCwd
	}
	for _, r := range e.Repos {
		for _, dir := range []string{r.Cwd, r.MainCwd} {
			if gitworktree.IsRepo(dir) {
				return dir
			}
		}
	}
	return ""
}

// prViewCwd is the working directory for `gh pr view/checks`.
// Prefer a real git worktree (branch/number selectors). When the project root
// is a multi-repo folder without .git, fall back to that path (or empty) so
// full PR URL selectors still work — `gh pr view <url>` does not need a repo.
func (b *Bot) prViewCwd(e sessionstore.Entry) string {
	// Live session cwd first.
	if d := prRepoDir(e); d != "" {
		return d
	}
	// Heal stale absolute cwd after dataDir rename (…/grok-discord/data/… → current dataDir).
	if b != nil && b.cfg != nil && e.Project != "" {
		unitID := unitIDFromSession(e)
		if unitID != "" {
			path, onDisk := gitworktree.ResolveSessionWorktreePath(b.cfg.WorktreesRoot(), e.Project, unitID, e.Cwd, e.MainCwd)
			if onDisk && gitworktree.IsRepo(path) {
				return path
			}
		}
		if p, ok := b.cfg.ProjectPath(e.Project); ok {
			if dirExists(p) {
				return p
			}
		}
	}
	for _, p := range []string{e.Cwd, e.MainCwd} {
		if dirExists(p) {
			return p
		}
	}
	return ""
}

// unitIDFromSession extracts the worktree unit id from branch or cwd basename.
func unitIDFromSession(e sessionstore.Entry) string {
	if p := gitworktree.PrefixFromBranch(e.WorktreeBranch); p != "" {
		return strings.TrimPrefix(e.WorktreeBranch, p)
	}
	if e.Cwd != "" && e.MainCwd != "" && e.Cwd != e.MainCwd {
		base := filepath.Base(filepath.Clean(e.Cwd))
		if base != "" && base != "." && base != string(filepath.Separator) {
			return base
		}
	}
	return ""
}

// mergeJobKey is the merge-status cache key for a poll snapshot. Empty means
// the PR cannot be calculated (no owner, repo, or number).
func mergeJobKey(info ghpr.Info, pr sessionstore.TrackedPR) string {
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
		return ""
	}
	return mergeStatusKey(owner, repo, number)
}

// prViewSelector prefers a full GitHub URL so gh works outside a git worktree.
func prViewSelector(pr sessionstore.TrackedPR) string {
	pr.FillOwnerRepoFromURL()
	if u := strings.TrimSpace(pr.URL); u != "" {
		return u
	}
	if pr.Owner != "" && pr.Repo != "" && pr.Number > 0 {
		return fmt.Sprintf("https://github.com/%s/%s/pull/%d", pr.Owner, pr.Repo, pr.Number)
	}
	return pr.Selector()
}

func dirExists(p string) bool {
	p = strings.TrimSpace(p)
	if p == "" {
		return false
	}
	st, err := os.Stat(p)
	return err == nil && st.IsDir()
}

func entryPRInfos(e sessionstore.Entry) []ghpr.Info {
	e.NormalizePRs()
	out := make([]ghpr.Info, 0, len(e.PRs))
	for _, p := range e.PRs {
		out = append(out, ghpr.Info{
			Number:         p.Number,
			URL:            p.URL,
			Title:          p.Title,
			State:          p.State,
			IsDraft:        p.IsDraft,
			ReviewDecision: p.Review,
			HeadSHA:        p.HeadSHA,
			HeadRef:        p.HeadRef,
			BaseSHA:        p.BaseSHA,
			Checks:         p.Checks,
			Owner:          p.Owner,
			Repo:           p.Repo,
			CreatedAt:      p.CreatedAt,
		})
	}
	return out
}

// preservePRFields copies PR card fields from prev onto next (session Set overwrites whole entry).
func preservePRFields(next *sessionstore.Entry, prev sessionstore.Entry) {
	prev.NormalizePRs()
	if len(prev.PRs) > 0 {
		next.PRs = append([]sessionstore.TrackedPR(nil), prev.PRs...)
	}
	if next.Repos == nil {
		next.Repos = slices.Clone(prev.Repos)
	}
	next.PRURL = prev.PRURL
	next.PRNumber = prev.PRNumber
	next.PRState = prev.PRState
	next.PRTitle = prev.PRTitle
	next.PRChecks = prev.PRChecks
	next.PRReview = prev.PRReview
	next.PRHeadSHA = prev.PRHeadSHA
	next.PRIsDraft = prev.PRIsDraft
	next.PRStatusMsgID = prev.PRStatusMsgID
	next.CINotifiedSHA = prev.CINotifiedSHA
	next.CIAutoFixCount = prev.CIAutoFixCount
	next.CIAutoFixSHA = prev.CIAutoFixSHA
	preserveOwnershipFields(next, prev)
	preserveBriefFields(next, prev)
	preserveLabelFields(next, prev)
	preserveIssueFields(next, prev)
	preserveErrorFields(next, prev)
	preserveWorkflowFields(next, prev)
	preserveShipFields(next, prev)
	preserveModeFields(next, prev)
	preserveWatcherFields(next, prev)
}

// preserveShipFields copies direct-to-primary ship metadata across session Set rebuilds.
func preserveShipFields(next *sessionstore.Entry, prev sessionstore.Entry) {
	if next == nil {
		return
	}
	if next.ShipMode == "" {
		next.ShipMode = prev.ShipMode
	}
	if next.ShippedSHA == "" {
		next.ShippedSHA = prev.ShippedSHA
	}
	if next.ShippedAt == "" {
		next.ShippedAt = prev.ShippedAt
	}
	if next.PrimaryBranch == "" {
		next.PrimaryBranch = prev.PrimaryBranch
	}
}

// preserveModeFields copies Wave-1 session Mode and Wave-3 case fields across Set rebuilds.
func preserveModeFields(next *sessionstore.Entry, prev sessionstore.Entry) {
	if next == nil {
		return
	}
	if next.Mode == "" {
		next.Mode = prev.Mode
	}
	if next.Phase == "" {
		next.Phase = prev.Phase
	}
	// CaseKey is the case's permanent public id — losing it to a rebuild would
	// break every reference already written into a commit, a PR or another
	// case. RelatedCases rides with it; an intentional *clear* (removing the
	// last link) goes through Patch, which never rebuilds.
	if next.CaseKey == "" {
		next.CaseKey = prev.CaseKey
	}
	if len(next.RelatedCases) == 0 && len(prev.RelatedCases) > 0 {
		next.RelatedCases = append([]string(nil), prev.RelatedCases...)
	}
	if next.Severity == "" {
		next.Severity = prev.Severity
	}
	if next.CustomerTitle == "" {
		next.CustomerTitle = prev.CustomerTitle
	}
	if next.CustomerRef == "" {
		next.CustomerRef = prev.CustomerRef
	}
	if next.ReporterID == "" {
		next.ReporterID = prev.ReporterID
	}
	if next.ReporterName == "" {
		next.ReporterName = prev.ReporterName
	}
	if next.IntakeSource == "" {
		next.IntakeSource = prev.IntakeSource
	}
	if next.CaseMsgID == "" {
		next.CaseMsgID = prev.CaseMsgID
	}
	if next.DossierMsgID == "" {
		next.DossierMsgID = prev.DossierMsgID
	}
	if next.CustomerUpdateMsgID == "" {
		next.CustomerUpdateMsgID = prev.CustomerUpdateMsgID
	}
	if next.Dossier == nil && prev.Dossier != nil {
		cp := *prev.Dossier
		next.Dossier = &cp
	}
	if next.CustomerUpdate == "" {
		next.CustomerUpdate = prev.CustomerUpdate
	}
	// SLA clocks: a Set rebuild must not restart a case's deadlines. An
	// intentional *clear* (a reopen starting a fresh round) goes through Patch,
	// which never rebuilds.
	if next.OpenedAt == "" {
		next.OpenedAt = prev.OpenedAt
	}
	if next.FirstResponseAt == "" {
		next.FirstResponseAt = prev.FirstResponseAt
	}
	if next.AnsweredAt == "" {
		next.AnsweredAt = prev.AnsweredAt
	}
	if next.Resolution == "" {
		next.Resolution = prev.Resolution
	}
	if next.ResolutionNote == "" {
		next.ResolutionNote = prev.ResolutionNote
	}
	if next.ResolvedAt == "" {
		next.ResolvedAt = prev.ResolvedAt
	}
	if next.ResolvedBy == "" {
		next.ResolvedBy = prev.ResolvedBy
	}
	if next.EscalatedAt == "" {
		next.EscalatedAt = prev.EscalatedAt
	}
	if next.EscalatedBy == "" {
		next.EscalatedBy = prev.EscalatedBy
	}
	// Engineer assignment survives Set rebuilds like the rest of the escalation
	// record. An intentional *clear* goes through Patch, which never rebuilds.
	if next.EngineerID == "" {
		next.EngineerID = prev.EngineerID
		next.EngineerName = prev.EngineerName
	}
	if next.ReopenedAt == "" {
		next.ReopenedAt = prev.ReopenedAt
	}
	if next.ReopenedBy == "" {
		next.ReopenedBy = prev.ReopenedBy
	}
	// Wave 2: never drop checkpoints / open questions / verify card id on Set rebuilds.
	if len(next.Checkpoints) == 0 && len(prev.Checkpoints) > 0 {
		next.Checkpoints = append([]sessionstore.CheckpointMeta(nil), prev.Checkpoints...)
	}
	if len(next.OpenQuestions) == 0 && len(prev.OpenQuestions) > 0 {
		next.OpenQuestions = append([]sessionstore.OpenQuestion(nil), prev.OpenQuestions...)
	}
	if next.VerifyMsgID == "" {
		next.VerifyMsgID = prev.VerifyMsgID
	}
	if next.LastVerify == nil && prev.LastVerify != nil {
		cp := *prev.LastVerify
		next.LastVerify = &cp
	}
}

// forgetChecksFetched has the next poll read the checks of a pull request again.
func (b *Bot) forgetChecksFetched(owner, repo string, number int) {
	b.checksMu.Lock()
	defer b.checksMu.Unlock()
	delete(b.checksAt, mergeStatusKey(owner, repo, number))
}
