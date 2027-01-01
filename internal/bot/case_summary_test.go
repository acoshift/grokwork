package bot

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/acoshift/grokwork/internal/sessionstore"
)

const summaryReply = "The retry makes a new key.\n\nSee `pay/key.go:12`.\n\n```case-summary\n" +
	`{"summary":"A retry charges twice.","evidence":["pay/key.go:12 makes a key for each try"],"nextActions":"Keep one key for each order","hypotheses":[]}` + "\n```\n"

func TestTakeCaseSummary(t *testing.T) {
	rest, d := takeCaseSummary(summaryReply)
	if rest != "The retry makes a new key.\n\nSee `pay/key.go:12`." || d == nil || d.Summary != "A retry charges twice." ||
		!slices.Equal(d.NextActions, []string{"Keep one key for each order"}) || d.Hypotheses != nil || d.UpdatedAt == "" {
		t.Fatalf("rest=%q d=%+v", rest, d)
	}
	block := func(json string) string { return "```case-summary\n" + json + "\n```" }
	for name, c := range map[string]struct{ in, rest, summary string }{
		"none":             {"Nothing new.", "Nothing new.", ""},
		"another block":    {"```json\n{\"summary\":\"x\"}\n```", "```json\n{\"summary\":\"x\"}\n```", ""},
		"broken":           {"Text\n" + block(`{"summary":`), "Text", ""},
		"cut off":          {"Text\n```case-summary\n{\"summary\":\"x", "Text", ""},
		"text after it":    {"A\n" + block(`{"summary":"x"}`) + "\nB", "A\n\nB", "x"},
		"two":              {block(`{"summary":"x"}`) + "\nmid\n" + block(`{"summary":"y"}`), "mid", "y"},
		"nothing else":     {block(`{"summary":"x"}`), "x", "x"},
		"no summary in it": {"A\n" + block(`{"evidence":["x"]}`), "A", ""},
		"a path of ours":   {"A\n" + block(`{"summary":"see /Users/me/app/pay.go now"}`), "A", "see [path] now"},
		"inside a line":    {"write ```case-summary here", "write ```case-summary here", ""},
	} {
		rest, d := takeCaseSummary(c.in)
		got := ""
		if d != nil {
			got = d.Summary
		}
		if rest != c.rest || got != c.summary {
			t.Errorf("%s: rest=%q summary=%q", name, rest, got)
		}
	}
	line := `"` + strings.Repeat("ก", 500) + `"`
	_, d = takeCaseSummary(block(`{"summary":"` + strings.Repeat("ก", 5000) + `","evidence":[` + strings.Repeat(line+",", 15) + line + `]}`))
	if d == nil {
		t.Fatal("refused")
	}
	if len([]rune(d.Summary)) > caseSummaryRunes+1 || len(d.Evidence) != caseSummaryItems || len([]rune(d.Evidence[0])) > caseSummaryLine+1 {
		t.Errorf("too much is kept: %d runes, %d items", len([]rune(d.Summary)), len(d.Evidence))
	}
}

// However the reply is cut into pieces, nobody sees any of the block, and nothing else is lost.
func TestBlockFilter(t *testing.T) {
	for _, c := range []struct{ in, want string }{
		{summaryReply, "The retry makes a new key.\n\nSee `pay/key.go:12`.\n\n\n"},
		{summaryReply + "Bye.", "The retry makes a new key.\n\nSee `pay/key.go:12`.\n\n\nBye."},
		{"```case-summary\n{}\n```", ""},
		{"```go\nx := 1\n```\n```case-summ", "```go\nx := 1\n```\n```case-summ"},
		{"a ```case-summary b", "a ```case-summary b"},
		{"cut\n```case-summary\n{\"summary\":\"a ``` b", "cut\n"},
		{"ก\n``", "ก\n``"},
	} {
		for size := 1; size <= len(c.in); size++ {
			f := blockFilter{fences: []string{caseSummaryFence}}
			var got strings.Builder
			for part := range slices.Chunk([]byte(c.in), size) {
				shown := f.Feed(string(part))
				if strings.Contains(c.in, caseSummaryFence+"\n") && strings.Contains(shown, "case-summary") {
					t.Fatalf("size %d shows the block: %q", size, shown)
				}
				got.WriteString(shown)
			}
			got.WriteString(f.Rest())
			if got.String() != c.want {
				t.Fatalf("%q in pieces of %d: %q", c.in, size, got.String())
			}
		}
	}
	f := blockFilter{fences: []string{caseSummaryFence}}
	if got := f.Feed("One line"); got != "One line" {
		t.Errorf("held back %q", got)
	}
}

func TestCaseSummaryKeepsWhatPeopleWrote(t *testing.T) {
	b, _ := testBotSessions(t)
	if err := b.sessions.Set("w_1", sessionstore.Entry{Mode: "case", Dossier: &sessionstore.Dossier{
		Summary: "old", Hypotheses: []string{"not true any more"}, NextActions: []string{escalateNotePrefix + "call them today", "old idea"},
	}}); err != nil {
		t.Fatal(err)
	}
	b.storeCaseSummary("w_1", &sessionstore.Dossier{Summary: "new", NextActions: []string{"refund"}})
	e, _ := b.sessions.Get("w_1")
	if d := e.Dossier; d.Summary != "new" || d.Hypotheses != nil || !slices.Equal(d.NextActions, []string{escalateNotePrefix + "call them today", "refund"}) {
		t.Errorf("%+v", d)
	}
	p := caseSummaryPrompt(e.Dossier)
	if !strings.Contains(p, `"summary":"new"`) || strings.Contains(p, "call them today") {
		t.Errorf("prompt=%s", p)
	}
}

// From the prompt to the page, with a CLI that answers as it was asked.
func TestInvestigatedCaseGetsItsSummary(t *testing.T) {
	b, _ := testAddressBot(t)
	dir := t.TempDir()
	seen := filepath.Join(dir, "prompt")
	reply := strings.ReplaceAll(strings.ReplaceAll(summaryReply, `\`, `\\`), `"`, `\"`)
	half := strings.Index(reply, "summary")
	line := func(s string) string { return strings.ReplaceAll(s, "\n", `\n`) }
	script := "#!/bin/sh\nwhile [ $# -gt 0 ]; do [ \"$1\" = --prompt-file ] && cat \"$2\" >> " + seen + "; shift; done\ncat <<'EOF'\n" +
		fmt.Sprintf(`{"type":"text","data":"%s"}`, line(reply[:half])) + "\n" + fmt.Sprintf(`{"type":"text","data":"%s"}`, line(reply[half:])) + "\n" +
		`{"type":"end","sessionId":"s1","stopReason":"EndTurn","num_turns":1,"usage":{"input_tokens":1,"output_tokens":1,"total_tokens":2}}` + "\nEOF\n"
	bin := filepath.Join(dir, "grok")
	if err := os.WriteFile(bin, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	b.cfg.GrokBin = bin
	ended := func(res FixStartResult, err error) (sessionstore.Entry, string) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
		for range 1000 {
			if th, err := b.history.Get(res.ThreadID); err == nil && len(th.Turns) > 0 && !b.threadBusy(res.ThreadID) {
				e, _ := b.sessions.Get(res.ThreadID)
				return e, th.Turns[0].Response
			}
			time.Sleep(10 * time.Millisecond)
		}
		t.Fatal("the run did not end")
		return sessionstore.Entry{}, ""
	}
	e, response := ended(b.StartCase(StartCaseOpts{Project: "app", Title: "Charged twice", Notes: "Order 9313", Actor: Actor{ID: "u1"}}))
	prompt, _ := os.ReadFile(seen)
	if !strings.Contains(string(prompt), caseSummaryFence) {
		t.Fatalf("the agent is not asked: %s", prompt)
	}
	if e.Dossier == nil || e.Dossier.Summary != "A retry charges twice." {
		t.Fatalf("dossier=%+v", e.Dossier)
	}
	if strings.Contains(response, "case-summary") || !strings.Contains(response, "pay/key.go:12") {
		t.Errorf("response=%q", response)
	}

	// Without a case there is no page for it.
	_ = os.Remove(seen)
	res, err := b.StartWebTask(StartWebTaskOpts{Project: "app", Prompt: "Look into it", Mode: ModeInvestigate, Actor: Actor{ID: "u1"}, WebNative: true})
	if err != nil {
		t.Fatal(err)
	}
	ended(FixStartResult{ThreadID: res.ThreadID}, nil)
	if prompt, _ := os.ReadFile(seen); len(prompt) == 0 || strings.Contains(string(prompt), caseSummaryFence) {
		t.Errorf("an investigation without a case is asked too: %s", prompt)
	}
}
