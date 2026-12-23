package web

import (
	"net/http"
	"strings"
	"testing"

	"github.com/acoshift/grokwork/internal/sessionstore"
)

func TestUserAPISessionGetBoundIssuesCarryLinkFields(t *testing.T) {
	f := newAuthFixture(t, nil)
	enableUserAPI(t, f.cfg)
	if err := f.srv.sessions.Set("w_bind", sessionstore.Entry{
		Project: "proj", OwnerID: "member-1", Goal: "bound",
		Issues: []sessionstore.TrackedIssue{
			{
				Number: 12, Owner: "acme", Repo: "app", Keyword: "Fixes",
				URL: "https://github.com/acme/app/issues/12",
			},
			{
				Provider: sessionstore.ProviderLinear, Identifier: "ENG-9",
				Keyword: "Refs", URL: "https://linear.app/acme/issue/ENG-9",
			},
			{
				Provider: sessionstore.ProviderClickUp, CustomID: "DEV-42", ClickUpID: "9hx",
				Keyword: "Fixes", URL: "https://app.clickup.com/t/9hx",
			},
		},
	}); err != nil {
		t.Fatal(err)
	}
	got := userAPIReq(t, f.srv, http.MethodGet, "/api/user/v1/sessions/w_bind", mintMemberLoginToken(t, f.srv), "", "")
	if got.Code != http.StatusOK {
		t.Fatalf("session status=%d body=%s", got.Code, got.Body.String())
	}
	out := userAPIDecodeMap(t, got.Body)
	issues, _ := out["issues"].([]any)
	if len(issues) != 3 {
		t.Fatalf("issues=%v", out["issues"])
	}
	gh, _ := issues[0].(map[string]any)
	if gh["displayRef"] != "acme/app#12" || gh["number"] != float64(12) || gh["owner"] != "acme" || gh["repo"] != "app" {
		t.Fatalf("github issue=%v", gh)
	}
	if gh["url"] != "https://github.com/acme/app/issues/12" {
		t.Fatalf("github url=%v", gh["url"])
	}
	lin, _ := issues[1].(map[string]any)
	if lin["provider"] != sessionstore.ProviderLinear || lin["identifier"] != "ENG-9" || lin["displayRef"] != "ENG-9" {
		t.Fatalf("linear issue=%v", lin)
	}
	cu, _ := issues[2].(map[string]any)
	if cu["provider"] != sessionstore.ProviderClickUp || cu["customId"] != "DEV-42" || cu["clickUpId"] != "9hx" {
		t.Fatalf("clickup issue=%v", cu)
	}
	body := got.Body.String()
	for _, leak := range []string{`"cwd"`, `"branch"`, `"LiveText"`, `"liveText"`} {
		if strings.Contains(body, leak) {
			t.Fatalf("session get leaked %s: %s", leak, body)
		}
	}
}

func TestUserAPISessionGetHasWorktreeFalseWhenMissing(t *testing.T) {
	f := newAuthFixture(t, nil)
	enableUserAPI(t, f.cfg)
	if err := f.srv.sessions.Set("w_gone", sessionstore.Entry{
		Project: "proj", OwnerID: "member-1", Goal: "gone",
		Label: sessionstore.LabelDone,
	}); err != nil {
		t.Fatal(err)
	}
	got := userAPIReq(t, f.srv, http.MethodGet, "/api/user/v1/sessions/w_gone", mintMemberLoginToken(t, f.srv), "", "")
	if got.Code != http.StatusOK {
		t.Fatalf("session status=%d body=%s", got.Code, got.Body.String())
	}
	out := userAPIDecodeMap(t, got.Body)
	if out["hasWorktree"] != false {
		t.Fatalf("hasWorktree=%v", out["hasWorktree"])
	}
}
