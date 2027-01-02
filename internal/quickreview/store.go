package quickreview

import (
	"bytes"
	"cmp"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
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

// Record is the last look at a pull request, and its deep reviews. A failed look keeps
// the result before it.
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
	// Rules is what the fixed rules say about HeadSHA, and Passed the checks in
	// Rules.Tests that have passed on it.
	Rules  Rules    `json:"rules,omitzero"`
	Passed []string `json:"passed,omitempty"`

	// FixSession is the session that was asked to fix the findings.
	FixSession string `json:"fixSession,omitempty"`

	FailedSHA string    `json:"failedSha,omitempty"`
	FailedAt  time.Time `json:"failedAt,omitzero"`
	Error     string    `json:"error,omitempty"`
	// Tries counts the failures on FailedSHA.
	Tries int `json:"tries,omitzero"`
	// Automatic counts the looks nobody asked for.
	Automatic int `json:"automatic,omitzero"`

	// Deeps are the deep reviews, the newest last.
	Deeps []DeepReview `json:"deeps,omitempty"`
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
	r.Rules = r.Rules.clone()
	r.Passed = slices.Clone(r.Passed)
	r.Deeps = slices.Clone(r.Deeps)
	for i := range r.Deeps {
		r.Deeps[i].Findings = slices.Clone(r.Deeps[i].Findings)
	}
	return r
}

func (r Record) last() time.Time {
	at := r.At
	if r.FailedAt.After(at) {
		at = r.FailedAt
	}
	for _, d := range r.Deeps {
		if d.last().After(at) {
			at = d.last()
		}
	}
	return at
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

// NoteChecks records which tests of a commit have passed, in every project that looked
// at the pull request. It reports whether that changed anything.
func (s *Store) NoteChecks(owner, repo string, number int, head string, now time.Time, results []CheckResult) (bool, error) {
	if s == nil || head == "" {
		return false, nil
	}
	s.mu.Lock()
	var due []PR
	for _, r := range s.records {
		if r.PR.Number == number && strings.EqualFold(r.PR.Owner, owner) && strings.EqualFold(r.PR.Repo, repo) &&
			strings.EqualFold(r.HeadSHA, head) && !slices.Equal(r.Passed, r.Rules.PassedTests(results)) {
			due = append(due, r.PR)
		}
	}
	s.mu.Unlock()
	for _, pr := range due {
		if err := s.Update(pr, now, func(r *Record) {
			if strings.EqualFold(r.HeadSHA, head) {
				r.Passed = r.Rules.PassedTests(results)
			}
		}); err != nil {
			return false, err
		}
	}
	return len(due) > 0, nil
}

// Update changes the record of a pull request, a new one if there is none, and saves.
func (s *Store) Update(pr PR, now time.Time, fn func(*Record)) error {
	return s.update(pr, now, func(r *Record) bool {
		fn(r)
		return true
	})
}

// update saves only when fn reports a change.
func (s *Store) update(pr PR, now time.Time, fn func(*Record) bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	r := s.records[pr.key()].clone()
	r.PR = pr
	if !fn(&r) {
		return nil
	}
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
	At      time.Time `json:"at"`
	Project string    `json:"project"`
	// User is who the turn was for, or what: "Session titles". Empty is a quick review.
	User   string         `json:"user,omitempty"`
	UserID string         `json:"userId,omitempty"`
	Agent  string         `json:"agent,omitempty"`
	Model  string         `json:"model,omitempty"`
	Usage  *history.Usage `json:"usage"`
}

// AddTurns records turns that are in no session's log: of one-off calls, and of a
// session whose log was deleted. The file is part of the spend report. A turn without
// usage is recorded too: its cost is not known, which is different from none. at and
// project are for turns that do not have their own.
func (s *Store) AddTurns(at time.Time, project string, turns ...history.Turn) error {
	if s == nil || len(turns) == 0 {
		return nil
	}
	var buf bytes.Buffer
	for _, t := range turns {
		u := use{At: at.UTC(), Project: cmp.Or(t.Project, project), UserID: t.UserID, User: t.User, Agent: t.Agent, Model: t.Model, Usage: t.Usage}
		if own, err := time.Parse(time.RFC3339, t.At); err == nil {
			u.At = own.UTC()
		}
		line, err := json.Marshal(u)
		if err != nil {
			return err
		}
		buf.Write(append(line, '\n'))
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	f, err := os.OpenFile(s.usagePath(), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	_, err = f.Write(buf.Bytes())
	s.uses++
	return errors.Join(err, f.Close())
}

// UsageRev changes with every AddTurns.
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
	var th history.Thread
	if _, err := s.TurnsFrom(0, func(t history.Turn) { th.Turns = append(th.Turns, t) }); err != nil {
		return err
	}
	return fn(th)
}

// TurnsFrom calls fn for each call recorded after offset, and returns the offset for
// the next time. The file only ever grows.
func (s *Store) TurnsFrom(offset int64, fn func(history.Turn)) (int64, error) {
	if s == nil {
		return offset, nil
	}
	f, err := os.Open(s.usagePath())
	if errors.Is(err, fs.ErrNotExist) {
		return offset, nil
	}
	if err != nil {
		return offset, err
	}
	defer f.Close()
	if _, err := f.Seek(offset, io.SeekStart); err != nil {
		return offset, err
	}
	raw, err := io.ReadAll(f)
	if err != nil {
		return offset, err
	}
	// The last line may still be in the writing.
	raw = raw[:bytes.LastIndexByte(raw, '\n')+1]
	for line := range bytes.Lines(raw) {
		var u use
		// A line cut off by a crash is not worth the whole report.
		if json.Unmarshal(line, &u) != nil {
			continue
		}
		fn(history.Turn{
			At: u.At.Format(time.RFC3339), User: cmp.Or(u.User, "Quick review"), UserID: u.UserID, Project: u.Project,
			Agent: u.Agent, Model: u.Model, Usage: u.Usage,
		})
	}
	return offset + int64(len(raw)), nil
}
