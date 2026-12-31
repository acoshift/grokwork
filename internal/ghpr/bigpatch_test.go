package ghpr

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
)

const tooLarge = "gh pr diff: could not find pull request diff: HTTP 406: Sorry, the diff exceeded the maximum number of lines (20000)"

func TestPRPatchOfTooLargePR(t *testing.T) {
	list := `page
{"filename":"api/a.go","previous_filename":null,"status":"modified","changes":2,"patch":"@@ -1,2 +1,2 @@\n x\n-old\n+new"}
{"filename":"new file.txt","previous_filename":null,"status":"added","changes":1,"patch":"@@ -0,0 +1 @@\n+hi\n\\ No newline at end of file"}
page
{"filename":"gone.go","previous_filename":null,"status":"removed","changes":1,"patch":"@@ -1 +0,0 @@\n-bye"}
{"filename":"b.go","previous_filename":"was.go","status":"renamed","changes":0,"patch":null}
{"filename":"logo.png","previous_filename":null,"status":"modified","changes":0,"patch":null}
{"filename":"huge.json","previous_filename":null,"status":"modified","changes":90000,"patch":null}
`
	var api string
	run := func(_ context.Context, _, _ string, args ...string) ([]byte, error) {
		if args[0] == "pr" {
			return nil, errors.New(tooLarge)
		}
		api = strings.Join(args, " ")
		return []byte(list), nil
	}
	patch, err := PRPatchWith(t.Context(), run, "", "https://github.com/acme/app/pull/9")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(api, "--paginate repos/acme/app/pulls/9/files") {
		t.Fatalf("asked %q", api)
	}
	want := []FileStat{
		{Path: "api/a.go", OldPath: "api/a.go", Status: "M", Adds: 1, Dels: 1},
		{Path: "new file.txt", Status: "A", Adds: 1},
		{Path: "gone.go", OldPath: "gone.go", Status: "D", Dels: 1},
		{Path: "b.go", OldPath: "was.go", Status: "R"},
		{Path: "logo.png", OldPath: "logo.png", Status: "M", Binary: true},
		{Path: "huge.json", OldPath: "huge.json", Status: "M"},
	}
	index := StatPatch(patch, 0)
	if len(index.Files) != len(want) || index.TotalAdds != 2 || index.TotalDels != 2 {
		t.Fatalf("index=%+v", index)
	}
	for i, f := range index.Files {
		if w := want[i]; f.Path != w.Path || f.Status != w.Status || f.Adds != w.Adds || f.Dels != w.Dels || f.Binary != w.Binary ||
			(w.Status == "R" && f.OldPath != w.OldPath) {
			t.Errorf("file %d: %+v, want %+v", i, f, w)
		}
	}
	var paths []string
	for _, f := range SplitPatch(patch) {
		paths = append(paths, f.Path)
	}
	if !slices.Equal(paths, []string{"api/a.go", "new file.txt", "gone.go", "b.go", "logo.png", "huge.json"}) {
		t.Fatalf("paths=%q", paths)
	}
	if one := string(ExtractFilePatch(patch, "huge.json")); !strings.Contains(one, "does not show the 90000 changed lines") {
		t.Fatalf("huge.json=%q", one)
	}
	if d := ParseUnifiedDiff(ExtractFilePatch(patch, "api/a.go"), FileCaps()); len(d.Files) != 1 || len(d.Files[0].Hunks) != 1 {
		t.Fatalf("api/a.go=%+v", d)
	}
}

func TestPRPatchFallsBackOnlyForSize(t *testing.T) {
	calls := 0
	run := func(fail string) Runner {
		return func(_ context.Context, _, _ string, args ...string) ([]byte, error) {
			calls++
			if args[0] == "pr" {
				return nil, errors.New(fail)
			}
			return nil, errors.New("HTTP 502")
		}
	}
	const pr = "https://github.com/acme/app/pull/9"
	if _, err := PRPatchWith(t.Context(), run("HTTP 404: Not Found"), "", pr); err == nil || calls != 1 {
		t.Fatalf("calls=%d err=%v", calls, err)
	}
	// A list that failed is an error, and never a smaller change.
	if _, err := PRPatchWith(t.Context(), run(tooLarge), "", pr); err == nil || !strings.Contains(err.Error(), "HTTP 502") {
		t.Fatalf("err=%v", err)
	}
	// Only the address of a pull request says which one to ask for.
	if _, err := PRPatchWith(t.Context(), run(tooLarge), "", "9"); err == nil || !strings.Contains(err.Error(), "406") {
		t.Fatalf("err=%v", err)
	}
}
