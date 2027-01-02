package history

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/acoshift/grokwork/internal/atomicfile"
)

// Turn is one user→assistant exchange in a Discord thread.
type Turn struct {
	At     string `json:"at"`
	User   string `json:"user,omitempty"`
	UserID string `json:"userId,omitempty"`
	// Via is what started the run in the user's name, such as the merge queue. Empty
	// when they asked themselves, and on records from before it was kept.
	Via      string `json:"via,omitempty"`
	Prompt   string `json:"prompt"`
	Response string `json:"response,omitempty"`
	Status   string `json:"status"` // done | cancelled | error
	ExitCode int    `json:"exitCode,omitempty"`
	// Error is a short human-readable failure reason (max turns, timeout, exit code, …).
	// Empty when Status is done. Older history files may omit this field.
	Error     string `json:"error,omitempty"`
	Elapsed   string `json:"elapsed,omitempty"`
	Project   string `json:"project,omitempty"`
	SessionID string `json:"sessionId,omitempty"`
	MessageID string `json:"messageId,omitempty"`
	// Wave 1 classification (optional on older records).
	RunKind string `json:"runKind,omitempty"` // fix|investigate|explain|plan|…
	Mode    string `json:"mode,omitempty"`    // session mode at turn time
	Phase   string `json:"phase,omitempty"`
	Preset  string `json:"preset,omitempty"`
	// Agent / Model name the CLI and model this turn ran on. Recorded per turn
	// rather than read back from the session because rates are per model and the
	// session's stamp is not a historical record: a thread created before models
	// were selectable carries no stamp at all, and what a rollup needs is the
	// name that was billed, not the name configured today.
	Agent string `json:"agent,omitempty"`
	Model string `json:"model,omitempty"`
	// Usage is the token accounting for this turn's run. Nil on records written
	// before spend tracking, and on runs whose CLI reported nothing.
	Usage *Usage `json:"usage,omitempty"`
	// Attachments are files the user handed this turn (Discord/web). Bytes live
	// under data/history/<threadId>/<n>/; this slice is the allowlist the
	// session page serves from. Older records omit it.
	Attachments []Attachment `json:"attachments,omitempty"`
	// Artifacts are files the agent sent to this session during this turn.
	// Bytes live under data/history/<threadId>/out/; Thread.Artifacts is the
	// session allowlist the download route serves from. This slice is the
	// subset to render on the turn's assistant bubble.
	Artifacts []Attachment `json:"artifacts,omitempty"`
	// Next are messages that the agent suggests to send after this turn.
	Next []string `json:"next,omitempty"`
}

// Attachment is one file persisted with a turn or the session.
type Attachment struct {
	Name        string `json:"name"`
	ContentType string `json:"contentType,omitempty"`
	Size        int64  `json:"size,omitzero"`
	// Rel is a worktree-relative label for display (never a host-absolute path).
	Rel string `json:"rel,omitempty"`
	// ID names a file that somebody sent to a project agent, in the words of its tools.
	ID string `json:"id,omitempty"`
	// Gone means that the bytes were removed to make room (LimitFiles).
	Gone bool `json:"gone,omitzero"`
}

// File is a source to copy into a turn's durable files dir or the session
// artifact store. Bytes, when set, are used instead of Path (MCP content).
type File struct {
	Path        string
	Name        string
	ContentType string
	Rel         string
	Bytes       []byte
	ID          string
}

// Usage is what one turn's run cost in tokens, plus how full the context window
// was when it ended.
//
// The billed classes and ContextTokens answer different questions and neither may
// be derived from the other. The billed numbers are cumulative across every API
// call the run made — a cached prefix is re-sent and re-charged on every turn, so
// an invoice counts it once per call — which is exactly what a spend rollup must
// sum. ContextTokens is occupancy at a single instant (the end of the run), so
// adding the calls up overstates it roughly in proportion to the turn count: a
// real 2-turn claude run measured 16,826 cumulative against 8,445 resident. See
// grokrun's Result.Usage vs Result.ContextTokensUsed, which keep the same split.
type Usage struct {
	InputTokens         int `json:"inputTokens,omitempty"`
	CacheReadTokens     int `json:"cacheReadTokens,omitempty"`
	CacheCreationTokens int `json:"cacheCreationTokens,omitempty"`
	OutputTokens        int `json:"outputTokens,omitempty"`
	// TotalTokens is the run total as the CLI reported it, kept verbatim instead
	// of recomputed: a CLI that reports only a total and no breakdown would
	// otherwise record a turn that cost zero tokens.
	TotalTokens int `json:"totalTokens,omitempty"`
	// ContextTokens / ContextWindowTokens describe the end-of-run window, not the
	// bill. Reasoning tokens have no field: no provider prices them as a separate
	// class, and both CLIs already fold them into the totals above, so a fifth
	// class would be double counting.
	ContextTokens       int `json:"contextTokens,omitempty"`
	ContextWindowTokens int `json:"contextWindowTokens,omitempty"`
}

// BilledTokens is every token the run paid for. Falls back to the CLI-reported
// total when no per-class breakdown was recorded.
func (u *Usage) BilledTokens() int {
	if u == nil {
		return 0
	}
	if n := u.InputTokens + u.CacheReadTokens + u.CacheCreationTokens + u.OutputTokens; n > 0 {
		return n
	}
	return u.TotalTokens
}

// IsZero reports a usage that carries no numbers — an older record, or a run
// whose CLI said nothing about tokens.
func (u *Usage) IsZero() bool {
	return u == nil || (u.BilledTokens() == 0 && u.ContextTokens == 0)
}

// Thread is the full turn log for one Discord thread.
type Thread struct {
	ThreadID string `json:"threadId"`
	Project  string `json:"project,omitempty"`
	Turns    []Turn `json:"turns"`
	// Artifacts is the session-level allowlist of agent-sent files. Bytes live
	// under data/history/<threadId>/out/; the allowlist is data/history/<threadId>/artifacts.json.
	// Filled on read (sidecar, or a legacy artifacts field on this JSON). Never
	// written back onto the turn log — a mid-run file must not rewrite turns.
	Artifacts []Attachment `json:"artifacts,omitempty"`
}

// Summary is a list-row view of a thread log.
// Session* fields are filled by the web layer from sessionstore (not persisted here).
type Summary struct {
	ThreadID   string
	Project    string
	LastUser   string
	UpdatedAt  string
	TurnCount  int
	LastPrompt string
	LastStatus string

	// Optional sessionstore overlay for sessions list/detail chrome.
	Goal        string // sticky session goal (list identity; not from history)
	Label       string // effective lifecycle label (open, done, …)
	Mode        string // case | fix | …
	SessionKind string // imported_pr / pr_review / empty ordinary work
	Phase       string // case phase (incl. closed)
	Resolution  string // case resolution when closed
	// PRs is every tracked pull request, in store order.
	PRs []SummaryPR
	// AllPRsTerminal is true when the unit tracks ≥1 PR and none are open.
	// Used by the sessions Active filter: shipped units drop off after recency
	// even when the lifecycle label is still needs_review / in_progress.
	AllPRsTerminal bool
	// PRsEndedAt is when the last of them was merged or closed. Zero when one is open
	// or the time is not known.
	PRsEndedAt time.Time
	// Running is true when the bot has an active agent job on this thread
	// (web overlay from StatusSnapshot; not stored in history JSON).
	Running bool
	// Thread ownership from the session overlay. History-only rows leave these
	// empty, so they never match the sessions-list "mine" filter.
	OwnerID    string
	CoOwnerIDs []string
}

// SummaryPR is one tracked pull request on a session list row.
// State is the display state: OPEN, DRAFT, MERGED, CLOSED, or empty.
// Failing is set only while the PR is still open and its checks rollup
// reports failures — a merged PR keeps its last failing rollup string.
type SummaryPR struct {
	Number  int
	State   string
	Owner   string
	Repo    string
	URL     string
	Failing bool
}

type Store struct {
	mu  sync.Mutex
	dir string
	// rev increments whenever a thread log is appended or deleted. SSE uses it
	// to skip walking every transcript while the UI is idle.
	rev uint64
	// list is the last List() result. Nil / listOK=false means rebuild from disk.
	list   []Summary
	listOK bool
	// gets and walks count Get and Walk calls so a handler test can prove a
	// live tick did not open a transcript. They do not change what those
	// methods return.
	gets  atomic.Int64
	walks atomic.Int64
}

// GetCalls is how many times Get has been called on this store.
func (s *Store) GetCalls() int64 {
	if s == nil {
		return 0
	}
	return s.gets.Load()
}

// WalkCalls is how many times Walk has been called on this store.
func (s *Store) WalkCalls() int64 {
	if s == nil {
		return 0
	}
	return s.walks.Load()
}

func New(dataDir string) (*Store, error) {
	dir := filepath.Join(dataDir, "history")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, err
	}
	return &Store{dir: dir}, nil
}

// Append records a completed turn for a thread.
func (s *Store) Append(threadID string, turn Turn) error {
	return s.AppendFiles(threadID, turn, nil)
}

// AppendFiles records a completed turn and copies files into the thread's
// durable files dir. A copy failure for one file skips that file rather than
// dropping the turn — the transcript is the record; attachments are extras.
func (s *Store) AppendFiles(threadID string, turn Turn, files []File) error {
	if !validThreadID(threadID) {
		return fmt.Errorf("invalid thread id")
	}
	if turn.At == "" {
		turn.At = time.Now().UTC().Format(time.RFC3339)
	}
	if turn.Status == "" {
		turn.Status = "done"
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	th, err := s.loadLocked(threadID)
	if err != nil {
		return err
	}
	if th.ThreadID == "" {
		th.ThreadID = threadID
	}
	if turn.Project != "" {
		th.Project = turn.Project
	}
	turnN := len(th.Turns) + 1
	if atts := copyTurnFiles(s.filesDir(threadID, turnN), files); len(atts) > 0 {
		turn.Attachments = atts
	}
	th.Turns = append(th.Turns, turn)
	if err := s.saveLocked(th); err != nil {
		return err
	}
	s.invalidateListLocked()
	return nil
}

// Rev is a monotonic counter of transcript writes. It does not change on List.
func (s *Store) Rev() uint64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.rev
}

func (s *Store) invalidateListLocked() {
	s.rev++
	s.list = nil
	s.listOK = false
}

// Get returns the full turn log for a thread.
func (s *Store) Get(threadID string) (Thread, error) {
	if s != nil {
		s.gets.Add(1)
	}
	if !validThreadID(threadID) {
		return Thread{}, fmt.Errorf("invalid thread id")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	th, err := s.loadLocked(threadID)
	if err != nil {
		return Thread{}, err
	}
	s.attachArtifactsLocked(&th)
	return th, nil
}

// List returns thread summaries newest-first.
//
// Summaries are cached in memory and rebuilt only after Append/Delete. The SSE
// idle tick called this on every connection every 2s, and each call parsed every
// transcript just to read the last turn's metadata. DropFiles does not
// invalidate: a summary has no file names, and the history fingerprint does
// not either, so a rev bump would reparse every transcript for no refresh.
func (s *Store) List() ([]Summary, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.listOK {
		if err := s.rebuildListLocked(); err != nil {
			return nil, err
		}
	}
	return slices.Clone(s.list), nil
}

func (s *Store) rebuildListLocked() error {
	entries, err := os.ReadDir(s.dir)
	if err != nil {
		if os.IsNotExist(err) {
			s.list = nil
			s.listOK = true
			return nil
		}
		return err
	}

	out := make([]Summary, 0, len(entries))
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".json") {
			continue
		}
		id := strings.TrimSuffix(e.Name(), ".json")
		if !validThreadID(id) {
			continue
		}
		th, err := s.loadLocked(id)
		if err != nil || len(th.Turns) == 0 {
			continue
		}
		out = append(out, summaryFrom(th))
	}
	slices.SortFunc(out, func(a, b Summary) int {
		switch {
		case a.UpdatedAt == b.UpdatedAt:
			if a.ThreadID < b.ThreadID {
				return -1
			}
			if a.ThreadID > b.ThreadID {
				return 1
			}
			return 0
		case a.UpdatedAt == "":
			return 1
		case b.UpdatedAt == "":
			return -1
		case a.UpdatedAt > b.UpdatedAt:
			return -1
		default:
			return 1
		}
	})
	s.list = out
	s.listOK = true
	return nil
}

func summaryFrom(th Thread) Summary {
	last := th.Turns[len(th.Turns)-1]
	return Summary{
		ThreadID:   th.ThreadID,
		Project:    firstNonEmpty(th.Project, last.Project),
		LastUser:   last.User,
		UpdatedAt:  last.At,
		TurnCount:  len(th.Turns),
		LastPrompt: truncate(last.Prompt, 120),
		LastStatus: last.Status,
	}
}

// Walk calls fn once per thread log.
//
// Threads are loaded one file at a time and dropped again, so an aggregate over
// every turn (a spend rollup) never holds more than one transcript in memory —
// a full log carries every prompt and response, which is megabytes of text to
// read past in order to add up integers.
//
// fn runs outside the store lock so it may call back into the store; the cost is
// that a thread deleted mid-walk is skipped rather than erroring, and one
// appended mid-walk may or may not be seen. Both are fine for a report.
func (s *Store) Walk(fn func(Thread) error) error {
	if s != nil {
		s.walks.Add(1)
	}
	s.mu.Lock()
	entries, err := os.ReadDir(s.dir)
	s.mu.Unlock()
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".json") {
			continue
		}
		id := strings.TrimSuffix(e.Name(), ".json")
		if !validThreadID(id) {
			continue
		}
		s.mu.Lock()
		th, err := s.loadLocked(id)
		s.mu.Unlock()
		if err != nil {
			continue
		}
		if len(th.Turns) == 0 {
			continue
		}
		if err := fn(th); err != nil {
			return err
		}
	}
	return nil
}

// Stamp says which version of a thread's log is on disk. Every write replaces the
// file, so two equal stamps are the same log.
type Stamp struct {
	ModTime time.Time
	Size    int64
}

// Stamp is the stamp of one thread log, without opening it. False means that there is
// none.
func (s *Store) Stamp(threadID string) (Stamp, bool) {
	if !validThreadID(threadID) {
		return Stamp{}, false
	}
	info, err := os.Stat(filepath.Join(s.dir, threadID+".json"))
	if err != nil {
		return Stamp{}, false
	}
	return Stamp{ModTime: info.ModTime(), Size: info.Size()}, true
}

// Stamps returns the stamp of every thread log without opening one, for a reader
// that keeps what it took from a log and wants to read only what changed.
func (s *Store) Stamps() (map[string]Stamp, error) {
	entries, err := os.ReadDir(s.dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	out := make(map[string]Stamp, len(entries))
	for _, e := range entries {
		id, ok := strings.CutSuffix(e.Name(), ".json")
		if !ok || e.IsDir() || !validThreadID(id) {
			continue
		}
		info, err := e.Info()
		if errors.Is(err, fs.ErrNotExist) {
			continue // deleted since
		}
		if err != nil {
			return nil, err
		}
		out[id] = Stamp{ModTime: info.ModTime(), Size: info.Size()}
	}
	return out, nil
}

// Delete removes a thread's history file and its attachment files dir.
func (s *Store) Delete(threadID string) error {
	if !validThreadID(threadID) {
		return fmt.Errorf("invalid thread id")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	jsonErr := os.Remove(s.path(threadID))
	if os.IsNotExist(jsonErr) {
		jsonErr = nil
	}
	dirErr := os.RemoveAll(s.filesRoot(threadID))
	if os.IsNotExist(dirErr) {
		dirErr = nil
	}
	s.invalidateListLocked()
	return errors.Join(jsonErr, dirErr)
}

// DropFiles removes a thread's attachment and artifact bytes and clears the
// allowlists the session page renders as download links. The turn log stays,
// so the sessions list and spend still have the transcript.
//
// The allowlist is cleared before the directory is removed. saveLocked
// recreates the artifact sidecar when Thread.Artifacts is non-empty, so the
// slices are nil first and the directory goes second. A crash between the two
// leaves the directory for the next call; the reverse order would leave names
// in the log and no directory for a later sweep to find.
//
// The bool is false when there was nothing to remove, so a sweep does not
// count a session that never had files.
func (s *Store) DropFiles(threadID string) (bool, error) {
	if s == nil {
		return false, fmt.Errorf("nil store")
	}
	if !validThreadID(threadID) {
		return false, fmt.Errorf("invalid thread id")
	}
	s.mu.Lock()
	defer s.mu.Unlock()

	_, statErr := os.Stat(s.filesRoot(threadID))
	hadDir := statErr == nil

	th, err := s.loadLocked(threadID)
	if err != nil {
		return false, err
	}
	rewritten := false
	if clearFileAllowlists(&th) {
		// Artifacts is nil, so this save does not recreate the sidecar.
		if err := s.saveLocked(th); err != nil {
			return false, err
		}
		rewritten = true
	}
	if err := os.RemoveAll(s.filesRoot(threadID)); err != nil && !os.IsNotExist(err) {
		return rewritten, err
	}
	return rewritten || hadDir, nil
}

// clearFileAllowlists nils the session and per-turn file lists. False when
// the log already named nothing, so DropFiles does not rewrite it.
func clearFileAllowlists(th *Thread) bool {
	if th == nil {
		return false
	}
	changed := len(th.Artifacts) > 0
	th.Artifacts = nil
	for i := range th.Turns {
		if len(th.Turns[i].Attachments) == 0 && len(th.Turns[i].Artifacts) == 0 {
			continue
		}
		th.Turns[i].Attachments = nil
		th.Turns[i].Artifacts = nil
		changed = true
	}
	return changed
}

// ThreadsWithFiles returns thread ids that still have an attachment directory
// (data/history/<id>/). The turn log alone is not included.
func (s *Store) ThreadsWithFiles() ([]string, error) {
	if s == nil {
		return nil, nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	entries, err := os.ReadDir(s.dir)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	out := make([]string, 0, len(entries))
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		id := e.Name()
		if !validThreadID(id) {
			continue
		}
		out = append(out, id)
	}
	slices.Sort(out)
	return out, nil
}

// FilesActivity is the clock for reclaiming a thread's attachment directory:
// the last turn's timestamp when the log has one that parses, otherwise the
// directory's mtime. Zero means there is nothing to time.
func (s *Store) FilesActivity(threadID string) time.Time {
	if s == nil || !validThreadID(threadID) {
		return time.Time{}
	}
	s.mu.Lock()
	th, err := s.loadLocked(threadID)
	s.mu.Unlock()
	if err == nil && len(th.Turns) > 0 {
		if t, perr := time.Parse(time.RFC3339, th.Turns[len(th.Turns)-1].At); perr == nil {
			return t
		}
	}
	st, err := os.Stat(s.filesRoot(threadID))
	if err != nil {
		return time.Time{}
	}
	return st.ModTime()
}

func (s *Store) path(threadID string) string {
	return filepath.Join(s.dir, threadID+".json")
}

func (s *Store) loadLocked(threadID string) (Thread, error) {
	raw, err := os.ReadFile(s.path(threadID))
	if err != nil {
		if os.IsNotExist(err) {
			return Thread{ThreadID: threadID, Turns: nil}, nil
		}
		return Thread{}, err
	}
	var th Thread
	if err := json.Unmarshal(raw, &th); err != nil {
		return Thread{}, err
	}
	if th.ThreadID == "" {
		th.ThreadID = threadID
	}
	return th, nil
}

func (s *Store) saveLocked(th Thread) error {
	// One-release migrate: c85ee47 wrote Artifacts onto this file. Move them
	// to the sidecar before stripping so a later Get still sees them.
	if len(th.Artifacts) > 0 {
		if arts, err := s.loadArtifactsLocked(th.ThreadID); err == nil && len(arts) == 0 {
			if err := s.saveArtifactsLocked(th.ThreadID, th.Artifacts); err != nil {
				return err
			}
		}
	}
	th.Artifacts = nil
	raw, err := json.MarshalIndent(th, "", "  ")
	if err != nil {
		return err
	}
	raw = append(raw, '\n')
	return atomicfile.Write(s.path(th.ThreadID), raw, 0o600)
}

func validThreadID(id string) bool {
	if id == "" || len(id) > 64 {
		return false
	}
	for _, r := range id {
		if (r >= '0' && r <= '9') || (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || r == '_' || r == '-' {
			continue
		}
		return false
	}
	return true
}

func firstNonEmpty(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

func truncate(s string, n int) string {
	s = strings.Join(strings.Fields(s), " ")
	if len(s) <= n {
		return s
	}
	return strings.TrimSpace(s[:n-1]) + "…"
}
