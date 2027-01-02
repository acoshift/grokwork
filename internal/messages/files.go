package messages

import (
	"errors"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"regexp"
	"time"

	"github.com/acoshift/grokwork/internal/atomicfile"
	"github.com/acoshift/grokwork/internal/filename"
)

// MaxFiles is how many files one message can have.
const MaxFiles = 10

// leftoverAge keeps the cleanup away from a message that another process is storing.
const leftoverAge = 24 * time.Hour

// File was attached to a message. On disk it is called by its id, so Name is only text.
type File struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Size int64  `json:"size"`
}

var fileIDRe = regexp.MustCompile(`^f_[0-9a-f]{32}$`)

// SaveFiles copies the files at paths for a message that is stored after it. Call discard
// when the message could not be stored. What a crash leaves is removed by New.
func (s *Store) SaveFiles(conversationID string, paths []string) (saved []File, discard func(), err error) {
	if s == nil || !idRe.MatchString(conversationID) {
		return nil, func() {}, ErrNotFound
	}
	dir := filepath.Join(s.dir, conversationID)
	discard = func() {
		for _, f := range saved {
			if err := os.Remove(filepath.Join(dir, f.ID)); err != nil {
				log.Printf("warn: messages: remove an unused file: %v", err)
			}
		}
	}
	fail := func(err error) ([]File, func(), error) {
		discard()
		log.Printf("error: messages: store a file: %v", err)
		return nil, func() {}, errors.New("could not store the files, so nothing was sent")
	}
	if len(paths) == 0 {
		return nil, discard, nil
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fail(err)
	}
	for _, path := range paths {
		data, err := os.ReadFile(path)
		if err != nil {
			return fail(err)
		}
		f := File{ID: "f_" + newHex(), Name: filename.Sanitize(filepath.Base(path)), Size: int64(len(data))}
		if err := atomicfile.Write(filepath.Join(dir, f.ID), data, 0o600); err != nil {
			return fail(err)
		}
		saved = append(saved, f)
	}
	return saved, discard, nil
}

// OpenFile opens a file of a conversation. Who may read it is not asked here.
func (s *Store) OpenFile(conversationID, fileID string) (*os.File, error) {
	if s == nil || !idRe.MatchString(conversationID) || !fileIDRe.MatchString(fileID) {
		return nil, fs.ErrNotExist
	}
	return os.Open(filepath.Join(s.dir, conversationID, fileID))
}

// sweepFiles removes files that no message names: a send was cut off before its message
// was stored. It leaves alone what belongs to a conversation that could not be read.
func (s *Store) sweepFiles(entries []os.DirEntry) {
	before := time.Now().Add(-leftoverAge)
	for _, d := range entries {
		id := d.Name()
		if !d.IsDir() || !idRe.MatchString(id) || s.bad[id] {
			continue
		}
		used := map[string]bool{}
		for _, m := range s.all[id].Messages {
			for _, f := range m.Files {
				used[f.ID] = true
			}
		}
		dir := filepath.Join(s.dir, id)
		files, err := os.ReadDir(dir)
		if err != nil {
			log.Printf("warn: messages: %v", err)
			continue
		}
		for _, f := range files {
			st, err := f.Info()
			if err != nil || used[f.Name()] || !st.Mode().IsRegular() || st.ModTime().After(before) {
				continue
			}
			if err := os.Remove(filepath.Join(dir, f.Name())); err != nil {
				log.Printf("warn: messages: %v", err)
			}
		}
		_ = os.Remove(dir) // only when it is empty
	}
}
