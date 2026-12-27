package agentapi

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/acoshift/grokwork/internal/agentauth"
	"github.com/acoshift/grokwork/internal/sessionstore"
)

type ghFake struct {
	mu    sync.Mutex
	calls []string
	reply func(cmd string) (string, error)
}

func (f *ghFake) run(_ context.Context, _, name string, args ...string) ([]byte, error) {
	cmd := name + " " + strings.Join(args, " ")
	f.mu.Lock()
	f.calls = append(f.calls, cmd)
	f.mu.Unlock()
	out, err := f.reply(cmd)
	return []byte(out), err
}

func githubService(t *testing.T, caps agentauth.Caps, reply func(string) (string, error)) (*Service, string, *ghFake) {
	t.Helper()
	svc, auth, _, _ := testService(t)
	f := &ghFake{reply: reply}
	svc.GH = f.run
	svc.GitHubRepo = func(_ context.Context, project, owner, repo string) (GitHubRepo, error) {
		if project != "app" || repo == "secret" {
			return GitHubRepo{}, errors.New("not in project catalog")
		}
		return GitHubRepo{Owner: "acme", Repo: "web"}, nil
	}
	raw, _, err := auth.Mint("t1", "app", "a", "", caps, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	return svc, raw, f
}

func TestIssueReadsNameTheRepo(t *testing.T) {
	svc, tok, f := githubService(t, agentauth.DefaultInvestigateCaps(), func(cmd string) (string, error) {
		if strings.HasPrefix(cmd, "gh issue list") {
			return `[{"number":7,"title":"T","state":"OPEN"}]`, nil
		}
		return `{"number":7,"title":"T","state":"OPEN","body":"why","comments":[{"author":{"login":"bob"},"body":"more"}]}`, nil
	})
	list, err := svc.ListIssues(t.Context(), tok, "", "", "", 0)
	if err != nil || list.Repo != "web" || len(list.Issues) != 1 {
		t.Fatalf("%+v %v", list, err)
	}
	iss, err := svc.GetIssue(t.Context(), tok, "", "", 7)
	if err != nil || iss.Body != "why" || len(iss.Comments) != 1 || iss.Comments[0].Author != "bob" {
		t.Fatalf("%+v %v", iss, err)
	}
	for _, c := range f.calls {
		if !strings.Contains(c, "--repo acme/web") {
			t.Errorf("repo not named: %s", c)
		}
	}
	n := len(f.calls)
	if _, err := svc.GetIssue(t.Context(), tok, "acme", "secret", 7); err == nil || len(f.calls) != n {
		t.Fatalf("a repository outside the catalog reached gh: %v", err)
	}
}

func TestGetPRChecksReviewsAndErrors(t *testing.T) {
	svc, tok, _ := githubService(t, agentauth.DefaultInvestigateCaps(), func(cmd string) (string, error) {
		switch {
		case strings.HasSuffix(cmd, "--json reviews"):
			return `{"reviews":[{"author":{"login":"eve"},"state":"CHANGES_REQUESTED","body":"fix it"},{"author":{"login":"x"},"state":"COMMENTED","body":""}]}`, nil
		case strings.HasPrefix(cmd, "gh pr view https://github.com/acme/web/pull/3 "):
			return `{"number":3,"title":"P","state":"OPEN","url":"https://github.com/acme/web/pull/3","body":"b"}`, nil
		case strings.HasPrefix(cmd, "gh pr checks"):
			return `[{"name":"test","state":"FAILURE","bucket":"fail","link":"https://github.com/acme/web/actions/runs/11/job/22"},{"name":"ext","bucket":"pass","link":"https://ci.example/1"}]`, nil
		}
		return "", errors.New("graphql down")
	})
	pr, err := svc.GetPR(t.Context(), tok, "", "", 3)
	if err != nil {
		t.Fatal(err)
	}
	if len(pr.Checks) != 2 || pr.Checks[0].RunID != 11 || pr.Checks[0].JobID != 22 || pr.Checks[1].RunID != 0 {
		t.Fatalf("checks %+v", pr.Checks)
	}
	if len(pr.Reviews) != 1 || pr.Reviews[0].Body != "fix it" {
		t.Fatalf("reviews %+v", pr.Reviews)
	}
	if len(pr.Errors) != 1 || !strings.HasPrefix(pr.Errors[0], "unresolved threads") {
		t.Fatalf("a failed part must be named: %v", pr.Errors)
	}
}

func TestGetPRDiff(t *testing.T) {
	patch := "diff --git a/a.go b/a.go\n--- a/a.go\n+++ b/a.go\n@@ -1 +1 @@\n-x\n+y\ndiff --git a/b.go b/b.go\n--- a/b.go\n+++ b/b.go\n@@ -1 +1 @@\n-1\n+2\n"
	svc, tok, _ := githubService(t, agentauth.DefaultInvestigateCaps(), func(string) (string, error) { return patch, nil })
	d, err := svc.GetPRDiff(t.Context(), tok, "", "", 3, "")
	if err != nil || len(d.Files) != 2 || d.Patch != "" {
		t.Fatalf("%+v %v", d, err)
	}
	d, err = svc.GetPRDiff(t.Context(), tok, "", "", 3, "b.go")
	if err != nil || !strings.Contains(d.Patch, "+2") || strings.Contains(d.Patch, "+y") {
		t.Fatalf("%+v %v", d, err)
	}
	if _, err := svc.GetPRDiff(t.Context(), tok, "", "", 3, "zzz.go"); err == nil {
		t.Fatal("unchanged path")
	}
}

func TestCIReads(t *testing.T) {
	old := ciPollInterval
	ciPollInterval = time.Millisecond
	t.Cleanup(func() { ciPollInterval = old })
	views := 0
	svc, tok, f := githubService(t, agentauth.DefaultInvestigateCaps(), func(cmd string) (string, error) {
		switch {
		case strings.HasPrefix(cmd, "gh workflow list"):
			return `[{"id":5,"name":"CI","path":".github/workflows/ci.yml","state":"active"}]`, nil
		case strings.HasPrefix(cmd, "gh run list"):
			return `[{"databaseId":11,"status":"in_progress"}]`, nil
		case strings.Contains(cmd, "--log"):
			return strings.Repeat("é", ciLogMaxRunes+50) + "END", nil
		}
		views++
		if views < 3 {
			return `{"status":"in_progress","jobs":[]}`, nil
		}
		return `{"status":"completed","conclusion":"failure","jobs":[{"databaseId":22,"name":"test","status":"completed","conclusion":"failure","steps":[{"name":"go test","conclusion":"failure"},{"name":"setup","conclusion":"success"}]}]}`, nil
	})
	if _, err := svc.ListCIRuns(t.Context(), tok, "", "", "ci.yml", "main", 0); err != nil {
		t.Fatal(err)
	}
	if i := slices.IndexFunc(f.calls, func(c string) bool {
		return strings.HasPrefix(c, "gh run list") && strings.Contains(c, "--workflow 5") && strings.Contains(c, "--branch main")
	}); i < 0 {
		t.Fatalf("%v", f.calls)
	}
	if _, err := svc.ListCIRuns(t.Context(), tok, "", "", "nope.yml", "", 0); err == nil {
		t.Fatal("unknown workflow must not list every run")
	}
	d, err := svc.GetCIRun(t.Context(), tok, "", "", 11, 0)
	if err != nil || d.Done || views != 1 {
		t.Fatalf("no wait: %+v views=%d %v", d, views, err)
	}
	d, err = svc.GetCIRun(t.Context(), tok, "", "", 11, 30)
	if err != nil || !d.Done || len(d.Jobs) != 1 || !slices.Equal(d.Jobs[0].FailedSteps, []string{"go test"}) {
		t.Fatalf("wait: %+v %v", d, err)
	}
	l, err := svc.GetCILog(t.Context(), tok, "", "", 11, 22)
	if err != nil || !l.Clipped || !strings.HasSuffix(l.Log, "END") || len([]rune(l.Log)) != ciLogMaxRunes {
		t.Fatalf("clipped=%v len=%d %v", l.Clipped, len([]rune(l.Log)), err)
	}
	for _, c := range f.calls {
		if !strings.HasSuffix(c, "--repo acme/web") {
			t.Errorf("repo not named: %s", c)
		}
	}
}

func TestGitHubReadsNeedCaps(t *testing.T) {
	svc, tok, f := githubService(t, agentauth.Caps{SessionDone: true}, func(string) (string, error) { return "", nil })
	_, e1 := svc.GetIssue(t.Context(), tok, "", "", 1)
	_, e2 := svc.GetPR(t.Context(), tok, "", "", 1)
	_, e3 := svc.GetPRDiff(t.Context(), tok, "", "", 1, "")
	_, e4 := svc.ListCIRuns(t.Context(), tok, "", "", "", "", 0)
	_, e5 := svc.GetCIRun(t.Context(), tok, "", "", 1, 0)
	_, e6 := svc.GetCILog(t.Context(), tok, "", "", 1, 1)
	_, e7 := svc.GetCase(tok, "APP-1")
	for i, err := range []error{e1, e2, e3, e4, e5, e6, e7} {
		if err == nil || !strings.Contains(err.Error(), "forbidden") {
			t.Errorf("%d: %v", i+1, err)
		}
	}
	if len(f.calls) != 0 {
		t.Fatalf("gh ran: %v", f.calls)
	}
}

func TestNewestCommentsKeepsTheNewest(t *testing.T) {
	big := strings.Repeat("x", ghThreadMaxRunes-10)
	rows, omitted := newestComments([]CommentRow{{Body: "old"}, {Body: big}, {Body: strings.Repeat("y", 20)}})
	if omitted != 2 || len(rows) != 1 || rows[0].Body[0] != 'y' {
		t.Fatalf("omitted=%d rows=%d", omitted, len(rows))
	}
	rows, omitted = newestComments([]CommentRow{{Body: strings.Repeat("z", ghThreadMaxRunes+1)}})
	if omitted != 0 || len(rows) != 1 || !strings.HasSuffix(rows[0].Body, "(cut)") {
		t.Fatalf("omitted=%d rows=%d", omitted, len(rows))
	}
}

func TestGetCaseStaysInProject(t *testing.T) {
	svc, auth, sessions, _ := testService(t)
	for i, project := range []string{"app", "other"} {
		if err := sessions.Set(fmt.Sprintf("c%d", i), sessionstore.Entry{
			Project: project, Mode: "case", CaseKey: strings.ToUpper(project) + "-1",
			Dossier: &sessionstore.Dossier{Summary: "root cause"},
		}); err != nil {
			t.Fatal(err)
		}
	}
	tok, _, err := auth.Mint("t1", "app", "a", "", agentauth.DefaultInvestigateCaps(), time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	c, err := svc.GetCase(tok, "app-1")
	if err != nil || c.Dossier == nil || c.Dossier.Summary != "root cause" {
		t.Fatalf("%+v %v", c, err)
	}
	_, hidden := svc.GetCase(tok, "OTHER-1")
	_, missing := svc.GetCase(tok, "OTHER-99")
	if hidden == nil || missing == nil || hidden.Error() != missing.Error() {
		t.Fatalf("hidden=%v missing=%v", hidden, missing)
	}
}
