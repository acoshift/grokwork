package errwatch

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/acoshift/grokwork/internal/errsrc"
	"github.com/acoshift/grokwork/internal/sessionstore"
)

var base = time.Date(2026, 12, 29, 8, 0, 0, 0, time.UTC)

func group(id string, first time.Time) errsrc.Group {
	return errsrc.Group{Provider: "gcp", ID: id, Title: id, Status: "open", FirstSeen: first, LastSeen: first}
}

func TestAddFindsOnlyWhatIsNew(t *testing.T) {
	var p Project
	old := group("old", base.Add(-48*time.Hour))
	justBefore := group("before", base.Add(-time.Minute))
	noDate := group("undated", time.Time{})
	if n := p.Add("gcp", "t1", []errsrc.Group{old, justBefore, noDate}, base); n != 0 {
		t.Fatalf("the first check found %d new", n)
	}
	muted := group("muted", base.Add(5*time.Minute))
	muted.Status = "muted"
	next := []errsrc.Group{
		old, justBefore, noDate, muted,
		group("fresh", base.Add(5*time.Minute)),
		group("came-back", base.Add(-30*24*time.Hour)), // old, and not in the first answer
		group("undated2", time.Time{}),
	}
	if n := p.Add("gcp", "t1", next, base.Add(10*time.Minute)); n != 2 || p.Found[0].Error.ID != "fresh" || p.Found[1].Error.ID != "undated2" {
		t.Fatalf("n=%d found=%+v", n, p.Found)
	}
	if n := p.Add("gcp", "t1", next, base.Add(20*time.Minute)); n != 0 {
		t.Fatalf("%d found twice", n)
	}
	// Another target, or turning the watch on again, starts from what is there.
	if n := p.Add("gcp", "t2", []errsrc.Group{group("other", base.Add(15*time.Minute))}, base.Add(30*time.Minute)); n != 0 {
		t.Fatalf("a new target found %d", n)
	}
}

func TestSourceThatFailedCatchesUp(t *testing.T) {
	var p Project
	p.Fail("gcp", "t", "no route", base)
	if n := p.Add("gcp", "t", []errsrc.Group{group("there", base.Add(-time.Hour))}, base.Add(time.Hour)); n != 0 {
		t.Fatal("the first answer after a failure is still the first answer")
	}
	p.Fail("gcp", "t", "no route", base.Add(2*time.Hour))
	src := p.Sources["gcp"]
	if src.Error == "" || !src.CheckedAt.Equal(base.Add(time.Hour)) {
		t.Fatalf("a failure must not count as a check: %+v", src)
	}
	// It began two days ago, while the source did not answer.
	if n := p.Add("gcp", "t", []errsrc.Group{group("missed", base.Add(5*time.Hour))}, base.Add(53*time.Hour)); n != 1 {
		t.Fatalf("n=%d", n)
	}
	if p.Sources["gcp"].Error != "" {
		t.Fatal("the error stays after an answer")
	}
}

func TestDeployIsPutNextToErrors(t *testing.T) {
	var p Project
	p.Add("gcp", "t", nil, base)
	d := Deploy{RunID: "d1", StartedAt: base.Add(time.Hour), EndedAt: base.Add(70 * time.Minute), PRs: []PR{{"o", "r", 1}}}
	// Seen while the deploy was still running, and found before it ended.
	p.Add("gcp", "t", []errsrc.Group{group("during", base.Add(65*time.Minute))}, base.Add(66*time.Minute))
	p.AddDeploy(d)
	p.Add("gcp", "t", []errsrc.Group{
		group("before", base.Add(50*time.Minute)), group("after", base.Add(2*time.Hour)), group("late", base.Add(3*time.Hour)),
	}, base.Add(4*time.Hour))
	got := map[string]bool{}
	for _, f := range p.Found {
		got[f.Error.ID] = f.Deploy != nil
	}
	if len(got) != 4 || !got["during"] || !got["after"] || got["before"] || got["late"] {
		t.Fatalf("got=%v", got)
	}
	if !p.Watching(base.Add(2*time.Hour)) || p.Watching(base.Add(3*time.Hour)) {
		t.Fatal("wrong window after the deploy")
	}
}

func TestTrimKeepsWhatTheLimitCounts(t *testing.T) {
	var p Project
	p.Add("gcp", "t", nil, base)
	p.Found = []Found{{Error: sessionstore.TrackedError{Provider: "gcp", ID: "started"}, StartedAt: base.Add(time.Minute)}}
	var flood []errsrc.Group
	for i := range maxFound + 20 {
		flood = append(flood, group(string(rune('a'+i%26))+time.Duration(i).String(), base.Add(time.Minute)))
	}
	p.Add("gcp", "t", flood, base.Add(2*time.Minute))
	if len(p.Found) != maxFound || p.StartedSince(base) != 1 {
		t.Fatalf("len=%d started=%d", len(p.Found), p.StartedSince(base))
	}
}

func TestStoreReload(t *testing.T) {
	dir := t.TempDir()
	s, err := New(dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Update("app", func(p *Project) error {
		p.Found = []Found{
			{Error: sessionstore.TrackedError{Provider: "gcp", ID: "cut"}, StartedAt: base},
			{Error: sessionstore.TrackedError{Provider: "gcp", ID: "ran"}, StartedAt: base, SessionID: "w_1"},
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	got := s.Get("app")
	got.Found[0].Note = "changed by a reader"
	if s, err = New(dir); err != nil {
		t.Fatal(err)
	}
	if p := s.Get("app"); p.Found[0].Note != NoteCutOff || p.Found[0].Pending() || p.Found[1].Note != "" {
		t.Fatalf("found=%+v", p.Found)
	}
	if project, f, ok := s.BySession("w_1"); !ok || project != "app" || f.Error.ID != "ran" {
		t.Fatalf("%s %+v %v", project, f, ok)
	}
	path := filepath.Join(dir, "error-watch.json")
	if err := os.WriteFile(path, []byte("{broken"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := New(dir); err == nil {
		t.Fatal("an unreadable file must not become an empty one")
	}
}
