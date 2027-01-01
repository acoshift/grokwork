package bot

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/acoshift/grokwork/internal/ghpr"
	"github.com/acoshift/grokwork/internal/sessionstore"
)

func endedBot(t *testing.T, state string) (b *Bot, now func() string) {
	t.Helper()
	b, store := testBotSessions(t)
	drainBotOnCleanup(t, b)
	withProjectGitHub(t, b.cfg, "app", "acme", "app")
	e := sessionstore.Entry{Project: "app", SessionID: "s", Goal: "g"}
	e.UpsertPR(sessionstore.TrackedPR{Owner: "acme", Repo: "app", Number: 7, URL: "https://github.com/acme/app/pull/7", State: state, HeadSHA: "abc", Checks: "✓ 1"})
	if err := store.Set("w_1", e); err != nil {
		t.Fatal(err)
	}
	return b, func() string {
		t.Helper()
		got, _ := store.Get("w_1")
		got.NormalizePRs()
		return got.PRs[0].State
	}
}

// The poll reads the pull request while it is open, somebody merges it, and then the
// poll writes what it has read.
func TestPollDoesNotOpenAMergedPRAgain(t *testing.T) {
	for _, end := range []string{"MERGED", "CLOSED"} {
		b, now := endedBot(t, "OPEN")
		b.SetGHRunner(func(_ context.Context, _, _ string, args ...string) ([]byte, error) {
			line := strings.Join(args, " ")
			if strings.Contains(line, "pr checks") {
				b.ApplyPRTerminalState("acme", "app", 7, end) // while the poll goes on
				return []byte(`[]`), nil
			}
			return []byte(`{"number":7,"url":"https://github.com/acme/app/pull/7","state":"OPEN","headRefOid":"abd","headRefName":"x"}`), nil
		})
		b.pollPRStatuses(nil)
		if got := now(); got != end {
			t.Errorf("after the poll: %s, want %s", got, end)
		}
	}
}

func TestBeforeItsEnd(t *testing.T) {
	b, now := endedBot(t, "OPEN")
	info := func(state string, readAt time.Time) ghpr.Info {
		return ghpr.Info{Owner: "acme", Repo: "app", Number: 7, URL: "https://github.com/acme/app/pull/7", State: state, HeadSHA: "abc", ReadAt: readAt}
	}
	early := time.Now()
	b.ApplyPRTerminalState("acme", "app", 7, "CLOSED")
	for _, old := range []ghpr.Info{info("OPEN", early), info("OPEN", time.Time{})} {
		if err := b.applyPRInfo(nil, "w_1", old); err != errPREnded || now() != "CLOSED" {
			t.Fatalf("read at %v: err=%v state=%s", old.ReadAt, err, now())
		}
	}
	// Somebody opens it again, and merges it.
	if err := b.applyPRInfo(nil, "w_1", info("OPEN", time.Now())); err != nil || now() != "OPEN" {
		t.Fatalf("opened again: err=%v state=%s", err, now())
	}
	if err := b.applyPRInfo(nil, "w_1", info("MERGED", time.Now())); err != nil || now() != "MERGED" {
		t.Fatalf("merged: err=%v state=%s", err, now())
	}
	if err := b.applyPRInfo(nil, "w_1", info("OPEN", time.Now().Add(time.Hour))); err != errPREnded || now() != "MERGED" {
		t.Fatalf("a merge is final: err=%v state=%s", err, now())
	}
	// Also for those who write to the record without asking.
	e := sessionstore.Entry{}
	e.UpsertPR(sessionstore.TrackedPR{Owner: "acme", Repo: "app", Number: 7, State: "MERGED"})
	e.UpsertPR(sessionstore.TrackedPR{Owner: "acme", Repo: "app", Number: 7, State: "OPEN", IsDraft: true, Title: "new"})
	if e.PRs[0].State != "MERGED" || e.PRs[0].IsDraft || e.PRs[0].Title != "new" {
		t.Fatalf("upsert: %+v", e.PRs[0])
	}
}

// What a page learns from GitHub reaches every session, without a question to GitHub.
func TestNotePREnded(t *testing.T) {
	b, now := endedBot(t, "OPEN")
	b.SetGHRunner(func(_ context.Context, _, _ string, args ...string) ([]byte, error) {
		if line := strings.Join(args, " "); strings.Contains(line, "pr view") || strings.Contains(line, "pr checks") {
			t.Errorf("gh %s", line)
		}
		return nil, context.Canceled
	})
	b.NotePREnded("acme", "app", 7, "OPEN")
	b.NotePREnded("acme", "other", 7, "MERGED")
	b.drainWG.Wait()
	if got := now(); got != "OPEN" {
		t.Fatalf("state=%s", got)
	}
	b.NotePREnded("Acme", "App", 7, "merged")
	b.drainWG.Wait()
	if got := now(); got != "MERGED" {
		t.Fatalf("state=%s", got)
	}
}
