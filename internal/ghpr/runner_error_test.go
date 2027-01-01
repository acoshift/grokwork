package ghpr

import (
	"strings"
	"testing"
)

// The error of a failed command goes to the audit log, and a title is what somebody wrote.
func TestRunnerErrorLeavesTitleOut(t *testing.T) {
	args := []string{"-c", "echo boom >&2; exit 1", "sh", "issue", "create", "--title", "Customer Jane: cannot log in", "--body-file", "b.md"}
	_, err := execRunner(t.Context(), t.TempDir(), "sh", args...)
	if err == nil {
		t.Fatal("no error")
	}
	if got := err.Error(); strings.Contains(got, "Jane") || !strings.Contains(got, "--title [title] --body-file b.md: boom") {
		t.Errorf("error=%q", got)
	}
	if args[6] != "Customer Jane: cannot log in" {
		t.Errorf("the arguments changed: %q", args)
	}
}
