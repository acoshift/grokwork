package bot

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/acoshift/grokwork/internal/config"
	"github.com/acoshift/grokwork/internal/ghpr"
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
	drift := false
	var calcs int
	b.SetGHRunner(func(ctx context.Context, dir, name string, args ...string) ([]byte, error) {
		joined := strings.Join(args, " ")
		fields := ghJSONFields(args)
		switch {
		case strings.HasPrefix(joined, "pr list"):
			return []byte(`[]`), nil
		case strings.HasPrefix(joined, "pr checks"):
			return []byte(`[]`), nil
		case strings.HasPrefix(joined, "pr view") && (ghJSONField(fields, "mergeable") || ghJSONField(fields, "mergeStateStatus")):
			mu.Lock()
			calcs++
			moved := drift
			mu.Unlock()
			base := mergeBase
			status := "CLEAN"
			if moved {
				// Calculated against a base tip that is no longer upstream.
				base = mergeBaseMoved
				status = "DIRTY"
			}
			return []byte(`{"headRefOid":"` + mergeHead + `","baseRefOid":"` + base + `","mergeable":"MERGEABLE","mergeStateStatus":"` + status + `"}`), nil
		case strings.HasPrefix(joined, "pr view") && ghJSONField(fields, "baseRefOid") && !ghJSONField(fields, "title"):
			// Upstream stays on mergeBase. In drift mode the calculation names
			// mergeBaseMoved, so the two disagree and the result must not be stored.
			return []byte(`{"headRefOid":"` + mergeHead + `","baseRefOid":"` + mergeBase + `"}`), nil
		case strings.HasPrefix(joined, "pr view"):
			return []byte(`{"number":7,"url":"` + url + `","title":"ship","state":"OPEN","isDraft":false,"headRefOid":"` + mergeHead + `","headRefName":"feat"}`), nil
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

	mu.Lock()
	drift = true
	mu.Unlock()
	b.runPRStatusPollCycle("tick")

	mu.Lock()
	gotCalcs = calcs
	mu.Unlock()
	if gotCalcs != 2 {
		t.Fatalf("merge-status calculations=%d want 2", gotCalcs)
	}
	// The drifted calculation names mergeBaseMoved while upstream is still mergeBase,
	// so it must not replace the retained CLEAN, and it must not read back as current.
	st, ok = b.CurrentMergeStatus("acme", "app", 7, mergeHead, mergeBase)
	if !ok || st.MergeStateStatus != "CLEAN" {
		t.Fatalf("matching status after drift: %+v ok=%v", st, ok)
	}
	if _, ok := b.CurrentMergeStatus("acme", "app", 7, mergeHead, mergeBaseMoved); ok {
		t.Fatal("result whose base tip does not match upstream was stored as current")
	}

	if b.RememberMergeStatus("acme", "app", 7, ghpr.MergeStatus{
		HeadSHA: mergeHead, BaseTip: mergeBaseMoved,
		Mergeable: "MERGEABLE", MergeStateStatus: "DIRTY",
	}, mergeHead, mergeBase) {
		t.Fatal("RememberMergeStatus stored a mismatched result")
	}
	st, ok = b.CurrentMergeStatus("acme", "app", 7, mergeHead, mergeBase)
	if !ok || st.MergeStateStatus != "CLEAN" {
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
	var calcs []string
	b.SetGHRunner(func(ctx context.Context, dir, name string, args ...string) ([]byte, error) {
		joined := strings.Join(args, " ")
		if strings.Contains(joined, "acme/quiet") || strings.Contains(joined, "quiet/pull") {
			t.Errorf("gh touched the disabled project: %s", joined)
		}
		fields := ghJSONFields(args)
		switch {
		case strings.HasPrefix(joined, "pr list") && strings.Contains(joined, "--repo acme/live"):
			return []byte(`[]`), nil
		case strings.HasPrefix(joined, "pr list"):
			t.Fatalf("unexpected list: %s", joined)
			return nil, nil
		case strings.HasPrefix(joined, "pr checks"):
			return []byte(`[]`), nil
		case strings.HasPrefix(joined, "pr view") && (ghJSONField(fields, "mergeable") || ghJSONField(fields, "mergeStateStatus")):
			mu.Lock()
			calcs = append(calcs, joined)
			mu.Unlock()
			return []byte(`{"headRefOid":"` + mergeHead + `","baseRefOid":"` + mergeBase + `","mergeable":"MERGEABLE","mergeStateStatus":"CLEAN"}`), nil
		case strings.HasPrefix(joined, "pr view") && ghJSONField(fields, "baseRefOid") && !ghJSONField(fields, "title"):
			return []byte(`{"headRefOid":"` + mergeHead + `","baseRefOid":"` + mergeBase + `"}`), nil
		case strings.HasPrefix(joined, "pr view") && strings.Contains(joined, liveURL):
			return []byte(`{"number":7,"url":"` + liveURL + `","title":"live","state":"OPEN","isDraft":false,"headRefOid":"` + mergeHead + `","headRefName":"feat-live"}`), nil
		default:
			t.Fatalf("unexpected gh: %s", joined)
			return nil, nil
		}
	})

	b.runPRStatusPollCycle("test")

	mu.Lock()
	defer mu.Unlock()
	if len(calcs) != 1 || !strings.Contains(calcs[0], liveURL) {
		t.Fatalf("active merge-status calculations=%v", calcs)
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
	b.SetGHRunner(func(ctx context.Context, dir, name string, args ...string) ([]byte, error) {
		joined := strings.Join(args, " ")
		fields := ghJSONFields(args)
		switch {
		case strings.HasPrefix(joined, "pr list"):
			return []byte(`[]`), nil
		case strings.HasPrefix(joined, "pr checks"):
			return []byte(`[]`), nil
		case strings.HasPrefix(joined, "pr view") && (ghJSONField(fields, "mergeable") || ghJSONField(fields, "mergeStateStatus")):
			mu.Lock()
			inFlight++
			if inFlight > maxIn {
				maxIn = inFlight
			}
			mu.Unlock()
			started <- struct{}{}
			<-release
			mu.Lock()
			inFlight--
			mu.Unlock()
			return []byte(`{"headRefOid":"` + mergeHead + `","baseRefOid":"` + mergeBase + `","mergeable":"MERGEABLE","mergeStateStatus":"CLEAN"}`), nil
		case strings.HasPrefix(joined, "pr view") && ghJSONField(fields, "baseRefOid") && !ghJSONField(fields, "title"):
			return []byte(`{"headRefOid":"` + mergeHead + `","baseRefOid":"` + mergeBase + `"}`), nil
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
			return []byte(`{"number":` + num + `,"url":"https://github.com/acme/app/pull/` + num + `","title":"ship ` + num + `","state":"OPEN","isDraft":false,"headRefOid":"` + mergeHead + `","headRefName":"feat","baseRefOid":"` + mergeBase + `"}`), nil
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
	b.SetGHRunner(mergeStatusRunner(t, &mu, &calcs, "CLEAN", "MERGEABLE"))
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

func TestMergeStatusRetriesUnknown(t *testing.T) {
	b, store := testBotSessions(t)
	drainBotOnCleanup(t, b)
	withProjectGitHub(t, b.cfg, "app", "acme", "app")

	const url = "https://github.com/acme/app/pull/7"
	e := sessionstore.Entry{Project: "app", SessionID: "s-unknown"}
	e.UpsertPR(sessionstore.TrackedPR{
		URL: url, Number: 7, State: "OPEN", Title: "ship",
		HeadSHA: mergeHead, HeadRef: "feat", Owner: "acme", Repo: "app",
	})
	if err := store.Set("unit", e); err != nil {
		t.Fatal(err)
	}

	var mu sync.Mutex
	var calcs int
	b.SetGHRunner(func(ctx context.Context, dir, name string, args ...string) ([]byte, error) {
		joined := strings.Join(args, " ")
		fields := ghJSONFields(args)
		switch {
		case strings.HasPrefix(joined, "pr list"):
			return []byte(`[]`), nil
		case strings.HasPrefix(joined, "pr checks"):
			return []byte(`[]`), nil
		case strings.HasPrefix(joined, "pr view") && (ghJSONField(fields, "mergeable") || ghJSONField(fields, "mergeStateStatus")):
			mu.Lock()
			calcs++
			n := calcs
			mu.Unlock()
			status, mergeable := "UNKNOWN", "UNKNOWN"
			if n >= 2 {
				status, mergeable = "CLEAN", "MERGEABLE"
			}
			return []byte(`{"headRefOid":"` + mergeHead + `","baseRefOid":"` + mergeBase + `","mergeable":"` + mergeable + `","mergeStateStatus":"` + status + `"}`), nil
		case strings.HasPrefix(joined, "pr view") && ghJSONField(fields, "baseRefOid") && !ghJSONField(fields, "title"):
			return []byte(`{"headRefOid":"` + mergeHead + `","baseRefOid":"` + mergeBase + `"}`), nil
		case strings.HasPrefix(joined, "pr view"):
			return []byte(`{"number":7,"url":"` + url + `","title":"ship","state":"OPEN","isDraft":false,"headRefOid":"` + mergeHead + `","headRefName":"feat","baseRefOid":"` + mergeBase + `"}`), nil
		default:
			t.Errorf("unexpected gh: %s", joined)
			return nil, nil
		}
	})

	b.runPRStatusPollCycle("test")
	mu.Lock()
	got := calcs
	mu.Unlock()
	if got != 2 {
		t.Fatalf("merge-status calculations=%d want 2 (UNKNOWN then the resolved read)", got)
	}
	st, ok := b.CurrentMergeStatus("acme", "app", 7, mergeHead, mergeBase)
	if !ok || st.MergeStateStatus != "CLEAN" || st.Mergeable != "MERGEABLE" {
		t.Fatalf("retained %+v ok=%v", st, ok)
	}
}

func TestShipBoardMergeState(t *testing.T) {
	b, store := testBotSessions(t)
	drainBotOnCleanup(t, b)
	b.cfg.Projects["quiet"] = config.ProjectConfig{Path: t.TempDir(), Disabled: true}

	open := sessionstore.Entry{Project: "app"}
	open.UpsertPR(sessionstore.TrackedPR{
		URL: "https://github.com/acme/app/pull/7", Number: 7, State: "OPEN", Title: "open",
		HeadSHA: mergeHead, BaseSHA: mergeBase, Owner: "acme", Repo: "app",
	})
	pending := sessionstore.Entry{Project: "app"}
	pending.UpsertPR(sessionstore.TrackedPR{
		URL: "https://github.com/acme/app/pull/8", Number: 8, State: "OPEN", Title: "pending",
		HeadSHA: mergeHead, BaseSHA: mergeBase, Owner: "acme", Repo: "app",
	})
	merged := sessionstore.Entry{Project: "app"}
	merged.UpsertPR(sessionstore.TrackedPR{
		URL: "https://github.com/acme/app/pull/9", Number: 9, State: "MERGED", Title: "merged",
		HeadSHA: mergeHead, BaseSHA: mergeBase, Owner: "acme", Repo: "app",
	})
	quiet := sessionstore.Entry{Project: "quiet"}
	quiet.UpsertPR(sessionstore.TrackedPR{
		URL: "https://github.com/acme/quiet/pull/4", Number: 4, State: "OPEN", Title: "quiet",
		HeadSHA: mergeHead, BaseSHA: mergeBase, Owner: "acme", Repo: "quiet",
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

func mergeStatusRunner(t *testing.T, mu *sync.Mutex, calcs *int, status, mergeable string) func(context.Context, string, string, ...string) ([]byte, error) {
	t.Helper()
	return func(ctx context.Context, dir, name string, args ...string) ([]byte, error) {
		joined := strings.Join(args, " ")
		fields := ghJSONFields(args)
		switch {
		case strings.HasPrefix(joined, "pr list"):
			return []byte(`[]`), nil
		case strings.HasPrefix(joined, "pr checks"):
			return []byte(`[]`), nil
		case strings.HasPrefix(joined, "pr view") && (ghJSONField(fields, "mergeable") || ghJSONField(fields, "mergeStateStatus")):
			mu.Lock()
			*calcs++
			mu.Unlock()
			return []byte(`{"headRefOid":"` + mergeHead + `","baseRefOid":"` + mergeBase + `","mergeable":"` + mergeable + `","mergeStateStatus":"` + status + `"}`), nil
		case strings.HasPrefix(joined, "pr view") && ghJSONField(fields, "baseRefOid") && !ghJSONField(fields, "title"):
			return []byte(`{"headRefOid":"` + mergeHead + `","baseRefOid":"` + mergeBase + `"}`), nil
		case strings.HasPrefix(joined, "pr view"):
			return []byte(`{"number":7,"url":"https://github.com/acme/app/pull/7","title":"ship","state":"OPEN","isDraft":false,"headRefOid":"` + mergeHead + `","headRefName":"feat","baseRefOid":"` + mergeBase + `"}`), nil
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
		HeadSHA: sibHead, BaseSHA: mergeBase, Owner: "acme", Repo: "app",
	})
	put("sib-a", "app", updated, sessionstore.TrackedPR{
		URL: "https://github.com/acme/app/pull/8", Number: 8, State: "OPEN", Title: "sibling",
		HeadSHA: sibHead, BaseSHA: mergeBase, Owner: "acme", Repo: "app",
	})
	put("sib-b", "app", updated, sessionstore.TrackedPR{
		URL: "https://github.com/acme/app/pull/8", Number: 8, State: "OPEN", Title: "sibling-copy",
		HeadSHA: sibHead, BaseSHA: mergeBase, Owner: "acme", Repo: "app",
	})
	put("sib-oldhead", "app", older, sessionstore.TrackedPR{
		URL: "https://github.com/acme/app/pull/8", Number: 8, State: "OPEN", Title: "sibling-old-head",
		HeadSHA: otherHead, BaseSHA: mergeBase, Owner: "acme", Repo: "app",
	})
	put("other-repo", "app", updated, sessionstore.TrackedPR{
		URL: "https://github.com/acme/lib/pull/3", Number: 3, State: "OPEN", Title: "other-repo",
		HeadSHA: sibHead, BaseSHA: mergeBase, Owner: "acme", Repo: "lib",
	})
	put("quiet", "quiet", updated, sessionstore.TrackedPR{
		URL: "https://github.com/acme/app/pull/4", Number: 4, State: "OPEN", Title: "quiet",
		HeadSHA: sibHead, BaseSHA: mergeBase, Owner: "acme", Repo: "app",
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
	b.SetGHRunner(func(ctx context.Context, dir, name string, args ...string) ([]byte, error) {
		joined := strings.Join(args, " ")
		fields := ghJSONFields(args)
		switch {
		case strings.Contains(joined, "pull/7"), strings.Contains(joined, "pull/3"), strings.Contains(joined, "pull/4"):
			t.Errorf("recalculated a PR that should have been left alone: %s", joined)
			return nil, fmt.Errorf("unexpected pr")
		case strings.HasPrefix(joined, "pr view") && ghJSONField(fields, "baseRefOid") && !ghJSONField(fields, "mergeable"):
			select {
			case <-release:
			case <-ctx.Done():
				return nil, ctx.Err()
			}
			return []byte(`{"headRefOid":"` + sibHead + `","baseRefOid":"` + mergeBaseMoved + `"}`), nil
		case strings.HasPrefix(joined, "pr view") && ghJSONField(fields, "mergeable"):
			mu.Lock()
			mergeCalls++
			mu.Unlock()
			return []byte(`{"headRefOid":"` + sibHead + `","baseRefOid":"` + mergeBaseMoved + `","mergeable":"CONFLICTING","mergeStateStatus":"DIRTY"}`), nil
		default:
			t.Errorf("unexpected gh: %s", joined)
			return nil, fmt.Errorf("unexpected gh")
		}
	})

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
	for _, id := range []string{"sib-a", "sib-b"} {
		e, ok := store.Get(id)
		if !ok {
			t.Fatalf("%s missing", id)
		}
		e.NormalizePRs()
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
		HeadSHA: mergeHead, BaseSHA: mergeBase, Owner: "acme", Repo: "app",
	})
	e.UpsertPR(sessionstore.TrackedPR{
		URL: "https://github.com/acme/app/pull/8", Number: 8, State: "OPEN", Title: "sibling",
		HeadSHA: mergeHead, BaseSHA: mergeBase, Owner: "acme", Repo: "app",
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
	b.SetGHRunner(func(ctx context.Context, dir, name string, args ...string) ([]byte, error) {
		joined := strings.Join(args, " ")
		fields := ghJSONFields(args)
		switch {
		case strings.Contains(joined, "pull/7"):
			t.Errorf("recalculated the merged PR: %s", joined)
			return nil, fmt.Errorf("merged pr")
		case strings.HasPrefix(joined, "pr view") && ghJSONField(fields, "mergeable"):
			mu.Lock()
			mergeCalls++
			mu.Unlock()
			return []byte(`{"headRefOid":"` + mergeHead + `","baseRefOid":"` + mergeBase + `","mergeable":"MERGEABLE","mergeStateStatus":"CLEAN"}`), nil
		case strings.HasPrefix(joined, "pr view") && ghJSONField(fields, "baseRefOid"):
			return []byte(`{"headRefOid":"` + mergeHead + `","baseRefOid":"` + mergeBase + `"}`), nil
		default:
			t.Errorf("unexpected gh: %s", joined)
			return nil, fmt.Errorf("unexpected gh")
		}
	})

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
	inner := mergeSiblingRunner(t, &mu, &mergeCalls, mergeBaseMoved, "DIRTY", "CONFLICTING")
	b.SetGHRunner(func(ctx context.Context, dir, name string, args ...string) ([]byte, error) {
		fields := ghJSONFields(args)
		if ghJSONField(fields, "baseRefOid") && !ghJSONField(fields, "mergeable") {
			mu.Lock()
			upstreamCalls++
			mu.Unlock()
		}
		return inner(ctx, dir, name, args...)
	})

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
	var mergeCalls int
	b.SetGHRunner(func(ctx context.Context, dir, name string, args ...string) ([]byte, error) {
		mu.Lock()
		base := mergeBaseMoved
		if again {
			base = mergeBaseAgain
		}
		mu.Unlock()
		return mergeSiblingRunner(t, &mu, &mergeCalls, base, "DIRTY", "CONFLICTING")(ctx, dir, name, args...)
	})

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

	var mu sync.Mutex
	var mergeCalls int
	b.SetGHRunner(func(ctx context.Context, dir, name string, args ...string) ([]byte, error) {
		joined := strings.Join(args, " ")
		fields := ghJSONFields(args)
		if strings.HasPrefix(joined, "pr view") && ghJSONField(fields, "baseRefOid") && !ghJSONField(fields, "mergeable") {
			select {
			case <-release:
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		}
		return mergeSiblingRunner(t, &mu, &mergeCalls, mergeBaseMoved, "DIRTY", "CONFLICTING")(ctx, dir, name, args...)
	})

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
			HeadSHA: mergeHead, BaseSHA: base, Owner: "acme", Repo: "app",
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
		HeadSHA: mergeHead, BaseSHA: mergeBase, Owner: "acme", Repo: "app",
	})
	if err := store.Set("merged", e); err != nil {
		t.Fatal(err)
	}

	release := make(chan struct{})
	var releaseOnce sync.Once
	unblock := func() { releaseOnce.Do(func() { close(release) }) }
	t.Cleanup(unblock)
	var mu sync.Mutex
	var mergeCalls int
	b.SetGHRunner(func(ctx context.Context, dir, name string, args ...string) ([]byte, error) {
		joined := strings.Join(args, " ")
		fields := ghJSONFields(args)
		if strings.HasPrefix(joined, "pr view") && ghJSONField(fields, "baseRefOid") && !ghJSONField(fields, "mergeable") {
			select {
			case <-release:
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		}
		return mergeSiblingRunner(t, &mu, &mergeCalls, mergeBase, "CLEAN", "MERGEABLE")(ctx, dir, name, args...)
	})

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
		HeadSHA: mergeHead, BaseSHA: mergeBase, Owner: "acme", Repo: "app",
	})
	put("sib", sessionstore.TrackedPR{
		URL: "https://github.com/acme/app/pull/8", Number: 8, State: "OPEN", Title: "sibling",
		HeadSHA: mergeHead, BaseSHA: mergeBase, Owner: "acme", Repo: "app",
	})
	if !b.RememberMergeStatus("acme", "app", 8, ghpr.MergeStatus{
		HeadSHA: mergeHead, BaseTip: mergeBase, Mergeable: "MERGEABLE", MergeStateStatus: "CLEAN",
	}, mergeHead, mergeBase) {
		t.Fatal("prime")
	}
}

func mergeSiblingRunner(t *testing.T, mu *sync.Mutex, mergeCalls *int, base, status, mergeable string) func(context.Context, string, string, ...string) ([]byte, error) {
	t.Helper()
	return func(ctx context.Context, dir, name string, args ...string) ([]byte, error) {
		joined := strings.Join(args, " ")
		fields := ghJSONFields(args)
		switch {
		case strings.Contains(joined, "pull/7"):
			t.Errorf("recalculated the merged PR: %s", joined)
			return nil, fmt.Errorf("merged pr")
		case strings.HasPrefix(joined, "pr view") && ghJSONField(fields, "mergeable"):
			mu.Lock()
			*mergeCalls++
			mu.Unlock()
			return []byte(`{"headRefOid":"` + mergeHead + `","baseRefOid":"` + base + `","mergeable":"` + mergeable + `","mergeStateStatus":"` + status + `"}`), nil
		case strings.HasPrefix(joined, "pr view") && ghJSONField(fields, "baseRefOid"):
			return []byte(`{"headRefOid":"` + mergeHead + `","baseRefOid":"` + base + `"}`), nil
		default:
			t.Errorf("unexpected gh: %s", joined)
			return nil, fmt.Errorf("unexpected gh")
		}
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
