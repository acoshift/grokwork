package bot

import (
	"errors"
	"log"
	"strings"
	"time"

	"github.com/acoshift/grokwork/internal/ghpr"
	"github.com/acoshift/grokwork/internal/sessionstore"
)

// A poll reads every open pull request first and writes what it read at its end, half a
// minute later. One that somebody merges or closes in between must not become open again,
// which would last until the next read, up to prViewInterval later.

var errPREnded = errors.New("the pull request ended while it was read")

// markPREnded notes that a pull request is known to have ended. It reports whether that
// is news: several pages can see the same end at once.
func (b *Bot) markPREnded(owner, repo string, number int) bool {
	key := mergeStatusKey(owner, repo, number)
	b.viewMu.Lock()
	defer b.viewMu.Unlock()
	if b.endedAt == nil {
		b.endedAt = map[string]time.Time{}
	}
	now := time.Now()
	for k, at := range b.endedAt {
		if now.Sub(at) > time.Hour { // no read takes that long
			delete(b.endedAt, k)
		}
	}
	before, known := b.endedAt[key]
	b.endedAt[key] = now
	return !known || now.Sub(before) > time.Minute
}

// beforeItsEnd reports that info says open only because it is older than the end that is
// stored. A merge is final. A closed pull request can be opened again, which somebody has
// to have read after it was closed.
func (b *Bot) beforeItsEnd(stored string, info ghpr.Info) bool {
	if !ghpr.IsTerminal(stored) || ghpr.IsTerminal(info.State) {
		return false
	}
	if strings.EqualFold(strings.TrimSpace(stored), "MERGED") || info.ReadAt.IsZero() {
		return true
	}
	b.viewMu.Lock()
	defer b.viewMu.Unlock()
	return !info.ReadAt.After(b.endedAt[mergeStatusKey(info.Owner, info.Repo, info.Number)])
}

// NotePREnded takes in that GitHub says MERGED or CLOSED, when a page has asked it before
// the poller did. Every session that tracks the pull request hears of it as from a poll.
// It returns at once.
func (b *Bot) NotePREnded(owner, repo string, number int, state string) {
	if b == nil || b.sessions == nil || number <= 0 || owner == "" || repo == "" || !ghpr.IsTerminal(state) || b.stopping.Load() {
		return
	}
	type tracked struct {
		threadID string
		pr       sessionstore.TrackedPR
	}
	var open []tracked
	for _, l := range b.sessions.List() {
		l.NormalizePRs()
		for _, pr := range l.PRs {
			if prMatches(pr, owner, repo, number) && !ghpr.IsTerminal(pr.State) {
				open = append(open, tracked{l.ThreadID, pr})
			}
		}
	}
	if len(open) == 0 || !b.markPREnded(owner, repo, number) {
		return
	}
	at := time.Now()
	b.drainWG.Go(func() {
		for _, t := range open {
			info := infoFromStored(t.pr)
			info.State, info.IsDraft, info.ReadAt = strings.ToUpper(strings.TrimSpace(state)), false, at
			if err := b.applyPRInfo(b.Discord(), t.threadID, info); err != nil {
				log.Printf("pr-status: ended %s/%s#%d thread=%s: %v", owner, repo, number, t.threadID, err)
				continue
			}
			b.tryCleanupTerminalPR(t.threadID)
		}
		b.KickNextSteps()
	})
}
