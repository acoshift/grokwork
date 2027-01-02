package bot

import (
	"context"
	"io/fs"
	"log"
	"path/filepath"
	"slices"
	"sync"
	"time"

	"github.com/acoshift/grokwork/internal/sessionstore"
)

// worktreeFactsFor is how long a measurement of a worktree that nobody works in counts.
const worktreeFactsFor = 10 * time.Minute

// worktreeSizeFor is how long a size counts. Reading one goes through every file, and
// it is only a figure on a page, so an open page must not make the disk busy.
const worktreeSizeFor = time.Hour

// worktreeRevEvery is how often a measurement that goes on refreshes open pages.
const worktreeRevEvery = 5 * time.Second

// worktreeMeter measures worktrees in the background: reading the size of one goes
// through all its files, which a page must not wait for. One goroutine does it, one
// worktree at a time, and only after somebody looked at the list.
type worktreeMeter struct {
	mu      sync.Mutex
	facts   map[string]worktreeFacts
	running bool
	rev     uint64
}

type worktreeFacts struct {
	path string
	last time.Time
	at   time.Time
	// size is in bytes, as of sizeAt. Nil means that it is not known.
	size   *int64
	sizeAt time.Time
	// unsaved: removing the worktree would lose work. Nil means that it is not known.
	unsaved *bool
}

func (f worktreeFacts) fresh(c idleCandidate, now time.Time) bool {
	return f.path == c.path && f.last.Equal(c.last) && now.Sub(f.at) < worktreeFactsFor
}

// WorktreeFactsRev moves when there are new measurements.
func (b *Bot) WorktreeFactsRev() uint64 {
	if b == nil {
		return 0
	}
	b.worktreeMeter.mu.Lock()
	defer b.worktreeMeter.mu.Unlock()
	return b.worktreeMeter.rev
}

// MeasureWorktrees starts to measure what is not known or old, and returns at once.
func (b *Bot) MeasureWorktrees() {
	m := &b.worktreeMeter
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.running || b.stopping.Load() {
		return
	}
	m.running = true
	go b.measureWorktrees(b.bgContext())
}

func (b *Bot) measureWorktrees(ctx context.Context) {
	m := &b.worktreeMeter
	changed, told := false, time.Now()
	defer func() {
		m.mu.Lock()
		m.running = false
		if changed {
			m.rev++
		}
		m.mu.Unlock()
	}()
	all := b.collectAllWorktrees()
	m.mu.Lock()
	if m.facts == nil {
		m.facts = map[string]worktreeFacts{}
	}
	for id := range m.facts {
		if !slices.ContainsFunc(all, func(c idleCandidate) bool { return c.threadID == id }) {
			delete(m.facts, id)
		}
	}
	m.mu.Unlock()
	for _, c := range all {
		if ctx.Err() != nil {
			return
		}
		m.mu.Lock()
		old := m.facts[c.threadID]
		m.mu.Unlock()
		if old.fresh(c, time.Now()) {
			continue
		}
		f := worktreeFacts{path: c.path, last: c.last}
		if old.path == c.path && old.size != nil && time.Since(old.sizeAt) < worktreeSizeFor {
			f.size, f.sizeAt = old.size, old.sizeAt
		} else if c.onDisk {
			f.size, f.sizeAt = dirSize(ctx, c.path), time.Now()
		}
		// Work in progress is always unsaved, and asking git could get in its way.
		if !b.isThreadBusy(c.threadID) {
			f.unsaved = new(b.hasUnsavedWork(ctx, c))
		}
		if ctx.Err() != nil {
			return
		}
		f.at = time.Now()
		m.mu.Lock()
		m.facts[c.threadID] = f
		changed = true
		if time.Since(told) >= worktreeRevEvery {
			m.rev++
			changed, told = false, time.Now()
		}
		m.mu.Unlock()
	}
}

// worktreeFactsOf is what was measured since c was last worked in.
func (b *Bot) worktreeFactsOf(c idleCandidate) worktreeFacts {
	m := &b.worktreeMeter
	m.mu.Lock()
	defer m.mu.Unlock()
	f := m.facts[c.threadID]
	if f.path != c.path {
		return worktreeFacts{}
	}
	if !f.last.Equal(c.last) {
		f.unsaved = nil // the size is still about right
	}
	return f
}

// hasUnsavedWork reports that a worktree, or another repository of its session, has
// changes that are nowhere else. It is true when nobody can tell.
func (b *Bot) hasUnsavedWork(ctx context.Context, c idleCandidate) bool {
	e, _ := b.sessions.Get(c.threadID)
	e.NormalizePRs()
	repos := e.WorkRepos()
	if !c.inFolder {
		// Where the worktree really is: the session can have an old path, or be gone.
		own := sessionstore.SessionRepo{Cwd: c.path, MainCwd: c.mainCwd, Branch: c.branch}
		if e.WorktreeBranch != "" {
			repos[0].Cwd, repos[0].MainCwd = c.path, c.mainCwd
		} else {
			repos = append(repos, own)
		}
	}
	for _, r := range repos {
		if work, err := repoWork(ctx, r, e.PRs); work || err != nil {
			return true
		}
	}
	return false
}

// dirSize adds up the files in dir, or is nil when they cannot be read. A file that
// goes away meanwhile does not count.
func dirSize(ctx context.Context, dir string) *int64 {
	var size int64
	err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		switch {
		case ctx.Err() != nil:
			return ctx.Err()
		case err != nil && path == dir:
			return err
		case err != nil || !d.Type().IsRegular():
			return nil
		}
		if info, err := d.Info(); err == nil {
			size += info.Size()
		}
		return nil
	})
	if err != nil {
		if ctx.Err() == nil {
			log.Printf("warn: size of a worktree: %v", err)
		}
		return nil
	}
	return &size
}
