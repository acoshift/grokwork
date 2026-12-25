package web

import (
	"fmt"
	"testing"

	"github.com/acoshift/grokwork/internal/bot"
	"github.com/acoshift/grokwork/internal/sessionstore"
)

func seedLinkableCases(t *testing.T, srv *Server) {
	t.Helper()
	seed := map[string]sessionstore.Entry{
		"thread-old": {
			SessionID: "s-old", Project: "proj", Mode: "case", Phase: "closed",
			CaseKey: "PROJ-9", CustomerTitle: "Retry storm in billing", Resolution: "fixed",
		},
		"thread-new": {
			SessionID: "s-new", Project: "proj", Mode: "case", Phase: "investigate",
			CaseKey: "PROJ-14", CustomerTitle: "Retry storm in invoicing",
		},
	}
	for id, e := range seed {
		if err := srv.sessions.Set(id, e); err != nil {
			t.Fatal(err)
		}
	}
}

// TestCaseLinkCap pins the cap and, more importantly, what it counts: the
// canonicalised list, so duplicates and a self-reference cannot pad it.
func TestCaseLinkCap(t *testing.T) {
	srv, _, _ := fixEnabledServer(t)
	seedLinkableCases(t, srv)
	// bot.MaxRelatedCases targets to point at, plus one over.
	for i := 1; i <= bot.MaxRelatedCases+1; i++ {
		if err := srv.sessions.Set(fmt.Sprintf("t-%d", i), sessionstore.Entry{
			Project: "proj", Mode: "case", Phase: "intake",
			CaseKey: fmt.Sprintf("PROJ-%d", 100+i), CustomerTitle: "filler",
		}); err != nil {
			t.Fatal(err)
		}
	}
	for i := 1; i <= bot.MaxRelatedCases; i++ {
		if err := srv.bot.LinkCase("thread-new", fmt.Sprintf("PROJ-%d", 100+i)); err != nil {
			t.Fatalf("link %d: %v", i, err)
		}
	}
	if err := srv.bot.LinkCase("thread-new", fmt.Sprintf("PROJ-%d", 100+bot.MaxRelatedCases+1)); err == nil {
		t.Fatalf("linking past the cap of %d should be refused", bot.MaxRelatedCases)
	}
	// Re-linking one that is already there is a no-op, not a cap violation.
	if err := srv.bot.LinkCase("thread-new", "PROJ-101"); err != nil {
		t.Fatalf("re-linking an existing reference should succeed: %v", err)
	}
	if got := len(mustEntry(t, srv, "thread-new").RelatedCaseKeys()); got != bot.MaxRelatedCases {
		t.Fatalf("links = %d, want %d", got, bot.MaxRelatedCases)
	}
}

func mustEntry(t *testing.T, srv *Server, threadID string) sessionstore.Entry {
	t.Helper()
	e, ok := srv.sessions.Get(threadID)
	if !ok {
		t.Fatalf("no entry %s", threadID)
	}
	return e
}
