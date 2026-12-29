package checks

import (
	"cmp"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"slices"
	"time"
)

// goCaches can lose any file: the tool makes it again. The other tools take a package
// that lost a file for a whole one, so theirs go all at once.
var goCaches = []string{"go-build", "golangci-lint"}

type cacheFile struct {
	path string
	size int64
	at   time.Time
}

// shrinkCache brings the caches under limit bytes, and returns how much it removed.
func shrinkCache(root string, limit int64) int64 {
	dirs, err := os.ReadDir(root)
	if err != nil {
		return 0
	}
	var files []cacheFile
	var total, freed int64
	whole := map[string]int64{}
	for _, d := range dirs {
		perFile := slices.Contains(goCaches, d.Name())
		_ = filepath.WalkDir(filepath.Join(root, d.Name()), func(p string, f fs.DirEntry, err error) error {
			if err != nil || !f.Type().IsRegular() {
				return nil
			}
			st, err := f.Info()
			if err != nil {
				return nil
			}
			total += st.Size()
			if perFile {
				files = append(files, cacheFile{p, st.Size(), st.ModTime()})
			} else {
				whole[d.Name()] += st.Size()
			}
			return nil
		})
	}
	if total <= limit {
		return 0
	}
	// Below the limit by a fifth, so that this does not happen after every run.
	over := total - limit*4/5
	for name, size := range whole {
		// A cache that has more than a third of all, or everything when space ran out.
		if size <= limit/3 {
			continue
		}
		if err := removeAll(filepath.Join(root, name)); err != nil {
			log.Printf("warn: checks: remove the %s cache: %v", name, err)
			continue
		}
		freed += size
	}
	// Go marks a file as used by its time, about once an hour.
	slices.SortFunc(files, func(a, b cacheFile) int { return cmp.Or(a.at.Compare(b.at), cmp.Compare(a.path, b.path)) })
	for _, f := range files {
		if freed >= over {
			break
		}
		if os.Remove(f.path) == nil {
			freed += f.size
		}
	}
	return freed
}
