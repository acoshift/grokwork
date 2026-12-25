package web

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/acoshift/grokwork/internal/audit"
	"github.com/acoshift/grokwork/internal/bot"
	"github.com/acoshift/grokwork/internal/config"
	"github.com/acoshift/grokwork/internal/errsrc/deploys"
	"github.com/acoshift/grokwork/internal/errsrc/gcperr"
	sentrycli "github.com/acoshift/grokwork/internal/errsrc/sentry"
)

const errorStack = "panic: STACK-SHOULD-NOT-AUDIT"

// errorProvider is a deploys.app that knows one error, iss1.
type errorProvider struct {
	hits    int
	updates []deploys.UpdateReq
}

func newErrorProvider(t *testing.T, srv *Server, project string) *errorProvider {
	t.Helper()
	if err := srv.cfg.SetProjectErrorsDeploys(project, true, "acme", "loc", "api", "tok", false); err != nil {
		t.Fatal(err)
	}
	p := &errorProvider{}
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p.hits++
		body, _ := io.ReadAll(r.Body)
		issue := map[string]any{
			"id": "iss1", "deployment": "api", "location": "loc", "title": "nil map",
			"status": "open", "count": 4, "sampleMessage": errorStack,
		}
		result := map[string]any{}
		switch strings.TrimPrefix(r.URL.Path, "/") {
		case "error.list":
			result["issues"] = []any{issue}
		case "error.get":
			var req deploys.GetReq
			_ = json.Unmarshal(body, &req)
			if req.ID != "iss1" {
				_ = json.NewEncoder(w).Encode(map[string]any{"ok": false, "error": "not found"})
				return
			}
			result["issue"] = issue
		case "error.update":
			var req deploys.UpdateReq
			_ = json.Unmarshal(body, &req)
			p.updates = append(p.updates, req)
		default:
			http.NotFound(w, r)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "result": result})
	}))
	t.Cleanup(api.Close)
	srv.deploysNew = func(opts deploys.Options) *deploys.Client {
		c := deploys.New(opts)
		c.Endpoint = api.URL
		c.HTTP = api.Client()
		return c
	}
	return p
}

var (
	errorLocator = map[string]any{"location": "loc", "name": "api"}
	errorIss1    = "/projects/proj/errors/deploys/iss1"
)

func TestErrorsAPIListAndDetail(t *testing.T) {
	srv, _, _ := authOnServer(t)
	p := newErrorProvider(t, srv, "proj")
	c := signIn(t, srv, "member-1", config.WebRoleMember)
	c.get("/projects/proj/errors?src=deploys").want(http.StatusOK, "nil map", `"location":"loc"`)
	c.get(errorIss1+"?location=loc&name=api").want(http.StatusOK, errorStack)

	c.get("/projects/proj/errors/deploys/no-such?location=loc&name=api").want(http.StatusNotFound)
	c.get("/projects/proj/errors/sentry/x").want(http.StatusBadRequest, errUserMCPErrorsDisabled.Error())
	c.get("/projects/proj/errors/nonsense/x").want(http.StatusBadRequest, errUserMCPErrorsDisabled.Error())

	// The project's own deployment is never filled in for a missing locator.
	p.hits = 0
	c.get(errorIss1).want(http.StatusBadRequest, "location")
	if p.hits != 0 {
		t.Fatalf("a missing locator reached the provider %d times", p.hits)
	}
}

func TestErrorsAPIListSaysWhyItCannotLoad(t *testing.T) {
	srv, cfg, _ := authOnServer(t)
	c := signIn(t, srv, "member-1", config.WebRoleMember)
	if err := cfg.SetProjectErrorsDeploys("proj", true, "acme", "loc", "api", "", false); err != nil {
		t.Fatal(err)
	}
	c.get("/projects/proj/errors?src=deploys").want(http.StatusBadRequest, "token")
}

func TestErrorsAPIHiddenProject(t *testing.T) {
	srv := twoProjectAuthServer(t)
	srv.cfg.WebAuth.Features.StartSessions = true
	p := newErrorProvider(t, srv, "secret")
	c := signIn(t, srv, "member-1", config.WebRoleMember)
	before := srv.sessions.Count()
	for _, project := range []string{"secret", "nope"} {
		base := "/projects/" + project + "/errors"
		c.get(base).want(http.StatusNotFound)
		c.get(base + "/deploys/iss1?location=loc&name=api").want(http.StatusNotFound)
		for _, act := range []string{"/investigate", "/fix", "/resolve"} {
			c.post(base+"/deploys/iss1"+act, errorLocator).want(http.StatusNotFound)
		}
		if ev := lastAuditRow(t, srv, audit.ActionErrorResolve, false); ev.Actor != "member-1" || ev.Detail["project"] != project {
			t.Fatalf("resolve refusal audit = %+v", ev)
		}
	}
	if p.hits != 0 || srv.sessions.Count() != before {
		t.Fatalf("hits=%d sessions=%d", p.hits, srv.sessions.Count())
	}
}

func TestErrorsAPIInvestigatorMayOnlyInvestigate(t *testing.T) {
	srv, cfg, _ := fixEnabledServer(t)
	p := newErrorProvider(t, srv, "proj")
	setCapability(t, cfg, "proj", "member-1", "investigator")
	bot.SetThreadAPIForTest(srv.bot, &bot.FakeThreadAPI{NextTh: "th-err-1", NextMsg: "m1"})
	c := signIn(t, srv, "member-1", config.WebRoleMember)
	c.get(errorIss1+"?location=loc&name=api").want(http.StatusOK, "Ask a builder").wantNot("Pick Claude")

	c.post(errorIss1+"/fix", errorLocator).want(http.StatusBadRequest, "not allowed")
	p.hits = 0
	c.post(errorIss1+"/resolve", errorLocator).want(http.StatusBadRequest, errorCannotResolve)
	if ev := lastAuditRow(t, srv, audit.ActionErrorResolve, false); ev.Actor != "member-1" {
		t.Fatalf("audit = %+v", ev)
	}
	if p.hits != 0 {
		t.Fatalf("a refused resolve reached the provider %d times", p.hits)
	}
	c.post(errorIss1+"/investigate", errorLocator).want(http.StatusOK, "sessionId")
	bot.WaitIdleForTest(srv.bot, 5*time.Second)

	c.post("/projects/proj/errors/sentry/x/investigate", nil).want(http.StatusBadRequest, errUserMCPErrorsDisabled.Error())
	c.post(errorIss1+"/investigate", nil).want(http.StatusBadRequest, "location")
}

func TestErrorsAPIResolve(t *testing.T) {
	srv, cfg, _ := authOnServer(t)
	p := newErrorProvider(t, srv, "proj")
	c := signIn(t, srv, "member-1", config.WebRoleMember)

	c.post(errorIss1+"/resolve", errorLocator).want(http.StatusNotFound) // startSessions is off
	cfg.WebAuth.Features.StartSessions = true

	c.post(errorIss1+"/resolve", map[string]any{"status": "resolved"}).want(http.StatusBadRequest, "location")
	c.post("/projects/proj/errors/sentry/x/resolve", nil).want(http.StatusBadRequest, errUserMCPErrorsDisabled.Error())
	if ev := lastAuditRow(t, srv, audit.ActionErrorResolve, false); ev.Detail["provider"] != "sentry" || ev.Detail["errorId"] != "x" {
		t.Fatalf("disabled source audit = %+v", ev)
	}
	if p.hits != 0 {
		t.Fatalf("a refused resolve reached the provider %d times", p.hits)
	}

	c.post(errorIss1+"/resolve", map[string]any{"location": "loc", "name": "api", "status": "resolved"}).want(http.StatusOK)
	if len(p.updates) != 1 {
		t.Fatalf("updates = %+v", p.updates)
	}
	if u := p.updates[0]; u.Project != "acme" || u.ID != "iss1" || u.Status != "resolved" || u.Location != "loc" || u.Name != "api" {
		t.Fatalf("update = %+v", u)
	}
	ev := lastAuditRow(t, srv, audit.ActionErrorResolve, true)
	if ev.Actor != "member-1" || strings.Contains(fmtAudit(ev.Detail), "STACK") {
		t.Fatalf("audit = %+v", ev)
	}
}

func TestErrorsAPIResolveNeedsWebAuth(t *testing.T) {
	srv, _, _ := testServer(t)
	p := newErrorProvider(t, srv, "proj")
	signInOpen(t, srv).post(errorIss1+"/resolve", errorLocator).want(http.StatusNotFound)
	if len(p.updates) != 0 {
		t.Fatalf("updates = %+v", p.updates)
	}
}

// The org token can read every Sentry project; ours may only change its own.
func TestErrorsAPIResolveSentryOtherProject(t *testing.T) {
	srv, cfg, _ := authOnServer(t)
	cfg.WebAuth.Features.StartSessions = true
	if err := cfg.SetProjectErrorsSentry("proj", true, "acme", "web", "tok", "", false); err != nil {
		t.Fatal(err)
	}
	slug, puts := "other", 0
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPut:
			puts++
			io.WriteString(w, `{}`)
		case strings.Contains(r.URL.Path, "/events/latest"):
			io.WriteString(w, `{"dateCreated":"2026-08-01T00:00:00Z","entries":[]}`)
		default:
			io.WriteString(w, `{"id":"9","shortId":"APP-1A","title":"boom","count":"1","project":{"slug":"`+slug+`"}}`)
		}
	}))
	t.Cleanup(api.Close)
	srv.sentryNew = func(token, org, project, _ string) *sentrycli.Client {
		c := sentrycli.New(token, org, project, "https://sentry.test")
		c.HTTP = &http.Client{Transport: sentryRewrite{base: api.URL}}
		return c
	}
	c := signIn(t, srv, "member-1", config.WebRoleMember)
	c.post("/projects/proj/errors/sentry/9/resolve", nil).want(http.StatusNotFound)
	if puts != 0 {
		t.Fatalf("changed another Sentry project's issue")
	}
	slug = "web"
	c.post("/projects/proj/errors/sentry/9/resolve", nil).want(http.StatusOK)
	if puts != 1 {
		t.Fatalf("puts = %d", puts)
	}
}

func TestErrorsAPIGCPStatus(t *testing.T) {
	srv, cfg, _ := authOnServer(t)
	if err := cfg.SetProjectErrorsGCP("proj", true, "acme", "", "", ""); err != nil {
		t.Fatal(err)
	}
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/groupStats") {
			io.WriteString(w, `{"errorGroupStats":[{"group":{"groupId":"g1","resolutionStatus":"RESOLVED"},"count":"1","representative":{"message":"boom"}}]}`)
			return
		}
		io.WriteString(w, `{"errorEvents":[]}`)
	}))
	t.Cleanup(api.Close)
	srv.gcpNew = func(string) *gcperr.Client {
		return &gcperr.Client{ProjectID: "acme", Tokens: staticGCPTok("t"), HTTP: api.Client(), Endpoint: api.URL}
	}
	signIn(t, srv, "member-1", config.WebRoleMember).
		get("/projects/proj/errors/gcp/g1").want(http.StatusOK, `"status":"resolved"`)
}
