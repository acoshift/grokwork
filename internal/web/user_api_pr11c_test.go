package web

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/acoshift/grokwork/internal/config"
	"github.com/acoshift/grokwork/internal/ghpr"
	"github.com/acoshift/grokwork/internal/sessionstore"
)

func TestUserAPIIssueJSONIncludesLinkedPRs(t *testing.T) {
	out := userMCPIssueJSON(ghpr.IssueInfo{
		Number: 4, URL: "https://github.com/acme/app/issues/4", Title: "crash",
		State: "OPEN", Author: "alice", Labels: []string{"bug"}, WorkState: "FIXING",
		LinkedPRs: []ghpr.IssueLinkedPR{{
			Number: 9, URL: "https://github.com/acme/app/pull/9", Title: "fix crash",
			State: "OPEN", Owner: "acme", Repo: "app",
		}},
	}, true)
	if out["workState"] != "FIXING" || out["author"] != "alice" || out["url"] != "https://github.com/acme/app/issues/4" {
		t.Fatalf("issue json=%v", out)
	}
	linked, _ := out["linkedPRs"].([]map[string]any)
	if len(linked) != 1 || linked[0]["number"] != 9 || linked[0]["owner"] != "acme" || linked[0]["repo"] != "app" {
		t.Fatalf("linkedPRs=%v", out["linkedPRs"])
	}
	list := userMCPIssueJSON(ghpr.IssueInfo{Number: 4, LinkedPRs: []ghpr.IssueLinkedPR{{Number: 9, Owner: "acme", Repo: "app"}}}, false)
	linkedList, _ := list["linkedPRs"].([]map[string]any)
	if len(linkedList) != 1 || linkedList[0]["number"] != 9 {
		t.Fatalf("list linkedPRs=%v", list["linkedPRs"])
	}
}

func TestUserAPIErrorsListDefaultsFirstSourceAndReturnsTabs(t *testing.T) {
	f := newAuthFixture(t, nil)
	enableUserAPI(t, f.cfg)
	if err := f.cfg.SetProjectErrorsDeploys("proj", true, "app", "asia", "api", "", false); err != nil {
		t.Fatal(err)
	}
	if err := f.cfg.SetProjectErrorsSentry("proj", true, "acme", "app", "tok", "", false); err != nil {
		t.Fatal(err)
	}
	member := mintMemberLoginToken(t, f.srv)

	src, err := f.srv.userMCPErrorSrc(userMCPPrincipal{ActorID: "member-1", Role: config.WebRoleMember}, "proj", "")
	if err != nil {
		t.Fatal(err)
	}
	if src != "deploys" {
		t.Fatalf("empty src default=%q", src)
	}

	proj := userAPIReq(t, f.srv, http.MethodGet, "/api/user/v1/projects/proj", member, "", "")
	if proj.Code != http.StatusOK {
		t.Fatalf("project get status=%d body=%s", proj.Code, proj.Body.String())
	}
	var overview map[string]any
	if err := json.Unmarshal(proj.Body.Bytes(), &overview); err != nil {
		t.Fatal(err)
	}
	sources, _ := overview["errorSources"].([]any)
	if len(sources) != 2 {
		t.Fatalf("errorSources=%v", overview["errorSources"])
	}
	first, _ := sources[0].(map[string]any)
	if first["src"] != "deploys" || first["label"] != "deploys.app" {
		t.Fatalf("first source=%v", first)
	}

	list := userAPIReq(t, f.srv, http.MethodGet, "/api/user/v1/projects/proj/errors", member, "", "")
	if strings.Contains(list.Body.String(), "src is required") {
		t.Fatalf("empty src still required: %s", list.Body.String())
	}
	if list.Code == http.StatusOK {
		var out map[string]any
		if err := json.Unmarshal(list.Body.Bytes(), &out); err != nil {
			t.Fatal(err)
		}
		if out["src"] != "deploys" {
			t.Fatalf("list src=%v", out["src"])
		}
		got, _ := out["sources"].([]any)
		if len(got) != 2 {
			t.Fatalf("list sources=%v", out["sources"])
		}
	}
}

func TestUserAPISessionGetClosedCaseHidesContinue(t *testing.T) {
	f := newAuthFixture(t, func(cfg *config.Config) {
		cfg.WebAuth.Features.StartSessions = true
	})
	enableUserAPI(t, f.cfg)
	if err := f.srv.sessions.Set("w_closed", sessionstore.Entry{
		Project: "proj", OwnerID: "member-1", Goal: "Pay wall", Mode: "case",
		CaseKey: "PROJ-2", Phase: sessionstore.PhaseClosed,
	}); err != nil {
		t.Fatal(err)
	}
	member := mintMemberLoginToken(t, f.srv)
	w := userAPIReq(t, f.srv, http.MethodGet, "/api/user/v1/sessions/w_closed", member, "", "")
	if w.Code != http.StatusOK {
		t.Fatalf("session get status=%d body=%s", w.Code, w.Body.String())
	}
	var out map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	if out["closed"] != true {
		t.Fatalf("closed=%v", out["closed"])
	}
	if out["phase"] != "closed" || out["casePhase"] != "closed" {
		t.Fatalf("phase=%v casePhase=%v", out["phase"], out["casePhase"])
	}
	cont := userAPIReq(t, f.srv, http.MethodPost, "/api/user/v1/sessions/w_closed/continue", member, "", `{"prompt":"again"}`)
	if cont.Code == http.StatusOK || !strings.Contains(cont.Body.String(), "case is closed") {
		t.Fatalf("continue on closed case status=%d body=%s", cont.Code, cont.Body.String())
	}
}
