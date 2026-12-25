// Package projfiles handles the files of a project folder that are in none of
// its repositories, such as a design spec. Agents change them in place, so every
// change is kept in a hidden git repository outside the folder, where a person
// can find who made it and get an earlier version back.
package projfiles

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"
)

const (
	// MaxFileBytes is the largest file the history keeps.
	MaxFileBytes = 20 << 20
	// MaxList bounds one listing.
	MaxList = 2000
	// maxDiffBytes bounds one file's diff.
	maxDiffBytes = 256 << 10
	// changeTimeout bounds one change on the page, with its two snapshots.
	changeTimeout = 2 * time.Minute
)

var (
	ErrNoFile  = errors.New("file not found")
	ErrBadPath = errors.New("not a project file")
)

// Kinds of a recorded change.
const (
	KindRun     = "run"     // made while a session ran
	KindOutside = "outside" // found before a run started
	KindPerson  = "person"  // made on the page
)

// Note says where a change came from.
type Note struct {
	Kind    string
	Session string
	Actor   string
	// Others are sessions that could change files at the same time, so the
	// change may be theirs.
	Others []string
}

// File is one changed file.
type File struct {
	Path   string `json:"path"`
	Status string `json:"status"` // added | changed | deleted
}

// Change is one recorded set of changes.
type Change struct {
	ID      string    `json:"id"`
	At      time.Time `json:"at"`
	Kind    string    `json:"kind"`
	Session string    `json:"session,omitempty"`
	Actor   string    `json:"actor,omitempty"`
	Others  []string  `json:"others,omitempty"`
	Files   []File    `json:"files"`
}

// Item is one file in the folder now.
type Item struct {
	Path string    `json:"path"`
	Size int64     `json:"size"`
	At   time.Time `json:"at"`
	// NoHistory marks a file too large for the history.
	NoHistory bool `json:"noHistory,omitempty"`
}

// Store keeps the history of every project folder under one directory. The key
// is the folder's own name, which is never used again after a project is
// removed, unlike the project's name.
type Store struct {
	dir   string
	mu    sync.Mutex
	locks map[string]*sync.Mutex
}

func New(dataDir string) *Store {
	return &Store{dir: filepath.Join(dataDir, "project-files"), locks: map[string]*sync.Mutex{}}
}

func (s *Store) lock(root string) func() {
	s.mu.Lock()
	l := s.locks[root]
	if l == nil {
		l = new(sync.Mutex)
		s.locks[root] = l
	}
	s.mu.Unlock()
	l.Lock()
	return l.Unlock
}

func (s *Store) gitDir(root string) string {
	return filepath.Join(s.dir, filepath.Base(filepath.Clean(root))+".git")
}

func (s *Store) git(ctx context.Context, root string, stdin []byte, args ...string) ([]byte, error) {
	args = append([]string{
		"-c", "core.hooksPath=/dev/null", "-c", "core.autocrlf=false", "-c", "core.fsmonitor=false",
		"-c", "core.quotePath=false", "-c", "commit.gpgSign=false", "-c", "advice.addEmbeddedRepo=false",
		"-c", "user.name=grokwork", "-c", "user.email=grokwork@localhost",
	}, args...)
	cmd := exec.CommandContext(ctx, "git", args...)
	cmd.Dir = root
	// The host's git settings must not reach this repository: a filter from
	// them would run on whatever .gitattributes an agent wrote.
	for _, kv := range os.Environ() {
		if !strings.HasPrefix(kv, "GIT_") {
			cmd.Env = append(cmd.Env, kv)
		}
	}
	cmd.Env = append(cmd.Env, "GIT_DIR="+s.gitDir(root), "GIT_WORK_TREE="+root,
		"GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_NOSYSTEM=1", "GIT_TERMINAL_PROMPT=0", "GIT_LITERAL_PATHSPECS=0")
	cmd.Stdin = bytes.NewReader(stdin)
	var out, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &stderr
	if err := cmd.Run(); err != nil {
		msg := strings.TrimSpace(stderr.String())
		if msg == "" {
			msg = err.Error()
		}
		return nil, fmt.Errorf("project files history: %s", msg)
	}
	return out.Bytes(), nil
}

// Snapshot records what changed in root since the last one. It returns a zero
// Change when nothing did.
func (s *Store) Snapshot(ctx context.Context, root string, note Note) (Change, error) {
	defer s.lock(root)()
	return s.snapshot(ctx, root, note)
}

func (s *Store) snapshot(ctx context.Context, root string, note Note) (Change, error) {
	if st, err := os.Stat(root); err != nil || !st.IsDir() {
		return Change{}, fmt.Errorf("project folder is missing")
	}
	if _, err := os.Stat(filepath.Join(s.gitDir(root), "HEAD")); err != nil {
		if err := os.MkdirAll(s.dir, 0o755); err != nil {
			return Change{}, err
		}
		if _, err := s.git(ctx, root, nil, "init", "-q", "--template="); err != nil {
			return Change{}, err
		}
	}
	// -f, since a .gitignore in the folder is a project file and not a rule for
	// this history. The rules here are the excluded paths below.
	spec := []byte(":/\x00")
	err := walk(root, func(rel string, d fs.DirEntry, skip bool) error {
		if skip {
			spec = fmt.Appendf(spec, ":(exclude,literal,top)%s\x00", rel)
		}
		return nil
	})
	if err != nil {
		return Change{}, err
	}
	if _, err := s.git(ctx, root, spec, "add", "-A", "-f", "--pathspec-from-file=-", "--pathspec-file-nul"); err != nil {
		return Change{}, err
	}
	raw, err := s.git(ctx, root, nil, "diff", "--cached", "--name-status", "--no-renames", "-z")
	if err != nil {
		return Change{}, err
	}
	files := parseNameStatus(string(raw))
	if len(files) == 0 {
		return Change{}, nil
	}
	msg := fmt.Sprintf("change\n\nKind: %s\nSession: %s\nActor: %s\nOthers: %s\n",
		oneLine(note.Kind), oneLine(note.Session), oneLine(note.Actor), oneLine(strings.Join(note.Others, " ")))
	if _, err := s.git(ctx, root, []byte(msg), "commit", "-q", "-F", "-"); err != nil {
		return Change{}, err
	}
	list, err := s.history(ctx, root, "HEAD", 1, "", "")
	if err != nil || len(list) == 0 {
		return Change{}, err
	}
	return list[0], nil
}

func oneLine(s string) string {
	return strings.Join(strings.Fields(s), " ")
}

func parseNameStatus(raw string) []File {
	var out []File
	parts := strings.Split(raw, "\x00")
	for i := 0; i+1 < len(parts); i += 2 {
		status := "changed"
		switch strings.TrimSpace(parts[i]) {
		case "A":
			status = "added"
		case "D":
			status = "deleted"
		}
		out = append(out, File{Path: parts[i+1], Status: status})
	}
	return out
}

// walk visits the project files of root. skip is set for what the history
// leaves out: a repository, dependencies, and a file over the limit. The
// contents of a skipped folder are not visited.
func walk(root string, visit func(rel string, d fs.DirEntry, skip bool) error) error {
	return filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			if p == root {
				return err
			}
			// A file can go away while an agent works.
			return nil
		}
		if p == root {
			return nil
		}
		rel, err := filepath.Rel(root, p)
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)
		if d.IsDir() {
			if d.Name() == ".git" || d.Name() == "node_modules" || isRepo(p) {
				if err := visit(rel, d, true); err != nil {
					return err
				}
				return fs.SkipDir
			}
			return nil
		}
		skip := false
		if info, err := d.Info(); err == nil && info.Size() > MaxFileBytes {
			skip = true
		}
		return visit(rel, d, skip)
	})
}

func isRepo(dir string) bool {
	_, err := os.Lstat(filepath.Join(dir, ".git"))
	return err == nil
}

// List returns the project files of root by path. more is set when there are
// over MaxList.
func List(root string) (items []Item, more bool, err error) {
	err = walk(root, func(rel string, d fs.DirEntry, skip bool) error {
		if d.IsDir() {
			return nil
		}
		if len(items) == MaxList {
			more = true
			return fs.SkipAll
		}
		it := Item{Path: rel, NoHistory: skip}
		if info, err := d.Info(); err == nil {
			it.Size, it.At = info.Size(), info.ModTime()
		}
		items = append(items, it)
		return nil
	})
	return items, more, err
}

// Top lists what is directly in root, folders with a trailing slash, and leaves
// out the repositories.
func Top(root string) []string {
	entries, err := os.ReadDir(root)
	if err != nil {
		return nil
	}
	var out []string
	for _, e := range entries {
		switch {
		case e.Name() == ".DS_Store" || e.IsDir() && isRepo(filepath.Join(root, e.Name())):
		case e.IsDir():
			out = append(out, e.Name()+"/")
		default:
			out = append(out, e.Name())
		}
	}
	return out
}

// clean checks that rel names a project file: inside root and in no repository.
func clean(root, rel string) (string, error) {
	rel = strings.TrimSpace(rel)
	if rel == "" || strings.ContainsAny(rel, "\\\x00\r\n") || !filepath.IsLocal(rel) || path.Clean(rel) != rel || rel == "." {
		return "", ErrBadPath
	}
	parts := strings.Split(rel, "/")
	for i, part := range parts {
		if strings.EqualFold(part, ".git") {
			return "", ErrBadPath
		}
		if isRepo(filepath.Join(root, filepath.Join(parts[:i+1]...))) {
			return "", ErrBadPath
		}
	}
	return rel, nil
}

// Open opens a project file for reading. A link that leaves root is refused.
func Open(root, rel string) (*os.File, error) {
	rel, err := clean(root, rel)
	if err != nil {
		return nil, err
	}
	r, err := os.OpenRoot(root)
	if err != nil {
		return nil, err
	}
	defer r.Close()
	f, err := r.Open(rel)
	if err != nil {
		return nil, ErrNoFile
	}
	if st, err := f.Stat(); err != nil || !st.Mode().IsRegular() {
		f.Close()
		return nil, ErrNoFile
	}
	return f, nil
}

// Person is who changes a file on the page.
type Person struct {
	Actor string
	// Running are the sessions that can change files at that moment. What they
	// did so far is recorded along with the change, and may be theirs.
	Running []string
}

// Write saves a file for a person and records it. What the folder held before
// is recorded first, so replacing a file the history keeps never loses the old one.
func (s *Store) Write(ctx context.Context, root, rel string, data []byte, by Person) error {
	return s.change(ctx, root, rel, by, func(r *os.Root, rel string) error {
		if dir := path.Dir(rel); dir != "." {
			if err := r.MkdirAll(dir, 0o755); err != nil {
				return errors.New("could not make the folder")
			}
		}
		if err := r.WriteFile(rel, data, 0o644); err != nil {
			return errors.New("could not write the file")
		}
		return nil
	})
}

// Remove deletes a file for a person and records it.
func (s *Store) Remove(ctx context.Context, root, rel string, by Person) error {
	return s.change(ctx, root, rel, by, func(r *os.Root, rel string) error {
		if st, err := r.Lstat(rel); err != nil || st.IsDir() {
			return ErrNoFile
		}
		if err := r.Remove(rel); err != nil {
			return errors.New("could not delete the file")
		}
		return nil
	})
}

func (s *Store) change(ctx context.Context, root, rel string, by Person, do func(*os.Root, string) error) error {
	defer s.lock(root)()
	rel, err := clean(root, rel)
	if err != nil {
		return err
	}
	// A closed tab must not stop git halfway: the lock it leaves would block every
	// later snapshot.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), changeTimeout)
	defer cancel()
	if _, err := s.snapshot(ctx, root, Note{Kind: KindOutside, Others: by.Running}); err != nil {
		return err
	}
	r, err := os.OpenRoot(root)
	if err != nil {
		return errors.New("project folder is missing")
	}
	defer r.Close()
	if err := do(r, rel); err != nil {
		return err
	}
	_, err = s.snapshot(ctx, root, Note{Kind: KindPerson, Actor: by.Actor})
	return err
}

// Restore puts back the version of a file that change id left, or the one it
// replaced when before is set.
func (s *Store) Restore(ctx context.Context, root, id, rel string, before bool, by Person) error {
	data, err := s.Version(ctx, root, id, rel, before)
	if err != nil {
		return err
	}
	return s.Write(ctx, root, rel, data, by)
}

// Version reads a file as change id left it, or as it was before.
func (s *Store) Version(ctx context.Context, root, id, rel string, before bool) ([]byte, error) {
	rel, err := clean(root, rel)
	if err != nil {
		return nil, err
	}
	if !validID(id) {
		return nil, ErrNoFile
	}
	if before {
		id += "^"
	}
	raw, err := s.git(ctx, root, nil, "cat-file", "blob", id+":"+rel)
	if err != nil {
		return nil, ErrNoFile
	}
	return raw, nil
}

func validID(id string) bool {
	return len(id) == 40 && strings.Trim(id, "0123456789abcdef") == ""
}

// Diff is one file's change as a unified diff.
func (s *Store) Diff(ctx context.Context, root, id, rel string) (text string, clipped bool, err error) {
	if rel, err = clean(root, rel); err != nil {
		return "", false, err
	}
	if !validID(id) {
		return "", false, ErrNoFile
	}
	raw, err := s.git(ctx, root, nil, "show", "--format=", "--no-ext-diff", "--no-textconv", "--no-renames", id, "--", ":(literal,top)"+rel)
	if err != nil {
		return "", false, ErrNoFile
	}
	if len(raw) > maxDiffBytes {
		raw, clipped = raw[:maxDiffBytes], true
	}
	return strings.ToValidUTF8(string(raw), "\uFFFD"), clipped, nil
}

// History lists changes, newest first. session keeps the ones that session
// made or could have made, and rel the ones that touch that file.
func (s *Store) History(ctx context.Context, root string, limit int, session, rel string) ([]Change, error) {
	if rel != "" {
		var err error
		if rel, err = clean(root, rel); err != nil {
			return nil, err
		}
	}
	return s.history(ctx, root, "HEAD", limit, session, rel)
}

// Head is the newest change, or "" when nothing was recorded yet.
func (s *Store) Head(ctx context.Context, root string) string {
	raw, err := s.git(ctx, root, nil, "rev-parse", "--verify", "-q", "HEAD")
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(raw))
}

// Since lists the changes after id, newest first. An empty id lists them all.
func (s *Store) Since(ctx context.Context, root, id string) ([]Change, error) {
	if id == "" {
		return s.history(ctx, root, "HEAD", MaxList, "", "")
	}
	if !validID(id) {
		return nil, ErrNoFile
	}
	return s.history(ctx, root, id+"..HEAD", MaxList, "", "")
}

func (s *Store) history(ctx context.Context, root, revs string, limit int, session, rel string) ([]Change, error) {
	if _, err := s.git(ctx, root, nil, "rev-parse", "--verify", "-q", "HEAD"); err != nil {
		return nil, nil
	}
	args := []string{"log", "-z", "--name-status", "--no-renames", "--format=%x01%H%x02%ct%x02%b%x02", revs}
	if session == "" {
		args = append(args, fmt.Sprintf("-n%d", max(limit, 1)))
	} else {
		args = append(args, "--fixed-strings", "--grep="+oneLine(session))
	}
	if rel != "" {
		args = append(args, "--", ":(literal,top)"+rel)
	}
	raw, err := s.git(ctx, root, nil, args...)
	if err != nil {
		return nil, err
	}
	var out []Change
	for rec := range strings.SplitSeq(string(raw), "\x01") {
		parts := strings.SplitN(rec, "\x02", 4)
		if len(parts) != 4 {
			continue
		}
		var unix int64
		_, _ = fmt.Sscan(parts[1], &unix)
		c := Change{ID: parts[0], At: time.Unix(unix, 0).UTC(), Files: parseNameStatus(strings.TrimLeft(parts[3], "\x00\n"))}
		for line := range strings.SplitSeq(parts[2], "\n") {
			key, v, _ := strings.Cut(line, ": ")
			switch key {
			case "Kind":
				c.Kind = v
			case "Session":
				c.Session = v
			case "Actor":
				c.Actor = v
			case "Others":
				c.Others = strings.Fields(v)
			}
		}
		if session != "" && c.Session != session && !slices.Contains(c.Others, session) {
			continue
		}
		out = append(out, c)
		if len(out) >= max(limit, 1) {
			break
		}
	}
	return out, nil
}
