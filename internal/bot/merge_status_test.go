package bot

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/bwmarrin/discordgo"

	"github.com/acoshift/grokwork/internal/config"
	"github.com/acoshift/grokwork/internal/ghpr"
	"github.com/acoshift/grokwork/internal/gitworktree"
	"github.com/acoshift/grokwork/internal/sessionstore"
)

const (
	mergeHead      = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	mergeBase      = "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
	mergeBaseMoved = "cccccccccccccccccccccccccccccccccccccccc"
)

func TestMergeStatusBackgroundCycle(t *testing.T) {
	b, store := testBotSessions(t)
	drainBotOnCleanup(t, b)
	withProjectGitHub(t, b.cfg, "app", "acme", "app")

	const url = "https://github.com/acme/app/pull/7"
	e := sessionstore.Entry{Project: "app", SessionID: "s-merge"}
	e.UpsertPR(sessionstore.TrackedPR{
		URL: url, Number: 7, State: "OPEN", Title: "ship",
		HeadSHA: mergeHead, HeadRef: "feat", Owner: "acme", Repo: "app",
	})
	if err := store.Set("merge-unit", e); err != nil {
		t.Fatal(err)
	}

	var mu sync.Mutex
	viewBase := mergeBase
	var calcs int
	b.mergeCommits = func(ctx context.Context, repo, base, head string) (gitworktree.CommitMerge, error) {
		mu.Lock()
		calcs++
		mu.Unlock()
		if base == mergeBaseMoved {
			return gitworktree.CommitMerge{Mergeable: "CONFLICTING", MergeStateStatus: "DIRTY"}, nil
		}
		return gitworktree.CommitMerge{Mergeable: "MERGEABLE", MergeStateStatus: "CLEAN"}, nil
	}
	b.SetGHRunner(func(ctx context.Context, dir, name string, args ...string) ([]byte, error) {
		joined := strings.Join(args, " ")
		if raw, ok := graphQLBudgetReply(joined); ok {
			return raw, nil
		}
		fields := ghJSONFields(args)
		if ghJSONField(fields, "mergeable") || ghJSONField(fields, "mergeStateStatus") {
			t.Errorf("poll asked GitHub for mergeability: %s", joined)
		}
		switch {
		case strings.HasPrefix(joined, "pr list"):
			return []byte(`[]`), nil
		case strings.HasPrefix(joined, "pr checks"):
			return []byte(`[]`), nil
		case strings.HasPrefix(joined, "pr view"):
			mu.Lock()
			base := viewBase
			mu.Unlock()
			return []byte(`{"number":7,"url":"` + url + `","title":"ship","state":"OPEN","isDraft":false,"reviewDecision":"APPROVED","headRefOid":"` + mergeHead + `","headRefName":"feat","baseRefName":"main","baseRefOid":"` + base + `"}`), nil
		default:
			t.Fatalf("unexpected gh: %s", joined)
			return nil, nil
		}
	})

	b.runPRStatusPollCycle("test")

	mu.Lock()
	gotCalcs := calcs
	mu.Unlock()
	if gotCalcs != 1 {
		t.Fatalf("merge-status calculations=%d want 1", gotCalcs)
	}
	st, ok := b.CurrentMergeStatus("acme", "app", 7, mergeHead, mergeBase)
	if !ok || st.MergeStateStatus != "CLEAN" || st.Mergeable != "MERGEABLE" || st.HeadSHA != mergeHead || st.BaseTip != mergeBase {
		t.Fatalf("retained %+v ok=%v", st, ok)
	}

	b.runPRStatusPollCycle("tick")
	mu.Lock()
	gotCalcs = calcs
	mu.Unlock()
	if gotCalcs != 1 {
		t.Fatalf("unchanged tips recalculated: %d", gotCalcs)
	}

	mu.Lock()
	viewBase = mergeBaseMoved
	mu.Unlock()
	// The poll reuses a view for prViewInterval. A base move is seen on the
	// next read after that snapshot expires.
	b.viewMu.Lock()
	b.viewAt[mergeStatusKey("acme", "app", 7)] = time.Now().Add(-prViewInterval - time.Second)
	b.viewMu.Unlock()
	b.runPRStatusPollCycle("tick")
	mu.Lock()
	gotCalcs = calcs
	mu.Unlock()
	if gotCalcs != 2 {
		t.Fatalf("merge-status calculations=%d want 2 after the base moved", gotCalcs)
	}
	st, ok = b.CurrentMergeStatus("acme", "app", 7, mergeHead, mergeBaseMoved)
	if !ok || st.MergeStateStatus != "DIRTY" || st.Mergeable != "CONFLICTING" {
		t.Fatalf("status after base move: %+v ok=%v", st, ok)
	}
	if _, ok := b.CurrentMergeStatus("acme", "app", 7, mergeHead, mergeBase); ok {
		t.Fatal("pre-move status still matches the old base")
	}

	if b.RememberMergeStatus("acme", "app", 7, ghpr.MergeStatus{
		HeadSHA: mergeHead, BaseTip: mergeBase,
		Mergeable: "MERGEABLE", MergeStateStatus: "CLEAN",
	}, mergeHead, mergeBaseMoved) {
		t.Fatal("RememberMergeStatus stored a mismatched result")
	}
	st, ok = b.CurrentMergeStatus("acme", "app", 7, mergeHead, mergeBaseMoved)
	if !ok || st.MergeStateStatus != "DIRTY" {
		t.Fatalf("mismatched retain changed the current status: %+v ok=%v", st, ok)
	}
}

func TestMergeStatusCycleSkipsDisabledProject(t *testing.T) {
	b, store := testBotSessions(t)
	drainBotOnCleanup(t, b)
	b.cfg.Projects["quiet"] = config.ProjectConfig{Path: t.TempDir(), Disabled: true}
	withProjectGitHub(t, b.cfg, "app", "acme", "live")
	withProjectGitHub(t, b.cfg, "quiet", "acme", "quiet")

	const (
		liveURL  = "https://github.com/acme/live/pull/7"
		quietURL = "https://github.com/acme/quiet/pull/4"
	)
	live := sessionstore.Entry{Project: "app", SessionID: "s-live"}
	live.UpsertPR(sessionstore.TrackedPR{
		URL: liveURL, Number: 7, State: "OPEN", Title: "live",
		HeadSHA: mergeHead, HeadRef: "feat-live", Owner: "acme", Repo: "live",
	})
	quiet := sessionstore.Entry{Project: "quiet", SessionID: "s-quiet"}
	quiet.UpsertPR(sessionstore.TrackedPR{
		URL: quietURL, Number: 4, State: "OPEN", Title: "quiet",
		HeadSHA: mergeHead, HeadRef: "feat-quiet", Owner: "acme", Repo: "quiet",
	})
	if err := store.Set("live-unit", live); err != nil {
		t.Fatal(err)
	}
	if err := store.Set("quiet-unit", quiet); err != nil {
		t.Fatal(err)
	}

	var mu sync.Mutex
	var calcs int
	quietPath := b.cfg.Projects["quiet"].Path
	b.mergeCommits = func(ctx context.Context, repo, base, head string) (gitworktree.CommitMerge, error) {
		if repo == quietPath {
			t.Errorf("merge checker touched the disabled project")
		}
		mu.Lock()
		calcs++
		mu.Unlock()
		return gitworktree.CommitMerge{Mergeable: "MERGEABLE", MergeStateStatus: "CLEAN"}, nil
	}
	b.SetGHRunner(func(ctx context.Context, dir, name string, args ...string) ([]byte, error) {
		joined := strings.Join(args, " ")
		if raw, ok := graphQLBudgetReply(joined); ok {
			return raw, nil
		}
		if strings.Contains(joined, "acme/quiet") || strings.Contains(joined, "quiet/pull") {
			t.Errorf("gh touched the disabled project: %s", joined)
		}
		fields := ghJSONFields(args)
		if ghJSONField(fields, "mergeable") || ghJSONField(fields, "mergeStateStatus") {
			t.Errorf("poll asked GitHub for mergeability: %s", joined)
		}
		switch {
		case strings.HasPrefix(joined, "pr list") && strings.Contains(joined, "--repo acme/live"):
			return []byte(`[]`), nil
		case strings.HasPrefix(joined, "pr list"):
			t.Fatalf("unexpected list: %s", joined)
			return nil, nil
		case strings.HasPrefix(joined, "pr checks"):
			return []byte(`[]`), nil
		case strings.HasPrefix(joined, "pr view") && strings.Contains(joined, liveURL):
			return []byte(`{"number":7,"url":"` + liveURL + `","title":"live","state":"OPEN","isDraft":false,"headRefOid":"` + mergeHead + `","headRefName":"feat-live","baseRefName":"main","baseRefOid":"` + mergeBase + `"}`), nil
		default:
			t.Fatalf("unexpected gh: %s", joined)
			return nil, nil
		}
	})

	b.runPRStatusPollCycle("test")

	mu.Lock()
	defer mu.Unlock()
	if calcs != 1 {
		t.Fatalf("active merge-status calculations=%d", calcs)
	}
	st, ok := b.CurrentMergeStatus("acme", "live", 7, mergeHead, mergeBase)
	if !ok || st.MergeStateStatus != "CLEAN" {
		t.Fatalf("active retained %+v ok=%v", st, ok)
	}
	if _, ok := b.CurrentMergeStatus("acme", "quiet", 4, mergeHead, mergeBase); ok {
		t.Fatal("disabled project stored a merge status")
	}
}

func TestMergeStatusRefreshesInParallel(t *testing.T) {
	b, store := testBotSessions(t)
	drainBotOnCleanup(t, b)
	withProjectGitHub(t, b.cfg, "app", "acme", "app")

	const n = 3
	for i := 1; i <= n; i++ {
		url := fmt.Sprintf("https://github.com/acme/app/pull/%d", i)
		e := sessionstore.Entry{Project: "app", SessionID: fmt.Sprintf("s-%d", i)}
		e.UpsertPR(sessionstore.TrackedPR{
			URL: url, Number: i, State: "OPEN", Title: fmt.Sprintf("ship %d", i),
			HeadSHA: mergeHead, HeadRef: "feat", Owner: "acme", Repo: "app",
		})
		if err := store.Set(fmt.Sprintf("unit-%d", i), e); err != nil {
			t.Fatal(err)
		}
	}

	var mu sync.Mutex
	inFlight, maxIn := 0, 0
	started := make(chan struct{}, n)
	release := make(chan struct{})
	b.mergeCommits = func(ctx context.Context, repo, base, head string) (gitworktree.CommitMerge, error) {
		mu.Lock()
		inFlight++
		if inFlight > maxIn {
			maxIn = inFlight
		}
		mu.Unlock()
		started <- struct{}{}
		select {
		case <-release:
		case <-ctx.Done():
			return gitworktree.CommitMerge{}, ctx.Err()
		}
		mu.Lock()
		inFlight--
		mu.Unlock()
		return gitworktree.CommitMerge{Mergeable: "MERGEABLE", MergeStateStatus: "CLEAN"}, nil
	}
	b.SetGHRunner(func(ctx context.Context, dir, name string, args ...string) ([]byte, error) {
		joined := strings.Join(args, " ")
		if raw, ok := graphQLBudgetReply(joined); ok {
			return raw, nil
		}
		fields := ghJSONFields(args)
		if ghJSONField(fields, "mergeable") || ghJSONField(fields, "mergeStateStatus") {
			t.Errorf("poll asked GitHub for mergeability: %s", joined)
		}
		switch {
		case strings.HasPrefix(joined, "pr list"):
			return []byte(`[]`), nil
		case strings.HasPrefix(joined, "pr checks"):
			return []byte(`[]`), nil
		case strings.HasPrefix(joined, "pr view"):
			if !ghJSONField(fields, "baseRefOid") {
				t.Errorf("status view omitted base tip: %s", fields)
			}
			num := "1"
			for _, a := range args {
				if i := strings.LastIndex(a, "/pull/"); i >= 0 {
					num = a[i+len("/pull/"):]
				}
			}
			return []byte(`{"number":` + num + `,"url":"https://github.com/acme/app/pull/` + num + `","title":"ship ` + num + `","state":"OPEN","isDraft":false,"headRefOid":"` + mergeHead + `","headRefName":"feat","baseRefName":"main","baseRefOid":"` + mergeBase + `"}`), nil
		default:
			t.Errorf("unexpected gh: %s", joined)
			return nil, nil
		}
	})

	done := make(chan struct{})
	go func() {
		b.runPRStatusPollCycle("test")
		close(done)
	}()

	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	for i := range n {
		select {
		case <-started:
		case <-ctx.Done():
			t.Fatalf("merge calculations in flight before timeout: %d", i)
		}
	}
	close(release)
	select {
	case <-done:
	case <-ctx.Done():
		t.Fatal("poll did not finish after merge calculations were released")
	}
	mu.Lock()
	gotMax := maxIn
	mu.Unlock()
	if gotMax < n {
		t.Fatalf("max in-flight merge calculations=%d want %d", gotMax, n)
	}
	for i := 1; i <= n; i++ {
		st, ok := b.CurrentMergeStatus("acme", "app", i, mergeHead, mergeBase)
		if !ok || st.MergeStateStatus != "CLEAN" {
			t.Fatalf("pr %d retained %+v ok=%v", i, st, ok)
		}
		e, ok := store.Get(fmt.Sprintf("unit-%d", i))
		if !ok {
			t.Fatalf("session %d missing", i)
		}
		e.NormalizePRs()
		if len(e.PRs) != 1 || e.PRs[0].BaseSHA != mergeBase {
			t.Fatalf("pr %d base tip = %+v", i, e.PRs)
		}
	}
}

func TestMergeStatusDedupesSamePR(t *testing.T) {
	b, store := testBotSessions(t)
	drainBotOnCleanup(t, b)
	withProjectGitHub(t, b.cfg, "app", "acme", "app")

	const url = "https://github.com/acme/app/pull/7"
	for _, id := range []string{"unit-a", "unit-b"} {
		e := sessionstore.Entry{Project: "app", SessionID: id}
		e.UpsertPR(sessionstore.TrackedPR{
			URL: url, Number: 7, State: "OPEN", Title: "ship",
			HeadSHA: mergeHead, HeadRef: "feat", Owner: "acme", Repo: "app",
		})
		if err := store.Set(id, e); err != nil {
			t.Fatal(err)
		}
	}

	var mu sync.Mutex
	var calcs int
	installMergeGit(t, b, &mu, &calcs, "CLEAN", "MERGEABLE")
	b.SetGHRunner(mergeStatusView(t))
	b.runPRStatusPollCycle("test")
	mu.Lock()
	got := calcs
	mu.Unlock()
	if got != 1 {
		t.Fatalf("merge-status calculations=%d want 1 for one PR on two sessions", got)
	}
	if st, ok := b.CurrentMergeStatus("acme", "app", 7, mergeHead, mergeBase); !ok || st.MergeStateStatus != "CLEAN" {
		t.Fatalf("retained %+v ok=%v", st, ok)
	}
}

func TestMergeStatusDoesNotAskGitHub(t *testing.T) {
	b, store := testBotSessions(t)
	drainBotOnCleanup(t, b)
	withProjectGitHub(t, b.cfg, "app", "acme", "app")

	const url = "https://github.com/acme/app/pull/7"
	e := sessionstore.Entry{Project: "app", SessionID: "s-git"}
	e.UpsertPR(sessionstore.TrackedPR{
		URL: url, Number: 7, State: "OPEN", Title: "ship",
		HeadSHA: mergeHead, HeadRef: "feat", Owner: "acme", Repo: "app",
	})
	if err := store.Set("unit", e); err != nil {
		t.Fatal(err)
	}

	var mu sync.Mutex
	var calcs int
	installMergeGit(t, b, &mu, &calcs, "CLEAN", "MERGEABLE")
	b.SetGHRunner(func(ctx context.Context, dir, name string, args ...string) ([]byte, error) {
		joined := strings.Join(args, " ")
		if raw, ok := graphQLBudgetReply(joined); ok {
			return raw, nil
		}
		fields := ghJSONFields(args)
		if ghJSONField(fields, "mergeable") || ghJSONField(fields, "mergeStateStatus") {
			t.Errorf("poll asked GitHub for mergeability: %s", joined)
		}
		switch {
		case strings.HasPrefix(joined, "pr list"):
			return []byte(`[]`), nil
		case strings.HasPrefix(joined, "pr checks"):
			return []byte(`[{"name":"test","bucket":"fail","state":"FAILURE"}]`), nil
		case strings.HasPrefix(joined, "pr view"):
			return []byte(`{"number":7,"url":"` + url + `","title":"ship","state":"OPEN","isDraft":false,"reviewDecision":"REVIEW_REQUIRED","headRefOid":"` + mergeHead + `","headRefName":"feat","baseRefName":"main","baseRefOid":"` + mergeBase + `"}`), nil
		default:
			t.Errorf("unexpected gh: %s", joined)
			return nil, nil
		}
	})

	b.runPRStatusPollCycle("test")
	mu.Lock()
	got := calcs
	mu.Unlock()
	if got != 1 {
		t.Fatalf("merge-status calculations=%d want 1", got)
	}
	st, ok := b.CurrentMergeStatus("acme", "app", 7, mergeHead, mergeBase)
	if !ok || st.MergeStateStatus != "CLEAN" || st.Mergeable != "MERGEABLE" {
		t.Fatalf("retained %+v ok=%v", st, ok)
	}
	// Failing checks and a missing review stay on the poll. They are not
	// folded into the git merge status.
	gotEntry, ok := store.Get("unit")
	if !ok {
		t.Fatal("session missing")
	}
	gotEntry.NormalizePRs()
	if gotEntry.PRs[0].Review != "REVIEW_REQUIRED" || gotEntry.PRs[0].Checks == "" {
		t.Fatalf("poll dropped review or checks: %+v", gotEntry.PRs[0])
	}
}

func TestShipBoardMergeState(t *testing.T) {
	b, store := testBotSessions(t)
	drainBotOnCleanup(t, b)
	b.cfg.Projects["quiet"] = config.ProjectConfig{Path: t.TempDir(), Disabled: true}

	open := sessionstore.Entry{Project: "app"}
	open.UpsertPR(sessionstore.TrackedPR{
		URL: "https://github.com/acme/app/pull/7", Number: 7, State: "OPEN", Title: "open",
		HeadSHA: mergeHead, BaseSHA: mergeBase, BaseRef: "main", Owner: "acme", Repo: "app",
	})
	pending := sessionstore.Entry{Project: "app"}
	pending.UpsertPR(sessionstore.TrackedPR{
		URL: "https://github.com/acme/app/pull/8", Number: 8, State: "OPEN", Title: "pending",
		HeadSHA: mergeHead, BaseSHA: mergeBase, BaseRef: "main", Owner: "acme", Repo: "app",
	})
	merged := sessionstore.Entry{Project: "app"}
	merged.UpsertPR(sessionstore.TrackedPR{
		URL: "https://github.com/acme/app/pull/9", Number: 9, State: "MERGED", Title: "merged",
		HeadSHA: mergeHead, BaseSHA: mergeBase, BaseRef: "main", Owner: "acme", Repo: "app",
	})
	quiet := sessionstore.Entry{Project: "quiet"}
	quiet.UpsertPR(sessionstore.TrackedPR{
		URL: "https://github.com/acme/quiet/pull/4", Number: 4, State: "OPEN", Title: "quiet",
		HeadSHA: mergeHead, BaseSHA: mergeBase, BaseRef: "main", Owner: "acme", Repo: "quiet",
	})
	for id, e := range map[string]sessionstore.Entry{
		"open": open, "pending": pending, "merged": merged, "quiet": quiet,
	} {
		if err := store.Set(id, e); err != nil {
			t.Fatal(err)
		}
	}
	if !b.RememberMergeStatus("acme", "app", 7, ghpr.MergeStatus{
		HeadSHA: mergeHead, BaseTip: mergeBase, Mergeable: "MERGEABLE", MergeStateStatus: "CLEAN",
	}, mergeHead, mergeBase) {
		t.Fatal("prime open")
	}
	if !b.RememberMergeStatus("acme", "quiet", 4, ghpr.MergeStatus{
		HeadSHA: mergeHead, BaseTip: mergeBase, Mergeable: "MERGEABLE", MergeStateStatus: "CLEAN",
	}, mergeHead, mergeBase) {
		t.Fatal("prime quiet")
	}

	got := map[string]string{}
	for _, row := range b.ListShipBoard("", "all").Rows {
		got[row.Title] = row.MergeState
	}
	if got["open"] != "CLEAN" || got["pending"] != "calculating" || got["merged"] != "" || got["quiet"] != "" {
		t.Fatalf("merge states=%v", got)
	}
}

func installMergeGit(t *testing.T, b *Bot, mu *sync.Mutex, calcs *int, status, mergeable string) {
	t.Helper()
	b.mergeCommits = func(ctx context.Context, repo, base, head string) (gitworktree.CommitMerge, error) {
		if mu != nil && calcs != nil {
			mu.Lock()
			*calcs++
			mu.Unlock()
		}
		return gitworktree.CommitMerge{Mergeable: mergeable, MergeStateStatus: status}, nil
	}
}

func graphQLBudgetReply(joined string) ([]byte, bool) {
	if !strings.Contains(joined, "rateLimit") {
		return nil, false
	}
	reset := time.Now().Add(time.Hour).UTC().Format(time.RFC3339)
	return []byte(`{"data":{"rateLimit":{"remaining":5000,"resetAt":"` + reset + `"}}}`), true
}

func mergeStatusView(t *testing.T) func(context.Context, string, string, ...string) ([]byte, error) {
	t.Helper()
	return func(ctx context.Context, dir, name string, args ...string) ([]byte, error) {
		joined := strings.Join(args, " ")
		if raw, ok := graphQLBudgetReply(joined); ok {
			return raw, nil
		}
		fields := ghJSONFields(args)
		if ghJSONField(fields, "mergeable") || ghJSONField(fields, "mergeStateStatus") {
			t.Errorf("poll asked GitHub for mergeability: %s", joined)
		}
		switch {
		case strings.HasPrefix(joined, "pr list"):
			return []byte(`[]`), nil
		case strings.HasPrefix(joined, "pr checks"):
			return []byte(`[]`), nil
		case strings.HasPrefix(joined, "pr view"):
			return []byte(`{"number":7,"url":"https://github.com/acme/app/pull/7","title":"ship","state":"OPEN","isDraft":false,"headRefOid":"` + mergeHead + `","headRefName":"feat","baseRefName":"main","baseRefOid":"` + mergeBase + `"}`), nil
		default:
			t.Errorf("unexpected gh: %s", joined)
			return nil, nil
		}
	}
}

func TestMergeRecalculatesSiblingPRs(t *testing.T) {
	b, store := testBotSessions(t)
	drainBotOnCleanup(t, b)
	withProjectGitHub(t, b.cfg, "app", "acme", "app")
	b.cfg.Projects["quiet"] = config.ProjectConfig{Path: t.TempDir(), Disabled: true}

	const (
		sibHead   = mergeHead
		otherHead = "dddddddddddddddddddddddddddddddddddddddd"
		updated   = "2026-08-02T00:00:00Z"
		older     = "2026-08-01T00:00:00Z"
	)
	put := func(id, project, updatedAt string, pr sessionstore.TrackedPR) {
		t.Helper()
		e := sessionstore.Entry{Project: project, UpdatedAt: updatedAt}
		e.UpsertPR(pr)
		if err := store.Set(id, e); err != nil {
			t.Fatal(err)
		}
	}
	put("merged", "app", updated, sessionstore.TrackedPR{
		URL: "https://github.com/acme/app/pull/7", Number: 7, State: "OPEN", Title: "merged-pr",
		HeadSHA: sibHead, BaseSHA: mergeBase, BaseRef: "main", Owner: "acme", Repo: "app",
	})
	put("sib-a", "app", updated, sessionstore.TrackedPR{
		URL: "https://github.com/acme/app/pull/8", Number: 8, State: "OPEN", Title: "sibling",
		HeadSHA: sibHead, BaseSHA: mergeBase, BaseRef: "main", Owner: "acme", Repo: "app",
	})
	put("sib-b", "app", updated, sessionstore.TrackedPR{
		URL: "https://github.com/acme/app/pull/8", Number: 8, State: "OPEN", Title: "sibling-copy",
		HeadSHA: sibHead, BaseSHA: mergeBase, BaseRef: "main", Owner: "acme", Repo: "app",
	})
	put("sib-oldhead", "app", older, sessionstore.TrackedPR{
		URL: "https://github.com/acme/app/pull/8", Number: 8, State: "OPEN", Title: "sibling-old-head",
		HeadSHA: otherHead, BaseSHA: mergeBase, BaseRef: "main", Owner: "acme", Repo: "app",
	})
	put("other-repo", "app", updated, sessionstore.TrackedPR{
		URL: "https://github.com/acme/lib/pull/3", Number: 3, State: "OPEN", Title: "other-repo",
		HeadSHA: sibHead, BaseSHA: mergeBase, BaseRef: "main", Owner: "acme", Repo: "lib",
	})
	put("quiet", "quiet", updated, sessionstore.TrackedPR{
		URL: "https://github.com/acme/app/pull/4", Number: 4, State: "OPEN", Title: "quiet",
		HeadSHA: sibHead, BaseSHA: mergeBase, BaseRef: "main", Owner: "acme", Repo: "app",
	})
	for _, prime := range []struct {
		repo string
		n    int
	}{
		{"app", 8},
		{"lib", 3},
		{"app", 4},
	} {
		if !b.RememberMergeStatus("acme", prime.repo, prime.n, ghpr.MergeStatus{
			HeadSHA: sibHead, BaseTip: mergeBase, Mergeable: "MERGEABLE", MergeStateStatus: "CLEAN",
		}, sibHead, mergeBase) {
			t.Fatalf("prime %s#%d", prime.repo, prime.n)
		}
	}

	release := make(chan struct{})
	var releaseOnce sync.Once
	unblock := func() { releaseOnce.Do(func() { close(release) }) }
	t.Cleanup(unblock)

	var mu sync.Mutex
	var mergeCalls int
	b.baseRefTip = func(ctx context.Context, repo, branch string) (string, error) {
		select {
		case <-release:
		case <-ctx.Done():
			return "", ctx.Err()
		}
		return mergeBaseMoved, nil
	}
	b.mergeCommits = func(ctx context.Context, repo, base, head string) (gitworktree.CommitMerge, error) {
		mu.Lock()
		mergeCalls++
		mu.Unlock()
		return gitworktree.CommitMerge{Mergeable: "CONFLICTING", MergeStateStatus: "DIRTY"}, nil
	}

	b.ApplyPRTerminalState("acme", "app", 7, "MERGED")

	if _, ok := b.CurrentMergeStatus("acme", "app", 8, sibHead, mergeBase); ok {
		t.Fatal("sibling kept the pre-merge status")
	}
	if st, ok := b.CurrentMergeStatus("acme", "lib", 3, sibHead, mergeBase); !ok || st.MergeStateStatus != "CLEAN" {
		t.Fatalf("other repo status = %+v ok=%v", st, ok)
	}
	if st, ok := b.CurrentMergeStatus("acme", "app", 4, sibHead, mergeBase); !ok || st.MergeStateStatus != "CLEAN" {
		t.Fatalf("disabled project status = %+v ok=%v", st, ok)
	}
	if b.RememberMergeStatus("acme", "app", 8, ghpr.MergeStatus{
		HeadSHA: sibHead, BaseTip: mergeBase, Mergeable: "MERGEABLE", MergeStateStatus: "CLEAN",
	}, sibHead, mergeBase) {
		t.Fatal("pre-merge base was accepted while the sibling refresh is in flight")
	}
	states := map[string]string{}
	for _, row := range b.ListShipBoard("", "all").Rows {
		states[row.Title] = row.MergeState
	}
	if states["sibling"] != "calculating" {
		t.Fatalf("ship merge states while calculating: %v", states)
	}

	unblock()
	waitMergeStatus(t, b, "acme", "app", 8, sibHead, mergeBaseMoved, "DIRTY")
	mu.Lock()
	gotCalls := mergeCalls
	mu.Unlock()
	if gotCalls != 1 {
		t.Fatalf("merge-status calculations=%d want 1 for one sibling PR on two sessions", gotCalls)
	}
	if b.RememberMergeStatus("acme", "app", 8, ghpr.MergeStatus{
		HeadSHA: sibHead, BaseTip: mergeBase, Mergeable: "MERGEABLE", MergeStateStatus: "CLEAN",
	}, sibHead, mergeBase) {
		t.Fatal("pre-merge base overwrote the recalculated status")
	}
	// The status is published before the sessions that track the PR are written.
	deadline := time.Now().Add(10 * time.Second)
	for _, id := range []string{"sib-a", "sib-b"} {
		e, ok := store.Get(id)
		if !ok {
			t.Fatalf("%s missing", id)
		}
		e.NormalizePRs()
		for e.PRs[0].BaseSHA != mergeBaseMoved && time.Now().Before(deadline) {
			time.Sleep(5 * time.Millisecond)
			e, _ = store.Get(id)
			e.NormalizePRs()
		}
		if e.PRs[0].BaseSHA != mergeBaseMoved || e.UpdatedAt != updated {
			t.Fatalf("%s base=%s updated=%s", id, e.PRs[0].BaseSHA, e.UpdatedAt)
		}
	}
	old, ok := store.Get("sib-oldhead")
	if !ok {
		t.Fatal("sib-oldhead missing")
	}
	old.NormalizePRs()
	if old.PRs[0].BaseSHA != mergeBase {
		t.Fatalf("moved head inherited the new base: %s", old.PRs[0].BaseSHA)
	}
	states = map[string]string{}
	for _, row := range b.ListShipBoard("", "all").Rows {
		states[row.Title] = row.MergeState
	}
	if states["sibling"] != "DIRTY" || states["other-repo"] != "CLEAN" || states["quiet"] != "" {
		t.Fatalf("ship merge states=%v", states)
	}
}

func TestMergeSiblingWaitsForBaseMoveThenGivesUp(t *testing.T) {
	prev := siblingMergeRetry
	siblingMergeRetry = 0
	t.Cleanup(func() { siblingMergeRetry = prev })

	b, store := testBotSessions(t)
	drainBotOnCleanup(t, b)
	e := sessionstore.Entry{Project: "app", UpdatedAt: "2026-08-02T00:00:00Z"}
	e.UpsertPR(sessionstore.TrackedPR{
		URL: "https://github.com/acme/app/pull/7", Number: 7, State: "OPEN", Title: "merged-pr",
		HeadSHA: mergeHead, BaseSHA: mergeBase, BaseRef: "main", Owner: "acme", Repo: "app",
	})
	e.UpsertPR(sessionstore.TrackedPR{
		URL: "https://github.com/acme/app/pull/8", Number: 8, State: "OPEN", Title: "sibling",
		HeadSHA: mergeHead, BaseSHA: mergeBase, BaseRef: "main", Owner: "acme", Repo: "app",
	})
	if err := store.Set("unit", e); err != nil {
		t.Fatal(err)
	}
	if !b.RememberMergeStatus("acme", "app", 8, ghpr.MergeStatus{
		HeadSHA: mergeHead, BaseTip: mergeBase, Mergeable: "MERGEABLE", MergeStateStatus: "CLEAN",
	}, mergeHead, mergeBase) {
		t.Fatal("prime")
	}

	var mu sync.Mutex
	var mergeCalls int
	b.baseRefTip = func(ctx context.Context, repo, branch string) (string, error) {
		return mergeBase, nil
	}
	b.mergeCommits = func(ctx context.Context, repo, base, head string) (gitworktree.CommitMerge, error) {
		mu.Lock()
		mergeCalls++
		mu.Unlock()
		return gitworktree.CommitMerge{Mergeable: "MERGEABLE", MergeStateStatus: "CLEAN"}, nil
	}

	if err := b.applyPRInfo(nil, "unit", ghpr.Info{
		Number: 7, URL: "https://github.com/acme/app/pull/7", Title: "merged-pr",
		State: "MERGED", Owner: "acme", Repo: "app",
		HeadSHA: mergeHead, BaseSHA: mergeBase,
	}); err != nil {
		t.Fatal(err)
	}
	waitMergeStatus(t, b, "acme", "app", 8, mergeHead, mergeBase, "CLEAN")
	deadline := time.Now().Add(2 * time.Second)
	for b.hasStaleMergeBase("acme", "app", 8) {
		if time.Now().After(deadline) {
			t.Fatal("pre-merge base stayed superseded after the base never moved")
		}
		time.Sleep(5 * time.Millisecond)
	}
	mu.Lock()
	gotCalls := mergeCalls
	mu.Unlock()
	if gotCalls != 1 {
		t.Fatalf("merge-status calculations=%d want 1 on the last attempt", gotCalls)
	}
	if !b.RememberMergeStatus("acme", "app", 8, ghpr.MergeStatus{
		HeadSHA: mergeHead, BaseTip: mergeBase, Mergeable: "MERGEABLE", MergeStateStatus: "CLEAN",
	}, mergeHead, mergeBase) {
		t.Fatal("unchanged base stayed superseded after the refresh finished")
	}
	got, ok := store.Get("unit")
	if !ok {
		t.Fatal("session missing")
	}
	got.NormalizePRs()
	if got.PRs[0].State != "MERGED" || got.PRs[1].BaseSHA != mergeBase || got.UpdatedAt != "2026-08-02T00:00:00Z" {
		t.Fatalf("prs=%+v updated=%s", got.PRs, got.UpdatedAt)
	}
}

func TestCloseDoesNotRecalculateSiblingMergeStatus(t *testing.T) {
	b, store := testBotSessions(t)
	drainBotOnCleanup(t, b)
	for _, pr := range []sessionstore.TrackedPR{
		{URL: "https://github.com/acme/app/pull/7", Number: 7, State: "OPEN", Owner: "acme", Repo: "app", HeadSHA: mergeHead, BaseSHA: mergeBase},
		{URL: "https://github.com/acme/app/pull/8", Number: 8, State: "OPEN", Owner: "acme", Repo: "app", HeadSHA: mergeHead, BaseSHA: mergeBase},
	} {
		e := sessionstore.Entry{Project: "app"}
		e.UpsertPR(pr)
		if err := store.Set(fmt.Sprintf("t-%d", pr.Number), e); err != nil {
			t.Fatal(err)
		}
	}
	if !b.RememberMergeStatus("acme", "app", 8, ghpr.MergeStatus{
		HeadSHA: mergeHead, BaseTip: mergeBase, Mergeable: "MERGEABLE", MergeStateStatus: "CLEAN",
	}, mergeHead, mergeBase) {
		t.Fatal("prime")
	}
	b.SetGHRunner(func(context.Context, string, string, ...string) ([]byte, error) {
		t.Error("close recalculated merge status")
		return nil, fmt.Errorf("gh")
	})
	b.ApplyPRTerminalState("acme", "app", 7, "CLOSED")
	st, ok := b.CurrentMergeStatus("acme", "app", 8, mergeHead, mergeBase)
	if !ok || st.MergeStateStatus != "CLEAN" {
		t.Fatalf("status=%+v ok=%v", st, ok)
	}
}

func TestRememberMergeStatusDoesNotClobberFreshTip(t *testing.T) {
	b, _ := testBotSessions(t)
	drainBotOnCleanup(t, b)
	fresh := ghpr.MergeStatus{
		HeadSHA: mergeHead, BaseTip: mergeBaseMoved, Mergeable: "CONFLICTING", MergeStateStatus: "DIRTY",
	}
	if !b.RememberMergeStatus("acme", "app", 8, fresh, mergeHead, mergeBaseMoved) {
		t.Fatal("prime")
	}
	key := mergeStatusKey("acme", "app", 8)
	b.mergeMu.Lock()
	b.mergeStale = map[string]map[string]struct{}{key: {mergeBase: {}}}
	b.mergeGen = map[string]uint64{key: 1}
	b.mergeMu.Unlock()
	stale := ghpr.MergeStatus{
		HeadSHA: mergeHead, BaseTip: mergeBase, Mergeable: "MERGEABLE", MergeStateStatus: "CLEAN",
	}
	if b.rememberMergeStatus("acme", "app", 8, stale, mergeHead, mergeBase, true, 1) {
		t.Fatal("stale tip replaced the post-merge status")
	}
	got, ok := b.CurrentMergeStatus("acme", "app", 8, mergeHead, mergeBaseMoved)
	if !ok || got.MergeStateStatus != "DIRTY" {
		t.Fatalf("status=%+v ok=%v", got, ok)
	}
}

func TestMergeSiblingSecondPassKeepsRecalculatedStatus(t *testing.T) {
	b, _ := testBotSessions(t)
	drainBotOnCleanup(t, b)
	putMergeSiblingSessions(t, b)

	var mu sync.Mutex
	var mergeCalls, upstreamCalls int
	b.baseRefTip = func(ctx context.Context, repo, branch string) (string, error) {
		mu.Lock()
		upstreamCalls++
		mu.Unlock()
		return mergeBaseMoved, nil
	}
	b.mergeCommits = func(ctx context.Context, repo, base, head string) (gitworktree.CommitMerge, error) {
		mu.Lock()
		mergeCalls++
		mu.Unlock()
		return gitworktree.CommitMerge{Mergeable: "CONFLICTING", MergeStateStatus: "DIRTY"}, nil
	}

	b.ApplyPRTerminalState("acme", "app", 7, "MERGED")
	waitMergeStatus(t, b, "acme", "app", 8, mergeHead, mergeBaseMoved, "DIRTY")
	mu.Lock()
	afterFirst := mergeCalls
	up := upstreamCalls
	mu.Unlock()

	// A second session's poll observes the same merge after the new tip is cached.
	b.scheduleSiblingMergeStatus("acme", "app", 7)
	deadline := time.Now().Add(time.Second)
	for {
		mu.Lock()
		probed := upstreamCalls > up
		mu.Unlock()
		if probed {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("second observation never probed the sibling")
		}
		time.Sleep(5 * time.Millisecond)
	}
	settle := time.Now().Add(100 * time.Millisecond)
	for time.Now().Before(settle) {
		if !b.hasStaleMergeBase("acme", "app", 8) {
			t.Fatal("second observation cleared the superseded base")
		}
		st, ok := b.CurrentMergeStatus("acme", "app", 8, mergeHead, mergeBaseMoved)
		if !ok || st.MergeStateStatus != "DIRTY" {
			t.Fatalf("status=%+v ok=%v", st, ok)
		}
		time.Sleep(5 * time.Millisecond)
	}
	mu.Lock()
	gotCalls := mergeCalls
	mu.Unlock()
	if gotCalls != afterFirst {
		t.Fatalf("merge-status calculations=%d, started at %d; second observation recalculated", gotCalls, afterFirst)
	}
	if b.RememberMergeStatus("acme", "app", 8, ghpr.MergeStatus{
		HeadSHA: mergeHead, BaseTip: mergeBase, Mergeable: "MERGEABLE", MergeStateStatus: "CLEAN",
	}, mergeHead, mergeBase) {
		t.Fatal("pre-merge base was accepted after the second observation")
	}
}

func TestMergeSiblingRecalculatesWhenBaseMovesAgain(t *testing.T) {
	prev := siblingMergeRetry
	siblingMergeRetry = 0
	t.Cleanup(func() { siblingMergeRetry = prev })

	const mergeBaseAgain = "eeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeee"
	b, store := testBotSessions(t)
	drainBotOnCleanup(t, b)
	putMergeSiblingSessions(t, b)

	var mu sync.Mutex
	again := false
	b.baseRefTip = func(ctx context.Context, repo, branch string) (string, error) {
		mu.Lock()
		defer mu.Unlock()
		if again {
			return mergeBaseAgain, nil
		}
		return mergeBaseMoved, nil
	}
	b.mergeCommits = func(ctx context.Context, repo, base, head string) (gitworktree.CommitMerge, error) {
		return gitworktree.CommitMerge{Mergeable: "CONFLICTING", MergeStateStatus: "DIRTY"}, nil
	}

	b.ApplyPRTerminalState("acme", "app", 7, "MERGED")
	waitMergeStatus(t, b, "acme", "app", 8, mergeHead, mergeBaseMoved, "DIRTY")
	mu.Lock()
	again = true
	mu.Unlock()
	b.scheduleSiblingMergeStatus("acme", "app", 9)
	waitMergeStatus(t, b, "acme", "app", 8, mergeHead, mergeBaseAgain, "DIRTY")
	if b.RememberMergeStatus("acme", "app", 8, ghpr.MergeStatus{
		HeadSHA: mergeHead, BaseTip: mergeBase, Mergeable: "MERGEABLE", MergeStateStatus: "CLEAN",
	}, mergeHead, mergeBase) {
		t.Fatal("first pre-merge base was accepted")
	}
	if b.RememberMergeStatus("acme", "app", 8, ghpr.MergeStatus{
		HeadSHA: mergeHead, BaseTip: mergeBaseMoved, Mergeable: "CONFLICTING", MergeStateStatus: "DIRTY",
	}, mergeHead, mergeBaseMoved) {
		t.Fatal("previous post-merge base was accepted after the base moved again")
	}
	e, ok := store.Get("sib")
	if !ok {
		t.Fatal("sib missing")
	}
	e.NormalizePRs()
	if e.PRs[0].BaseSHA != mergeBaseAgain || e.UpdatedAt != "2026-08-02T00:00:00Z" {
		t.Fatalf("base=%s updated=%s", e.PRs[0].BaseSHA, e.UpdatedAt)
	}
}

func TestMergeSiblingOverlappingPassesKeepSupersededBase(t *testing.T) {
	prev := siblingMergeRetry
	siblingMergeRetry = 0
	t.Cleanup(func() { siblingMergeRetry = prev })

	b, _ := testBotSessions(t)
	drainBotOnCleanup(t, b)
	putMergeSiblingSessions(t, b)
	if !b.RememberMergeStatus("acme", "app", 8, ghpr.MergeStatus{
		HeadSHA: mergeHead, BaseTip: mergeBase, Mergeable: "MERGEABLE", MergeStateStatus: "CLEAN",
	}, mergeHead, mergeBase) {
		t.Fatal("prime")
	}

	release := make(chan struct{})
	var releaseOnce sync.Once
	unblock := func() { releaseOnce.Do(func() { close(release) }) }
	t.Cleanup(unblock)

	b.baseRefTip = func(ctx context.Context, repo, branch string) (string, error) {
		select {
		case <-release:
		case <-ctx.Done():
			return "", ctx.Err()
		}
		return mergeBaseMoved, nil
	}
	b.mergeCommits = func(ctx context.Context, repo, base, head string) (gitworktree.CommitMerge, error) {
		return gitworktree.CommitMerge{Mergeable: "CONFLICTING", MergeStateStatus: "DIRTY"}, nil
	}

	b.ApplyPRTerminalState("acme", "app", 7, "MERGED")
	if _, ok := b.CurrentMergeStatus("acme", "app", 8, mergeHead, mergeBase); ok {
		t.Fatal("first pass left the pre-merge status cached")
	}
	b.scheduleSiblingMergeStatus("acme", "app", 7)
	if b.RememberMergeStatus("acme", "app", 8, ghpr.MergeStatus{
		HeadSHA: mergeHead, BaseTip: mergeBase, Mergeable: "MERGEABLE", MergeStateStatus: "CLEAN",
	}, mergeHead, mergeBase) {
		t.Fatal("pre-merge base was accepted while both passes were in flight")
	}
	unblock()
	waitMergeStatus(t, b, "acme", "app", 8, mergeHead, mergeBaseMoved, "DIRTY")
	deadline := time.Now().Add(300 * time.Millisecond)
	for time.Now().Before(deadline) {
		if !b.hasStaleMergeBase("acme", "app", 8) {
			t.Fatal("overlapping pass cleared the superseded base")
		}
		time.Sleep(5 * time.Millisecond)
	}
	if b.RememberMergeStatus("acme", "app", 8, ghpr.MergeStatus{
		HeadSHA: mergeHead, BaseTip: mergeBase, Mergeable: "MERGEABLE", MergeStateStatus: "CLEAN",
	}, mergeHead, mergeBase) {
		t.Fatal("pre-merge base overwrote the recalculated status")
	}
}

func TestMergeSiblingTombstonesEverySessionBase(t *testing.T) {
	prev := siblingMergeRetry
	siblingMergeRetry = 0
	t.Cleanup(func() { siblingMergeRetry = prev })

	b, store := testBotSessions(t)
	drainBotOnCleanup(t, b)
	put := func(id, updatedAt, base string) {
		t.Helper()
		e := sessionstore.Entry{Project: "app", UpdatedAt: updatedAt}
		e.UpsertPR(sessionstore.TrackedPR{
			URL: "https://github.com/acme/app/pull/8", Number: 8, State: "OPEN", Title: id,
			HeadSHA: mergeHead, BaseSHA: base, BaseRef: "main", Owner: "acme", Repo: "app",
		})
		if err := store.Set(id, e); err != nil {
			t.Fatal(err)
		}
	}
	// Newest copy has not learned a base. The board fills it from the older
	// copy, which is the tip a merge has to supersede.
	put("sib-new", "2026-08-03T00:00:00Z", "")
	put("sib-old", "2026-08-01T00:00:00Z", mergeBase)
	e := sessionstore.Entry{Project: "app", UpdatedAt: "2026-08-02T00:00:00Z"}
	e.UpsertPR(sessionstore.TrackedPR{
		URL: "https://github.com/acme/app/pull/7", Number: 7, State: "OPEN", Title: "merged-pr",
		HeadSHA: mergeHead, BaseSHA: mergeBase, BaseRef: "main", Owner: "acme", Repo: "app",
	})
	if err := store.Set("merged", e); err != nil {
		t.Fatal(err)
	}

	release := make(chan struct{})
	var releaseOnce sync.Once
	unblock := func() { releaseOnce.Do(func() { close(release) }) }
	t.Cleanup(unblock)
	b.baseRefTip = func(ctx context.Context, repo, branch string) (string, error) {
		select {
		case <-release:
		case <-ctx.Done():
			return "", ctx.Err()
		}
		return mergeBase, nil
	}
	b.mergeCommits = func(ctx context.Context, repo, base, head string) (gitworktree.CommitMerge, error) {
		return gitworktree.CommitMerge{Mergeable: "MERGEABLE", MergeStateStatus: "CLEAN"}, nil
	}

	b.ApplyPRTerminalState("acme", "app", 7, "MERGED")
	if b.RememberMergeStatus("acme", "app", 8, ghpr.MergeStatus{
		HeadSHA: mergeHead, BaseTip: mergeBase, Mergeable: "MERGEABLE", MergeStateStatus: "CLEAN",
	}, mergeHead, mergeBase) {
		t.Fatal("older session base was not superseded")
	}
	unblock()
	waitMergeStatus(t, b, "acme", "app", 8, mergeHead, mergeBase, "CLEAN")
	deadline := time.Now().Add(300 * time.Millisecond)
	for b.hasStaleMergeBase("acme", "app", 8) {
		if time.Now().After(deadline) {
			t.Fatal("unchanged base stayed superseded")
		}
		time.Sleep(5 * time.Millisecond)
	}
	for _, id := range []string{"sib-new", "sib-old"} {
		got, ok := store.Get(id)
		if !ok {
			t.Fatalf("%s missing", id)
		}
		got.NormalizePRs()
		if got.PRs[0].BaseSHA != mergeBase {
			t.Fatalf("%s base=%s", id, got.PRs[0].BaseSHA)
		}
	}
}

func putMergeSiblingSessions(t *testing.T, b *Bot) {
	t.Helper()
	store := b.sessions
	put := func(id string, pr sessionstore.TrackedPR) {
		t.Helper()
		e := sessionstore.Entry{Project: "app", UpdatedAt: "2026-08-02T00:00:00Z"}
		e.UpsertPR(pr)
		if err := store.Set(id, e); err != nil {
			t.Fatal(err)
		}
	}
	put("merged", sessionstore.TrackedPR{
		URL: "https://github.com/acme/app/pull/7", Number: 7, State: "OPEN", Title: "merged-pr",
		HeadSHA: mergeHead, BaseSHA: mergeBase, BaseRef: "main", Owner: "acme", Repo: "app",
	})
	put("sib", sessionstore.TrackedPR{
		URL: "https://github.com/acme/app/pull/8", Number: 8, State: "OPEN", Title: "sibling",
		HeadSHA: mergeHead, BaseSHA: mergeBase, BaseRef: "main", Owner: "acme", Repo: "app",
	})
	if !b.RememberMergeStatus("acme", "app", 8, ghpr.MergeStatus{
		HeadSHA: mergeHead, BaseTip: mergeBase, Mergeable: "MERGEABLE", MergeStateStatus: "CLEAN",
	}, mergeHead, mergeBase) {
		t.Fatal("prime")
	}
}

func waitMergeStatus(t *testing.T, b *Bot, owner, repo string, number int, head, base, status string) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	var st ghpr.MergeStatus
	var ok bool
	for {
		st, ok = b.CurrentMergeStatus(owner, repo, number, head, base)
		if ok && st.MergeStateStatus == status {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("merge status=%+v ok=%v want %s at %s", st, ok, status, base)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func TestStoredMergeStatusWithoutGitHub(t *testing.T) {
	b, store := testBotSessions(t)
	drainBotOnCleanup(t, b)
	b.cfg.Projects["quiet"] = config.ProjectConfig{Path: t.TempDir(), Disabled: true}

	open := sessionstore.Entry{Project: "app", SessionID: "s-open"}
	open.UpsertPR(sessionstore.TrackedPR{
		URL: "https://github.com/acme/app/pull/7", Number: 7, State: "OPEN", Title: "ship",
		HeadSHA: mergeHead, BaseSHA: mergeBase, BaseRef: "main", Owner: "acme", Repo: "app",
		Checks: "✓ 4",
	})
	// No base tip yet: git cannot answer, and the poll must not invent one.
	pending := sessionstore.Entry{Project: "app", SessionID: "s-pending"}
	pending.UpsertPR(sessionstore.TrackedPR{
		URL: "https://github.com/acme/app/pull/8", Number: 8, State: "OPEN", Title: "pending",
		HeadSHA: mergeHead, Owner: "acme", Repo: "app",
	})
	merged := sessionstore.Entry{Project: "app", SessionID: "s-merged"}
	merged.UpsertPR(sessionstore.TrackedPR{
		URL: "https://github.com/acme/app/pull/9", Number: 9, State: "MERGED", Title: "merged",
		HeadSHA: mergeHead, BaseSHA: mergeBase, BaseRef: "main", Owner: "acme", Repo: "app",
	})
	quiet := sessionstore.Entry{Project: "quiet", SessionID: "s-quiet"}
	quiet.UpsertPR(sessionstore.TrackedPR{
		URL: "https://github.com/acme/quiet/pull/4", Number: 4, State: "OPEN", Title: "quiet",
		HeadSHA: mergeHead, BaseSHA: mergeBase, BaseRef: "main", Owner: "acme", Repo: "quiet",
	})
	for id, e := range map[string]sessionstore.Entry{
		"open": open, "pending": pending, "merged": merged, "quiet": quiet,
	} {
		if err := store.Set(id, e); err != nil {
			t.Fatal(err)
		}
	}

	var mu sync.Mutex
	var calcs int
	installMergeGit(t, b, &mu, &calcs, "CLEAN", "MERGEABLE")
	b.SetGHRunner(func(ctx context.Context, dir, name string, args ...string) ([]byte, error) {
		t.Fatalf("stored merge called gh: %s", strings.Join(args, " "))
		return nil, nil
	})

	if n := b.refreshStoredMergeStatuses(t.Context()); n != 1 {
		t.Fatalf("stored jobs=%d want 1", n)
	}
	if n := b.refreshStoredMergeStatuses(t.Context()); n != 0 {
		t.Fatalf("second pass jobs=%d want 0", n)
	}
	mu.Lock()
	got := calcs
	mu.Unlock()
	if got != 1 {
		t.Fatalf("calculations=%d want 1", got)
	}
	st, ok := b.CurrentMergeStatus("acme", "app", 7, mergeHead, mergeBase)
	if !ok || st.MergeStateStatus != "CLEAN" || st.Mergeable != "MERGEABLE" {
		t.Fatalf("open retained %+v ok=%v", st, ok)
	}
	if _, ok := b.CurrentMergeStatus("acme", "app", 8, mergeHead, mergeBase); ok {
		t.Fatal("PR with no base tip was calculated")
	}
	if _, ok := b.CurrentMergeStatus("acme", "app", 9, mergeHead, mergeBase); ok {
		t.Fatal("merged PR was calculated")
	}
	if _, ok := b.CurrentMergeStatus("acme", "quiet", 4, mergeHead, mergeBase); ok {
		t.Fatal("disabled project was calculated")
	}
}

func TestPollSkipsChecksAfterGitHubRateLimit(t *testing.T) {
	const rateLimit = "GraphQL: API rate limit already exceeded for user ID 1"

	t.Run("checks", func(t *testing.T) {
		b, store := rateLimitPollBot(t)
		var mu sync.Mutex
		checks := 0
		allow := true
		b.SetGHRunner(func(ctx context.Context, dir, name string, args ...string) ([]byte, error) {
			joined := strings.Join(args, " ")
			switch {
			case strings.HasPrefix(joined, "pr checks"):
				mu.Lock()
				if !allow {
					mu.Unlock()
					t.Errorf("gh pr checks after rate limit: %s", joined)
					return nil, fmt.Errorf("gh pr checks: %s", rateLimit)
				}
				checks++
				allow = false
				mu.Unlock()
				return nil, fmt.Errorf("gh pr checks: %s", rateLimit)
			case strings.HasPrefix(joined, "pr view"):
				return rateLimitViewJSON(joined), nil
			default:
				t.Fatalf("unexpected gh: %s", joined)
				return nil, nil
			}
		})

		b.pollPRStatuses(nil)
		mu.Lock()
		got := checks
		mu.Unlock()
		if got != 1 {
			t.Fatalf("checks calls=%d want 1", got)
		}
		assertChecksPreserved(t, store)
		b.pollPRStatuses(nil)
		mu.Lock()
		got = checks
		mu.Unlock()
		if got != 1 {
			t.Fatalf("checks calls during cooldown=%d want 1", got)
		}
		b.githubLimitedUntil.Store(0)
		mu.Lock()
		allow = true
		mu.Unlock()
		b.pollPRStatuses(nil)
		mu.Lock()
		got = checks
		mu.Unlock()
		if got != 2 {
			t.Fatalf("checks calls after the cooldown=%d want 2", got)
		}
	})

	t.Run("view", func(t *testing.T) {
		b, _ := rateLimitPollBot(t)
		b.SetGHRunner(func(ctx context.Context, dir, name string, args ...string) ([]byte, error) {
			joined := strings.Join(args, " ")
			switch {
			case strings.HasPrefix(joined, "pr checks"):
				t.Errorf("gh pr checks after a view hit the rate limit: %s", joined)
				return nil, fmt.Errorf("gh pr checks: %s", rateLimit)
			case strings.HasPrefix(joined, "pr view") && strings.Contains(joined, "/pull/7"):
				return nil, fmt.Errorf("gh pr view: %s", rateLimit)
			case strings.HasPrefix(joined, "pr view"):
				t.Errorf("gh pr view after a rate limit: %s", joined)
				return rateLimitViewJSON(joined), nil
			default:
				t.Fatalf("unexpected gh: %s", joined)
				return nil, nil
			}
		})
		b.pollPRStatuses(nil)
	})

	t.Run("other error", func(t *testing.T) {
		b, _ := rateLimitPollBot(t)
		var checks int
		b.SetGHRunner(func(ctx context.Context, dir, name string, args ...string) ([]byte, error) {
			joined := strings.Join(args, " ")
			switch {
			case strings.HasPrefix(joined, "pr checks"):
				checks++
				if checks == 1 {
					return nil, fmt.Errorf("gh pr checks: temporary failure")
				}
				return []byte(`[]`), nil
			case strings.HasPrefix(joined, "pr view"):
				return rateLimitViewJSON(joined), nil
			default:
				t.Fatalf("unexpected gh: %s", joined)
				return nil, nil
			}
		})
		b.pollPRStatuses(nil)
		if checks != 2 {
			t.Fatalf("checks calls=%d want 2", checks)
		}
	})
}

func TestCITriageStopsChecksAfterRateLimit(t *testing.T) {
	b, store := testBotSessions(t)
	drainBotOnCleanup(t, b)
	repo := t.TempDir()
	if out, err := exec.Command("git", "-C", repo, "init").CombinedOutput(); err != nil {
		t.Fatalf("git init: %v %s", err, out)
	}
	e := sessionstore.Entry{Project: "app", Cwd: repo}
	e.UpsertPR(sessionstore.TrackedPR{
		URL: "https://github.com/acme/app/pull/7", Number: 7, State: "OPEN",
		HeadSHA: "abc123", Owner: "acme", Repo: "app",
	})
	if err := store.Set("thr", e); err != nil {
		t.Fatal(err)
	}
	info := ghpr.Info{
		Number: 7, State: "OPEN", Owner: "acme", Repo: "app",
		URL: "https://github.com/acme/app/pull/7", HeadSHA: "abc123",
	}
	var calls int
	b.SetGHRunner(func(ctx context.Context, dir, name string, args ...string) ([]byte, error) {
		calls++
		return nil, fmt.Errorf("gh pr checks: GraphQL: API rate limit already exceeded for user ID 1")
	})
	budget := &ghPollBudget{}
	b.maybeHandleCIFailure(&discordgo.Session{}, "thr", info, budget, nil)
	if calls != 1 || !budget.checksStopped.Load() {
		t.Fatalf("calls=%d stopped=%v", calls, budget.checksStopped.Load())
	}
	b.maybeHandleCIFailure(&discordgo.Session{}, "thr", info, budget, nil)
	if calls != 1 {
		t.Fatalf("rate limit did not stop the next checks call: %d", calls)
	}

	b.githubLimitedUntil.Store(0)
	fresh := &ghPollBudget{}
	b.SetGHRunner(func(ctx context.Context, dir, name string, args ...string) ([]byte, error) {
		calls++
		return nil, fmt.Errorf("gh pr checks: temporary failure")
	})
	b.maybeHandleCIFailure(&discordgo.Session{}, "thr", info, fresh, nil)
	b.maybeHandleCIFailure(&discordgo.Session{}, "thr", info, fresh, nil)
	if calls != 3 {
		t.Fatalf("non-rate-limit errors stopped checks: calls=%d", calls)
	}
	if fresh.checksStopped.Load() {
		t.Fatal("a temporary checks error stopped the cycle")
	}
}

func TestPollSkipsSettledChecks(t *testing.T) {
	b, _ := rateLimitPollBot(t)
	var checks int
	pass := []byte(`[{"name":"ci","state":"SUCCESS","bucket":"pass"}]`)
	b.SetGHRunner(func(ctx context.Context, dir, name string, args ...string) ([]byte, error) {
		joined := strings.Join(args, " ")
		switch {
		case strings.HasPrefix(joined, "pr checks"):
			checks++
			return pass, nil
		case strings.HasPrefix(joined, "pr view"):
			return rateLimitViewJSON(joined), nil
		default:
			t.Fatalf("unexpected gh: %s", joined)
			return nil, nil
		}
	})
	b.pollPRStatuses(nil)
	if checks != 2 {
		t.Fatalf("first poll checks=%d want 2", checks)
	}
	b.pollPRStatuses(nil)
	if checks != 2 {
		t.Fatalf("settled checks were read again: %d", checks)
	}
	b.checksMu.Lock()
	for k, st := range b.checksAt {
		st.at = time.Now().Add(-checksSettledInterval - time.Second)
		b.checksAt[k] = st
	}
	b.checksMu.Unlock()
	b.pollPRStatuses(nil)
	if checks != 4 {
		t.Fatalf("checks after the interval=%d want 4", checks)
	}
}

func TestPollRereadsPendingChecks(t *testing.T) {
	b, _ := rateLimitPollBot(t)
	var checks int
	pending := []byte(`[{"name":"ci","state":"PENDING","bucket":"pending"}]`)
	b.SetGHRunner(func(ctx context.Context, dir, name string, args ...string) ([]byte, error) {
		joined := strings.Join(args, " ")
		switch {
		case strings.HasPrefix(joined, "pr checks"):
			checks++
			return pending, nil
		case strings.HasPrefix(joined, "pr view"):
			return rateLimitViewJSON(joined), nil
		default:
			t.Fatalf("unexpected gh: %s", joined)
			return nil, nil
		}
	})
	b.pollPRStatuses(nil)
	b.pollPRStatuses(nil)
	if checks != 4 {
		t.Fatalf("pending checks calls=%d want 4", checks)
	}
}

func TestFrozenGitHubBaseUsesLocalTip(t *testing.T) {
	b, store := testBotSessions(t)
	drainBotOnCleanup(t, b)
	b.baseRefTip = func(ctx context.Context, repo, branch string) (string, error) {
		if branch != "main" {
			return "", fmt.Errorf("no ref %s", branch)
		}
		return mergeBaseMoved, nil
	}
	b.commitAncestor = func(ctx context.Context, repo, ancestor, descendant string) (bool, error) {
		return ancestor == mergeBase && descendant == mergeBaseMoved, nil
	}
	var gotBase string
	b.mergeCommits = func(ctx context.Context, repo, base, head string) (gitworktree.CommitMerge, error) {
		gotBase = base
		return gitworktree.CommitMerge{Mergeable: "MERGEABLE", MergeStateStatus: "BEHIND"}, nil
	}
	// A merge already tombstoned the oid GitHub still reports and cached the
	// branch tip. The poll must not spend the rest of the day rejecting that
	// oid, and a later view must not write it back over the tip.
	if !b.RememberMergeStatus("acme", "app", 8, ghpr.MergeStatus{
		HeadSHA: mergeHead, BaseTip: mergeBaseMoved, Mergeable: "MERGEABLE", MergeStateStatus: "CLEAN",
	}, mergeHead, mergeBaseMoved) {
		t.Fatal("prime")
	}
	b.mergeStale = map[string]map[string]struct{}{
		mergeStatusKey("acme", "app", 8): {mergeBase: {}},
	}
	const url = "https://github.com/acme/app/pull/8"
	e := sessionstore.Entry{Project: "app", SessionID: "s", UpdatedAt: "2026-08-02T00:00:00Z"}
	e.UpsertPR(sessionstore.TrackedPR{
		URL: url, Number: 8, State: "OPEN", Title: "sibling",
		HeadSHA: mergeHead, BaseSHA: mergeBase, BaseRef: "main", Owner: "acme", Repo: "app",
	})
	if err := store.Set("sib", e); err != nil {
		t.Fatal(err)
	}
	b.refreshTrackedMergeStatus(t.Context(), "app", t.TempDir(), url, ghpr.Info{
		Owner: "acme", Repo: "app", Number: 8, URL: url, State: "OPEN",
		HeadSHA: mergeHead, BaseSHA: mergeBase, BaseRef: "main",
	}, e.PRs[0], false, 0)
	if gotBase != mergeBaseMoved {
		t.Fatalf("calculated against %s", gotBase)
	}
	st, ok := b.CurrentMergeStatus("acme", "app", 8, mergeHead, mergeBaseMoved)
	if !ok || st.MergeStateStatus != "BEHIND" {
		t.Fatalf("tip status %+v ok=%v", st, ok)
	}
	if _, ok := b.CurrentMergeStatus("acme", "app", 8, mergeHead, mergeBase); ok {
		t.Fatal("frozen GitHub base still matches")
	}
	got, ok := store.Get("sib")
	if !ok {
		t.Fatal("session missing")
	}
	got.NormalizePRs()
	if got.PRs[0].BaseSHA != mergeBaseMoved || got.UpdatedAt != "2026-08-02T00:00:00Z" {
		t.Fatalf("base=%s updated=%s", got.PRs[0].BaseSHA, got.UpdatedAt)
	}

	if err := b.applyPRInfo(nil, "sib", ghpr.Info{
		Number: 8, URL: url, Title: "sibling", State: "OPEN",
		Owner: "acme", Repo: "app", HeadSHA: mergeHead, HeadRef: "feat",
		BaseRef: "main", BaseSHA: mergeBase,
	}); err != nil {
		t.Fatal(err)
	}
	got, ok = store.Get("sib")
	if !ok {
		t.Fatal("session missing after view")
	}
	got.NormalizePRs()
	if got.PRs[0].BaseSHA != mergeBaseMoved {
		t.Fatalf("view restored the frozen base %s", got.PRs[0].BaseSHA)
	}
	board := b.ListShipBoard("app", "open")
	if len(board.Rows) != 1 || board.Rows[0].MergeState != "BEHIND" {
		t.Fatalf("ship board %+v", board.Rows)
	}
}

func TestMergeCheckoutFindsRenamedProject(t *testing.T) {
	b, _ := testBotSessions(t)
	parent := t.TempDir()
	child := filepath.Join(parent, "platform")
	if err := os.MkdirAll(filepath.Join(child, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	other := t.TempDir()
	if err := os.MkdirAll(filepath.Join(other, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	b.cfg.Projects["healthathome"] = config.ProjectConfig{Path: parent}
	b.cfg.Projects["unrelated"] = config.ProjectConfig{Path: other}
	got := b.mergeCheckout(t.Context(), "hah-platform", "", "healthathome", "platform")
	if got != child {
		t.Fatalf("got %s want %s", got, child)
	}
}

func TestOfflineMergeDetailUsesGit(t *testing.T) {
	b, store := testBotSessions(t)
	drainBotOnCleanup(t, b)
	var mu sync.Mutex
	var calcs int
	installMergeGit(t, b, &mu, &calcs, "DIRTY", "CONFLICTING")
	b.SetGHRunner(func(ctx context.Context, dir, name string, args ...string) ([]byte, error) {
		t.Fatalf("offline merge detail called gh: %s", strings.Join(args, " "))
		return nil, nil
	})
	e := sessionstore.Entry{Project: "app", SessionID: "s"}
	e.UpsertPR(sessionstore.TrackedPR{
		URL: "https://github.com/acme/app/pull/7", Number: 7, State: "OPEN",
		Owner: "acme", Repo: "app", HeadSHA: mergeHead, BaseSHA: mergeBase, BaseRef: "main",
		Checks: "✓ 1",
	})
	if err := store.Set("unit", e); err != nil {
		t.Fatal(err)
	}
	d := b.OfflineMergeDetail(t.Context(), "app", t.TempDir(), "acme", "app", 7)
	if d.State != "OPEN" || d.MergeStateStatus != "DIRTY" || d.Mergeable != "CONFLICTING" || d.Checks != "✓ 1" {
		t.Fatalf("%+v", d)
	}
	if calcs != 1 {
		t.Fatalf("git calculations=%d want 1", calcs)
	}
	pre := ghpr.CheckOfflineMergePreflight(d, false)
	if pre.Allow || !strings.Contains(pre.Reason, "conflict") {
		t.Fatalf("%+v", pre)
	}
	again := b.OfflineMergeDetail(t.Context(), "app", t.TempDir(), "acme", "app", 7)
	if again.MergeStateStatus != "DIRTY" || calcs != 1 {
		t.Fatalf("cache miss on second read: status=%s calcs=%d", again.MergeStateStatus, calcs)
	}

	behind := d
	behind.MergeStateStatus = "BEHIND"
	behind.Mergeable = "MERGEABLE"
	if !ghpr.CheckOfflineMergePreflight(behind, false).Allow {
		t.Fatal("behind must still reach gh pr merge")
	}
}

func rateLimitPollBot(t *testing.T) (*Bot, *sessionstore.Store) {
	t.Helper()
	b, store := testBotSessions(t)
	drainBotOnCleanup(t, b)
	withProjectGitHub(t, b.cfg, "app", "acme", "app")
	e := sessionstore.Entry{Project: "app", SessionID: "s-rate"}
	e.UpsertPR(sessionstore.TrackedPR{
		URL: "https://github.com/acme/app/pull/7", Number: 7, State: "OPEN", Title: "one",
		HeadSHA: mergeHead, HeadRef: "feat", BaseSHA: mergeBase, BaseRef: "main",
		Owner: "acme", Repo: "app", Checks: "✓ 4", Review: "APPROVED",
	})
	e.UpsertPR(sessionstore.TrackedPR{
		URL: "https://github.com/acme/app/pull/8", Number: 8, State: "OPEN", Title: "two",
		HeadSHA: mergeHead, HeadRef: "feat", BaseSHA: mergeBase, BaseRef: "main",
		Owner: "acme", Repo: "app", Checks: "✓ 4", Review: "APPROVED",
	})
	if err := store.Set("unit", e); err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	var calcs int
	installMergeGit(t, b, &mu, &calcs, "CLEAN", "MERGEABLE")
	return b, store
}

func rateLimitViewJSON(joined string) []byte {
	num := "7"
	title := "one"
	if strings.Contains(joined, "/pull/8") {
		num = "8"
		title = "two"
	}
	return fmt.Appendf(nil, `{"number":%s,"url":"https://github.com/acme/app/pull/%s","title":"%s","state":"OPEN","isDraft":false,"reviewDecision":"APPROVED","headRefOid":"%s","headRefName":"feat","baseRefName":"main","baseRefOid":"%s"}`,
		num, num, title, mergeHead, mergeBase)
}

func assertChecksPreserved(t *testing.T, store *sessionstore.Store) {
	t.Helper()
	got, ok := store.Get("unit")
	if !ok {
		t.Fatal("session missing")
	}
	got.NormalizePRs()
	if len(got.PRs) != 2 {
		t.Fatalf("prs=%+v", got.PRs)
	}
	for _, pr := range got.PRs {
		if pr.Checks != "✓ 4" {
			t.Fatalf("pr #%d checks=%q, rate limit wiped the stored rollup", pr.Number, pr.Checks)
		}
	}
}

func ghJSONFields(args []string) string {
	for i := range args {
		if args[i] == "--json" && i+1 < len(args) {
			return args[i+1]
		}
	}
	return ""
}

func ghJSONField(fields, name string) bool {
	for f := range strings.SplitSeq(fields, ",") {
		if strings.TrimSpace(f) == name {
			return true
		}
	}
	return false
}

func TestMergeCheckoutUsesCatalogChild(t *testing.T) {
	b, _ := testBotSessions(t)
	root := b.cfg.Projects["app"].Path
	child := filepath.Join(root, "app")
	if err := os.MkdirAll(child, 0o755); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("git", "-C", child, "init", "-b", "main")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git init: %v\n%s", err, out)
	}
	if got := b.mergeCheckout(t.Context(), "app", root, "acme", "app"); got != child {
		t.Fatalf("checkout %q want %q", got, child)
	}
	if got := b.mergeCheckout(t.Context(), "app", child, "acme", "app"); got != child {
		t.Fatalf("repo dir was replaced: %q", got)
	}
}

// bot.New waits for storedMergeJobs, so building the list must not run git: one
// lookup spawns a process per folder of a project with many checkouts. The
// worker still finds the checkout.
func TestStoredMergeJobsLeavesCheckoutLookupToWorker(t *testing.T) {
	b, store := testBotSessions(t)
	drainBotOnCleanup(t, b)
	root := t.TempDir()
	child := filepath.Join(root, "renamed")
	for _, args := range [][]string{{"init", "-q", child}, {"-C", child, "remote", "add", "origin", "https://github.com/acme/multi.git"}} {
		if out, err := exec.Command("git", args...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	b.cfg.Projects["multi"] = config.ProjectConfig{Path: root}
	e := sessionstore.Entry{Project: "multi", SessionID: "s"}
	e.UpsertPR(sessionstore.TrackedPR{
		URL: "https://github.com/acme/multi/pull/7", Number: 7, State: "OPEN",
		HeadSHA: mergeHead, BaseSHA: mergeBase, BaseRef: "main", Owner: "acme", Repo: "multi",
	})
	if err := store.Set("multi", e); err != nil {
		t.Fatal(err)
	}

	jobs := b.storedMergeJobs()
	if len(jobs) != 1 || jobs[0].repoDir != root {
		t.Fatalf("jobs=%+v want one, with its checkout not looked up yet (%s)", jobs, root)
	}
	var mu sync.Mutex
	var dirs []string
	b.mergeCommits = func(_ context.Context, dir, _, _ string) (gitworktree.CommitMerge, error) {
		mu.Lock()
		defer mu.Unlock()
		dirs = append(dirs, dir)
		return gitworktree.CommitMerge{Mergeable: "MERGEABLE", MergeStateStatus: "CLEAN"}, nil
	}
	b.runStoredMergeJobs(t.Context(), jobs)
	if len(dirs) != 1 || dirs[0] != child {
		t.Fatalf("calculated in %v, want %s", dirs, child)
	}
}
