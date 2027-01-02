package grokrun

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/acoshift/grokwork/internal/quota"
)

func TestClaudeUsage(t *testing.T) {
	bin := filepath.Join(t.TempDir(), "claude")
	ask := func(answer string) (quota.Update, error) {
		t.Helper()
		script := "#!/bin/sh\ngrep -q '\"subtype\":\"get_usage\"' || exit 3\ncat <<'EOF'\n" + answer + "\nEOF\n"
		if err := os.WriteFile(bin, []byte(script), 0o755); err != nil {
			t.Fatal(err)
		}
		return ClaudeUsage(t.Context(), CLI{Agent: AgentClaude, Bin: bin})
	}

	// From CLI 2.1.358, shortened.
	u, err := ask(`{"type":"system","subtype":"init"}
{"type":"control_response","response":{"subtype":"success","request_id":"usage","response":{"subscription_type":"max","rate_limits_available":true,"rate_limits":{"five_hour":{"utilization":7,"utilization_precise":6.3,"resets_at":"2027-01-02T16:20:00+00:00","locked_reason":null},"seven_day":{"utilization":49,"resets_at":"2027-01-05T19:00:00+00:00"},"seven_day_opus":null}}}}`)
	if err != nil {
		t.Fatal(err)
	}
	if len(u.Windows) != 2 || u.Windows[0].Name != "five_hour" || u.Windows[0].UsedPercent != 7 ||
		u.Windows[1].Name != "seven_day" || u.Windows[1].UsedPercent != 49 ||
		!u.Windows[1].ResetsAt.Equal(time.Date(2027, 1, 5, 19, 0, 0, 0, time.UTC)) {
		t.Fatalf("windows=%+v", u.Windows)
	}

	// A window that has not begun has no reset time.
	u, err = ask(`{"type":"control_response","response":{"response":{"rate_limits":{"five_hour":{"utilization":0,"resets_at":null},"seven_day":null}}}}`)
	if err != nil || len(u.Windows) != 1 || !u.Windows[0].ResetsAt.IsZero() {
		t.Fatalf("windows=%+v err=%v", u.Windows, err)
	}

	for name, answer := range map[string]string{
		"no plan":   `{"type":"control_response","response":{"subtype":"success","response":{"rate_limits_available":false,"rate_limits":null}}}`,
		"older CLI": `{"type":"control_response","response":{"subtype":"error","error":"Unsupported control request subtype: get_usage"}}`,
		"no answer": `{"type":"system","subtype":"init"}`,
	} {
		if u, err := ask(answer); err == nil {
			t.Errorf("%s: %+v, want an error", name, u)
		}
	}
}
