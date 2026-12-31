package bot

import (
	"strings"
	"testing"
	"time"

	"github.com/acoshift/grokwork/internal/config"
	"github.com/acoshift/grokwork/internal/ghpr"
	"github.com/acoshift/grokwork/internal/sessionstore"
)

func followBot(t *testing.T) *Bot {
	t.Helper()
	b, _ := mergeJobBot(t)
	b.cfg.WebAuth = &config.WebAuthConfig{Enabled: true}
	pc := b.cfg.Projects["app"]
	pc.AllowedUserIDs = []string{"u1", "u2", "google:g1"}
	b.cfg.Projects["app"] = pc
	return b
}

func imported(e *sessionstore.Entry) {
	e.OwnerID, e.SessionKind = "", sessionstore.SessionKindImportedPR
}

func putPR(t *testing.T, b *Bot, id string, e sessionstore.Entry) {
	t.Helper()
	if err := b.sessions.Set(id, e); err != nil {
		t.Fatal(err)
	}
}

func follow(t *testing.T, b *Bot, actor string, on bool) {
	t.Helper()
	if err := b.SetReadyNotices(actor, "app", on); err != nil {
		t.Fatal(err)
	}
}

// wantNotices runs a few polls and counts each person's notices.
func wantNotices(t *testing.T, b *Bot, step string, want map[string]int) {
	t.Helper()
	for range 3 {
		b.notifyReadyPRs()
	}
	for id, n := range want {
		items, err := b.Inbox().List(id)
		if err != nil {
			t.Fatal(err)
		}
		if len(items) != n {
			t.Fatalf("%s: %s has %d notices, want %d: %+v", step, id, len(items), n, items)
		}
	}
}

func newHead(t *testing.T, b *Bot, id string, n int, head string) {
	t.Helper()
	if _, _, err := b.sessions.Patch(id, func(e *sessionstore.Entry) {
		pr := e.PRs[0]
		pr.HeadSHA, pr.ReadyNotifiedSHA = head, ""
		e.UpsertPR(pr)
	}); err != nil {
		t.Fatal(err)
	}
	if !b.RememberMergeStatus("acme", "app", n, ghpr.MergeStatus{HeadSHA: head, BaseTip: "base", MergeStateStatus: "CLEAN"}, head, "base") {
		t.Fatal("merge status")
	}
}

func TestReadyFollowerHearsOfEveryPR(t *testing.T) {
	b := followBot(t)
	now := time.Now()
	putPR(t, b, "imported", readyEntry(2, now, imported))
	rememberMerge(t, b, 2, "CLEAN")
	wantNotices(t, b, "off by default", map[string]int{"u1": 0, "u2": 0, "google:g1": 0})

	follow(t, b, "u2", true)
	follow(t, b, "google:g1", true)
	wantNotices(t, b, "ready already", map[string]int{"u2": 0, "google:g1": 0})

	putPR(t, b, "other", readyEntry(3, now, imported))
	rememberMerge(t, b, 3, "CLEAN")
	wantNotices(t, b, "became ready", map[string]int{"u1": 0, "u2": 1, "google:g1": 1})
	newHead(t, b, "imported", 2, "head2")
	wantNotices(t, b, "new commit", map[string]int{"u1": 0, "u2": 2, "google:g1": 2})

	// A restart forgets the merge states and nothing else.
	again := New(b.cfg, b.sessions, b.history)
	drainBotOnCleanup(t, again)
	wantNotices(t, again, "restart, nothing calculated", map[string]int{"u2": 2, "google:g1": 2})
	rememberMerge(t, again, 3, "CLEAN")
	newHead(t, again, "imported", 2, "head2")
	wantNotices(t, again, "restart", map[string]int{"u2": 2, "google:g1": 2})

	follow(t, again, "u2", false)
	newHead(t, again, "imported", 2, "head3")
	wantNotices(t, again, "turned off", map[string]int{"u1": 0, "u2": 2, "google:g1": 3})
}

func TestReadyFollowerWhoWorkedOnIt(t *testing.T) {
	b := followBot(t)
	follow(t, b, "u1", true)
	follow(t, b, "u2", true)
	putPR(t, b, "work", readyEntry(1, time.Now(), nil)) // u1's
	rememberMerge(t, b, 1, "CLEAN")
	wantNotices(t, b, "both", map[string]int{"u1": 1, "u2": 1})

	// u2 heard as a follower, and then starts to work on the same commit.
	putPR(t, b, "imported", readyEntry(2, time.Now(), imported))
	rememberMerge(t, b, 2, "CLEAN")
	wantNotices(t, b, "imported", map[string]int{"u1": 2, "u2": 2})
	putPR(t, b, "imported", readyEntry(2, time.Now(), func(e *sessionstore.Entry) { e.OwnerID, e.WatcherIDs = "u2", []string{"u3"} }))
	wantNotices(t, b, "joined later", map[string]int{"u1": 2, "u2": 2, "u3": 1})
}

// Turning the switch on may not swallow the notice that somebody gets for their work.
func TestReadyFollowKeepsOwnNotice(t *testing.T) {
	b := followBot(t)
	putPR(t, b, "work", readyEntry(1, time.Now(), nil))
	rememberMerge(t, b, 1, "CLEAN")
	follow(t, b, "u1", true) // before the poll that would tell them
	follow(t, b, "u2", true)
	wantNotices(t, b, "own", map[string]int{"u1": 1, "u2": 0})
}

// After a restart, or when the base branch moves, GitHub has to calculate again
// whether a pull request can merge. What turns out ready then is not news.
func TestReadyFollowWhileMergeStateIsUnknown(t *testing.T) {
	b := followBot(t)
	for n := 1; n <= 2; n++ {
		putPR(t, b, string(rune('a'+n)), readyEntry(n, time.Now(), imported))
	}
	follow(t, b, "u2", true)
	wantNotices(t, b, "unknown", map[string]int{"u2": 0})
	rememberMerge(t, b, 1, "CLEAN")
	rememberMerge(t, b, 2, "DIRTY")
	wantNotices(t, b, "calculated", map[string]int{"u2": 0})
	rememberMerge(t, b, 2, "CLEAN")
	wantNotices(t, b, "conflict is gone", map[string]int{"u2": 1})
}

func TestReadyFollowerAccessAndOld(t *testing.T) {
	b := followBot(t)
	follow(t, b, "u1", true)
	follow(t, b, "u2", true)
	putPR(t, b, "old", readyEntry(4, time.Now().Add(-20*24*time.Hour), imported))
	rememberMerge(t, b, 4, "CLEAN")
	wantNotices(t, b, "old", map[string]int{"u1": 0, "u2": 0})

	pc := b.cfg.Projects["app"]
	allowed := pc.AllowedUserIDs
	pc.AllowedUserIDs = []string{"u1"}
	b.cfg.Projects["app"] = pc
	putPR(t, b, "imported", readyEntry(2, time.Now(), imported))
	rememberMerge(t, b, 2, "CLEAN")
	wantNotices(t, b, "lost access", map[string]int{"u1": 1, "u2": 0})

	// Still signed in somewhere, but not in this project.
	b.cfg.WebAuth.MemberDiscordIDs = []string{"u2"}
	newHead(t, b, "imported", 2, "head2")
	wantNotices(t, b, "no access to the project", map[string]int{"u1": 2, "u2": 0})
	pc.AllowedUserIDs = allowed
	b.cfg.Projects["app"] = pc
	wantNotices(t, b, "access is back", map[string]int{"u1": 2, "u2": 0})
}

func TestReadyFollowNeedsWebAuth(t *testing.T) {
	b, _ := mergeJobBot(t)
	if b.ReadyNoticesAvailable() || b.SetReadyNotices("u1", "app", true) == nil || b.ReadyNoticesOn("u1", "app") {
		t.Fatal("offered without web auth")
	}
	b = followBot(t)
	if err := b.SetReadyNotices("", "app", true); err == nil || !strings.Contains(err.Error(), "not available") {
		t.Fatalf("err=%v", err)
	}
}
