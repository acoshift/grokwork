package web

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/acoshift/grokwork/internal/audit"
	"github.com/acoshift/grokwork/internal/config"
)

// webClient calls /api/web/v1 the way the web app does: a session cookie, and
// the CSRF header on writes.
type webClient struct {
	t         *testing.T
	srv       *Server
	sid, csrf string
}

func signIn(t *testing.T, srv *Server, actor string, role config.WebRole) webClient {
	t.Helper()
	sid, csrf := webAPISession(t, srv, actor, role)
	return webClient{t: t, srv: srv, sid: sid, csrf: csrf}
}

// signInOpen is the client of a server that has web auth off.
func signInOpen(t *testing.T, srv *Server) webClient {
	return webClient{t: t, srv: srv, csrf: webAPIOpenCSRF}
}

type webReply struct {
	t    *testing.T
	call string
	Code int
	Body string
}

func (c webClient) get(path string) webReply {
	c.t.Helper()
	w := webAPIReq(c.t, c.srv, http.MethodGet, path, c.sid, "", "")
	return webReply{c.t, "GET " + path, w.Code, w.Body.String()}
}

func (c webClient) post(path string, args map[string]any) webReply {
	c.t.Helper()
	if args == nil {
		args = map[string]any{}
	}
	body, err := json.Marshal(args)
	if err != nil {
		c.t.Fatal(err)
	}
	w := webAPIReq(c.t, c.srv, http.MethodPost, path, c.sid, c.csrf, string(body))
	return webReply{c.t, "POST " + path, w.Code, w.Body.String()}
}

// want checks the status, and that the body holds every given text.
func (r webReply) want(code int, texts ...string) webReply {
	r.t.Helper()
	if r.Code != code {
		r.t.Fatalf("%s: status=%d want %d body=%s", r.call, r.Code, code, r.Body)
	}
	for _, s := range texts {
		if !strings.Contains(r.Body, s) {
			r.t.Fatalf("%s: body has no %q: %s", r.call, s, r.Body)
		}
	}
	return r
}

func (r webReply) wantNot(texts ...string) webReply {
	r.t.Helper()
	for _, s := range texts {
		if strings.Contains(r.Body, s) {
			r.t.Fatalf("%s: body must not hold %q: %s", r.call, s, r.Body)
		}
	}
	return r
}

func (r webReply) json(out any) {
	r.t.Helper()
	if err := json.Unmarshal([]byte(r.Body), out); err != nil {
		r.t.Fatalf("%s: %v in %s", r.call, err, r.Body)
	}
}

func auditRows(t *testing.T, srv *Server, action string) []audit.Event {
	t.Helper()
	evs, err := srv.audit.ReadDay(time.Now())
	if err != nil {
		t.Fatal(err)
	}
	var rows []audit.Event
	for _, ev := range evs {
		if ev.Action == action {
			rows = append(rows, ev)
		}
	}
	return rows
}

// lastAuditRow returns the newest row of an action, and fails unless its
// outcome is ok.
func lastAuditRow(t *testing.T, srv *Server, action string, ok bool) audit.Event {
	t.Helper()
	rows := auditRows(t, srv, action)
	if len(rows) == 0 {
		t.Fatalf("no %s audit row", action)
	}
	ev := rows[len(rows)-1]
	if ev.OK != ok {
		t.Fatalf("%s audit ok=%v want %v: %+v", action, ev.OK, ok, ev)
	}
	return ev
}

// setCapability maps a person to a capability template in one project.
func setCapability(t *testing.T, cfg *config.Config, project, actor, template string) {
	t.Helper()
	if err := cfg.SetProjectCapabilityByUser(project, actor, template); err != nil {
		t.Fatal(err)
	}
}
