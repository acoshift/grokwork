package web

import (
	"cmp"
	"slices"
	"time"

	"github.com/acoshift/grokwork/internal/history"
)

// todaySessionCap is how many of the viewer's active sessions Today may
// return. TodaySessionMatched is the pre-cap total so the page can say so.
const todaySessionCap = 40

// todayMergedFor is how long a session stays on Today once all its pull
// requests are merged or closed, counted from the last merge or the last work in it. The sessions list keeps it longer
// (activeRecency).
const todayMergedFor = 3 * time.Hour

// clipTodaySessions applies the sessions-list mine/active filter, drops work that
// has shipped, sorts live runs first then newest UpdatedAt, and caps the page.
func clipTodaySessions(threads []history.Summary, f sessionFilters, now time.Time) ([]history.Summary, int) {
	rows := slices.DeleteFunc(filterSessionRows(threads, f, now), func(t history.Summary) bool {
		return t.AllPRsTerminal && !t.Running && t.Mode != "case" && !changedWithin(t, now, todayMergedFor)
	})
	slices.SortFunc(rows, cmpTodaySession)
	matched := len(rows)
	if len(rows) > todaySessionCap {
		rows = rows[:todaySessionCap]
	}
	return rows, matched
}

func cmpTodaySession(a, b history.Summary) int {
	if a.Running != b.Running {
		if a.Running {
			return -1
		}
		return 1
	}
	if n := cmp.Compare(b.UpdatedAt, a.UpdatedAt); n != 0 {
		return n
	}
	return cmp.Compare(a.ThreadID, b.ThreadID)
}
