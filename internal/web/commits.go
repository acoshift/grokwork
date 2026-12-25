package web

import (
	"context"
	"slices"

	"github.com/acoshift/grokwork/internal/gitworktree"
)

// commitsRefOptions is the ref dropdown. A branch-list failure leaves the
// active ref in place and does not fail the commit list.
func commitsRefOptions(ctx context.Context, repo, active string) []string {
	branches, err := gitworktree.OriginTrackingRefs(ctx, repo)
	if err != nil {
		branches = nil
	}
	if active != "" && !slices.Contains(branches, active) {
		branches = append(branches, active)
	}
	return branches
}
