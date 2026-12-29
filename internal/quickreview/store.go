package quickreview

import (
	"bufio"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/acoshift/grokwork/internal/atomicfile"
	"github.com/acoshift/grokwork/internal/history"
)

// keep is how long a record stays after its last look.
const keep = 90 * 24 * time.Hour

// PR names a pull request in one project. Two projects that track the same one have
// a record each, since their settings differ.
type PR struct {
	Project string `json:"project"`
	Owner   string `json:"owner"`
	Repo    string `json:"repo"`
	Number  int    `json:"number"`
}

func (p PR) key() string {
	return strings.ToLower(fmt.Sprintf("%s\x00%s/%s#%d", p.Project, p.Owner, p.Repo, p.Number))
}

// Record is the last look at a pull request. A failed one keeps the result before it.
type Record struct {
	PR PR `json:"pr"`

	// HeadSHA is the commit Review is about. Empty when no look has succeeded.
	HeadSHA string    `json:"headSha,omitempty"`
	At      time.Time `json:"at,omitzero"`
	Model   string    `json:"model,omitempty"`
	Review  Review    `json:"review,omitzero"`
	Files   int       `json:"files,omitzero"`
	// Unread are the changed files the model saw in part or not at all.
	Unread []string `json:"unread,omitempty"`
	// Sensitive are the changed files under the project's sensitive paths.
	Sensitive []string `json:"sensitive,omitempty"`

	// FixSession is the session that was asked to fix the findings.
	FixSession string `json:"fixSession,omitempty"`

	FailedSHA string    `json:"failedSha,omitempty"`
	FailedAt  time.Time `json:"failedAt,omitzero"`
	Error     string    `json:"error,omitempty"`
	// Tries counts the failures on FailedSHA.
	Tries int `json:"tries,omitzero"`
	// Automatic counts the looks nobody asked for.
	Automatic int `json:"automatic,omitzero"`
}

// High is the number of findings with high severity.
func (r Record) High() int {
	n := 0
	for _, f := range r.Review.Findings {
		if f.Severity == High {
			n++
		}
	}
	return n
}

// Deep reports whether the change should get a deep review.
func (r Record) Deep() bool { return r.Review.DeepReview || len(r.Sensitive) > 0 }

func (r Record) clone() Record {
	r.Review.Check = slices.Clone(r.Review.Check)
	r.Review.Findings = slices.Clone(r.Review.Findings)
	r.Unread = slices.Clone(r.Unread)
	r.Sensitive = slices.Clone(r.Sensitive)
	return r
}

func (r Record) last() time.Time {
	if r.FailedAt.After(r.At) {
		return r.FailedAt
	}
	return r.At
}

// Store keeps the records, and what the looks used, under data/quick-reviews.
type Store struct {
	mu      sync.Mutex
	dir     string
	records map[string]Record
	uses    uint64
}

// New loads the store. A records file that cannot be read is set aside: the looks
// can be taken again.
func New(dataDir string) (*Store, error) {
	s := &Store{dir: filepath.Join(dataDir, "quick-reviews"), records: map[string]Record{}}
	if err := os.MkdirAll(s.dir, 0o700); err != nil {
		return nil, err
	}
	raw, err := os.ReadFile(s.recordsPath())
	if errors.Is(err, fs.ErrNotExist) {
		return s, nil
	}
	if err != nil {
		return nil, err
	}
	var list []Record
	if err := json.Unmarshal(raw, &list); err != nil {
		log.Printf("warn: quick reviews: %v; starting without the earlier ones", err)
		return s, os.Rename(s.recordsPath(), s.recordsPath()+".bad")
	}
	for _, r := range list {
		s.records[r.PR.key()] = r
	}
	return s, nil
}

func (s *Store) recordsPath() string { return filepath.Join(s.dir, "reviews.json") }
func (s *Store) usagePath() string   { return filepath.Join(s.dir, "usage.jsonl") }

// Get returns the record of a pull request.
func (s *Store) Get(pr PR) (Record, bool) {
	if s == nil {
		return Record{}, false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	r, ok := s.records[pr.key()]
	return r.clone(), ok
}

// Update changes the record of a pull request, a new one if there is none, and saves.
func (s *Store) Update(pr PR, now time.Time, fn func(*Record)) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	r := s.records[pr.key()].clone()
	r.PR = pr
	fn(&r)
	s.records[pr.key()] = r
	list := make([]Record, 0, len(s.records))
	for k, r := range s.records {
		if now.Sub(r.last()) > keep {
			delete(s.records, k)
			continue
		}
		list = append(list, r)
	}
	slices.SortFunc(list, func(a, b Record) int { return strings.Compare(a.PR.key(), b.PR.key()) })
	raw, err := json.Marshal(list)
	if err != nil {
		return err
	}
	return atomicfile.Write(s.recordsPath(), raw, 0o600)
}

// use is one call to a model.
type use struct {
	At      time.Time      `json:"at"`
	Project string         `json:"project"`
	Agent   string         `json:"agent,omitempty"`
	Model   string         `json:"model,omitempty"`
	Usage   *history.Usage `json:"usage"`
}

// AddUsage records what one call used, also a call whose answer was no good.
func (s *Store) AddUsage(at time.Time, project, agent, model string, u *history.Usage) error {
	if s == nil || u == nil {
		return nil
	}
	line, err := json.Marshal(use{At: at.UTC(), Project: project, Agent: agent, Model: model, Usage: u})
	if err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	f, err := os.OpenFile(s.usagePath(), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	_, err = f.Write(append(line, '\n'))
	s.uses++
	return errors.Join(err, f.Close())
}

// UsageRev changes with every AddUsage.
func (s *Store) UsageRev() uint64 {
	if s == nil {
		return 0
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.uses
}

// Walk gives the spend report the calls as turns of a thread without an id.
func (s *Store) Walk(fn func(history.Thread) error) error {
	if s == nil {
		return nil
	}
	f, err := os.Open(s.usagePath())
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	defer f.Close()
	var th history.Thread
	lines := bufio.NewScanner(f)
	for lines.Scan() {
		var u use
		// A line cut off by a crash is not worth the whole report.
		if json.Unmarshal(lines.Bytes(), &u) != nil {
			continue
		}
		th.Turns = append(th.Turns, history.Turn{
			At: u.At.Format(time.RFC3339), User: "Quick review", Project: u.Project,
			Agent: u.Agent, Model: u.Model, Usage: u.Usage,
		})
	}
	return errors.Join(lines.Err(), fn(th))
}
