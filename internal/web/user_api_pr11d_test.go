package web

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/acoshift/grokwork/internal/clickup"
	"github.com/acoshift/grokwork/internal/config"
	"github.com/acoshift/grokwork/internal/linear"
	"github.com/acoshift/grokwork/internal/sessionstore"
)

func TestUserAPIClickUpAndLinearJSONIncludeDescriptionAndURL(t *testing.T) {
	click := userMCPClickUpJSON(clickup.Task{
		ID: "abc", Name: "Pay wall", URL: "https://app.clickup.com/t/abc",
		Status: "open", Description: "Customer cannot pay",
	})
	if click["description"] != "Customer cannot pay" || click["url"] != "https://app.clickup.com/t/abc" {
		t.Fatalf("clickup json=%v", click)
	}
	lin := userMCPLinearJSON(linear.Issue{
		Identifier: "ENG-9", Title: "Crash", URL: "https://linear.app/acme/issue/ENG-9",
		Description: "stack",
	})
	if lin["url"] != "https://linear.app/acme/issue/ENG-9" || lin["description"] != "stack" {
		t.Fatalf("linear json=%v", lin)
	}
}

func TestUserAPIClosedCaseRefusesWritesAndQuestionAnswer(t *testing.T) {
	f := newAuthFixture(t, func(cfg *config.Config) {
		cfg.WebAuth.Features.StartSessions = true
	})
	enableUserAPI(t, f.cfg)
	if err := f.srv.sessions.Set("w_closed", sessionstore.Entry{
		Project: "proj", OwnerID: "member-1", Goal: "Pay wall", Mode: "case",
		CaseKey: "PROJ-2", Phase: sessionstore.PhaseClosed,
		OpenQuestions: []sessionstore.OpenQuestion{{ID: "q1", Text: "Ship?", Status: "open"}},
	}); err != nil {
		t.Fatal(err)
	}
	member := mintMemberLoginToken(t, f.srv)

	got := userAPIReq(t, f.srv, http.MethodGet, "/api/user/v1/cases/w_closed", member, "", "")
	if got.Code != http.StatusOK {
		t.Fatalf("case get status=%d body=%s", got.Code, got.Body.String())
	}
	var out map[string]any
	if err := json.Unmarshal(got.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	if out["closed"] != true || out["phase"] != "closed" {
		t.Fatalf("closed case json=%v", out)
	}

	for _, path := range []string{
		"/api/user/v1/sessions/w_closed/case/escalate",
		"/api/user/v1/sessions/w_closed/case/answer",
		"/api/user/v1/sessions/w_closed/case/customer-update",
		"/api/user/v1/sessions/w_closed/case/close",
	} {
		w := userAPIReq(t, f.srv, http.MethodPost, path, member, "", `{"note":"n","body":"update","resolution":"fixed"}`)
		if w.Code == http.StatusOK || !strings.Contains(w.Body.String(), "closed") {
			t.Fatalf("%s status=%d body=%s", path, w.Code, w.Body.String())
		}
	}

	ans := userAPIReq(t, f.srv, http.MethodPost, "/api/user/v1/sessions/w_closed/questions/q1/answer", member, "", `{"answer":"Yes"}`)
	if ans.Code == http.StatusOK || !strings.Contains(ans.Body.String(), "case is closed") {
		t.Fatalf("question answer status=%d body=%s", ans.Code, ans.Body.String())
	}
}
