package apns

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestPushAlertHitsAppleShape(t *testing.T) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	var gotAuth, gotTopic, gotType, gotPath string
	var payload map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("authorization")
		gotTopic = r.Header.Get("apns-topic")
		gotType = r.Header.Get("apns-push-type")
		gotPath = r.URL.Path
		raw, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(raw, &payload)
		w.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(srv.Close)

	c := &Client{
		TeamID: "TEAM", KeyID: "KEYID", BundleID: "app.grok.work",
		Key: key, HTTP: srv.Client(), Host: srv.URL,
		Now: func() time.Time { return time.Unix(1_700_000_000, 0) },
	}
	err = c.PushAlert(t.Context(), "abcd", Alert{Title: "WEBAPP-14", Body: "Login fails", Kind: "run.done"})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(gotAuth, "bearer ") {
		t.Fatalf("auth=%q", gotAuth)
	}
	if gotTopic != "app.grok.work" || gotType != "alert" {
		t.Fatalf("topic=%q type=%q", gotTopic, gotType)
	}
	if gotPath != "/3/device/abcd" {
		t.Fatalf("path=%q", gotPath)
	}
	aps, _ := payload["aps"].(map[string]any)
	alert, _ := aps["alert"].(map[string]any)
	if alert["title"] != "WEBAPP-14" {
		t.Fatalf("payload=%v", payload)
	}
}

func TestPushLiveActivityTopic(t *testing.T) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	var gotTopic, gotType string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotTopic = r.Header.Get("apns-topic")
		gotType = r.Header.Get("apns-push-type")
		w.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(srv.Close)
	c := &Client{TeamID: "T", KeyID: "K", BundleID: "app.grok.work", Key: key, HTTP: srv.Client(), Host: srv.URL}
	if err := c.PushLiveActivity(t.Context(), "tok", LiveActivity{ContentState: map[string]any{"running": true}}); err != nil {
		t.Fatal(err)
	}
	if gotTopic != "app.grok.work.push-type.liveactivity" || gotType != "liveactivity" {
		t.Fatalf("topic=%q type=%q", gotTopic, gotType)
	}
}

func TestGoneToken(t *testing.T) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusGone)
		_, _ = w.Write([]byte(`{"reason":"Unregistered"}`))
	}))
	t.Cleanup(srv.Close)
	c := &Client{TeamID: "T", KeyID: "K", BundleID: "b", Key: key, HTTP: srv.Client(), Host: srv.URL}
	err = c.PushAlert(context.Background(), "tok", Alert{Title: "x"})
	ae, ok := errors.AsType[Error](err)
	if !ok || !ae.Gone() {
		t.Fatalf("err=%v", err)
	}
}
