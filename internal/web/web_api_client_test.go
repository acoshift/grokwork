package web

import (
	"context"
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/acoshift/grokwork/internal/audit"
	"github.com/acoshift/grokwork/internal/config"
)

// webAPIClient calls the web app's JSON API as one person.
type webAPIClient struct {
	srv       *Server
	actor     string
	sid, csrf string
}

type webAPIReply struct {
	code int
	raw  string
	body map[string]any
}

func webAPIAs(t *testing.T, srv *Server, actor string, role config.WebRole) webAPIClient {
	t.Helper()
	sid, csrf := webAPISession(t, srv, actor, role)
	return webAPIClient{srv: srv, actor: actor, sid: sid, csrf: csrf}
}

// webAPIOpen is the caller on a server without web auth.
func webAPIOpen(srv *Server) webAPIClient {
	return webAPIClient{srv: srv, csrf: webAPIOpenCSRF}
}

func (c webAPIClient) do(t *testing.T, method, path string, body any) webAPIReply {
	t.Helper()
	var payload string
	csrf := ""
	if method != http.MethodGet {
		csrf = c.csrf
		raw, err := json.Marshal(body)
		if err != nil {
			t.Fatal(err)
		}
		payload = string(raw)
	}
	w := webAPIReq(t, c.srv, method, path, c.sid, csrf, payload)
	out := webAPIReply{code: w.Code, raw: w.Body.String()}
	_ = json.Unmarshal(w.Body.Bytes(), &out.body)
	return out
}

func (c webAPIClient) get(t *testing.T, path string) webAPIReply {
	t.Helper()
	return c.do(t, http.MethodGet, path, nil)
}

func (c webAPIClient) post(t *testing.T, path string, body map[string]any) webAPIReply {
	t.Helper()
	if body == nil {
		body = map[string]any{}
	}
	return c.do(t, http.MethodPost, path, body)
}

func (r webAPIReply) want(t *testing.T, code int) webAPIReply {
	t.Helper()
	if r.code != code {
		t.Fatalf("status=%d want %d body=%s", r.code, code, r.raw)
	}
	return r
}

// refused checks for a refusal whose message holds text.
func (r webAPIReply) refused(t *testing.T, code int, text string) {
	t.Helper()
	r.want(t, code)
	e, _ := r.body["error"].(map[string]any)
	if msg, _ := e["message"].(string); !strings.Contains(msg, text) {
		t.Fatalf("message=%q want %q", msg, text)
	}
}

func (r webAPIReply) str(key string) string {
	s, _ := r.body[key].(string)
	return s
}

func (r webAPIReply) rows(key string) []map[string]any {
	return jsonRows(r.body[key])
}

func jsonRows(v any) []map[string]any {
	list, _ := v.([]any)
	out := make([]map[string]any, 0, len(list))
	for _, x := range list {
		if m, ok := x.(map[string]any); ok {
			out = append(out, m)
		}
	}
	return out
}

// jsonStrings reads one string field of every row, sorted.
func jsonStrings(rows []map[string]any, key string) []string {
	out := make([]string, 0, len(rows))
	for _, r := range rows {
		s, _ := r[key].(string)
		out = append(out, s)
	}
	slices.Sort(out)
	return out
}

// wantAuditRow returns the newest row of action with this outcome and actor.
// assertAuditAction accepts any row that names the action; this does not.
func wantAuditRow(t *testing.T, c webAPIClient, action string, ok bool) audit.Event {
	t.Helper()
	evs, err := c.srv.audit.ReadDay(time.Now())
	if err != nil {
		t.Fatal(err)
	}
	for _, ev := range slices.Backward(evs) {
		if ev.Action == action && ev.OK == ok && (c.actor == "" || ev.Actor == c.actor) {
			return ev
		}
	}
	t.Fatalf("no %s row with ok=%v for %q in %+v", action, ok, c.actor, evs)
	return audit.Event{}
}

// stubGH records the gh and git calls that pass through the server's runner.
func stubGH(srv *Server) (*sync.Mutex, *[]string) {
	mu, calls := &sync.Mutex{}, &[]string{}
	srv.ghRunner = func(_ context.Context, _, name string, args ...string) ([]byte, error) {
		mu.Lock()
		defer mu.Unlock()
		*calls = append(*calls, name+" "+strings.Join(args, " "))
		return []byte("{}"), nil
	}
	return mu, calls
}
