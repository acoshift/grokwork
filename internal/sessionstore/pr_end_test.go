package sessionstore

import (
	"testing"
	"time"
)

func TestPREndedAt(t *testing.T) {
	known := time.Date(2026, 3, 4, 0, 0, 0, 0, time.UTC)
	pr := func(state string, ended time.Time) TrackedPR {
		return TrackedPR{Owner: "acme", Repo: "app", Number: 1, State: state, EndedAt: ended}
	}
	var e Entry
	step := func(name string, p TrackedPR, ok func(time.Time) bool) {
		t.Helper()
		e.UpsertPR(p)
		if got := e.PRs[0].EndedAt; !ok(got) {
			t.Fatalf("%s: %v", name, got)
		}
	}
	none := func(at time.Time) bool { return at.IsZero() }
	now := func(at time.Time) bool { return time.Since(at) < time.Minute }
	step("open", pr("OPEN", time.Time{}), none)
	step("closed now", pr("CLOSED", time.Time{}), now)
	step("reopened", pr("OPEN", time.Time{}), none)
	step("merged, and GitHub says when", pr("MERGED", known), known.Equal)
	step("a later read without the time", pr("MERGED", time.Time{}), known.Equal)

	e = Entry{}
	step("first seen after its end", pr("MERGED", time.Time{}), none)
	step("read again", pr("MERGED", time.Time{}), none)
	step("GitHub says when", pr("MERGED", known), known.Equal)

	e = Entry{}
	step("open", pr("OPEN", time.Time{}), none)
	e.PatchPR(e.PRs[0].PRKey(), func(p *TrackedPR) { p.State = "MERGED" })
	if !now(e.PRs[0].EndedAt) {
		t.Fatalf("patched: %v", e.PRs[0].EndedAt)
	}
}
