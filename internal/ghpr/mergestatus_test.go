package ghpr

import (
	"context"
	"strings"
	"testing"
)

func TestMergeStatusCurrent(t *testing.T) {
	st := MergeStatus{
		HeadSHA: "abc", BaseTip: "def",
		Mergeable: "MERGEABLE", MergeStateStatus: "CLEAN",
	}
	if !st.Current("abc", "def") || !st.Current("ABC", "def") {
		t.Fatal("matching upstream should be current")
	}
	for _, pair := range [][2]string{{"abc", "other"}, {"other", "def"}, {"", "def"}, {"abc", ""}, {"", ""}} {
		if st.Current(pair[0], pair[1]) {
			t.Fatalf("Current(%q, %q) = true", pair[0], pair[1])
		}
	}
}

func TestViewMergeStatusRequestsMergeFields(t *testing.T) {
	const (
		head = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
		base = "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
	)
	var fields string
	run := func(ctx context.Context, dir, name string, args ...string) ([]byte, error) {
		fields = ghJSONFields(args)
		if !strings.HasPrefix(strings.Join(args, " "), "pr view") {
			t.Fatalf("args %v", args)
		}
		return []byte(`{"headRefOid":"` + head + `","baseRefOid":"` + base + `","mergeable":"MERGEABLE","mergeStateStatus":"CLEAN"}`), nil
	}
	st, err := ViewMergeStatusWith(t.Context(), run, "/repo", "https://github.com/acme/app/pull/7")
	if err != nil {
		t.Fatal(err)
	}
	if st.MergeStateStatus != "CLEAN" || st.Mergeable != "MERGEABLE" || st.HeadSHA != head || st.BaseTip != base {
		t.Fatalf("%+v", st)
	}
	if !ghJSONField(fields, "mergeable") || !ghJSONField(fields, "mergeStateStatus") || !ghJSONField(fields, "headRefOid") || !ghJSONField(fields, "baseRefOid") {
		t.Fatalf("fields %s", fields)
	}

	up, err := ViewUpstreamWith(t.Context(), func(ctx context.Context, dir, name string, args ...string) ([]byte, error) {
		fields = ghJSONFields(args)
		return []byte(`{"headRefOid":"` + head + `","baseRefOid":"` + base + `"}`), nil
	}, "/repo", "https://github.com/acme/app/pull/7")
	if err != nil {
		t.Fatal(err)
	}
	if up.HeadSHA != head || up.BaseTip != base {
		t.Fatalf("%+v", up)
	}
	if ghJSONField(fields, "mergeable") || ghJSONField(fields, "mergeStateStatus") {
		t.Fatalf("upstream read requested merge status: %s", fields)
	}
}

func ghJSONFields(args []string) string {
	for i := range args {
		if args[i] == "--json" && i+1 < len(args) {
			return args[i+1]
		}
	}
	return ""
}

func ghJSONField(fields, name string) bool {
	for f := range strings.SplitSeq(fields, ",") {
		if strings.TrimSpace(f) == name {
			return true
		}
	}
	return false
}
