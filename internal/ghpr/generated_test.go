package ghpr

import "testing"

func TestSplitPatch(t *testing.T) {
	patch := "diff --git a/a.go b/a.go\nindex 1..2 100644\n--- a/a.go\n+++ b/a.go\n@@ -1 +1 @@\n-x\n+diff --git is only text here\n" +
		"diff --git a/my file.txt b/my file.txt\n--- a/my file.txt\t\n+++ b/my file.txt\t\n@@ -0,0 +1 @@\n+--- a/not-a-header\n" +
		"diff --git a/gone.go b/gone.go\ndeleted file mode 100644\n--- a/gone.go\n+++ /dev/null\n@@ -1 +0,0 @@\n-x\n" +
		"diff --git a/logo.png b/logo.png\nBinary files a/logo.png and b/logo.png differ\n"
	got := SplitPatch([]byte(patch))
	want := []string{"a.go", "my file.txt", "gone.go", "logo.png"}
	if len(got) != len(want) {
		t.Fatalf("got %d files: %+v", len(got), got)
	}
	for i, f := range got {
		if f.Path != want[i] || (f.Text == "") != (f.Path == "logo.png") {
			t.Errorf("%d: %q with %d bytes, want %q", i, f.Path, len(f.Text), want[i])
		}
	}
	if len(SplitPatch(nil)) != 0 || len(SplitPatch([]byte("no patch"))) != 0 {
		t.Error("files out of nothing")
	}
}
