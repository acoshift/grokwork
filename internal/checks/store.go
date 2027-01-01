package checks

import (
	"cmp"
	"crypto/rand"
	"encoding/hex"
	"encoding/json/v2"
	"errors"
	"io"
	"log"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/acoshift/grokwork/internal/atomicfile"
)

// Status is the state of a run or of one check in it.
type Status string

const (
	Queued  Status = "queued"
	Running Status = "running"
	Passed  Status = "passed"
	Failed  Status = "failed"
	// Cancelled was stopped by a person or replaced by a newer commit.
	Cancelled Status = "cancelled"
	// Interrupted was cut off by a restart. The commit is checked again.
	Interrupted Status = "interrupted"
	// Skipped is a check that the change does not need, or a commit without checks.
	Skipped Status = "skipped"
)

// Ended reports whether nothing more will happen.
func (s Status) Ended() bool { return s != Queued && s != Running }

const (
	keepRuns = 500
	keepFor  = 30 * 24 * time.Hour
)

// PR names a pull request of a project.
type PR struct {
	Project string `json:"project"`
	Owner   string `json:"owner"`
	Repo    string `json:"repo"`
	Number  int    `json:"number"`
}

// Same ignores the case of the owner and repository, as GitHub does.
func (p PR) Same(q PR) bool {
	return p.Project == q.Project && p.Number == q.Number && strings.EqualFold(p.Owner, q.Owner) && strings.EqualFold(p.Repo, q.Repo)
}

// Run is all checks of one commit.
type Run struct {
	ID string `json:"id"`
	// PR has no number when Session is set: the checks are of the files that a session
	// has now, and GitHub knows nothing of that commit. With neither, the commit went
	// to Branch without a pull request.
	PR
	Session string `json:"session,omitempty"`
	Title   string `json:"title,omitempty"`
	Branch  string `json:"branch"`
	Base    string `json:"base,omitempty"`
	SHA     string `json:"sha"`
	// Commit is what was checked when it is not SHA itself: SHA merged into the base.
	// BaseSHA is where the base branch was then. Conflict says that the two do not
	// merge, so SHA was checked alone.
	Commit   string `json:"commit,omitempty"`
	BaseSHA  string `json:"baseSha,omitempty"`
	Conflict bool   `json:"conflict,omitzero"`
	// Tree is git's hash of all files that were checked.
	Tree   string `json:"tree,omitempty"`
	Status Status `json:"status"`
	// Note is why there is no result, or why the checks could not start.
	Note   string  `json:"note,omitempty"`
	Checks []Check `json:"checks,omitempty"`
	// OwnFile is set when the pull request changes the checks file, so it decides itself
	// what is checked.
	OwnFile bool `json:"ownFile,omitzero"`
	// Reported is what GitHub was told, by context. ReportError is why the last try to
	// tell it more failed.
	Reported    map[string]string `json:"reported,omitempty"`
	ReportError string            `json:"reportError,omitempty"`
	// By is who asked for it. Empty when a new commit did.
	By string `json:"by,omitempty"`
	// Agent is set when the agent of Session asked for it.
	Agent bool `json:"agent,omitzero"`
	// Ship is set for the checks before a push to the primary branch without a pull
	// request.
	Ship bool `json:"ship,omitzero"`
	// SecretsRev says which secrets of the project the run had, as a number that says
	// nothing about them.
	SecretsRev int `json:"secretsRev,omitzero"`
	// Reuse takes over checks that passed on the same files before.
	Reuse     bool      `json:"-"`
	QueuedAt  time.Time `json:"queuedAt"`
	StartedAt time.Time `json:"startedAt,omitzero"`
	EndedAt   time.Time `json:"endedAt,omitzero"`
}

// Check is one check of a run, with what the file said at that commit.
type Check struct {
	Name string `json:"name"`
	// From is the run that this result was taken over from. The log is there.
	From      string    `json:"from,omitempty"`
	Dir       string    `json:"dir,omitempty"`
	Run       string    `json:"run"`
	TimeoutMs int       `json:"timeoutMs"`
	Status    Status    `json:"status"`
	ExitCode  int       `json:"exitCode,omitzero"`
	Error     string    `json:"error,omitempty"`
	LogCut    bool      `json:"logCut,omitzero"`
	StartedAt time.Time `json:"startedAt,omitzero"`
	EndedAt   time.Time `json:"endedAt,omitzero"`
}

// replaces reports whether r makes an older run pointless.
func (r Run) replaces(old Run) bool {
	return r.Session == old.Session && r.Same(old.PR)
}

func (r Run) clone() Run {
	r.Checks = slices.Clone(r.Checks)
	r.Reported = maps.Clone(r.Reported)
	return r
}

// ErrNoRun means that there is no such run.
var ErrNoRun = errors.New("there is no such check run")

var runIDRe = regexp.MustCompile(`^c_[0-9a-f]{16}$`)

func newRunID() string {
	b := make([]byte, 8)
	_, _ = rand.Read(b) // it never fails
	return "c_" + hex.EncodeToString(b)
}

// Store is data/checks/runs: a file for each run, and a folder with its logs.
type Store struct {
	dir string
	mu  sync.Mutex
	all map[string]Run
	rev uint64
}

func newStore(dir string) (*Store, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	s := &Store{dir: dir, all: map[string]Run{}}
	files, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	for _, f := range files {
		id, ok := strings.CutSuffix(f.Name(), ".json")
		if !ok || !runIDRe.MatchString(id) {
			continue
		}
		var r Run
		raw, err := os.ReadFile(filepath.Join(dir, f.Name()))
		if err == nil {
			err = json.Unmarshal(raw, &r)
		}
		if err != nil || r.ID != id {
			// A lost result costs one more run of the checks, and no more.
			log.Printf("warn: checks: skip %s: %v", f.Name(), err)
			continue
		}
		s.all[id] = r
	}
	return s, nil
}

func (s *Store) save(r Run) error {
	raw, err := json.Marshal(r)
	if err != nil {
		return err
	}
	if err := atomicfile.Write(filepath.Join(s.dir, r.ID+".json"), raw, 0o600); err != nil {
		return err
	}
	s.all[r.ID] = r
	s.rev++
	return nil
}

// Rev changes with every change of a run.
func (s *Store) Rev() uint64 {
	if s == nil {
		return 0
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.rev
}

func (s *Store) add(r Run) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.save(r.clone())
}

func (s *Store) update(id string, fn func(*Run)) (Run, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	r, ok := s.all[id]
	if !ok {
		return Run{}, ErrNoRun
	}
	r = r.clone()
	fn(&r)
	return r.clone(), s.save(r)
}

// Reported records what GitHub was told about a run, or why it could not be told.
func (s *Store) Reported(id string, told map[string]string, why string) error {
	_, err := s.update(id, func(r *Run) {
		if r.Reported == nil {
			r.Reported = map[string]string{}
		}
		maps.Copy(r.Reported, told)
		r.ReportError = why
	})
	return err
}

// Get returns one run.
func (s *Store) Get(id string) (Run, error) {
	if s == nil {
		return Run{}, ErrNoRun
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	r, ok := s.all[id]
	if !ok {
		return Run{}, ErrNoRun
	}
	return r.clone(), nil
}

// List returns the runs that keep accepts, the newest first.
func (s *Store) List(keep func(Run) bool) []Run {
	if s == nil {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []Run
	for _, r := range s.all {
		if keep(r) {
			out = append(out, r.clone())
		}
	}
	slices.SortFunc(out, func(a, b Run) int { return cmp.Or(b.QueuedAt.Compare(a.QueuedAt), strings.Compare(b.ID, a.ID)) })
	return out
}

// Latest returns the newest run of a pull request.
func (s *Store) Latest(pr PR) (Run, bool) {
	list := s.List(func(r Run) bool { return r.Session == "" && r.Same(pr) })
	if len(list) == 0 {
		return Run{}, false
	}
	return list[0], true
}

// prune removes runs that are old, with their logs.
func (s *Store) prune(now time.Time) {
	for i, r := range s.List(func(r Run) bool { return r.Status.Ended() }) {
		if i < keepRuns && now.Sub(r.QueuedAt) < keepFor {
			continue
		}
		s.mu.Lock()
		delete(s.all, r.ID)
		s.rev++
		s.mu.Unlock()
		if err := errors.Join(os.Remove(filepath.Join(s.dir, r.ID+".json")), os.RemoveAll(filepath.Join(s.dir, r.ID))); err != nil {
			log.Printf("warn: checks: remove run %s: %v", r.ID, err)
		}
	}
}

func (s *Store) logPath(id, check string) (string, error) {
	if !runIDRe.MatchString(id) || !nameRe.MatchString(check) {
		return "", ErrNoRun
	}
	return filepath.Join(s.dir, id, check+".log"), nil
}

func (s *Store) createLog(id, check string) (*os.File, error) {
	p, err := s.logPath(id, check)
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		return nil, err
	}
	return os.OpenFile(p, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
}

// ReadLog returns the last limit bytes of a check's log, or all of it when limit is 0,
// and whether something before that was left out.
func (s *Store) ReadLog(id, check string, limit int64) (text []byte, clipped bool, err error) {
	if r, err := s.Get(id); err == nil {
		if i := slices.IndexFunc(r.Checks, func(c Check) bool { return c.Name == check }); i >= 0 {
			id = cmp.Or(r.Checks[i].From, id)
		}
	}
	p, err := s.logPath(id, check)
	if err != nil {
		return nil, false, err
	}
	f, err := os.Open(p)
	if errors.Is(err, os.ErrNotExist) {
		return nil, false, nil // it has not started
	}
	if err != nil {
		return nil, false, err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return nil, false, err
	}
	if limit > 0 && st.Size() > limit {
		clipped = true
		if _, err := f.Seek(-limit, io.SeekEnd); err != nil {
			return nil, false, err
		}
	}
	text, err = io.ReadAll(f)
	return text, clipped, err
}
