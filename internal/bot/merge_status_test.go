package bot

import (
	"context"
	"strings"
	"sync"
	"testing"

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
