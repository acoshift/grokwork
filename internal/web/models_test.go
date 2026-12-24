package web

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/acoshift/grokwork/internal/config"
	"github.com/acoshift/grokwork/internal/grokrun"
)

func TestDisabledModelsConfigPageAndSave(t *testing.T) {
	srv, cfg, _ := testServer(t)
	h := srv.Handler()

	req := httptest.NewRequest(http.MethodGet, "/config/models", nil)
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
	}
	body := w.Body.String()
	for _, want := range []string{
		`id="page-config-models"`,
		`data-agent="claude"`,
		`data-agent="grok"`,
		`name="model" value="claude-opus-5-high"`,
		`name="model" value="grok-4.6-high"`,
		`name="action" value="disable-agent"`,
		`name="agent" value="claude"`,
		"Disable all Claude",
		"Disable all Grok",
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("models page missing %q", want)
		}
	}

	post := func(form url.Values) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(http.MethodPost, "/config/models", strings.NewReader(form.Encode()))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		return w
	}

	indiv := post(url.Values{
		"action": {"disable"},
		"model":  {"claude-opus-5-high"},
	})
	if indiv.Code != http.StatusSeeOther && indiv.Code != http.StatusFound {
		t.Fatalf("disable one status=%d body=%s", indiv.Code, indiv.Body.String())
	}
	if cfg.ModelAllowed("claude-opus-5-high") {
		t.Fatal("individual disable did not persist")
	}
	if !cfg.ModelAllowed("claude-haiku-4-5-high") {
		t.Fatal("sibling Claude model was disabled by an individual toggle")
	}

	bulk := post(url.Values{
		"action": {"disable-family"},
		"agent":  {"grok"},
		"family": {"grok"},
	})
	if bulk.Code != http.StatusSeeOther && bulk.Code != http.StatusFound {
		t.Fatalf("disable family status=%d body=%s", bulk.Code, bulk.Body.String())
	}
	if cfg.ModelAllowed("grok-4.6-high") {
		t.Fatal("Grok family disable did not persist")
	}
	if !cfg.ModelAllowed("claude-haiku-4-5-high") {
		t.Fatal("Claude was disabled with the Grok family")
	}

	// Reload the page: disabled names stay listed (admin can re-enable) and the
	// store still matches.
	req = httptest.NewRequest(http.MethodGet, "/config/models", nil)
	w = httptest.NewRecorder()
	h.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("reload status=%d", w.Code)
	}
	reload := w.Body.String()
	if !strings.Contains(reload, `name="action" value="enable"`) {
		t.Fatal("reload must offer enable for a disabled model")
	}
	if !strings.Contains(reload, `name="model" value="claude-opus-5-high"`) {
		t.Fatal("disabled model missing from reload")
	}

	claude := post(url.Values{
		"action": {"disable-agent"},
		"agent":  {"claude"},
	})
	if claude.Code != http.StatusSeeOther && claude.Code != http.StatusFound {
		t.Fatalf("disable agent status=%d body=%s", claude.Code, claude.Body.String())
	}
	for _, opt := range grokrun.ModelOptions() {
		if opt.Agent == grokrun.AgentClaude && cfg.ModelAllowed(opt.Value) {
			t.Errorf("claude %q still allowed after bulk disable", opt.Value)
		}
	}
}

func TestAttachModelPickerSkipsDisabledDefaultLabel(t *testing.T) {
	srv, cfg, _ := testServer(t)
	if err := cfg.SetAgentSettings(config.AgentSettings{
		Agent: "grok", Model: "claude-opus-5-high",
		GrokBin: "grok", ClaudeBin: "claude",
	}); err != nil {
		t.Fatal(err)
	}
	if err := cfg.SetModelDisabled("claude-opus-5-high", true); err != nil {
		t.Fatal(err)
	}
	d := pageData{CanStartSession: true, UserID: "u0"}
	srv.attachModelPicker(&d, "proj", cfg.TaskModel())
	if !d.CanSelectModel {
		t.Fatal("builder picker should render")
	}
	if d.ModelDefaultLabel == "claude-opus-5-high" {
		t.Fatalf("Default option advertised the disabled model %q", d.ModelDefaultLabel)
	}
	for _, g := range d.ModelGroups {
		for _, c := range g.Choices {
			if c.Value == "claude-opus-5-high" {
				t.Fatal("picker still lists the disabled model")
			}
		}
	}
}

// The config page offers only enabled models, and says when a saved default is not
// in effect.
func TestConfigModelSelectsOfferOnlyEnabled(t *testing.T) {
	srv, cfg, _ := testServer(t)
	h := srv.Handler()
	get := func(path string) string {
		t.Helper()
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest(http.MethodGet, path, nil))
		if w.Code != http.StatusOK {
			t.Fatalf("%s status=%d", path, w.Code)
		}
		return w.Body.String()
	}
	const off = "claude-opus-5-high"
	if err := cfg.SetAgentSettings(config.AgentSettings{Agent: "grok", Model: off, ReviewModel: off, ProjectAgentModel: off}); err != nil {
		t.Fatal(err)
	}
	option, note := `<option value="`+off+`"`, "<strong>"+off+"</strong> is saved here but"
	page := get("/config/agent")
	if n := strings.Count(page, option); n != 5 {
		t.Fatalf("enabled: offered by %d selects, want 5", n)
	}
	if strings.Contains(page, note) || !strings.Contains(get("/config"), "· "+off) {
		t.Fatal("an enabled default reads as disabled")
	}
	if err := cfg.SetModelDisabled(off, true); err != nil {
		t.Fatal(err)
	}
	page = get("/config/agent")
	if strings.Contains(page, option) {
		t.Fatal("the config page offers a disabled model")
	}
	if n := strings.Count(page, note); n != 3 {
		t.Fatalf("%d fields explain their disabled default, want 3", n)
	}
	if strings.Contains(get("/config"), "· "+off) {
		t.Fatal("the hub names a disabled default as the one in use")
	}
}

func TestDisabledModelsNonAdminPOSTDoesNotPersist(t *testing.T) {
	srv, cfg, _ := authOnServer(t)
	sid, csrf, err := srv.LoginAs("member-1", "Member", config.WebRoleMember)
	if err != nil {
		t.Fatal(err)
	}
	form := url.Values{
		"action": {"disable"},
		"model":  {"claude-opus-5-high"},
		"csrf":   {csrf},
	}
	req := httptest.NewRequest(http.MethodPost, "/config/models", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.AddCookie(&http.Cookie{Name: sessionCookieName, Value: sid})
	w := httptest.NewRecorder()
	srv.Handler().ServeHTTP(w, req)
	if w.Code != http.StatusForbidden {
		t.Fatalf("member POST status=%d body=%s", w.Code, w.Body.String())
	}
	if !cfg.ModelAllowed("claude-opus-5-high") {
		t.Fatal("non-admin POST persisted a disable")
	}
}
