package grokrun

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/acoshift/grokwork/internal/quota"
)

func decodeRateLimits(t *testing.T, lines ...string) []quota.Update {
	t.Helper()
	var got []quota.Update
	_, err := decodeStream(strings.NewReader(strings.Join(lines, "\n")), claudeDriver{}, streamCallbacks{
		onRateLimit: func(u quota.Update) { got = append(got, u) },
	})
	if err != nil {
		t.Fatal(err)
	}
	return got
}

func TestClaudeRateLimitEvent(t *testing.T) {
	// Captured from claude 2.1.358.
	got := decodeRateLimits(t, `{"type":"rate_limit_event","rate_limit_info":{"status":"allowed","resetsAt":1798399800,"rateLimitType":"five_hour","overageStatus":"rejected","overageDisabledReason":"org_level_disabled","isUsingOverage":false,"unifiedWindows":{"five_hour":{"utilization":0.04,"resetsAt":1798399800,"status":"allowed"},"seven_day":{"utilization":0.1,"resetsAt":1798570800,"status":"allowed"}}},"session_id":"s"}`)
	if len(got) != 1 || got[0].Refused {
		t.Fatalf("updates=%+v", got)
	}
	want := []quota.Window{
		{Name: "five_hour", UsedPercent: 4, ResetsAt: time.Unix(1798399800, 0)},
		{Name: "seven_day", UsedPercent: 10, ResetsAt: time.Unix(1798570800, 0)},
	}
	if len(got[0].Windows) != 2 || got[0].Windows[0] != want[0] || got[0].Windows[1] != want[1] {
		t.Fatalf("windows=%+v", got[0].Windows)
	}
}

func TestClaudeRateLimitRefusals(t *testing.T) {
	got := decodeRateLimits(t,
		`{"type":"rate_limit_event","rate_limit_info":{"status":"rejected","resetsAt":1798399800,"rateLimitType":"five_hour"}}`,
		`{"type":"rate_limit_event","rate_limit_info":{"status":"rejected","resetsAt":1798399800,"rateLimitType":"seven_day_opus"}}`,
		`{"type":"rate_limit_event","rate_limit_info":{"status":"allowed_warning","rateLimitType":"seven_day","utilization":0.9,"resetsAt":1798570800}}`,
		`{"type":"rate_limit_event"}`,
	)
	if len(got) != 3 {
		t.Fatalf("updates=%+v", got)
	}
	if !got[0].Refused || got[0].ModelOnly || !got[0].RefusedUntil.Equal(time.Unix(1798399800, 0)) {
		t.Errorf("account refusal=%+v", got[0])
	}
	if !got[1].Refused || !got[1].ModelOnly {
		t.Errorf("model refusal=%+v", got[1])
	}
	if got[2].Refused || len(got[2].Windows) != 1 || got[2].Windows[0].UsedPercent != 90 {
		t.Errorf("event without windows=%+v", got[2])
	}
}

func TestGrokUsage(t *testing.T) {
	run := func(script string) (quota.Update, error) {
		bin := filepath.Join(t.TempDir(), "grok")
		if err := os.WriteFile(bin, []byte("#!/bin/sh\n"+script), 0o755); err != nil {
			t.Fatal(err)
		}
		return GrokUsage(t.Context(), CLI{Bin: bin, Env: []string{}})
	}
	u, err := run(`[ "$*" = "usage --json" ] || exit 9
echo '{"status":"ok","plan":"Ultra","period":"weekly","usedPercent":81.5,"resetsAt":"2026-12-29T06:23:27Z","payAsYouGo":{"mode":"unlimited","usedCents":0},"partialFailure":null}'`)
	if err != nil || len(u.Windows) != 1 {
		t.Fatalf("update=%+v err=%v", u, err)
	}
	if w := u.Windows[0]; w.Name != "weekly" || w.UsedPercent != 81.5 || w.ResetsAt.Format(time.RFC3339) != "2026-12-29T06:23:27Z" {
		t.Fatalf("window=%+v", w)
	}
	for name, script := range map[string]string{
		"not signed in": "echo 'not signed in' >&2; exit 1",
		"text":          "echo 'Usage limits are managed by your team.'",
		"other status":  `echo '{"status":"unavailable","usedPercent":0}'`,
		"no percent":    `echo '{"status":"ok","period":"weekly"}'`,
	} {
		if u, err := run(script); err == nil {
			t.Errorf("%s: want unknown, got %+v", name, u)
		}
	}
}
