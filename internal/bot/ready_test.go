package bot

import (
	"testing"
	"time"

	"github.com/acoshift/grokwork/internal/ghpr"
	"github.com/acoshift/grokwork/internal/inbox"
	"github.com/acoshift/grokwork/internal/sessionstore"
)

func readyEntry(n int, opened time.Time, edit func(*sessionstore.Entry)) sessionstore.Entry {
	e := sessionstore.Entry{
		Project: "app", OwnerID: "u1", UpdatedAt: opened.UTC().Format(time.RFC3339),
		PRs: []sessionstore.TrackedPR{{
			Number: n, State: "OPEN", Title: "Change", Owner: "acme", Repo: "app",
			URL:    "https://github.com/acme/app/pull/" + string(rune('0'+n)),
			Checks: "✓ 1", HeadSHA: "head", BaseSHA: "base", CreatedAt: opened,
		}},
	}
	if edit != nil {
		edit(&e)
	}
	return e
}

func rememberMerge(t *testing.T, b *Bot, n int, state string) {
	t.Helper()
	if !b.RememberMergeStatus("acme", "app", n, ghpr.MergeStatus{HeadSHA: "head", BaseTip: "base", MergeStateStatus: state}, "head", "base") {
		t.Fatalf("remember #%d", n)
	}
}

func TestListReadyToMerge(t *testing.T) {
	b, _ := mergeJobBot(t)
	now := time.Now()
	old := now.Add(-20 * 24 * time.Hour)
	set := func(id string, e sessionstore.Entry) {
		if err := b.sessions.Set(id, e); err != nil {
			t.Fatal(err)
		}
	}
	set("ready", readyEntry(1, now, nil))
	set("imported", readyEntry(2, now, func(e *sessionstore.Entry) {
		e.OwnerID, e.SessionKind = "", sessionstore.SessionKindImportedPR
	}))
	set("draft", readyEntry(3, now, func(e *sessionstore.Entry) { e.PRs[0].IsDraft = true }))
	set("pending", readyEntry(4, now, func(e *sessionstore.Entry) { e.PRs[0].Checks = "✓ 1 · … 1" }))
	set("conflict", readyEntry(5, now, nil))
	set("unknown", readyEntry(6, now, nil))
	set("old", readyEntry(7, old, nil))
	set("changes", readyEntry(8, now, func(e *sessionstore.Entry) { e.PRs[0].Review = "CHANGES_REQUESTED" }))
	set("pushed", readyEntry(9, old, func(e *sessionstore.Entry) { e.PRs[0].HeadAt = now }))
	for _, n := range []int{1, 2, 3, 4, 7, 8, 9} {
		rememberMerge(t, b, n, "CLEAN")
	}
	rememberMerge(t, b, 5, "DIRTY")

	got := b.ListReadyToMerge("app", nil)
	numbers := map[int]bool{}
	for _, r := range got.Rows {
		numbers[r.Number] = true
	}
	if len(numbers) != 3 || !numbers[1] || !numbers[2] || !numbers[9] || got.Matched != 3 || got.Old != 1 {
		t.Fatalf("ready=%v matched=%d old=%d", numbers, got.Matched, got.Old)
	}
	if hidden := b.ListReadyToMerge("", []string{}); len(hidden.Rows) != 0 || hidden.Matched != 0 || hidden.Old != 0 {
		t.Fatalf("a viewer without projects sees %+v", hidden)
	}
}

func TestNotifyReadyPRsOncePerCommit(t *testing.T) {
	b, _ := mergeJobBot(t)
	now := time.Now()
	for id, e := range map[string]sessionstore.Entry{
		"work": readyEntry(1, now, func(e *sessionstore.Entry) { e.WatcherIDs = []string{"u2"} }),
		// A review session tracks the pull request too, and is not its work.
		"review":   readyEntry(1, now, func(e *sessionstore.Entry) { e.OwnerID, e.SessionKind = "u3", sessionstore.SessionKindPRReview }),
		"imported": readyEntry(2, now, func(e *sessionstore.Entry) { e.OwnerID, e.SessionKind = "", sessionstore.SessionKindImportedPR }),
	} {
		if err := b.sessions.Set(id, e); err != nil {
			t.Fatal(err)
		}
	}
	rememberMerge(t, b, 1, "CLEAN")
	rememberMerge(t, b, 2, "CLEAN")

	if n := b.notifyReadyPRs(); n != 1 {
		t.Fatalf("sent for %d pull requests", n)
	}
	if n := b.notifyReadyPRs(); n != 0 {
		t.Fatalf("sent again for %d", n)
	}
	for id, want := range map[string]int{"u1": 1, "u2": 1, "u3": 0} {
		items, err := b.Inbox().List(id)
		if err != nil {
			t.Fatal(err)
		}
		if len(items) != want || want == 1 && (items[0].Kind != inbox.KindPRReady || items[0].Subject != "Ready to merge · acme/app#1" || items[0].URL != "/prs/acme/app/1?project=app") {
			t.Fatalf("%s: %+v", id, items)
		}
	}

	// A new commit is a new notice, and learning it keeps the earlier record.
	if _, _, err := b.sessions.Patch("work", func(e *sessionstore.Entry) {
		pr := e.PRs[0]
		pr.HeadSHA, pr.ReadyNotifiedSHA = "head2", ""
		e.UpsertPR(pr)
	}); err != nil {
		t.Fatal(err)
	}
	e, _ := b.sessions.Get("work")
	if e.PRs[0].HeadAt.IsZero() || e.PRs[0].ReadyNotifiedSHA != "head" {
		t.Fatalf("pr=%+v", e.PRs[0])
	}
}
