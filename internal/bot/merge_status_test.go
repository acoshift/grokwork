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
