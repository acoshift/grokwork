package web

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/acoshift/grokwork/internal/config"
	"github.com/acoshift/grokwork/internal/deploy"
	"github.com/acoshift/grokwork/internal/ghpr"
	"github.com/acoshift/grokwork/internal/identity"
	"github.com/acoshift/grokwork/internal/sessionstore"
)

func TestUserAPIIssueJSONIncludesTruncatedOnDetail(t *testing.T) {
	out := userMCPIssueJSON(ghpr.IssueInfo{
		Number: 4, Title: "crash", Truncated: true, Body: "long",
	}, true)
	if out["truncated"] != true {
		t.Fatalf("detail truncated=%v", out["truncated"])
	}
	list := userMCPIssueJSON(ghpr.IssueInfo{Number: 4, Truncated: true}, false)
	if _, ok := list["truncated"]; ok {
		t.Fatalf("list json should omit truncated: %v", list)
	}
}

func TestUserAPICaseJSONIncludesResolutionNoteAndDossier(t *testing.T) {
	f := newAuthFixture(t, nil)
	enableUserAPI(t, f.cfg)
	if err := f.srv.sessions.Set("w_case", sessionstore.Entry{
		Project: "proj", OwnerID: "member-1", Goal: "Pay wall", Mode: "case",
		CaseKey: "PROJ-3", Phase: sessionstore.PhaseClosed,
		Severity: "sev1", CustomerRef: "ZD-1", ReporterName: "Pat", EngineerName: "Kim",
		Resolution: "fixed", ResolutionNote: "shipped",
		Dossier: &sessionstore.Dossier{Summary: "pay wall", NextActions: []string{"watch"}},
	}); err != nil {
		t.Fatal(err)
	}
	got := userAPIReq(t, f.srv, http.MethodGet, "/api/user/v1/cases/w_case", mintMemberLoginToken(t, f.srv), "", "")
	if got.Code != http.StatusOK {
		t.Fatalf("case get status=%d body=%s", got.Code, got.Body.String())
	}
	var out map[string]any
	if err := json.Unmarshal(got.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	if out["resolutionNote"] != "shipped" || out["severity"] != "sev1" || out["customerRef"] != "ZD-1" {
		t.Fatalf("case json=%v", out)
	}
	dossier, _ := out["dossier"].(map[string]any)
	if dossier["summary"] != "pay wall" {
		t.Fatalf("dossier=%v", out["dossier"])
	}
}

func TestUserAPIPRJSONKeepsGitHubURLBesideAppRoute(t *testing.T) {
	out := userMCPPRJSON(userMCPPRRef{Project: "proj", Owner: "acme", Repo: "app", Number: 9}, ghpr.PRDetail{
		Info:            ghpr.Info{Title: "fix", URL: "https://github.com/acme/app/pull/9", IsDraft: true},
		Author:          "alice",
		Additions:       3,
		Deletions:       1,
		ChangedFiles:    2,
		Mergeable:       "MERGEABLE",
		CommentsOmitted: 4,
	})
	if out["url"] != "https://github.com/acme/app/pull/9" || out["isDraft"] != true || out["author"] != "alice" {
		t.Fatalf("pr json=%v", out)
	}
	if out["additions"] != 3 || out["deletions"] != 1 || out["changedFiles"] != 2 || out["commentsOmitted"] != 4 || out["mergeable"] != "MERGEABLE" {
		t.Fatalf("pr counts=%v", out)
	}
	githubURL, _ := out["url"].(string)
	out["githubUrl"] = githubURL
	out["url"] = "/prs/acme/app/9"
	if out["githubUrl"] != "https://github.com/acme/app/pull/9" || out["url"] != "/prs/acme/app/9" {
		t.Fatalf("pr urls=%v", out)
	}
}

func TestUserAPIDeployRunJSONIncludesServiceAndSteps(t *testing.T) {
	out := userMCPDeployRunJSON(deploy.Run{
		ID: "r1", Service: "api", Env: "prod", Ref: "main", ActorName: "Ada", Status: deploy.StatusRunning,
		Steps: []deploy.StepRecord{{Name: "build", Status: deploy.StatusRunning}},
	})
	if out["service"] != "api" || out["ref"] != "main" || out["actorName"] != "Ada" {
		t.Fatalf("deploy json=%v", out)
	}
	steps, _ := out["steps"].([]map[string]any)
	if len(steps) != 1 || steps[0]["name"] != "build" {
		t.Fatalf("steps=%v", out["steps"])
	}
}

func TestUserAPIAccountReturnsAliasesAndSkillsOmitPath(t *testing.T) {
	f := newAuthFixture(t, func(cfg *config.Config) {
		cfg.WebAuth.Features.StartSessions = true
	})
	enableUserAPI(t, f.cfg)
	st, err := identity.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := st.Link("github:999", "member-1", "alice"); err != nil {
		t.Fatal(err)
	}
	f.srv.identity = st
	member := mintMemberLoginToken(t, f.srv)
	got := userAPIReq(t, f.srv, http.MethodGet, "/api/user/v1/account", member, "", "")
	if got.Code != http.StatusOK {
		t.Fatalf("account status=%d body=%s", got.Code, got.Body.String())
	}
	var account map[string]any
	if err := json.Unmarshal(got.Body.Bytes(), &account); err != nil {
		t.Fatal(err)
	}
	aliases, _ := account["aliases"].([]any)
	if len(aliases) != 1 || aliases[0] != "github:999" {
		t.Fatalf("aliases=%v", account["aliases"])
	}
	admin := mintAdminLoginToken(t, f.srv)
	skills := userAPIReq(t, f.srv, http.MethodGet, "/api/user/v1/config/skills", admin, "", "")
	if skills.Code != http.StatusOK {
		t.Fatalf("skills status=%d body=%s", skills.Code, skills.Body.String())
	}
	var listed map[string]any
	if err := json.Unmarshal(skills.Body.Bytes(), &listed); err != nil {
		t.Fatal(err)
	}
	rows, _ := listed["skills"].([]any)
	for _, row := range rows {
		item, _ := row.(map[string]any)
		if _, ok := item["path"]; ok {
			t.Fatalf("skills leaked path: %v", item)
		}
		if item["name"] == nil {
			t.Fatalf("skill missing name: %v", item)
		}
	}
}
