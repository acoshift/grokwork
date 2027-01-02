package nextstep

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

var t0 = time.Date(2027, 1, 2, 10, 0, 0, 0, time.UTC)

func open(t *testing.T, dir string) *Store {
	t.Helper()
	s, err := New(dir)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func add(t *testing.T, s *Store, x Step) Step {
	t.Helper()
	if x.Project == "" {
		x.Project, x.OwnerID = "app", "u1"
	}
	if x.Do.Tool == "" {
		x.Do = Do{Tool: StartSession, Prompt: "p", FromStep: x.Do.FromStep}
	}
	x, err := s.Add(x, t0)
	if err != nil {
		t.Fatal(err)
	}
	return x
}

func TestStepsAreThereAfterARestart(t *testing.T) {
	dir := t.TempDir()
	s := open(t, dir)
	x := add(t, s, Step{After: After{Session: "w_1", Until: UntilMerged, Past: Past{PRs: []string{"a"}}}})
	if x.State != Waiting || !strings.HasPrefix(x.ID, IDPrefix) {
		t.Fatalf("%+v", x)
	}
	got, ok := open(t, dir).Get(x.ID)
	if !ok || got.After.Session != "w_1" || got.After.Past.PRs[0] != "a" || !got.CreatedAt.Equal(t0) {
		t.Fatalf("%+v %v", got, ok)
	}
}

func TestDamagedFileIsNeverWrittenOver(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "next-steps.json")
	if err := os.WriteFile(path, []byte(`[{"id":"step_1"`), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := New(dir); err == nil {
		t.Fatal("a damaged file was read as one without steps")
	}
	var none *Store
	if _, err := none.Add(Step{}, t0); err == nil {
		t.Fatal("added without a store")
	}
	if none.All() != nil || none.Rev() != 0 || none.Prune(t0) != nil || none.Clear("app", "u1") != nil {
		t.Fatal("a store that is not there has something")
	}
	if raw, _ := os.ReadFile(path); string(raw) != `[{"id":"step_1"` {
		t.Fatalf("file=%s", raw)
	}
}

func TestStepsHandedOutAreCopies(t *testing.T) {
	s := open(t, t.TempDir())
	x := add(t, s, Step{
		After: After{PR: &PR{Number: 1}, Deploys: []string{"d"}, Past: Past{PRs: []string{"p"}}},
		Do:    Do{Tool: Deploy, Services: []string{"api"}, PR: &PR{Number: 2}},
	})
	if _, err := s.Update(x.ID, []State{Waiting}, func(x *Step) {
		x.Result = Result{PRs: []PR{{Number: 3}}, Deploys: []string{"d_1"}, Past: Past{PRs: []string{"q"}}}
	}); err != nil {
		t.Fatal(err)
	}
	got, _ := s.Get(x.ID)
	got.After.PR.Number, got.After.Deploys[0], got.After.Past.PRs[0] = 9, "x", "x"
	got.Do.Services[0], got.Do.PR.Number = "x", 9
	got.Result.PRs[0].Number, got.Result.Deploys[0], got.Result.Past.PRs[0] = 9, "x", "x"
	got, _ = s.Get(x.ID)
	if got.After.PR.Number != 1 || got.After.Deploys[0] != "d" || got.After.Past.PRs[0] != "p" || got.Do.Services[0] != "api" ||
		got.Do.PR.Number != 2 || got.Result.PRs[0].Number != 3 || got.Result.Deploys[0] != "d_1" || got.Result.Past.PRs[0] != "q" {
		t.Fatalf("the store changed: %+v", got)
	}
}

func TestOnlyOneOfManyTakesAStep(t *testing.T) {
	s := open(t, t.TempDir())
	x := add(t, s, Step{})
	var wg sync.WaitGroup
	won := make(chan bool, 20)
	for range 20 {
		wg.Go(func() {
			if _, err := s.Update(x.ID, []State{Waiting}, func(x *Step) { x.State = Started }); err == nil {
				won <- true
			} else if !errors.Is(err, ErrMoved) {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	if len(won) != 1 {
		t.Fatalf("%d took it", len(won))
	}
}

func TestStopTakesTheWholeChain(t *testing.T) {
	s := open(t, t.TempDir())
	a := add(t, s, Step{})
	b := add(t, s, Step{After: After{Step: a.ID}})
	other := add(t, s, Step{})
	c := add(t, s, Step{After: After{Session: "w"}, Do: Do{FromStep: b.ID}})
	gone, err := s.Stop(a.ID, []State{Waiting}, Failed, "why", t0)
	if err != nil || len(gone) != 3 || gone[0].ID != a.ID || gone[2].ID != c.ID {
		t.Fatalf("%+v %v", gone, err)
	}
	for id, want := range map[string]State{a.ID: Failed, b.ID: Cancelled, c.ID: Cancelled, other.ID: Waiting} {
		if got, _ := s.Get(id); got.State != want {
			t.Errorf("%s is %s, want %s", id, got.State, want)
		}
	}
	if _, err := s.Stop(a.ID, []State{Waiting}, Failed, "again", t0); !errors.Is(err, ErrMoved) {
		t.Fatalf("stopped twice: %v", err)
	}
	if err := s.Clear("app", "u2"); err != nil || len(s.All()) != 4 {
		t.Fatal("cleared for somebody else")
	}
	if err := s.Clear("app", "u1"); err != nil || len(s.All()) != 1 {
		t.Fatalf("left=%+v %v", s.All(), err)
	}
}

func TestRemoveIsForTheOwnerAndNotForAStartedStep(t *testing.T) {
	s := open(t, t.TempDir())
	a := add(t, s, Step{})
	b := add(t, s, Step{After: After{Step: a.ID}})
	if _, err := s.Remove("app", "u2", a.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("somebody else: %v", err)
	}
	if _, err := s.Remove("other", "u1", a.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("another project: %v", err)
	}
	if _, err := s.Update(a.ID, []State{Waiting}, func(x *Step) { x.State = Started }); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Remove("app", "u1", a.ID); !errors.Is(err, ErrMoved) {
		t.Fatalf("started: %v", err)
	}
	if gone, err := s.Remove("app", "u1", b.ID); err != nil || len(gone) != 1 || len(s.All()) != 1 {
		t.Fatalf("%+v %v", gone, err)
	}
}

func TestLimits(t *testing.T) {
	s := open(t, t.TempDir())
	first := add(t, s, Step{})
	for range MaxOpen - 1 {
		add(t, s, Step{})
	}
	if _, err := s.Add(Step{Project: "app", OwnerID: "u1"}, t0); err == nil {
		t.Fatal("one too many")
	}
	add(t, s, Step{Project: "app", OwnerID: "u2", Do: Do{Tool: Merge}})
	if _, err := s.Stop(first.ID, []State{Waiting}, Cancelled, "", t0); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Add(Step{Project: "app", OwnerID: "u1", After: After{Step: first.ID}}, t0); !errors.Is(err, ErrNotFound) {
		t.Fatalf("waits for a stopped step: %v", err)
	}
	if _, err := s.Add(Step{Project: "app", OwnerID: "u1", Do: Do{Prompt: strings.Repeat("x", MaxPrompt+1)}}, t0); err == nil {
		t.Fatal("the message is too long")
	}
	add(t, s, Step{})
}

func TestPruneKeepsWhatOthersWaitFor(t *testing.T) {
	s := open(t, t.TempDir())
	a := add(t, s, Step{})
	b := add(t, s, Step{After: After{Step: a.ID}})
	end := func(id string) {
		if _, err := s.Update(id, []State{Waiting}, func(x *Step) { x.State, x.EndedAt = Ran, t0 }); err != nil {
			t.Fatal(err)
		}
	}
	end(a.ID)
	if err := s.Prune(t0.Add(25 * time.Hour)); err != nil || len(s.All()) != 2 {
		t.Fatalf("%+v %v", s.All(), err)
	}
	end(b.ID)
	if err := s.Prune(t0.Add(23 * time.Hour)); err != nil || len(s.All()) != 2 {
		t.Fatalf("too early: %v", err)
	}
	if err := s.Prune(t0.Add(25 * time.Hour)); err != nil || len(s.All()) != 0 {
		t.Fatalf("%+v %v", s.All(), err)
	}
}

func TestRewriteActor(t *testing.T) {
	s := open(t, t.TempDir())
	add(t, s, Step{})
	if err := s.RewriteActor(func(id string) bool { return id == "u1" }, "u9"); err != nil || len(s.Of("APP", "u9")) != 1 || len(s.Of("app", "u1")) != 0 {
		t.Fatalf("%+v %v", s.All(), err)
	}
}
