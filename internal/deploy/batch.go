package deploy

import (
	"errors"
	"fmt"
	"log"
	"slices"
	"strings"

	"github.com/acoshift/grokwork/internal/config"
)

// batch is the runs that one request started together. They share one notice at the
// end, or a release of ten services would send ten.
//
// It is in memory only, like the queue: runs do not survive a restart either.
type batch struct {
	ids  []string
	left int
}

func (e *Engine) trackBatch(ids []string) {
	if len(ids) < 2 {
		return
	}
	b := &batch{ids: ids, left: len(ids)}
	e.batchMu.Lock()
	defer e.batchMu.Unlock()
	for _, id := range ids {
		e.batches[id] = b
	}
}

// settleBatch counts a run that ended and sends the notice after the last one. It
// reports whether the run is part of a batch.
func (e *Engine) settleBatch(runID string) bool {
	e.batchMu.Lock()
	b, ok := e.batches[runID]
	last := false
	if ok {
		delete(e.batches, runID)
		b.left--
		last = b.left == 0
	}
	e.batchMu.Unlock()
	if last {
		e.notifyBatch(b)
	}
	return ok
}

// flushBatches sends the notices of batches that a shutdown cut off.
func (e *Engine) flushBatches() {
	e.batchMu.Lock()
	var open []*batch
	for _, b := range e.batches {
		if !slices.Contains(open, b) {
			open = append(open, b)
		}
	}
	clear(e.batches)
	e.batchMu.Unlock()
	for _, b := range open {
		e.notifyBatch(b)
	}
}

func (e *Engine) notifyBatch(b *batch) {
	if e.notifier == nil {
		return
	}
	runs := make([]Run, 0, len(b.ids))
	for _, id := range b.ids {
		if r, ok, err := e.store.Get(id); err == nil && ok {
			runs = append(runs, r)
		}
	}
	if len(runs) == 0 {
		return
	}
	content, good := e.formatBatchNotice(runs)
	r := runs[0]
	err := e.notifier.SendChannel(r.Project, content)
	if err == nil {
		return
	}
	if !errors.Is(err, config.ErrDiscordOff) {
		log.Printf("deploy: channel notice for %d runs: %v", len(runs), err)
	}
	if good == len(runs) || r.ActorID == "" {
		return
	}
	subject := fmt.Sprintf("Deploy to %s: %d of %d services done", r.Env, good, len(runs))
	if err := e.notifier.SendInbox(r.ActorID, subject, content, e.projectURL(r), r.Project); err != nil {
		log.Printf("deploy: inbox notice for %d runs: %v", len(runs), err)
	}
}

// formatBatchNotice builds one message for runs of one request, and counts the ones
// that succeeded.
func (e *Engine) formatBatchNotice(runs []Run) (string, int) {
	var done []string
	var rest strings.Builder
	icon := "✅"
	for _, r := range runs {
		if r.Status == StatusSucceeded {
			done = append(done, r.Service)
			continue
		}
		i, word := statusWords(r.Status)
		if icon != "❌" {
			icon = i
		}
		fmt.Fprintf(&rest, "\n%s **%s** %s", i, r.Service, word)
		if step := failedStep(r); step != "" && r.Status == StatusFailed {
			fmt.Fprintf(&rest, " at step `%s`", step)
		}
		if u := e.runURL(r); u != "" {
			fmt.Fprintf(&rest, " · <%s>", u)
		}
	}
	var b strings.Builder
	r := runs[0]
	fmt.Fprintf(&b, "%s **%d of %d services → %s** deployed · `%s`", icon, len(done), len(runs), r.Env, r.ShortSHA)
	if r.ActorName != "" {
		fmt.Fprintf(&b, " · by %s", r.ActorName)
	}
	if u := e.projectURL(r); u != "" {
		fmt.Fprintf(&b, " · <%s>", u)
	}
	if len(done) > 0 {
		fmt.Fprintf(&b, "\nDeployed: %s", strings.Join(done, ", "))
	}
	b.WriteString(rest.String())
	return clampDiscord(b.String()), len(done)
}
