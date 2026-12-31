package gitworktree

import (
	"path/filepath"
	"sync"
)

// worktreeLocks has a *sync.RWMutex for each repository, by its resolved path.
var worktreeLocks sync.Map

// lockWorktrees keeps the commands that delete worktree records away from an add in
// the same repository, and returns the unlock.
//
// "git worktree add" makes its record before the worktree's folder is complete. A
// prune in that moment takes the record for a stale one, and a remove of the last
// other worktree deletes the folder that holds the records. Either way the add
// fails. Every add here prunes first, so two at the same time are enough. Adds do not
// disturb each other and share the lock: in a big repository one takes seconds.
func lockWorktrees(repo, command string) (unlock func()) {
	key := repo
	if abs, err := filepath.Abs(key); err == nil {
		key = abs
	}
	if real, err := filepath.EvalSymlinks(key); err == nil {
		key = real
	}
	v, _ := worktreeLocks.LoadOrStore(key, new(sync.RWMutex))
	mu := v.(*sync.RWMutex)
	if command == "add" {
		mu.RLock()
		return mu.RUnlock
	}
	mu.Lock()
	return mu.Unlock
}
