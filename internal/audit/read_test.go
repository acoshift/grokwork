package audit

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

var base = time.Date(2026, 7, 20, 12, 0, 0, 0, time.UTC)

func testLog(t *testing.T) *Logger {
	t.Helper()
	l, err := New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return l
}

func add(t *testing.T, l *Logger, at time.Time, actor string) {
	t.Helper()
	if err := l.Append(Event{Time: at, Action: ActionSessionStart, Actor: actor, OK: true}); err != nil {
		t.Fatal(err)
	}
}

func writeDay(t *testing.T, l *Logger, day, text string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(l.Dir(), day+".jsonl"), []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
}

func read(t *testing.T, l *Logger, q Query) Page {
	t.Helper()
	if q.Limit == 0 {
		q.Limit = 100
	}
	p, err := l.Read(t.Context(), q)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func actors(p Page) string {
	var out []string
	for _, r := range p.Rows {
		out = append(out, r.Actor)
	}
	return strings.Join(out, " ")
}

func line(actor string) string {
	return `{"time":"2026-07-20T12:00:00Z","action":"session.start","actor":"` + actor + `","ok":true}`
}

func TestReadPagesWhileRowsArrive(t *testing.T) {
	l := testLog(t)
	var want []string
	for i := range 23 {
		// Three days with a gap between them, and rows of different length.
		at := base.AddDate(0, 0, []int{0, 3, 4}[i/8]).Add(time.Duration(i) * time.Minute)
		name := fmt.Sprintf("a%02d%s", i, strings.Repeat("x", i*7))
		add(t, l, at, name)
		want = append(want, name)
	}
	slices.Reverse(want)

	var got []string
	cur := ""
	for page := range 100 {
		p := read(t, l, Query{Cursor: cur, Limit: 4})
		for _, r := range p.Rows {
			got = append(got, r.Actor)
		}
		// Two more arrive after every page, on the newest day and on a later one.
		add(t, l, base.AddDate(0, 0, 4).Add(time.Hour), "late")
		add(t, l, base.AddDate(0, 0, 5+page), "later")
		if cur = p.Next; cur == "" {
			break
		}
	}
	if !slices.Equal(got, want) {
		t.Errorf("got  %v\nwant %v", got, want)
	}
}

func TestReadLimitsTime(t *testing.T) {
	l := testLog(t)
	for i, name := range []string{"a", "b", "c", "d"} {
		add(t, l, base.AddDate(0, 0, i), name)
	}
	for _, tt := range []struct {
		name string
		q    Query
		want string
	}{
		{"all", Query{}, "d c b a"},
		{"since is included", Query{Since: base.AddDate(0, 0, 2)}, "d c"},
		{"before is not", Query{Before: base.AddDate(0, 0, 2)}, "b a"},
		{"part of a day", Query{Since: base.AddDate(0, 0, 1).Add(time.Second), Before: base.AddDate(0, 0, 3).Add(time.Second)}, "d c"},
		{"nothing", Query{Since: base.AddDate(1, 0, 0)}, ""},
		{"match", Query{Match: func(e Event) bool { return e.Actor == "b" }}, "b"},
	} {
		p := read(t, l, tt.q)
		if got := actors(p); got != tt.want || p.Next != "" || p.Limited {
			t.Errorf("%s: %q next=%q limited=%v, want %q", tt.name, got, p.Next, p.Limited, tt.want)
		}
	}
}

// One damaged line costs that line and nothing around it.
func TestReadSkipsDamagedLines(t *testing.T) {
	huge := `{"time":"2026-07-20T12:00:00Z","action":"session.start","actor":"huge","error":"` + strings.Repeat("y", maxLine+readChunk) + `","ok":true}`
	long := strings.Replace(line("long"), `"ok":true`, `"error":"`+strings.Repeat("z", readChunk*2)+`","ok":false`, 1)
	for _, tt := range []struct {
		name, text, want string
		bad              int
	}{
		{"empty file", "", "", 0},
		{"no line break at the end", line("a") + "\n" + line("b"), "b a", 0},
		{"cut off at the end", line("a") + "\n" + line("b")[:40], "a", 1},
		{"cut off, then written after", line("a") + "\n" + line("b")[:40] + line("c") + "\n" + line("d") + "\n", "d a", 1},
		{"not JSON, no event, and blank", line("a") + "\nnonsense\n\n{}\nnull\n[1]\n  \n" + line("b") + "\n", "b a", 4},
		{"Windows line breaks", line("a") + "\r\n" + line("b") + "\r\n", "b a", 0},
		{"longer than a chunk", line("a") + "\n" + long + "\n" + line("b") + "\n", "b long a", 0},
		{"too long", line("a") + "\n" + huge + "\n" + line("b") + "\n", "b a", 1},
		{"too long and first", huge + "\n" + line("b") + "\n", "b", 1},
	} {
		t.Run(tt.name, func(t *testing.T) {
			l := testLog(t)
			writeDay(t, l, "2026-07-20", tt.text)
			writeDay(t, l, "2026-07-10", line("old")+"\n")
			p := read(t, l, Query{})
			if want := strings.TrimSpace(tt.want + " old"); actors(p) != want || p.Unreadable != tt.bad {
				t.Errorf("got %q, %d unreadable; want %q, %d", actors(p), p.Unreadable, want, tt.bad)
			}
		})
	}
}

func TestReadStopsAtTheScanLimit(t *testing.T) {
	l := testLog(t)
	add(t, l, base, "wanted")
	filler := strings.Repeat(line(strings.Repeat("f", 900))+"\n", 2000) // about 2 MB
	writeDay(t, l, "2026-07-21", filler)
	writeDay(t, l, "2026-07-22", filler)

	q := Query{Match: func(e Event) bool { return e.Actor == "wanted" }, Scan: 1}
	p := read(t, l, q)
	if len(p.Rows) != 0 || !p.Limited || p.Next == "" || p.Reached.IsZero() {
		t.Fatalf("rows=%d limited=%v next=%q reached=%v", len(p.Rows), p.Limited, p.Next, p.Reached)
	}
	rounds := 1
	for ; p.Limited && rounds < 100; rounds++ {
		q.Cursor = p.Next
		p = read(t, l, q)
	}
	if actors(p) != "wanted" || p.Next != "" {
		t.Errorf("after %d reads: %q next=%q", rounds, actors(p), p.Next)
	}
	if rounds < 5 {
		t.Errorf("4 MB took %d reads of about half a megabyte", rounds)
	}
	if p := read(t, l, Query{Match: q.Match}); p.Limited || actors(p) != "wanted" {
		t.Errorf("the default limit: %q limited=%v", actors(p), p.Limited)
	}
}

// A line longer than one read may look at must not stop the paging.
func TestReadGetsPastAnEndlessLine(t *testing.T) {
	l := testLog(t)
	writeDay(t, l, "2026-07-20", line("a")+"\n"+strings.Repeat("x", 5*maxLine)+"\n"+line("b")+"\n")
	var got []string
	q := Query{Limit: 10, Scan: 1}
	for range 20 {
		p := read(t, l, q)
		for _, r := range p.Rows {
			got = append(got, r.Actor)
		}
		if q.Cursor = p.Next; q.Cursor == "" {
			break
		}
	}
	if !slices.Equal(got, []string{"b", "a"}) || q.Cursor != "" {
		t.Errorf("got %v, next %q", got, q.Cursor)
	}
}

func TestReadManyEmptyFilesComeToAnEnd(t *testing.T) {
	l := testLog(t)
	for i := range 300 {
		writeDay(t, l, base.AddDate(0, 0, i).Format(dayLayout), "")
	}
	p := read(t, l, Query{Scan: 1})
	if !p.Limited || p.Next == "" {
		t.Errorf("limited=%v next=%q", p.Limited, p.Next)
	}
	if p = read(t, l, Query{Scan: 1, Cursor: p.Next}); p.Next == "" && p.Limited {
		t.Errorf("limited without a way on")
	}
}

// Nothing in a request names a file: only real days are opened, and never through
// a link that leaves the folder.
func TestReadOpensOnlyDayFiles(t *testing.T) {
	l := testLog(t)
	add(t, l, base, "a")
	outside := filepath.Join(t.TempDir(), "secret.jsonl")
	if err := os.WriteFile(outside, []byte(line("secret")+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"2026-07-19.jsonl", "notes.jsonl"} {
		if err := os.Symlink(outside, filepath.Join(l.Dir(), name)); err != nil {
			t.Fatal(err)
		}
	}
	writeDay(t, l, "2026-13-45", line("b")+"\n")
	writeDay(t, l, "other", line("c")+"\n")
	if err := os.Mkdir(filepath.Join(l.Dir(), "2026-07-18.jsonl"), 0o700); err != nil {
		t.Fatal(err)
	}
	if p := read(t, l, Query{}); actors(p) != "a" {
		t.Errorf("read %q", actors(p))
	}
	for _, id := range []string{"2026-07-19.0", "2026-07-18.0", "2020-01-01.0", "2026-07-20.999999"} {
		if _, ok, err := l.Get(id, nil); ok || err != nil {
			t.Errorf("Get(%q) = %v, %v", id, ok, err)
		}
	}
	for _, cur := range []string{"x", "2026-07-20", "2026-07-20.", "2026-07-20.-1", "2026-07-20.+1", "2026-07-20.1x", "2026-7-20.0", "2026-02-30.0", "../2026-07-20.0", "../../config.0", "2026-07-20/../../x.0", "2026-07-20.99999999999999999999"} {
		if _, err := l.Read(t.Context(), Query{Cursor: cur, Limit: 1}); !errors.Is(err, ErrBadCursor) {
			t.Errorf("Read(%q): %v", cur, err)
		}
		if _, ok, err := l.Get(cur, nil); ok || !errors.Is(err, ErrBadCursor) {
			t.Errorf("Get(%q) = %v, %v", cur, ok, err)
		}
	}
	// A place past the end, or for a day without a file, is no error.
	if p := read(t, l, Query{Cursor: "2026-07-20.999999"}); actors(p) != "a" {
		t.Errorf("past the end: %q", actors(p))
	}
	if p := read(t, l, Query{Cursor: "2026-07-25.10"}); actors(p) != "a" {
		t.Errorf("missing day: %q", actors(p))
	}
}

func TestGetReturnsOneRow(t *testing.T) {
	l := testLog(t)
	for _, name := range []string{"a", "b", "c"} {
		add(t, l, base, name)
	}
	for _, want := range read(t, l, Query{}).Rows {
		got, ok, err := l.Get(want.ID, nil)
		if err != nil || !ok || got.Actor != want.Actor || got.ID != want.ID {
			t.Errorf("Get(%q) = %+v, %v, %v", want.ID, got, ok, err)
		}
	}
	// A row can hold text that looks like a row. Only a line start is one.
	inner := line("planted")
	text := `{"time":"2026-07-21T12:00:00Z","action":"x.y","actor":"real","detail":{"n":` + inner + `},"ok":true}` + "\n"
	writeDay(t, l, "2026-07-21", text)
	if _, ok, _ := l.Get(cursor("2026-07-21", int64(strings.Index(text, inner))), nil); ok {
		t.Error("read a row from inside another")
	}
}

// Rows from before Append removed paths, and values it does not look into.
func TestReadRemovesPaths(t *testing.T) {
	l := testLog(t)
	writeDay(t, l, "2026-07-20", `{"time":"2026-07-20T12:00:00Z","action":"git.fetch","actor":"/Users/someone/x","ok":false,`+
		`"error":"fatal: /Users/someone/code/app","detail":{"dir":"/exotic/place/app/x.go","list":["/home/someone/y",7],"deep":{"/tmp/k":{"p":"/private/tmp/z"}},"url":"https://github.com/o/r/pull/7"}}`+"\n")
	roots := []string{"/exotic/place"}
	p := read(t, l, Query{Roots: roots})
	one, ok, err := l.Get(p.Rows[0].ID, roots)
	if err != nil || !ok {
		t.Fatal(ok, err)
	}
	for _, row := range []Row{p.Rows[0], one} {
		text := fmt.Sprint(row)
		for _, leak := range []string{"someone", "exotic", "/tmp", "private"} {
			if strings.Contains(text, leak) {
				t.Errorf("%q in %s", leak, text)
			}
		}
		if row.Detail["url"] != "https://github.com/o/r/pull/7" {
			t.Errorf("url = %v", row.Detail["url"])
		}
	}
}

func TestReadWithoutALog(t *testing.T) {
	var none *Logger
	if p, err := none.Read(t.Context(), Query{}); err != nil || len(p.Rows) != 0 {
		t.Error(p, err)
	}
	l := testLog(t)
	if err := os.Remove(l.Dir()); err != nil {
		t.Fatal(err)
	}
	if p := read(t, l, Query{}); len(p.Rows) != 0 || p.Next != "" {
		t.Errorf("%+v", p)
	}
}

func TestOutcome(t *testing.T) {
	for _, tt := range []struct {
		ev   Event
		want Outcome
	}{
		{Event{Action: ActionPRMerge, OK: true}, OutcomeOK},
		{Event{Action: ActionPRMerge, Error: "forbidden: not a member"}, OutcomeRefused},
		{Event{Action: ActionPRMerge, Error: "Not allowed to merge"}, OutcomeRefused},
		{Event{Action: ActionPRMerge, Error: "checks failed"}, OutcomeFailed},
		{Event{Action: ActionPRMerge}, OutcomeFailed},
		{Event{Action: ActionAccessDeny, Error: "bad_token"}, OutcomeRefused},
		{Event{Action: ActionLoginFail, Error: "token exchange failed"}, OutcomeFailed},
		{Event{Action: ActionLoginFail, Error: "not authorized"}, OutcomeRefused},
	} {
		if got := tt.ev.Outcome(); got != tt.want {
			t.Errorf("%+v = %s, want %s", tt.ev, got, tt.want)
		}
	}
}
