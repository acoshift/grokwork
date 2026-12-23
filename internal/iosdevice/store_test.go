package iosdevice

import (
	"os"
	"path/filepath"
	"testing"
)

func TestStoreRoundTripAndRevoke(t *testing.T) {
	dir := t.TempDir()
	s, err := New(dir)
	if err != nil {
		t.Fatal(err)
	}
	tok := "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	if err := s.Upsert(Device{ActorID: "member-1", DeviceID: "phone-1", TokenID: "abcdabcdabcdabcd", APNsToken: tok}); err != nil {
		t.Fatal(err)
	}
	if err := s.SetFocus("member-1", "phone-1", tok, "w_abc"); err != nil {
		t.Fatal(err)
	}
	got, ok := s.Get("member-1", "phone-1")
	if !ok || got.FocusSessionID != "w_abc" {
		t.Fatalf("get=%+v ok=%v", got, ok)
	}

	again, err := New(dir)
	if err != nil {
		t.Fatal(err)
	}
	got, ok = again.Get("member-1", "phone-1")
	if !ok || got.APNsToken != tok || got.FocusSessionID != "w_abc" {
		t.Fatalf("reload=%+v ok=%v", got, ok)
	}

	if err := again.DeleteByTokenID("abcdabcdabcdabcd"); err != nil {
		t.Fatal(err)
	}
	if _, ok := again.Get("member-1", "phone-1"); ok {
		t.Fatal("revoked token must drop the device")
	}
}

func TestStoreRefusesBadTokenAndID(t *testing.T) {
	s, err := New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Upsert(Device{ActorID: "a", DeviceID: "../x", APNsToken: "aa"}); err == nil {
		t.Fatal("path-like device id")
	}
	if err := s.Upsert(Device{ActorID: "a", DeviceID: "phone", APNsToken: "short"}); err == nil {
		t.Fatal("short token")
	}
}

func TestUnparseableFileRefusesBoot(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, FileName), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := New(dir); err == nil {
		t.Fatal("corrupt store must not boot empty")
	}
}
