package bot

import (
	"log"
	"strings"

	"github.com/acoshift/grokwork/internal/sessionstore"
)

// ApplyPRTerminalState finds every session tracking owner/repo#number, sets State
// (MERGED or CLOSED), and kicks off terminal cleanup when that thread's PRs are
// all done. The session store patch is synchronous so the web merge/close
// redirect can report affected sessions immediately; worktree removal is
// best-effort and can take tens of seconds of git, so it runs in a goroutine
// (same cleanup the PR-status poller would eventually do).
// Returns affected thread IDs. Discord cards are not required (s may be nil).
func (b *Bot) ApplyPRTerminalState(owner, repo string, number int, state string) []string {
	if b == nil || b.sessions == nil || number <= 0 {
		return nil
	}
	owner = strings.TrimSpace(owner)
	repo = strings.TrimSpace(repo)
	state = strings.ToUpper(strings.TrimSpace(state))
	if state != "MERGED" && state != "CLOSED" {
		return nil
	}
	b.markPREnded(owner, repo, number)
	var affected []string
	for _, listed := range b.sessions.List() {
		threadID := listed.ThreadID
		e, ok := b.sessions.Get(threadID)
		if !ok {
			continue
		}
		e.NormalizePRs()
		matched := false
		for _, pr := range e.PRs {
			if prMatches(pr, owner, repo, number) {
				matched = true
				break
			}
		}
		if !matched {
			continue
		}
		key := ""
		for _, pr := range e.PRs {
			if prMatches(pr, owner, repo, number) {
				key = pr.PRKey()
				break
			}
		}
		if key == "" {
			continue
		}
		var headSHA string
		_, _, err := b.sessions.Patch(threadID, func(ent *sessionstore.Entry) {
			ok := ent.PatchPR(key, func(p *sessionstore.TrackedPR) {
				headSHA = p.HeadSHA
				p.State = state
				p.IsDraft = false
			})
			if ok {
				ent.ApplyAutoLabel(ent.SuggestAutoLabel(false))
			}
		})
		if err != nil {
			log.Printf("web-pr: patch thread=%s: %v", threadID, err)
			continue
		}
		if b.reviews != nil {
			if _, rerr := b.reviews.ObsoletePendingForPR(owner, repo, number, state, headSHA); rerr != nil {
				log.Printf("web-pr: obsolete reviews %s/%s#%d: %v", owner, repo, number, rerr)
			}
		}
		affected = append(affected, threadID)
		// Capture for the goroutine; tryCleanupTerminalPR re-reads the store.
		// Join drainWG so Stop / test TempDir cleanup wait for the session write.
		id := threadID
		b.drainWG.Go(func() { b.tryCleanupTerminalPR(id) })
	}
	// Closing does not move the base. A merge does, so other open PRs on
	// this repo are calculated again without waiting for the next poll.
	if state == "MERGED" {
		b.scheduleSiblingMergeStatus(owner, repo, number)
		project := ""
		title, url := "", ""
		if len(affected) > 0 {
			if e, ok := b.sessions.Get(affected[0]); ok {
				project = e.Project
				e.NormalizePRs()
				for _, pr := range e.PRs {
					if prMatches(pr, owner, repo, number) {
						title = pr.Title
						url = pr.URL
						break
					}
				}
			}
		}
		if project != "" {
			b.notePRMerged(project, owner, repo, number, title, url)
		}
	}
	return affected
}

func prMatches(pr sessionstore.TrackedPR, owner, repo string, number int) bool {
	pr.FillOwnerRepoFromURL()
	if pr.Number != number {
		return false
	}
	if owner != "" && repo != "" {
		return strings.EqualFold(pr.Owner, owner) && strings.EqualFold(pr.Repo, repo)
	}
	return true
}

// FindThreadsByPR returns thread IDs tracking the PR (read-only helper for tests/UI).
func (b *Bot) FindThreadsByPR(owner, repo string, number int) []string {
	if b == nil || b.sessions == nil {
		return nil
	}
	var out []string
	for _, listed := range b.sessions.List() {
		e, ok := b.sessions.Get(listed.ThreadID)
		if !ok {
			continue
		}
		e.NormalizePRs()
		for _, pr := range e.PRs {
			if prMatches(pr, owner, repo, number) {
				out = append(out, listed.ThreadID)
				break
			}
		}
	}
	return out
}
