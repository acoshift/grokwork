package weekly

import (
	"iter"
	"maps"
	"strings"
	"sync"
	"time"

	"github.com/acoshift/grokwork/internal/history"
	"github.com/acoshift/grokwork/internal/spend"
)

// Logs reads the records of runs, and keeps what the summary needs of them without
// their text. Only logs that changed are read again, so a page does not depend on how
// large the history is.
type Logs struct {
	hist  *history.Store
	calls spend.CallSource
	asked func(history.Turn) bool

	mu      sync.Mutex
	threads map[string]thread
	offset  int64
	called  []logTurn
}

type thread struct {
	stamp history.Stamp
	turns []logTurn
}

type logTurn struct {
	// turn has no text: see spend.Bare.
	turn       history.Turn
	start, end time.Time
	// asked: a person sent the message. code: the run may change code.
	asked, code, unreported bool
}

// NewLogs reads nothing yet. calls are the runs outside of sessions. asked reports
// whether a person asked for a turn, and not grokwork itself.
func NewLogs(hist *history.Store, calls spend.CallSource, asked func(history.Turn) bool) *Logs {
	return &Logs{hist: hist, calls: calls, asked: asked, threads: map[string]thread{}}
}

// Turns is what Logs had at one moment.
type Turns struct {
	byThread map[string][]logTurn
	calls    []logTurn
}

// From returns every run since from, and possibly older ones.
func (l *Logs) From(from time.Time) (Turns, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	stamps, err := l.hist.Stamps()
	if err != nil {
		return Turns{}, err
	}
	maps.DeleteFunc(l.threads, func(id string, _ thread) bool { _, ok := stamps[id]; return !ok })
	for id, stamp := range stamps {
		// Nobody wrote to this one since, so it has nothing newer.
		if stamp.ModTime.Before(from) || l.threads[id].stamp == stamp {
			continue
		}
		th, err := l.hist.Get(id)
		if err != nil {
			continue // the spend page leaves it out as well
		}
		kept := thread{stamp: stamp}
		for _, t := range th.Turns {
			if lt, ok := l.take(t, th.Project); ok {
				kept.turns = append(kept.turns, lt)
			}
		}
		l.threads[id] = kept
	}
	if l.calls != nil {
		offset, err := l.calls.TurnsFrom(l.offset, func(t history.Turn) {
			if lt, ok := l.take(t, ""); ok {
				lt.asked, lt.code = false, false // no session
				l.called = append(l.called, lt)
			}
		})
		if err != nil {
			return Turns{}, err
		}
		l.offset = offset
	}
	out := Turns{byThread: make(map[string][]logTurn, len(l.threads)), calls: l.called}
	for id, th := range l.threads {
		out.byThread[id] = th.turns
	}
	return out, nil
}

func (l *Logs) take(t history.Turn, project string) (logTurn, bool) {
	end, err := time.Parse(time.RFC3339Nano, strings.TrimSpace(t.At))
	if err != nil {
		return logTurn{}, false // it belongs to no week
	}
	out := logTurn{turn: spend.Bare(t, project), start: end, end: end, asked: l.asked(t), unreported: spend.Unreported(t)}
	if d, err := time.ParseDuration(strings.ReplaceAll(t.Elapsed, " ", "")); err == nil {
		out.start = end.Add(-d)
	}
	// Old records do not say the kind. A failed start names no agent.
	started := t.Agent != "" || t.Status == "done"
	out.code = started && (t.RunKind == "" || t.RunKind == "fix")
	return out, true
}

func (t Turns) all() iter.Seq[logTurn] {
	return func(yield func(logTurn) bool) {
		for _, turns := range t.byThread {
			for _, lt := range turns {
				if !yield(lt) {
					return
				}
			}
		}
		for _, lt := range t.calls {
			if !yield(lt) {
				return
			}
		}
	}
}

// within is the part in w, for the spend package.
func (t Turns) within(w Window) spend.ThreadSource { return source{t, w} }

type source struct {
	turns Turns
	w     Window
}

func (s source) Walk(fn func(history.Thread) error) error {
	var th history.Thread
	for lt := range s.turns.all() {
		if s.w.has(lt.end) {
			th.Turns = append(th.Turns, lt.turn)
		}
	}
	return fn(th)
}
