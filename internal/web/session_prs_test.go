package web

import (
	"testing"

	"github.com/acoshift/grokwork/internal/history"
	"github.com/acoshift/grokwork/internal/sessionstore"
)

func TestSummaryPRsDisplayState(t *testing.T) {
	got := summaryPRs([]sessionstore.TrackedPR{
		{Number: 7, State: "open", Owner: "acme", Repo: "app", Checks: "✓ 1 · ✗ 2"},
		{Number: 8, State: "OPEN", IsDraft: true, Owner: "acme", Repo: "lib"},
		{Number: 9, State: "MERGED", Checks: "✗ 1", Owner: "acme", Repo: "app"},
		{Number: 0, URL: "https://example.com/not-a-number"},
	})
	if len(got) != 3 {
		t.Fatalf("len=%d want 3 (numberless PR dropped): %+v", len(got), got)
	}
	if got[0].State != "OPEN" || !got[0].Failing {
		t.Fatalf("open failing: %+v", got[0])
	}
	if got[1].State != "DRAFT" || got[1].Failing {
		t.Fatalf("draft: %+v", got[1])
	}
	if got[2].State != "MERGED" || got[2].Failing {
		t.Fatalf("merged must not stay CI failing: %+v", got[2])
	}
	if summaryPRs(nil) != nil {
		t.Fatal("empty input must stay nil")
	}
}

func TestApplySessionOverlayMigratesLegacyPR(t *testing.T) {
	var row history.Summary
	applySessionOverlay(&row, sessionstore.Listed{Entry: sessionstore.Entry{
		PRNumber: 4,
		PRState:  "CLOSED",
		PRURL:    "https://github.com/acme/app/pull/4",
	}})
	if len(row.PRs) != 1 || row.PRs[0].Number != 4 || row.PRs[0].State != "CLOSED" ||
		row.PRs[0].Owner != "acme" || row.PRs[0].Repo != "app" {
		t.Fatalf("legacy PR: %+v", row.PRs)
	}
}
