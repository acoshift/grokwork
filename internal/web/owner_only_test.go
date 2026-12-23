package web

import (
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/acoshift/grokwork/internal/config"
	"github.com/acoshift/grokwork/internal/history"
	"github.com/acoshift/grokwork/internal/sessionstore"
)

const privateText = "is the retry bug my fault"

// seedPrivateUnit stores a PR ask owned by member-1 with one priced turn.
func seedPrivateUnit(t *testing.T, srv *Server, id string) {
	t.Helper()
	if err := srv.sessions.Set(id, sessionstore.Entry{
		Project: "proj", SessionKind: sessionstore.SessionKindPRAsk, AskPRKey: "acme/app#9",
		OwnerID: "member-1", Goal: "Ask acme/app#9",
	}); err != nil {
		t.Fatal(err)
	}
	if err := srv.history.Append(id, history.Turn{
		At: time.Now().UTC().Format(time.RFC3339), Project: "proj", UserID: "member-1", User: "M",
		Prompt: privateText, Response: "no", Status: "done",
		Usage: &history.Usage{InputTokens: 10, OutputTokens: 5},
	}); err != nil {
		t.Fatal(err)
	}
}

// ACL on the project is not enough for a private unit: a teammate on the same
// project and a web admin are both refused, on the browser routes and on the
// signed-in-user tools alike.
func TestPrivateUnitOpensOnlyForItsOwner(t *testing.T) {
	f := newAuthFixture(t, nil)
	enableUserMCP(t, f.cfg)
	seedPrivateUnit(t, f.srv, "w_private")
	if err := f.srv.sessions.Set("w_shared", sessionstore.Entry{Project: "proj", OwnerID: "member-1"}); err != nil {
		t.Fatal(err)
	}

	for _, tt := range []struct {
		actor string
		role  config.WebRole
		open  bool
	}{
		{"member-1", config.WebRoleMember, true},
		{"allow-user", config.WebRoleMember, false},
		{"admin-1", config.WebRoleAdmin, false},
	} {
		t.Run(tt.actor, func(t *testing.T) {
			sid, _, err := f.srv.LoginAs(tt.actor, tt.actor, tt.role)
			if err != nil {
				t.Fatal(err)
			}
			for _, path := range []string{"/history/w_private", "/partials/history/turns/w_private", "/sessions/w_private/diff?project=proj", "/partials/sessions/w_private?project=proj"} {
				req := httptest.NewRequest(http.MethodGet, path, nil)
				req.AddCookie(sessCookie(sid))
				w := httptest.NewRecorder()
				f.srv.Handler().ServeHTTP(w, req)
				if refused := w.Code == http.StatusForbidden; refused == tt.open {
					t.Errorf("GET %s status=%d, want open=%v", path, w.Code, tt.open)
				}
				if !tt.open && strings.Contains(w.Body.String(), privateText) {
					t.Errorf("GET %s leaked the conversation", path)
				}
			}
			p := userMCPPrincipal{ActorID: tt.actor, Role: tt.role}
			if _, _, err := f.srv.userMCPLoadVisibleSession(p, "w_private"); (err == nil) != tt.open {
				t.Errorf("session_get err=%v, want open=%v", err, tt.open)
			}
			if _, _, err := f.srv.userMCPLoadVisibleSession(p, "w_shared"); err != nil {
				t.Errorf("shared session refused: %v", err)
			}

			spend := getPageBody(t, f.srv, sid, "/projects/proj/spend")
			if strings.Contains(spend, privateText) != tt.open {
				t.Errorf("spend row shows the prompt=%v, want %v", !tt.open, tt.open)
			}
			if !strings.Contains(spend, "w_private") {
				t.Error("the project's bill must still include the private unit")
			}
		})
	}
}

// With web auth off everyone is the same anonymous viewer, so an ask filed with
// no owner id has to stay readable.
func TestPrivateUnitAuthOffStaysReadable(t *testing.T) {
	srv, _, _ := testServer(t)
	if err := srv.sessions.Set("w_anon", sessionstore.Entry{
		Project: "proj", SessionKind: sessionstore.SessionKindPRAsk, AskPRKey: "acme/app#9",
	}); err != nil {
		t.Fatal(err)
	}
	if !srv.threadReadableBy("w_anon", "") {
		t.Fatal("auth-off viewer lost their own ask")
	}
}

func TestUserMCPSessionsListFilters(t *testing.T) {
	f := newAuthFixture(t, nil)
	enableUserMCP(t, f.cfg)
	secret := mintMemberLoginToken(t, f.srv)
	seedPrivateUnit(t, f.srv, "w_private")
	for id, e := range map[string]sessionstore.Entry{
		"t1": {Project: "proj", OwnerID: "member-1", Goal: "Fix the login retry", Label: sessionstore.LabelOpen},
		"t2": {Project: "proj", OwnerID: "allow-user", Goal: "Fix the upload retry", Label: sessionstore.LabelBlocked},
		"t3": {Project: "proj", OwnerID: "member-1", Goal: "Rename a flag", Label: sessionstore.LabelBlocked},
	} {
		if err := f.srv.sessions.Set(id, e); err != nil {
			t.Fatal(err)
		}
	}
	list := func(args map[string]any) (ids []string, total float64) {
		t.Helper()
		out, isErr, w := mcpTool(t, f.srv, secret, "sessions_list", args)
		if isErr || w.Code != http.StatusOK {
			t.Fatalf("args=%v out=%v body=%s", args, out, w.Body.String())
		}
		for _, row := range out["sessions"].([]any) {
			ids = append(ids, row.(map[string]any)["sessionId"].(string))
		}
		slices.Sort(ids)
		return ids, out["total"].(float64)
	}
	for _, tt := range []struct {
		name string
		args map[string]any
		want []string
	}{
		{"no arguments lists every shared session", nil, []string{"t1", "t2", "t3"}},
		{"mine", map[string]any{"mine": true}, []string{"t1", "t3"}},
		{"label", map[string]any{"state": "blocked"}, []string{"t2", "t3"}},
		{"text", map[string]any{"q": "RETRY"}, []string{"t1", "t2"}},
		{"combined", map[string]any{"mine": true, "state": "blocked", "q": "flag", "project": "proj"}, []string{"t3"}},
		{"nothing running", map[string]any{"state": "running"}, nil},
	} {
		t.Run(tt.name, func(t *testing.T) {
			got, total := list(tt.args)
			if !slices.Equal(got, tt.want) || int(total) != len(tt.want) {
				t.Fatalf("got %v total=%v, want %v", got, total, tt.want)
			}
		})
	}
	if got, total := list(map[string]any{"limit": 2}); len(got) != 2 || total != 3 {
		t.Fatalf("limit 2: got %v total=%v, want 2 rows of 3", got, total)
	}
	if out, isErr, _ := mcpTool(t, f.srv, secret, "sessions_list", map[string]any{"state": "in-flight"}); !isErr {
		t.Fatalf("unknown state must be an error, got %v", out)
	}
}
