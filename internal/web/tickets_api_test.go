package web

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/acoshift/grokwork/internal/audit"
	"github.com/acoshift/grokwork/internal/bot"
	"github.com/acoshift/grokwork/internal/clickup"
	"github.com/acoshift/grokwork/internal/config"
	"github.com/acoshift/grokwork/internal/sessionstore"
)

func TestTicketsAPILinearListAndDetail(t *testing.T) {
	srv := workflowServer(t) // its Linear answers ENG-1
	e := sessionstore.Entry{Project: "proj", Label: sessionstore.LabelOpen}
	e.UpsertIssue(sessionstore.TrackedIssue{
		Provider: sessionstore.ProviderLinear, Identifier: "ENG-1", Keyword: sessionstore.IssueKeywordFixes,
	})
	if err := srv.sessions.Set("th-lin-fix", e); err != nil {
		t.Fatal(err)
	}
	c := signInOpen(t, srv)
	c.get("/projects/proj/linear").want(http.StatusOK, "ENG-1", "Lin fixture", "FIXING")
	c.get("/projects/proj/linear/ENG-1").want(http.StatusOK, "detail desc", "FIXING", "th-lin-fix")
}

func TestTicketsAPIClickUpListAndDetail(t *testing.T) {
	srv, cfg, _ := authOnServer(t)
	if err := cfg.SetProjectClickUp("proj", true, "123", "155", "DEV", "cu-key", false); err != nil {
		t.Fatal(err)
	}
	task := map[string]any{
		"id": "abc", "custom_id": "DEV-1", "name": "One", "url": "https://app.clickup.com/t/abc",
		"status": map[string]string{"status": "open"}, "markdown_description": "task text",
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/api/v2/list/155/task", func(w http.ResponseWriter, r *http.Request) {
		if q := r.URL.Query(); q.Get("order_by") != "updated" || q.Get("include_closed") != "true" {
			t.Errorf("query = %v", q)
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"tasks": []any{task}})
	})
	mux.HandleFunc("/api/v2/task/DEV-1", func(w http.ResponseWriter, _ *http.Request) { _ = json.NewEncoder(w).Encode(task) })
	api := httptest.NewServer(mux)
	t.Cleanup(api.Close)
	srv.clickupNew = func(key string) *clickup.Client {
		c := clickup.New(key)
		c.Base, c.HTTP = api.URL, api.Client()
		return c
	}
	c := signIn(t, srv, "member-1", config.WebRoleMember)
	c.get("/projects/proj/clickup").want(http.StatusOK, "DEV-1").wantNot("cu-key")
	c.get("/projects/proj/clickup/DEV-1").want(http.StatusOK, "task text").wantNot("cu-key")
}

// Starting a fix works without an API key: the ticket is bound by its id.
func TestTicketsAPIFix(t *testing.T) {
	for _, tc := range []struct {
		provider, id string
		enable       func(*config.Config) error
		bound        func(sessionstore.TrackedIssue) bool
	}{
		{"linear", "ENG-88", func(c *config.Config) error { return c.SetProjectLinear("proj", true, "ENG", "", false) },
			func(i sessionstore.TrackedIssue) bool { return i.IsLinear() && i.Identifier == "ENG-88" }},
		{"clickup", "DEV-42", func(c *config.Config) error {
			return c.SetProjectClickUp("proj", true, "123", "155", "DEV", "", false)
		}, func(i sessionstore.TrackedIssue) bool { return i.IsClickUp() && i.CustomID == "DEV-42" }},
	} {
		t.Run(tc.provider, func(t *testing.T) {
			srv, cfg, b := fixEnabledServer(t)
			base := "/projects/proj/" + tc.provider
			c := signIn(t, srv, "member-1", config.WebRoleMember)
			c.get(base).want(http.StatusBadRequest)
			c.post(base+"/"+tc.id+"/fix", nil).want(http.StatusBadRequest) // not enabled for the project
			if err := tc.enable(cfg); err != nil {
				t.Fatal(err)
			}
			signIn(t, srv, "viewer-1", config.WebRoleViewer).post(base+"/"+tc.id+"/fix", nil).want(http.StatusForbidden)
			if n := srv.sessions.Count(); n != 0 {
				t.Fatalf("%d sessions after refusals", n)
			}

			got := started(c.post(base+"/"+tc.id+"/fix", nil))
			bot.WaitIdleForTest(b, 5*time.Second)
			if e := mustSession(t, srv, got.SessionID); len(e.Issues) == 0 || !tc.bound(e.Issues[0]) {
				t.Fatalf("issues = %+v", e.Issues)
			}
			lastAuditRow(t, srv, audit.ActionSessionStart, true)

			cfg.WebAuth.Features.StartSessions = false
			c.post(base+"/"+tc.id+"/fix", nil).want(http.StatusNotFound)
		})
	}
}
