package web

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/acoshift/grokwork/internal/bot"
	"github.com/acoshift/grokwork/internal/config"
	"github.com/acoshift/grokwork/internal/history"
	"github.com/acoshift/grokwork/internal/sessionstore"
	"github.com/acoshift/grokwork/internal/timeline"
)

// What the session page needs beside the turns themselves.
func TestWebAPISessionGetPageFields(t *testing.T) {
	f := newAuthFixture(t, nil)
	sid, _ := webAPISession(t, f.srv, "member-1", config.WebRoleMember)
	get := func(id string) map[string]any {
		t.Helper()
		w := webAPIReq(t, f.srv, http.MethodGet, "/sessions/"+id, sid, "", "")
		if w.Code != http.StatusOK {
			t.Fatalf("%s: status=%d body=%s", id, w.Code, w.Body)
		}
		return userAPIDecodeMap(t, w.Body)
	}

	e := sessionstore.Entry{Project: "proj", Mode: bot.ModeInvestigate, Agent: "grok"}
	_ = e.UpsertError(sessionstore.TrackedError{Provider: "deploys", ID: "iss1", Location: "loc", Resource: "api"})
	if err := f.srv.sessions.Set("w_err", e); err != nil {
		t.Fatal(err)
	}
	for range userMCPTurnCap + 2 {
		if err := f.srv.history.Append("w_err", history.Turn{Prompt: "p", Response: "r", Status: "done", Project: "proj"}); err != nil {
			t.Fatal(err)
		}
	}
	got := get("w_err")
	turns, _ := got["turns"].([]any)
	if len(turns) != userMCPTurnCap || got["turnCount"] != float64(userMCPTurnCap+2) {
		t.Fatalf("turns=%d turnCount=%v", len(turns), got["turnCount"])
	}
	if got["stored"] != true || got["transcript"] != nil {
		t.Fatalf("stored=%v transcript=%v", got["stored"], got["transcript"])
	}
	if notice, _ := got["notice"].(string); notice == "" {
		t.Fatal("an error investigation on grok must say it cannot read the error source")
	}

	// A stopped run leaves no reply in the history. Its output is still shown.
	if err := f.srv.history.Append("w_err", history.Turn{Prompt: "p", Status: "cancelled", Project: "proj"}); err != nil {
		t.Fatal(err)
	}
	if _, err := f.srv.bot.Events().Append("w_err", timeline.KindTextBlock, timeline.TextBlock{Text: "half an answer"}); err != nil {
		t.Fatal(err)
	}
	if got := get("w_err"); got["transcript"] != "half an answer" {
		t.Fatalf("transcript=%v", got["transcript"])
	}

	if err := f.srv.history.Append("old", history.Turn{Prompt: "p", Response: "r", Status: "done", Project: "proj"}); err != nil {
		t.Fatal(err)
	}
	if got := get("old"); got["stored"] != false || got["notice"] != "" {
		t.Fatalf("history-only session: stored=%v notice=%v", got["stored"], got["notice"])
	}
}

func TestWebAPIPRGetReviewersAndMergeMethod(t *testing.T) {
	f := newAuthFixture(t, func(c *config.Config) {
		setProjectRepos(c, "proj", config.GitHubRepoRef{Owner: "acme", Repo: "app"})
		c.WebAuth.Features.PRReviews = true
		c.WebMergeMethod = "rebase"
	})
	f.srv.ghRunner = func(_ context.Context, _, name string, args ...string) ([]byte, error) {
		if strings.Contains(name+" "+strings.Join(args, " "), "pr view") {
			return []byte(`{"number":9,"url":"https://github.com/acme/app/pull/9","title":"Ship it","state":"OPEN","headRefOid":"abc"}`), nil
		}
		return []byte("[]"), nil
	}
	get := func(actor string, role config.WebRole) map[string]any {
		t.Helper()
		sid, _ := webAPISession(t, f.srv, actor, role)
		w := webAPIReq(t, f.srv, http.MethodGet, "/prs/acme/app/9", sid, "", "")
		if w.Code != http.StatusOK {
			t.Fatalf("%s: status=%d body=%s", actor, w.Code, w.Body)
		}
		return userAPIDecodeMap(t, w.Body)
	}
	got := get("member-1", config.WebRoleMember)
	if got["mergeMethod"] != "rebase" {
		t.Fatalf("mergeMethod=%v", got["mergeMethod"])
	}
	reviewers, _ := got["reviewers"].([]any)
	if len(reviewers) == 0 {
		t.Fatal("a member may ask for a review, so the picker needs names")
	}
	for _, r := range reviewers {
		id, _ := r.(map[string]any)["id"].(string)
		if !f.srv.canRequestReviewer("proj", id) {
			t.Errorf("%q is offered but the request would be refused", id)
		}
	}
	if got := get("viewer-1", config.WebRoleViewer); len(got["reviewers"].([]any)) != 0 {
		t.Fatalf("viewer was given reviewers: %v", got["reviewers"])
	}
}
