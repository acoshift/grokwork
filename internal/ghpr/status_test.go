package ghpr

import (
	"context"
	"slices"
	"strings"
	"testing"
)

func TestSetCommitStatus(t *testing.T) {
	const sha = "0123456789012345678901234567890123456789"
	var got []string
	answer := `{"state":"success","context":"grokwork"}`
	run := func(_ context.Context, _, name string, args ...string) ([]byte, error) {
		got = append([]string{name}, args...)
		return []byte(answer), nil
	}
	st := CommitStatus{Context: "grokwork", State: "success", Description: strings.Repeat("ก", 200), URL: "https://x/y"}
	if err := SetCommitStatusWith(t.Context(), run, "", "acme", "app", sha, st); err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(got, "repos/acme/app/statuses/"+sha) || !slices.Contains(got, "target_url=https://x/y") || !slices.Contains(got, "description="+strings.Repeat("ก", 139)+"…") {
		t.Fatalf("args=%q", got)
	}
	// gh prints the body of a refusal, and the runner takes that for success.
	answer = `{"message":"Not Found","status":"404"}`
	if err := SetCommitStatusWith(t.Context(), run, "", "acme", "app", sha, st); err == nil || !strings.Contains(err.Error(), "Not Found") {
		t.Fatalf("err=%v", err)
	}
	got = nil
	for _, bad := range [][3]string{{"a/b", "app", sha}, {"acme", "..", sha}, {"acme", "app", "main"}} {
		if err := SetCommitStatusWith(t.Context(), run, "", bad[0], bad[1], bad[2], st); err == nil || got != nil {
			t.Errorf("%q: err=%v ran=%q", bad, err, got)
		}
	}
}
