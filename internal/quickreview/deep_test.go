package quickreview

import (
	"fmt"
	"strings"
	"testing"
	"time"
)

func anyFile(string) bool   { return true }
func asIs(s string) string  { return s }
func block(s string) string { return "I read it all.\n\n" + DeepFence + "\n" + s + "\n```\n" }

func TestTakeDeep(t *testing.T) {
	t.Parallel()
	reply := block(`{"summary":"Refunds\ncan repeat.","findings":[
		{"severity":"low","file":"a.go","line":"7","title":"Typo"},
		{"severity":"Critical","file":"./pay/refund.go","line":3,"title":"Pays twice","detail":"No lock."},
		{"severity":"awful","file":"gone.go","line":4,"title":"Elsewhere"},
		{"severity":"high","file":"../../etc/passwd","line":1,"title":"Escapes"},
		{"severity":"high","title":"","detail":""}],"notCovered":["the worker","tests"]}`)
	rest, d, err := TakeDeep(reply, func(p string) bool { return p != "gone.go" }, func(s string) string { return strings.ReplaceAll(s, "lock", "[x]") })
	if err != nil {
		t.Fatal(err)
	}
	if rest != "I read it all." || d.Summary != "Refunds can repeat." || d.NotCovered != "the worker; tests" {
		t.Fatalf("rest=%q %+v", rest, d)
	}
	var got []string
	for _, f := range d.Findings {
		got = append(got, fmt.Sprintf("%s %s:%d %s %s", f.Severity, f.File, f.Line, f.Title, f.Detail))
	}
	want := "critical pay/refund.go:3 Pays twice No [x].|high :0 Escapes |medium :0 Elsewhere |low a.go:7 Typo "
	if strings.Join(got, "|") != want || d.High() != 2 {
		t.Fatalf("got  %s\nwant %s", strings.Join(got, "|"), want)
	}
}

func TestTakeDeepBroken(t *testing.T) {
	t.Parallel()
	for name, reply := range map[string]string{
		"none":       "All good!",
		"no json":    block("all good"),
		"no summary": block(`{"findings":[]}`),
		"cut off":    "x\n" + DeepFence + "\n" + `{"summary":"a","findings":[{"ti`,
		"too long":   block(`{"summary":"` + strings.Repeat("a", maxDeepBlock) + `"}`),
	} {
		if rest, _, err := TakeDeep(reply, anyFile, asIs); err == nil || rest != reply {
			t.Errorf("%s: err=%v", name, err)
		}
	}
	// The form, repeated before the answer, is not the answer.
	_, d, err := TakeDeep(block(`{"summary": "..."}`)+block(`{"summary":"Fine.","findings":[]}`), anyFile, asIs)
	if err != nil || d.Summary != "Fine." || len(d.Findings) != 0 {
		t.Fatalf("%+v %v", d, err)
	}
	if rest, _, _ := TakeDeep(DeepFence+"\n"+`{"summary":"Fine."}`+"\n```", anyFile, asIs); rest != "Fine." {
		t.Fatalf("rest=%q", rest)
	}
	many := strings.TrimSuffix(strings.Repeat(`{"title":"x"},`, 40), ",")
	if _, d, _ := TakeDeep(block(`{"summary":"a","findings":[`+many+`]}`), anyFile, asIs); len(d.Findings) != maxDeepFindings || d.NotCovered == "" {
		t.Fatalf("%d findings, %q", len(d.Findings), d.NotCovered)
	}
}

func TestDeepRecords(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	s, err := New(dir)
	if err != nil {
		t.Fatal(err)
	}
	pr := PR{Project: "app", Owner: "acme", Repo: "app", Number: 1}
	now := time.Now()
	add := func(session, state string) {
		if err := s.Update(pr, now, func(r *Record) {
			r.AddDeep(DeepReview{Session: session, State: state, StartedAt: now, Findings: []Finding{{Title: "a"}}})
		}); err != nil {
			t.Fatal(err)
		}
	}
	add("good", DeepDone)
	for i := range keepDeeps + 3 {
		add(fmt.Sprint("bad", i), DeepFailed)
	}
	s, err = New(dir) // as after a restart
	if err != nil {
		t.Fatal(err)
	}
	rec, _ := s.Get(pr)
	done, ok := rec.LatestDone()
	last, _ := rec.Latest()
	if !ok || done.Session != "good" || last.Session != fmt.Sprint("bad", keepDeeps+2) || len(rec.Deeps) != keepDeeps {
		t.Fatalf("%+v", rec.Deeps)
	}
	done.Findings[0].Title = "changed"
	if got, d, ok := s.DeepBySession("good"); !ok || got != pr || d.Findings[0].Title != "a" {
		t.Fatalf("%v %+v %v", got, d, ok)
	}
	if changed, err := s.UpdateDeep("good", now, func(d *DeepReview) bool { d.Summary = "no"; return false }); changed || err != nil {
		t.Fatal(changed, err)
	}
	if _, d, _ := s.DeepBySession("good"); d.Summary != "" {
		t.Fatal("kept a change that was refused")
	}
	if changed, _ := s.UpdateDeep("none", now, func(*DeepReview) bool { return true }); changed {
		t.Fatal("changed a review that does not exist")
	}
}
