package gitworktree

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

type revertRepo struct {
	t                  *testing.T
	seed, remote, main string
}

func newRevertRepo(t *testing.T) *revertRepo {
	t.Helper()
	root := t.TempDir()
	r := &revertRepo{t: t, seed: filepath.Join(root, "seed"), remote: filepath.Join(root, "remote.git"), main: filepath.Join(root, "main")}
	runGitTest(t, root, "init", "--bare", "-b", "main", r.remote)
	runGitTest(t, root, "init", "-b", "main", r.seed)
	runGitTest(t, r.seed, "remote", "add", "origin", r.remote)
	r.commit("a.txt", "one\n")
	runGitTest(t, root, "clone", r.remote, r.main)
	runGitTest(t, r.main, "config", "user.name", "test")
	runGitTest(t, r.main, "config", "user.email", "test@example.com")
	return r
}

func (r *revertRepo) commit(file, body string) string {
	r.t.Helper()
	if err := os.WriteFile(filepath.Join(r.seed, file), []byte(body), 0o644); err != nil {
		r.t.Fatal(err)
	}
	runGitTest(r.t, r.seed, "add", file)
	runGitTest(r.t, r.seed, "commit", "-m", "set "+file)
	runGitTest(r.t, r.seed, "push", "origin", "main")
	return r.rev(r.seed, "HEAD")
}

func (r *revertRepo) rev(dir, ref string) string {
	return strings.TrimSpace(gitOutputOrFatal(r.t, dir, "rev-parse", ref))
}

func (r *revertRepo) opts(sha string, newBranch bool) RevertOpts {
	return RevertOpts{Repo: r.main, Checkout: filepath.Join(r.t.TempDir(), "co"), Base: "main", SHA: sha, NewBranch: newBranch}
}

func TestRevertPushesOntoBase(t *testing.T) {
	t.Parallel()
	r := newRevertRepo(t)
	bad := r.commit("b.txt", "bad\n")
	tip := r.commit("c.txt", "later\n")
	opts := r.opts(bad[:10], false)
	res, err := Revert(t.Context(), opts)
	if err != nil {
		t.Fatal(err)
	}
	if res.SHA != bad || res.FromSHA != tip || res.Branch != "main" || res.Subject != `Revert "set b.txt"` {
		t.Fatalf("%+v", res)
	}
	if got := r.rev(r.remote, "main"); got != res.ToSHA {
		t.Fatalf("remote main=%s want %s", got, res.ToSHA)
	}
	if files := gitOutputOrFatal(t, r.remote, "ls-tree", "--name-only", "main"); files != "a.txt\nc.txt\n" {
		t.Fatalf("files=%q", files)
	}
	if _, err := os.Stat(opts.Checkout); !os.IsNotExist(err) {
		t.Fatalf("checkout left behind: %v", err)
	}
	// The change is gone already: nothing to push.
	again, err := Revert(t.Context(), r.opts(bad, false))
	if err != nil || !again.Noop || r.rev(r.remote, "main") != res.ToSHA {
		t.Fatalf("%+v %v", again, err)
	}
}

func TestRevertNewBranchLeavesBase(t *testing.T) {
	t.Parallel()
	r := newRevertRepo(t)
	bad := r.commit("b.txt", "bad\n")
	res, err := Revert(t.Context(), r.opts(bad, true))
	if err != nil {
		t.Fatal(err)
	}
	if res.Branch != "revert-"+bad[:12] || r.rev(r.remote, "main") != bad || r.rev(r.remote, res.Branch) != res.ToSHA {
		t.Fatalf("%+v", res)
	}
	var asked string
	reuse := r.opts(bad, true)
	reuse.Reuse = func(_ context.Context, b string) (bool, error) { asked = b; return true, nil }
	got, err := Revert(t.Context(), reuse)
	if err != nil || !got.Reused || got.Branch != res.Branch || asked != res.Branch {
		t.Fatalf("%+v asked=%q %v", got, asked, err)
	}
	reuse.Reuse = func(context.Context, string) (bool, error) { return false, nil }
	second, err := Revert(t.Context(), reuse)
	if err != nil || second.Branch != res.Branch+"-2" {
		t.Fatalf("%+v %v", second, err)
	}
	if err := DeleteRevertBranch(t.Context(), r.main, second); err != nil {
		t.Fatal(err)
	}
	if refs := gitOutputOrFatal(t, r.remote, "branch", "--list", second.Branch); refs != "" {
		t.Fatalf("branch kept: %q", refs)
	}
	if err := DeleteRevertBranch(t.Context(), r.main, RevertResult{Base: "main", Branch: "main", ToSHA: bad}); err == nil {
		t.Fatal("must not delete the base branch")
	}
}

func TestRevertMergeCommit(t *testing.T) {
	t.Parallel()
	r := newRevertRepo(t)
	runGitTest(t, r.seed, "checkout", "-b", "feature")
	if err := os.WriteFile(filepath.Join(r.seed, "f.txt"), []byte("f\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGitTest(t, r.seed, "add", "f.txt")
	runGitTest(t, r.seed, "commit", "-m", "feature")
	runGitTest(t, r.seed, "checkout", "main")
	runGitTest(t, r.seed, "merge", "--no-ff", "-m", "merge feature", "feature")
	runGitTest(t, r.seed, "push", "origin", "main")
	if _, err := Revert(t.Context(), r.opts(r.rev(r.seed, "HEAD"), false)); err != nil {
		t.Fatal(err)
	}
	if files := gitOutputOrFatal(t, r.remote, "ls-tree", "--name-only", "main"); files != "a.txt\n" {
		t.Fatalf("files=%q", files)
	}
}

func TestRevertRefusals(t *testing.T) {
	t.Parallel()
	r := newRevertRepo(t)
	bad := r.commit("a.txt", "two\n")
	tip := r.commit("a.txt", "three\n")
	opts := r.opts(bad, false)
	_, err := Revert(t.Context(), opts)
	cerr, ok := errors.AsType[*RevertConflictError](err)
	if !ok || len(cerr.Files) != 1 || cerr.Files[0] != "a.txt" {
		t.Fatalf("%v", err)
	}
	if _, err := os.Stat(opts.Checkout); !os.IsNotExist(err) {
		t.Fatal("conflict checkout left behind")
	}
	runGitTest(t, r.seed, "checkout", "-b", "side")
	runGitTest(t, r.seed, "commit", "--allow-empty", "-m", "side")
	runGitTest(t, r.seed, "push", "origin", "side")
	if _, err := Revert(t.Context(), r.opts(r.rev(r.seed, "HEAD"), false)); err == nil || !strings.Contains(err.Error(), "is not on main") {
		t.Fatalf("%v", err)
	}
	if r.rev(r.remote, "main") != tip {
		t.Fatal("main moved")
	}
}

// The oldest commit of a shallow clone has no parent there, so a revert
// without the full history would remove every file.
func TestRevertShallowClone(t *testing.T) {
	t.Parallel()
	r := newRevertRepo(t)
	bad := r.commit("b.txt", "bad\n")
	shallow := filepath.Join(t.TempDir(), "shallow")
	runGitTest(t, r.seed, "clone", "--depth", "1", "file://"+r.remote, shallow)
	runGitTest(t, shallow, "config", "user.name", "test")
	runGitTest(t, shallow, "config", "user.email", "test@example.com")
	opts := r.opts(bad, false)
	opts.Repo = shallow
	if _, err := Revert(t.Context(), opts); err != nil {
		t.Fatal(err)
	}
	if files := gitOutputOrFatal(t, r.remote, "ls-tree", "--name-only", "main"); files != "a.txt\n" {
		t.Fatalf("files=%q", files)
	}
}
