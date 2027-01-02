package web

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/ecdh"
	"crypto/hkdf"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json/v2"
	"errors"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/acoshift/grokwork/internal/audit"
	"github.com/acoshift/grokwork/internal/config"
	"github.com/acoshift/grokwork/internal/inbox"
	"github.com/acoshift/grokwork/internal/webpush"
)

// fakePush is every push service, and the browsers behind them. Nothing in a test
// or in the preview may reach a real one.
type fakePush struct {
	mu      sync.Mutex
	answers []int // the next answers; 201 after them
	calls   int
	got     []pushMessage
	path    []string
	wait    chan struct{} // when set, holds every call
	key     *ecdh.PrivateKey
	secret  []byte
}

func newFakePush() *fakePush {
	key, err := ecdh.P256().GenerateKey(rand.Reader)
	if err != nil {
		panic(err)
	}
	return &fakePush{key: key, secret: bytes.Repeat([]byte{7}, 16)}
}

func (f *fakePush) RoundTrip(r *http.Request) (*http.Response, error) {
	body, err := io.ReadAll(r.Body)
	if err != nil {
		return nil, err
	}
	f.mu.Lock()
	f.calls++
	status := http.StatusCreated
	if len(f.answers) > 0 {
		status, f.answers = f.answers[0], f.answers[1:]
	}
	wait := f.wait
	f.mu.Unlock()
	if wait != nil {
		select {
		case <-wait:
		case <-r.Context().Done():
			return nil, r.Context().Err()
		}
	}
	if status == http.StatusCreated {
		msg, err := f.open(body)
		if err != nil {
			return nil, err
		}
		f.mu.Lock()
		f.got, f.path = append(f.got, msg), append(f.path, r.URL.Path)
		f.mu.Unlock()
	}
	w := httptest.NewRecorder()
	w.WriteHeader(status)
	return w.Result(), nil
}

func (f *fakePush) open(body []byte) (msg pushMessage, err error) {
	if len(body) < 86 {
		return msg, errors.New("short body")
	}
	sender, err := ecdh.P256().NewPublicKey(body[21:86])
	if err != nil {
		return msg, err
	}
	shared, _ := f.key.ECDH(sender)
	ikm, _ := hkdf.Key(sha256.New, shared, f.secret, "WebPush: info\x00"+string(f.key.PublicKey().Bytes())+string(body[21:86]), 32)
	cek, _ := hkdf.Key(sha256.New, ikm, body[:16], "Content-Encoding: aes128gcm\x00", 16)
	nonce, _ := hkdf.Key(sha256.New, ikm, body[:16], "Content-Encoding: nonce\x00", 12)
	block, _ := aes.NewCipher(cek)
	gcm, _ := cipher.NewGCM(block)
	plain, err := gcm.Open(nil, nonce, body[86:], nil)
	if err != nil {
		return msg, err
	}
	return msg, json.Unmarshal(plain[:len(plain)-1], &msg)
}

// keys are what a browser would send along.
func (f *fakePush) keys() (p256dh, auth string) {
	enc := base64.RawURLEncoding
	return enc.EncodeToString(f.key.PublicKey().Bytes()), enc.EncodeToString(f.secret)
}

func (f *fakePush) count() (calls, got int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.calls, len(f.got)
}

func (f *fakePush) answer(status ...int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.answers, f.calls, f.got, f.path = status, 0, nil, nil
}

func pushFixture(t *testing.T, mutate func(*config.Config)) (*authFixture, *fakePush) {
	t.Helper()
	f := newAuthFixture(t, func(cfg *config.Config) {
		withProviders(true, true)(cfg)
		cfg.WebPublicBaseURL = "https://work.example.com"
		if mutate != nil {
			mutate(cfg)
		}
	})
	return f, fakePushOn(f.srv)
}

func fakePushOn(srv *Server) *fakePush {
	fake := newFakePush()
	srv.webPush.client = webpush.NewClient(fake)
	srv.webPush.pauses = []time.Duration{time.Millisecond, time.Millisecond}
	return fake
}

const pushURL = "https://web.push.apple.com/"

func pushArgs(fake *fakePush, device string) map[string]any {
	p256dh, auth := fake.keys()
	return map[string]any{"endpoint": pushURL + device, "p256dh": p256dh, "auth": auth, "name": "iPhone"}
}

func turnOnPush(c webClient, fake *fakePush, device string) string {
	c.t.Helper()
	var out struct{ ID string }
	c.post("/account/push", pushArgs(fake, device)).want(200).json(&out)
	if out.ID == "" {
		c.t.Fatal("no id")
	}
	return out.ID
}

func notice(t *testing.T, srv *Server, actor string, it inbox.Item) inbox.Item {
	t.Helper()
	it, err := srv.bot.Inbox().Append(actor, it)
	if err != nil {
		t.Fatal(err)
	}
	return it
}

// settled waits until nothing is on its way any more.
func (f *fakePush) settled(t *testing.T, srv *Server, wantCalls, wantGot int) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		calls, got := f.count()
		if calls >= wantCalls && got >= wantGot && srv.webPush.wait.Load() == 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("calls=%d got=%d, want %d and %d", calls, got, wantCalls, wantGot)
		}
		time.Sleep(2 * time.Millisecond)
	}
	// One too many would come now.
	time.Sleep(30 * time.Millisecond)
	if calls, got := f.count(); calls != wantCalls || got != wantGot {
		t.Fatalf("calls=%d got=%d, want %d and %d", calls, got, wantCalls, wantGot)
	}
}

func TestPushSendsInboxNotices(t *testing.T) {
	var logs bytes.Buffer
	log.SetOutput(&logs)
	t.Cleanup(func() { log.SetOutput(os.Stderr) })
	f, fake := pushFixture(t, nil)
	member := signIn(t, f.srv, "member-1", config.WebRoleMember)
	id := turnOnPush(member, fake, "phone-SECRET")
	turnOnPush(member, fake, "mac-SECRET")
	turnOnPush(signIn(t, f.srv, "viewer-1", config.WebRoleViewer), fake, "other-SECRET")

	notice(t, f.srv, "member-1", inbox.Item{Kind: inbox.KindRunDone, Subject: "Run done", Body: "Fix\nthe /home/somebody/work/app build", URL: "/sessions/w_1?project=proj", UnitID: "w_1", Project: "proj"})
	fake.settled(t, f.srv, 2, 2)
	m := fake.got[0]
	if m.WebPush != 8030 || m.Notification.Title != "Run done" || m.Notification.Navigate != "https://work.example.com/sessions/w_1?notice=1&project=proj" || m.AppBadge == nil || *m.AppBadge != 1 {
		t.Fatalf("message=%+v", m)
	}
	if b := m.Notification.Body; strings.Contains(b, "somebody") || strings.Contains(b, "\n") || !strings.HasPrefix(b, "Fix the") {
		t.Fatalf("body=%q", b)
	}
	slices.Sort(fake.path)
	if !slices.Equal(fake.path, []string{"/mac-SECRET", "/phone-SECRET"}) {
		t.Fatalf("sent to %v", fake.path)
	}

	// A message shows its subject and never its text, whatever the notice holds. Kinds
	// that come later go out as well, and links to other sites lead to the inbox.
	fake.answer()
	notice(t, f.srv, "viewer-1", inbox.Item{Kind: inbox.KindMessage, Subject: "Mint: Friday", Body: "PRIVATE TEXT", URL: "/messages/m1", Project: "proj"})
	notice(t, f.srv, "viewer-1", inbox.Item{Kind: "future.kind", Subject: strings.Repeat("é", 500), Body: strings.Repeat("x", 8000), URL: "https://evil.example/x"})
	fake.settled(t, f.srv, 2, 2)
	for _, m := range fake.got {
		raw, _ := json.Marshal(m)
		if len(raw) > webpush.MaxPayload || strings.Contains(string(raw), "PRIVATE") || strings.Contains(string(raw), "evil") {
			t.Fatalf("message=%s", raw)
		}
	}

	// What the page and the records show names no credential.
	member.get("/account/push").want(200, id, `"name":"iPhone"`, `"publicKey"`, `"sent"`).wantNot("SECRET").wantNot("endpoint").wantNot("p256dh")
	fake.answer(403, 403)
	notice(t, f.srv, "member-1", inbox.Item{Kind: inbox.KindRunDone, Subject: "again", Project: "proj"})
	fake.settled(t, f.srv, 2, 0)
	member.get("/account/push").want(200, `answered 403`)
	rows, _ := json.Marshal(auditRows(t, f.srv, "push.device.add"))
	if !strings.Contains(string(rows), id) || strings.Contains(string(rows)+logs.String(), "SECRET") || !strings.Contains(logs.String(), "403") {
		t.Fatalf("audit=%s\nlogs=%s", rows, logs.String())
	}
}

// Role and project access count as they are when the notice goes out.
func TestPushNeedsAccessAtEachSend(t *testing.T) {
	f, fake := pushFixture(t, nil)
	turnOnPush(signIn(t, f.srv, "viewer-1", config.WebRoleViewer), fake, "phone")
	// This person's role comes from the project alone.
	turnOnPush(signIn(t, f.srv, "allow-user", config.WebRoleMember), fake, "other")
	send := func(actor, project string, want int) {
		t.Helper()
		fake.answer()
		notice(t, f.srv, actor, inbox.Item{Kind: inbox.KindRunDone, Subject: "Run done", Project: project})
		fake.settled(t, f.srv, want, want)
	}
	member := func(actor string, on bool) {
		t.Helper()
		change := f.cfg.RemoveProjectAllowedUser
		if on {
			change = f.cfg.AddProjectAllowedUser
		}
		if err := change("proj", actor); err != nil {
			t.Fatal(err)
		}
	}
	send("viewer-1", "proj", 1)
	send("viewer-1", "another", 0)
	member("viewer-1", false)
	send("viewer-1", "proj", 0)
	send("viewer-1", "", 1) // still a viewer
	send("allow-user", "", 1)
	member("allow-user", false)
	send("allow-user", "", 0)
	member("allow-user", true)
	send("allow-user", "", 1)

	// Also between two tries.
	fake.answer(503)
	f.srv.webPush.pauses = []time.Duration{300 * time.Millisecond}
	notice(t, f.srv, "allow-user", inbox.Item{Kind: inbox.KindRunDone, Subject: "x"})
	for calls := 0; calls == 0; calls, _ = fake.count() {
		time.Sleep(time.Millisecond)
	}
	member("allow-user", false)
	fake.settled(t, f.srv, 1, 0)
}

func TestPushRetriesAndGoneDevices(t *testing.T) {
	f, fake := pushFixture(t, nil)
	c := signIn(t, f.srv, "member-1", config.WebRoleMember)
	id := turnOnPush(c, fake, "phone")
	for _, tc := range []struct {
		answers    []int
		calls, got int
	}{
		{[]int{429, 503}, 3, 1},
		{[]int{500, 500, 500, 500}, 3, 0},
		{[]int{400}, 1, 0},
		{[]int{302}, 1, 0},
		{[]int{410}, 1, 0}, // last: it ends the device
	} {
		if len(f.srv.webPush.store.List("member-1")) != 1 {
			t.Fatalf("before %v: the device is gone", tc.answers)
		}
		fake.answer(tc.answers...)
		notice(t, f.srv, "member-1", inbox.Item{Kind: inbox.KindRunDone, Subject: "x"})
		fake.settled(t, f.srv, tc.calls, tc.got)
	}
	if len(f.srv.webPush.store.List("member-1")) != 0 {
		t.Fatal("a device that is gone stayed")
	}
	c.post("/account/push/test", map[string]any{"id": id}).want(404)

	// The test button says what happened.
	id = turnOnPush(c, fake, "phone")
	fake.answer()
	c.post("/account/push/test", map[string]any{"id": id}).want(200, `"ok":true`, `"service":"Apple"`)
	fake.answer(503)
	c.post("/account/push/test", map[string]any{"id": id}).want(200, `"ok":false`, `503`)
	fake.answer(404)
	c.post("/account/push/test", map[string]any{"id": id}).want(200, `"gone":true`)
	c.get("/account/push").want(200, `"devices":[]`)
}

// A push service that hangs holds up neither the inbox nor the other notices for
// ever, and calls few at a time.
func TestPushServiceThatHangs(t *testing.T) {
	f, fake := pushFixture(t, nil)
	turnOnPush(signIn(t, f.srv, "member-1", config.WebRoleMember), fake, "phone")
	fake.wait = make(chan struct{})
	start := time.Now()
	for range 20 {
		notice(t, f.srv, "member-1", inbox.Item{Kind: inbox.KindRunDone, Subject: "x"})
	}
	if took := time.Since(start); took > 3*time.Second {
		t.Fatalf("the inbox waited %v", took)
	}
	time.Sleep(100 * time.Millisecond)
	if calls, _ := fake.count(); calls == 0 || calls > pushParallel {
		t.Fatalf("%d calls at once", calls)
	}
	close(fake.wait)
	fake.settled(t, f.srv, 20, 20)
}

func TestPushEndsWithTheSession(t *testing.T) {
	f, fake := pushFixture(t, nil)
	linkFixture(t, f, map[string]string{"github:999": "member-1"})
	phone, mac := signIn(t, f.srv, "member-1", config.WebRoleMember), signIn(t, f.srv, "member-1", config.WebRoleMember)
	turnOnPush(phone, fake, "phone")
	id := turnOnPush(mac, fake, "mac")
	signOut := func(sid string) {
		t.Helper()
		req := httptest.NewRequest(http.MethodPost, "/logout", nil)
		req.AddCookie(sessCookie(sid))
		f.srv.Handler().ServeHTTP(httptest.NewRecorder(), req)
	}
	devices := func() int { return len(f.srv.webPush.store.List("member-1")) }

	signOut(phone.sid)
	if got := f.srv.webPush.store.List("member-1"); len(got) != 1 || got[0].ID != id {
		t.Fatalf("after sign-out: %d", len(got))
	}
	// Signing in again makes a new session. Opening the app ties the device to it.
	next := signIn(t, f.srv, "member-1", config.WebRoleMember)
	next.post("/account/push/seen", map[string]any{"endpoint": pushURL + "mac"}).want(200, id)
	signOut(mac.sid)
	if devices() != 1 {
		t.Fatal("the old session still ends it")
	}
	// A session that only expired leaves it on: people are away for a weekend.
	if err := f.srv.webSessions.Delete(next.sid); err != nil {
		t.Fatal(err)
	}
	notice(t, f.srv, "member-1", inbox.Item{Kind: inbox.KindRunDone, Subject: "x"})
	fake.settled(t, f.srv, 1, 1)

	// Somebody else signs in there: it ends for the first person, and is off for both.
	signIn(t, f.srv, "viewer-1", config.WebRoleViewer).post("/account/push/seen", map[string]any{"endpoint": pushURL + "mac"}).want(200, `"id":""`)
	if devices() != 0 {
		t.Fatal("notices go on to a browser that another person uses")
	}

	// Unlinking a login signs out everywhere, and the devices go with it.
	last := signIn(t, f.srv, "member-1", config.WebRoleMember)
	turnOnPush(last, fake, "phone")
	postUnlink(t, f, last.sid, last.csrf, "github:999")
	if devices() != 0 {
		t.Fatal("a device stayed after unlinking")
	}
	if ev := lastAuditRow(t, f.srv, audit.ActionIdentityUnlink, true); ev.Detail["pushDevicesRemoved"] != float64(1) {
		t.Fatalf("audit=%+v", ev)
	}
}

func TestPushMovesWithALinkedAccount(t *testing.T) {
	f, fake := pushFixture(t, nil)
	linkFixture(t, f, nil)
	f.cfg.WebAuth.ViewerDiscordIDs = append(f.cfg.WebAuth.ViewerDiscordIDs, "github:999")
	id := turnOnPush(signIn(t, f.srv, "github:999", config.WebRoleViewer), fake, "phone")
	sid, _, err := f.srv.LoginAs("admin-1", "Admin", config.WebRoleAdmin)
	if err != nil {
		t.Fatal(err)
	}
	linkVia(t, f, config.ActorKindGitHub, "h-admin", sid)
	lastAuditRow(t, f.srv, audit.ActionIdentityLink, true)
	if got := f.srv.webPush.store.List("admin-1"); len(got) != 1 || got[0].ID != id || len(f.srv.webPush.store.List("github:999")) != 0 {
		t.Fatalf("devices=%d", len(got))
	}
	notice(t, f.srv, "admin-1", inbox.Item{Kind: inbox.KindRunDone, Subject: "x", Project: "proj"})
	fake.settled(t, f.srv, 1, 1)
}

func TestPushRefusals(t *testing.T) {
	f, fake := pushFixture(t, nil)
	c := signIn(t, f.srv, "member-1", config.WebRoleMember)
	for _, endpoint := range []string{"http://web.push.apple.com/x", "https://127.0.0.1:8787/x", "https://evil.example/x", ""} {
		args := pushArgs(fake, "")
		args["endpoint"] = endpoint
		c.post("/account/push", args).want(400).wantNot("evil.example")
	}
	bad := pushArgs(fake, "phone")
	bad["p256dh"] = "AAAA"
	c.post("/account/push", bad).want(400)
	lastAuditRow(t, f.srv, "push.device.add", false)
	replaced := pushArgs(fake, "new")
	replaced["replaces"] = pushURL + "never-on"
	c.post("/account/push", replaced).want(404)

	id := turnOnPush(c, fake, "phone")
	other := signIn(t, f.srv, "viewer-1", config.WebRoleViewer)
	other.get("/account/push").want(200, `"available":true`).wantNot(id)
	for _, path := range []string{"/account/push/remove", "/account/push/test"} {
		other.post(path, map[string]any{"id": id}).want(404)
	}
	for _, path := range []string{"/account/push", "/account/push/seen", "/account/push/remove", "/account/push/test"} {
		if w := webAPIReq(t, f.srv, http.MethodPost, path, c.sid, "", `{}`); w.Code != 403 {
			t.Errorf("%s without a CSRF token: %d", path, w.Code)
		}
	}
	c.post("/account/push/remove", map[string]any{"id": id}).want(200)
	lastAuditRow(t, f.srv, "push.device.remove", true)
	if calls, _ := fake.count(); calls != 0 {
		t.Fatalf("%d calls", calls)
	}

	// Somebody who signed in with a token could go on reading after it is revoked.
	secret := createLoginToken(t, f.srv.Handler(), c.sid, c.csrf, "")
	sid := postedSessionID(postLoginToken(t, f.srv.Handler(), secret, "/"))
	token := webClient{t: t, srv: f.srv, sid: sid, csrf: csrfFor(t, f.srv.Handler(), sid)}
	token.get("/account/push").want(200, `"available":false`, "login token")
	token.post("/account/push", pushArgs(fake, "token")).want(403)
}

func TestPushUnavailable(t *testing.T) {
	open, _, _ := testServer(t)
	signInOpen(t, open).get("/account/push").want(200, `"available":false`, "web sign-in")
	signInOpen(t, open).post("/account/push", nil).want(403)
	for want, mutate := range map[string]func(*config.Config){
		"turned off":       func(c *config.Config) { c.WebPush = new(false) },
		"webPublicBaseURL": func(c *config.Config) { c.WebPublicBaseURL = "http://10.1.2.3:8787" },
	} {
		f, fake := pushFixture(t, mutate)
		c := signIn(t, f.srv, "member-1", config.WebRoleMember)
		c.get("/account/push").want(200, `"available":false`, want).wantNot("publicKey")
		c.post("/account/push", pushArgs(fake, "phone")).want(403)
	}
}

// A damaged file turns notices off and nothing else, and is not written over.
func TestPushDamagedFile(t *testing.T) {
	var path string
	f, fake := pushFixture(t, func(cfg *config.Config) {
		path = filepath.Join(cfg.DataDir, webpush.FileName)
		if err := os.MkdirAll(cfg.DataDir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte("{damaged"), 0o600); err != nil {
			t.Fatal(err)
		}
	})
	c := signIn(t, f.srv, "member-1", config.WebRoleMember)
	c.get("/account/push").want(200, `"available":false`, "could not be read")
	c.post("/account/push", pushArgs(fake, "phone")).want(403)
	notice(t, f.srv, "member-1", inbox.Item{Kind: inbox.KindRunDone, Subject: "x"})
	c.get("/inbox").want(200, `"subject":"x"`)
	if raw, _ := os.ReadFile(path); string(raw) != "{damaged" {
		t.Fatalf("file=%q", raw)
	}
}

func TestPushStopsWithTheBot(t *testing.T) {
	f, fake := pushFixture(t, nil)
	id := turnOnPush(signIn(t, f.srv, "member-1", config.WebRoleMember), fake, "phone")
	fake.wait = make(chan struct{})
	ctx, cancel := context.WithCancel(t.Context())
	d, _ := f.srv.webPush.store.Current("member-1", id)
	done := make(chan error, 1)
	go func() { done <- f.srv.sendPush(ctx, d, []byte("{}")) }()
	cancel()
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("sent")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("still waiting")
	}
}
