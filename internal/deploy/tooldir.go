package deploy

import (
	"os"
	"path/filepath"
)

// newToolDir makes the folder for one run's kubectl and gcloud settings. It can
// hold credentials, so it is private and goes when the run ends.
//
// The path is absolute: a step runs in the checkout, where a path relative to the
// data folder would name something else.
func (e *Engine) newToolDir(runID string) (string, error) {
	dir, err := filepath.Abs(filepath.Join(e.root, "tools", runID))
	if err != nil {
		return "", err
	}
	return dir, os.MkdirAll(filepath.Join(dir, "gcloud"), 0o700)
}
