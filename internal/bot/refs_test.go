package bot

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/acoshift/grokwork/internal/config"
	"github.com/acoshift/grokwork/internal/grokrun"
	"github.com/acoshift/grokwork/internal/sessionstore"
)

func TestShipRowStatus(t *testing.T) {
	open := ShipPRRow{State: "OPEN", Checks: "✓ 2"}
	with := func(f func(*ShipPRRow)) ShipPRRow { r := open; f(&r); return r }
	for _, c := range []struct {
		row  ShipPRRow
		want string
	}{
		{open, "Open"},
		{with(func(r *ShipPRRow) { r.Ready = true }), "Ready to merge"},
		{with(func(r *ShipPRRow) { r.Ready, r.Checks = true, "✓ 1 · … 1" }), "Checks running"},
		{with(func(r *ShipPRRow) { r.ServerChecks = ServerChecksRunning }), "Checks running"},
		{with(func(r *ShipPRRow) { r.ChangesRequested, r.Checks = true, "… 1" }), "Changes requested"},
		{with(func(r *ShipPRRow) { r.ChangesRequested, r.ServerChecks = true, ServerChecksFailed }), "Checks failed"},
		{with(func(r *ShipPRRow) { r.ChecksFailing, r.MergeState = true, "DIRTY" }), "Conflicts"},
		{with(func(r *ShipPRRow) { r.State, r.MergeState = "DRAFT", "DIRTY" }), "Draft"},
		{with(func(r *ShipPRRow) { r.MergeJob.Status, r.ChecksFailing = MergeJobWaitingChecks, true }), "Merging"},
		{with(func(r *ShipPRRow) { r.State, r.ChecksFailing = "MERGED", true }), "Merged"},
		{with(func(r *ShipPRRow) { r.State = "CLOSED" }), "Closed"},
	} {
		if got := ShipRowStatus(c.row); got != c.want {
			t.Errorf("%+v = %s, want %s", c.row, got, c.want)
		}
	}
}

// Agents link the pull requests they write about. Only the session's own become its
// own: another one would show here on Ship, and end the worktree once it is merged.
func TestRefreshPRAfterTaskSkipsNamedPRs(t *testing.T) {
	b, store := testBotSessions(t)
	drainBotOnCleanup(t, b)
	withProjectGitHub(t, b.cfg, "app", "acme", "app")
	repo := t.TempDir()
	git := func(args ...string) string {
		t.Helper()
		return gitOutTrim(t, repo, args...)
	}
	git("init", "-q", "-b", "main")
	commit := func(name string) string {
		t.Helper()
		if err := os.WriteFile(filepath.Join(repo, name), []byte(name), 0o600); err != nil {
			t.Fatal(err)
		}
		git("add", ".")
		git("-c", "user.name=t", "-c", "user.email=t@t", "commit", "-qm", name)
		return git("rev-parse", "HEAD")
	}
	base := commit("base")
	git("checkout", "-q", "-b", "elsewhere")
	away := commit("away")
	git("checkout", "-q", "-b", "work", "main")
	mine := commit("mine")

	started := time.Now()
	before, during := started.Add(-time.Hour).UTC().Format(time.RFC3339), started.UTC().Format(time.RFC3339)
	prs := map[string]string{
		"1": `"state":"MERGED","headRefOid":"` + base + `","headRefName":"old","createdAt":"` + before + `"`,
		"2": `"state":"OPEN","headRefOid":"` + away + `","headRefName":"elsewhere","createdAt":"` + before + `"`,
		"3": `"state":"OPEN","headRefOid":"` + away + `","headRefName":"new","createdAt":"` + during + `"`,
		"4": `"state":"OPEN","headRefOid":"` + mine + `","headRefName":"theirs","createdAt":"` + before + `"`,
		"5": `"state":"CLOSED","headRefOid":"` + away + `","headRefName":"grokwork/w_x-2","createdAt":"` + before + `"`,
		"6": `"state":"MERGED","headRefOid":"` + away + `","headRefName":"tracked","createdAt":"` + before + `"`,
	}
	b.SetGHRunner(func(_ context.Context, _, _ string, args ...string) ([]byte, error) {
		line := strings.Join(args, " ")
		if strings.Contains(line, "pr checks") {
			return []byte(`[]`), nil
		}
		for n, pr := range prs {
			if strings.Contains(line, "/pull/"+n) {
				return []byte(`{"number":` + n + `,"url":"https://github.com/acme/app/pull/` + n + `",` + pr + `}`), nil
			}
		}
		return nil, os.ErrNotExist
	})
	e := sessionstore.Entry{Project: "app", SessionID: "s", WorktreeBranch: "grokwork/w_x"}
	e.UpsertPR(sessionstore.TrackedPR{Owner: "acme", Repo: "app", Number: 6, URL: "https://github.com/acme/app/pull/6", State: "OPEN"})
	if err := store.Set("w_x", e); err != nil {
		t.Fatal(err)
	}
	var reply strings.Builder
	for n := range prs {
		reply.WriteString("[#" + n + "](https://github.com/acme/app/pull/" + n + ") ")
	}
	b.refreshPRAfterTask(nil, "w_x", repo, "", reply.String(), started)
	got, _ := store.Get("w_x")
	got.NormalizePRs()
	have := map[int]bool{}
	for _, pr := range got.PRs {
		have[pr.Number] = true
	}
	for n, want := range map[int]bool{1: false, 2: false, 3: true, 4: true, 5: true, 6: true} {
		if have[n] != want {
			t.Errorf("#%d tracked = %v, want %v", n, have[n], want)
		}
	}
}

// Every run whose reply a person here reads is told to link what it names. Explain
// writes for customers, who cannot open those links.
func TestProjectAgentLinksWhatItNames(t *testing.T) {
	p := projectAgentPromptPrefix(grokrun.AgentClaude, "app", Actor{ID: "u1", DisplayName: "Ada"}, config.BuiltinCapabilityTemplates["builder"])
	if !strings.Contains(p, linkMentions) || strings.Contains(p, "%!") {
		t.Fatalf("prompt:\n%s", p)
	}
}

// "#42" reads the same for an issue and a pull request. Somebody who names a pull
// request does not make the session one about an issue.
func TestNamedPRIsNotBoundAsIssue(t *testing.T) {
	b, store := testBotSessions(t)
	drainBotOnCleanup(t, b)
	other := sessionstore.Entry{Project: "app"}
	other.UpsertPR(sessionstore.TrackedPR{Owner: "acme", Repo: "app", Number: 42, State: "OPEN"})
	for id, e := range map[string]sessionstore.Entry{"w_pr": other, "w_x": {Project: "app"}, "w_far": {Project: "elsewhere"}} {
		if err := store.Set(id, e); err != nil {
			t.Fatal(err)
		}
	}
	numbers := func(id, text, owner, repo string) (out []int) {
		for _, iss := range b.bindIssuesFromText(id, text, owner, repo) {
			out = append(out, iss.Number)
		}
		return out
	}
	if got := numbers("w_x", "look at #42 and acme/app#42", "", ""); got != nil {
		t.Errorf("bound %v", got)
	}
	if got := numbers("w_x", "fix #42, fixes #7", "acme", "app"); !slices.Equal(got, []int{7}) {
		t.Errorf("bound %v, want 7", got)
	}
	if got := numbers("w_far", "fix #42", "", ""); !slices.Equal(got, []int{42}) {
		t.Errorf("a pull request of another project hides an issue: %v", got)
	}
}
