package web

import (
	"os"
	"os/exec"
	"strings"
	"testing"

	"github.com/acoshift/grokwork/internal/ghpr"
)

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
