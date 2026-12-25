package web

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/acoshift/grokwork/internal/audit"
)

func TestLoginFailWritesAudit(t *testing.T) {
	srv, _, _ := authOnServer(t)
	h := srv.Handler()
	req := httptest.NewRequest(http.MethodGet, "/auth/discord", nil)
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	var stateCookie *http.Cookie
	for _, c := range w.Result().Cookies() {
		if c.Name == oauthStateCookie {
			stateCookie = c
		}
	}
	state := strings.SplitN(stateCookie.Value, "|", 2)[0]
	req = httptest.NewRequest(http.MethodGet, "/auth/discord/callback?code=code-deny&state="+state, nil)
	req.AddCookie(stateCookie)
	w = httptest.NewRecorder()
	h.ServeHTTP(w, req)

	evs, err := srv.audit.ReadDay(time.Now())
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, ev := range evs {
		if ev.Action == audit.ActionLoginFail && ev.Actor == "stranger" && !ev.OK {
			found = true
		}
	}
	if !found {
		t.Fatalf("missing login.fail: %+v", evs)
	}
}
