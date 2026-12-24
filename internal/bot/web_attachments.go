package bot

import (
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"strings"

	"github.com/acoshift/grokwork/internal/runjournal"
)

// WebUpload is one file posted through the web UI.
type WebUpload struct {
	Filename string
	Size     int64
	Open     func() (io.ReadCloser, error)
}

func webStagingRoot(dataDir string) string {
	return filepath.Join(dataDir, "attachments", "web")
}

// SaveWebAttachments writes uploads into a fresh staging dir under
// <DataDir>/attachments/web/<id>/ and returns the saved paths.
// cleanup removes the staging dir; callers invoke it when the task
// hand-off fails (on success the bot owns the files).
func (b *Bot) SaveWebAttachments(uploads []WebUpload) (paths []string, cleanup func(), err error) {
	noop := func() {}
	if len(uploads) == 0 {
		return nil, noop, nil
	}
	if b == nil || b.cfg == nil || strings.TrimSpace(b.cfg.DataDir) == "" {
		return nil, noop, fmt.Errorf("bot data dir not configured")
	}
	if len(uploads) > maxAttachments {
		return nil, noop, fmt.Errorf("too many attachments (%d); max is %d", len(uploads), maxAttachments)
	}

	var declaredTotal int64
	for _, u := range uploads {
		if u.Size > maxAttachmentBytes {
			return nil, noop, fmt.Errorf("attachment %q is %s; max per file is %s",
				u.Filename, formatBytes(u.Size), formatBytes(maxAttachmentBytes))
		}
		if u.Size > 0 {
			declaredTotal += u.Size
		}
	}
	if declaredTotal > maxTotalBytes {
		return nil, noop, fmt.Errorf("attachments total %s; max is %s", formatBytes(declaredTotal), formatBytes(maxTotalBytes))
	}

	destDir := filepath.Join(webStagingRoot(b.cfg.DataDir), runjournal.NewTaskID())
	if err := os.MkdirAll(destDir, 0o700); err != nil {
		return nil, noop, fmt.Errorf("create attachment dir: %w", err)
	}
	cleanup = func() { _ = os.RemoveAll(destDir) }
	fail := func(err error) ([]string, func(), error) {
		cleanup()
		return nil, noop, err
	}

	usedNames := map[string]int{}
	out := make([]string, 0, len(uploads))
	var total int64

	for _, u := range uploads {
		name := uniqueFilename(sanitizeFilename(u.Filename), usedNames)
		path := filepath.Join(destDir, name)

		if u.Open == nil {
			return fail(fmt.Errorf("attachment %q has no reader", u.Filename))
		}
		rc, openErr := u.Open()
		if openErr != nil {
			return fail(fmt.Errorf("open %q: %w", u.Filename, openErr))
		}

		n, writeErr := saveWebFile(u.Filename, rc, path, maxAttachmentBytes)
		_ = rc.Close()
		if writeErr != nil {
			return fail(writeErr)
		}
		total += n
		if total > maxTotalBytes {
			return fail(fmt.Errorf("attachments total %s; max is %s", formatBytes(total), formatBytes(maxTotalBytes)))
		}
		out = append(out, path)
	}
	return out, cleanup, nil
}

// StageUpload writes one streamed file into its own staging dir. The caller owns
// it until cleanup; LinkStagedUploads hands copies to tasks. Errors never carry
// a local path, because the caller returns them to a remote agent.
func (b *Bot) StageUpload(name string, r io.Reader, maxBytes int64) (path string, size int64, cleanup func(), err error) {
	noop := func() {}
	if b == nil || b.cfg == nil || strings.TrimSpace(b.cfg.DataDir) == "" {
		return "", 0, noop, fmt.Errorf("bot data dir not configured")
	}
	dir := filepath.Join(webStagingRoot(b.cfg.DataDir), runjournal.NewTaskID())
	if err := os.MkdirAll(dir, 0o700); err != nil {
		log.Printf("warn: stage upload: %v", err)
		return "", 0, noop, fmt.Errorf("could not store the upload")
	}
	cleanup = func() { _ = os.RemoveAll(dir) }
	path = filepath.Join(dir, sanitizeFilename(name))
	size, err = saveWebFile(name, r, path, maxBytes)
	if err != nil {
		cleanup()
		if _, ok := errors.AsType[*os.PathError](err); ok {
			log.Printf("warn: stage upload: %v", err)
			err = fmt.Errorf("could not store the upload")
		}
		return "", 0, noop, err
	}
	return path, size, cleanup, nil
}

// LinkStagedUploads gives a task its own staging dir holding the files at paths,
// with names made unique because every upload has its own dir. The originals
// stay, so a start that fails does not cost the caller a large upload. cleanup
// has the SaveWebAttachments contract: call it when the hand-off fails.
func (b *Bot) LinkStagedUploads(paths []string) (out []string, cleanup func(), err error) {
	noop := func() {}
	if len(paths) == 0 {
		return nil, noop, nil
	}
	if len(paths) > maxAttachments {
		return nil, noop, fmt.Errorf("too many attachments (%d); max is %d", len(paths), maxAttachments)
	}
	dir := filepath.Join(webStagingRoot(b.cfg.DataDir), runjournal.NewTaskID())
	cleanup = func() { _ = os.RemoveAll(dir) }
	fail := func(err error) ([]string, func(), error) {
		cleanup()
		log.Printf("warn: link uploads: %v", err)
		return nil, noop, fmt.Errorf("could not read the uploads")
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fail(err)
	}
	used := map[string]int{}
	for _, p := range paths {
		for {
			dst := filepath.Join(dir, uniqueFilename(filepath.Base(p), used))
			err := os.Link(p, dst)
			if errors.Is(err, os.ErrExist) {
				continue // a generated name met a real one; the next is higher
			}
			if err != nil {
				// No hard links on this filesystem. dst does not exist, so the
				// copy cannot truncate another upload through a link.
				err = copyFile(p, dst)
			}
			if err != nil {
				return fail(err)
			}
			out = append(out, dst)
			break
		}
	}
	return out, cleanup, nil
}

// saveWebFile writes r under dest with a per-file size guard. Type is not
// gated — Discord attachments already accept PDFs and other files; the web
// composers match that.
func saveWebFile(name string, r io.Reader, dest string, maxBytes int64) (int64, error) {
	f, err := os.OpenFile(dest, os.O_CREATE|os.O_WRONLY|os.O_EXCL, 0o600)
	if err != nil {
		return 0, err
	}
	defer f.Close()

	n, err := io.Copy(f, io.LimitReader(r, maxBytes+1))
	if err != nil {
		_ = os.Remove(dest)
		return 0, fmt.Errorf("write %q: %w", name, err)
	}
	if n > maxBytes {
		_ = os.Remove(dest)
		return 0, fmt.Errorf("file exceeds %s limit", formatBytes(maxBytes))
	}
	return n, nil
}

// removeWebStagedAttachments best-effort removes paths under the web staging root
// and then the parent staging dir when empty. Paths outside the root are ignored.
func removeWebStagedAttachments(dataDir string, paths []string) {
	if dataDir == "" || len(paths) == 0 {
		return
	}
	root := filepath.Clean(webStagingRoot(dataDir))
	parents := map[string]struct{}{}
	for _, p := range paths {
		p = filepath.Clean(strings.TrimSpace(p))
		if p == "" || p == "." {
			continue
		}
		if !isUnderDir(root, p) {
			continue
		}
		_ = os.Remove(p)
		parents[filepath.Dir(p)] = struct{}{}
	}
	for dir := range parents {
		if isUnderDir(root, dir) || dir == root {
			_ = os.Remove(dir) // only succeeds when empty
		}
	}
}

func isUnderDir(root, path string) bool {
	root = filepath.Clean(root)
	path = filepath.Clean(path)
	if path == root {
		return false
	}
	prefix := root + string(filepath.Separator)
	return strings.HasPrefix(path, prefix)
}
