package web

import (
	"testing"

	"github.com/acoshift/grokwork/internal/config"
)

// Linking makes two logins one account, so a key saved under the linked login
// has to follow, or it would silently stop being used.
func TestLinkMovesCursorKey(t *testing.T) {
	f := newAuthFixture(t, withProviders(true, false))
	linkFixture(t, f, nil)
	sid, _ := f.login(t, "member-1", config.WebRoleMember)
	keys := f.srv.bot.CursorKeys()
	if _, err := keys.Set("google:sub-1", "k"); err != nil {
		t.Fatal(err)
	}
	if msg := redirectErr(t, linkVia(t, f, config.ActorKindGoogle, "g-admin", sid)); msg != "" {
		t.Fatal(msg)
	}
	if keys.Key("member-1") != "k" || keys.Key("google:sub-1") != "" {
		t.Fatal("key did not move to the account")
	}
}
