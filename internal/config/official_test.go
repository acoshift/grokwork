package config

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

const xaiFixture = `#### Key Information
# Models
### Text API Pricing

| Model | Context | Input / 1M tokens | Cached input / 1M tokens | Output / 1M tokens |
| --- | --- | --- | --- | --- |
| grok-4.7 (< 200k prompt tokens) | 500k | $2.00 | $0.50 | $6.00 |
| grok-4.7 (≥ 200k prompt tokens) | 500k | $4.00 | $1.00 | $12.00 |
| grok-4.6 (< 200k prompt tokens) | 500k | $2.00 | $0.50 | $6.00 |
| grok-4.6 (≥ 200k prompt tokens) | 500k | $4.00 | $1.00 | $12.00 |
| grok-4.5 (< 200k prompt tokens) | 500k | $2.00 | $0.30 | $6.00 |
| grok-4.5 (≥ 200k prompt tokens) | 500k | $4.00 | $0.60 | $12.00 |

*Prices shown per million tokens.*
`

const anthropicFixture = `## Model pricing

| Model | Base Input Tokens | 5m Cache Writes | 1h Cache Writes | Cache Hits & Refreshes | Output Tokens |
| --- | --- | --- | --- | --- | --- |
| Claude Fable 5.2 | $8 / MTok | $10 / MTok | $16 / MTok | $0.20 / MTok | $40 / MTok |
| Claude Mythos 5.2 (limited availability) | $8 / MTok | $10 / MTok | $16 / MTok | $0.20 / MTok | $40 / MTok |
| Claude Fable 5.1 | $10 / MTok | $12.50 / MTok | $20 / MTok | $0.25 / MTok | $50 / MTok |
| Claude Mythos 5.1 (limited availability) | $10 / MTok | $12.50 / MTok | $20 / MTok | $0.25 / MTok | $50 / MTok |
| Claude Fable 5 | $10 / MTok | $12.50 / MTok | $20 / MTok | $1 / MTok | $50 / MTok |
| Claude Mythos 5 (limited availability) | $10 / MTok | $12.50 / MTok | $20 / MTok | $1 / MTok | $50 / MTok |
| Claude Opus 5.6 | $4 / MTok | $5 / MTok | $8 / MTok | $0.20 / MTok | $20 / MTok |
| Claude Opus 5.5 | $4 / MTok | $5 / MTok | $8 / MTok | $0.20 / MTok | $20 / MTok |
| Claude Opus 5 | $5 / MTok | $6.25 / MTok | $10 / MTok | $0.50 / MTok | $25 / MTok |
| Claude Opus 4.8 | $5 / MTok | $6.25 / MTok | $10 / MTok | $0.50 / MTok | $25 / MTok |
| Claude Sonnet 5.6 | $2 / MTok | $2.50 / MTok | $4 / MTok | $0.10 / MTok | $10 / MTok |
| Claude Sonnet 5.5 | $2 / MTok | $2.50 / MTok | $4 / MTok | $0.10 / MTok | $10 / MTok |
| Claude Sonnet 5 | $2 / MTok | $2.50 / MTok | $4 / MTok | $0.20 / MTok | $10 / MTok |
| Claude Haiku 5.5 (for prompts up to 100,000 tokens) | $0.10 / MTok | $0.125 / MTok | $0.20 / MTok | $0.01 / MTok | $0.50 / MTok |
| Claude Haiku 5.5 (for prompts over 100,000 tokens) | $0.50 / MTok | $0.625 / MTok | $1 / MTok | $0.05 / MTok | $2.50 / MTok |
| Claude Haiku 4.5 | $1 / MTok | $1.25 / MTok | $2 / MTok | $0.10 / MTok | $5 / MTok |
| Claude Opus 4.1 (retired, except on Bedrock) | $15 / MTok | $18.75 / MTok | $30 / MTok | $1.50 / MTok | $75 / MTok |

## Batch processing

| Model | Batch input | Batch output |
| --- | --- | --- |
| Claude Opus 5 | $2.50 / MTok | $12.50 / MTok |
`

func TestParseXAIRatesUsesStandardContextNotLong(t *testing.T) {
	got := parseXAIRates([]byte(xaiFixture))
	r, ok := got["grok-4.7"]
	if !ok {
		t.Fatal("missing grok-4.7")
	}
	assertRate(t, r, 2, 6, 0.5, -1)
	if r, ok := (OfficialRateCatalog{rates: got}).RateFor("grok-4.7-xhigh"); !ok {
		t.Fatal("RateFor must peel grok-4.7-xhigh to grok-4.7")
	} else {
		assertRate(t, r, 2, 6, 0.5, -1)
	}
	if _, ok := got["grok-4.7-xhigh"]; ok {
		t.Fatal("effort aliases must not be stored; lookup peels the suffix")
	}
	// Grok 4.7 Fast is a separate catalog id. The docs page has no row for it,
	// and it must not inherit grok-4.7 (the catalog calls it 2x).
	if _, ok := (OfficialRateCatalog{rates: got}).RateFor("grok-4.7-build-fast-high"); ok {
		t.Fatal("grok-4.7-build-fast must not inherit the grok-4.7 row")
	}
	r, ok = got["grok-4.6"]
	if !ok {
		t.Fatal("missing grok-4.6")
	}
	assertRate(t, r, 2, 6, 0.5, -1)
	if r, ok := (OfficialRateCatalog{rates: got}).RateFor("grok-4.6-xhigh"); !ok {
		t.Fatal("RateFor must peel grok-4.6-xhigh to grok-4.6")
	} else {
		assertRate(t, r, 2, 6, 0.5, -1)
	}
	if _, ok := got["grok-4.6-xhigh"]; ok {
		t.Fatal("effort aliases must not be stored; lookup peels the suffix")
	}
	if _, ok := got["grok-4.6-high"]; ok {
		t.Fatal("effort aliases must not be stored; lookup peels the suffix")
	}
	r, ok = got["grok-4.5"]
	if !ok {
		t.Fatal("missing grok-4.5")
	}
	assertRate(t, r, 2, 6, 0.3, -1)
	if _, ok := got["grok-4.5-low"]; ok {
		t.Fatal("effort aliases must not be stored; lookup peels the suffix")
	}
}

func TestParseAnthropicRates(t *testing.T) {
	got := parseAnthropicRates([]byte(anthropicFixture))
	assertRate(t, got["claude-opus-5-6"], 4, 20, 0.2, 5)
	assertRate(t, got["claude-opus-5-5"], 4, 20, 0.2, 5)
	assertRate(t, got["claude-opus-5"], 5, 25, 0.5, 6.25)
	assertRate(t, got["claude-opus-4-8"], 5, 25, 0.5, 6.25)
	assertRate(t, got["claude-sonnet-5-6"], 2, 10, 0.1, 2.5)
	assertRate(t, got["claude-sonnet-5-5"], 2, 10, 0.1, 2.5)
	assertRate(t, got["claude-sonnet-5"], 2, 10, 0.2, 2.5)
	// The over-100k Haiku row must not replace the standard tier.
	assertRate(t, got["claude-haiku-5-5"], 0.1, 0.5, 0.01, 0.125)
	assertRate(t, got["claude-haiku-4-5"], 1, 5, 0.1, 1.25)
	if r, ok := (OfficialRateCatalog{rates: got}).RateFor("claude-opus-5-6-xhigh"); !ok {
		t.Fatal("RateFor must peel claude-opus-5-6-xhigh to claude-opus-5-6")
	} else {
		assertRate(t, r, 4, 20, 0.2, 5)
	}
	if r, ok := (OfficialRateCatalog{rates: got}).RateFor("claude-opus-5-5-xhigh"); !ok {
		t.Fatal("RateFor must peel claude-opus-5-5-xhigh to claude-opus-5-5")
	} else {
		assertRate(t, r, 4, 20, 0.2, 5)
	}
	if r, ok := (OfficialRateCatalog{rates: got}).RateFor("claude-sonnet-5-6-high"); !ok {
		t.Fatal("RateFor must peel claude-sonnet-5-6-high to claude-sonnet-5-6")
	} else {
		assertRate(t, r, 2, 10, 0.1, 2.5)
	}
	if r, ok := (OfficialRateCatalog{rates: got}).RateFor("claude-sonnet-5-5-high"); !ok {
		t.Fatal("RateFor must peel claude-sonnet-5-5-high to claude-sonnet-5-5")
	} else {
		assertRate(t, r, 2, 10, 0.1, 2.5)
	}
	if r, ok := (OfficialRateCatalog{rates: got}).RateFor("claude-haiku-5-5-high"); !ok {
		t.Fatal("RateFor must peel claude-haiku-5-5-high to claude-haiku-5-5")
	} else {
		assertRate(t, r, 0.1, 0.5, 0.01, 0.125)
	}
	assertRate(t, got["claude-fable-5-2"], 8, 40, 0.2, 10)
	if r, ok := (OfficialRateCatalog{rates: got}).RateFor("claude-fable-5-2-xhigh"); !ok {
		t.Fatal("RateFor must peel claude-fable-5-2-xhigh to claude-fable-5-2")
	} else {
		assertRate(t, r, 8, 40, 0.2, 10)
	}
	if _, ok := got["claude-fable-5-2-xhigh"]; ok {
		t.Fatal("effort aliases must not be stored; lookup peels the suffix")
	}
	assertRate(t, got["claude-fable-5-1"], 10, 50, 0.25, 12.5)
	if r, ok := (OfficialRateCatalog{rates: got}).RateFor("claude-fable-5-1-xhigh"); !ok {
		t.Fatal("RateFor must peel claude-fable-5-1-xhigh to claude-fable-5-1")
	} else {
		assertRate(t, r, 10, 50, 0.25, 12.5)
	}
	if _, ok := got["claude-fable-5-1-xhigh"]; ok {
		t.Fatal("effort aliases must not be stored; lookup peels the suffix")
	}
	assertRate(t, got["claude-fable-5"], 10, 50, 1, 12.5)
	if _, ok := got["claude-mythos-5"]; ok {
		t.Fatal("mythos must be skipped")
	}
	if _, ok := got["claude-mythos-5-1"]; ok {
		t.Fatal("mythos 5.1 must be skipped")
	}
	if _, ok := got["claude-mythos-5-2"]; ok {
		t.Fatal("mythos 5.2 must be skipped")
	}
	if _, ok := got["claude-opus-4-1"]; ok {
		t.Fatal("retired opus 4.1 must be skipped")
	}
}

func TestApplyOfficialRatesOverwritesExisting(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.json")
	if err := os.WriteFile(path, []byte(`{
  "discordToken": "tok",
  "projects": {"app": {"path": "`+dir+`", "allowedUserIds": ["u1"]}},
  "channels": {"c1": "app"},
  "grokBin": "grok"
}
`), 0o600); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var cfg Config
	if err := json.Unmarshal(raw, &cfg); err != nil {
		t.Fatal(err)
	}
	cfg.ConfigPath = path
	cfg.DataDir = dir
	cfg.Model = "my-local-model"
	if err := cfg.SetModelRates(map[string]ModelRate{
		"grok-4.6":       {InputPerMTok: new(9.0)},
		"my-local-model": {InputPerMTok: new(0.1), OutputPerMTok: new(0.2)},
	}); err != nil {
		t.Fatal(err)
	}

	cat := OfficialRateCatalog{rates: map[string]ModelRate{}, sources: []string{"xAI", "Anthropic"}}
	mapsCopy := parseXAIRates([]byte(xaiFixture))
	for k, v := range mapsCopy {
		cat.rates[k] = v
	}
	for k, v := range parseAnthropicRates([]byte(anthropicFixture)) {
		cat.rates[k] = v
	}

	res, err := cfg.ApplyOfficialRates(cat)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(res.Updated, "grok-4.6") || !slices.Contains(res.Updated, "claude-opus-5") {
		t.Fatalf("updated=%v", res.Updated)
	}
	if slices.Contains(res.Updated, "my-local-model") {
		t.Fatalf("custom model overwritten: %v", res.Updated)
	}
	if !slices.Contains(res.Unmatched, "my-local-model") {
		t.Fatalf("unmatched=%v", res.Unmatched)
	}

	grok, ok := cfg.ModelRateFor("grok-4.6")
	if !ok || grok.InputPerMTok == nil || *grok.InputPerMTok != 2 {
		t.Fatalf("existing grok input not replaced: %+v", grok)
	}
	if grok.CacheWritePerMTok != nil {
		t.Fatalf("xAI has no cache write; stale cell must clear: %+v", grok)
	}
	custom, ok := cfg.ModelRateFor("my-local-model")
	if !ok || custom.InputPerMTok == nil || *custom.InputPerMTok != 0.1 {
		t.Fatalf("custom rate lost: %+v", custom)
	}
}

func TestFetchOfficialRatesPartialSourceFailure(t *testing.T) {
	xai := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("User-Agent") != officialRatesUserAgent {
			t.Errorf("User-Agent=%q", r.Header.Get("User-Agent"))
		}
		io.WriteString(w, xaiFixture)
	}))
	t.Cleanup(xai.Close)
	fail := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "nope", http.StatusBadGateway)
	}))
	t.Cleanup(fail.Close)

	cat, err := FetchOfficialRates(t.Context(), xai.Client(), OfficialRateURLs{
		XAI:       xai.URL,
		Anthropic: fail.URL,
	})
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(cat.sources, "xAI") || slices.Contains(cat.sources, "Anthropic") {
		t.Fatalf("sources=%v", cat.sources)
	}
	if len(cat.errors) == 0 || !strings.Contains(strings.Join(cat.errors, " "), "Anthropic") {
		t.Fatalf("errors=%v", cat.errors)
	}
	if _, ok := cat.RateFor("grok-4.6"); !ok {
		t.Fatal("xAI rates missing after partial failure")
	}
	if _, ok := cat.RateFor("claude-opus-5"); ok {
		t.Fatal("Anthropic must be absent")
	}

	allFail := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "nope", http.StatusBadGateway)
	}))
	t.Cleanup(allFail.Close)
	if _, err := FetchOfficialRates(t.Context(), allFail.Client(), OfficialRateURLs{
		XAI: allFail.URL, Anthropic: allFail.URL,
	}); err == nil {
		t.Fatal("every source failing must error")
	}
}

func TestParseUSDRate(t *testing.T) {
	for _, c := range []struct {
		in   string
		want float64
		ok   bool
	}{
		{"$2.00", 2, true},
		{"$10 / MTok", 10, true},
		{"$12.50 / MTok", 12.5, true},
		{"$0.5", 0.5, true},
		{"$0.25 / MTok1", 0.25, true},
		{"-", 0, false},
		{"", 0, false},
		{"n/a", 0, false},
	} {
		got := parseUSDRate(c.in)
		if !c.ok {
			if got != nil {
				t.Errorf("%q: got %v want unset", c.in, *got)
			}
			continue
		}
		if got == nil || *got != c.want {
			t.Errorf("%q: got %v want %v", c.in, got, c.want)
		}
	}
}

func assertRate(t *testing.T, r ModelRate, in, out, cacheRead, cacheWrite float64) {
	t.Helper()
	check := func(name string, p *float64, want float64) {
		t.Helper()
		if want < 0 {
			if p != nil {
				t.Fatalf("%s set, want unset: %v", name, *p)
			}
			return
		}
		if p == nil || *p != want {
			t.Fatalf("%s=%v want %v", name, p, want)
		}
	}
	check("input", r.InputPerMTok, in)
	check("output", r.OutputPerMTok, out)
	check("cacheRead", r.CacheReadPerMTok, cacheRead)
	check("cacheWrite", r.CacheWritePerMTok, cacheWrite)
}
