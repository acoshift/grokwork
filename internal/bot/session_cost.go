package bot

import (
	"cmp"
	"slices"
	"sync"

	"github.com/acoshift/grokwork/internal/history"
	"github.com/acoshift/grokwork/internal/spend"
)

// bareLogs keeps the turns of session logs without their text, so that a list of
// sessions with their costs does not read every transcript each time.
type bareLogs struct {
	mu   sync.Mutex
	logs map[string]bareLog
}

type bareLog struct {
	stamp history.Stamp
	turns []history.Turn
}

// bareTurns are the finished turns of a session, or none when it has no log. It can
// read a file, so never ask while holding a threadState.mu.
func (b *Bot) bareTurns(threadID string) []history.Turn {
	l := &b.bareLogs
	stamp, ok := b.history.Stamp(threadID)
	l.mu.Lock()
	kept, have := l.logs[threadID]
	if !ok {
		delete(l.logs, threadID)
	}
	l.mu.Unlock()
	if !ok {
		return nil
	}
	if have && kept.stamp == stamp {
		return kept.turns
	}
	th, err := b.history.Get(threadID)
	if err != nil {
		return nil
	}
	turns := make([]history.Turn, len(th.Turns))
	for i, t := range th.Turns {
		turns[i] = spend.Bare(t, th.Project)
		turns[i].Status, turns[i].RunKind = t.Status, t.RunKind
	}
	// The stamp is from before the read, so a turn that came in between is read again.
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.logs == nil {
		l.logs = map[string]bareLog{}
	}
	l.logs[threadID] = bareLog{stamp: stamp, turns: turns}
	return turns
}

// turnsCost adds up turns, and names the models whose runs have no known cost: they
// have no price, or their CLI did not say what they used. priced counts the others.
func (b *Bot) turnsCost(turns []history.Turn) (usd float64, unpriced []string, priced int) {
	for _, turn := range turns {
		row := spend.ForThread(history.Thread{Turns: []history.Turn{turn}}, b.cfg)
		usd += row.Dollars
		priced += row.Priced
		// A run that worked and reported no tokens cost something all the same.
		unknown := row.Unpriced > 0 || (turn.Usage == nil || turn.Usage.BilledTokens() == 0) && turn.Status == "done" && turn.RunKind != RunKindNotice
		if name := cmp.Or(turn.Model, "unknown"); unknown && !slices.Contains(unpriced, name) {
			unpriced = append(unpriced, name)
		}
	}
	return usd, unpriced, priced
}

// SessionCost is what a session has cost so far. known is false when no run of it has
// a known cost. With names in unpriced, usd is a minimum.
func (b *Bot) SessionCost(threadID string) (usd float64, unpriced []string, known bool) {
	if b == nil || b.history == nil {
		return 0, nil, false
	}
	usd, unpriced, priced := b.turnsCost(b.bareTurns(threadID))
	return usd, unpriced, priced > 0
}
