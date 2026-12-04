package ghpr

import (
	"context"
	"strings"
	"testing"
)

const branchHead = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
const branchNode = "PR_kwDOAtest"

func TestUpdatePRBranchMergeAndRebase(t *testing.T) {
	for _, method := range []BranchUpdateMethod{BranchUpdateMerge, BranchUpdateRebase} {
		t.Run(string(method), func(t *testing.T) {
			var calls []string
			run := branchRunner(t, &calls, `{"data":{"updatePullRequestBranch":{"pullRequest":{"url":"https://github.com/acme/app/pull/9"}}}}`)
			snap, err := ViewPRBranchWith(t.Context(), run, "/repo", "acme", "app", 9)
			if err != nil {
				t.Fatal(err)
			}
			if snap.HeadName != "feat" || snap.HeadOID != branchHead || snap.BaseName != "main" {
				t.Fatalf("snap=%+v", snap)
			}
			res, err := UpdatePRBranchWith(t.Context(), run, "/repo", snap, method, branchHead)
			if err != nil {
				t.Fatal(err)
			}
			if res.Method != method || res.HeadOID != branchHead || res.URL == "" {
				t.Fatalf("result=%+v", res)
			}
			var sawGraphQL bool
			for _, c := range calls {
				if !strings.Contains(c, "api graphql") {
					continue
				}
				sawGraphQL = true
				if strings.Contains(c, branchHead) && strings.Contains(c, "query=") && strings.Index(c, branchHead) < strings.Index(c, "-f oid=") {
					t.Fatalf("head oid interpolated into the query: %s", c)
				}
				if !strings.Contains(c, "-f oid="+branchHead) {
					t.Fatalf("missing oid variable: %s", c)
				}
				want := "MERGE"
				if method == BranchUpdateRebase {
					want = "REBASE"
				}
				if !strings.Contains(c, "-f method="+want) {
					t.Fatalf("method: %s", c)
				}
				if strings.Contains(c, "--force") {
					t.Fatalf("update must not force-push: %s", c)
				}
			}
			if !sawGraphQL {
				t.Fatalf("calls=%v", calls)
			}
		})
	}
}

func TestUpdatePRBranchRefusesMovedHead(t *testing.T) {
	var calls []string
	run := branchRunner(t, &calls, "")
	snap, err := ViewPRBranchWith(t.Context(), run, "/repo", "acme", "app", 9)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := UpdatePRBranchWith(t.Context(), run, "/repo", snap, BranchUpdateMerge, "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"); err == nil || !strings.Contains(err.Error(), "moved") {
		t.Fatalf("err=%v", err)
	}
	for _, c := range calls {
		if strings.Contains(c, "graphql") {
			t.Fatalf("mutation ran after a mismatch: %s", c)
		}
	}
}

func TestUpdatePRBranchGraphQLError(t *testing.T) {
	run := branchRunner(t, nil, `{"errors":[{"message":"merge conflict between base and head"}]}`)
	snap, err := ViewPRBranchWith(t.Context(), run, "/repo", "acme", "app", 9)
	if err != nil {
		t.Fatal(err)
	}
	_, err = UpdatePRBranchWith(t.Context(), run, "/repo", snap, BranchUpdateMerge, "")
	if err == nil || !strings.Contains(err.Error(), "merge conflict") {
		t.Fatalf("err=%v", err)
	}
}

func TestUpdatePRBranchClosed(t *testing.T) {
	run := func(ctx context.Context, dir, name string, args ...string) ([]byte, error) {
		return []byte(`{"id":"` + branchNode + `","state":"MERGED","headRefOid":"` + branchHead + `","headRefName":"feat","baseRefName":"main","baseRefOid":"bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"}`), nil
	}
	snap, err := ViewPRBranchWith(t.Context(), run, "/repo", "acme", "app", 9)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := UpdatePRBranchWith(t.Context(), run, "/repo", snap, BranchUpdateMerge, branchHead); err == nil || !strings.Contains(err.Error(), "merged") {
		t.Fatalf("err=%v", err)
	}
}

func TestNormalizeBranchUpdateMethod(t *testing.T) {
	if m, ok := NormalizeBranchUpdateMethod(" Rebase "); !ok || m != BranchUpdateRebase {
		t.Fatalf("%v %v", m, ok)
	}
	if _, ok := NormalizeBranchUpdateMethod("squash"); ok {
		t.Fatal("squash is a pull-request merge, not a branch update")
	}
	if _, ok := NormalizeBranchUpdateMethod(""); ok {
		t.Fatal("empty")
	}
}

func branchRunner(t *testing.T, calls *[]string, graphql string) Runner {
	t.Helper()
	return func(ctx context.Context, dir, name string, args ...string) ([]byte, error) {
		joined := name + " " + strings.Join(args, " ")
		if calls != nil {
			*calls = append(*calls, joined)
		}
		if strings.Contains(joined, "pr view") {
			if !strings.Contains(joined, "https://github.com/acme/app/pull/9") {
				t.Fatalf("view selector: %s", joined)
			}
			return []byte(`{"id":"` + branchNode + `","state":"OPEN","headRefOid":"` + branchHead + `","headRefName":"feat","baseRefName":"main","baseRefOid":"bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"}`), nil
		}
		return []byte(graphql), nil
	}
}
