package grokrun

import (
	"encoding/json/v2"
	"fmt"
	"strings"
	"testing"
)

func TestAntigravityFileLinks(t *testing.T) {
	const cwd = "/srv/data/w_1"
	for in, want := range map[string]string{
		"Fixed `Add` in [calc.go](file:///srv/data/w_1/calc.go#L4).":                   "Fixed `Add` in `calc.go:4`.",
		"[`calc.go`](file:///srv/data/w_1/a/calc.go#L5-L9) and more":                   "`a/calc.go:5-9` and more",
		"[calc.go:4](file:///srv/data/w_1/calc.go#L4)":                                 "`calc.go:4`",
		"see [the Add function](file:///srv/data/w_1/calc.go#L4), then":                "see the Add function (`calc.go:4`), then",
		"[page](file:///srv/data/w_1/routes/(app)/+page.svelte)":                       "page (`routes/(app)/+page.svelte`)",
		"[a b.txt](<file:///srv/data/w_1/a%20b.txt>)|[x y](file:///srv/data/w_1/z.go)": "`a b.txt`|x y (`z.go`)",
		"open file:///srv/data/w_1/calc.go now":                                        "open calc.go now",
		"[notes.md](file:///Users/someone/secret/notes.md)":                            "`notes.md`",
		"[up.go](file:///srv/data/w_1/../other/up.go)":                                 "`up.go`",
		"[docs](https://example.com/a) and x[1] [ ] todo [ref]: text":                  "[docs](https://example.com/a) and x[1] [ ] todo [ref]: text",
		"an open [link](file:///srv/data/w_1/calc.go":                                  "an open [link](calc.go",
		"line one\n[calc.go](file:///srv/data/w_1/calc.go)\n\nline two\n":              "line one\n`calc.go`\n\nline two\n",
	} {
		// However the text is cut into pieces, the result is the same.
		for _, size := range []int{1, 3, 7, 1000} {
			lines := []string{`{"event":"init","conversation_id":"c"}`}
			for rest := in; rest != ""; {
				n := min(size, len(rest))
				piece, err := json.Marshal(rest[:n])
				if err != nil {
					t.Fatal(err)
				}
				lines = append(lines, fmt.Sprintf(`{"event":"step_update","step_update":{"conversation_id":"c","step_index":1,"step_type":"agent_response","text_delta":%s}}`, piece))
				rest = rest[n:]
			}
			var shown strings.Builder
			cb := streamCallbacks{cwd: cwd, onText: func(s string) {
				if strings.Contains(s, "/srv/") || strings.Contains(s, "/Users/") {
					t.Errorf("a local path was shown: %q", s)
				}
				shown.WriteString(s)
			}}
			if out := decodeAntigravity(t, lines, cb); out.Text != want || shown.String() != want {
				t.Errorf("size %d: %q\n got %q\nshown %q\nwant %q", size, in, out.Text, shown.String(), want)
			}
		}
	}

	// Text of the next step does not get in front of what was kept back.
	out := decodeAntigravity(t, []string{
		`{"event":"init","conversation_id":"c"}`,
		`{"event":"step_update","step_update":{"conversation_id":"c","step_index":1,"step_type":"agent_response","text_delta":"first"}}`,
		`{"event":"step_update","step_update":{"conversation_id":"c","step_index":2,"step_type":"agent_response","text_delta":"second"}}`,
		`{"event":"result","result":{"conversation_id":"c","status":"SUCCESS","response":"second"}}`,
	}, streamCallbacks{cwd: cwd})
	if out.Text != "first\n\nsecond" {
		t.Errorf("text=%q", out.Text)
	}
}
