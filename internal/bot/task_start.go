package bot

import (
	"cmp"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/bwmarrin/discordgo"

	"github.com/acoshift/grokwork/internal/history"
	"github.com/acoshift/grokwork/internal/runjournal"
	"github.com/acoshift/grokwork/internal/sessionstore"
)

// Task sources for dual-surface runs.
const (
	SourceDiscord = "discord"
	SourceWeb     = "web"
)

// Actor is who started a task (Discord user or web identity).
type Actor struct {
	ID          string // Discord snowflake preferred
	DisplayName string
	// Via is the label for how they reached us in the message that opens a
	// Discord thread. Empty means the web UI.
	Via string
}

// ViaMCP is Actor.Via for a call to the user MCP.
const ViaMCP = "mcp"

// ViaMergeQueue is Actor.Via for a fix that the merge queue starts.
const ViaMergeQueue = "merge queue"

// asked reports whether a person asked for this run now. The others act for somebody
// too, but on their own: schedules, next steps, the error watch, the merge
// queue, and CI fixes.
func (a Actor) asked() bool {
	return a.ID != "" && a.ID != "0" && (a.Via == "" || a.Via == ViaMCP)
}

// starterLabel names the actor in the message that opens a Discord thread:
// "Alice (web)", or "Alice (mcp)".
func (a Actor) starterLabel() string {
	via := cmp.Or(a.Via, SourceWeb)
	return fmt.Sprintf("%s (%s)", cmp.Or(a.DisplayName, a.ID, via), via)
}

// String returns a stable display form.
func (a Actor) String() string {
	if a.DisplayName != "" {
		return a.DisplayName
	}
	return a.ID
}

// ActorFromUser builds an Actor from a Discord user.
func ActorFromUser(u *discordgo.User) Actor {
	if u == nil {
		return Actor{}
	}
	return Actor{ID: u.ID, DisplayName: u.String()}
}

// Discord returns the gateway session held after Register. It is nil for good on a
// server without a bot token, so every caller must work without one.
func (b *Bot) Discord() *discordgo.Session {
	if b == nil {
		return nil
	}
	b.discordMu.RLock()
	defer b.discordMu.RUnlock()
	return b.discord
}

// DiscordReady reports whether a gateway session is stored (Open may still be in progress).
func (b *Bot) DiscordReady() bool {
	return b.Discord() != nil
}

// DiscordConnected reports that the gateway is connected now.
func (b *Bot) DiscordConnected() bool {
	s := b.Discord()
	if s == nil {
		return false
	}
	// The library holds this lock while it dials, and a page must not wait for that.
	if !s.TryRLock() {
		return false
	}
	defer s.RUnlock()
	return s.DataReady
}

func (b *Bot) setDiscord(s *discordgo.Session) {
	if b == nil {
		return
	}
	b.discordMu.Lock()
	b.discord = s
	b.discordMu.Unlock()
}

// threadAPI creates Discord threads for web-started work units (testable).
type threadAPI interface {
	SendMessage(channelID, content string) (messageID string, err error)
	StartThread(channelID, messageID, name string) (threadID string, err error)
}

type discordThreadAPI struct {
	s *discordgo.Session
}

func (d discordThreadAPI) SendMessage(channelID, content string) (string, error) {
	msg, err := d.s.ChannelMessageSend(channelID, content)
	if err != nil {
		return "", err
	}
	return msg.ID, nil
}

func (d discordThreadAPI) StartThread(channelID, messageID, name string) (string, error) {
	th, err := d.s.MessageThreadStartComplex(channelID, messageID, &discordgo.ThreadStart{
		Name:                name,
		AutoArchiveDuration: 1440,
	})
	if err != nil {
		return "", err
	}
	return th.ID, nil
}

// CreateWorkflowThread opens a public thread without a user parent message.
// Posts a bot starter message, then starts a thread on it.
func (b *Bot) CreateWorkflowThread(channelID, title, starterContent string) (threadID string, err error) {
	if b == nil {
		return "", fmt.Errorf("bot is nil")
	}
	api := b.threadAPI
	if api == nil {
		s := b.Discord()
		if s == nil {
			return "", fmt.Errorf("discord not ready")
		}
		api = discordThreadAPI{s: s}
	}
	return createWorkflowThread(api, channelID, title, starterContent)
}

func createWorkflowThread(api threadAPI, channelID, title, starterContent string) (string, error) {
	channelID = strings.TrimSpace(channelID)
	if channelID == "" {
		return "", fmt.Errorf("empty channel id")
	}
	if api == nil {
		return "", fmt.Errorf("discord thread API not available")
	}
	title = strings.TrimSpace(title)
	if title == "" {
		title = "Grok task"
	}
	if len(title) > 100 {
		title = title[:97] + "…"
	}
	starterContent = strings.TrimSpace(starterContent)
	if starterContent == "" {
		starterContent = "Starting work…"
	}
	msgID, err := api.SendMessage(channelID, starterContent)
	if err != nil {
		return "", fmt.Errorf("starter message: %w", err)
	}
	tid, err := api.StartThread(channelID, msgID, title)
	if err != nil {
		return "", fmt.Errorf("start thread: %w", err)
	}
	return tid, nil
}

// StartTaskOpts starts a Grok run on an existing thread (Discord or web-created).
// Presentation is optional: nil DG → no Discord posts (still runs Grok + history).
type StartTaskOpts struct {
	ThreadID string
	Proj     projectRef
	Prompt   string
	Actor    Actor
	Source   string // SourceDiscord | SourceWeb
	DG       *discordgo.Session
	// AttachmentPaths are local files for the model prompt (Discord downloads or
	// web staging). StartTask takes ownership: sources staged under
	// <DataDir>/attachments/web are deleted once copied into the run-journal tree;
	// when resume is off they are deleted after the run consumes them.
	AttachmentPaths []string
	Origin          string // session Origin field
	CreatedBy       string
	CreatedByName   string
	DiscordURL      string
	// Kind selects the task Kind for policy snapshotting (zero value → KindTask).
	// Web starts map their mode select onto KindStartInvestigate/KindStartExplain/KindStartPlan
	// exactly as Discord "/start investigate|explain|plan" does.
	Kind Kind
}

// StartTask claims the thread queue and runs the task (async drain).
// Returns queue position (0 = started now) or error (queue full, empty thread, etc.).
func (b *Bot) StartTask(opts StartTaskOpts) (queuePos int, err error) {
	if b == nil {
		return 0, fmt.Errorf("bot is nil")
	}
	threadID := strings.TrimSpace(opts.ThreadID)
	if threadID == "" {
		return 0, fmt.Errorf("empty thread id")
	}
	if strings.TrimSpace(opts.Proj.Name) == "" || strings.TrimSpace(opts.Proj.Cwd) == "" {
		return 0, fmt.Errorf("project required")
	}
	src := strings.TrimSpace(opts.Source)
	if src == "" {
		src = SourceDiscord
	}
	kind := opts.Kind
	if kind == KindEmpty {
		kind = KindTask
	}
	if b.startTaskHook != nil {
		hooked := opts
		hooked.Kind = kind
		b.startTaskHook(hooked)
	}
	require := b.requireCanRun
	if kind == KindShip {
		// No agent runs, so neither a model nor the spending limit matters.
		require = func(_, project string) error { return b.requireProjectRepo(project) }
	}
	if err := require(threadID, opts.Proj.Name); err != nil {
		return 0, err
	}
	taskID := runjournal.NewTaskID()
	matCtx, matCancel := context.WithTimeout(context.Background(), 2*time.Minute)
	paths, _, copied, matErr := b.materializeTaskFiles(matCtx, threadID, taskID, nil, opts.AttachmentPaths, nil)
	matCancel()
	if matErr != nil {
		return 0, fmt.Errorf("materialize attachments: %w", matErr)
	}
	if copied && b.cfg != nil {
		removeWebStagedAttachments(b.cfg.DataDir, opts.AttachmentPaths)
	}

	item := taskItem{
		s:               opts.DG,
		m:               nil,
		parsed:          Parsed{Kind: kind, Prompt: opts.Prompt},
		proj:            opts.Proj,
		threadID:        threadID,
		actor:           opts.Actor,
		source:          src,
		attachmentPaths: paths,
		origin:          opts.Origin,
		createdBy:       opts.CreatedBy,
		createdByName:   opts.CreatedByName,
		discordURL:      opts.DiscordURL,
		taskID:          taskID,
		attempt:         1,
		authorID:        opts.Actor.ID,
		authorName:      opts.Actor.DisplayName,
	}
	if item.origin == "" {
		item.origin = src
	}
	if item.createdBy == "" {
		item.createdBy = opts.Actor.ID
		item.createdByName = opts.Actor.DisplayName
	}
	// Web path: refuse closed cases before enqueue (executeTask also checks live).
	if b.sessions != nil {
		if e, ok := b.sessions.Get(threadID); ok && e.IsCaseClosed() {
			return 0, fmt.Errorf("case is closed — use /reopen first")
		}
	}
	// Defense in depth: explicit KindStartFix/Plan requires CanShip (web /start parity).
	if kind == KindStartFix {
		if err := b.requireCanStartFix(opts.Proj.Name, opts.Actor.ID); err != nil {
			if b.runs != nil {
				b.runs.RemoveTaskFiles(threadID, taskID)
			}
			return 0, err
		}
	}
	if kind == KindStartPlan {
		if err := b.requireCanStartPlan(opts.Proj.Name, opts.Actor.ID); err != nil {
			if b.runs != nil {
				b.runs.RemoveTaskFiles(threadID, taskID)
			}
			return 0, err
		}
		if err := b.refuseShipOnOperateSession(threadID); err != nil {
			if b.runs != nil {
				b.runs.RemoveTaskFiles(threadID, taskID)
			}
			return 0, err
		}
		if err := b.refusePlanOnExistingMode(threadID); err != nil {
			if b.runs != nil {
				b.runs.RemoveTaskFiles(threadID, taskID)
			}
			return 0, err
		}
	}
	if kind == KindStartOperate {
		if err := b.requireCanStartOperate(opts.Proj.Name, opts.Actor.ID); err != nil {
			if b.runs != nil {
				b.runs.RemoveTaskFiles(threadID, taskID)
			}
			return 0, err
		}
		if err := b.refuseOperateOnExistingMode(threadID); err != nil {
			if b.runs != nil {
				b.runs.RemoveTaskFiles(threadID, taskID)
			}
			return 0, err
		}
	}
	if kind == KindStartFix {
		if err := b.refuseShipOnOperateSession(threadID); err != nil {
			if b.runs != nil {
				b.runs.RemoveTaskFiles(threadID, taskID)
			}
			return 0, err
		}
	}
	b.snapshotPolicyOntoItem(&item, opts.Proj.Name)

	ctx, cancel := context.WithCancel(context.Background())
	job := &runJob{cancel: cancel, start: time.Now(), project: opts.Proj.Name}
	claimed, pos, qerr := b.claimOrEnqueue(threadID, job, item)
	if qerr != nil {
		cancel()
		if b.runs != nil {
			b.runs.RemoveTaskFiles(threadID, taskID)
		}
		return 0, qerr
	}
	if !claimed {
		cancel()
		b.clearImportedPRKind(threadID)
		return pos, nil
	}
	b.clearImportedPRKind(threadID)
	b.drainWG.Add(1)
	go b.drainTaskQueue(ctx, cancel, item, job)
	return 0, nil
}

// clearImportedPRKind drops SessionKindImportedPR once a real run is on the unit
// so auto-label and CI auto-fix apply like any other grokwork session.
func (b *Bot) clearImportedPRKind(threadID string) {
	if b == nil || b.sessions == nil || threadID == "" {
		return
	}
	_, _, _ = b.sessions.Patch(threadID, func(e *sessionstore.Entry) {
		if e.SessionKind == sessionstore.SessionKindImportedPR {
			e.SessionKind = ""
		}
	})
}

// publishRunActivity stores phase/activity on the live run job for StatusSnapshot.
func (b *Bot) publishRunActivity(threadID string, activity, phases string) {
	if b == nil || threadID == "" {
		return
	}
	v, ok := b.states.Load(threadID)
	if !ok {
		return
	}
	st := v.(*threadState)
	st.mu.Lock()
	defer st.mu.Unlock()
	if st.job == nil {
		return
	}
	st.job.mu.Lock()
	st.job.activity = activity
	st.job.phases = phases
	st.job.mu.Unlock()
}

// publishRunAttachments stores the files this in-flight turn was started with
// so the session page can show and serve them while the run is live.
func (b *Bot) publishRunAttachments(threadID string, files []savedAttachment) {
	if b == nil || threadID == "" {
		return
	}
	v, ok := b.states.Load(threadID)
	if !ok {
		return
	}
	st := v.(*threadState)
	st.mu.Lock()
	defer st.mu.Unlock()
	if st.job == nil {
		return
	}
	st.job.mu.Lock()
	st.job.attachments = slices.Clone(files)
	st.job.mu.Unlock()
}

// RunAttachmentMeta lists in-flight run files without host paths.
func (b *Bot) RunAttachmentMeta(threadID string) []history.Attachment {
	if b == nil || threadID == "" {
		return nil
	}
	v, ok := b.states.Load(threadID)
	if !ok {
		return nil
	}
	st := v.(*threadState)
	st.mu.Lock()
	job := st.job
	st.mu.Unlock()
	if job == nil {
		return nil
	}
	job.mu.Lock()
	files := slices.Clone(job.attachments)
	job.mu.Unlock()
	return attachmentMeta(files)
}

// OpenRunAttachment opens a file from the in-flight run. name must match a
// published attachment's basename; anything else is not found.
func (b *Bot) OpenRunAttachment(threadID, name string) (*os.File, history.Attachment, error) {
	name = filepath.Base(strings.TrimSpace(name))
	if b == nil || threadID == "" || name == "" || name == "." || name == ".." {
		return nil, history.Attachment{}, os.ErrNotExist
	}
	v, ok := b.states.Load(threadID)
	if !ok {
		return nil, history.Attachment{}, os.ErrNotExist
	}
	st := v.(*threadState)
	st.mu.Lock()
	job := st.job
	st.mu.Unlock()
	if job == nil {
		return nil, history.Attachment{}, os.ErrNotExist
	}
	job.mu.Lock()
	files := slices.Clone(job.attachments)
	job.mu.Unlock()
	for _, f := range files {
		if f.Filename != name || f.Path == "" {
			continue
		}
		if filepath.Base(f.Path) != name {
			continue
		}
		fh, err := os.Open(f.Path)
		if err != nil {
			return nil, history.Attachment{}, err
		}
		return fh, history.Attachment{
			Name:        f.Filename,
			ContentType: f.ContentType,
			Size:        f.Size,
		}, nil
	}
	return nil, history.Attachment{}, os.ErrNotExist
}

// publishRunPrompt stores the user-facing prompt for the in-flight turn (web session view).
func (b *Bot) publishRunPrompt(threadID, prompt string) {
	if b == nil || threadID == "" {
		return
	}
	v, ok := b.states.Load(threadID)
	if !ok {
		return
	}
	st := v.(*threadState)
	st.mu.Lock()
	defer st.mu.Unlock()
	if st.job == nil {
		return
	}
	st.job.mu.Lock()
	st.job.prompt = prompt
	st.job.mu.Unlock()
}

// publishRunLiveText stores the accumulating assistant reply for web session streaming.
// Hot path (every text delta): release st.mu before writing job fields so StatusSnapshot
// and queue ops are not serialized behind stream updates.
func (b *Bot) publishRunLiveText(threadID, text string) {
	if b == nil || threadID == "" {
		return
	}
	v, ok := b.states.Load(threadID)
	if !ok {
		return
	}
	st := v.(*threadState)
	st.mu.Lock()
	job := st.job
	st.mu.Unlock()
	if job == nil {
		return
	}
	job.mu.Lock()
	job.liveText = text
	job.mu.Unlock()
}

func (b *Bot) clearRunActivity(threadID string) {
	if b == nil || threadID == "" {
		return
	}
	v, ok := b.states.Load(threadID)
	if !ok {
		return
	}
	st := v.(*threadState)
	st.mu.Lock()
	defer st.mu.Unlock()
	if st.job == nil {
		return
	}
	st.job.mu.Lock()
	st.job.activity = ""
	st.job.phases = ""
	st.job.prompt = ""
	st.job.liveText = ""
	st.job.mu.Unlock()
}

// noopMessenger discards Discord presentation (Discord-optional runs).
type noopMessenger struct{}

func (noopMessenger) Send(_, _ string) (string, error) { return "noop", nil }
func (noopMessenger) Edit(_, _, _ string) error        { return nil }
func (noopMessenger) Typing(_ string) error            { return nil }

// preserveWorkflowFields copies dual-surface metadata onto next when session Set rebuilds the entry.
func preserveWorkflowFields(next *sessionstore.Entry, prev sessionstore.Entry) {
	if next == nil {
		return
	}
	if next.Origin == "" {
		next.Origin = prev.Origin
	}
	if next.CreatedBy == "" {
		next.CreatedBy = prev.CreatedBy
		next.CreatedByName = prev.CreatedByName
	}
	if next.DiscordURL == "" {
		next.DiscordURL = prev.DiscordURL
	}
	// SessionKind / AskPRKey are unit identity. The post-run sessions.Set rebuild
	// (executeTask) constructs a fresh Entry and would otherwise drop a PR-ask
	// (no PRs[] bind) or turn a PR-review into an Address reuse target.
	if next.SessionKind == "" {
		next.SessionKind = prev.SessionKind
	}
	if next.AskPRKey == "" {
		next.AskPRKey = prev.AskPRKey
	}
	if next.AutoTier == "" {
		next.AutoTier, next.AutoReason = prev.AutoTier, prev.AutoReason
	}
	if len(next.AgentUnits) == 0 {
		next.AgentUnits = prev.AgentUnits
	}
	if len(next.AgentReportUnits) == 0 {
		next.AgentReportUnits = prev.AgentReportUnits
	}
	if next.AgentRead == nil {
		next.AgentRead = prev.AgentRead
	}
	if next.ScheduleID == "" {
		next.ScheduleID = prev.ScheduleID
	}
	next.FilesOnly = next.FilesOnly || prev.FilesOnly
	next.NoSecrets = next.NoSecrets || prev.NoSecrets
	if next.SecretFinds == nil {
		next.SecretFinds = prev.SecretFinds
	}
	if next.WakeAgentID == "" {
		next.WakeAgentID, next.WakeActorID = prev.WakeAgentID, prev.WakeActorID
	}
	if next.WebhookURL == "" {
		next.WebhookURL, next.WebhookSecret, next.WebhookActorID = prev.WebhookURL, prev.WebhookSecret, prev.WebhookActorID
	}
}
