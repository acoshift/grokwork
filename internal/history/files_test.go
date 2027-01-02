package history

import (
	"os"
	"path/filepath"
	"testing"
)

// A chat has no end, so its oldest files make room. The turns still say what was there.
func TestLimitFiles(t *testing.T) {
	s, err := New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	src := filepath.Join(t.TempDir(), "src")
	add := func(size int) {
		t.Helper()
		if err := os.WriteFile(src, make([]byte, size), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := s.AppendFiles("w_1", Turn{Prompt: "x"}, []File{{Path: src, Name: "a.bin", ID: "f_1"}}); err != nil {
			t.Fatal(err)
		}
	}
	add(60)
	add(60)
	if err := s.Append("w_1", Turn{Prompt: "no files"}); err != nil {
		t.Fatal(err)
	}
	add(30)
	kept := func(want ...bool) {
		t.Helper()
		for i, w := range want {
			f, _, err := s.OpenFile("w_1", i+1, "a.bin")
			if (err == nil) != w {
				t.Errorf("turn %d: kept=%v want %v", i+1, err == nil, w)
			}
			if err == nil {
				_ = f.Close()
			}
		}
	}
	for range 2 { // the second time changes nothing
		if err := s.LimitFiles("w_1", 100); err != nil {
			t.Fatal(err)
		}
		kept(false, true, false, true)
	}
	th, _ := s.Get("w_1")
	if a := th.Turns[0].Attachments[0]; !a.Gone || a.Name != "a.bin" || a.ID != "f_1" || th.Turns[1].Attachments[0].Gone {
		t.Errorf("turns=%+v", th.Turns)
	}
	// The newest files stay, however large they are.
	add(500)
	if err := s.LimitFiles("w_1", 100); err != nil {
		t.Fatal(err)
	}
	kept(false, false, false, false, true)
}
