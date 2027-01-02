package webpush

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"crypto/ecdh"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/hkdf"
	"crypto/rand"
	"crypto/sha256"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func raw(t *testing.T, s string) []byte {
	t.Helper()
	b, err := decodeKey(s)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// The example of RFC 8291, section 5 and appendix A.
func TestEncryptRFC8291(t *testing.T) {
	key, err := ecdh.P256().NewPrivateKey(raw(t, "yfWPiYE-n46HLnH0KqZOF1fJJU3MYrct3AELtAQ-oRw"))
	if err != nil {
		t.Fatal(err)
	}
	pub, secret, err := checkKeys("BCVxsr7N_eNgVRqvHtD0zTZsEc6-VV-JvLexhqUzORcxaOzi6-AYWXvTBHm4bjyPjs7Vd8pZGH6SRpkNtoIAiw4", "BTBZMqHH6r4Tts7J_aSIgg")
	if err != nil {
		t.Fatal(err)
	}
	got, err := encrypt([]byte("When I grow up, I want to be a watermelon"), pub, secret, key, raw(t, "DGv6ra1nlYgDCS1FRnbzlw"))
	if err != nil {
		t.Fatal(err)
	}
	// The RFC shows the header and the ciphertext apart.
	want := slices.Concat(raw(t, "DGv6ra1nlYgDCS1FRnbzlwAAEABBBP4z9KsN6nGRTbVYI_c7VJSPQTBtkgcy27mlmlMoZIIgDll6e3vCYLocInmYWAmS6TlzAC8wEqKK6PBru3jl7A8"),
		raw(t, "8pfeW0KbunFT06SuDKoJH9Ql87S1QUrdirN6GcG7sFz1y1sqLgVi1VhjVkHsUoEsbI_0LpXMuGvnzQ"))
	if !bytes.Equal(got, want) {
		t.Fatalf("got  %x\nwant %x", got, want)
	}
}

// browser is the receiving side.
type browser struct {
	key    *ecdh.PrivateKey
	secret []byte
}

func newBrowser(t *testing.T) browser {
	t.Helper()
	key, err := ecdh.P256().GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	secret := make([]byte, 16)
	rand.Read(secret)
	return browser{key, secret}
}

func (b browser) device(actor, endpoint string) Device {
	return Device{
		ActorID: actor, Name: "iPhone", Session: "s-" + actor, Endpoint: endpoint,
		P256dh: b64.EncodeToString(b.key.PublicKey().Bytes()), Auth: b64.EncodeToString(b.secret),
	}
}

func (b browser) open(t *testing.T, msg []byte) []byte {
	t.Helper()
	sender, err := ecdh.P256().NewPublicKey(msg[21:86])
	if err != nil {
		t.Fatal(err)
	}
	shared, _ := b.key.ECDH(sender)
	ikm, _ := hkdf.Key(sha256.New, shared, b.secret, "WebPush: info\x00"+string(b.key.PublicKey().Bytes())+string(msg[21:86]), 32)
	cek, _ := hkdf.Key(sha256.New, ikm, msg[:16], "Content-Encoding: aes128gcm\x00", 16)
	nonce, _ := hkdf.Key(sha256.New, ikm, msg[:16], "Content-Encoding: nonce\x00", 12)
	block, _ := aes.NewCipher(cek)
	gcm, _ := cipher.NewGCM(block)
	plain, err := gcm.Open(nil, nonce, msg[86:], nil)
	if err != nil {
		t.Fatal(err)
	}
	if plain[len(plain)-1] != 2 {
		t.Fatalf("no end mark: %q", plain)
	}
	return plain[:len(plain)-1]
}

func TestEncryptLimitsAndBadKeys(t *testing.T) {
	b := newBrowser(t)
	d := b.device("a", "")
	full := bytes.Repeat([]byte("x"), MaxPayload)
	msg, err := Encrypt(full, d.P256dh, d.Auth+"==")
	if err != nil || len(msg) != 4096 || !bytes.Equal(b.open(t, msg), full) {
		t.Fatalf("len=%d err=%v", len(msg), err)
	}
	if _, err := Encrypt(append(full, 'x'), d.P256dh, d.Auth); err == nil {
		t.Fatal("a payload over the limit was accepted")
	}
	offCurve := append([]byte{4}, bytes.Repeat([]byte{1}, 64)...)
	for _, k := range [][2]string{{"", d.Auth}, {"%%", d.Auth}, {b64.EncodeToString(offCurve), d.Auth}, {d.P256dh, ""}, {d.P256dh, "AAAA"}} {
		if _, err := Encrypt(nil, k[0], k[1]); err == nil {
			t.Errorf("accepted %q", k)
		}
	}
}

func TestCheckEndpoint(t *testing.T) {
	for raw, want := range map[string]string{
		"https://web.push.apple.com/Qabc":                        "Apple",
		"https://WEB.push.apple.com:443/Qabc":                    "Apple",
		"https://fcm.googleapis.com/fcm/send/abc":                "Google",
		"https://updates.push.services.mozilla.com/wpush/v2/abc": "Mozilla",
		"https://wns2-par02p.notify.windows.com/w/?token=abc":    "Microsoft",
		"":                                                               "",
		"http://web.push.apple.com/Q":                                    "",
		"https://web.push.apple.com:8443/Q":                              "",
		"https://user@web.push.apple.com/Q":                              "",
		"https://web.push.apple.com@127.0.0.1/Q":                         "",
		"https://web.push.apple.com.evil.example/Q":                      "",
		"https://evilpush.apple.com/Q":                                   "",
		"https://.push.apple.com/Q":                                      "",
		"https://x.fcm.googleapis.com/Q":                                 "",
		"https://storage.googleapis.com/Q":                               "",
		"https://127.0.0.1/Q":                                            "",
		"https://[::1]/Q":                                                "",
		"https://169.254.169.254/latest":                                 "",
		"https://evil.example/?https://web.push.apple.com":               "",
		"https://evil.example#.push.apple.com":                           "",
		"https://evil.example\\.push.apple.com/Q":                        "",
		"file:///etc/passwd":                                             "",
		"https://web.push.apple.com/" + strings.Repeat("x", 2048):        "",
		"https://fcm.googleapis.com/fcm/send/abc#https://127.0.0.1:8787": "",
	} {
		got, err := CheckEndpoint(raw)
		if got != want || (err == nil) != (want != "") {
			t.Errorf("%.60q: %q, %v", raw, got, err)
		}
		if err != nil && raw != "" && strings.Contains(err.Error(), raw) {
			t.Errorf("the error holds the address: %v", err)
		}
	}
}

type transport func(*http.Request) (*http.Response, error)

func (f transport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func answer(status int, body string, header ...string) *http.Response {
	w := httptest.NewRecorder()
	for i := 0; i < len(header); i += 2 {
		w.Header().Set(header[i], header[i+1])
	}
	w.WriteHeader(status)
	_, _ = io.WriteString(w, body)
	return w.Result()
}

func TestSend(t *testing.T) {
	st, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	key, err := st.Key()
	if err != nil {
		t.Fatal(err)
	}
	b := newBrowser(t)
	var auths []string
	c := NewClient(transport(func(r *http.Request) (*http.Response, error) {
		body, _ := io.ReadAll(r.Body)
		if got := string(b.open(t, body)); got != `{"a":1}` {
			t.Errorf("body=%q", got)
		}
		for k, want := range map[string]string{"Content-Encoding": "aes128gcm", "Ttl": "86400", "Urgency": "high"} {
			if r.Header.Get(k) != want {
				t.Errorf("%s=%q", k, r.Header.Get(k))
			}
		}
		auths = append(auths, r.Header.Get("Authorization"))
		return answer(201, ""), nil
	}))
	for _, endpoint := range []string{"https://web.push.apple.com/Q1", "https://web.push.apple.com/Q2", "https://fcm.googleapis.com/fcm/send/x"} {
		if err := c.Send(t.Context(), key, "https://work.example.com", b.device("a", endpoint), []byte(`{"a":1}`)); err != nil {
			t.Fatal(err)
		}
	}
	if auths[0] != auths[1] || auths[1] == auths[2] {
		t.Fatal("one token for each push service, used again")
	}

	// VAPID (RFC 8292): a signed token for this push service, and the public key.
	tok, pub, ok := strings.Cut(strings.TrimPrefix(auths[0], "vapid t="), ", k=")
	parts := strings.Split(tok, ".")
	if !ok || len(parts) != 3 {
		t.Fatalf("authorization=%q", auths[0])
	}
	x, y := elliptic.Unmarshal(elliptic.P256(), raw(t, pub))
	sig, sum := raw(t, parts[2]), sha256.Sum256([]byte(parts[0]+"."+parts[1]))
	if x == nil || len(sig) != 64 || !ecdsa.Verify(&ecdsa.PublicKey{Curve: elliptic.P256(), X: x, Y: y}, sum[:], new(big.Int).SetBytes(sig[:32]), new(big.Int).SetBytes(sig[32:])) {
		t.Fatal("the signature is not valid")
	}
	var head struct{ Typ, Alg string }
	var claims struct {
		Aud, Sub string
		Exp      int64
	}
	if err := errors.Join(json.Unmarshal(raw(t, parts[0]), &head, json.MatchCaseInsensitiveNames(true)), json.Unmarshal(raw(t, parts[1]), &claims, json.MatchCaseInsensitiveNames(true))); err != nil {
		t.Fatal(err)
	}
	if left := time.Until(time.Unix(claims.Exp, 0)); head.Alg != "ES256" || claims.Aud != "https://web.push.apple.com" || claims.Sub != "https://work.example.com" || left <= 0 || left > 24*time.Hour {
		t.Fatalf("head=%+v claims=%+v", head, claims)
	}
	// A token is made again well before it ends.
	later, err := c.authorization(key, "https://work.example.com", "https://web.push.apple.com/Q1", time.Now().Add(tokenLife-tokenRenew+time.Minute))
	if err != nil || later == auths[0] {
		t.Fatalf("an old token is used: %v", err)
	}
}

func TestSendErrorsNameNoAddress(t *testing.T) {
	st, _ := Open(t.TempDir())
	key, err := st.Key()
	if err != nil {
		t.Fatal(err)
	}
	const secret = "TOP-SECRET-PATH"
	d := newBrowser(t).device("a", "https://web.push.apple.com/"+secret)
	calls := 0
	for _, tc := range []struct {
		do              transport
		gone, temporary bool
		want            string
	}{
		{func(*http.Request) (*http.Response, error) { return nil, errors.New("connection refused") }, false, true, "connection refused"},
		{func(*http.Request) (*http.Response, error) { return answer(410, `{"reason":"Unregistered"}`), nil }, true, false, "410 Unregistered"},
		{func(*http.Request) (*http.Response, error) { return answer(404, ""), nil }, true, false, "404"},
		{func(*http.Request) (*http.Response, error) { return answer(403, `{"reason":"BadJwtToken"}`), nil }, false, false, "403 BadJwtToken"},
		{func(*http.Request) (*http.Response, error) {
			return answer(429, `{"reason":"see `+secret+`"}`, "Retry-After", "7"), nil
		}, false, true, "429"},
		{func(*http.Request) (*http.Response, error) { return answer(503, secret), nil }, false, true, "503"},
		// The list of hosts says nothing about where a redirect would go.
		{func(*http.Request) (*http.Response, error) {
			calls++
			return answer(307, "", "Location", "http://127.0.0.1:1/"+secret), nil
		}, false, false, "307"},
	} {
		err := NewClient(tc.do).Send(t.Context(), key, "https://work.example.com", d, []byte("x"))
		e, ok := errors.AsType[Error](err)
		if !ok || e.Gone() != tc.gone || e.Temporary() != tc.temporary || !strings.Contains(err.Error(), tc.want) || strings.Contains(err.Error(), secret) {
			t.Errorf("want %q: %v", tc.want, err)
		}
		if e.Status == 429 && e.RetryAfter != 7*time.Second {
			t.Errorf("retry after %v", e.RetryAfter)
		}
	}
	if calls != 1 {
		t.Errorf("a redirect made %d calls", calls)
	}

	// An address that got into the file some other way is refused before any call.
	d.Endpoint = "https://127.0.0.1/" + secret
	err = NewClient(transport(func(*http.Request) (*http.Response, error) {
		t.Error("called")
		return nil, errors.New("no")
	})).Send(t.Context(), key, "https://work.example.com", d, []byte("x"))
	if err == nil || strings.Contains(err.Error(), secret) {
		t.Fatalf("err=%v", err)
	}
}

func apple(n int) string { return fmt.Sprintf("https://web.push.apple.com/Q%d", n) }

func TestStoreKeepsKeyAndDevicesOverARestart(t *testing.T) {
	dir := t.TempDir()
	st, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, FileName)); !os.IsNotExist(err) {
		t.Fatal("a key was made before anybody needed it")
	}
	key, err := st.Key()
	if err != nil {
		t.Fatal(err)
	}
	d, added, err := st.Add(newBrowser(t).device("a", apple(1)), "")
	if err != nil || !added || d.ID == "" || d.Service != "Apple" {
		t.Fatalf("%+v %v %v", d, added, err)
	}
	info, err := os.Stat(filepath.Join(dir, FileName))
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("mode=%v err=%v", info.Mode(), err)
	}
	again, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	if k, err := again.Key(); err != nil || !k.Equal(key) {
		t.Fatalf("another key after a restart: %v", err)
	}
	if got := again.List("a"); len(got) != 1 || got[0] != d {
		t.Fatalf("got %+v want %+v", got, d)
	}

	// Damage is an error, and the file stays for somebody to repair.
	good, _ := os.ReadFile(filepath.Join(dir, FileName))
	for _, bad := range [][]byte{nil, []byte("{}"), good[:len(good)/2], []byte(`{"key":"AAAA","devices":[]}`)} {
		if err := os.WriteFile(filepath.Join(dir, FileName), bad, 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := Open(dir); err == nil {
			t.Errorf("opened %.20q", bad)
		}
		if now, _ := os.ReadFile(filepath.Join(dir, FileName)); !bytes.Equal(now, bad) {
			t.Error("a damaged file was changed")
		}
	}
}

func TestStoreDevices(t *testing.T) {
	st, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	st.now = func() time.Time { return now }
	add := func(actor string, n int, replaces string) (Device, bool, error) {
		t.Helper()
		return st.Add(newBrowser(t).device(actor, apple(n)), replaces)
	}
	first, _, err := add("a", 1, "")
	if err != nil {
		t.Fatal(err)
	}
	if again, added, err := add("a", 1, ""); err != nil || added || again.ID != first.ID {
		t.Fatalf("turned on twice: %+v %v %v", again, added, err)
	}
	// The browser changed its address.
	if moved, added, err := add("a", 2, apple(1)); err != nil || added || moved.ID != first.ID || len(st.List("a")) != 1 {
		t.Fatalf("replaced: %+v %v %v", moved, added, err)
	}
	// That is no way to turn on what is off, or to take what is somebody else's.
	for _, who := range []string{"a", "b"} {
		old := map[string]string{"a": apple(1), "b": apple(2)}[who]
		if _, _, err := add(who, 9, old); !errors.Is(err, ErrUnknown) {
			t.Errorf("%s: %v", who, err)
		}
	}
	// Somebody else turns it on in the same browser: it is theirs now.
	if _, added, err := add("b", 2, ""); err != nil || !added || len(st.List("a")) != 0 {
		t.Fatalf("taken over: %v %v", added, err)
	}
	// And when the first person is back there, it ends for the other one.
	if id, err := st.Seen("a", apple(2), "s"); err != nil || id != "" || len(st.List("b")) != 0 {
		t.Fatalf("id=%q err=%v", id, err)
	}

	for n := range MaxDevices {
		now = now.Add(time.Minute)
		if _, _, err := add("c", 100+n, ""); err != nil {
			t.Fatal(err)
		}
	}
	if _, _, err := add("c", 200, ""); !errors.Is(err, ErrTooMany) {
		t.Fatalf("no limit: %v", err)
	}
	// Linking an account: everything moves, and the limit still holds.
	now = now.Add(time.Minute)
	if _, _, err := add("alias", 300, ""); err != nil {
		t.Fatal(err)
	}
	if err := st.RewriteActor(func(id string) bool { return id == "alias" }, "c"); err != nil {
		t.Fatal(err)
	}
	got := st.List("c")
	if len(got) != MaxDevices || got[len(got)-1].Endpoint != apple(300) || got[0].Endpoint != apple(101) || len(st.List("alias")) != 0 {
		t.Fatalf("%d devices after linking", len(got))
	}

	// A device that nobody opens the app on ends by itself.
	if id, err := st.Seen("c", apple(105), "new-session"); err != nil || id == "" {
		t.Fatal(err)
	}
	now = now.Add(maxUnseen - 30*time.Second)
	if id, _ := st.Seen("c", apple(105), "new-session"); id == "" {
		t.Fatal("ended too soon")
	}
	now = now.Add(time.Hour)
	if got := st.List("c"); len(got) != 1 || got[0].Endpoint != apple(105) {
		t.Fatalf("left: %d", len(got))
	}

	if err := st.Remove("b", got[0].ID); !errors.Is(err, ErrUnknown) {
		t.Fatalf("removed another person's device: %v", err)
	}
	if err := st.RemoveSession("another"); err != nil || len(st.List("c")) != 1 {
		t.Fatal("another session's sign-out ended it")
	}
	if err := st.RemoveSession("new-session"); err != nil || len(st.List("c")) != 0 {
		t.Fatal("signing out left it on")
	}
}

func TestStoreFailedWriteChangesNothing(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "data")
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	st, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(dir); err != nil {
		t.Fatal(err)
	}
	if _, err := st.Key(); !errors.Is(err, ErrSave) {
		t.Fatalf("a key that is not stored was handed out: %v", err)
	}
	if _, _, err := st.Add(newBrowser(t).device("a", apple(1)), ""); !errors.Is(err, ErrSave) || len(st.List("a")) != 0 {
		t.Fatalf("err=%v", err)
	}
}
