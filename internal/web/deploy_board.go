package web

import (
	"github.com/acoshift/grokwork/internal/deploy"
)

// deployBoardRow is what NeedsAttention needs to know about one lane.
type deployBoardRow struct {
	HasCurrent bool

	// CurrentUnknown separates the two things !HasCurrent can mean once the
	// fold clipped: "nothing ever shipped here" and "this lane's last success
	// is older than the scan window". A lane last deployed six weeks ago, with
	// one failed attempt since, has its success record outside the newest-N
	// window and its failure inside it — LaneStates then reports HasCurrent
	// false for a lane that is very much live. Saying "never deployed" there is
	// a false statement about production, so a clipped board says only what it
	// can see, and the row is neither counted as live nor chased as an
	// unshipped lane.
	CurrentUnknown bool

	// LatestStatus is the newest run's status when that run is not the live one:
	// a deploy in flight, or a failed attempt sitting on top of a good deploy.
	LatestStatus string
}

// NeedsAttention marks a lane nobody should walk away from: one that has never
// had a successful deploy, or whose newest run failed, was cancelled, or was
// interrupted by a restart — as opposed to one that is merely mid-deploy.
//
// The "never shipped" arm requires knowing that nothing shipped. On a clipped
// board a missing success is unproven (CurrentUnknown), and a lane that is
// quietly live must not be handed to an operator as unshipped work; a bad
// newest run still counts, because that one was seen.
func (r deployBoardRow) NeedsAttention() bool {
	switch deploy.Status(r.LatestStatus) {
	case deploy.StatusFailed, deploy.StatusCancelled, deploy.StatusInterrupted:
		return true
	}
	return !r.HasCurrent && !r.CurrentUnknown
}

// deployRunStamp is the run's most meaningful timestamp: when it ended, else
// when it started, else when it was queued. A run still waiting on a busy lane
// has only the last of the three.
func deployRunStamp(r deploy.Run) string {
	if r.EndedAt != "" {
		return r.EndedAt
	}
	if r.StartedAt != "" {
		return r.StartedAt
	}
	return r.QueuedAt
}
