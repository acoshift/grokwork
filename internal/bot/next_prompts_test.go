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

func TestTakeNextPrompts(t *testing.T) {
	block := func(json string) string { return "```next-prompts\n" + json + "\n```" }
	for name, c := range map[string]struct {
		in, rest string
		next     []string
	}{
		"none":          {"Done.", "Done.", nil},
		"two":           {"Done.\n\n" + block(`["Merge it", "Add a test"]`) + "\n", "Done.", []string{"Merge it", "Add a test"}},
		"at most three": {block(`["a","b","c","d"]`), "", []string{"a", "b", "c"}},
		"cleaned":       {block(`["  Merge\nit ", "", "Merge it", "see /Users/me/app/x.go"]`), "", []string{"Merge it", "see [path]"}},
		"too long":      {block(`["` + strings.Repeat("ก", nextPromptRunes+1) + `", "ok"]`), "", []string{"ok"}},
		"empty":         {"A\n" + block(""), "A", nil},
		"broken":        {"A\n" + block(`["x"`), "A", nil},
		"no list":       {"A\n" + block(`{"a":1}`), "A", nil},
		"cut off":       {"A\n```next-prompts\n[\"x\", \"y", "A", nil},
		"in a line":     {"write ```next-prompts here", "write ```next-prompts here", nil},
		"text after it": {"A\n" + block(`["x"]`) + "\nSESSION_DONE: ok", "A\n\nSESSION_DONE: ok", []string{"x"}},
	} {
		if rest, next := takeNextPrompts(c.in); rest != c.rest || !slices.Equal(next, c.next) {
			t.Errorf("%s: rest=%q next=%q", name, rest, next)
		}
	}
}

// From the prompt to the history, with a CLI that answers as it was asked: nobody sees
// the block in the reply, and a run that failed suggests nothing.
func TestReplySuggestsWhatComesNext(t *testing.T) {
	b, _ := testAddressBot(t)
	t.Cleanup(func() { WaitIdleForTest(b, 5*time.Second) })
	dir := t.TempDir()
	seen := filepath.Join(dir, "prompt")
	reply := strings.ReplaceAll(strings.ReplaceAll("It is **done**.\n\n```next-prompts\n[\"Merge it\"]\n```", `"`, `\"`), "\n", `\n`)
	run := func(id string, e sessionstore.Entry, exit int) (text string, next []string, prompt string) {
		t.Helper()
		script := "#!/bin/sh\nwhile [ $# -gt 0 ]; do [ \"$1\" = --prompt-file ] && cat \"$2\" > " + seen + "; shift; done\ncat <<'EOF'\n" +
			fmt.Sprintf(`{"type":"text","data":"%s"}`, reply) + "\n" +
			`{"type":"end","sessionId":"s1","stopReason":"EndTurn","num_turns":1,"usage":{"input_tokens":1,"output_tokens":1,"total_tokens":2}}` + "\nEOF\n" + fmt.Sprintf("exit %d\n", exit)
		bin := filepath.Join(dir, "grok")
		if err := os.WriteFile(bin, []byte(script), 0o755); err != nil {
			t.Fatal(err)
		}
		b.cfg.GrokBin = bin
		e.Project, e.Origin = "app", SourceWeb
		if err := b.sessions.Set(id, e); err != nil {
			t.Fatal(err)
		}
		if _, err := b.StartContinue(ContinueOpts{ThreadID: id, Prompt: "fix it", Actor: Actor{ID: "u", DisplayName: "U"}}); err != nil {
			t.Fatal(err)
		}
		WaitIdleForTest(b, 5*time.Second)
		th, err := b.history.Get(id)
		if err != nil {
			t.Fatal(err)
		}
		raw, _ := os.ReadFile(seen)
		last := th.Turns[len(th.Turns)-1]
		return last.Response, last.Next, string(raw)
	}
	text, next, prompt := run("w_ok", sessionstore.Entry{}, 0)
	if text != "It is **done**." || !slices.Equal(next, []string{"Merge it"}) || strings.Count(prompt, nextPromptsPrompt) != 1 {
		t.Errorf("text=%q next=%q prompt:\n%s", text, next, prompt)
	}
	if text, next, _ := run("w_bad", sessionstore.Entry{}, 1); strings.Contains(text, "next-prompts") || next != nil {
		t.Errorf("failed run: text=%q next=%q", text, next)
	}
	if _, next, prompt := run("w_files", sessionstore.Entry{FilesOnly: true, Mode: ModeInvestigate}, 0); strings.Contains(prompt, "next-prompts") || next != nil {
		t.Errorf("a session that only reads files: next=%q", next)
	}
}

// Both blocks can be at the end of one reply.
func TestBlockFilterOfTwoKinds(t *testing.T) {
	in := "Found it.\n```case-summary\n{\"summary\":\"x\"}\n```\n\n```next-prompts\n[\"Fix it\"]\n```\n"
	for size := 1; size <= len(in); size++ {
		f := blockFilter{fences: []string{caseSummaryFence, nextPromptsFence}}
		var got strings.Builder
		for part := range slices.Chunk([]byte(in), size) {
			got.WriteString(f.Feed(string(part)))
		}
		got.WriteString(f.Rest())
		if strings.TrimSpace(got.String()) != "Found it." {
			t.Fatalf("in pieces of %d: %q", size, got.String())
		}
	}
	rest, next := takeNextPrompts(in)
	rest, d := takeCaseSummary(rest)
	if rest != "Found it." || d == nil || d.Summary != "x" || !slices.Equal(next, []string{"Fix it"}) {
		t.Fatalf("rest=%q next=%q d=%+v", rest, next, d)
	}
}
