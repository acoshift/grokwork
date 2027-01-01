package grokrun

import (
	"strings"
	"testing"
)

func TestClaudeCompactAt(t *testing.T) {
	for at, want := range map[int]string{0: "", 50_000: "", MinCompactAt: "100000", 300_000: "300000"} {
		if got := argValue(claudeArgs(Options{CompactAt: at}), "--autocompact"); got != want {
			t.Errorf("%d: %q, want %q", at, got, want)
		}
	}
}

func TestClaudeSaysThatItCompacted(t *testing.T) {
	// Captured from claude 2.1.358.
	const lines = `{"type":"system","subtype":"status","status":"compacting","session_id":"s"}
{"type":"system","subtype":"compact_boundary","session_id":"s","compact_metadata":{"trigger":"auto","pre_tokens":104859,"post_tokens":1169,"duration_ms":3992}}
{"type":"result","subtype":"success","result":"PELICAN-42","session_id":"s","num_turns":1}
`
	n := 0
	out, err := decodeStream(strings.NewReader(lines), claudeDriver{}, streamCallbacks{onCompact: func() { n++ }})
	if err != nil || n != 1 || out.Text != "PELICAN-42" {
		t.Fatalf("n=%d text=%q err=%v", n, out.Text, err)
	}
	if _, err := decodeStream(strings.NewReader(lines), claudeDriver{}, streamCallbacks{}); err != nil {
		t.Fatal(err)
	}
}
