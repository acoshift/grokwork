package spend

import (
	"maps"
	"strings"
	"sync"
	"time"

	"github.com/acoshift/grokwork/internal/config"
	"github.com/acoshift/grokwork/internal/history"
)

// CallSource is the record of calls outside of sessions. *quickreview.Store
// satisfies it.
type CallSource interface {
	// UsageRev changes with every new call.
	UsageRev() uint64
	// TurnsFrom calls fn for each call recorded after offset, and returns the offset
	// for the next time.
	TurnsFrom(offset int64, fn func(history.Turn)) (int64, error)
}

// Months answers what a project cost in the current UTC month, often and fast: the
// spending limit asks before every run. It keeps this month's turns without their
// text, and reads only the logs that changed since the last time. There is nothing to
// save: the logs are the record, so a restart cannot make it wrong. The figures come
// from Build, like those of the spend page.
type Months struct {
	hist  *history.Store
	calls CallSource

	mu      sync.Mutex
	month   string
	read    bool // of month, at the revisions below
	histRev uint64
	callRev uint64
	threads map[string]monthThread
	offset  int64
	called  []history.Turn
}

type monthThread struct {
	stamp history.Stamp
	log   history.Thread
}

// NewMonths reads nothing yet. calls may be nil.
func NewMonths(hist *history.Store, calls CallSource) *Months {
	return &Months{hist: hist, calls: calls}
}

// Month is what a project cost in one month.
type Month struct {
	// Key is the UTC month, "2006-01".
	Key string
	// Row adds up the turns. Dollars leaves out the Unpriced ones.
	Row
	// UnpricedModels are the models of the Unpriced turns.
	UnpricedModels []string
	// Unreported counts the runs whose CLI did not say what they used, as when they
	// were stopped. They are not in Row at all.
	Unreported int
}

// Minimum reports that some runs cost an amount nobody knows, so that Dollars is the
// least the month cost, and not the total.
func (m Month) Minimum() bool { return m.Unpriced > 0 || m.Unreported > 0 }

// Unreported reports a run whose CLI did not say what it used. Turns that ran no CLI
// name no agent.
func Unreported(t history.Turn) bool {
	return strings.TrimSpace(t.Agent) != "" && turnTokens(t).IsZero()
}

// Project adds up what project cost in the UTC month of now.
func (m *Months) Project(project string, p Pricer, now time.Time) (Month, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := m.refresh(now.UTC()); err != nil {
		return Month{}, err
	}
	rep, err := Build(m, p, Query{Project: project})
	if err != nil {
		return Month{}, err
	}
	out := Month{Key: m.month, Row: rep.Total, UnpricedModels: rep.UnpricedModels}
	_ = m.Walk(func(th history.Thread) error {
		for _, t := range th.Turns {
			if t.Project == project && Unreported(t) {
				out.Unreported++
			}
		}
		return nil
	})
	return out, nil
}

// Models says when each model last ran in the UTC month of now, by its name in the
// price table.
func (m *Months) Models(now time.Time) (map[string]time.Time, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := m.refresh(now.UTC()); err != nil {
		return nil, err
	}
	out := map[string]time.Time{}
	err := m.Walk(func(th history.Thread) error {
		for _, t := range th.Turns {
			at, err := time.Parse(time.RFC3339Nano, strings.TrimSpace(t.At))
			if name := config.ModelRateKey(t.Model); err == nil && name != "" && at.After(out[name]) {
				out[name] = at.UTC()
			}
		}
		return nil
	})
	return out, err
}

// Walk makes the turns that are kept a ThreadSource. The caller holds m.mu.
func (m *Months) Walk(fn func(history.Thread) error) error {
	for th := range maps.Values(m.threads) {
		if err := fn(th.log); err != nil {
			return err
		}
	}
	return fn(history.Thread{Turns: m.called})
}

// refresh reads what is new. The caller holds m.mu.
func (m *Months) refresh(now time.Time) error {
	month := now.Format("2006-01")
	if month != m.month {
		m.month, m.read = month, false
		m.threads, m.offset, m.called = map[string]monthThread{}, 0, nil
	}
	// Read before the logs: what is written meanwhile then counts as new next time.
	var histRev, callRev uint64
	if m.hist != nil {
		histRev = m.hist.Rev()
	}
	if m.calls != nil {
		callRev = m.calls.UsageRev()
	}
	if m.hist != nil && (!m.read || histRev != m.histRev) {
		if err := m.readLogs(time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, time.UTC)); err != nil {
			m.read = false
			return err
		}
	}
	if m.calls != nil && (!m.read || callRev != m.callRev) {
		offset, err := m.calls.TurnsFrom(m.offset, func(t history.Turn) {
			if monthKey(t.At) == month {
				m.called = append(m.called, Bare(t, ""))
			}
		})
		if err != nil {
			m.read = false
			return err
		}
		m.offset = offset
	}
	m.read, m.histRev, m.callRev = true, histRev, callRev
	return nil
}

func (m *Months) readLogs(start time.Time) error {
	stamps, err := m.hist.Stamps()
	if err != nil {
		return err
	}
	maps.DeleteFunc(m.threads, func(id string, _ monthThread) bool { _, ok := stamps[id]; return !ok })
	for id, stamp := range stamps {
		// A log that nobody wrote to this month has no turn of it.
		if stamp.ModTime.Before(start) || m.threads[id].stamp == stamp {
			continue
		}
		th, err := m.hist.Get(id)
		if err != nil {
			continue // Store.Walk, and so the spend page, leaves it out as well
		}
		kept := history.Thread{ThreadID: id}
		for _, t := range th.Turns {
			if monthKey(t.At) == m.month {
				kept.Turns = append(kept.Turns, Bare(t, th.Project))
			}
		}
		m.threads[id] = monthThread{stamp: stamp, log: kept}
	}
	return nil
}

// Bare is what the sums need of a turn. Prompts and replies can be megabytes.
func Bare(t history.Turn, project string) history.Turn {
	if p := strings.TrimSpace(t.Project); p != "" {
		project = p
	}
	return history.Turn{At: t.At, Project: strings.TrimSpace(project), Agent: t.Agent, Model: t.Model, Usage: t.Usage}
}

var _ Pricer = (*config.Config)(nil)
