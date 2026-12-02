package bot

import (
	"context"
	"log"
	"strconv"
	"strings"

	"github.com/acoshift/grokwork/internal/ghpr"
	"github.com/acoshift/grokwork/internal/sessionstore"
)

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
func (b *Bot) RememberMergeStatus(owner, repo string, number int, st ghpr.MergeStatus, head, baseTip string) bool {
	if b == nil || number <= 0 || !st.Current(head, baseTip) {
		return false
	}
	if strings.TrimSpace(st.Mergeable) == "" && strings.TrimSpace(st.MergeStateStatus) == "" {
		return false
	}
	key := mergeStatusKey(owner, repo, number)
	b.mergeMu.Lock()
	if b.mergeStatus == nil {
		b.mergeStatus = make(map[string]ghpr.MergeStatus)
	}
	prev, had := b.mergeStatus[key]
	b.mergeStatus[key] = st
	if !had || prev != st {
		b.mergeRev++
	}
	b.mergeMu.Unlock()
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

// refreshTrackedMergeStatus calculates merge status for one open PR and
// retains it only when the head and base tip are unchanged across the
// calculation. Inactive projects are skipped. Merged and closed PRs are not
// passed here.
func (b *Bot) refreshTrackedMergeStatus(ctx context.Context, project, repoDir, selector string, info ghpr.Info, pr sessionstore.TrackedPR) {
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
	b.RememberMergeStatus(owner, repo, number, calculated, after.HeadSHA, after.BaseTip)
}
