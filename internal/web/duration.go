package web

import (
	"fmt"
	"strconv"
	"strings"
	"time"
)

// parseTimeoutMs accepts a duration with unit suffix (Go time.ParseDuration:
// "1h", "30m", "45s", "1h30m", "900000ms") or a bare integer as milliseconds
// (what config.json stores).
func parseTimeoutMs(raw string) (int, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return 0, fmt.Errorf("timeout is required")
	}
	if ms, err := strconv.Atoi(s); err == nil {
		return ms, nil
	}
	d, err := time.ParseDuration(s)
	if err != nil {
		return 0, fmt.Errorf("timeout must be a duration like 30m, 1h, or milliseconds")
	}
	if d < 0 {
		return 0, fmt.Errorf("timeout must be positive")
	}
	ms := int(d / time.Millisecond)
	if time.Duration(ms)*time.Millisecond != d {
		// Sub-millisecond remainder (e.g. 500µs) — not useful for run limits.
		return 0, fmt.Errorf("timeout must be at least 1ms resolution")
	}
	return ms, nil
}

// relativeAge renders a time.Time or RFC3339 timestamp as a coarse age ("2h ago").
func relativeAge(v any) string {
	var t time.Time
	switch x := v.(type) {
	case time.Time:
		t = x
	case *time.Time:
		if x == nil {
			return ""
		}
		t = *x
	case string:
		if x == "" {
			return ""
		}
		parsed, err := time.Parse(time.RFC3339, x)
		if err != nil {
			return x
		}
		t = parsed
	default:
		return ""
	}
	if t.IsZero() {
		return ""
	}
	d := time.Since(t)
	if d < 0 {
		d = 0
	}
	switch {
	case d < time.Minute:
		return "just now"
	case d < time.Hour:
		return strconv.Itoa(int(d.Minutes())) + "m ago"
	case d < 24*time.Hour:
		return strconv.Itoa(int(d.Hours())) + "h ago"
	default:
		return strconv.Itoa(int(d.Hours()/24)) + "d ago"
	}
}
