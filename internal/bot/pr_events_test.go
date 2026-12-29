package bot

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/acoshift/grokwork/internal/config"
	"github.com/acoshift/grokwork/internal/ghpr"
	"github.com/acoshift/grokwork/internal/sessionstore"
)

func kinds(news []PRNews) string {
	var out []string
	for _, n := range news {
		out = append(out, n.Kind)
	}
	return strings.Join(out, ",")
}

func TestPRSignalSince(t *testing.T) {
	open := func(sha, checks string) sessionstore.PRTold {
		return sessionstore.PRTold{Seen: true, State: "OPEN", SHA: sha, Checks: checks}
	}
	for _, tc := range []struct {
		name string
		told sessionstore.PRTold
		now  PRSignal
		want string
		keep string // the result known afterwards
	}{
		{"passed", open("a", ""), PRSignal{PRTold: open("a", "passed")}, "checks_passed", "passed"},
		{"the same", open("a", "passed"), PRSignal{PRTold: open("a", "passed")}, "", "passed"},
		{"runs again", open("a", "passed"), PRSignal{PRTold: open("a", "")}, "", "passed"},
		{"fixed", open("a", "failed"), PRSignal{PRTold: open("a", "passed")}, "checks_passed", "passed"},
		{"new commit", open("a", "passed"), PRSignal{PRTold: open("b", "")}, "", ""},
		{"new commit passed", open("a", "passed"), PRSignal{PRTold: open("b", "passed")}, "checks_passed", "passed"},
		{"the queue handles it", open("a", ""), PRSignal{PRTold: open("a", "failed"), Merging: true}, "", ""},
		{"merged", open("a", "passed"), PRSignal{PRTold: sessionstore.PRTold{Seen: true, State: "MERGED"}}, "merged", "passed"},
		{"closed", open("a", ""), PRSignal{PRTold: sessionstore.PRTold{Seen: true, State: "CLOSED"}}, "closed", ""},
	} {
		news, next := tc.now.Since(tc.told)
		if kinds(news) != tc.want || next.Checks != tc.keep {
			t.Errorf("%s: news=%q keep=%q", tc.name, kinds(news), next.Checks)
		}
		if again, _ := tc.now.Since(next); len(again) != 0 {
			t.Errorf("%s: told twice: %q", tc.name, kinds(again))
		}
	}
	told := open("a", "passed")
	told.Review = "APPROVED"
	now := PRSignal{PRTold: told, conflictKnown: true}
	now.Review, now.Conflict, now.MergeFailed = "CHANGES_REQUESTED", true, "t1"
	news, next := now.Since(told)
	if kinds(news) != "changes_requested,conflict,merge_failed" {
		t.Errorf("news=%q", kinds(news))
	}
	now.conflictKnown, now.Conflict = false, false
	if _, next = now.Since(next); !next.Conflict {
		t.Error("a conflict was forgotten while GitHub calculates, and would be told again")
	}
}

func setPR(t *testing.T, b *Bot, id string, change func(*sessionstore.TrackedPR)) {
	t.Helper()
	if _, _, err := b.sessions.Patch(id, func(e *sessionstore.Entry) {
		e.NormalizePRs()
		change(&e.PRs[0])
	}); err != nil {
		t.Fatal(err)
	}
}

func pendingPR() []sessionstore.TrackedPR {
	return []sessionstore.TrackedPR{{Owner: "acme", Repo: "app", Number: 7, State: "OPEN", Title: "Fix login", HeadSHA: "abc1234", Checks: "… 2"}}
}

func TestProjectAgentWakesOnPullRequestNews(t *testing.T) {
	b, _, chat := reportBot(t)
	if err := b.sessions.Set("work-1", sessionstore.Entry{Project: "app", Goal: "Fix login", AgentUnits: []string{chat}, PRs: pendingPR()}); err != nil {
		t.Fatal(err)
	}
	if err := b.sessions.Set("nobody", sessionstore.Entry{Project: "app", PRs: pendingPR()}); err != nil {
		t.Fatal(err)
	}
	reports := func(want int) string {
		t.Helper()
		b.tellPREvents()
		settle(b)
		b.tellPREvents() // nothing is told twice
		settle(b)
		got := chatReports(b, chat)
		if len(got) != want {
			t.Fatalf("%d reports, want %d: %+v", len(got), want, got)
		}
		if want == 0 {
			return ""
		}
		return got[want-1].Prompt
	}
	reports(0) // what is there when the bot first looks is no news
	setPR(t, b, "work-1", func(pr *sessionstore.TrackedPR) { pr.Checks = "✓ 2" })
	if got := reports(1); got != `Pull request acme/app#7: checks passed. Its title: "Fix login"` {
		t.Fatalf("report: %s", got)
	}

	// While it works, its followers wait for it to finish, and then read it all.
	st := b.stateFor("work-1")
	st.mu.Lock()
	st.job = &runJob{}
	st.mu.Unlock()
	setPR(t, b, "work-1", func(pr *sessionstore.TrackedPR) { pr.Checks = "✗ 1" })
	b.tellPREvents()
	st.mu.Lock()
	st.job = nil
	st.mu.Unlock()
	b.sessionIdle("work-1", outcomeOK)
	reports(1)

	b.ApplyPRTerminalState("acme", "app", 7, "MERGED")
	if got := reports(2); !strings.Contains(got, "merged") {
		t.Fatalf("report: %s", got)
	}
	pr := []sessionstore.TrackedPR{{Owner: "ACME", Repo: "app", Number: 7}}
	b.TellDeployed("other", "prod", pr)
	b.TellDeployed("app", "prod", pr)
	b.TellDeployed("app", "prod", pr) // another service of the same project
	if got := reports(3); !strings.Contains(got, "deployed to prod") {
		t.Fatalf("report: %s", got)
	}
	if e, _ := b.sessions.Get("nobody"); e.PRs[0].Told.Seen {
		t.Error("kept notes for a session that nobody follows")
	}
	if n := len(chatNotices(t, b, chat)); n != 4 { // and the one for the end of the session
		t.Errorf("notices=%d: %q", n, chatNotices(t, b, chat))
	}
}

func TestProjectAgentHearsHowItsMergeEnds(t *testing.T) {
	for status, want := range map[string]string{MergeJobMerged: "merged", MergeJobFailed: "could not be merged", MergeJobCancelled: ""} {
		for _, early := range []bool{false, true} {
			b, _, chat := reportBot(t)
			key := mergeRequestKey("acme", "app", 7)
			job := MergeJob{Project: "app", Owner: "acme", Repo: "app", Number: 7, Status: MergeJobWaitingChecks, StartedAt: time.Now()}
			b.mergeJobs = map[string]*mergeJobRuntime{key: {job: job}}
			end := func() {
				// The step has a copy from before the chat asked.
				job.Status = status
				if !b.storeMergeJob(key, job) {
					t.Fatal("not stored")
				}
				b.mergeEnded(key)
			}
			if early {
				end()
			}
			b.FollowMerge("acme", "app", 7, chat)
			if !early {
				end()
			}
			settle(b)
			got := chatReports(b, chat)
			if want == "" && len(got) != 0 || want != "" && (len(got) != 1 || !strings.Contains(got[0].Prompt, want)) {
				t.Errorf("%s early=%v: %+v", status, early, got)
			}
		}
	}
}

func TestGrokBuildWakesOnPullRequestNews(t *testing.T) {
	b, api, _ := wakeBot(t, "")
	prs := pendingPR()
	prs[0].Title = secretText
	if err := b.sessions.Set("w_1", sessionstore.Entry{Project: "app", Goal: secretText, PRs: prs}); err != nil {
		t.Fatal(err)
	}
	if idle, err := b.SetGrokBuildWake("w_1", wakeAgent, alice.ID); err != nil || !idle {
		t.Fatalf("set: %v %v", idle, err)
	}
	setPR(t, b, "w_1", func(pr *sessionstore.TrackedPR) { pr.Checks, pr.Review = "✓ 2", "APPROVED" })
	b.tellPREvents()
	b.drainWG.Wait()
	texts, _ := api.got()
	if len(texts) != 1 || !strings.Contains(texts[0], "Pull request acme/app#7: checks passed, approved") || strings.Contains(texts[0], secretText) {
		t.Fatalf("texts=%q", texts)
	}
	if err := b.cfg.RemoveProjectAllowedUser("app", alice.ID); err != nil {
		t.Fatal(err)
	}
	b.ApplyPRTerminalState("acme", "app", 7, "MERGED")
	b.tellPREvents()
	b.drainWG.Wait()
	if texts, _ := api.got(); len(texts) != 1 {
		t.Fatalf("told somebody without access: %q", texts)
	}
}

func TestSessionWebhookOnPullRequestNews(t *testing.T) {
	b, _, _ := wakeBot(t, "")
	var mu sync.Mutex
	var got []string
	srv := httptest.NewTLSServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		mu.Lock()
		defer mu.Unlock()
		if strings.Contains(string(raw), secretText) {
			t.Errorf("content was sent: %s", raw)
		}
		var ev webhookEvent
		if err := json.Unmarshal(raw, &ev); err != nil || ev.PullRequest == nil || ev.PullRequest.Number != 7 || ev.SessionID != "w_1" {
			t.Errorf("body: %s", raw)
			return
		}
		got = append(got, ev.Event+" "+ev.PullRequest.Environment)
	}))
	t.Cleanup(srv.Close)
	b.webhookTransport = srv.Client().Transport
	b.cfg.SessionWebhook = &config.SessionWebhookConfig{Enabled: true, AllowedHosts: []string{strings.TrimPrefix(srv.URL, "https://")}}
	prs := pendingPR()
	prs[0].Title = secretText
	if err := b.sessions.Set("w_1", sessionstore.Entry{Project: "app", PRs: prs}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := b.SetSessionWebhook("w_1", srv.URL+"/in", alice.ID); err != nil {
		t.Fatal(err)
	}
	setPR(t, b, "w_1", func(pr *sessionstore.TrackedPR) { pr.Checks, pr.Review = "✗ 1", "CHANGES_REQUESTED" })
	b.tellPREvents()
	b.TellDeployed("app", "dev", prs)
	b.drainWG.Wait()
	slices.Sort(got)
	if want := []string{"pr.changes_requested ", "pr.checks_failed ", "pr.deployed dev"}; !slices.Equal(got, want) {
		t.Fatalf("got %q", got)
	}
}

// The result of the last commit must not pass for that of a new one.
func TestChecksOfAnotherCommitAreNotCarried(t *testing.T) {
	stored := sessionstore.TrackedPR{HeadSHA: "aaaa", Checks: "✓ 3"}
	if got := carriedChecks(stored, "aaaa"); got != "✓ 3" {
		t.Errorf("same commit: %q", got)
	}
	if got := carriedChecks(stored, "bbbb"); got != "" {
		t.Errorf("new commit: %q", got)
	}
	b, _ := testFixBot(t)
	now := time.Now()
	pr := sessionstore.TrackedPR{Owner: "acme", Repo: "app", Number: 7, HeadSHA: "bbbb", Checks: "✓ 1", HeadAt: now.Add(-10 * time.Second)}
	if s := b.prSignal("app", pr, now); s.Checks != "" {
		t.Error("believed the first check of a new commit")
	}
	if s := b.prSignal("app", pr, now.Add(newHeadGrace)); s.Checks != "passed" {
		t.Errorf("checks=%q", s.Checks)
	}
	pr.Checks = "none"
	if s := b.prSignal("app", pr, now.Add(newHeadGrace)); s.Checks != "" || !ghpr.ChecksReadyToMerge(pr.Checks) {
		t.Error("no checks is not passed checks")
	}
}
