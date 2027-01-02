package gitworktree

import (
	"fmt"
	"path/filepath"
	"sync"
	"testing"
)

// Every add prunes first, and a prune must not delete the record of an add that runs.
func TestAddDetachedAtTheSameTime(t *testing.T) {
	t.Parallel()
	repo := t.TempDir()
	runGitTest(t, repo, "init", "-q", "-b", "main")
	runGitTest(t, repo, "commit", "-q", "--allow-empty", "-m", "one")
	sha, err := ResolveRefSHA(t.Context(), repo, "main")
	if err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	var wg sync.WaitGroup
	for i := range 12 {
		wg.Go(func() {
			for n := range 8 {
				path := filepath.Join(root, fmt.Sprintf("%d-%d", i, n))
				if err := AddDetached(t.Context(), repo, path, sha); err != nil {
					t.Error(err)
					return
				}
				if err := Remove(t.Context(), repo, path, ""); err != nil {
					t.Error(err)
				}
			}
		})
	}
	wg.Wait()
}
