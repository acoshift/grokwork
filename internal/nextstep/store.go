// Package nextstep keeps what a person told a project's agent to do later: what to wait
// for, and exactly what to do then. It starts nothing itself (internal/bot does).
package nextstep

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/acoshift/grokwork/internal/atomicfile"
)

const (
	// MaxOpen is how many steps one person can have open in a project.
	MaxOpen = 10
	// Lifetime is how long a step waits.
	Lifetime = 30 * 24 * time.Hour
	// MaxPrompt is the longest message of a step, in bytes.
	MaxPrompt = 20_000
	// keepEnded is how long a step that is over is still shown.
	keepEnded = 24 * time.Hour

	// IDPrefix tells the id of a step from that of a session or a deploy.
	IDPrefix = "step_"
)

var (
	// ErrNotFound means that the person has no such step.
	ErrNotFound = errors.New("there is no such step")
	// ErrMoved means that the step is not in the state it was in when it was read.
	ErrMoved = errors.New("this step does not wait any more")
)

// State is how far a step is.
type State string

const (
	Waiting State = "waiting"
	// Held waits for the person: the pull request has commits they have not seen.
	Held State = "held"
	// Started is written down before anything is done. A step that has it while nobody
	// works on it was cut off, and is never tried again.
	Started State = "started"
	// Ran means that it has been done. How that ended is asked from the records of the
	// session, merge, or deploy.
	Ran       State = "ran"
	Failed    State = "failed"
	Cancelled State = "cancelled"
	CutOff    State = "cut_off"
)

// Open reports a step that can still do something.
func (s State) Open() bool { return s == Waiting || s == Held || s == Started }

// Stopped reports a step that will never do what it was for.
func (s State) Stopped() bool { return s == Failed || s == Cancelled || s == CutOff }

// What a session has to reach.
const (
	UntilMerged   = "merged"
	UntilFinished = "finished"
)

// What a step can do. These are the names of the tools that do it.
const (
	StartSession    = "session_start"
	ContinueSession = "session_continue"
	Merge           = "pr_merge"
	Deploy          = "deploy_trigger"
)

// PR is one pull request.
type PR struct {
	Owner  string `json:"owner"`
	Repo   string `json:"repo"`
	Number int    `json:"number"`
	// SHA is the commit that the person knew when they asked for the merge.
	SHA string `json:"sha,omitempty"`
}

// Past is what a session had behind it when the wait began, so that nobody takes an
// older pull request or run for the one that the step waits for.
type Past struct {
	Turns     int      `json:"turns,omitzero"`
	PRs       []string `json:"prs,omitempty"`
	ShippedAt string   `json:"shippedAt,omitempty"`
}

// After is what a step waits for: a session, a pull request, the deploys of one trigger,
// or another step.
type After struct {
	Session string   `json:"session,omitempty"`
	PR      *PR      `json:"pr,omitempty"`
	Deploys []string `json:"deploys,omitempty"`
	Step    string   `json:"step,omitempty"`
	// Until is for a session, also for one that the other step starts.
	Until string `json:"until,omitempty"`
	Past  Past   `json:"past,omitzero"`
}

// Do is what a step does. It is written down with the step and never changes.
type Do struct {
	Tool string `json:"tool"`

	Prompt string `json:"prompt,omitempty"`
	Title  string `json:"title,omitempty"`
	Mode   string `json:"mode,omitempty"`
	Model  string `json:"model,omitempty"`
	Intent string `json:"intent,omitempty"`

	// Session is the one to continue, or whose own pull requests to merge. FromStep is
	// the session that another step starts.
	Session  string `json:"session,omitempty"`
	FromStep string `json:"fromStep,omitempty"`

	PR     *PR    `json:"pr,omitempty"`
	Method string `json:"method,omitempty"`

	Services []string `json:"services,omitempty"`
	Env      string   `json:"env,omitempty"`
	Ref      string   `json:"ref,omitempty"`
	Owner    string   `json:"owner,omitempty"`
	Repo     string   `json:"repo,omitempty"`
}

// Result is what a step started.
type Result struct {
	Session string   `json:"session,omitempty"`
	Past    Past     `json:"past,omitzero"`
	PRs     []PR     `json:"prs,omitempty"`
	Deploys []string `json:"deploys,omitempty"`
}

// Step belongs to a person's chat with a project's agent. Everybody has one chat in a
// project, so the two name it, also after two logins were linked.
type Step struct {
	ID        string `json:"id"`
	Project   string `json:"project"`
	OwnerID   string `json:"ownerId"`
	OwnerName string `json:"ownerName,omitempty"`
	After     After  `json:"after"`
	Do        Do     `json:"do"`

	State State `json:"state"`
	// Why says why it is held or stopped, or what a step that waits needs besides.
	Why string `json:"why,omitempty"`
	// WhyAt is when it began, and Told means that the person was told.
	WhyAt time.Time `json:"whyAt,omitzero"`
	Told  bool      `json:"told,omitzero"`
	// SeenSHA is the commit that a held step was held for.
	SeenSHA string `json:"seenSha,omitempty"`

	CreatedAt time.Time `json:"createdAt"`
	RanAt     time.Time `json:"ranAt,omitzero"`
	EndedAt   time.Time `json:"endedAt,omitzero"`
	Result    Result    `json:"result,omitzero"`
}

func (s Step) needs(id string) bool { return s.After.Step == id || s.Do.FromStep == id }

func (p *PR) clone() *PR {
	if p == nil {
		return nil
	}
	return new(*p)
}

func (s Step) clone() Step {
	s.After.PR, s.Do.PR = s.After.PR.clone(), s.Do.PR.clone()
	s.After.Deploys, s.After.Past.PRs = slices.Clone(s.After.Deploys), slices.Clone(s.After.Past.PRs)
	s.Do.Services = slices.Clone(s.Do.Services)
	s.Result.Past.PRs, s.Result.PRs, s.Result.Deploys = slices.Clone(s.Result.Past.PRs), slices.Clone(s.Result.PRs), slices.Clone(s.Result.Deploys)
	return s
}

// Store is data/next-steps.json, oldest first.
type Store struct {
	mu   sync.Mutex
	path string
	all  []Step
	rev  uint64
}

// New loads the store. A file it cannot read is an error and stays as it is: a new one
// would forget every step.
func New(dataDir string) (*Store, error) {
	s := &Store{path: filepath.Join(dataDir, "next-steps.json")}
	raw, err := os.ReadFile(s.path)
	if errors.Is(err, fs.ErrNotExist) {
		return s, nil
	}
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal(raw, &s.all); err != nil {
		return nil, fmt.Errorf("%s: %w", filepath.Base(s.path), err)
	}
	return s, nil
}

// put replaces everything, or nothing when it cannot be written.
func (s *Store) put(all []Step) error {
	raw, err := json.Marshal(all, jsontext.WithIndent("  "))
	if err != nil {
		return err
	}
	if err := atomicfile.Write(s.path, raw, 0o600); err != nil {
		return err
	}
	s.all = all
	s.rev++
	return nil
}

// Rev changes with every write.
func (s *Store) Rev() uint64 {
	if s == nil {
		return 0
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.rev
}

// All returns every step, oldest first.
func (s *Store) All() []Step {
	return s.filter(func(Step) bool { return true })
}

// Of returns the steps of one person in a project, oldest first.
func (s *Store) Of(project, ownerID string) []Step {
	return s.filter(func(x Step) bool { return x.belongsTo(project, ownerID) })
}

func (s Step) belongsTo(project, ownerID string) bool {
	return ownerID != "" && s.OwnerID == ownerID && strings.EqualFold(s.Project, project)
}

func (s *Store) filter(keep func(Step) bool) []Step {
	if s == nil {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []Step
	for _, x := range s.all {
		if keep(x) {
			out = append(out, x.clone())
		}
	}
	return out
}

// Get returns one step.
func (s *Store) Get(id string) (Step, bool) {
	found := s.filter(func(x Step) bool { return x.ID == id })
	if len(found) == 0 {
		return Step{}, false
	}
	return found[0], true
}

// Add writes a step down. What it waits for must still be able to happen.
func (s *Store) Add(x Step, now time.Time) (Step, error) {
	if s == nil {
		return Step{}, errors.New("next steps are unavailable on this server")
	}
	if len(x.Do.Prompt) > MaxPrompt {
		return Step{}, fmt.Errorf("the message is too long: %d bytes is the limit", MaxPrompt)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	open := 0
	for _, o := range s.all {
		if o.belongsTo(x.Project, x.OwnerID) && o.State.Open() {
			open++
		}
	}
	if open >= MaxOpen {
		return Step{}, fmt.Errorf("there are %d steps already, which is the limit: cancel one first", MaxOpen)
	}
	for _, id := range []string{x.After.Step, x.Do.FromStep} {
		if id != "" && !slices.ContainsFunc(s.all, func(o Step) bool {
			return o.ID == id && o.belongsTo(x.Project, x.OwnerID) && !o.State.Stopped()
		}) {
			return Step{}, fmt.Errorf("%w: %q", ErrNotFound, id)
		}
	}
	var b [4]byte
	_, _ = rand.Read(b[:])
	x = x.clone()
	x.ID, x.State, x.CreatedAt = IDPrefix+hex.EncodeToString(b[:]), Waiting, now.UTC()
	if err := s.put(append(slices.Clone(s.all), x)); err != nil {
		return Step{}, err
	}
	return x.clone(), nil
}

// Update changes a step that is in one of the states from. In any other it returns
// ErrMoved, so of two callers only one can take a step on.
func (s *Store) Update(id string, from []State, fn func(*Step)) (Step, error) {
	if s == nil {
		return Step{}, ErrNotFound
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	i := slices.IndexFunc(s.all, func(x Step) bool { return x.ID == id })
	if i < 0 {
		return Step{}, ErrNotFound
	}
	if !slices.Contains(from, s.all[i].State) {
		return Step{}, ErrMoved
	}
	x := s.all[i].clone()
	fn(&x)
	all := slices.Clone(s.all)
	all[i] = x
	if err := s.put(all); err != nil {
		return Step{}, err
	}
	return x.clone(), nil
}

// Stop ends a step that is in one of the states from, and cancels everything that waits
// for it, also through other steps. It returns them, the step itself first.
func (s *Store) Stop(id string, from []State, state State, why string, now time.Time) ([]Step, error) {
	if s == nil {
		return nil, ErrNotFound
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	all := slices.Clone(s.all)
	i := slices.IndexFunc(all, func(x Step) bool { return x.ID == id })
	if i < 0 {
		return nil, ErrNotFound
	}
	if !slices.Contains(from, all[i].State) {
		return nil, ErrMoved
	}
	all[i].State, all[i].Why, all[i].EndedAt = state, why, now.UTC()
	out := []Step{all[i].clone()}
	// A step can only need an older one, so one pass finds the whole chain.
	for j := i + 1; j < len(all); j++ {
		x := all[j]
		if x.State != Waiting && x.State != Held || !slices.ContainsFunc(out, func(o Step) bool { return x.needs(o.ID) }) {
			continue
		}
		all[j].State, all[j].Why, all[j].EndedAt = Cancelled, "The step that it waited for did not happen.", now.UTC()
		out = append(out, all[j].clone())
	}
	return out, s.put(all)
}

// Remove takes out a step that somebody cancels, with everything that waits for it.
func (s *Store) Remove(project, ownerID, id string) ([]Step, error) {
	if s == nil {
		return nil, ErrNotFound
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	var out, rest []Step
	for _, x := range s.all {
		open := x.State == Waiting || x.State == Held
		switch {
		case x.ID == id && x.belongsTo(project, ownerID):
			if !open {
				return nil, ErrMoved
			}
			out = append(out, x.clone())
		case open && slices.ContainsFunc(out, func(o Step) bool { return x.needs(o.ID) }):
			out = append(out, x.clone())
		default:
			rest = append(rest, x)
		}
	}
	if len(out) == 0 {
		return nil, ErrNotFound
	}
	return out, s.put(rest)
}

// Clear takes out the stopped steps of one person in a project.
func (s *Store) Clear(project, ownerID string) error {
	return s.drop(func(x Step) bool { return x.State.Stopped() && x.belongsTo(project, ownerID) })
}

// Prune drops steps that ended a day ago. One that others still wait for stays.
func (s *Store) Prune(now time.Time) error {
	return s.drop(func(x Step) bool {
		return !x.State.Open() && now.Sub(x.EndedAt) > keepEnded &&
			!slices.ContainsFunc(s.all, func(o Step) bool { return o.State.Open() && o.needs(x.ID) })
	})
}

func (s *Store) drop(is func(Step) bool) error {
	if s == nil {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	rest := slices.DeleteFunc(slices.Clone(s.all), is)
	if len(rest) == len(s.all) {
		return nil
	}
	return s.put(rest)
}

// RewriteActor moves the steps of an account to the one it was linked to.
func (s *Store) RewriteActor(same func(id string) bool, to string) error {
	if s == nil {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	all, changed := slices.Clone(s.all), false
	for i := range all {
		if same(all[i].OwnerID) {
			all[i].OwnerID, changed = to, true
		}
	}
	if !changed {
		return nil
	}
	return s.put(all)
}
