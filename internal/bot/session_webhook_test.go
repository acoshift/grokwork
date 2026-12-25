package bot

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"

	"github.com/acoshift/grokwork/internal/config"
	"github.com/acoshift/grokwork/internal/sessionstore"
)

type hookCall struct{ body, ts, sig string }

func TestSessionWebhook(t *testing.T) {
	const path = "/in?token=URL-SECRET"
	for _, tc := range []struct {
		name    string
		answers []int // before the 200s
		before  func(b *Bot, id string)
		calls   int
		quiet   bool // the receiver sees nothing it accepts
	}{
		{name: "sent", calls: 1},
		{name: "retried", answers: []int{500, 429}, calls: 3},
		{name: "refused", answers: []int{400}, calls: 1, quiet: true},
		{name: "redirect", answers: []int{302}, calls: 1, quiet: true},
		{name: "cleared", quiet: true, before: func(b *Bot, id string) { _, _, _ = b.SetSessionWebhook(id, "", alice.ID) }},
		{name: "host off the list", quiet: true, before: func(b *Bot, _ string) { b.cfg.SessionWebhook.AllowedHosts = []string{"other.example"} }},
		{name: "access lost", quiet: true, before: func(b *Bot, _ string) {
			if err := b.cfg.RemoveProjectAllowedUser("app", alice.ID); err != nil {
				t.Error(err)
			}
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b, _, hold := wakeBot(t, claudeSays("Done "+secretText))
			var mu sync.Mutex
			var got []hookCall
			answers := tc.answers
			srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				raw, _ := io.ReadAll(r.Body)
				mu.Lock()
				defer mu.Unlock()
				if r.Method != http.MethodPost || r.URL.RequestURI() != path {
					t.Errorf("%s %s", r.Method, r.URL)
				}
				got = append(got, hookCall{string(raw), r.Header.Get(webhookTimestampHeader), r.Header.Get(webhookSignatureHeader)})
				if n := len(got); n <= len(answers) {
					w.Header().Set("Location", "/elsewhere")
					w.WriteHeader(answers[n-1])
				}
			}))
			t.Cleanup(srv.Close)
			b.webhookTransport = srv.Client().Transport
			b.cfg.SessionWebhook = &config.SessionWebhookConfig{Enabled: true, AllowedHosts: []string{strings.TrimPrefix(srv.URL, "https://")}}
			res, err := b.StartWebTask(StartWebTaskOpts{Project: "app", Prompt: "Fix login " + secretText, Actor: alice})
			if err != nil {
				t.Fatal(err)
			}
			id := res.ThreadID
			secret, idle, err := b.SetSessionWebhook(id, srv.URL+path, alice.ID)
			if err != nil || idle || secret == "" {
				t.Fatalf("set: %q %v %v", secret, idle, err)
			}
			if tc.before != nil {
				tc.before(b, id)
			}
			_ = os.Remove(hold)
			waitWakes(t, b, id)

			if len(got) != tc.calls {
				t.Fatalf("calls = %d want %d", len(got), tc.calls)
			}
			ids := map[string]bool{}
			for _, c := range got {
				if c.sig != "sha256="+signWebhook(secret, c.ts, []byte(c.body)) {
					t.Error("bad signature")
				}
				var ev webhookEvent
				if err := json.Unmarshal([]byte(c.body), &ev); err != nil {
					t.Fatal(err)
				}
				ids[ev.ID] = true
				if ev.Event != "session.idle" || ev.SessionID != id || ev.Project != "app" || ev.Result != "completed" || ev.URL != b.sessionWebURL(id) {
					t.Errorf("event = %+v", ev)
				}
				if strings.Contains(c.body, secretText) {
					t.Error("the body holds session content")
				}
			}
			if len(ids) > 1 {
				t.Error("attempts have different ids")
			}
			// The run rewrote the session: the webhook must survive that.
			if e, _ := b.sessions.Get(id); tc.name == "sent" && (e.WebhookURL != srv.URL+path || e.WebhookSecret != secret) {
				t.Errorf("lost after the run: %+v", e)
			}
		})
	}
}

func TestSetSessionWebhookRefusals(t *testing.T) {
	b, _ := testFixBot(t)
	if err := b.sessions.Set("w_a", sessionstore.Entry{Project: "app"}); err != nil {
		t.Fatal(err)
	}
	b.cfg.SessionWebhook = &config.SessionWebhookConfig{Enabled: true, AllowedHosts: []string{"ok.example"}}
	if _, _, err := b.SetSessionWebhook("w_a", "https://169.254.169.254/latest", "1"); err == nil {
		t.Error("accepted a host that is not listed")
	}
	if _, _, err := b.SetSessionWebhook("w_missing", "https://ok.example/", "1"); err == nil {
		t.Error("accepted a missing session")
	}
	if e, _ := b.sessions.Get("w_a"); e.WebhookURL != "" {
		t.Error("a refused call was stored")
	}
}
