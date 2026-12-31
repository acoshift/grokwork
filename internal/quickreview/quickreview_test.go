package quickreview

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/acoshift/grokwork/internal/history"
)

func TestPromptLeavesOutWhatDoesNotFit(t *testing.T) {
	line := strings.Repeat("x", 99) + "\n"
	prompt, unread := Prompt(Change{
		Title: "Pay twice", Base: "main",
		Files: []File{
			{Path: "small.go", Patch: "SMALL\n"},
			{Path: "big.go", Patch: "BIG-START\n" + strings.Repeat(line, 1000) + "BIG-END\n"},
			{Path: "go.sum", Patch: "LOCKFILE\n", Skip: true},
			{Path: "logo.png"},
		},
	})
	for _, want := range []string{"Title: Pay twice", "- logo.png", "- go.sum", "SMALL", "BIG-START", "the rest of this file is left out", "You do not see all"} {
		if !strings.Contains(prompt, want) {
			t.Errorf("prompt lacks %q", want)
		}
	}
	for _, no := range []string{"BIG-END", "LOCKFILE"} {
		if strings.Contains(prompt, no) {
			t.Errorf("prompt has %q", no)
		}
	}
	if !slices.Equal(unread, []string{"big.go", "go.sum"}) {
		t.Errorf("unread=%v", unread)
	}

	var many []File
	for range 20 {
		many = append(many, File{Path: "f.go", Patch: strings.Repeat(line, 300)})
	}
	if prompt, unread := Prompt(Change{Files: many}); len(prompt) > maxPatchBytes+20_000 || len(unread) == 0 {
		t.Errorf("prompt of %d bytes, %d unread", len(prompt), len(unread))
	}
}

func TestParse(t *testing.T) {
	files := []string{"pay.go"}
	got, err := Parse("Here you go:\n```json\n"+`{
		"summary": " Refunds  go\nout once. ", "check": ["Try a refund", ""],
		"findings": [
			{"severity": "low", "file": "pay.go", "line": "7", "title": "small"},
			{"severity": "HIGH", "file": "pay.go", "line": 12, "title": "Refund twice", "detail": "When it retries."},
			{"severity": "scary", "file": "/etc/passwd", "line": 3, "title": "elsewhere"},
			{"severity": "high", "title": ""}
		],
		"deepReview": true, "deepReason": "money", "more": 1
	}`+"\n```", files)
	if err != nil {
		t.Fatal(err)
	}
	want := []Finding{
		{Severity: High, File: "pay.go", Line: 12, Title: "Refund twice", Detail: "When it retries."},
		{Severity: Medium, Title: "elsewhere"},
		{Severity: Low, File: "pay.go", Line: 7, Title: "small"},
	}
	if got.Summary != "Refunds go out once." || !slices.Equal(got.Check, []string{"Try a refund"}) || !slices.Equal(got.Findings, want) || got.DeepReason != "money" {
		t.Fatalf("got %+v", got)
	}

	for _, bad := range []string{"", "I cannot do that.", "{}", `{"summary": 3}`, `{"findings": []}`, "}{"} {
		if _, err := Parse(bad, files); err == nil {
			t.Errorf("%q was taken for a review", bad)
		}
	}
	long, err := Parse(`{"summary":"`+strings.Repeat("ก", 5000)+`","findings":[`+strings.Repeat(`{"title":"t"},`, 50)+`{"title":"t"}]}`, nil)
	if err != nil || len([]rune(long.Summary)) != maxText || len(long.Findings) != maxFindings {
		t.Fatalf("not cut: %d runes, %d findings, %v", len([]rune(long.Summary)), len(long.Findings), err)
	}
}

func TestStoreKeepsRecordsAndUsage(t *testing.T) {
	dir := t.TempDir()
	s, err := New(dir)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	pr, old := PR{"app", "acme", "app", 1}, PR{"app", "acme", "app", 2}
	set := func(pr PR, at time.Time) {
		if err := s.Update(pr, now, func(r *Record) {
			r.HeadSHA, r.At, r.Review = "abc", at, Review{Summary: "s", Findings: []Finding{{Severity: High, Title: "t"}}}
		}); err != nil {
			t.Fatal(err)
		}
	}
	set(old, now.Add(-keep-time.Hour))
	set(pr, now)
	r, _ := s.Get(pr)
	r.Review.Findings[0].Title = "changed by a caller"
	if err := s.AddTurns(now, "app", history.Turn{Agent: "claude", Model: "claude-haiku-5-5", Usage: &history.Usage{InputTokens: 5}}); err != nil {
		t.Fatal(err)
	}

	if s, err = New(dir); err != nil {
		t.Fatal(err)
	}
	if _, ok := s.Get(old); ok {
		t.Error("an old record was kept")
	}
	if r, ok := s.Get(PR{"APP", "Acme", "app", 1}); !ok || r.Review.Findings[0].Title != "t" || r.High() != 1 {
		t.Errorf("record=%+v ok=%v", r, ok)
	}
	if _, ok := s.Get(PR{"other", "acme", "app", 1}); ok {
		t.Error("another project reads the record")
	}
	var turns []history.Turn
	if err := s.Walk(func(th history.Thread) error { turns = append(turns, th.Turns...); return nil }); err != nil {
		t.Fatal(err)
	}
	if len(turns) != 1 || turns[0].Project != "app" || turns[0].Model != "claude-haiku-5-5" || turns[0].Usage.InputTokens != 5 {
		t.Fatalf("turns=%+v", turns)
	}
}

// A file that is cut gets a note, which can take the last of the room. The files
// after it are then left out, and must not make the room negative.
func TestPromptWhenCutFileUsesAllRoom(t *testing.T) {
	line := strings.Repeat("x", 99) + "\n"
	var c Change
	for i := range 5 {
		c.Files = append(c.Files, File{Path: fmt.Sprintf("big%d.go", i), Patch: strings.Repeat(line, 1000)})
	}
	c.Files = append(c.Files, File{Path: "last.go", Patch: strings.Repeat(line, 20)})
	// Every size of the first file, so that the room ends at each point of a line.
	for n := range 200 {
		c.Files[0].Patch = strings.Repeat("y", n) + "\n" + strings.Repeat(line, 100)
		prompt, unread := Prompt(c)
		if !slices.Contains(unread, "last.go") {
			t.Fatalf("n=%d: unread=%v", n, unread)
		}
		if len(prompt) > maxPatchBytes+10<<10 {
			t.Fatalf("n=%d: the prompt has %d bytes", n, len(prompt))
		}
	}
}
