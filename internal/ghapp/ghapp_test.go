package ghapp

import (
	"crypto/x509"
	"encoding/pem"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/acoshift/grokwork/internal/ghapp/ghapptest"
)

func TestSetStatus(t *testing.T) {
	gh := ghapptest.New(t, "acme/app")
	now := time.Now()
	c := &Client{Base: gh.URL, Now: func() time.Time { return now }}
	cred := Cred{AppID: "42", Key: gh.Key}
	post := func(repo string) error {
		return c.SetStatus(t.Context(), cred, "acme", repo, "abc", Status{State: "success", Context: "grokwork", Description: "ok", TargetURL: "https://x"})
	}
	if err := post("app"); err != nil {
		t.Fatal(err)
	}
	if err := post("app"); err != nil {
		t.Fatal(err)
	}
	got, minted := gh.Seen()
	if len(got) != 2 || minted != 1 || got[0] != (ghapptest.Status{Repo: "acme/app", SHA: "abc", Context: "grokwork", State: "success", Description: "ok", TargetURL: "https://x"}) {
		t.Fatalf("statuses=%+v tokens=%d", got, minted)
	}
	gh.Revoke()
	if err := post("app"); err != nil {
		t.Fatalf("a token that was taken back: %v", err)
	}

	// Not installed is remembered for a while, unless somebody asks.
	if err := post("other"); !errors.Is(err, ErrNotInstalled) {
		t.Fatalf("other: %v", err)
	}
	gh.Lock(func(repos, _ map[string]string) { repos["acme/other"] = "write" })
	if err := post("other"); !errors.Is(err, ErrNotInstalled) {
		t.Fatalf("asked again too soon: %v", err)
	}
	if err := c.Check(t.Context(), cred, "acme", "other"); err != nil {
		t.Fatal(err)
	}
	if err := post("other"); err != nil {
		t.Fatal(err)
	}
	gh.Lock(func(repos, _ map[string]string) { repos["acme/read"] = "read" })
	if err := post("read"); !errors.Is(err, ErrPermission) {
		t.Fatalf("read only: %v", err)
	}
}

func TestAppAndItsKey(t *testing.T) {
	gh, stranger := ghapptest.New(t), ghapptest.New(t)
	c := &Client{Base: gh.URL}
	info, err := c.App(t.Context(), Cred{AppID: "42", Key: gh.Key})
	if err != nil || info != (Info{Name: "Grok Work Acme", URL: "https://github.com/apps/grok-work-acme", CanWrite: true}) {
		t.Fatalf("info=%+v err=%v", info, err)
	}
	for name, cred := range map[string]Cred{"another key": {AppID: "42", Key: stranger.Key}, "another id": {AppID: "43", Key: gh.Key}} {
		if _, err := c.App(t.Context(), cred); !errors.Is(err, ErrKey) {
			t.Errorf("%s: %v", name, err)
		}
	}
	c.Base = "http://127.0.0.1:1"
	if _, err := c.App(t.Context(), Cred{AppID: "42", Key: gh.Key}); err == nil || strings.Contains(err.Error(), "127.0.0.1") {
		t.Errorf("unreachable: %v", err)
	}
}

func TestNormalizeKey(t *testing.T) {
	gh := ghapptest.New(t)
	block, _ := pem.Decode([]byte(gh.Key))
	key, err := x509.ParsePKCS1PrivateKey(block.Bytes)
	if err != nil {
		t.Fatal(err)
	}
	der, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}
	for name, raw := range map[string]string{
		"as it is":  gh.Key,
		"one line":  strings.ReplaceAll(gh.Key, "\n", ""),
		"spaces":    " " + strings.ReplaceAll(gh.Key, "\n", " "),
		"windows":   strings.ReplaceAll(gh.Key, "\n", "\r\n"),
		"other PEM": string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der})),
	} {
		if got, err := NormalizeKey(raw); err != nil || got != gh.Key {
			t.Errorf("%s: %v", name, err)
		}
	}
	for name, raw := range map[string]string{"empty": "", "a word": "hunter2", "cut off": gh.Key[:300], "a public key": "-----BEGIN PUBLIC KEY-----\nAAAA\n-----END PUBLIC KEY-----"} {
		if _, err := NormalizeKey(raw); err == nil || raw != "" && strings.Contains(err.Error(), raw) {
			t.Errorf("%s: %v", name, err)
		}
	}
}
