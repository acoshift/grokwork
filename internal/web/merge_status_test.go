package web

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/acoshift/grokwork/internal/ghpr"
	"github.com/acoshift/grokwork/internal/sessionstore"
)

func TestPRDetailShowsCachedMergeStatus(t *testing.T) {
	srv := workflowServer(t)
	const (
		head  = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
		base  = "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
		moved = "dddddddddddddddddddddddddddddddddddddddd"
	)
	if !srv.bot.RememberMergeStatus("acme", "app", 9, ghpr.MergeStatus{
		HeadSHA: head, BaseTip: base,
		Mergeable: "MERGEABLE", MergeStateStatus: "CLEAN",
	}, head, base) {
		t.Fatal("prime")
	}

	var mu sync.Mutex
	upstream := head
	var started, finished atomic.Int32
	orig := srv.ghRunner
	srv.ghRunner = func(ctx context.Context, dir, name string, args ...string) ([]byte, error) {
		joined := strings.Join(args, " ")
		fields := ghJSONFields(args)
		if name == "gh" && strings.HasPrefix(joined, "pr view") && (ghJSONField(fields, "mergeable") || ghJSONField(fields, "mergeStateStatus")) {
			started.Add(1)
			<-ctx.Done()
			finished.Add(1)
			return nil, ctx.Err()
		}
		if name == "gh" && strings.HasPrefix(joined, "pr view") {
			mu.Lock()
			h := upstream
			mu.Unlock()
			return []byte(`{
				"number":9,"url":"https://github.com/acme/app/pull/9","title":"Ship feature",
				"state":"OPEN","isDraft":false,"reviewDecision":"APPROVED","headRefOid":"` + h + `",
				"headRefName":"feat","baseRefName":"main","baseRefOid":"` + base + `","body":"pr body",
				"author":{"login":"zoe"},"additions":1,"deletions":0,"changedFiles":1,"comments":[]
			}`), nil
		}
		return orig(ctx, dir, name, args...)
	}

	body := getPRDetail(t, srv, &started, &finished)
	if !strings.Contains(body, "Merge status") || !strings.Contains(body, ">CLEAN<") {
		t.Fatalf("cached merge status missing from %s", body)
	}

	mu.Lock()
	upstream = moved
	mu.Unlock()
	body = getPRDetail(t, srv, &started, &finished)
	if strings.Contains(body, ">CLEAN<") {
		t.Fatalf("stale merge status shown as current: %s", body)
	}
	if !strings.Contains(body, "Merge status") || !strings.Contains(body, ">calculating<") || !strings.Contains(body, `class="pr-gate pending"`) {
		t.Fatalf("missing calculating gate: %s", body)
	}
}

func TestPRDetailMergeStatusDisabledProject(t *testing.T) {
	srv := workflowServer(t)
	const (
		head = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
		base = "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
	)
	if !srv.bot.RememberMergeStatus("acme", "app", 9, ghpr.MergeStatus{
		HeadSHA: head, BaseTip: base,
		Mergeable: "MERGEABLE", MergeStateStatus: "CLEAN",
	}, head, base) {
		t.Fatal("prime")
	}
	if err := srv.cfg.SetProjectDisabled("proj", true); err != nil {
		t.Fatal(err)
	}

	var started, finished atomic.Int32
	orig := srv.ghRunner
	srv.ghRunner = func(ctx context.Context, dir, name string, args ...string) ([]byte, error) {
		joined := strings.Join(args, " ")
		fields := ghJSONFields(args)
		if name == "gh" && strings.HasPrefix(joined, "pr view") && (ghJSONField(fields, "mergeable") || ghJSONField(fields, "mergeStateStatus")) {
			started.Add(1)
			<-ctx.Done()
			finished.Add(1)
			return nil, ctx.Err()
		}
		if name == "gh" && strings.HasPrefix(joined, "pr view") {
			return []byte(`{
				"number":9,"url":"https://github.com/acme/app/pull/9","title":"Ship feature",
				"state":"OPEN","isDraft":false,"reviewDecision":"APPROVED","headRefOid":"` + head + `",
				"headRefName":"feat","baseRefName":"main","baseRefOid":"` + base + `","body":"pr body",
				"author":{"login":"zoe"},"additions":1,"deletions":0,"changedFiles":1,"comments":[]
			}`), nil
		}
		return orig(ctx, dir, name, args...)
	}

	body := getPRDetail(t, srv, &started, &finished)
	if strings.Contains(body, "Merge status") || strings.Contains(body, ">CLEAN<") || strings.Contains(body, ">calculating<") {
		t.Fatalf("inactive project rendered cached merge status: %s", body)
	}
}

func TestMergeStatusCalculatingOnlyWhilePending(t *testing.T) {
	srv := workflowServer(t)
	open := ghpr.PRDetail{State: "OPEN", HeadSHA: "nope", BaseSHA: "nope"}
	srv.applyCachedMergeStatus(t.Context(), "proj", "", "acme", "app", 9, &open)
	if open.MergeStateStatus != mergeStatusCalculating || open.Mergeable != "" {
		t.Fatalf("open miss=%+v", open)
	}
	merged := ghpr.PRDetail{State: "MERGED", HeadSHA: "nope", BaseSHA: "nope"}
	srv.applyCachedMergeStatus(t.Context(), "proj", "", "acme", "app", 9, &merged)
	if merged.MergeStateStatus != "" || merged.Mergeable != "" {
		t.Fatalf("merged=%+v", merged)
	}
	if err := srv.cfg.SetProjectDisabled("proj", true); err != nil {
		t.Fatal(err)
	}
	inactive := ghpr.PRDetail{State: "OPEN", HeadSHA: "abc", BaseSHA: "baseabc"}
	srv.applyCachedMergeStatus(t.Context(), "proj", "", "acme", "app", 9, &inactive)
	if inactive.MergeStateStatus != "" || inactive.Mergeable != "" {
		t.Fatalf("inactive=%+v", inactive)
	}
}

func TestPRMergeStatusUsesBranchTipWhenGitHubBaseIsOld(t *testing.T) {
	srv := workflowServer(t)
	proj, ok := srv.cfg.ProjectPath("proj")
	if !ok {
		t.Fatal("proj path missing")
	}
	gitOut := func(dir string, args ...string) string {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
		cmd.Env = append(os.Environ(),
			"GIT_AUTHOR_NAME=test", "GIT_AUTHOR_EMAIL=t@e.com",
			"GIT_COMMITTER_NAME=test", "GIT_COMMITTER_EMAIL=t@e.com",
		)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	frozen := gitOut(proj, "rev-parse", "HEAD")
	bare := t.TempDir()
	gitOut(bare, "init", "--bare")
	gitOut(proj, "remote", "add", "origin", bare)
	gitOut(proj, "push", "origin", "HEAD:refs/heads/main")
	gitOut(proj, "commit", "--allow-empty", "-m", "main moves")
	gitOut(proj, "push", "origin", "HEAD:refs/heads/main")
	tip := gitOut(proj, "rev-parse", "HEAD")
	if !srv.bot.RememberMergeStatus("acme", "app", 9, ghpr.MergeStatus{
		HeadSHA: tip, BaseTip: tip, Mergeable: "MERGEABLE", MergeStateStatus: "BEHIND",
	}, tip, tip) {
		t.Fatal("prime")
	}
	detail := ghpr.PRDetail{State: "OPEN", HeadSHA: tip, BaseSHA: frozen, BaseRef: "main"}
	srv.applyCachedMergeStatus(t.Context(), "proj", proj, "acme", "app", 9, &detail)
	if detail.BaseSHA != tip || detail.MergeStateStatus != "BEHIND" || detail.Mergeable != "MERGEABLE" {
		t.Fatalf("page kept the frozen base %s: %+v", frozen, detail)
	}
}

func TestShipRevMovesWhenMergeStatusArrives(t *testing.T) {
	srv, _, _ := testServer(t)
	before := srv.computeLiveRevs()
	const (
		head = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
		base = "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
	)
	st := ghpr.MergeStatus{
		HeadSHA: head, BaseTip: base,
		Mergeable: "MERGEABLE", MergeStateStatus: "CLEAN",
	}
	if !srv.bot.RememberMergeStatus("acme", "app", 9, st, head, base) {
		t.Fatal("store")
	}
	after := srv.computeLiveRevs()
	if after.Ship == before.Ship {
		t.Fatal("ship rev must move when a merge status is stored")
	}
	if !srv.bot.RememberMergeStatus("acme", "app", 9, st, head, base) {
		t.Fatal("store again")
	}
	same := srv.computeLiveRevs()
	if same.Ship != after.Ship {
		t.Fatal("identical merge status must not move the ship rev")
	}
	st.MergeStateStatus = "BLOCKED"
	if !srv.bot.RememberMergeStatus("acme", "app", 9, st, head, base) {
		t.Fatal("replace")
	}
	replaced := srv.computeLiveRevs()
	if replaced.Ship == after.Ship {
		t.Fatal("a replaced merge status must move the ship rev")
	}
}

func getPRDetail(t *testing.T, srv *Server, started, finished *atomic.Int32) string {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, "/prs/acme/app/9?project=proj", nil)
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()
	req = req.WithContext(ctx)
	w := httptest.NewRecorder()
	done := make(chan struct{})
	go func() {
		srv.Handler().ServeHTTP(w, req)
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		cancel()
		t.Fatal("PR detail handler blocked on merge status")
	}
	if w.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
	}
	if started.Load() != 0 || finished.Load() != 0 {
		t.Fatalf("merge-status calculation started=%d finished=%d", started.Load(), finished.Load())
	}
	return w.Body.String()
}

func TestShipTableShowsMergeStatus(t *testing.T) {
	srv, _, _ := testServer(t)
	const (
		head = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
		base = "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
	)
	if !srv.bot.RememberMergeStatus("acme", "proj", 7, ghpr.MergeStatus{
		HeadSHA: head, BaseTip: base,
		Mergeable: "MERGEABLE", MergeStateStatus: "CLEAN",
	}, head, base) {
		t.Fatal("prime")
	}
	seed := map[string]sessionstore.Entry{
		"clean": {
			Project: "proj",
			PRs: []sessionstore.TrackedPR{{
				URL: "https://github.com/acme/proj/pull/7", Number: 7, State: "OPEN",
				Title: "clean ship", Owner: "acme", Repo: "proj",
				HeadSHA: head, BaseSHA: base,
			}},
		},
		"pending": {
			Project: "proj",
			PRs: []sessionstore.TrackedPR{{
				URL: "https://github.com/acme/proj/pull/8", Number: 8, State: "OPEN",
				Title: "pending ship", Owner: "acme", Repo: "proj",
				HeadSHA: head, BaseSHA: base,
			}},
		},
		"merged": {
			Project: "proj",
			PRs: []sessionstore.TrackedPR{{
				URL: "https://github.com/acme/proj/pull/9", Number: 9, State: "MERGED",
				Title: "merged ship", Owner: "acme", Repo: "proj",
				HeadSHA: head, BaseSHA: base,
			}},
		},
	}
	for id, e := range seed {
		if err := srv.sessions.Set(id, e); err != nil {
			t.Fatal(err)
		}
	}

	h := srv.Handler()
	req := httptest.NewRequest(http.MethodGet, "/ship?state=all", nil)
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("status=%d", w.Code)
	}
	body := w.Body.String()
	if !strings.Contains(body, "<th>Merge</th>") {
		t.Fatal("ship table missing Merge column")
	}
	if strings.Count(body, ">CLEAN<") != 2 || strings.Count(body, ">calculating<") != 2 {
		t.Fatalf("badges clean=%d calculating=%d\n%s", strings.Count(body, ">CLEAN<"), strings.Count(body, ">calculating<"), body)
	}
	if !strings.Contains(body, "merged ship") {
		t.Fatal("merged row missing")
	}
	// Phone rows omit an empty merge badge, so calculating/CLEAN are the only
	// two surfaces (phone + table) and the merged row contributes neither.
	partial := httptest.NewRequest(http.MethodGet, "/partials/ship/table?state=all", nil)
	partial.Header.Set("HX-Request", "true")
	pw := httptest.NewRecorder()
	h.ServeHTTP(pw, partial)
	if pw.Code != http.StatusOK || !strings.Contains(pw.Body.String(), "<th>Merge</th>") || !strings.Contains(pw.Body.String(), ">CLEAN<") {
		t.Fatalf("ship partial status=%d body=%s", pw.Code, pw.Body.String())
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
