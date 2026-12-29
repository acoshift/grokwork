package projmemory

import (
	"errors"
	"fmt"
	"strings"
	"testing"
)

func TestSuggestKeepReject(t *testing.T) {
	s, err := New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Write("app", "known", "Known already", "b", 0, By{}); err != nil {
		t.Fatal(err)
	}
	rev := s.Rev()
	n, err := s.Suggest("app", []Suggestion{
		{Name: "one", Description: "First", Body: " body ", Sessions: []string{"w_1"}},
		{Name: "one", Description: "The same name", Body: "b"},
		{Name: "known", Description: "Again", Body: "b"},
		{Name: "Bad Name", Description: "x", Body: "b"},
		{Name: "secret", Description: "x", Body: "ghp_" + strings.Repeat("a1B2", 9)},
		{Name: "two", Description: "Second", Body: "b"},
	}, map[string]int{"w_1": 3})
	if err != nil || n != 2 || s.Rev() == rev {
		t.Fatalf("n=%d err=%v", n, err)
	}
	if notes, _ := s.List("app"); len(notes) != 1 {
		t.Fatalf("a suggestion became a note by itself: %+v", notes)
	}
	got, _ := s.Suggested("app")
	if len(got.Waiting) != 2 || got.Waiting[0].Body != "body" || got.Read["w_1"] != 3 || got.At.IsZero() {
		t.Fatalf("got=%+v", got)
	}
	one, two := got.Waiting[0].ID, got.Waiting[1].ID
	// A refused text leaves the suggestion where it is.
	if _, err := s.Keep("app", one, "known", "d", "b", By{}); err == nil {
		t.Fatal("it replaced a note")
	}
	if _, err := s.Keep("app", one, "one", "", "b", By{}); err == nil {
		t.Fatal("kept without a description")
	}
	if got, _ := s.Suggested("app"); len(got.Waiting) != 2 {
		t.Fatalf("lost a suggestion: %+v", got.Waiting)
	}
	kept, err := s.Keep("app", one, "one", "First, edited", "b", By{ActorID: "u1"})
	if err != nil || kept.CreatedBy.ActorID != "u1" || kept.Description != "First, edited" {
		t.Fatalf("kept=%+v err=%v", kept, err)
	}
	if _, err := s.Keep("app", one, "one-more", "d", "b", By{}); !errors.Is(err, ErrNoSuggestion) {
		t.Fatalf("kept twice: %v", err)
	}
	if err := s.Reject("app", two); err != nil {
		t.Fatal(err)
	}
	if err := s.Reject("app", two); !errors.Is(err, ErrNoSuggestion) {
		t.Fatalf("rejected twice: %v", err)
	}
	if err := s.SuggestFailed("app", "no answer"); err != nil {
		t.Fatal(err)
	}
	got, _ = s.Suggested("app")
	if len(got.Waiting) != 0 || len(got.Rejected) != 1 || got.Rejected[0] != "Second" || got.Error != "no answer" || got.Read["w_1"] != 3 {
		t.Fatalf("got=%+v", got)
	}
	var many []Suggestion
	for i := range MaxSuggested + 5 {
		many = append(many, Suggestion{Name: fmt.Sprintf("n-%d", i), Description: "d", Body: "b"})
	}
	if n, err := s.Suggest("app", many, nil); err != nil || n != MaxSuggested {
		t.Fatalf("n=%d err=%v", n, err)
	}
}
