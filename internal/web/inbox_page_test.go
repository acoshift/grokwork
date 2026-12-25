package web

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/acoshift/grokwork/internal/config"
	"github.com/acoshift/grokwork/internal/inbox"
)

func TestFpInboxIsolatedPerActor(t *testing.T) {
	srv := twoProjectAuthServer(t)
	if err := srv.bot.QueueInbox("member-1", inbox.KindRunDone, "m", "", "", "", ""); err != nil {
		t.Fatal(err)
	}
	sidA, _, err := srv.LoginAs("member-1", "M", config.WebRoleMember)
	if err != nil {
		t.Fatal(err)
	}
	sidB, _, err := srv.LoginAs("admin-1", "A", config.WebRoleAdmin)
	if err != nil {
		t.Fatal(err)
	}
	reqA := httptest.NewRequest(http.MethodGet, "/events", nil)
	reqA.AddCookie(&http.Cookie{Name: sessionCookieName, Value: sidA})
	reqB := httptest.NewRequest(http.MethodGet, "/events", nil)
	reqB.AddCookie(&http.Cookie{Name: sessionCookieName, Value: sidB})
	a := srv.fpInbox(reqA)
	b := srv.fpInbox(reqB)
	if a == "" || b == "" {
		t.Fatalf("empty fp a=%q b=%q", a, b)
	}
	if a == b {
		t.Fatal("two actors with different feeds must not share an inbox rev")
	}
}
