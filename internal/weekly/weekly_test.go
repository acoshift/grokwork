package weekly

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/acoshift/grokwork/internal/config"
	"github.com/acoshift/grokwork/internal/history"
	"github.com/acoshift/grokwork/internal/sessionstore"
)

// monday is the start of the week that the tests add up.
var monday = time.Date(2026, 3, 2, 0, 0, 0, 0, time.UTC)

func at(h float64) time.Time { return monday.Add(time.Duration(h * float64(time.Hour))) }

type price float64

func (p price) PriceTokens(model string, _ config.TokenCounts) (float64, bool) {
	return float64(p), model != "free"
}

func asked(t history.Turn) bool { return t.UserID != "0" && t.Via == "" }

func run(end time.Time, edit func(*history.Turn)) history.Turn {
	t := history.Turn{
		At: end.Format(time.RFC3339), Elapsed: "30m 0s", UserID: "u1", Project: "app", RunKind: "fix", Status: "done",
		Agent: "claude", Model: "m", Usage: &history.Usage{InputTokens: 1000},
	}
	if edit != nil {
		edit(&t)
	}
	return t
}

func logs(t *testing.T, threads map[string][]history.Turn) Turns {
	t.Helper()
	hist, err := history.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for id, turns := range threads {
		for _, turn := range turns {
			if err := hist.Append(id, turn); err != nil {
				t.Fatal(err)
			}
		}
	}
	got, err := NewLogs(hist, nil, asked).From(monday.AddDate(0, 0, -7))
	if err != nil {
		t.Fatal(err)
	}
	return got
}

func build(t *testing.T, units []Unit, turns map[string][]history.Turn, edit func(*Query)) Report {
	t.Helper()
	q := Query{Window: Window{monday, monday.AddDate(0, 0, 7)}, Since: monday.AddDate(0, 0, -30)}
	if edit != nil {
		edit(&q)
	}
	rep, err := Build(units, logs(t, turns), price(2), q)
	if err != nil {
		t.Fatal(err)
	}
	return rep
}

func pr(n int, state string, opened, ended time.Time) PR {
	return PR{TrackedPR: sessionstore.TrackedPR{Owner: "acme", Repo: "app", Number: n, State: state, HeadSHA: "h", CreatedAt: opened, EndedAt: ended}}
}

func TestStart(t *testing.T) {
	for _, d := range []time.Time{monday, at(100), monday.AddDate(0, 0, 7).Add(-1), at(1).In(time.FixedZone("x", 7*3600))} {
		if got := Start(d); !got.Equal(monday) {
			t.Errorf("Start(%v)=%v", d, got)
		}
	}
}

func TestMerged(t *testing.T) {
	units := []Unit{
		{ThreadID: "a", Project: "app", PRs: []PR{pr(1, "MERGED", at(-5), at(10)), pr(2, "CLOSED", at(1), at(2)), pr(3, "OPEN", at(1), time.Time{})}},
		// A second session on #1 heard of the merge later.
		{ThreadID: "b", Project: "app", PRs: []PR{pr(1, "MERGED", at(-5), at(12))}},
		{ThreadID: "c", Project: "app", PRs: []PR{pr(4, "MERGED", at(-50), monday.Add(-1)), pr(5, "MERGED", at(-50), monday.AddDate(0, 0, 7))}},
		{ThreadID: "d", Project: "app", ShippedAt: at(3)},
		{ThreadID: "e", Project: "app", ShippedAt: at(-3)},
	}
	rep := build(t, units, nil, nil)
	if r := rep.Total; r.Merged != 1 || r.Shipped != 1 || r.Undated != 0 || len(rep.Merges) != 1 || !rep.Merges[0].At.Equal(at(10)) {
		t.Fatalf("%+v", rep)
	}
}

// A merge whose time nobody stored is never counted as nothing.
func TestUndatedMerges(t *testing.T) {
	units := []Unit{{ThreadID: "a", Project: "app", PRs: []PR{pr(1, "MERGED", at(-500), time.Time{}), pr(2, "MERGED", at(500), time.Time{})}}}
	for _, c := range []struct {
		name  string
		since time.Time
		want  int
	}{
		{"recorded later", at(20), 1},
		{"recorded before the week", at(-20), 0},
		{"never recorded", time.Time{}, 1},
	} {
		if r := build(t, units, nil, func(q *Query) { q.Since = c.since }).Total; r.Undated != c.want || r.Merged != 0 {
			t.Errorf("%s: %+v", c.name, r)
		}
	}
}

func TestMergeWait(t *testing.T) {
	base := func(edit func(*PR)) PR {
		p := pr(1, "MERGED", at(1), at(20))
		p.ReadySHA, p.ReadyAt = "H", at(4)
		if edit != nil {
			edit(&p)
		}
		return p
	}
	for _, c := range []struct {
		name    string
		pr      PR
		since   time.Time
		hours   float64
		minimum bool
		known   bool
	}{
		{"merged on GitHub", base(nil), at(-100), 16, false, true},
		{"a person asked", base(func(p *PR) { p.AskedAt = at(9) }), at(-100), 5, false, true},
		{"the queue added a commit", base(func(p *PR) { p.AskedAt, p.HeadSHA, p.HeadAt = at(9), "h2", at(10) }), at(-100), 5, false, true},
		{"a later commit was never ready", base(func(p *PR) { p.HeadSHA, p.HeadAt = "h2", at(10) }), at(-100), 0, false, false},
		{"asked before it was ready", base(func(p *PR) { p.AskedAt, p.HeadSHA, p.HeadAt = at(2), "h2", at(10) }), at(-100), 0, false, false},
		{"never seen ready", base(func(p *PR) { p.ReadySHA, p.ReadyAt = "", time.Time{} }), at(-100), 0, false, false},
		{"older than the records", base(nil), at(3), 16, true, true},
	} {
		got := build(t, []Unit{{ThreadID: "a", Project: "app", PRs: []PR{c.pr}}}, nil, func(q *Query) { q.Since = c.since }).Total.ToMerge
		if (got.Count == 1) != c.known || got.Typical.Hours() != c.hours || got.Minimum != c.minimum {
			t.Errorf("%s: %+v", c.name, got)
		}
	}
}

func TestReplyWait(t *testing.T) {
	// Each run takes half an hour, so it started that long before its end.
	turns := map[string][]history.Turn{
		"a": {
			run(at(1), nil),
			run(at(3.5), nil),                                              // after 2 hours
			run(at(4).Add(5*time.Second), nil),                             // was queued
			run(at(8), func(t *history.Turn) { t.UserID = "0" }),           // a CI fix
			run(at(10), func(t *history.Turn) { t.Via = "merge queue" }),   // the merge queue
			run(at(14.5), func(t *history.Turn) { t.RunKind = "explain" }), // after 4 hours
			run(at(40.5), nil),                                             // the pull request was merged in between
		},
		"early":   {run(at(-3), nil), run(at(0.25), nil)}, // the reply was last week
		"private": {run(at(1), nil), run(at(9), nil)},     // has no Unit
		"review":  {run(at(1), nil), run(at(9), nil)},
	}
	units := []Unit{
		{ThreadID: "a", Project: "app", PRs: []PR{pr(1, "MERGED", at(1), at(20))}},
		{ThreadID: "early", Project: "app"},
		{ThreadID: "review", Project: "app", Review: true},
	}
	got := build(t, units, turns, nil).Total.ToReply
	if got.Count != 2 || got.Typical != 3*time.Hour || got.Longest != 4*time.Hour || got.Total != 6*time.Hour {
		t.Fatalf("%+v", got)
	}
}

func TestRework(t *testing.T) {
	turns := map[string][]history.Turn{
		"a": {
			run(at(1), nil), // before the pull request
			run(at(5), nil), // rework
			run(at(6), func(t *history.Turn) { t.UserID = "0" }),                  // rework: a CI fix
			run(at(7), func(t *history.Turn) { t.RunKind = "investigate" }),       // changes nothing
			run(at(8), func(t *history.Turn) { t.Agent, t.Status = "", "error" }), // never started
			run(at(9), func(t *history.Turn) { t.RunKind = "" }),                  // an old record: rework
			run(at(30), nil), // after the merge
		},
		"unknown": {run(at(5), nil)},
	}
	a := Unit{ThreadID: "a", Project: "app", PRs: []PR{pr(1, "MERGED", at(2), at(20))}}
	r := build(t, []Unit{a}, turns, nil).Total
	if r.Runs != 5 || r.Rework != 3 || r.Unsure {
		t.Fatalf("%+v", r)
	}
	r = build(t, []Unit{a, {ThreadID: "unknown", Project: "app", PRs: []PR{pr(2, "MERGED", at(1), time.Time{})}}}, turns, nil).Total
	if r.Runs != 6 || r.Rework != 3 || !r.Unsure {
		t.Fatalf("an unknown end is not a minimum: %+v", r)
	}
}

// A hidden project reaches no number and no list, the total included.
func TestVisibility(t *testing.T) {
	hidden := func(t *history.Turn) { t.Project = "secret" }
	turns := map[string][]history.Turn{
		"a": {run(at(1), nil), run(at(3), nil)},
		"s": {run(at(1), hidden), run(at(5), hidden), run(at(6), func(t *history.Turn) { hidden(t); t.Usage = nil })},
	}
	units := []Unit{
		{ThreadID: "a", Project: "app", PRs: []PR{pr(1, "MERGED", at(2), at(4))}},
		{ThreadID: "s", Project: "secret", ShippedAt: at(2), PRs: []PR{pr(2, "MERGED", at(2), at(20)), pr(3, "MERGED", at(2), time.Time{})}},
	}
	check := func(name string, rep Report) {
		t.Helper()
		if len(rep.Projects) != 1 || rep.Projects[0].Project != "app" || len(rep.Merges) != 1 {
			t.Fatalf("%s: %+v", name, rep)
		}
		r := rep.Total
		if r.Merged != 1 || r.Undated != 0 || r.Shipped != 0 || r.Runs != 2 || r.ToReply.Count != 1 || r.Spend.Turns != 2 || r.Spend.Dollars != 4 || r.Unreported != 0 {
			t.Fatalf("%s: %+v", name, r)
		}
	}
	only := func(p string) bool { return p == "app" }
	check("visible", build(t, units, turns, func(q *Query) { q.Visible, q.Since = only, time.Time{} }))
	check("filter", build(t, units, turns, func(q *Query) { q.Project, q.Since = "app", time.Time{} }))
	if rep := build(t, units, turns, func(q *Query) { q.Project, q.Visible, q.Since = "secret", only, time.Time{} }); len(rep.Projects) != 0 || !rep.Total.Empty() || rep.Total.Undated != 0 {
		t.Fatalf("naming a hidden project: %+v", rep)
	}
}

func TestSpendMinimum(t *testing.T) {
	r := build(t, nil, map[string][]history.Turn{"a": {
		run(at(1), nil), run(at(-1), nil), run(at(168), nil),
		run(at(2), func(t *history.Turn) { t.Model = "free" }),
		run(at(3), func(t *history.Turn) { t.Usage = nil }),
	}}, nil).Total
	if r.Spend.Dollars != 2 || r.Spend.Unpriced != 1 || r.Unreported != 1 || !r.SpendMinimum() {
		t.Fatalf("%+v", r)
	}
}

// Logs that did not change are not read again, and a new turn is seen at once.
func TestLogsReadWhatChanged(t *testing.T) {
	hist, err := history.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	l := NewLogs(hist, nil, asked)
	count := func() (n int) {
		t.Helper()
		got, err := l.From(monday)
		if err != nil {
			t.Fatal(err)
		}
		for range got.all() {
			n++
		}
		return n
	}
	add := func() {
		t.Helper()
		if err := hist.Append("a", run(at(1), nil)); err != nil {
			t.Fatal(err)
		}
	}
	add()
	if n := count(); n != 1 {
		t.Fatal(n)
	}
	add()
	if n := count(); n != 2 {
		t.Fatal(n)
	}
	if err := hist.Delete("a"); err != nil {
		t.Fatal(err)
	}
	if n := count(); n != 0 {
		t.Fatal(n)
	}
}

func TestStore(t *testing.T) {
	dir := t.TempDir()
	s, err := Open(dir, at(1))
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Update(func(st *State) bool { st.People["discord:1"] = monday; return true }); err != nil {
		t.Fatal(err)
	}
	// What a caller does with its copy stays there.
	s.State().People["discord:2"] = monday
	s, err = Open(dir, at(50))
	if err != nil {
		t.Fatal(err)
	}
	if st := s.State(); !st.Since.Equal(at(1)) || len(st.People) != 1 || !st.People["discord:1"].Equal(monday) {
		t.Fatalf("%+v", st)
	}
	if err := os.WriteFile(filepath.Join(dir, fileName), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Open(dir, at(50)); err == nil {
		t.Fatal("a broken file was taken for an empty one")
	}
}
