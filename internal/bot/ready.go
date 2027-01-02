package bot

import (
	"fmt"
	"log"
	"slices"
	"strings"
	"time"

	"github.com/acoshift/grokwork/internal/checks"
	"github.com/acoshift/grokwork/internal/ghpr"
	"github.com/acoshift/grokwork/internal/inbox"
	"github.com/acoshift/grokwork/internal/sessionstore"
)

// oldPRAfter is how long an open pull request may go without a new commit or a run
// before it counts as old. Old ones stay off the ready list, which would otherwise
// be mostly work that nobody intends to merge.
const oldPRAfter = 14 * 24 * time.Hour

const readyListCap = 40

// ReadyBoard is every pull request that waits only for a person to merge it,
// whoever started it, and the ones already merging.
type ReadyBoard struct {
	Rows    []ShipPRRow
	Matched int
	// Conflicts are the open ones that conflict with their base branch, and
	// ConflictsMatched counts them all.
	Conflicts        []ShipPRRow
	ConflictsMatched int
	// Old is how many open pull requests nobody has worked on for a while.
	Old int
}

// ListReadyToMerge is the ready part of Today. among is as in ListShipBoardAmong.
func (b *Bot) ListReadyToMerge(project string, among []string) ReadyBoard {
	board := b.ListShipBoardAmong(project, "open", among)
	out := ReadyBoard{Matched: board.Ready, ConflictsMatched: board.Conflicts, Old: board.Old}
	for _, r := range board.Rows {
		switch {
		case onReadyList(r) && len(out.Rows) < readyListCap:
			out.Rows = append(out.Rows, r)
		case shipRowConflicts(r) && len(out.Conflicts) < readyListCap:
			out.Conflicts = append(out.Conflicts, r)
		}
	}
	return out
}

// shipRowConflicts reports whether somebody has to resolve conflicts before r can
// merge. The merge queue resolves those of its own pull requests.
func shipRowConflicts(r ShipPRRow) bool {
	return r.State == "OPEN" && !r.IsDraft && !r.Old && !r.MergeJob.Active() && (r.MergeState == "DIRTY" || r.MergeState == "CONFLICTING")
}

// shipRowReady reports whether nothing but a person's decision is missing. What is
// not known yet, such as whether the branch conflicts, counts as missing.
func shipRowReady(r ShipPRRow) bool {
	if r.State != "OPEN" || r.IsDraft || r.Running || r.Queue > 0 || r.ChangesRequested {
		return false
	}
	if r.ServerChecks != ServerChecksNone && r.ServerChecks != ServerChecksPassed {
		return false
	}
	if strings.EqualFold(r.Review, "REVIEW_REQUIRED") || !ghpr.ChecksReadyToMerge(r.Checks) {
		return false
	}
	switch r.MergeState {
	case "CLEAN", "BEHIND", "MERGEABLE":
		return true
	default:
		return false
	}
}

// ShipRowStatus is the one thing about a pull request that matters most now, in the
// words that people read beside a link to it.
func ShipRowStatus(r ShipPRRow) string {
	switch {
	case r.State == "MERGED":
		return "Merged"
	case r.State == "CLOSED":
		return "Closed"
	case r.MergeJob.Active():
		return "Merging"
	case r.State == "DRAFT":
		return "Draft"
	case r.MergeState == "DIRTY" || r.MergeState == "CONFLICTING":
		return "Conflicts"
	case r.ChecksFailing || r.ServerChecks == ServerChecksFailed:
		return "Checks failed"
	case r.ChangesRequested:
		return "Changes requested"
	case ghpr.ChecksPending(r.Checks) || r.ServerChecks == ServerChecksRunning:
		return "Checks running"
	case r.Ready:
		return "Ready to merge"
	default:
		return "Open"
	}
}

func onReadyList(r ShipPRRow) bool {
	return r.MergeJob.Active() || r.Ready && !r.Old
}

func (b *Bot) attachShipReadiness(r *ShipPRRow, now time.Time) {
	if ghpr.IsTerminal(r.RawState) {
		return
	}
	if job, ok := b.MergeJobFor(r.GHOwner, r.GHRepo, r.Number); ok && job.Active() {
		r.MergeJob = job
	}
	r.ServerChecks = b.serverChecks(checks.PR{Project: r.Project, Owner: r.GHOwner, Repo: r.GHRepo, Number: r.Number}, r.HeadSHA)
	r.Ready = shipRowReady(*r)
	last := r.CreatedAt
	if r.HeadAt.After(last) {
		last = r.HeadAt
	}
	if at, ok := sessionstore.ParseStamp(r.UpdatedAt); ok && at.After(last) {
		last = at
	}
	// Nobody is expected to work on an inactive project.
	inactive := b.cfg != nil && b.cfg.ProjectDisabled(r.Project)
	r.Old = !inactive && !last.IsZero() && now.Sub(last) >= oldPRAfter && !r.Running && !r.MergeJob.Active()
}

// notifyReadyPRs tells the people who worked on a pull request, once per commit,
// that it can be merged, and those who asked to hear of every one in the project
// (ready_follow.go). Everyone else in the project finds it on Today.
func (b *Bot) notifyReadyPRs() int {
	if b == nil || b.inbox == nil || b.sessions == nil {
		return 0
	}
	// The poll and a quick review that just ended can both be here.
	b.readyNotifyMu.Lock()
	defer b.readyNotifyMu.Unlock()
	rows := b.ListShipBoard("", "open").Rows
	followers := b.followReady(rows)
	sent := 0
	for _, r := range rows {
		if r.Ready && !r.MergeJob.Active() && r.HeadSHA != "" && !strings.EqualFold(r.ReadySHA, r.HeadSHA) {
			b.noteReady(r)
		}
		if !onReadyList(r) || r.MergeJob.Active() || r.HeadSHA == "" {
			continue
		}
		due := !strings.EqualFold(r.ReadyNotifiedSHA, r.HeadSHA)
		if !due && !followers.waiting(r) {
			continue
		}
		// The notice says what the quick review found, so it waits for one that is
		// on its way.
		if b.quickReviewPending(r) {
			continue
		}
		people, units := b.prPeople(r.Project, r.GHOwner, r.GHRepo, r.Number)
		followed := b.notifyReadyFollowers(followers, r, people)
		if due && b.notifyReadyPR(r, followers.notHeard(r, people), len(people) > 0, units) || followed {
			sent++
		}
	}
	return sent
}

// prPeople returns the people whose sessions worked on a pull request, and every
// session that tracks it.
func (b *Bot) prPeople(project, owner, repo string, number int) (people, units []string) {
	for _, listed := range b.sessions.List() {
		e := listed.Entry
		if !strings.EqualFold(e.Project, project) {
			continue
		}
		e.NormalizePRs()
		if !slices.ContainsFunc(e.PRs, func(pr sessionstore.TrackedPR) bool {
			return prMatches(pr, owner, repo, number)
		}) {
			continue
		}
		units = append(units, listed.ThreadID)
		if !sessionCreatesPR(e) {
			continue
		}
		for _, id := range slices.Concat([]string{e.OwnerID}, e.CoOwnerIDs, e.WatcherIDs) {
			if id = strings.TrimSpace(id); id != "" && !slices.Contains(people, id) {
				people = append(people, id)
			}
		}
	}
	return people, units
}

// sendReadyNotice reports whether anyone got the notice.
func (b *Bot) sendReadyNotice(r ShipPRRow, people []string) bool {
	body := r.Title
	if found := b.quickReviewLine(r); found != "" {
		body = found + " · " + body // first, because a lock screen cuts the end
	}
	delivered := false
	for _, id := range people {
		err := b.QueueInbox(id, inbox.KindPRReady,
			fmt.Sprintf("Ready to merge · %s/%s#%d", r.GHOwner, r.GHRepo, r.Number),
			truncateRunes(body, 200),
			inboxPRPath(r.GHOwner, r.GHRepo, r.Number, r.Project), "", r.Project)
		if err != nil {
			log.Printf("warn: inbox ready actor=%s pr=%s/%s#%d: %v", id, r.GHOwner, r.GHRepo, r.Number, err)
			continue
		}
		delivered = true
	}
	return delivered
}

// notifyReadyPR tells the people who worked on r, and records it on their sessions.
// people leaves out those who heard of this commit already because they follow the
// project; worked says that there was anyone at all.
func (b *Bot) notifyReadyPR(r ShipPRRow, people []string, worked bool, units []string) bool {
	delivered := b.sendReadyNotice(r, people)
	if !delivered && (!worked || len(people) > 0) {
		return false
	}
	for _, id := range units {
		if _, _, err := b.sessions.Patch(id, func(e *sessionstore.Entry) {
			e.NormalizePRs()
			for i := range e.PRs {
				if prMatches(e.PRs[i], r.GHOwner, r.GHRepo, r.Number) {
					e.PRs[i].ReadyNotifiedSHA = r.HeadSHA
				}
			}
		}); err != nil {
			log.Printf("warn: ready watermark thread=%s: %v", id, err)
		}
	}
	return delivered
}
