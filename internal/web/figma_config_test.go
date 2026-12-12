package web

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

func TestProjectFigmaConfigRoundTrip(t *testing.T) {
	srv, cfg, _ := testServer(t)
	h := srv.Handler()
	const secret = "figd_do_not_render"

	form := url.Values{
		"name":         {"proj"},
		"enabled":      {"1"},
		"accountLabel": {"Acme org"},
		"apiKey":       {secret},
	}
	req := httptest.NewRequest(http.MethodPost, "/config/projects/figma", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	if w.Code != http.StatusSeeOther && w.Code != http.StatusFound {
		t.Fatalf("save status=%d body=%s", w.Code, w.Body.String())
	}
	if loc := w.Header().Get("Location"); !strings.HasPrefix(loc, "/config/projects/proj/integrations?") || !strings.Contains(loc, "ok=") {
		t.Fatalf("Location=%q", loc)
	}
	if cfg.ProjectFigmaAPIKey("proj") != secret || cfg.ProjectFigmaAccountLabel("proj") != "Acme org" || !cfg.ProjectFigmaEnabled("proj") {
		t.Fatalf("enabled=%v key=%q label=%q", cfg.ProjectFigmaEnabled("proj"), cfg.ProjectFigmaAPIKey("proj"), cfg.ProjectFigmaAccountLabel("proj"))
	}

	req = httptest.NewRequest(http.MethodGet, "/config/projects/proj/integrations", nil)
	w = httptest.NewRecorder()
	h.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("get status=%d", w.Code)
	}
	body := w.Body.String()
	if strings.Contains(body, secret) {
		t.Fatal("integrations page rendered the token")
	}
	for _, want := range []string{
		`id="project-figma"`,
		"token set",
		`value="Acme org"`,
		"FIGMA_TOKEN_PROJ",
		`checked`,
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("missing %q", want)
		}
	}

	// Blank token keeps the stored one and can change the label.
	form = url.Values{"name": {"proj"}, "enabled": {"1"}, "accountLabel": {"alice"}, "apiKey": {""}}
	req = httptest.NewRequest(http.MethodPost, "/config/projects/figma", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	w = httptest.NewRecorder()
	h.ServeHTTP(w, req)
	if w.Code != http.StatusSeeOther && w.Code != http.StatusFound {
		t.Fatalf("relabel status=%d body=%s", w.Code, w.Body.String())
	}
	if cfg.ProjectFigmaAPIKey("proj") != secret || cfg.ProjectFigmaAccountLabel("proj") != "alice" {
		t.Fatalf("key=%q label=%q", cfg.ProjectFigmaAPIKey("proj"), cfg.ProjectFigmaAccountLabel("proj"))
	}

	form = url.Values{"name": {"proj"}, "enabled": {"1"}, "accountLabel": {"alice"}, "clearApiKey": {"1"}}
	req = httptest.NewRequest(http.MethodPost, "/config/projects/figma", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	w = httptest.NewRecorder()
	h.ServeHTTP(w, req)
	if w.Code != http.StatusSeeOther && w.Code != http.StatusFound {
		t.Fatalf("clear status=%d body=%s", w.Code, w.Body.String())
	}
	if cfg.ProjectFigmaAPIKey("proj") != "" {
		t.Fatalf("token still set: %q", cfg.ProjectFigmaAPIKey("proj"))
	}

	req = httptest.NewRequest(http.MethodGet, "/config/projects/proj/integrations", nil)
	w = httptest.NewRecorder()
	h.ServeHTTP(w, req)
	body = w.Body.String()
	if strings.Contains(body, secret) || !strings.Contains(body, "no token") || !strings.Contains(body, `value="alice"`) {
		t.Fatal("cleared page did not show the empty token state")
	}
}
