package redact

import (
	"bytes"
	"encoding/base64"
	"reflect"
	"strings"
	"testing"
)

func TestString(t *testing.T) {
	pem := "-----BEGIN PRIVATE KEY-----\n" + strings.Repeat("QUJD", 16) + "\nshort\n-----END PRIVATE KEY-----"
	for name, tc := range map[string]struct {
		values     []string
		text, want string
	}{
		"whole":                {[]string{"super-secret"}, "a super-secret b super-secret", "a •••• b ••••"},
		"none":                 {nil, "plain", "plain"},
		"too short":            {[]string{"a", "ok"}, "a normal ok line", "a normal ok line"},
		"longest wins":         {[]string{"token-abc", "token-abc-extended"}, "v=token-abc-extended!", "v=••••!"},
		"decoded base64":       {[]string{base64.StdEncoding.EncodeToString([]byte("kubeconfig-body"))}, "is kubeconfig-body.", "is ••••."},
		"password of a URL":    {[]string{"postgres://app:hunter2hunter2@db/x"}, "auth failed: hunter2hunter2", "auth failed: ••••"},
		"escaped password":     {[]string{"postgres://app:p%40ssw0rd%21@db/x"}, "p@ssw0rd! p%40ssw0rd%21", "•••• ••••"},
		"a name is no secret":  {[]string{"postgres://localhost/test"}, "localhost test", "localhost test"},
		"short URL password":   {[]string{"postgres://app:test@db/x"}, "go test ./...", "go test ./..."},
		"in JSON":              {[]string{"line one\nline \"two\""}, `{"v":"line one\nline \"two\""}`, `{"v":"••••"}`},
		"a line of a key":      {[]string{pem}, "> " + strings.Repeat("QUJD", 16), "> ••••"},
		"the header of a key":  {[]string{pem}, "-----BEGIN PRIVATE KEY----- short", "-----BEGIN PRIVATE KEY----- short"},
		"overlapping":          {[]string{"abcdef", "defghi"}, "xabcdefghi", "x••••ghi"},
		"next to another":      {[]string{"first-one", "second-one"}, "first-onesecond-one", "••••••••"},
		"start of one at end":  {[]string{"super-secret"}, "it ends in super-sec", "it ends in super-sec"},
		"letters of two bytes": {[]string{"รหัสลับมาก"}, "ก รหัสลับมาก ข", "ก •••• ข"},
	} {
		if got := New(tc.values...).String(tc.text); got != tc.want {
			t.Errorf("%s: %q, want %q", name, got, tc.want)
		}
	}
}

// However the text is cut, the result is that of the whole.
func TestWriterInPieces(t *testing.T) {
	set := New("token-abc", "token-abc-extended", "abcdef", "defghi", "postgres://app:hunter2hunter2@db/x")
	for _, text := range []string{
		"v=token-abc-extended! token-abc token-ab", "xabcdefghi abcdeabcdef", "see postgres://app:hunter2hunter2@db/x, or hunter2hunter2",
		"nothing here", "postgres://app:hunter", "",
	} {
		want := set.String(text)
		for size := 1; size <= len(text); size++ {
			var buf bytes.Buffer
			w := set.Writer(&buf)
			for rest := []byte(text); len(rest) > 0; {
				n := min(size, len(rest))
				if got, err := w.Write(rest[:n]); err != nil || got != n {
					t.Fatalf("n=%d err=%v", got, err)
				}
				rest = rest[n:]
			}
			if err := w.Close(); err != nil || buf.String() != want {
				t.Fatalf("%q in pieces of %d: %q, want %q (%v)", text, size, buf.String(), want, err)
			}
		}
	}
}

func TestWriterHoldsBackOnlyWhatCanBeASecret(t *testing.T) {
	var buf bytes.Buffer
	w := New(strings.Repeat("x", 9000)).Writer(&buf)
	if _, err := w.Write([]byte("live output\n")); err != nil || buf.String() != "live output\n" {
		t.Fatalf("%q %v", buf.String(), err)
	}
}

func TestLineThatWasCut(t *testing.T) {
	set := New("super-secret-value")
	for text, want := range map[string]string{
		"run psql super-secr…":        "run psql ••••",
		"run psql super-secret-value": "run psql ••••",
		"run tests for the su…":       "run tests for the su…", // too little to tell
		"run psql":                    "run psql",
	} {
		if got := set.Line(text); got != want {
			t.Errorf("%q: %q, want %q", text, got, want)
		}
	}
}

func TestValueAndIn(t *testing.T) {
	set := New("super-secret")
	in := map[string]any{"a": []any{"x super-secret", 1.5, nil, map[string]any{"b": "super-secret"}}, "ok": true}
	want := map[string]any{"a": []any{"x ••••", 1.5, nil, map[string]any{"b": "••••"}}, "ok": true}
	if got := set.Value(in); !reflect.DeepEqual(got, want) {
		t.Fatalf("%v", got)
	}
	if in["a"].([]any)[0] != "x super-secret" {
		t.Fatal("the caller's value changed")
	}
	if !set.In([]byte("+	dsn := `super-secret`")) || set.In([]byte("super")) {
		t.Fatal("In")
	}
	var none *Set
	if none.In([]byte("x")) || none.String("x") != "x" || none.Value("x") != "x" || none.Line("x…") != "x…" || !none.Empty() {
		t.Fatal("a nil set does something")
	}
}
