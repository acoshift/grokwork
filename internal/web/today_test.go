package web

import (
	"fmt"
	"testing"
	"time"

	"github.com/acoshift/grokwork/internal/history"
	"github.com/acoshift/grokwork/internal/sessionstore"
)

func TestClipTodaySessionsCapRunningFirstAndEmptyActor(t *testing.T) {
	now := time.Date(2026, 9, 16, 12, 0, 0, 0, time.UTC)
	rows := make([]history.Summary, 0, 42)
	for i := range 41 {
		rows = append(rows, history.Summary{
			ThreadID:  fmt.Sprintf("s-%02d", i),
			Project:   "proj",
			OwnerID:   "u1",
			Goal:      fmt.Sprintf("g-%02d", i),
			Label:     sessionstore.LabelOpen,
			UpdatedAt: now.Add(time.Duration(i) * time.Minute).UTC().Format(time.RFC3339),
		})
	}
	rows = append(rows, history.Summary{
		ThreadID:  "running-old",
		Project:   "proj",
		OwnerID:   "u1",
		Goal:      "live run",
		Label:     sessionstore.LabelOpen,
		Running:   true,
		UpdatedAt: now.Add(-48 * time.Hour).UTC().Format(time.RFC3339),
	})
	f := sessionFilters{State: "active", Owner: sessionOwnerMine, ViewerID: "u1"}
	got, matched := clipTodaySessions(rows, f, now)
	if matched != 42 {
		t.Fatalf("matched=%d want 42", matched)
	}
	if len(got) != todaySessionCap {
		t.Fatalf("shown=%d want %d", len(got), todaySessionCap)
	}
	if got[0].ThreadID != "running-old" {
		t.Fatalf("running should sort first: %s", got[0].ThreadID)
	}
	if got[1].ThreadID != "s-40" {
		t.Fatalf("newest idle after running: %s", got[1].ThreadID)
	}

	empty, n := clipTodaySessions(rows, sessionFilters{
		State: "active", Owner: sessionOwnerMine, ViewerID: "",
	}, now)
	if n != 0 || len(empty) != 0 {
		t.Fatalf("empty actor matched=%d shown=%d", n, len(empty))
	}

	other, n := clipTodaySessions(rows, sessionFilters{
		State: "active", Owner: sessionOwnerMine, ViewerID: "other",
	}, now)
	if n != 0 || len(other) != 0 {
		t.Fatalf("stranger matched=%d shown=%d", n, len(other))
	}
}
