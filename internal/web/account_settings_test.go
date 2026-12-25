package web

import (
	"bytes"
	"encoding/json"
	"log"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/acoshift/grokwork/internal/audit"
	"github.com/acoshift/grokwork/internal/config"
)

const settingsPath, cursorKeyPath = "/account/settings", "/account/settings/cursor-key"

func TestCursorKeySaveReplaceClear(t *testing.T) {
	const first, second = "first-SECRET-key", "second-SECRET-key"
	var logs bytes.Buffer
	log.SetOutput(&logs)
	t.Cleanup(func() { log.SetOutput(os.Stderr) })
	f := newAuthFixture(t, nil)
	sid, csrf := f.login(t, "member-1", config.WebRoleMember)
	other, _ := f.login(t, "viewer-1", config.WebRoleViewer)
	keys := f.srv.bot.CursorKeys()
	var seen []*httptest.ResponseRecorder
	do := func(method, path, sid string, form url.Values) *httptest.ResponseRecorder {
		w := f.do(method, path, sid, form)
		seen = append(seen, w)
		return w
	}
	page := func(sid string) string { return do(http.MethodGet, settingsPath, sid, nil).Body.String() }

	if body := page(sid); !strings.Contains(body, "No key set.") || strings.Contains(body, "cursor-key-clear") {
		t.Fatal("fresh page should offer only a save")
	}
	for i, key := range []string{first, second} {
		w := do(http.MethodPost, cursorKeyPath, sid, url.Values{"csrf": {csrf}, "key": {key}})
		if w.Code != http.StatusSeeOther && w.Code != http.StatusFound {
			t.Fatalf("save %d: status=%d", i, w.Code)
		}
		if keys.Key("member-1") != key {
			t.Fatalf("save %d did not store the key", i)
		}
		if ev := lastAudit(t, f, audit.ActionCursorKeySet); !ev.OK || ev.Detail["replaced"] != (i == 1) {
			t.Fatalf("audit=%+v", ev)
		}
	}
	if body := page(sid); !strings.Contains(body, "A key is set") || !strings.Contains(body, "cursor-key-clear") {
		t.Fatal("page does not say a key is set")
	}
	if body := page(other); !strings.Contains(body, "No key set.") {
		t.Fatal("another account sees a key")
	}

	// A refused value keeps the old key and is not echoed.
	w := do(http.MethodPost, cursorKeyPath, sid, url.Values{"csrf": {csrf}, "key": {"bad SECRET value"}})
	if redirectErr(t, w) == "" || keys.Key("member-1") != second {
		t.Fatal("bad key accepted")
	}
	do(http.MethodGet, w.Header().Get("Location"), sid, nil)

	// The signed-in JSON surfaces.
	enableUserMCP(t, f.cfg)
	f.cfg.GrokBuildHook = &config.GrokBuildHookConfig{Enabled: true, UserIDs: []string{"member-1"}}
	tok := createLoginToken(t, f.srv.Handler(), sid, csrf, "")
	who := mcpRPC(t, f.srv, tok, "tools/call", map[string]any{"name": "whoami", "arguments": map[string]any{}})
	list := mcpRPC(t, f.srv, tok, "tools/list", nil)
	seen = append(seen, who, list)
	if !strings.Contains(list.Body.String(), `"session_wake"`) {
		t.Fatal("own key and no host key: session_wake should be offered")
	}

	do(http.MethodPost, cursorKeyPath+"/clear", sid, url.Values{"csrf": {csrf}})
	if _, ok := keys.SavedAt("member-1"); ok || !strings.Contains(page(sid), "No key set.") {
		t.Fatal("key not cleared")
	}
	t.Setenv("GROK_WORK_CURSOR_API_KEY", "")
	if strings.Contains(mcpRPC(t, f.srv, tok, "tools/list", nil).Body.String(), `"session_wake"`) {
		t.Fatal("no key at all: session_wake should be gone")
	}

	evs, err := f.srv.audit.ReadDay(time.Now())
	if err != nil {
		t.Fatal(err)
	}
	rows, _ := json.Marshal(evs)
	all := logs.String() + string(rows)
	for _, w := range seen {
		all += w.Body.String()
		for _, vs := range w.Header() {
			all += strings.Join(vs, "\n")
		}
	}
	if strings.Contains(all, "SECRET") {
		t.Fatal("key bytes leaked into a response, a log, or the audit trail")
	}
}

func TestCursorKeyNeedsSessionAndCSRF(t *testing.T) {
	f := newAuthFixture(t, nil)
	sid, _ := f.login(t, "member-1", config.WebRoleMember)
	for _, path := range []string{cursorKeyPath, cursorKeyPath + "/clear"} {
		if w := f.do(http.MethodPost, path, sid, url.Values{"key": {"k"}}); w.Code != http.StatusForbidden {
			t.Fatalf("%s without csrf: %d", path, w.Code)
		}
		if w := postAuthedForm(t, f.srv.Handler(), http.MethodPost, path, "", url.Values{"key": {"k"}}); w.Code == http.StatusOK {
			t.Fatalf("%s signed out: %d", path, w.Code)
		}
	}
	if _, ok := f.srv.bot.CursorKeys().SavedAt("member-1"); ok {
		t.Fatal("a refused request saved a key")
	}
}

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
