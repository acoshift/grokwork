package web

import (
	"context"

	"github.com/acoshift/grokwork/internal/ghpr"
)

// mergeStatusCalculating is a page-only stand-in, not a GitHub mergeStateStatus.
// An open PR on an active project with no current cache is still being calculated.
const mergeStatusCalculating = "CALCULATING"

// applyCachedMergeStatus fills mergeable and mergeStateStatus from the
// background cache when that status is still current for the view's head and
// base tip. The view payload's own merge fields are dropped: the page did not
// ask GitHub to calculate them, and a stale or missing cache must not look
// resolved. An open PR with no current status shows as calculating. An inactive
// project neither reads the cache nor starts a calculation, so it stays unresolved.
func (s *Server) applyCachedMergeStatus(ctx context.Context, project, cwd, owner, repo string, n int, detail *ghpr.PRDetail) {
	if detail == nil {
		return
	}
	detail.Mergeable = ""
	detail.MergeStateStatus = ""
	if s == nil || s.bot == nil || s.cfg == nil || s.cfg.ProjectDisabled(project) {
		return
	}
	if !ghpr.IsTerminal(detail.State) {
		detail.BaseSHA = s.bot.AlignMergeBaseSHA(ctx, project, cwd, owner, repo, detail.BaseRef, detail.BaseSHA)
	}
	st, ok := s.bot.CurrentMergeStatus(owner, repo, n, detail.HeadSHA, detail.BaseSHA)
	if !ok {
		if !ghpr.IsTerminal(detail.State) {
			detail.MergeStateStatus = mergeStatusCalculating
		}
		return
	}
	detail.Mergeable = st.Mergeable
	detail.MergeStateStatus = st.MergeStateStatus
}
