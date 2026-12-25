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

// clipTodaySessions applies the sessions-list mine/active filter, sorts live
// runs first then newest UpdatedAt, and caps the page.
func clipTodaySessions(threads []history.Summary, f sessionFilters, now time.Time) ([]history.Summary, int) {
	rows := filterSessionRows(threads, f, now)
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
