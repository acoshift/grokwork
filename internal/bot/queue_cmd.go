package bot

import (
	"errors"
	"fmt"
	"log"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/bwmarrin/discordgo"

	"github.com/acoshift/grokwork/internal/audit"
)

func (b *Bot) handleQueue(s *discordgo.Session, m *discordgo.MessageCreate) {
	if !isThread(s, m.ChannelID) {
		if _, err := discordReply(s, m.ChannelID, "Use `@Grok /queue` inside a Grok thread.", ref(m)); err != nil {
			log.Printf("error: reply queue-not-thread: %v", err)
		}
		return
	}
	st := b.stateFor(m.ChannelID)
	st.mu.Lock()
	defer st.mu.Unlock()
	var lines []string
	if st.job != nil {
		lines = append(lines, "**Running** · active task")
	} else {
		lines = append(lines, "**Idle** · no active run")
	}
	if len(st.queue) == 0 {
		lines = append(lines, "Queue empty.")
	} else {
		lines = append(lines, fmt.Sprintf("**Queue** (%d):", len(st.queue)))
		for i, it := range st.queue {
			lines = append(lines, fmt.Sprintf("%d. **%s** · `%s` · %s", i+1, queueItemAuthor(it), queueItemMode(it), queueItemIntent(it)))
		}
	}
	if _, err := discordReply(s, m.ChannelID, strings.Join(lines, "\n"), ref(m)); err != nil {
		log.Printf("error: reply queue: %v", err)
	}
}

func (b *Bot) handleDequeue(s *discordgo.Session, m *discordgo.MessageCreate, parsed Parsed) {
	if !isThread(s, m.ChannelID) {
		if _, err := discordReply(s, m.ChannelID, "Use `@Grok /dequeue N` inside a Grok thread.", ref(m)); err != nil {
			log.Printf("error: reply dequeue-not-thread: %v", err)
		}
		return
	}
	n, err := strconv.Atoi(strings.TrimSpace(parsed.Arg))
	if err != nil || n < 1 {
		if _, err := discordReply(s, m.ChannelID, "Usage: `@Grok /dequeue N` (1-based index from `/queue`).", ref(m)); err != nil {
			log.Printf("error: reply dequeue-usage: %v", err)
		}
		return
	}
	uid := b.authorActorID(m)
	// Resolved before the lock: projectForThread can hit the Discord API to find a
	// thread's parent channel, and st.mu gates the run/drain path.
	project := b.projectForThread(s, m.ChannelID)
	st := b.stateFor(m.ChannelID)
	st.mu.Lock()
	defer st.mu.Unlock()
	if n > len(st.queue) {
		if _, err := discordReply(s, m.ChannelID, fmt.Sprintf("No queue item **%d** (queue len %d).", n, len(st.queue)), ref(m)); err != nil {
			log.Printf("error: reply dequeue-miss: %v", err)
		}
		return
	}
	idx := n - 1
	it := st.queue[idx]
	// Owner / project admin, or own item.
	can := it.authorID != "" && it.authorID == uid
	if !can {
		if e, ok := b.sessions.Get(m.ChannelID); ok {
			can = b.canControlThread(m, e)
		} else {
			// No session yet, so no Entry.Project — resolve it from the channel map.
			can = b.actorAdminsProject(project, uid)
		}
	}
	if !can {
		b.auditCmdMsg(audit.ActionSessionDequeue, m, project, errAuditDeniedQueueItem,
			map[string]any{"position": n, "taskId": it.taskID})
		if _, err := discordReply(s, m.ChannelID, "You can only dequeue your own items (or the thread owner / a project admin).", ref(m)); err != nil {
			log.Printf("error: reply dequeue-deny: %v", err)
		}
		return
	}
	oldID := it.taskID
	st.queue = append(st.queue[:idx], st.queue[idx+1:]...)
	b.auditCmdMsg(audit.ActionSessionDequeue, m, project, nil, map[string]any{
		"position": n,
		"taskId":   oldID,
	})
	if err := b.saveJournalFromState(m.ChannelID, st, taskItem{}, false); err != nil {
		log.Printf("warn: journal dequeue: %v", err)
	}
	if b.runs != nil && oldID != "" {
		b.runs.RemoveTaskFiles(m.ChannelID, oldID)
	}
	if _, err := discordReply(s, m.ChannelID, fmt.Sprintf("Removed queue item **%d**.", n), ref(m)); err != nil {
		log.Printf("error: reply dequeue-ok: %v", err)
	}
}

func (b *Bot) handleCancelMine(s *discordgo.Session, m *discordgo.MessageCreate) {
	if !isThread(s, m.ChannelID) {
		if _, err := discordReply(s, m.ChannelID, "Use `@Grok /cancel-mine` inside a Grok thread.", ref(m)); err != nil {
			log.Printf("error: reply cancel-mine-not-thread: %v", err)
		}
		return
	}
	uid := b.authorActorID(m)
	if uid == "" {
		return
	}
	project := b.projectForThread(s, m.ChannelID)
	st := b.stateFor(m.ChannelID)
	st.mu.Lock()
	defer st.mu.Unlock()
	var kept []taskItem
	var removed int
	for _, it := range st.queue {
		if it.authorID == uid || it.actor.ID == uid {
			removed++
			if b.runs != nil && it.taskID != "" {
				b.runs.RemoveTaskFiles(m.ChannelID, it.taskID)
			}
			continue
		}
		kept = append(kept, it)
	}
	st.queue = kept
	if removed > 0 {
		if err := b.saveJournalFromState(m.ChannelID, st, taskItem{}, false); err != nil {
			log.Printf("warn: journal cancel-mine: %v", err)
		}
	}
	// Same action as /dequeue — it is the same mutation, in bulk. scope tells the
	// two apart without a second action name to keep in sync.
	b.auditCmdMsg(audit.ActionSessionDequeue, m, project, nil, map[string]any{
		"scope":   "mine",
		"removed": removed,
	})
	if _, err := discordReply(s, m.ChannelID, fmt.Sprintf("Removed **%d** of your queued item(s).", removed), ref(m)); err != nil {
		log.Printf("error: reply cancel-mine: %v", err)
	}
}

// queueSnapshot returns a copy of queue items for tests.
func (b *Bot) queueSnapshot(threadID string) []taskItem {
	st := b.stateFor(threadID)
	st.mu.Lock()
	defer st.mu.Unlock()
	return append([]taskItem(nil), st.queue...)
}

// queueItemAuthor / queueItemMode / queueItemIntent are the shared display fields
// rendered by both the Discord /queue card and the web QueueItems projection.
func queueItemAuthor(it taskItem) string {
	who := it.authorName
	if who == "" {
		who = it.actor.DisplayName
	}
	if who == "" {
		who = it.authorID
	}
	if who == "" {
		who = "?"
	}
	return who
}

func queueItemMode(it taskItem) string {
	mode := it.snapMode
	if mode == "" {
		mode = "fix"
	}
	return mode
}

func queueItemIntent(it taskItem) string {
	intent := it.intentPreview
	if intent == "" {
		intent = intentPreview(it.parsed.Prompt, 80)
	}
	return intent
}

// QueueItem is a read-only projection of one pending follow-up (web queue view).
type QueueItem struct {
	TaskID     string
	AuthorID   string
	AuthorName string
	Mode       string
	Intent     string
	Position   int // 1-based, matching the Discord /queue numbering
	// Prompt is the whole message, and Editable says that its author can change it.
	Prompt   string
	Editable bool
	Files    []string // names
}

// QueueItems returns the pending follow-up queue for a thread (Discord-free).
// Empty for idle/unknown threads. Reuses handleQueue's display logic.
//
// Read-only: it must never allocate a threadState (this is called on every
// session-page view; states are never reaped, so stateFor here would leak an
// entry per viewed thread that StatusSnapshot/countActiveRuns then iterate
// forever). Mirror queueLen's Load-only pattern.
func (b *Bot) QueueItems(threadID string) []QueueItem {
	if b == nil {
		return nil
	}
	v, ok := b.states.Load(threadID)
	if !ok {
		return nil
	}
	st := v.(*threadState)
	st.mu.Lock()
	defer st.mu.Unlock()
	if len(st.queue) == 0 {
		return nil
	}
	items := make([]QueueItem, 0, len(st.queue))
	for i, it := range st.queue {
		var files []string
		for _, p := range it.attachmentPaths {
			files = append(files, filepath.Base(p))
		}
		items = append(items, QueueItem{
			TaskID:     it.taskID,
			AuthorID:   it.authorID,
			AuthorName: queueItemAuthor(it),
			Mode:       queueItemMode(it),
			Intent:     queueItemIntent(it),
			Position:   i + 1,
			Prompt:     TypedPrompt(it.parsed.Prompt),
			Editable:   queueItemEditable(it),
			Files:      files,
		})
	}
	return items
}

// RemoveQueuedTask removes a pending follow-up by TaskID (never by index, so a
// concurrent drain can never remove the wrong item). Discord-free port of
// handleDequeue's locked core. Permission: the item's author or canControl.
func (b *Bot) RemoveQueuedTask(threadID, taskID, actorID string, canControl bool) error {
	if b == nil {
		return fmt.Errorf("bot is nil")
	}
	taskID = strings.TrimSpace(taskID)
	if taskID == "" {
		return fmt.Errorf("empty task id")
	}
	st := b.stateFor(threadID)
	st.mu.Lock()
	defer st.mu.Unlock()
	idx := -1
	for i, it := range st.queue {
		if it.taskID == taskID {
			idx = i
			break
		}
	}
	if idx < 0 {
		return fmt.Errorf("queue item not found")
	}
	it := st.queue[idx]
	if !canControl && !(it.authorID != "" && it.authorID == actorID) {
		return fmt.Errorf("not allowed to remove this queue item")
	}
	st.queue = append(st.queue[:idx], st.queue[idx+1:]...)
	if err := b.saveJournalFromState(threadID, st, taskItem{}, false); err != nil {
		log.Printf("warn: journal dequeue thread=%s: %v", threadID, err)
	}
	if b.runs != nil && it.taskID != "" {
		b.runs.RemoveTaskFiles(threadID, it.taskID)
	}
	return nil
}

// ErrQueuedTaskGone means that a queued message is no longer waiting: its run has begun,
// or somebody removed it.
var ErrQueuedTaskGone = errors.New("this message does not wait any more: it has started, or somebody removed it. Nothing was changed")

// ErrQueuedTaskNotYours is for a message of somebody else. Who controls the session may
// remove one, but text that somebody else wrote would run in the author's name.
var ErrQueuedTaskNotYours = errors.New("not allowed: only the person who wrote a queued message can change it")

// queueItemEditable reports whether the item is a message that somebody wrote, and not
// work that grokwork started for them.
func queueItemEditable(it taskItem) bool {
	return it.parsed.Kind != KindShip && it.parsed.Kind != KindAgentReport && (it.actor.Via == "" || it.actor.Via == ViaMCP)
}

// EditQueuedTask gives a pending follow-up a new text. Its place, files, and mode stay.
// By TaskID, like RemoveQueuedTask: a run that starts meanwhile takes the old text, and
// this then finds nothing.
func (b *Bot) EditQueuedTask(threadID, taskID, actorID, text string) error {
	if b == nil {
		return fmt.Errorf("bot is nil")
	}
	text, taskID = strings.TrimSpace(text), strings.TrimSpace(taskID)
	chat := b.isProjectAgentUnit(threadID) // where a photo needs no text
	v, ok := b.states.Load(threadID)
	if !ok || taskID == "" {
		return ErrQueuedTaskGone
	}
	st := v.(*threadState)
	st.mu.Lock()
	defer st.mu.Unlock()
	i := slices.IndexFunc(st.queue, func(it taskItem) bool { return it.taskID == taskID })
	if i < 0 {
		return ErrQueuedTaskGone
	}
	it := &st.queue[i]
	if it.authorID != actorID {
		return ErrQueuedTaskNotYours
	}
	if !queueItemEditable(*it) {
		return errors.New("grokwork wrote this message, so it cannot be changed")
	}
	if text == "" && (len(it.attachmentPaths) == 0 || !chat) {
		return ErrEmptyPrompt
	}
	old, oldIntent := it.parsed.Prompt, it.intentPreview
	_, note := splitFollowUp(old)
	it.parsed.Prompt, it.intentPreview = text+note, intentPreview(text, 80)
	// Unlike a removal, this has to be stored: after a restart the old text would run.
	if err := b.saveJournalFromState(threadID, st, taskItem{}, false); err != nil {
		it.parsed.Prompt, it.intentPreview = old, oldIntent
		log.Printf("warn: journal edit thread=%s: %v", threadID, err)
		return errors.New("could not store the change. Nothing was changed")
	}
	return nil
}
