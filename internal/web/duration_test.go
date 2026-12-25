package web

import "testing"

func TestParseTimeoutMs(t *testing.T) {
	ok := []struct {
		in   string
		want int
	}{
		{"1h", 3_600_000},
		{"30m", 1_800_000},
		{"15m", 900_000},
		{"45s", 45_000},
		{"1h30m", 5_400_000},
		{"90m", 5_400_000},
		{"1200000", 1_200_000}, // bare ms (legacy)
		{"  1h  ", 3_600_000},
		{"900000ms", 900_000},
		{"1.5h", 5_400_000},
	}
	for _, tc := range ok {
		got, err := parseTimeoutMs(tc.in)
		if err != nil {
			t.Errorf("parseTimeoutMs(%q): %v", tc.in, err)
			continue
		}
		if got != tc.want {
			t.Errorf("parseTimeoutMs(%q)=%d want %d", tc.in, got, tc.want)
		}
	}

	bad := []string{"", "   ", "abc", "1 hour", "-5m", "1x"}
	for _, in := range bad {
		if _, err := parseTimeoutMs(in); err == nil {
			t.Errorf("parseTimeoutMs(%q): want error", in)
		}
	}
}
