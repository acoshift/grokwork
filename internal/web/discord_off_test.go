package web

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/acoshift/grokwork/internal/config"
)

func TestPagesKnowWhetherThereIsADiscordBot(t *testing.T) {
	for _, token := range []string{"", "tok"} {
		f := newAuthFixture(t, func(c *config.Config) { c.DiscordToken = token })
		sid, _ := webAPISession(t, f.srv, "admin-1", config.WebRoleAdmin)
		for _, path := range []string{"/whoami", "/config"} {
			w := webAPIReq(t, f.srv, http.MethodGet, path, sid, "", "")
			var out struct {
				DiscordEnabled *bool `json:"discordEnabled"`
			}
			if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
				t.Fatal(err)
			}
			if out.DiscordEnabled == nil || *out.DiscordEnabled != (token != "") {
				t.Errorf("token %q: %s does not say it right", token, path)
			}
		}
	}
}

// The client id for login with Discord is read from the bot token when it is not set.
func TestDiscordLoginButtonWithoutABot(t *testing.T) {
	for _, tc := range []struct {
		clientID string
		want     bool
	}{{"", false}, {"424242424242424242", true}} {
		f := newAuthFixture(t, func(c *config.Config) {
			withProviders(false, true)(c)
			c.DiscordToken, c.DiscordClientID = "", tc.clientID
		})
		get := func(path string) *httptest.ResponseRecorder {
			w := httptest.NewRecorder()
			f.srv.Handler().ServeHTTP(w, httptest.NewRequest(http.MethodGet, path, nil))
			return w
		}
		page := get("/login").Body.String()
		if got := strings.Contains(page, `id="login-discord"`); got != tc.want {
			t.Errorf("client id %q: button=%v", tc.clientID, got)
		}
		if !strings.Contains(page, `id="login-github"`) {
			t.Error("the GitHub button is missing")
		}
		if got := strings.Contains(get("/auth/discord").Header().Get("Location"), "discord.com"); got != tc.want {
			t.Errorf("client id %q: the route goes to Discord=%v", tc.clientID, got)
		}
	}
}
