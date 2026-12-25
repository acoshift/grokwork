package web

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"
)

// Browsers fetch the manifest, the service worker, and the icons without a
// session, and an installed copy keeps asking for them.
func TestInstallAssets(t *testing.T) {
	srv, _, _ := authOnServer(t)
	get := func(path string) *httptest.ResponseRecorder {
		t.Helper()
		w := httptest.NewRecorder()
		srv.Handler().ServeHTTP(w, httptest.NewRequest(http.MethodGet, path, nil))
		if w.Code != http.StatusOK || w.Body.Len() < 20 {
			t.Fatalf("GET %s: status=%d, %d bytes", path, w.Code, w.Body.Len())
		}
		return w
	}

	w := get("/manifest.webmanifest")
	if ct := w.Header().Get("Content-Type"); !strings.Contains(ct, "application/manifest+json") {
		t.Fatalf("manifest Content-Type=%q", ct)
	}
	var manifest struct {
		Name, Display string
		StartURL      string `json:"start_url"`
		Icons         []struct{ Src string }
	}
	if err := json.Unmarshal(w.Body.Bytes(), &manifest); err != nil {
		t.Fatal(err)
	}
	if manifest.Name != "Grok Work" || manifest.Display != "standalone" || manifest.StartURL != "/" || len(manifest.Icons) == 0 {
		t.Fatalf("manifest=%+v", manifest)
	}
	for _, icon := range manifest.Icons {
		get(icon.Src)
	}

	w = get("/sw.js")
	if got := w.Header().Get("Service-Worker-Allowed"); got != "/" {
		t.Fatalf("Service-Worker-Allowed=%q want /", got)
	}
	// iOS Safari 26.5+ sends an empty body for a disk-backed file upload while a
	// service worker controls the page. Intercepting the POST (respondWith of the
	// original request) drops that body on WebKit.
	if sw := w.Body.String(); !strings.Contains(sw, `event.request.method !== "GET"`) || !strings.Contains(sw, "respondWith") {
		t.Fatal("sw must pass GET through and leave other methods to the browser")
	}

	// The login page is the app's door, so it has to be installable and whole.
	page := get("/login").Body.String()
	for _, want := range []string{`rel="manifest"`, `serviceWorker.register("/sw.js")`, `apple-mobile-web-app-capable`} {
		if !strings.Contains(page, want) {
			t.Fatalf("login page has no %s", want)
		}
	}
	refs := regexp.MustCompile(`/static/[\w./-]+`).FindAllString(page, -1)
	if len(refs) == 0 {
		t.Fatal("login page names no static file")
	}
	for _, path := range append(refs, "/static/apple-touch-icon.png", "/static/logo.svg") {
		want := "max-age=86400"
		if strings.HasSuffix(path, ".woff2") {
			want = "max-age=31536000, immutable"
		}
		if cc := get(path).Header().Get("Cache-Control"); !strings.Contains(cc, want) {
			t.Fatalf("%s Cache-Control=%q want %q", path, cc, want)
		}
	}
}
