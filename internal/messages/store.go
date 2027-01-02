// Package messages keeps what people write to each other in Grok Work, in
// data/messages: one file for each conversation, and beside it a folder with the files
// that people attached. It is not email, and nothing leaves the server.
//
// The store knows nothing about access. Who may read, write, or answer an offer is
// decided in internal/bot, on every call.
package messages

import (
	"cmp"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"
	"uuid"

	"github.com/acoshift/grokwork/internal/atomicfile"
)

const (
	MaxPeople   = 20
	MaxSubject  = 200    // characters
	MaxText     = 20_000 // characters
	MaxMessages = 500
)

// Via says who wrote a message when it was not the person.
type Via string

const (
	ByPerson       Via = ""
	ByProjectAgent Via = "project-agent"
	BySessionAgent Via = "session-agent"
	// ByAgent is an agent of the person's own, on the user MCP.
	ByAgent Via = "agent"
)

// Event marks a line that grokwork wrote about an offer. Its text is the reason that
// somebody gave, or empty.
type Event string

const (
	Accepted  Event = "accepted"
	Declined  Event = "declined"
	Withdrawn Event = "withdrawn"
)

// Offer is a hand-over that waits for an answer.
type Offer struct {
	SessionID string `json:"sessionId"`
	To        string `json:"to"`
	// Owner is who owned the session when it was offered. When someone else owns it,
	// the offer is out of date.
	Owner string `json:"owner,omitempty"`
	// AsEngineer hands over a case from its engineer, and leaves its owner.
	AsEngineer bool `json:"asEngineer,omitempty"`
	// Answer is empty while nobody answered.
	Answer Event     `json:"answer,omitempty"`
	At     time.Time `json:"at,omitzero"` // of the answer
}

type Message struct {
	ID   string    `json:"id"`
	At   time.Time `json:"at"`
	From string    `json:"from"`
	Text string    `json:"text,omitempty"`
	Via  Via       `json:"via,omitempty"`
	// SessionID is the session whose agent wrote this.
	SessionID string `json:"sessionId,omitempty"`
	Offer     *Offer `json:"offer,omitempty"`
	Event     Event  `json:"event,omitempty"`
	Files     []File `json:"files,omitempty"`
}

// Link is what a conversation is about. At most one of its parts is set.
type Link struct {
	SessionID string `json:"sessionId,omitempty"` // also a case
	// PR and Issue are owner/repo#number.
	PR    string `json:"pr,omitempty"`
	Issue string `json:"issue,omitempty"`
	// Title is of the pull request or issue, as it was. A session's is read when shown.
	Title string `json:"title,omitempty"`
}

// Mine is what one person did with a conversation.
type Mine struct {
	// Read is how many messages they have seen.
	Read int `json:"read,omitzero"`
	// Archived is how many there were when they archived it, so a new one brings it back.
	Archived int `json:"archived,omitzero"`
	// Remind is nobody else's business: it is never shown to the others.
	Remind Reminder `json:"remind,omitzero"`
}

// Reminder tells somebody that nobody has answered them. Whatever counts as an answer
// takes it away (see Add).
type Reminder struct {
	At time.Time `json:"at,omitzero"`
	// Offer is the message with the offer that it waits for, if there is one.
	Offer string `json:"offer,omitempty"`
	// Sent says that they were told.
	Sent bool `json:"sent,omitzero"`
}

type Conversation struct {
	ID       string          `json:"id"`
	Project  string          `json:"project"`
	Subject  string          `json:"subject"`
	People   []string        `json:"people"`
	Link     Link            `json:"link,omitzero"`
	Messages []Message       `json:"messages"`
	State    map[string]Mine `json:"state,omitempty"`
}

func (c Conversation) clone() Conversation {
	c.People = slices.Clone(c.People)
	c.Messages = slices.Clone(c.Messages)
	for i, m := range c.Messages {
		if m.Offer != nil {
			c.Messages[i].Offer = new(*m.Offer)
		}
		c.Messages[i].Files = slices.Clone(m.Files)
	}
	c.State = maps.Clone(c.State)
	return c
}

// Has reports whether the account is in the conversation.
func (c Conversation) Has(actor string) bool { return actor != "" && slices.Contains(c.People, actor) }

func (c Conversation) Unread(actor string) bool { return c.State[actor].Read < len(c.Messages) }

func (c Conversation) Archived(actor string) bool {
	return c.State[actor].Archived >= len(c.Messages)
}

// UpdatedAt is when the newest message was written.
func (c Conversation) UpdatedAt() time.Time {
	if len(c.Messages) == 0 {
		return time.Time{}
	}
	return c.Messages[len(c.Messages)-1].At
}

// Find returns a message by id, or nil.
func (c *Conversation) Find(id string) *Message {
	i := slices.IndexFunc(c.Messages, func(m Message) bool { return m.ID == id })
	if i < 0 {
		return nil
	}
	return &c.Messages[i]
}

// Add appends m, which its author has read.
//
// It also ends the reminders that it answers: those of everybody but its author, and with
// the end of an offer also the author's own. Another message of the same person is no
// answer, so a reminder that they still wait for stays. One that they had already is over,
// because they did something about it.
func (c *Conversation) Add(m Message) error {
	if len(c.Messages) >= MaxMessages {
		return fmt.Errorf("this conversation is full (%d messages): start a new one", MaxMessages)
	}
	c.Messages = append(c.Messages, m)
	for id, x := range c.State {
		if id != m.From || x.Remind.Sent || m.Event != "" && x.Remind.Offer != "" {
			c.SetReminder(id, Reminder{})
		}
	}
	c.set(m.From, func(x *Mine) { x.Read = len(c.Messages) })
	return nil
}

func (c *Conversation) set(actor string, change func(*Mine)) {
	if c.State == nil {
		c.State = map[string]Mine{}
	}
	x := c.State[actor]
	change(&x)
	c.State[actor] = x
}

// SetRead marks all of it as seen by actor, or the newest message as not seen.
func (c *Conversation) SetRead(actor string, read bool) {
	c.set(actor, func(x *Mine) {
		x.Read = len(c.Messages)
		if !read {
			x.Read--
		}
	})
}

func (c *Conversation) SetArchived(actor string, on bool) {
	c.set(actor, func(x *Mine) {
		x.Archived = 0
		if on {
			x.Archived = len(c.Messages)
		}
	})
}

// SetReminder replaces the reminder of actor. An empty one turns it off.
func (c *Conversation) SetReminder(actor string, r Reminder) {
	c.set(actor, func(x *Mine) { x.Remind = r })
}

var (
	ErrNotFound = errors.New("no such conversation")
	// ErrUnreadable is a file that is there and cannot be read. It is never taken for
	// an empty conversation, because the next message would then replace it.
	ErrUnreadable = errors.New("this conversation cannot be read on the server")
)

// Store is safe for concurrent use. A nil Store is empty and refuses writes.
type Store struct {
	mu    sync.Mutex
	dir   string
	all   map[string]Conversation
	bad   map[string]bool
	prefs prefs
	rev   int64
}

// prefs are the choices of each person about messages.
type prefs struct {
	// NoDiscord are the people who want no direct message on Discord.
	NoDiscord []string `json:"noDiscord,omitempty"`
}

var idRe = regexp.MustCompile(`^m_[0-9a-f]{32}$`)

const prefsFile = "settings.json"

// NewID makes an id for a conversation or message.
func NewID() string { return "m_" + newHex() }

func newHex() string { return strings.ReplaceAll(uuid.New().String(), "-", "") }

func New(dataDir string) (*Store, error) {
	s := &Store{dir: filepath.Join(dataDir, "messages"), all: map[string]Conversation{}, bad: map[string]bool{}, rev: 1}
	if err := os.MkdirAll(s.dir, 0o700); err != nil {
		return nil, err
	}
	files, err := os.ReadDir(s.dir)
	if err != nil {
		return nil, err
	}
	for _, f := range files {
		id, ok := strings.CutSuffix(f.Name(), ".json")
		if !ok || !idRe.MatchString(id) {
			continue // settings, or what an interrupted write left
		}
		var c Conversation
		raw, err := os.ReadFile(filepath.Join(s.dir, f.Name()))
		if err == nil {
			err = json.Unmarshal(raw, &c)
		}
		if err == nil && c.ID != id {
			err = errors.New("the id does not match the file")
		}
		if err != nil {
			log.Printf("error: messages: %s: %v", f.Name(), err)
			s.bad[id] = true
			continue
		}
		s.all[id] = c
	}
	s.sweepFiles(files)
	raw, err := os.ReadFile(filepath.Join(s.dir, prefsFile))
	if errors.Is(err, fs.ErrNotExist) {
		return s, nil
	}
	if err == nil {
		err = json.Unmarshal(raw, &s.prefs)
	}
	if err != nil {
		return nil, fmt.Errorf("messages/%s: %w", prefsFile, err)
	}
	return s, nil
}

// Rev moves on every change.
func (s *Store) Rev() int64 {
	if s == nil {
		return 0
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.rev
}

// Get returns a copy.
func (s *Store) Get(id string) (Conversation, error) {
	if s == nil {
		return Conversation{}, ErrNotFound
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.getLocked(id)
}

func (s *Store) getLocked(id string) (Conversation, error) {
	if s.bad[id] {
		return Conversation{}, ErrUnreadable
	}
	c, ok := s.all[id]
	if !ok {
		return Conversation{}, ErrNotFound
	}
	return c.clone(), nil
}

// List returns copies of the conversations that keep wants, newest first. keep gets the
// store's own value: it must not change it, keep it, or call the store.
func (s *Store) List(keep func(Conversation) bool) []Conversation {
	if s == nil {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []Conversation
	for _, c := range s.all {
		if keep(c) {
			out = append(out, c.clone())
		}
	}
	slices.SortFunc(out, func(a, b Conversation) int {
		return cmp.Or(b.UpdatedAt().Compare(a.UpdatedAt()), cmp.Compare(a.ID, b.ID))
	})
	return out
}

// Create stores a new conversation. allow is asked under the lock, so what it checks
// still holds when the conversation is there.
func (s *Store) Create(c Conversation, allow func(all map[string]Conversation) error) error {
	if s == nil {
		return errors.New("messages cannot be saved here")
	}
	if !idRe.MatchString(c.ID) {
		return errors.New("messages: bad id")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, err := s.getLocked(c.ID); !errors.Is(err, ErrNotFound) {
		return errors.New("messages: the id is taken")
	}
	if allow != nil {
		if err := allow(s.all); err != nil {
			return err
		}
	}
	return s.putLocked(c.clone())
}

// Update changes a copy, saves it, and only then adopts it. An error from change leaves
// everything as it was. The store is locked meanwhile, so change must not call it.
func (s *Store) Update(id string, change func(*Conversation) error) (Conversation, error) {
	if s == nil {
		return Conversation{}, ErrNotFound
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	c, err := s.getLocked(id)
	if err != nil {
		return Conversation{}, err
	}
	if err := change(&c); err != nil {
		return Conversation{}, err
	}
	if err := s.putLocked(c); err != nil {
		return Conversation{}, err
	}
	return c.clone(), nil
}

func (s *Store) putLocked(c Conversation) error {
	if err := s.write(c.ID+".json", c); err != nil {
		return err
	}
	s.all[c.ID] = c
	s.rev++
	return nil
}

func (s *Store) write(name string, v any) error {
	raw, err := json.Marshal(v, json.Deterministic(true))
	if err != nil {
		return err
	}
	return atomicfile.Write(filepath.Join(s.dir, name), append(raw, '\n'), 0o600)
}

// WantsDiscord reports whether actor gets a direct message on Discord.
func (s *Store) WantsDiscord(actor string) bool {
	if s == nil {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return !slices.Contains(s.prefs.NoDiscord, actor)
}

func (s *Store) SetWantsDiscord(actor string, on bool) error {
	if s == nil || actor == "" {
		return errors.New("messages cannot be saved here")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	next := prefs{NoDiscord: slices.DeleteFunc(slices.Clone(s.prefs.NoDiscord), func(a string) bool { return a == actor })}
	if !on {
		next.NoDiscord = append(next.NoDiscord, actor)
	}
	if err := s.write(prefsFile, next); err != nil {
		return err
	}
	s.prefs = next
	return nil
}

// RewriteActor moves everything of a linked login onto its account. It can run again
// after it failed in the middle.
func (s *Store) RewriteActor(same func(id string) bool, to string) error {
	if s == nil || to == "" {
		return nil
	}
	move := func(id *string) {
		if *id != to && *id != "" && same(*id) {
			*id = to
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for id := range s.all {
		old := s.all[id]
		if !slices.ContainsFunc(old.People, func(a string) bool { return a != to && same(a) }) {
			continue
		}
		c := old.clone()
		var people []string
		for _, a := range c.People {
			if move(&a); !slices.Contains(people, a) {
				people = append(people, a)
			}
		}
		c.People = people
		for i := range c.Messages {
			m := &c.Messages[i]
			move(&m.From)
			if m.Offer != nil {
				move(&m.Offer.To)
				move(&m.Offer.Owner)
			}
		}
		for a, x := range old.State {
			if a == to || !same(a) {
				continue
			}
			delete(c.State, a)
			have := c.State[to]
			c.State[to] = Mine{
				Read: max(have.Read, x.Read), Archived: max(have.Archived, x.Archived),
				Remind: cmp.Or(have.Remind, x.Remind),
			}
		}
		if err := s.putLocked(c); err != nil {
			return err
		}
	}
	if slices.ContainsFunc(s.prefs.NoDiscord, func(a string) bool { return a != to && same(a) }) {
		next := prefs{}
		for _, a := range s.prefs.NoDiscord {
			if move(&a); !slices.Contains(next.NoDiscord, a) {
				next.NoDiscord = append(next.NoDiscord, a)
			}
		}
		if err := s.write(prefsFile, next); err != nil {
			return err
		}
		s.prefs = next
	}
	return nil
}
