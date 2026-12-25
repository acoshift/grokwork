package web

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"unicode"
	"unicode/utf8"
)

func validCloneProjectName(name string) error {
	if name == "" {
		return fmt.Errorf("project name is required")
	}
	if utf8.RuneCountInString(name) > 64 {
		return fmt.Errorf("project name must be at most 64 characters")
	}
	if name == "." || name == ".." || strings.HasPrefix(name, ".") || strings.HasPrefix(name, "-") || filepath.Base(name) != name {
		return fmt.Errorf("project name must be a single directory name")
	}
	for _, r := range name {
		if r < 0x20 || r == 0x7f || unicode.IsSpace(r) || strings.ContainsRune(`/\:?*[]^~`, r) {
			return fmt.Errorf("project name must be a single directory name")
		}
	}
	return nil
}

func resolveReposRoot(root string) (string, error) {
	if strings.TrimSpace(root) == "" {
		return "", fmt.Errorf("data directory is not configured")
	}
	abs, err := filepath.Abs(root)
	if err != nil {
		return "", err
	}
	if err := os.MkdirAll(abs, 0o755); err != nil {
		return "", err
	}
	resolved, err := filepath.EvalSymlinks(abs)
	if err != nil {
		return "", err
	}
	return resolved, nil
}

func dirInside(parent, child string) (bool, error) {
	parent = filepath.Clean(parent)
	child = filepath.Clean(child)
	if parent == "" || child == "" {
		return false, fmt.Errorf("empty path")
	}
	if p, err := filepath.EvalSymlinks(parent); err == nil {
		parent = p
	}
	if c, err := filepath.EvalSymlinks(child); err == nil {
		child = c
	}
	rel, err := filepath.Rel(parent, child)
	if err != nil {
		return false, err
	}
	if rel == "." {
		return true, nil
	}
	return rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)), nil
}

// removeCloneDir deletes dir only when it is a real directory inside parent.
// A symlink is left alone so cleanup cannot follow it out of the clone root.
func removeCloneDir(parent, dir string) {
	st, err := os.Lstat(dir)
	if err != nil || !st.IsDir() {
		return
	}
	parentReal, err := filepath.EvalSymlinks(parent)
	if err != nil {
		return
	}
	dirReal, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return
	}
	rel, err := filepath.Rel(parentReal, dirReal)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return
	}
	_ = os.RemoveAll(dir)
}
