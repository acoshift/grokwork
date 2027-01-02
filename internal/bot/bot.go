package bot

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log"
	"maps"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/bwmarrin/discordgo"

	"github.com/acoshift/grokwork/internal/agentmcp"
	"github.com/acoshift/grokwork/internal/audit"
	"github.com/acoshift/grokwork/internal/checks"
	"github.com/acoshift/grokwork/internal/config"
	"github.com/acoshift/grokwork/internal/cursorkey"
	"github.com/acoshift/grokwork/internal/deploy"
	"github.com/acoshift/grokwork/internal/errwatch"
	"github.com/acoshift/grokwork/internal/ghapp"
	"github.com/acoshift/grokwork/internal/ghpr"
	"github.com/acoshift/grokwork/internal/ghread"
	"github.com/acoshift/grokwork/internal/gitworktree"
	"github.com/acoshift/grokwork/internal/grokrun"
	"github.com/acoshift/grokwork/internal/history"
	"github.com/acoshift/grokwork/internal/identity"
	"github.com/acoshift/grokwork/internal/inbox"
	"github.com/acoshift/grokwork/internal/messages"
	"github.com/acoshift/grokwork/internal/nextstep"
	"github.com/acoshift/grokwork/internal/projfiles"
	"github.com/acoshift/grokwork/internal/projmemory"
	"github.com/acoshift/grokwork/internal/quickreview"
	"github.com/acoshift/grokwork/internal/quota"
	"github.com/acoshift/grokwork/internal/readynotice"
	"github.com/acoshift/grokwork/internal/reviewstore"
	"github.com/acoshift/grokwork/internal/runjournal"
	"github.com/acoshift/grokwork/internal/schedule"
	"github.com/acoshift/grokwork/internal/sessionstore"
	"github.com/acoshift/grokwork/internal/spend"
	"github.com/acoshift/grokwork/internal/timeline"
	"github.com/acoshift/grokwork/internal/weekly"
)

const (
	maxMsg           = 1900
	maxFollowupQueue = 5 // pending tasks per thread (not counting the active run)
)

type runJob struct {
	cancel  context.CancelFunc
	start   time.Time
	project string
	// actorID is the normalized (config.NormalizeActorID) id of whoever
	// started this run, stamped once when the run is claimed/promoted and
	// never mutated after — countActiveRunsByUser reads it without job.mu,
	// same as project/start above.
	actorID string
	// Live phase/activity/stream for web StatusSnapshot (progressLoop + OnTextDelta).
	mu       sync.Mutex
	activity string
	phases   string
	// prompt is the user-facing turn prompt (not the remote-work prefix).
	prompt string
	// liveText is the accumulating assistant reply while the run is in flight.
	liveText string
	// attachments are the files this run was started with (web session view + serve).
	attachments []savedAttachment
	// artifacts are files the agent sent to this session during the live run.
	artifacts []history.Attachment
	// cwd is the run worktree (or project cwd). Set once the worktree resolves
	// so MCP session_send_file can copy from disk before the session entry
	// is stamped at run end.
	cwd string
}

type taskItem struct {
	s        *discordgo.Session
	m        *discordgo.MessageCreate // nil for web-origin / Discord-optional runs
	parsed   Parsed
	proj     projectRef
	threadID string
	// Dual-surface fields (optional; Discord handler fills actor/source).
	actor           Actor
	source          string // SourceDiscord | SourceWeb
	attachmentPaths []string
	origin          string
	createdBy       string
	createdByName   string
	discordURL      string
	// Durable resume fields.
	taskID           string
	attempt          int
	referencedPrompt string
	triggerMsgID     string
	// Optional Discord status message posted before the run (early ack).
	// executeTask reuses it as Working instead of sending a second status.
	statusMsgID string
	// Social queue (PR4).
	authorID      string
	authorName    string
	intentPreview string
	// Policy snapshot at enqueue (PR1 / K19).
	snapMode        string
	snapPhase       string
	snapRunKind     string
	snapAllowPR     bool
	snapAllowDirect bool
	// Coerced investigate notice for Discord (D2).
	policyCoerced bool
}

type threadState struct {
	mu    sync.Mutex
	job   *runJob
	queue []taskItem
}

type Bot struct {
	cfg      *config.Config
	sessions *sessionstore.Store
	history  *history.Store
	reviews  *reviewstore.Store
	memory   *projmemory.Store
	// projectFiles keeps the history of project files that are in no repository.
	projectFiles *projfiles.Store
	repoOpens    sync.Map // threadID → *sync.Mutex, held while a session opens a repository
	fileRunsMu   sync.Mutex
	fileRuns     map[string]map[string]bool // project folder → running sessions that can change its files
	states       sync.Map                   // threadID → *threadState
	runs         *runjournal.Store
	events       *timeline.Store
	inbox        *inbox.Store
	messages     *messages.Store // what people write to each other (messages.go)
	personNames  func(actorID string) string
	messageDM    dmSend // tests; nil is Discord
	// agentMessageTurns counts by session what its agent sent in this turn.
	agentMessagesMu   sync.Mutex
	agentMessageTurns map[string]agentMessageTurn
	// identity resolves a login to the account it belongs to. Installed once at
	// startup via SetIdentity and read-only thereafter; see identity.go for why
	// every Discord-born actor id passes through it.
	identity *identity.Store
	// audit is the Discord command surface's trail (audit_cmd.go). Deliberately a
	// second Logger over the same directory as web's: each Append is one small
	// O_APPEND write, which the kernel serializes across descriptors, so the two
	// interleave by line and never by byte. Threading web's instance in here would
	// buy one shared mutex and cost the bot a dependency on the web server existing.
	audit *audit.Logger

	ready     atomic.Bool
	gateReady atomic.Bool
	stopping  atomic.Bool
	drainWG   sync.WaitGroup
	bootGen   uint64
	hostname  string

	discordMu     sync.RWMutex
	discord       *discordgo.Session  // gateway session after Register
	threadAPI     threadAPI           // tests inject; nil → wrap discord
	startTaskHook func(StartTaskOpts) // tests observe Kind / opts
	// ghRunner is optional; nil → ghpr defaultRunner. Web installs its injectable
	// runner so checklist annotation edits go through the same path as other
	// issue writes (and tests can assert body-file content without a real gh).
	ghRunner ghpr.Runner
	// githubAssetGet, when set, replaces ghpr.FetchUserAsset (Fix issue images).
	githubAssetGet func(ctx context.Context, rawURL string) (contentType string, body []byte, err error)
	reconnectMu    sync.Mutex // serializes forced gateway reconnects

	// Catch-up sweep state (catchup.go).
	coverageMs      atomic.Int64 // unix ms of last moment gateway coverage was believed complete
	catchupMu       sync.Mutex   // single-flight sweep
	catchupRerun    atomic.Bool  // trigger arrived mid-sweep → run once more
	handledMu       sync.Mutex
	handledSet      map[string]struct{} // processed message IDs (bounded by handledQ)
	handledQ        []string
	catchupFetch    func(channelID, afterID string) ([]*discordgo.Message, error) // tests inject
	catchupDispatch func(s *discordgo.Session, m *discordgo.MessageCreate)        // tests inject

	// projectAgentMu makes find-or-create of a project-agent chat atomic.
	projectAgentMu sync.Mutex
	// agentLinkMu orders linking a session to a chat against the end of its run.
	// See LinkProjectAgentTask. Never take it while holding a threadState.mu.
	agentLinkMu   sync.Mutex
	agentStarting int                   // start tools in flight
	agentEnded    map[string]runOutcome // sessions that went idle meanwhile

	// Per main-checkout path locks for direct-to-primary ship (abs+symlink key).
	shipMu    sync.Mutex
	shipLocks map[string]*sync.Mutex

	// agent is the in-session MCP control plane (nil when DataDir unavailable).
	agent *agentPlane
	// ghRead lets runs that may not write to GitHub read it.
	ghRead *ghread.Server
	// deploys is the web server's engine, installed after web.New. Operate
	// tools read it at call time.
	deploys *deploy.Engine

	// Background workers (idle sweep, idle fetch, PR poller, board digest,
	// gateway watch, process-log trim, SLA inbox) share this context. Stop
	// cancels it so they exit instead of racing a restarted process on the
	// same worktrees.
	bgCtx    context.Context
	bgCancel context.CancelFunc

	// Once flags are per-bot so start* is idempotent (New + onReady both call).
	idleCleanupOnce   sync.Once
	idleRepoFetchOnce sync.Once
	prStatusOnce      sync.Once
	boardDigestOnce   sync.Once
	gatewayWatchOnce  sync.Once
	logTrimOnce       sync.Once
	slaNotifyOnce     sync.Once
	quotaPollOnce     sync.Once
	agySignedOut      atomic.Bool

	// quotas is how much of each agent account's plan is used.
	quotas quota.Store
	// quotaTried is when each project's own account was last asked for its use.
	quotaTriedMu sync.Mutex
	quotaTried   map[string]time.Time
	quotaRev     atomic.Int64

	// lastPRImportUnix is the last time importOpenGitHubPRs ran (Unix nano).
	// The 90s PR poller reuses it so listing every GitHub repo is not on that cadence.
	lastPRImportUnix atomic.Int64

	// mergeStatus is the in-memory mergeability cache. It is not persisted.
	// The poller fills it from stored head and base tips before it talks to
	// GitHub, so a restart leaves "calculating" only until that local pass
	// finishes. mergeRev bumps when a stored status changes so the PR page
	// can leave "calculating" without a session write.
	// mergeStale lists base tips a merge has superseded, keyed like mergeStatus.
	// A calculation against one of those tips is the pre-merge answer.
	mergeMu     sync.Mutex
	mergeStatus map[string]ghpr.MergeStatus
	mergeStale  map[string]map[string]struct{}
	// mergeGen advances each time a merge asks for a fresh calculation.
	// An older pass must not store or clear the superseded-tip set afterward.
	mergeGen map[string]uint64
	mergeRev uint64
	// mergeCommits decides DIRTY, BEHIND, and CLEAN from two local commits.
	// Nil uses git. Tests set it so the poll never asks GitHub to calculate
	// mergeability.
	mergeCommits func(ctx context.Context, repo, base, head string) (gitworktree.CommitMerge, error)
	// baseRefTip reads the local origin tip of a base branch. Nil uses git.
	// Tests set it so a post-merge refresh does not call gh pr view.
	baseRefTip func(ctx context.Context, repo, branch string) (string, error)
	// commitAncestor reports whether ancestor is contained in descendant.
	// Nil uses git. Tests set it with baseRefTip so a frozen GitHub base
	// oid can be told apart from the branch tip without a real repository.
	commitAncestor func(ctx context.Context, repo, ancestor, descendant string) (bool, error)
	// mergeFetched limits a missing-object fetch to one per checkout per
	// mergeFetchGap, so a tip the mirror does not have yet is not fetched
	// once per open PR per poll.
	mergeFetchMu sync.Mutex
	mergeFetched map[string]time.Time
	// mergeFillMu keeps the stored-tip pass single-flight. The poller starts
	// one at process start and another at the top of each cycle.
	mergeFillMu sync.Mutex

	// githubLimitedUntil is the unix-nano time until which background polls do
	// not call gh (views, checks, and open-PR import). One query that does not
	// fit in the remaining GraphQL budget fails, and the next 90s cycle would
	// spend the refill on that same poll.
	githubLimitedUntil atomic.Int64
	// githubResetUnix is the GraphQL window reset learned from the last probe,
	// so a rate-limit error pauses until that reset instead of a fixed 15 minutes.
	githubResetUnix atomic.Int64
	// checksAt is the last checks attempt for a pull request head.
	// A settled rollup does not change until the head moves or someone reruns
	// a job, so it is not read again on every poll. An empty rollup waits out
	// the same interval.
	checksMu sync.Mutex
	checksAt map[string]checksStamp
	// viewAt is the last successful gh pr view for a pull request.
	viewMu sync.Mutex
	viewAt map[string]time.Time
	// endedAt is when a pull request was known to have ended (pr_ended.go).
	endedAt map[string]time.Time

	// mergeJobs is the in-flight (and last finished) human-requested PR merge
	// for each pull request. Persisted under data/merge-jobs.json so a restart
	// continues waiting for checks instead of dropping the click.
	mergeJobsMu    sync.Mutex
	mergePersistMu sync.Mutex
	mergeJobs      map[string]*mergeJobRuntime
	mergeJobRev    uint64
	mergeNotified  map[string]struct{}
	mergeJobTick   time.Duration
	// quickReviews and the looks that run now (quick_review.go).
	quickReviews  *quickreview.Store
	quickMu       sync.Mutex
	quickRunning  map[quickreview.PR]bool
	quickRev      atomic.Uint64
	quickSlots    chan struct{}
	deepMu        sync.Mutex // one start of a deep review at a time (deep_review.go)
	hostShell     hostShellCache
	quickAnswer   quickAnswerFunc // nil is grokrun.AnswerOnce
	readyNotifyMu sync.Mutex
	// readyNotices is nil when its file could not be read (ready_follow.go).
	readyNotices *readynotice.Store
	// The weekly summary (weekly.go). weeklyNotices is nil when its file could not
	// be read.
	weeklyLogs     *weekly.Logs
	bareLogs       bareLogs // session_cost.go
	worktreeMeter  worktreeMeter
	weeklyNotices  *weekly.Store
	weeklyNoticeMu sync.Mutex
	weeklyOnce     sync.Once
	// spendMonths and spendNotices are for the spending limits (spend_limit.go).
	spendMonths    *spend.Months
	spendNow       func() time.Time // nil is time.Now
	spendNoticeMu  sync.Mutex
	spendNotices   map[string]spendNotice
	spendCheckOnce sync.Once
	// schedules is nil when its file could not be read (schedules.go).
	schedules     *schedule.Store
	scheduleMu    sync.Mutex
	schedulesOnce sync.Once
	// nextSteps is nil when its file could not be read (next_steps.go).
	nextSteps     *nextstep.Store
	nextStepHost  NextStepHost
	nextStepsOnce sync.Once
	nextStepKick  chan struct{}
	stepsInFlight sync.Map
	stepStarting  atomic.Bool
	// errorWatch is nil when its file could not be read (error_watch.go).
	errorWatch     *errwatch.Store
	errorWatchOnce sync.Once
	errorSource    ErrorSource
	// actionsChecks has the projects whose workflows are being read (error_watch_actions.go).
	actionsChecks sync.Map
	// What active sessions change (overlap.go). The first two belong to the scan.
	overlapCache  map[string]cachedWork
	overlapMerges map[[2]string][]string
	overlapMu     sync.Mutex
	overlaps      map[string][]Overlap
	overlapWork   map[string][]branchWork
	overlapRev    uint64
	// prChecks is nil when its folder could not be opened (pr_checks.go). prChecksDiskAt
	// belongs to the poll.
	prChecks       *checks.Engine
	prChecksMu     sync.Mutex
	prChecksFailed map[string]time.Time
	prChecksDiskAt time.Time
	prChecksStart  sync.Mutex
	prReportQueued atomic.Bool
	prReportMu     sync.Mutex
	// notesRunning are the projects whose sessions are being read (memory_suggest.go).
	notesMu      sync.Mutex
	notesRunning map[string]bool
	notesAnswer  quickAnswerFunc // nil is grokrun.AnswerOnce
	// cursorKeys holds each account's own Cursor API key. Nil when the file
	// could not be read.
	cursorKeys *cursorkey.Store
	// Test hooks. Nil in production.
	mergeFixCIHook       func(MergeJob) (string, error)
	mergeFixConflictHook func(MergeJob) (string, error)
	projectSendHook      func(project, content string) error
	wakeEndpoint         string
	wakeBackoff          time.Duration
	webhookTransport     http.RoundTripper // nil is the default
	prEventsMu           sync.Mutex        // held while followers are told about pull requests
	verifying            sync.Map          // threadID → run id, or "", while StartVerify or an agent's checks run
	// ghApps sends check results as a GitHub App, and ghAppProblem is why it could not, by
	// project.
	ghApps       ghapp.Client
	ghAppMu      sync.Mutex
	ghAppProblem map[string]string

	// agentChecks is what the agent of each running session did with its checks in this
	// turn.
	agentChecksMu sync.Mutex
	agentChecks   map[string]*agentChecks
}

func New(cfg *config.Config, sessions *sessionstore.Store, hist *history.Store) *Bot {
	bgCtx, bgCancel := context.WithCancel(context.Background())
	b := &Bot{
		cfg: cfg, sessions: sessions, history: hist,
		shipLocks:     map[string]*sync.Mutex{},
		mergeJobs:     map[string]*mergeJobRuntime{},
		mergeNotified: map[string]struct{}{},
		quickRunning:  map[quickreview.PR]bool{},
		quickSlots:    make(chan struct{}, quickReviewParallel),
		bgCtx:         bgCtx,
		bgCancel:      bgCancel,
	}
	if cfg != nil && cfg.DataDir != "" {
		if store, err := runjournal.New(cfg.DataDir); err != nil {
			log.Printf("warn: runjournal: %v", err)
		} else {
			b.runs = store
		}
		if keys, err := cursorkey.New(cfg.DataDir); err != nil {
			log.Printf("error: personal Cursor API keys are unavailable: %v", err)
		} else {
			b.cursorKeys = keys
		}
		if rev, err := reviewstore.New(cfg.DataDir); err != nil {
			log.Printf("warn: reviewstore: %v", err)
		} else {
			b.reviews = rev
		}
		if quick, err := quickreview.New(cfg.DataDir); err != nil {
			log.Printf("error: quick reviews are unavailable: %v", err)
		} else {
			b.quickReviews = quick
		}
		if rn, err := readynotice.New(cfg.DataDir); err != nil {
			log.Printf("error: ready notices for a whole project are unavailable: %v", err)
		} else {
			b.readyNotices = rn
		}
		b.openSpendLimits(cfg.DataDir)
		b.openWeekly(cfg.DataDir)
		if sch, err := schedule.New(cfg.DataDir); err != nil {
			log.Printf("error: schedules are unavailable: %v", err)
		} else {
			b.schedules = sch
		}
		if ns, err := nextstep.New(cfg.DataDir); err != nil {
			log.Printf("error: next steps are unavailable: %v", err)
		} else {
			b.nextSteps = ns
		}
		b.nextStepKick = make(chan struct{}, 1)
		if ew, err := errwatch.New(cfg.DataDir); err != nil {
			log.Printf("error: the error watch is unavailable: %v", err)
		} else {
			b.errorWatch = ew
		}
		b.prChecksFailed = map[string]time.Time{}
		b.agentChecks = map[string]*agentChecks{}
		b.openPRChecks(cfg.DataDir)
		b.projectFiles = projfiles.New(cfg.DataDir)
		if mem, err := projmemory.New(cfg.DataDir); err != nil {
			log.Printf("error: project memory is unavailable: %v", err)
		} else {
			b.memory = mem
		}
		if tl, err := timeline.New(cfg.DataDir); err != nil {
			log.Printf("warn: timeline: %v", err)
		} else {
			b.events = tl
		}
		if ib, err := inbox.New(cfg.DataDir); err != nil {
			log.Printf("warn: inbox: %v", err)
		} else {
			b.inbox = ib
		}
		if ms, err := messages.New(cfg.DataDir); err != nil {
			log.Printf("error: messages: %v", err)
		} else {
			b.messages = ms
		}
		if al, err := audit.New(cfg.DataDir); err != nil {
			log.Printf("warn: audit: %v", err)
		} else {
			b.audit = al
		}
		// Crashed-process web staging orphans die at boot; resume-on recovery
		// reads journal-tree copies, so wiping the staging root is safe.
		if err := os.RemoveAll(webStagingRoot(cfg.DataDir)); err != nil {
			log.Printf("warn: clear web attachment staging: %v", err)
		}
		b.initAgentPlane()
		b.ghRead = ghread.New(filepath.Join(cfg.DataDir, "gh-read"), agentmcp.ShortUnixPath(filepath.Join(cfg.DataDir, "gh-read.sock")),
			func(ctx context.Context) (string, error) { return ghpr.AuthToken(ctx, b.ghRun()) })
	}
	if host, err := os.Hostname(); err == nil {
		b.hostname = host
	}
	// Discord-independent background work: do not wait for gateway ready so
	// web-native units still get idle TTL + PR terminal cleanup + idle fetch.
	// Tests construct hundreds of bots; leaving the tickers running leaks
	// goroutines and pushes the web package past its memory and time budget.
	if !testing.Testing() {
		if b.prChecks != nil {
			b.prChecks.Recover()
		}
		b.startIdleWorktreeCleanup()
		b.startIdleRepoFetch()
		b.startPRStatusPoller()
		b.startLogTrim()
		b.startSLAInboxSweep()
		b.startSchedules()
		b.startNextSteps()
		b.startOverlapScan()
		b.startQuotaPoll()
		b.startSpendCheck()
		b.startWeekly()
		go b.runMessageReminders()
	}
	b.resumeMergeJobs()
	return b
}

// Background is the bot's process-lifetime context. Cancelled by Stop.
func (b *Bot) Background() context.Context {
	if b == nil || b.bgCtx == nil {
		return context.Background()
	}
	return b.bgCtx
}

// Reviews returns the team PR review store (may be nil if init failed).
func (b *Bot) Reviews() *reviewstore.Store {
	if b == nil {
		return nil
	}
	return b.reviews
}

// SetReviews injects a review store (tests).
func (b *Bot) SetReviews(s *reviewstore.Store) {
	if b == nil {
		return
	}
	b.reviews = s
}

// NotifyThread posts a plain message into a Discord thread (no-op for web units / nil session).
func (b *Bot) NotifyThread(threadID, content string) {
	if b == nil || strings.TrimSpace(threadID) == "" || strings.TrimSpace(content) == "" {
		return
	}
	if !b.hasDiscordSurface(threadID) {
		return
	}
	b.discordMu.RLock()
	s := b.discord
	b.discordMu.RUnlock()
	if s == nil {
		return
	}
	if _, err := discordSend(s, threadID, content); err != nil {
		log.Printf("notify thread=%s: %v", threadID, err)
	}
}

// ActiveRun is a thread currently running a Grok job (dashboard / session detail).
type ActiveRun struct {
	ThreadID string    `json:"threadId"`
	Project  string    `json:"project"`
	Started  time.Time `json:"started"`
	Elapsed  string    `json:"elapsed"`
	QueueLen int       `json:"queueLen"`
	Activity string    `json:"activity,omitempty"`
	Phases   string    `json:"phases,omitempty"`
	// Prompt and LiveText power the session-detail streaming turn (like Discord).
	// Omitted from SSE JSON (can be large); web session handlers read them in-process.
	Prompt      string               `json:"-"`
	LiveText    string               `json:"-"`
	Attachments []history.Attachment `json:"-"`
	Artifacts   []history.Attachment `json:"-"`
}

// StatusSnapshot is a point-in-time view of bot activity for the web dashboard/SSE.
type StatusSnapshot struct {
	ActiveRuns          []ActiveRun `json:"activeRuns"`
	ActiveCount         int         `json:"activeCount"`
	QueuedTotal         int         `json:"queuedTotal"`
	SessionCount        int         `json:"sessionCount"`
	ProjectCount        int         `json:"projectCount"`
	EmptyMemberProjects int         `json:"emptyMemberProjects"`
	Time                time.Time   `json:"time"`
}

// InjectActiveRunForTest claims a synthetic in-flight job so other packages can
// exercise dashboard filters. Caller must cancel when done (or use t.Cleanup).
func (b *Bot) InjectActiveRunForTest(threadID, project string) (cancel context.CancelFunc, err error) {
	if b == nil {
		return nil, fmt.Errorf("bot is nil")
	}
	threadID = strings.TrimSpace(threadID)
	if threadID == "" {
		return nil, fmt.Errorf("thread id is required")
	}
	_, c := context.WithCancel(context.Background())
	job := &runJob{cancel: c, start: time.Now(), project: strings.TrimSpace(project)}
	claimed, _, err := b.claimOrEnqueue(threadID, job, taskItem{threadID: threadID})
	if err != nil {
		c()
		return nil, err
	}
	if !claimed {
		c()
		return nil, fmt.Errorf("thread %s already has an active run", threadID)
	}
	return c, nil
}

// LiveBusyKey fingerprints which threads have a job or a queue. Elapsed and
// stream text are omitted — those belong to the dashboard fingerprint so a
// ticking run does not force a ship/history/cases/worktree rebuild.
func (b *Bot) LiveBusyKey() string {
	if b == nil {
		return ""
	}
	var lines []string
	b.states.Range(func(key, value any) bool {
		threadID, _ := key.(string)
		st, _ := value.(*threadState)
		if st == nil {
			return true
		}
		st.mu.Lock()
		hasJob := st.job != nil
		qlen := len(st.queue)
		st.mu.Unlock()
		if !hasJob && qlen == 0 {
			return true
		}
		jobBit := 0
		if hasJob {
			jobBit = 1
		}
		lines = append(lines, fmt.Sprintf("%s|%d|%d", threadID, jobBit, qlen))
		return true
	})
	slices.Sort(lines)
	return strings.Join(lines, "\n")
}

// StatusSnapshot collects active runs and session counts without Discord I/O.
func (b *Bot) StatusSnapshot() StatusSnapshot {
	now := time.Now()
	sessionCount := 0
	if b.sessions != nil {
		sessionCount = b.sessions.Count()
	}
	snap := StatusSnapshot{
		ActiveRuns:          make([]ActiveRun, 0),
		SessionCount:        sessionCount,
		ProjectCount:        len(b.cfg.ProjectNames()),
		EmptyMemberProjects: b.cfg.EmptyProjectsCount(),
		Time:                now,
	}

	b.states.Range(func(key, value any) bool {
		threadID, _ := key.(string)
		st, _ := value.(*threadState)
		if st == nil {
			return true
		}
		st.mu.Lock()
		job := st.job
		qlen := len(st.queue)
		st.mu.Unlock()
		if job == nil {
			snap.QueuedTotal += qlen
			return true
		}
		job.mu.Lock()
		activity, phases := job.activity, job.phases
		prompt, liveText := job.prompt, job.liveText
		atts := attachmentMeta(job.attachments)
		arts := slices.Clone(job.artifacts)
		job.mu.Unlock()
		snap.ActiveRuns = append(snap.ActiveRuns, ActiveRun{
			ThreadID:    threadID,
			Project:     job.project,
			Started:     job.start,
			Elapsed:     formatElapsed(now.Sub(job.start)),
			QueueLen:    qlen,
			Activity:    activity,
			Phases:      phases,
			Prompt:      prompt,
			LiveText:    liveText,
			Attachments: atts,
			Artifacts:   arts,
		})
		snap.QueuedTotal += qlen
		return true
	})
	snap.ActiveCount = len(snap.ActiveRuns)
	// Stable order for UI/tests.
	slices.SortFunc(snap.ActiveRuns, func(a, b ActiveRun) int {
		if a.ThreadID < b.ThreadID {
			return -1
		}
		if a.ThreadID > b.ThreadID {
			return 1
		}
		return 0
	})
	return snap
}

func (b *Bot) stateFor(threadID string) *threadState {
	v, _ := b.states.LoadOrStore(threadID, &threadState{})
	return v.(*threadState)
}

func (b *Bot) claimOrEnqueue(threadID string, job *runJob, item taskItem) (claimed bool, queuePos int, err error) {
	return b.claimOrEnqueueInternal(threadID, job, item, false)
}

// claimOrEnqueueInternal claims or enqueues under st.mu and persists the journal (RMW).
// skipReady is true for recovery rehydrate (gate still closed).
func (b *Bot) claimOrEnqueueInternal(threadID string, job *runJob, item taskItem, skipReady bool) (claimed bool, queuePos int, err error) {
	// Human turn: a successful claim or queue is the submit. Stamp after unlock
	// so we never hold st.mu across the session store lock. Recovery rehydrate
	// (skipReady) skips the stamp — resume is not a new human turn; agent
	// finish will StampTurn when the run completes.
	defer func() {
		if err == nil && !skipReady {
			b.touchSessionTurn(threadID, item)
		}
	}()
	if b != nil && b.stopping.Load() {
		return false, 0, ErrShuttingDown
	}
	if !skipReady && b != nil && !b.Ready() {
		return false, 0, ErrNotReady
	}
	if item.taskID == "" {
		item.taskID = runjournal.NewTaskID()
	}
	if item.attempt <= 0 {
		item.attempt = 1
	}

	// Fill social metadata if missing.
	if item.authorID == "" && item.actor.ID != "" {
		item.authorID = item.actor.ID
		item.authorName = item.actor.DisplayName
	}
	if item.intentPreview == "" && item.parsed.Prompt != "" {
		item.intentPreview = intentPreview(item.parsed.Prompt, 80)
	}

	// Light concurrency caps (0 = unlimited), checked BEFORE taking this
	// thread's lock. The check scans other threads' threadState.mu, so holding
	// our own across it would be an AB-BA cycle: two goroutines claiming two
	// different threads would each hold their own mu and block on the other's.
	// Excluding self is not enough — see
	// TestConcurrentClaimsOnDistinctThreadsDoNotDeadlock.
	//
	// threadBusy peeks under a short-lived lock and releases before the scan.
	// A thread that is already busy will queue this item rather than start a
	// new run, so caps must not apply to it. The peek can go stale between here
	// and the claim below, which at worst mis-charges one item in a race — the
	// same looseness "light cap" already implied, and strictly better than the
	// previous behaviour of charging every follow-up.
	//
	// A project-agent chat neither uses nor is refused by a cap: with a limit of
	// one, the chat's own turn would block every session it tries to start. One
	// person has one chat per project, and it runs one turn at a time.
	if b.cfg != nil && !b.threadBusy(threadID) && !b.isProjectAgentUnit(threadID) {
		if err := b.runCapError(runActorID(item)); err != nil {
			return false, 0, err
		}
	}

	st := b.stateFor(threadID)
	st.mu.Lock()
	defer st.mu.Unlock()
	if st.job != nil {
		if len(st.queue) >= maxFollowupQueue {
			return false, 0, errQueueFull
		}
		st.queue = append(st.queue, item)
		if err := b.saveJournalFromState(threadID, st, item, false); err != nil {
			st.queue = st.queue[:len(st.queue)-1]
			if b.runs != nil {
				b.runs.RemoveTaskFiles(threadID, item.taskID)
			}
			return false, 0, err
		}
		return false, len(st.queue), nil
	}

	st.job = job
	job.actorID = config.NormalizeActorID(runActorID(item))
	if err := b.saveJournalFromState(threadID, st, item, true); err != nil {
		st.job = nil
		if b.runs != nil {
			b.runs.RemoveTaskFiles(threadID, item.taskID)
		}
		return false, 0, err
	}
	return true, 0, nil
}

// runActorID resolves who is spending this run's budget, for the per-user
// concurrency cap: item.actor.ID (set for both Discord and web origins),
// falling back to item.authorID for paths that only carry the latter.
func runActorID(item taskItem) string {
	if item.actor.ID != "" {
		return item.actor.ID
	}
	return item.authorID
}

// touchSessionTurn stamps UpdatedAt for a human submit (claim or queue).
// When no session row exists yet, creates a thin shell so the first human
// turn is visible to boards/catchup before the agent finishes.
func (b *Bot) touchSessionTurn(threadID string, item taskItem) {
	if b == nil || b.sessions == nil || threadID == "" {
		return
	}
	lastUser := item.actor.String()
	if lastUser == "" {
		lastUser = item.authorName
	}
	if _, ok, err := b.sessions.TouchTurn(threadID, lastUser); err != nil {
		log.Printf("warn: touch turn thread=%s: %v", threadID, err)
		return
	} else if ok {
		return
	}
	// First task on a brand-new unit: mint a shell so submit is the turn clock.
	e := sessionstore.Entry{
		Project:       item.proj.Name,
		Origin:        item.origin,
		CreatedBy:     item.createdBy,
		CreatedByName: item.createdByName,
		DiscordURL:    item.discordURL,
	}
	if e.Origin == "" && item.source != "" {
		e.Origin = item.source
	}
	if e.CreatedBy == "" && item.actor.ID != "" {
		e.CreatedBy = item.actor.ID
		e.CreatedByName = item.actor.DisplayName
	}
	if item.actor.ID != "" {
		ensureSessionOwner(&e, item.actor.ID, item.actor.String())
	}
	e.StampTurn(lastUser)
	if err := b.sessions.Set(threadID, e); err != nil {
		log.Printf("warn: touch turn shell thread=%s: %v", threadID, err)
	}
}

func (b *Bot) finishRun(threadID string) (next taskItem, ok bool) {
	st := b.stateFor(threadID)
	st.mu.Lock()
	defer st.mu.Unlock()

	var finishedID string
	if b.runs != nil && b.resumeEnabled() {
		if j, found, err := b.runs.Load(threadID); err == nil && found && j.Active != nil {
			finishedID = j.Active.ID
		}
	}

	if b.stopping.Load() {
		b.checkpointInterruptedLocked(threadID, st)
		st.job = nil
		return taskItem{}, false
	}

	if finishedID != "" && b.runs != nil {
		b.runs.RemoveTaskFiles(threadID, finishedID)
	}

	if len(st.queue) == 0 {
		st.job = nil
		if b.resumeEnabled() {
			b.deleteJournal(threadID)
		}
		return taskItem{}, false
	}
	next = st.queue[0]
	st.queue = st.queue[1:]
	if err := b.saveJournalFromState(threadID, st, next, true); err != nil {
		log.Printf("warn: journal promote thread=%s: %v", threadID, err)
	}
	return next, true
}

func (b *Bot) replaceJob(threadID string, job *runJob) {
	st := b.stateFor(threadID)
	st.mu.Lock()
	st.job = job
	st.mu.Unlock()
}

func (b *Bot) queueLen(threadID string) int {
	v, ok := b.states.Load(threadID)
	if !ok {
		return 0
	}
	st := v.(*threadState)
	st.mu.Lock()
	defer st.mu.Unlock()
	return len(st.queue)
}

func (b *Bot) clearQueue(threadID string) int {
	st := b.stateFor(threadID)
	st.mu.Lock()
	defer st.mu.Unlock()
	n := len(st.queue)
	st.queue = nil
	if n > 0 {
		if err := b.saveJournalFromState(threadID, st, taskItem{}, false); err != nil {
			log.Printf("warn: journal clearQueue thread=%s: %v", threadID, err)
		}
	}
	return n
}

// threadBusy reports whether threadID currently has an active run. It takes
// that thread's lock only for the peek and releases it immediately, so callers
// may safely follow it with countActiveRuns / countActiveRunsByUser, which lock
// every thread in turn. Holding one thread's mu across those scans deadlocks —
// see the cap check in claimOrEnqueueInternal.
func (b *Bot) threadBusy(threadID string) bool {
	if b == nil {
		return false
	}
	v, ok := b.states.Load(threadID)
	if !ok {
		return false
	}
	st, _ := v.(*threadState)
	if st == nil {
		return false
	}
	st.mu.Lock()
	defer st.mu.Unlock()
	return st.job != nil
}

// countActiveRuns counts threads with an active run, host-wide. Project-agent
// chats are left out: they only start other runs.
//
// It locks each thread in turn, so no caller may hold any threadState.mu while
// calling it.
func (b *Bot) countActiveRuns() int {
	if b == nil {
		return 0
	}
	n := 0
	b.states.Range(func(k, v any) bool {
		st, _ := v.(*threadState)
		if st == nil {
			return true
		}
		st.mu.Lock()
		busy := st.job != nil
		st.mu.Unlock()
		if id, _ := k.(string); busy && !b.isProjectAgentUnit(id) {
			n++
		}
		return true
	})
	return n
}

var errRunCap = errors.New("concurrent run limit reached")

// runCapError is why a new run of actorID would be over a concurrency cap, or nil.
// Do not hold a thread's lock: it takes every other one's.
func (b *Bot) runCapError(actorID string) error {
	if max := b.cfg.MaxConcurrentRunsValue(); max > 0 && b.countActiveRuns() >= max {
		return fmt.Errorf("host %w (%d)", errRunCap, max)
	}
	if max := b.cfg.MaxConcurrentRunsUserValue(); max > 0 && actorID != "" && b.countActiveRunsByUser(actorID) >= max {
		return fmt.Errorf("per-user %w (%d)", errRunCap, max)
	}
	return nil
}

// countActiveRunsByUser counts active runs started by userID. The id is
// normalized on both sides (here and where runJob.actorID is stamped) so a bare
// snowflake and its "discord:"-namespaced spelling are one actor, not two.
// Project-agent chats are left out, as in countActiveRuns.
//
// Same locking rule as countActiveRuns: no threadState.mu may be held.
func (b *Bot) countActiveRunsByUser(userID string) int {
	if b == nil || userID == "" {
		return 0
	}
	target := config.NormalizeActorID(userID)
	if target == "" {
		return 0
	}
	n := 0
	b.states.Range(func(k, v any) bool {
		st, _ := v.(*threadState)
		if st == nil {
			return true
		}
		st.mu.Lock()
		job := st.job
		st.mu.Unlock()
		if id, _ := k.(string); job != nil && job.actorID == target && !b.isProjectAgentUnit(id) {
			n++
		}
		return true
	})
	return n
}

// ErrQueueFull is returned when a thread's follow-up queue is at capacity.
var ErrQueueFull = fmt.Errorf("follow-up queue is full (max %d)", maxFollowupQueue)

// errQueueFull is the historical name used inside this package.
var errQueueFull = ErrQueueFull

func (b *Bot) Register(s *discordgo.Session) {
	b.setDiscord(s)
	s.AddHandler(b.onReady)
	s.AddHandler(b.onResumed)
	s.AddHandler(b.onMessage)
	s.AddHandler(b.onInteraction)
	// MESSAGE CONTENT is a privileged intent (Developer Portal → Bot).
	// Interactions (buttons/modals) arrive without an extra intent.
	s.Identify.Intents = discordgo.IntentsGuilds |
		discordgo.IntentsGuildMessages |
		discordgo.IntentsMessageContent
}

func (b *Bot) onReady(s *discordgo.Session, r *discordgo.Ready) {
	log.Printf("ready: logged in as %s (id=%s)", r.User.String(), r.User.ID)
	names := b.cfg.ProjectNames()
	empty := b.cfg.EmptyProjectsCount()
	log.Printf("ready: projects=%s channels=%d emptyMemberProjects=%d",
		strings.Join(names, ","), b.cfg.ChannelCount(), empty)
	snap := b.cfg.Snapshot()
	for _, ch := range snap.Channels {
		log.Printf("ready: channel %s → %s", ch.ChannelID, ch.Project)
	}
	_ = s.UpdateGameStatus(0, "@Grok <task>")
	// Idle + PR pollers already started in New (Once); re-call is a no-op.
	b.startIdleWorktreeCleanup()
	b.startIdleRepoFetch()
	b.startPRStatusPoller()
	b.startLogTrim()
	b.startSLAInboxSweep()
	b.startBoardDigest(s)
	b.startGatewayWatch()
	// READY after a re-IDENTIFY means the resume failed and the gap was not
	// replayed — recover it over REST (no-op on first READY).
	go b.catchupSweep(s, "ready")
}

func (b *Bot) onMessage(s *discordgo.Session, m *discordgo.MessageCreate) {
	if m.Author == nil {
		return
	}
	if m.Author.Bot {
		return
	}
	if m.GuildID == "" {
		return
	}
	if s.State.User == nil {
		log.Printf("error: message %s from %s but State.User is nil", m.ID, m.Author.ID)
		return
	}
	if !mentionsUser(m, s.State.User.ID) {
		return
	}
	// RESUME replay and the catch-up sweep can redeliver a message; first
	// delivery wins.
	if !b.markMessageHandled(m.ID) {
		log.Printf("msg: duplicate delivery skipped id=%s", m.ID)
		return
	}

	log.Printf("msg: id=%s user=%s(%s) channel=%s guild=%s content=%q mentions=%d",
		m.ID, m.Author.String(), m.Author.ID, m.ChannelID, m.GuildID, truncate(m.Content, 500), len(m.Mentions))

	if m.Content == "" {
		log.Printf("warn: empty content on mention — enable Message Content Intent in Developer Portal")
	}

	if allowed, project, denyMsg := b.checkMessageAccess(s, m); !allowed {
		log.Printf("deny: user %s(%s) project access: %s", m.Author.String(), m.Author.ID, denyMsg)
		// Audited before the command is even parsed: this gate fires ahead of every
		// per-command check, so a non-member's /reset would otherwise leave no trace
		// at all. The command name is deliberately absent — parsing has not happened
		// and the raw text is content we do not log.
		b.auditCmdMsg(audit.ActionAccessDeny, m, project, errAuditDeniedProject, nil)
		if _, err := discordReply(s, m.ChannelID, denyMsg, ref(m)); err != nil {
			log.Printf("error: reply allowlist deny: %v", err)
		}
		return
	}

	// Prefer full message text (content + embed URLs) so links with query
	// params / #fragments are not dropped when Discord primarily surfaces embeds.
	msgText := ""
	if m.Message != nil {
		msgText = messagePromptText(m.Message)
	} else {
		msgText = messagePromptText(&discordgo.Message{Content: m.Content, Embeds: m.Embeds})
	}
	parsed := ParseMessage(msgText, s.State.User.ID)
	if parsed.Kind == KindEmpty {
		switch {
		case len(m.Attachments) > 0:
			parsed = Parsed{Kind: KindTask, Prompt: "Please review the attached files."}
		case hasMessageReference(m):
			parsed = Parsed{Kind: KindTask, Prompt: "Please review the referenced message."}
		}
	}
	log.Printf("parse: kind=%s prompt=%q attachments=%d reply=%v",
		kindName(parsed.Kind), truncate(parsed.Prompt, 300), len(m.Attachments), hasMessageReference(m))

	switch parsed.Kind {
	case KindEmpty, KindHelp:
		sendChunksReply(s, m.ChannelID, HelpText(), ref(m))
	case KindProjects:
		parentID := parentChannelID(s, m.ChannelID)
		msg := b.channelProjectHelp(parentID)
		if _, err := discordReply(s, m.ChannelID, msg, ref(m)); err != nil {
			log.Printf("error: reply projects: %v", err)
		}
	case KindReset:
		if !isThread(s, m.ChannelID) {
			if _, err := discordReply(s, m.ChannelID, "Use `@Grok /reset` inside a Grok thread.", ref(m)); err != nil {
				log.Printf("error: reply reset-not-thread: %v", err)
			}
			return
		}
		b.resetThread(s, m)
	case KindStatus:
		if !isThread(s, m.ChannelID) {
			if _, err := discordReply(s, m.ChannelID, "Use `@Grok /status` inside a Grok thread.", ref(m)); err != nil {
				log.Printf("error: reply status-not-thread: %v", err)
			}
			return
		}
		e, ok := b.sessions.Get(m.ChannelID)
		if !ok {
			if _, err := discordReply(s, m.ChannelID, "No session for this thread yet.", ref(m)); err != nil {
				log.Printf("error: reply status-empty: %v", err)
			}
			return
		}
		state := "idle"
		if job, busy := b.getJob(m.ChannelID); busy {
			state = "running · " + formatElapsed(time.Since(job.start))
			if n := b.queueLen(m.ChannelID); n > 0 {
				state += fmt.Sprintf(" · %d queued", n)
			}
		}
		sessionLine := "**session:** (none yet)"
		if e.SessionID != "" {
			sessionLine = "**session:** `" + e.SessionID + "`"
		}
		labelLine := "**label:** " + sessionstore.DisplayLabel(e.EffectiveLabel())
		if e.LabelManual {
			labelLine += " (manual)"
		}
		lines := []string{
			"**project:** " + e.Project,
			sessionLine,
			"**updated:** " + e.UpdatedAt,
			"**state:** " + state,
			labelLine,
		}
		// Which CLI a thread runs on changes how it behaves, so it is worth showing —
		// but only once the thread has actually run, since before that it is still
		// whatever config says rather than a property of this thread. Read-only:
		// there is no chat command to change it.
		if e.SessionID != "" || strings.TrimSpace(e.Agent) != "" {
			cli := b.threadCLI(m.ChannelID)
			agentLine := "**agent:** " + cli.Agent.Label()
			if cli.Model != "" {
				agentLine += " (`" + cli.Model + "`)"
			}
			if e.AutoReason != "" {
				agentLine += ", chosen by Auto. " + e.AutoReason
			}
			lines = append(lines, agentLine)
		} else if b.AutoPending(m.ChannelID) {
			lines = append(lines, "**agent:** Auto (chosen when the first run starts)")
		}
		if e.HasOwner() {
			ownerLine := fmt.Sprintf("**owner:** <@%s>", e.OwnerID)
			if e.OwnerName != "" {
				ownerLine = fmt.Sprintf("**owner:** %s (<@%s>)", e.OwnerName, e.OwnerID)
			}
			lines = append(lines, ownerLine)
			if len(e.CoOwnerIDs) > 0 {
				parts := make([]string, 0, len(e.CoOwnerIDs))
				for _, id := range e.CoOwnerIDs {
					parts = append(parts, "<@"+id+">")
				}
				lines = append(lines, "**co-owners:** "+strings.Join(parts, ", "))
			}
		} else {
			lines = append(lines, "**owner:** (none — first `@Grok` task or `/claim`)")
		}
		if e.WorktreeBranch != "" {
			lines = append(lines, "**worktree:** `"+e.WorktreeBranch+"`")
		} else {
			lines = append(lines, "**worktree:** (none — main project cwd)")
		}
		lines = append(lines, formatWatcherStatusLine(e))
		if issLines := sessionstore.FormatIssueStatusLines(e.Issues); len(issLines) > 0 {
			lines = append(lines, issLines...)
		} else {
			lines = append(lines, "**issue:** (none linked)")
		}
		e.NormalizePRs()
		if prLines := ghpr.FormatMultiStatusLines(b.discordPRInfos(e)); len(prLines) > 0 {
			lines = append(lines, prLines...)
		} else {
			lines = append(lines, "**pr:** (none yet)")
		}
		webURL := b.sessionWebURL(m.ChannelID)
		if webURL != "" {
			lines = append(lines, "**web:** "+webURL)
		}
		statusBody := strings.Join(lines, "\n")
		if _, err := s.ChannelMessageSendComplex(m.ChannelID, &discordgo.MessageSend{
			Content:    sanitizeDiscordContent(statusBody),
			Reference:  ref(m),
			Components: actionBarDone(m.ChannelID, webURL),
			Flags:      discordgo.MessageFlagsSuppressEmbeds,
			AllowedMentions: &discordgo.MessageAllowedMentions{
				Parse: []discordgo.AllowedMentionType{},
			},
		}); err != nil {
			log.Printf("error: reply status: %v", err)
		}
	case KindCancel:
		b.handleCancel(s, m)
	case KindFixCI:
		b.handleFixCI(s, m)
	case KindClaim:
		b.handleClaim(s, m)
	case KindHandOff:
		b.handleHandOff(s, m)
	case KindBrief:
		b.handleBrief(s, m, parsed)
	case KindLabel:
		b.handleLabel(s, m, parsed)
	case KindBoard:
		b.handleBoard(s, m, parsed)
	case KindLink:
		b.handleLink(s, m, parsed)
	case KindReview:
		b.handleReview(s, m, parsed)
	case KindQueue:
		b.handleQueue(s, m)
	case KindDequeue:
		b.handleDequeue(s, m, parsed)
	case KindCancelMine:
		b.handleCancelMine(s, m)
	case KindCase:
		b.handleCase(s, m, parsed)
	case KindEscalate:
		b.handleEscalate(s, m, parsed)
	case KindCloseCase:
		b.handleCloseCase(s, m, parsed)
	case KindCustomerUpdate:
		b.handleCustomerUpdate(s, m, parsed)
	case KindAnswer:
		b.handleAnswer(s, m, parsed)
	case KindReopenCase:
		b.handleReopenCase(s, m, parsed)
	case KindCheckpoint:
		b.handleCheckpoint(s, m, parsed)
	case KindUndo:
		b.handleUndo(s, m, parsed)
	case KindRestore:
		b.handleRestore(s, m, parsed)
	case KindVerify:
		b.handleVerify(s, m, parsed)
	case KindSync:
		b.handleSync(s, m, parsed)
	case KindComments:
		b.handleComments(s, m, parsed)
	case KindAddress:
		b.handleAddress(s, m, parsed)
	case KindWatch:
		b.handleWatch(s, m)
	case KindUnwatch:
		b.handleUnwatch(s, m)
	case KindStartInvestigate, KindStartFix, KindStartExplain, KindStartPlan, KindStartOperate, KindTask:
		log.Printf("task: starting async for msg=%s kind=%d", m.ID, parsed.Kind)
		// Immediate typing indicator while we open the thread / claim the queue.
		go func() {
			if err := s.ChannelTyping(m.ChannelID); err != nil {
				log.Printf("warn: typing channel=%s: %v", m.ChannelID, err)
			}
		}()
		go b.handleTask(s, m, parsed)
	}
}

func (b *Bot) getJob(threadID string) (*runJob, bool) {
	v, ok := b.states.Load(threadID)
	if !ok {
		return nil, false
	}
	st := v.(*threadState)
	st.mu.Lock()
	defer st.mu.Unlock()
	if st.job == nil {
		return nil, false
	}
	return st.job, true
}

func (b *Bot) handleCancel(s *discordgo.Session, m *discordgo.MessageCreate) {
	if !isThread(s, m.ChannelID) {
		if _, err := discordReply(s, m.ChannelID, "Use `@Grok /cancel` inside a Grok thread that is running.", ref(m)); err != nil {
			log.Printf("error: reply cancel-not-thread: %v", err)
		}
		return
	}
	project := ""
	if e, ok := b.sessions.Get(m.ChannelID); ok {
		project = e.Project
		if !b.canControlThread(m, e) {
			b.auditCmdMsg(audit.ActionSessionCancel, m, project, errAuditDeniedControl, nil)
			b.denyControl(s, m, e, "cancel")
			return
		}
	}
	who := ""
	if m.Author != nil {
		who = m.Author.String()
	}
	msg, ok := b.cancelCurrentRun(m.ChannelID, who)
	if !ok {
		// Recorded as a failure, matching web's cancel: "nothing was running" is a
		// different answer to "who cancelled this" than silence is.
		b.auditCmdMsg(audit.ActionSessionCancel, m, project, errors.New(msg), nil)
		if _, err := discordReply(s, m.ChannelID, msg, ref(m)); err != nil {
			log.Printf("error: reply cancel-idle: %v", err)
		}
		return
	}
	b.auditCmdMsg(audit.ActionSessionCancel, m, project, nil, nil)
	if _, err := discordReply(s, m.ChannelID, msg, ref(m)); err != nil {
		log.Printf("error: reply cancel: %v", err)
	}
}

// cancelCurrentRun cancels the active job if any. ok is false when idle.
func (b *Bot) cancelCurrentRun(threadID, who string) (msg string, ok bool) {
	job, running := b.getJob(threadID)
	if !running {
		return "No run in progress for this thread.", false
	}
	n := b.queueLen(threadID)
	log.Printf("cancel: thread=%s project=%s elapsed=%s queued=%d user=%s",
		threadID, job.project, formatElapsed(time.Since(job.start)), n, who)
	b.noteDeepStop(threadID, who)
	b.patchJournal(threadID, func(j *runjournal.Journal) {
		if j.Active != nil {
			j.Active.Status = runjournal.StatusCancelling
		}
	})
	job.cancel()
	msg = "Cancelling current run…"
	if n > 0 {
		msg = fmt.Sprintf("Cancelling current run… (%d follow-up%s still queued)", n, plural(n))
	}
	return msg, true
}

func plural(n int) string {
	if n == 1 {
		return ""
	}
	return "s"
}

func (b *Bot) resetThread(s *discordgo.Session, m *discordgo.MessageCreate) {
	project := ""
	if e, ok := b.sessions.Get(m.ChannelID); ok {
		project = e.Project
		if !b.canControlThread(m, e) {
			b.auditCmdMsg(audit.ActionSessionReset, m, project, errAuditDeniedControl, nil)
			b.denyControl(s, m, e, "reset")
			return
		}
	}
	msg, err := b.resetThreadCore(m.ChannelID)
	// Read the project before the reset, not after: a successful reset drops the
	// session's worktree and (for non-cases) can leave nothing to read it from.
	b.auditCmdMsg(audit.ActionSessionReset, m, project, err, nil)
	if err != nil {
		if _, sendErr := discordReply(s, m.ChannelID, msg, ref(m)); sendErr != nil {
			log.Printf("error: reply reset: %v", sendErr)
		}
		return
	}
	if _, sendErr := discordReply(s, m.ChannelID, msg, ref(m)); sendErr != nil {
		log.Printf("error: reply reset: %v", sendErr)
	}
}

// resetThreadCore abandons a unit: removes worktree/managed branch, drops the
// Grok session id, clears the queue, and keeps a tombstone entry labeled
// abandoned so the sessions list still shows final state. msg is always set;
// err is non-nil on busy/failure.
func (b *Bot) resetThreadCore(threadID string) (msg string, err error) {
	if _, busy := b.getJob(threadID); busy {
		return "A run is in progress — Cancel first, then Reset.", fmt.Errorf("busy")
	}
	if n := b.clearQueue(threadID); n > 0 {
		log.Printf("reset: cleared %d queued follow-up(s) thread=%s", n, threadID)
	}

	e, ok := b.sessions.Get(threadID)
	if !ok {
		return "Session was abandoned.", nil
	}

	if err := b.removeSessionRepos(threadID, false); err != nil {
		log.Printf("warn: repositories on reset thread=%s: %v", threadID, err)
	}
	b.removeSessionFolder(threadID, e.Project)

	mainCwd := e.MainCwd
	if mainCwd == "" {
		mainCwd = e.Cwd
	}
	branch := e.WorktreeBranch
	path, _ := gitworktree.ResolveSessionWorktreePath(b.cfg.WorktreesRoot(), e.Project, threadID, e.Cwd, mainCwd)
	if branch == "" {
		branch = gitworktree.BranchNameForUnit(threadID)
	}
	if (e.Cwd != "" || gitworktree.IsRepo(mainCwd)) && mainCwd != "" && (path != "" || branch != "") {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		if rmErr := gitworktree.Remove(ctx, mainCwd, path, branch); rmErr != nil {
			log.Printf("warn: worktree cleanup on reset thread=%s: %v", threadID, rmErr)
		} else {
			log.Printf("reset: removed worktree thread=%s branch=%s", threadID, branch)
		}
		cancel()
	}

	if b.sessions == nil {
		return "Session was abandoned.", nil
	}
	_, _, patchErr := b.sessions.Patch(threadID, func(ent *sessionstore.Entry) {
		ent.SessionID = ""
		ent.Cwd = ""
		ent.WorktreeBranch = ""
		if ent.MainCwd == "" && mainCwd != "" {
			ent.MainCwd = mainCwd
		}
		// Terminal tombstone for list/UI; manual so auto-label does not revive it
		// until a new run starts (direct mode may still revive on run start).
		_ = ent.SetLabelManual(sessionstore.LabelAbandoned)
		// Terminal lifecycle starts the TTL / Active recency clock.
		ent.StampTurn(ent.LastUser)
	})
	if patchErr != nil {
		log.Printf("error: session abandon patch: %v", patchErr)
		return "Could not abandon session: " + patchErr.Error(), patchErr
	}
	log.Printf("reset: abandoned session thread=%s (tombstone kept)", threadID)
	return "Session was abandoned.", nil
}

func (b *Bot) resolveRunCwd(ctx context.Context, proj projectRef, threadID string) (cwd, branch string, err error) {
	if b.isProjectAgentUnit(threadID) {
		cwd, err = b.projectAgentCwd(threadID)
		return cwd, "", err
	}
	if !b.cfg.WorktreeIsolationEnabled() {
		return requireProjectCheckout(proj)
	}

	if b.startsInFolder(proj) {
		cwd, err = b.sessionFolder(threadID, proj.Name)
		return cwd, "", err
	}

	primary := ""
	if b.cfg != nil {
		primary = b.cfg.ProjectPrimaryBranch(proj.Name)
	}

	if e, ok := b.sessions.Get(threadID); ok && e.IsPRAsk() {
		if !gitworktree.IsRepo(proj.Cwd) {
			log.Printf("task: project %s is not a git repo — using main cwd", proj.Name)
			return requireProjectCheckout(proj)
		}
		path, err := b.ensurePRAskCheckout(ctx, proj, threadID, e)
		if err != nil {
			log.Printf("task: pr-ask checkout failed thread=%s: %v — using project cwd", threadID, err)
			return proj.Cwd, "", nil
		}
		return path, "", nil
	}

	if e, ok := b.sessions.Get(threadID); ok {
		path, br, adopted, aerr := b.ensureAdoptedPRWorktree(ctx, proj, threadID, e, primary)
		if aerr != nil {
			return "", "", aerr
		}
		if adopted {
			if br == "" {
				log.Printf("task: PR head stays checked out cwd=%s thread=%s", path, threadID)
			} else {
				log.Printf("task: adopted PR head branch=%s cwd=%s thread=%s", br, path, threadID)
			}
			return path, br, nil
		}
	}

	if !gitworktree.IsRepo(proj.Cwd) {
		log.Printf("task: project %s is not a git repo — using main cwd", proj.Name)
		return requireProjectCheckout(proj)
	}

	opts := b.ensureOptsForUnit(threadID)
	opts.PreferredPrimary = primary
	if b.cfg != nil {
		g := b.cfg.ProjectGrokOriginSettings(proj.Name)
		opts.PreferGrokOrigin = g.Prefer
		opts.GrokOriginRepo = g.Repo
	}
	// Direct-to-primary sessions never track PRs for cleanup; skip gh pr list.
	// Terminal PRs free the worktree but keep the session (PR links + closed state).
	skipPRCleanup := false
	if e, ok := b.sessions.Get(threadID); ok {
		if e.IsDirectShip() {
			skipPRCleanup = true
		}
	}
	if !skipPRCleanup {
		if cleaned, state, cErr := gitworktree.CleanupIfPRDoneWith(ctx, proj.Cwd, b.cfg.WorktreesRoot(), proj.Name, threadID, opts); cErr != nil {
			log.Printf("warn: worktree PR cleanup check thread=%s: %v", threadID, cErr)
		} else if cleaned {
			log.Printf("task: cleaned worktree after PR %s thread=%s", state, threadID)
			_, _, _ = b.sessions.Patch(threadID, func(ent *sessionstore.Entry) {
				ent.Cwd = ""
				ent.WorktreeBranch = ""
			})
			log.Printf("task: session kept after PR cleanup thread=%s", threadID)
		}
	}

	if e, ok := b.sessions.Get(threadID); ok && e.WorktreeBranch != "" {
		path, onDisk := gitworktree.ResolveSessionWorktreePath(b.cfg.WorktreesRoot(), e.Project, threadID, e.Cwd, proj.Cwd)
		if onDisk && path != "" && path != proj.Cwd && gitworktree.IsRepo(path) {
			if e.Cwd != path {
				b.healSessionWorktreeCwd(threadID, path)
			}
			log.Printf("task: reuse session worktree branch=%s cwd=%s", e.WorktreeBranch, path)
			return path, e.WorktreeBranch, nil
		}
	}
	tree, err := gitworktree.EnsureWith(ctx, proj.Cwd, b.cfg.WorktreesRoot(), proj.Name, threadID, opts)
	if err != nil {
		return "", "", err
	}
	return tree.Path, tree.Branch, nil
}

// requireProjectCheckout rejects a missing project folder before exec.
// A missing cwd is reported as "fork/exec grok: no such file or directory".
func requireProjectCheckout(proj projectRef) (string, string, error) {
	st, err := os.Stat(proj.Cwd)
	if err != nil || !st.IsDir() {
		log.Printf("task: project %s checkout missing cwd=%s: %v", proj.Name, proj.Cwd, err)
		return "", "", fmt.Errorf("project checkout for %s is missing", proj.Name)
	}
	return proj.Cwd, "", nil
}

// ensurePRAskCheckout fetches the PR head and adds a detached worktree at that
// SHA under data/pr-asks/. Investigate has no GH_TOKEN, so the host must put
// the agent on the PR tip. Failures are returned to resolveRunCwd, which falls
// back to the project cwd rather than aborting the ask.
func (b *Bot) ensurePRAskCheckout(ctx context.Context, proj projectRef, threadID string, e sessionstore.Entry) (string, error) {
	if b == nil || b.cfg == nil {
		return "", fmt.Errorf("bot config nil")
	}
	owner, repo, n, ok := sessionstore.ParseAskPRKey(e.AskPRKey)
	if !ok {
		return "", fmt.Errorf("invalid ask PR key %q", e.AskPRKey)
	}
	if !gitworktree.IsRepo(proj.Cwd) {
		return "", fmt.Errorf("project is not a git repo")
	}
	if err := gitworktree.FetchPullHead(ctx, proj.Cwd, n); err != nil {
		log.Printf("task: pr-ask fetch pull/%d/head: %v", n, err)
	}
	sha := ""
	if owner != "" && repo != "" {
		selector := fmt.Sprintf("https://github.com/%s/%s/pull/%d", owner, repo, n)
		// Head SHA only. Asking for the conversation is what makes this call slow.
		if detail, err := ghpr.ViewPRDetailOpts(ctx, b.ghRun(), proj.Cwd, selector, ghpr.PRDetailOptions{}); err == nil {
			sha = strings.TrimSpace(detail.HeadSHA)
		}
	}
	if sha == "" {
		return "", fmt.Errorf("no PR head sha")
	}
	path := gitworktree.PRAskPath(b.cfg.DataDir, proj.Name, threadID)
	if err := gitworktree.AddDetached(ctx, proj.Cwd, path, sha); err != nil {
		return "", err
	}
	_, _, _ = b.sessions.Patch(threadID, func(ent *sessionstore.Entry) {
		ent.Cwd = path
		if ent.MainCwd == "" {
			ent.MainCwd = proj.Cwd
		}
	})
	return path, nil
}

// ensureOptsForUnit picks managed branch prefix from session WorktreeBranch or unit id form.
func (b *Bot) ensureOptsForUnit(unitID string) gitworktree.EnsureOpts {
	if b != nil && b.sessions != nil {
		if e, ok := b.sessions.Get(unitID); ok {
			if p := gitworktree.PrefixFromBranch(e.WorktreeBranch); p != "" {
				return gitworktree.EnsureOpts{BranchPrefix: p}
			}
		}
	}
	return gitworktree.EnsureOpts{BranchPrefix: gitworktree.PrefixForUnitID(unitID)}
}

// remoteWorkPromptPrefix is the PR-mode contract (default).
func remoteWorkPromptPrefix(branch string) string {
	return remoteWorkPromptPrefixMode(branch, false, "")
}

// remoteWorkPromptContinuePR is the contract for a session that already
// tracks one open GitHub PR. Follow-ups push that PR. An explicit request
// for another pull request is allowed to open one.
func remoteWorkPromptContinuePR(branch, primary string, pr sessionstore.TrackedPR) string {
	return remoteWorkPromptContinuePRs(branch, primary, []sessionstore.TrackedPR{pr})
}

// remoteWorkPromptContinuePRs is the same contract for every open PR on the
// session. Several open PRs are normal (stacked work on one worktree).
func remoteWorkPromptContinuePRs(branch, primary string, prs []sessionstore.TrackedPR) string {
	return remoteWorkPrompt(branch, false, primary, prs)
}

// remoteWorkPromptPrefixMode builds the remote-work contract.
// direct=true enables No-PR / direct-to-primary wording when a managed branch is present.
// Without a branch, direct mode falls back to PR-mode wording (ship is skipped).
// primary is the configured project primary (empty = heuristic / main-master wording).
func remoteWorkPromptPrefixMode(branch string, direct bool, primary string) string {
	return remoteWorkPrompt(branch, direct, primary, nil)
}

func remoteWorkPrompt(branch string, direct bool, primary string, existing []sessionstore.TrackedPR) string {
	primary = strings.TrimSpace(primary)
	open := trackedPRsForPrompt(existing)
	lines := []string{
		"You are working on a shared workflow unit (Discord thread and/or web session) on a remote machine — not a local interactive session.",
	}
	useDirect := direct && branch != ""
	continuePR := !useDirect && len(open) > 0
	if branch != "" {
		lines = append(lines,
			"Isolated git worktree for this workflow unit / thread.",
			"Branch: "+branch,
			"Stay in this worktree; do not switch to the main checkout.",
		)
		if continuePR {
			lines = append(lines, continuePRIntroLines(branch, open)...)
		}
		if useDirect {
			primaryName := "the project primary"
			forbidCheckout := "main/master"
			pushDest := "main"
			if primary != "" {
				primaryName = primary
				forbidCheckout = primary
				pushDest = primary
				lines = append(lines, "Project primary branch: "+primary)
			}
			lines = append(lines,
				"Ship mode: direct-to-primary (no pull request for this project's repository).",
				"When you make code changes you MUST:",
				"1. "+scrutinizeBeforeShipStep,
				"2. Commit on this branch only (never check out or commit on "+forbidCheckout+" yourself).",
				"3. Leave the working tree clean for tracked files (commit or discard staged/unstaged changes).",
				"4. Do NOT open a pull request for this project's repository (`gh pr create` for this repo is forbidden).",
				"5. Do NOT run `git push origin HEAD:"+pushDest+"` (or any push that updates "+primaryName+"). The host bot fast-forwards "+primaryName+" after this run.",
				"6. Do NOT merge a GitHub PR.",
				"If origin/"+pushDest+" has moved, or the user asks to ship / push / land this on "+primaryName+": fetch and merge origin/"+pushDest+" into THIS branch, resolve conflicts, leave the tree clean. That is how the work lands — do not refuse the request, and do not push "+primaryName+" yourself.",
				"After a successful run the bot will fast-forward integrate this branch onto "+primaryName+" and push.",
				"Summarize your commits in the final reply (no PR URL required for this ship).",
				"If the task legitimately touches another repository, you may open a PR there; still do not open a PR for this project repo.",
			)
		} else if continuePR {
			lines = append(lines, continuePRChangeLines(branch, primary, open, true)...)
		} else {
			prCreate := "4. Open a pull request with `gh pr create` (or push to update an existing PR for this branch)."
			if primary != "" {
				prCreate = "4. Open a pull request with `gh pr create --base " + primary + "` (or push to update an existing PR for this branch)."
			}
			lines = append(lines,
				"When you make code changes you MUST:",
				"1. "+scrutinizeBeforeShipStep,
				"2. Commit on this branch only (never commit to main/master).",
				"3. Push the branch to the remote (`git push -u origin HEAD`).",
				prCreate,
			)
		}
		lines = append(lines, artifactPromptLines(true)...)
	} else if continuePR {
		lines = append(lines, continuePRIntroLines("", open)...)
		lines = append(lines, continuePRChangeLines("", primary, open, false)...)
		lines = append(lines, artifactPromptLines(false)...)
	} else {
		lines = append(lines,
			"When you make code changes in a git repository you MUST:",
			"1. "+scrutinizeBeforeShipStep,
			"2. Create or use a feature branch (never commit directly to main/master).",
			"3. Commit on that branch.",
			"4. Push the branch and open a pull request with `gh pr create` (or update an existing PR).",
			"If this is not a git repository, skip PR steps and say so.",
		)
		lines = append(lines, artifactPromptLines(false)...)
	}
	// Full pre-ship review contract (skill load + procedure + required reply marker).
	lines = append(lines, scrutinizeBeforeShipContract()...)
	lines = append(lines, noNumbersInTitles)
	if useDirect {
		lines = append(lines,
			"Do not leave work as uncommitted tracked changes.",
			"",
		)
	} else {
		lines = append(lines,
			"Do not leave work as local-only commits. Do not merge the PR.",
			"Include the PR URL in your final reply.",
			"",
		)
	}
	lines = append(lines, sessionLifecycleMarkerContract()...)
	lines = append(lines,
		"Filesystem scope (macOS privacy): stay inside this unit's cwd/worktree and the project repo.",
		"Do NOT scan or search the user's home directory or protected folders — no find/ls/rg/glob over",
		"~, $HOME, ~/Documents, ~/Desktop, ~/Downloads, ~/Music, ~/Pictures, ~/Library, or similar.",
		"Do not walk the whole home tree looking for docs or configs. If something is not under the",
		"worktree/project, ask the user for a path or URL instead of searching outside.",
		"",
	)
	return strings.Join(lines, "\n")
}

// trackedPRsForPrompt drops entries that do not identify a pull request.
func trackedPRsForPrompt(prs []sessionstore.TrackedPR) []sessionstore.TrackedPR {
	if len(prs) == 0 {
		return nil
	}
	out := make([]sessionstore.TrackedPR, 0, len(prs))
	for _, pr := range prs {
		if pr.Number > 0 || strings.TrimSpace(pr.URL) != "" {
			out = append(out, pr)
		}
	}
	return out
}

// promptRef is a branch name safe to embed in a prompt command.
// Anything with shell or quoting metacharacters is dropped so the model
// cannot be handed a `--base` value that is not a branch.
func promptRef(ref string) string {
	ref = strings.TrimSpace(ref)
	if ref == "" || strings.HasPrefix(ref, "-") || strings.ContainsAny(ref, " \t\r\n`\"'$\\;&|<>(){}") {
		return ""
	}
	return ref
}

func continuePRIntroLines(worktreeBranch string, open []sessionstore.TrackedPR) []string {
	if len(open) == 1 {
		return continueOnePRIntro(worktreeBranch, open[0])
	}
	lines := []string{"This session tracks these open pull requests:"}
	for _, pr := range open {
		sel := existingPRPromptLabel(pr)
		if sel == "" {
			continue
		}
		line := "- " + sel
		if head := promptRef(pr.HeadRef); head != "" {
			line += " on branch " + head
		}
		lines = append(lines, line)
	}
	lines = append(lines, "A follow-up updates the pull request it belongs to. Open another pull request only when the user asks for a new, separate, or stacked one.")
	return lines
}

func continueOnePRIntro(worktreeBranch string, pr sessionstore.TrackedPR) []string {
	var lines []string
	if sel := existingPRPromptLabel(pr); sel != "" {
		lines = append(lines, "This session tracks open pull request "+sel+".")
	}
	head := promptRef(pr.HeadRef)
	wt := promptRef(worktreeBranch)
	switch {
	case head != "" && wt != "" && head != wt:
		lines = append(lines, "Its head branch is "+head+", not this worktree's "+wt+". Follow-ups to it commit on "+head+".")
	case head != "":
		lines = append(lines, "Its head branch is "+head+".")
	}
	lines = append(lines, "A follow-up updates that pull request. Open another pull request only when the user asks for a new, separate, or stacked one.")
	return lines
}

func continuePRChangeLines(worktreeBranch, primary string, open []sessionstore.TrackedPR, inWorktree bool) []string {
	header := "When you make code changes you MUST:"
	if !inWorktree {
		header = "When you make code changes in a git repository you MUST:"
	}
	lines := []string{
		header,
		"1. " + scrutinizeBeforeShipStep,
		"2. Use one of the two paths below (never commit to main/master). A follow-up uses the first. A request for a new, separate, or stacked pull request uses the second, and that request wins.",
		continuePRFollowUpLine(worktreeBranch, open),
		anotherPRPromptLine(primary, open),
	}
	if !inWorktree {
		lines = append(lines, "If this is not a git repository, skip PR steps and say so.")
	}
	return lines
}

func continuePRFollowUpLine(worktreeBranch string, open []sessionstore.TrackedPR) string {
	if len(open) != 1 {
		return "Follow-up path: commit on the head branch of the pull request this change belongs to and push that branch (`git push -u origin HEAD`). That updates it. Do not run `gh pr create` for the same change."
	}
	head := promptRef(open[0].HeadRef)
	if head == "" {
		head = promptRef(worktreeBranch)
	}
	if head == "" {
		return "Follow-up path: commit on the open pull request's branch and push that branch (`git push -u origin HEAD`). That updates it. Do not run `gh pr create` for the same change."
	}
	return "Follow-up path: commit on " + head + " and push that branch (`git push -u origin HEAD`). That updates it. Do not run `gh pr create` for the same change."
}

func anotherPRPromptLine(primary string, open []sessionstore.TrackedPR) string {
	var b strings.Builder
	b.WriteString("New pull request path: when the user asks for a new, separate, or stacked pull request, that request wins. Create a new branch, commit only that change, push, and open it with `gh pr create`.")
	if len(open) == 1 {
		if head := promptRef(open[0].HeadRef); head != "" {
			b.WriteString(" To stack on the open pull request, pass `--base " + head + "`.")
		} else {
			b.WriteString(" To stack on the open pull request, pass `--base` as its head branch.")
		}
	} else {
		b.WriteString(" To stack on one of them, pass `--base` as that pull request's head branch.")
	}
	if p := promptRef(primary); p != "" {
		b.WriteString(" A pull request that is not stacked on an open one uses `--base " + p + "`.")
	}
	b.WriteString(" Do not refuse because this session already has a pull request. Do not put that change on an existing pull request, and do not rewrite or force-push its branch.")
	return b.String()
}

// assembleRunPrompt prepends the policy prefix. When the user prompt starts with
// grok's `/goal` slash command (optionally after the crash-resume note), that
// line stays first so grok handle_prompt intercepts GoalSet; the prefix is
// folded into the objective.
func assembleRunPrompt(prefix, user string) string {
	if line, rest, ok := splitGoalSlash(user); ok {
		var b strings.Builder
		b.WriteString(line)
		b.WriteString("\n\n")
		if p := strings.TrimSpace(prefix); p != "" {
			b.WriteString(p)
			if !strings.HasSuffix(p, "\n") {
				b.WriteByte('\n')
			}
			b.WriteByte('\n')
		}
		b.WriteString(rest)
		return b.String()
	}
	return prefix + user
}

func splitGoalSlash(user string) (line, rest string, ok bool) {
	s := user
	note := ""
	if after, cut := strings.CutPrefix(s, interruptionPromptNote); cut {
		note = strings.TrimSpace(interruptionPromptNote)
		s = after
	}
	s = strings.TrimLeft(s, " \t\r\n")
	if !goalSlashPrefix(s) {
		return "", "", false
	}
	first, after, cut := strings.Cut(s, "\n")
	line = strings.TrimSpace(first)
	if cut {
		rest = strings.TrimSpace(after)
	}
	if note != "" {
		if rest != "" {
			rest = note + "\n\n" + rest
		} else {
			rest = note
		}
	}
	return line, rest, true
}

func goalSlashPrefix(s string) bool {
	if !strings.HasPrefix(s, "/goal") {
		return false
	}
	if len(s) == 5 {
		return true
	}
	switch s[5] {
	case ' ', '\t', '\n', '\r':
		return true
	default:
		return false
	}
}

// scrutinizeBeforeShipStep is the one-line MUST step injected into the numbered
// ship checklist. Kept short so the numbered list stays scannable; the full
// procedure lives in scrutinizeBeforeShipContract.
const scrutinizeBeforeShipStep = "Run a full pre-ship scrutinize pass (load the `scrutinize` skill when available) on your complete change; fix blockers/majors before commit/push/PR. Never skip this."

// scrutinizeBeforeShipContract is the hard pre-ship review block for every
// shipping remote-work run (PR mode and direct-to-primary). Soft prose in
// project AGENTS.md / CLAUDE.md is not enough — agents skip optional "when done" steps.
// Prefer the coding CLI's `scrutinize` skill when discoverable (this repo vendors
// it under .grok/skills/scrutinize/; hosts may also install ~/.grok or ~/.claude
// user skills so other project worktrees see it). The contract below still
// carries a full procedure fallback when the skill file is missing.
func scrutinizeBeforeShipContract() []string {
	return []string{
		"",
		"Pre-ship review (MANDATORY when you changed code — do not skip to save turns):",
		"- Load and follow the `scrutinize` skill (`/scrutinize`). If the skill is listed, read its SKILL.md and run its full workflow.",
		"- If the skill is unavailable, still perform the same procedure: (1) intent — state the goal and whether a simpler approach exists; (2) trace — walk end-to-end code paths for each claimed behavior, not only the diff; (3) verify — claims, edge cases, tests; (4) report findings with evidence.",
		"- Review the complete change vs the project primary tip (all commits / working tree for this unit), not a one-line summary.",
		"- Fix any blocker or major findings before commit, push, or opening/updating a PR.",
		"- Only treat the task as ready to ship when the verdict is ship (or after you fixed to reach ship).",
		"- In your final reply include exactly one line: SCRUTINIZE_VERDICT: ship|fix-then-ship|rework|reject — plus 2–5 lines of evidence (what you traced / top findings). A bare LGTM does not count.",
		"",
	}
}

// checkMessageAccess resolves the channel's project and checks membership.
//
// project is returned even when access is refused (empty only when the channel
// maps to nothing), so the deny path can name it in the audit trail without
// asking Discord for the parent channel a second time.
func (b *Bot) checkMessageAccess(s *discordgo.Session, m *discordgo.MessageCreate) (allowed bool, project, denyMsg string) {
	if m == nil || m.Author == nil {
		return false, "", "You're not allowed to use Grok."
	}
	parent := parentChannelID(s, m.ChannelID)
	project, ok := b.cfg.ChannelProject(parent)
	if !ok || project == "" {
		return false, "", "This channel is not mapped to a project."
	}
	if !b.cfg.ProjectHasAllowlist(project) {
		return false, project, fmt.Sprintf(
			"Project **%s** has no members configured. An admin must add members in the web config.",
			project,
		)
	}
	if b.isAllowedUser(b.authorActorID(m), project) {
		return true, project, ""
	}
	return false, project, fmt.Sprintf("You're not allowed to use Grok on project **%s**.", project)
}

type projectRef struct {
	Name string
	Cwd  string
}

func (b *Bot) resolveProject(channelID string) (projectRef, error) {
	mapped, ok := b.cfg.ChannelProject(channelID)
	if !ok {
		return projectRef{}, fmt.Errorf("this channel is not mapped to a project (admin: set `channels.%s` in config)", channelID)
	}
	cwd, ok := b.cfg.ProjectPath(mapped)
	if !ok || cwd == "" {
		return projectRef{}, fmt.Errorf("channel maps to project `%s`, but that project is missing from config.projects", mapped)
	}
	return projectRef{Name: mapped, Cwd: cwd}, nil
}

func (b *Bot) channelProjectHelp(channelID string) string {
	proj, err := b.resolveProject(channelID)
	if err != nil {
		return err.Error()
	}
	return fmt.Sprintf("This channel → **%s**", proj.Name)
}

func parentChannelID(s *discordgo.Session, channelID string) string {
	if !isThread(s, channelID) {
		return channelID
	}
	ch, err := s.Channel(channelID)
	if err == nil && ch.ParentID != "" {
		return ch.ParentID
	}
	return channelID
}

// handleTask runs a Discord-originated task. Audited as auditOriginDiscord.
func (b *Bot) handleTask(s *discordgo.Session, m *discordgo.MessageCreate, parsed Parsed) {
	b.handleTaskOrigin(s, m, parsed, auditOriginDiscord, nil)
}

// handleTaskOrigin is handleTask with the audit provenance of whatever dispatched
// it. Every Discord run funnels through here, so this — not the call sites — is
// where session.start is recorded: the capability gate below is the *only* gate on
// a Discord run, so a caller that audits before calling asserts a run that the
// gate may still refuse. origin/detail describe the affordance; the outcome is read
// off the gate and the enqueue.
func (b *Bot) handleTaskOrigin(
	s *discordgo.Session, m *discordgo.MessageCreate, parsed Parsed, origin string, detail map[string]any,
) {
	defer func() {
		if r := recover(); r != nil {
			log.Printf("error: panic in handleTask msg=%s: %v", m.ID, r)
		}
	}()

	parentID := parentChannelID(s, m.ChannelID)
	log.Printf("task: msg=%s channel=%s parent=%s prompt=%q",
		m.ID, m.ChannelID, parentID, truncate(parsed.Prompt, 300))

	proj, err := b.resolveProject(parentID)
	if err != nil {
		log.Printf("error: resolve project parent=%s: %v", parentID, err)
		if _, sendErr := discordReply(s, m.ChannelID, err.Error(), ref(m)); sendErr != nil {
			log.Printf("error: reply resolve-project: %v", sendErr)
		}
		return
	}
	log.Printf("task: project=%s cwd=%s", proj.Name, proj.Cwd)

	// Before the thread is opened: a run that cannot start must not leave one.
	if err := b.requireCanRun(m.ChannelID, proj.Name); err != nil {
		d := map[string]any{"origin": origin, "kind": taskAuditKind(parsed.Kind)}
		maps.Copy(d, detail)
		b.auditCmd(audit.ActionSessionStart, b.actorFromUser(m.Author), m.ChannelID, proj.Name, err, d)
		if _, sendErr := discordReply(s, m.ChannelID, "Could not start: "+err.Error()+".", ref(m)); sendErr != nil {
			log.Printf("error: reply no-task-model: %v", sendErr)
		}
		return
	}

	titlePrompt := parsed.Prompt
	if titlePrompt == "" || titlePrompt == "Please review the attached files." || titlePrompt == "Please review the referenced message." {
		switch {
		case len(m.Attachments) > 0:
			titlePrompt = "attachments: " + m.Attachments[0].Filename
		case m.ReferencedMessage != nil && len(m.ReferencedMessage.Attachments) > 0:
			titlePrompt = "attachments: " + m.ReferencedMessage.Attachments[0].Filename
		case m.ReferencedMessage != nil:
			if t := messagePromptText(m.ReferencedMessage); t != "" {
				titlePrompt = t
			}
		}
	}
	// Local title first so we can open the thread + early-ack without waiting on Grok.
	username := ""
	if m.Author != nil {
		username = m.Author.Username
	}
	title := threadNameFromPrompt(titlePrompt, username)
	needTitle := !isThread(s, m.ChannelID) || shouldRetitleThread(s, m.ChannelID)
	// Prefix Discord thread title with bound/parsed issue numbers (#42 …).
	titleIssues := sessionstore.ParseIssueRefs(titlePrompt)
	if e, ok := b.sessions.Get(m.ChannelID); ok && e.HasIssues() {
		titleIssues = append(titleIssues, e.Issues...)
	}
	title = prefixThreadTitleWithIssues(title, titleIssues)

	threadID, err := b.ensureThread(s, m, title)
	if err != nil {
		log.Printf("error: ensure thread: %v", err)
		if _, sendErr := discordReply(s, m.ChannelID, "Could not open thread: "+err.Error(), ref(m)); sendErr != nil {
			log.Printf("error: reply ensure-thread: %v", sendErr)
		}
		return
	}
	log.Printf("task: thread=%s title=%q", threadID, title)

	// Non-blocking title improve: rename the thread later if Grok returns a better name.
	if needTitle && b.cfg.SummarizeTitleEnabled() {
		go b.improveThreadTitle(s, proj.Name, threadID, titlePrompt, username, proj.Cwd, titleIssues)
	}

	// Early ack so the user sees activity before materialize / worktree / Grok.
	statusMsgID := ""
	if status, ackErr := discordSendComponents(s, threadID,
		startingStatus(proj.Name),
		actionBarRunning(threadID, b.sessionWebURL(threadID)),
	); ackErr != nil {
		log.Printf("warn: early ack thread=%s: %v", threadID, ackErr)
		// REST failure can mean a half-dead gateway session; poke the watchdog path.
		b.maybeForceReconnectOnDiscordErr(ackErr)
	} else {
		statusMsgID = status.ID
		log.Printf("task: early-ack status=%s thread=%s", statusMsgID, threadID)
	}
	_ = s.ChannelTyping(threadID)

	// Phase A: materialize attachments / referenced prompt outside st.mu (K11).
	taskID := runjournal.NewTaskID()
	var related *discordgo.Message
	if hasMessageReference(m) {
		refMsg, refErr := resolveReferencedMessage(s, m)
		if refErr != nil {
			log.Printf("warn: referenced message (materialize): %v", refErr)
		} else {
			related = refMsg
		}
	}
	matCtx, matCancel := context.WithTimeout(context.Background(), 2*time.Minute)
	paths, refPrompt, _, matErr := b.materializeTaskFiles(matCtx, threadID, taskID, m, nil, related)
	matCancel()
	if matErr != nil {
		log.Printf("error: materialize thread=%s: %v", threadID, matErr)
		msg := "Could not save attachments for this task: " + matErr.Error()
		b.postOrEditThreadStatus(s, threadID, statusMsgID, msg, actionBarDone(threadID, b.sessionWebURL(threadID)))
		return
	}

	// Start commands: ensure prompt body is the task text.
	if parsed.Kind == KindStartInvestigate || parsed.Kind == KindStartFix || parsed.Kind == KindStartExplain || parsed.Kind == KindStartPlan || parsed.Kind == KindStartOperate {
		if strings.TrimSpace(parsed.Prompt) == "" {
			parsed.Prompt = "Investigate the codebase for the issue described in this thread."
			if parsed.Kind == KindStartFix {
				parsed.Prompt = "Continue the task for this thread."
			}
			if parsed.Kind == KindStartPlan {
				parsed.Prompt = "Plan the work described in this thread."
			}
			if parsed.Kind == KindStartOperate {
				parsed.Prompt = "Run the operation described in this thread. Do not edit code."
			}
		}
	}
	// Closed case: reject freeform runs until /reopen
	if e, ok := b.sessions.Get(threadID); ok && e.IsCaseClosed() {
		b.postOrEditThreadStatus(s, threadID, statusMsgID,
			"This case is **closed**. Use `@Grok /reopen` (or `/reopen fixing`) to resume, or open a new case.",
			actionBarDone(threadID, b.sessionWebURL(threadID)))
		if b.runs != nil {
			b.runs.RemoveTaskFiles(threadID, taskID)
		}
		return
	}
	item := taskItem{
		s: s, m: m, parsed: parsed, proj: proj, threadID: threadID,
		actor:            b.actorFromUser(m.Author),
		source:           SourceDiscord,
		origin:           SourceDiscord,
		taskID:           taskID,
		attempt:          1,
		attachmentPaths:  paths,
		referencedPrompt: refPrompt,
		triggerMsgID:     m.ID,
		statusMsgID:      statusMsgID,
	}
	if m.Author != nil {
		item.createdBy = item.actor.ID
		item.createdByName = m.Author.String()
		item.authorID = item.actor.ID
		item.authorName = m.Author.String()
	}
	// startDetail is the session.start detail for this dispatch: what was asked
	// for, by which affordance. Prompt text is never included — a task can carry a
	// customer's words.
	startDetail := func(extra map[string]any) map[string]any {
		d := map[string]any{"origin": origin, "kind": taskAuditKind(parsed.Kind)}
		for k, v := range detail {
			d[k] = v
		}
		for k, v := range extra {
			d[k] = v
		}
		return d
	}

	// Capability gate (PR6): investigators may investigate freeform; Fix & ship needs CanShip.
	if b.cfg != nil {
		caps := b.cfg.ResolveCapabilities(proj.Name, item.actor.ID)
		deny := func(msg string) {
			// Every refusal below funnels through here, so one call covers them all.
			b.auditCmd(audit.ActionSessionStart, item.actor, threadID, proj.Name, errAuditDeniedCapability,
				startDetail(nil))
			b.postOrEditThreadStatus(s, threadID, statusMsgID, msg, actionBarDone(threadID, b.sessionWebURL(threadID)))
			if b.runs != nil {
				b.runs.RemoveTaskFiles(threadID, taskID)
			}
		}
		switch parsed.Kind {
		case KindStartInvestigate, KindStartExplain:
			// Allow when allowlisted; investigate/explain never ship.
		case KindStartPlan:
			if !caps.CanShip() {
				deny("You're not allowed to start plan tasks on this project (need startSessions and githubWrites).")
				return
			}
			if err := b.refuseShipOnOperateSession(threadID); err != nil {
				b.auditCmd(audit.ActionSessionStart, item.actor, threadID, proj.Name, err,
					startDetail(nil))
				b.postOrEditThreadStatus(s, threadID, statusMsgID, err.Error(), actionBarDone(threadID, b.sessionWebURL(threadID)))
				if b.runs != nil {
					b.runs.RemoveTaskFiles(threadID, taskID)
				}
				return
			}
			if err := b.refusePlanOnExistingMode(threadID); err != nil {
				b.auditCmd(audit.ActionSessionStart, item.actor, threadID, proj.Name, err,
					startDetail(nil))
				b.postOrEditThreadStatus(s, threadID, statusMsgID, err.Error(), actionBarDone(threadID, b.sessionWebURL(threadID)))
				if b.runs != nil {
					b.runs.RemoveTaskFiles(threadID, taskID)
				}
				return
			}
		case KindStartOperate:
			if !caps.CanShip() {
				deny("You're not allowed to start operate tasks on this project (need startSessions and githubWrites).")
				return
			}
			if err := b.refuseOperateOnExistingMode(threadID); err != nil {
				b.auditCmd(audit.ActionSessionStart, item.actor, threadID, proj.Name, err,
					startDetail(nil))
				b.postOrEditThreadStatus(s, threadID, statusMsgID, err.Error(), actionBarDone(threadID, b.sessionWebURL(threadID)))
				if b.runs != nil {
					b.runs.RemoveTaskFiles(threadID, taskID)
				}
				return
			}
		case KindStartFix:
			if err := b.refuseShipOnOperateSession(threadID); err != nil {
				b.auditCmd(audit.ActionSessionStart, item.actor, threadID, proj.Name, err,
					startDetail(nil))
				b.postOrEditThreadStatus(s, threadID, statusMsgID, err.Error(), actionBarDone(threadID, b.sessionWebURL(threadID)))
				if b.runs != nil {
					b.runs.RemoveTaskFiles(threadID, taskID)
				}
				return
			}
			// Mode=case: /start fix is escalate (FileEscalation or builder-class).
			// Non-case: hard-require CanShip — no silent coerce to investigate.
			isCase := false
			if e, ok := b.sessions.Get(threadID); ok && e.IsCase() {
				isCase = true
			}
			if isCase {
				if !canEscalateCase(caps) {
					deny("You're not allowed to escalate cases (need fileEscalation or builder caps).")
					return
				}
			} else if !caps.CanShip() {
				deny("You're not allowed to start fix tasks on this project (need startSessions and githubWrites).")
				return
			}
		default:
			// Freeform: need some useful cap; missing ship still allowed (coerce later).
			if !caps.StartSessions && !caps.Investigate && !caps.GithubWrites {
				deny("You're not allowed to start tasks on this project (no capabilities).")
				return
			}
		}
	}
	b.snapshotPolicyOntoItem(&item, proj.Name)
	ctx, cancel := context.WithCancel(context.Background())
	job := &runJob{cancel: cancel, start: time.Now(), project: proj.Name}
	claimed, queuePos, qerr := b.claimOrEnqueue(threadID, job, item)
	// One row per dispatch, written where the outcome is known: a queue failure
	// started nothing and must not read as a run.
	b.auditCmd(audit.ActionSessionStart, item.actor, threadID, proj.Name, qerr,
		startDetail(map[string]any{"queuePos": queuePos, "queued": qerr == nil && !claimed}))
	if qerr != nil {
		cancel()
		if b.runs != nil {
			b.runs.RemoveTaskFiles(threadID, taskID)
		}
		var msg string
		switch {
		case qerr == ErrNotReady:
			log.Printf("task: not ready thread=%s", threadID)
			msg = "Bot is starting up; try again in a moment."
		case qerr == errQueueFull:
			log.Printf("task: queue full thread=%s", threadID)
			msg = fmt.Sprintf(
				"Follow-up queue is full (max %d). Wait for a run to finish, or `@Grok /cancel`.", maxFollowupQueue,
			)
		default:
			log.Printf("task: claim failed thread=%s: %v", threadID, qerr)
			msg = "Could not queue task (durable state failed). Try again."
		}
		b.postOrEditThreadStatus(s, threadID, statusMsgID, msg, actionBarDone(threadID, b.sessionWebURL(threadID)))
		return
	}
	if !claimed {
		cancel()
		log.Printf("task: queued pos=%d thread=%s msg=%s", queuePos, threadID, m.ID)
		b.postOrEditThreadStatus(s, threadID, statusMsgID, fmt.Sprintf(
			"Queued (#%d). Will run after the current task finishes.", queuePos,
		), actionBarDone(threadID, b.sessionWebURL(threadID)))
		return
	}

	// Persist early status id so resume / progress can find it.
	if statusMsgID != "" {
		b.patchJournal(threadID, func(j *runjournal.Journal) {
			if j.Active != nil {
				j.Active.StatusMsgID = statusMsgID
			}
		})
	}

	b.drainWG.Add(1)
	b.drainTaskQueue(ctx, cancel, item, job)
}

// summarizeTitleOnce is the shared tools-off title call used by Discord thread
// rename and web-start Goal improve. Returns ("", false) when skipped or failed.
func (b *Bot) summarizeTitleOnce(project, threadID, titlePrompt, cwd string) (string, bool) {
	if b == nil || b.cfg == nil || strings.TrimSpace(threadID) == "" {
		return "", false
	}
	if b.stopping.Load() {
		return "", false
	}
	timeout := time.Duration(b.cfg.SummarizeTimeoutMs) * time.Millisecond
	if timeout <= 0 {
		timeout = 45 * time.Second
	}
	ctx := b.bgContext()
	var title string
	err := b.TryModels(ctx, project, b.threadSummarizeCLI(threadID), true, func(cli config.AgentCLI) (err error) {
		log.Printf("task: summarize agent=%s model=%q thread=%s", cli.Agent, cli.Model, threadID)
		title, err = grokrun.SummarizeTitle(ctx, b.OneOffCLI(project, cli, "Session titles"), titlePrompt, cwd, timeout)
		return err
	})
	if err != nil || b.stopping.Load() {
		return "", false
	}
	return title, true
}

// improveThreadTitle runs SummarizeTitle off the critical path and renames the thread if useful.
func (b *Bot) improveThreadTitle(s *discordgo.Session, project, threadID, titlePrompt, username, cwd string, issues []sessionstore.TrackedIssue) {
	if b == nil || s == nil || threadID == "" || b.cfg == nil {
		return
	}
	log.Printf("task: summarizing title async thread=%s…", threadID)
	t, ok := b.summarizeTitleOnce(project, threadID, titlePrompt, cwd)
	if !ok {
		log.Printf("task: async summarize failed thread=%s (keeping local title)", threadID)
		return
	}
	name := prefixThreadTitleWithIssues(threadNameFromPrompt(t, username), issues)
	if name == "" {
		return
	}
	if _, err := s.ChannelEdit(threadID, &discordgo.ChannelEdit{Name: name}); err != nil {
		log.Printf("warn: async retitle thread=%s: %v", threadID, err)
		return
	}
	log.Printf("task: async retitle thread=%s → %q", threadID, name)
}

// startingStatus is the early-ack line before worktree / Grok exec.
func startingStatus(project string) string {
	return fmt.Sprintf("Starting · **%s**…", project)
}

// postOrEditThreadStatus edits an existing status message when possible; otherwise sends a new one.
// Returns the status message id (may be empty on total failure).
func (b *Bot) postOrEditThreadStatus(s *discordgo.Session, threadID, msgID, content string, components []discordgo.MessageComponent) string {
	if s == nil || threadID == "" {
		return msgID
	}
	if msgID != "" {
		if err := discordEditComponents(s, threadID, msgID, content, components, true); err == nil {
			return msgID
		} else {
			log.Printf("warn: status edit thread=%s msg=%s: %v", threadID, msgID, err)
			b.maybeForceReconnectOnDiscordErr(err)
		}
	}
	msg, err := discordSendComponents(s, threadID, content, components)
	if err != nil {
		log.Printf("warn: status send thread=%s: %v", threadID, err)
		b.maybeForceReconnectOnDiscordErr(err)
		return msgID
	}
	return msg.ID
}

// executeTask runs one task and reports how it ended. A task that could not start
// counts as an error.
func (b *Bot) executeTask(ctx context.Context, item taskItem, job *runJob) runOutcome {
	s, m, parsed, proj, threadID := item.s, item.m, item.parsed, item.proj, item.threadID
	actor := item.actor
	if actor.ID == "" && m != nil && m.Author != nil {
		actor = b.actorFromUser(m.Author)
	}
	// Prefer live gateway session when item.s is nil (web path).
	if s == nil {
		s = b.Discord()
	}
	// Discord presentation available: a live gateway AND a thread to render into.
	// The unit check is not redundant — without it a web-native run with the
	// gateway up would try to post its status card to a synthetic unit id, log a
	// 4xx, and only then degrade. Degradation is a decision here, not a rejection
	// from the Discord API.
	present := s != nil && b.hasDiscordSurface(threadID)

	proj = b.sessionProject(threadID, proj)
	if parsed.Kind == KindShip {
		return b.executeShip(ctx, s, present, item, proj, actor)
	}

	// Bind owner before the run so /cancel is gated for multi-person threads
	// even on the first task (session used to be written only after grok exits).
	b.bindThreadOwnerActor(threadID, proj.Name, actor)
	// Stamp sticky ShipMode from project config on first run (thread-sticky thereafter).
	shipMode := b.ensureShipMode(threadID, proj.Name)
	b.refreshProjectAgentModel(threadID)
	// Every start path checks this before it creates anything. It is checked again
	// here for work that waited in the queue while config changed.
	err := b.requireCanRun(threadID, proj.Name)
	if err == nil && b.isProjectAgentUnit(threadID) {
		// What this turn runs on: the move to the configured model can fail.
		err = b.chatAllowedOn(b.threadCLI(threadID).Agent, proj.Name, actor.ID)
	}
	if err == nil && b.AutoPending(threadID) {
		b.publishRunActivity(threadID, autoActivity, "")
		if present {
			item.statusMsgID = b.postOrEditThreadStatus(s, threadID, item.statusMsgID, "Choosing a model…", actionBarRunning(threadID, b.sessionWebURL(threadID)))
		}
		err = b.chooseAutoModel(ctx, proj.Name, item)
	}
	if err != nil {
		log.Printf("error: start thread=%s: %v", threadID, err)
		pol := b.resolveRunPolicy(threadID, proj.Name, item, shipMode, actor, b.threadCLI(threadID).Agent)
		b.recordFailedStart(ctx, item, actor, pol, err.Error(), time.Since(job.start))
		if IsSpendLimit(err) {
			b.auditSpendRefusal(threadID, proj.Name, actor, err)
		}
		outcome, status := outcomeError, "Could not start: "+err.Error()+"."
		if ctx.Err() != nil {
			outcome, status = outcomeCancelled, "Stopped before it started."
		}
		if present {
			b.postOrEditThreadStatus(s, threadID, item.statusMsgID, status, actionBarDone(threadID, b.sessionWebURL(threadID)))
		}
		return outcome
	}
	// Resolve the agent once, before anything derived from it. Two things depend on
	// getting this before the run rather than after: investigate tool names are
	// agent-specific vocabulary, and the stamp is what makes the choice survive a
	// restart — a crash mid-first-run used to leave the thread unstamped, so the
	// re-drive resolved the config default and could re-pin a /claude thread to grok.
	agentCLI := b.threadCLI(threadID)
	b.ensureSessionCLI(threadID, agentCLI)
	b.adoptDeepReview(item)
	// Resolve run policy (bot-enforced gates). Prefer snapshot from enqueue (K19).
	pol := b.resolveRunPolicy(threadID, proj.Name, item, shipMode, actor, agentCLI.Agent)
	// Live closed-case check: queue drain after /close and web StartTask (not enqueue-only).
	caseClosed := false
	if b.sessions != nil {
		if e, ok := b.sessions.Get(threadID); ok && e.IsCaseClosed() {
			caseClosed = true
			pol = BuildRunPolicy(PolicyInput{
				SessionMode: ModeCase, SessionPhase: sessionstore.PhaseClosed,
				Caps: config.Capabilities{}, ShipMode: shipMode,
				Agent: agentCLI.Agent,
			})
		}
	}
	if caseClosed || pol.PrefixKind == "none" {
		msg := "This case is **closed**. Use `@Grok /reopen` first."
		if present && item.statusMsgID != "" {
			b.postOrEditThreadStatus(s, threadID, item.statusMsgID, msg, actionBarDone(threadID, b.sessionWebURL(threadID)))
		} else if present && s != nil {
			sendChunks(s, threadID, msg)
		}
		log.Printf("task: skip closed case thread=%s", threadID)
		b.recordFailedStart(ctx, item, actor, pol, "the case is closed: reopen it first", time.Since(job.start))
		return outcomeError
	}
	if needsRepoTools(agentCLI.Agent, pol) && !b.cfg.AgentMCPEnabled() {
		msg := agentCLI.Agent.Label() + " cannot find files in this kind of run while agentMCP is off on this server: choose another model"
		if present {
			b.postOrEditThreadStatus(s, threadID, item.statusMsgID, "Could not start: "+msg+".", actionBarDone(threadID, b.sessionWebURL(threadID)))
		}
		b.recordFailedStart(ctx, item, actor, pol, msg, time.Since(job.start))
		return outcomeError
	}
	// A project-agent chat dispatches work and ships nothing itself, so the
	// steps below that bind issues, read markers, and collect output skip it.
	chat := pol.PrefixKind == "chat"
	// Stamp session Mode from policy when empty or investigate/start set it.
	b.ensureSessionMode(threadID, pol.Mode)
	// open → in_progress on first real work (manual labels stay sticky).
	// Direct-mode sessions also revive done/abandoned after a prior ship.
	b.applyAutoLabelOnRunStart(threadID, proj.Name, actor)

	lane := phaseLaneFor(pol.PrefixKind, pol.AllowDirectShip)
	thoughts := newThoughtTracker(lane)
	var statusID string
	if present {
		workHeader := workingStatus(proj.Name, 0, "", formatPhaseChips(lane.labels, nil, -1))
		// Prefer upgrading the early-ack message so the thread stays one status card.
		if item.statusMsgID != "" {
			if err := discordEditComponents(s, threadID, item.statusMsgID, workHeader, actionBarRunning(threadID, b.sessionWebURL(threadID)), true); err != nil {
				log.Printf("warn: status upgrade thread=%s msg=%s: %v", threadID, item.statusMsgID, err)
				b.maybeForceReconnectOnDiscordErr(err)
			} else {
				statusID = item.statusMsgID
			}
		}
		if statusID == "" {
			status, err := discordSendComponents(s, threadID, workHeader, actionBarRunning(threadID, b.sessionWebURL(threadID)))
			if err != nil {
				log.Printf("error: status message thread=%s: %v", threadID, err)
				b.maybeForceReconnectOnDiscordErr(err)
				// Soft-degrade: continue without live Discord status (still run Grok).
				present = false
			} else {
				statusID = status.ID
			}
		}
		if statusID != "" {
			b.patchJournal(threadID, func(j *runjournal.Journal) {
				if j.Active != nil {
					j.Active.StatusMsgID = statusID
				}
			})
		}
	}

	var streamer *streamPoster
	if present {
		streamer = newStreamPoster(s, threadID)
	} else {
		streamer = newStreamPosterWith(noopMessenger{}, threadID)
	}
	// Seed web session-detail "current turn" before the first delta.
	// Nobody wrote the prompt of a report turn, so it is not shown as a message.
	if parsed.Kind != KindAgentReport {
		b.publishRunPrompt(threadID, b.userFacingPrompt(threadID, parsed.Prompt))
	}

	stopProgress := make(chan struct{})
	var progressWG sync.WaitGroup
	progressWG.Add(1)
	go func() {
		defer progressWG.Done()
		b.progressLoop(s, threadID, statusID, proj.Name, job, thoughts, stopProgress)
	}()
	defer b.clearRunActivity(threadID)

	runCwd, wtBranch, wtErr := b.resolveRunCwd(ctx, proj, threadID)
	inFolder := !chat && b.startsInFolder(proj)
	shipsRepos := pol.PrefixKind == "remote" && (pol.AllowPR || pol.AllowDirectShip)
	if e, ok := b.sessions.Get(threadID); ok && e.IsPRReview() {
		shipsRepos = false
	}
	canOpen := shipsRepos && b.agent != nil && b.cfg.AgentMCPEnabled() && len(b.projectRepoDirs(proj.Name)) > 1
	if wtErr == nil && shipsRepos {
		wtErr = b.restoreSessionRepos(ctx, threadID, proj.Name, inFolder && !canOpen)
	}
	if wtErr != nil {
		streamer.Stop()
		close(stopProgress)
		progressWG.Wait()
		log.Printf("error: worktree thread=%s: %v", threadID, wtErr)
		b.recordFailedStart(ctx, item, actor, pol, wtErr.Error(), time.Since(job.start))
		if present && statusID != "" {
			if editErr := discordEditComponents(s, threadID, statusID, "Failed · worktree", actionBarDone(threadID, b.sessionWebURL(threadID)), true); editErr != nil {
				log.Printf("error: edit status: %v", editErr)
			}
			sendChunks(s, threadID, "Could not create git worktree: "+wtErr.Error())
		}
		if present || s == nil && b.hasDiscordSurface(threadID) {
			b.notifyRunFailed(s, threadID, b.taskAuthorID(item, m), time.Since(job.start))
		}
		return outcomeError
	}
	if wtBranch != "" {
		log.Printf("task: worktree branch=%s cwd=%s", wtBranch, runCwd)
	} else {
		log.Printf("task: no worktree isolation cwd=%s", runCwd)
	}
	if v, ok := b.states.Load(threadID); ok {
		st := v.(*threadState)
		st.mu.Lock()
		if st.job != nil {
			st.job.mu.Lock()
			st.job.cwd = runCwd
			st.job.mu.Unlock()
		}
		st.mu.Unlock()
	}
	b.patchJournal(threadID, func(j *runjournal.Journal) {
		j.WorktreeCwd = runCwd
		j.Branch = wtBranch
	})

	prompt := parsed.Prompt
	var runFiles []savedAttachment

	// Single-apply ReferencedPrompt: never resolve live if journal already has it.
	var related *discordgo.Message
	if item.referencedPrompt != "" {
		if prompt != "" {
			prompt = strings.TrimSpace(prompt) + "\n\n" + item.referencedPrompt
		} else {
			prompt = item.referencedPrompt
		}
		log.Printf("task: applied durable referenced prompt len=%d", len(item.referencedPrompt))
	} else if present && m != nil && hasMessageReference(m) {
		refMsg, refErr := resolveReferencedMessage(s, m)
		if refErr != nil {
			log.Printf("warn: referenced message: %v", refErr)
		} else if refMsg != nil {
			related = refMsg
			prompt = promptWithReferenced(prompt, related)
			log.Printf("task: included referenced message id=%s attachments=%d contentLen=%d",
				related.ID, len(related.Attachments), len(related.Content))
		} else if m.MessageReference != nil {
			log.Printf("warn: referenced message %s missing or deleted", m.MessageReference.MessageID)
		}
	}

	// Prefer durable paths (web / materialize); fail closed if listed but missing.
	if len(item.attachmentPaths) > 0 {
		// Resume-off: paths may still point at web staging — remove after the run
		// consumes them. Resume-on paths live in the journal tree and do not match.
		if b.cfg != nil {
			defer removeWebStagedAttachments(b.cfg.DataDir, item.attachmentPaths)
		}
		runFiles = attachmentsFromPaths(item.attachmentPaths)
		for _, f := range runFiles {
			if _, stErr := os.Stat(f.Path); stErr != nil {
				streamer.Stop()
				close(stopProgress)
				progressWG.Wait()
				log.Printf("error: durable attachment missing thread=%s: %v", threadID, pathless(stErr))
				msg := "Attachments were lost before the run could start. Please re-send the task with files attached."
				b.recordFailedStart(ctx, item, actor, pol, "its attached files were lost: send the task again with them", time.Since(job.start))
				if present && statusID != "" {
					if editErr := discordEditComponents(s, threadID, statusID, "Failed · attachments", actionBarDone(threadID, b.sessionWebURL(threadID)), true); editErr != nil {
						log.Printf("error: edit status: %v", editErr)
					}
				}
				if present {
					sendChunks(s, threadID, msg)
				}
				if present || s == nil && b.hasDiscordSurface(threadID) {
					b.notifyRunFailed(s, threadID, b.taskAuthorID(item, m), time.Since(job.start))
				}
				return outcomeError
			}
		}
		if chat {
			runFiles = withChatFileIDs(runFiles)
			prompt = promptWithChatFiles(prompt, runFiles)
		} else {
			prompt = promptWithAttachments(prompt, runFiles)
		}
		b.publishRunAttachments(threadID, runFiles)
		log.Printf("task: using %d pre-attached path(s)", len(runFiles))
	} else if present && m != nil {
		attachments := collectAttachments(m.Attachments, related)
		if len(attachments) > 0 {
			attDir := filepath.Join(b.cfg.DataDir, "attachments", m.ID)
			defer func() {
				if rmErr := os.RemoveAll(attDir); rmErr != nil {
					log.Printf("warn: cleanup attachments %s: %v", attDir, rmErr)
				}
			}()
			log.Printf("task: downloading %d attachment(s) → %s", len(attachments), attDir)
			files, dlErr := downloadAttachments(ctx, attachments, attDir)
			if dlErr != nil {
				streamer.Stop()
				close(stopProgress)
				progressWG.Wait()
				log.Printf("error: attachments: %v", dlErr)
				msg := "Could not download attachments: " + dlErr.Error()
				b.recordFailedStart(ctx, item, actor, pol, "could not download attachments: "+dlErr.Error(), time.Since(job.start))
				if statusID != "" {
					if editErr := discordEditComponents(s, threadID, statusID, "Failed · attachments", actionBarDone(threadID, b.sessionWebURL(threadID)), true); editErr != nil {
						log.Printf("error: edit status: %v", editErr)
					}
				}
				sendChunks(s, threadID, msg)
				if present && s != nil {
					b.notifyRunFailed(s, threadID, b.taskAuthorID(item, m), time.Since(job.start))
				}
				return outcomeError
			}
			runFiles = make([]savedAttachment, len(files))
			for i, f := range files {
				runFiles[i] = completeAttachment(f)
			}
			prompt = promptWithAttachments(prompt, runFiles)
			b.publishRunAttachments(threadID, runFiles)
			log.Printf("task: saved %d attachment(s)", len(runFiles))
		}
	}

	if item.attempt > 1 {
		prompt = interruptionPromptNote + prompt
	}

	// Normalize Discord link markup and keep query/# fragments explicit for the model.
	prompt = enrichPromptWithLinks(prompt)
	if urls := extractURLs(prompt); len(urls) > 0 {
		log.Printf("task: urls=%v", urls)
	}

	// Auto-bind GitHub (+ Linear when project-enabled) issues from the user prompt.
	var issueLines []sessionstore.TrackedIssue
	projName := proj.Name
	if chat {
		// Naming an issue in chat does not make the chat a session working on it.
	} else if e, ok := b.sessions.Get(threadID); ok {
		owner, repo := defaultIssueRepo(e)
		b.bindIssuesFromText(threadID, parsed.Prompt, owner, repo)
		b.bindLinearIssuesFromText(threadID, projName, parsed.Prompt)
		b.bindClickUpIssuesFromText(threadID, projName, parsed.Prompt)
		if related != nil {
			if refText := messagePromptText(related); refText != "" {
				b.bindIssuesFromText(threadID, refText, owner, repo)
				b.bindLinearIssuesFromText(threadID, projName, refText)
				b.bindClickUpIssuesFromText(threadID, projName, refText)
			}
		}
		if item.referencedPrompt != "" {
			b.bindIssuesFromText(threadID, item.referencedPrompt, owner, repo)
			b.bindLinearIssuesFromText(threadID, projName, item.referencedPrompt)
			b.bindClickUpIssuesFromText(threadID, projName, item.referencedPrompt)
		}
	} else {
		b.bindIssuesFromText(threadID, parsed.Prompt, "", "")
		b.bindLinearIssuesFromText(threadID, projName, parsed.Prompt)
		b.bindClickUpIssuesFromText(threadID, projName, parsed.Prompt)
	}
	if e, ok := b.sessions.Get(threadID); ok {
		issueLines = e.Issues
	}

	// Ship path only when policy allows (K27 — investigate never direct-integrates).
	direct := shipMode == sessionstore.ShipModeDirect && pol.AllowDirectIntegrate
	// Direct without managed branch falls back to PR-mode prompt (ship skipped).
	promptBranch := wtBranch
	if inFolder {
		// The branch repo_open makes in every repository of this session.
		promptBranch = cmp.Or(b.ensureOptsForUnit(threadID).BranchPrefix, gitworktree.BranchPrefix) + threadID
	}
	promptDirect := direct && promptBranch != "" && pol.AllowDirectShip
	var prefix string
	// What the reply is to end with, and only grokwork reads.
	blocks := &blockFilter{}
	reviewPR, review, reviewing := b.runningDeepReview(threadID)
	reviewing = reviewing && pol.PrefixKind == "review"
	switch pol.PrefixKind {
	case "investigate":
		prefix = investigatePromptPrefix(wtBranch, pol.InvestigateShell)
		if e, ok := b.sessions.Get(threadID); ok && e.IsCase() {
			blocks.fences = append(blocks.fences, caseSummaryFence)
			prefix += caseSummaryPrompt(e.Dossier)
		}
	case "explain":
		prefix = explainPromptPrefix()
	case "plan":
		prefix = planPromptPrefix(wtBranch)
	case "operate":
		prefix = operatePromptPrefix(wtBranch)
	case "review":
		var running *quickreview.DeepReview
		if reviewing {
			blocks.fences = append(blocks.fences, quickreview.DeepFence)
			running = &review
		}
		prefix = reviewPromptPrefix(reviewPR, running)
	case "chat":
		blocks.fences = append(blocks.fences, nextPromptsFence)
		prefix = projectAgentPromptPrefix(agentCLI.Agent, proj.Name, actor, b.cfg.ResolveCapabilities(proj.Name, actor.ID)) + b.projectAgentLimits(proj.Name, actor) + "\n" + nextPromptsPrompt + b.memoryPromptBlock(proj.Name, pol) +
			b.projectAgentRecord(threadID) + b.agentTaskState(threadID) + b.nextStepState(threadID)
		if parsed.Kind == KindAgentReport {
			prefix += agentReportPromptPrefix(actor)
		} else {
			prefix += b.chatSkillsPrompt(proj.Name, prompt)
			prefix += "The message:\n\n"
		}
	case "none":
		// Should not reach here (bail above); refuse remote prefix.
		prefix = investigatePromptPrefix(wtBranch, pol.InvestigateShell)
	case "remote":
		// Escalation package for case fixing (K4)
		if pol.Mode == ModeCase {
			if e, ok := b.sessions.Get(threadID); ok && e.IsCase() {
				prefix = EscalationPackage(e)
			}
		}
		primary := ""
		if b.cfg != nil {
			primary = b.cfg.ProjectPrimaryBranch(proj.Name)
		}
		var openPRs []sessionstore.TrackedPR
		if e, ok := b.sessions.Get(threadID); ok && pol.AllowPR {
			openPRs = openPRsForPrompt(e)
		}
		if len(openPRs) > 0 {
			prefix += remoteWorkPromptContinuePRs(promptBranch, primary, openPRs)
		} else {
			prefix += remoteWorkPromptPrefixMode(promptBranch, promptDirect, primary)
		}
		if pol.AllowPR || pol.AllowDirectShip {
			attr := AttributionInput{
				PrompterName: actor.String(),
				PrompterID:   actor.ID,
				ThreadURL:    item.discordURL,
			}
			if e, ok := b.sessions.Get(threadID); ok {
				attr.SessionID = e.SessionID
			}
			// actor.ID is already the account (canonical-at-mint), which is what
			// the link is recorded against — a Discord alias would find nothing.
			if login, numericID, ok := b.githubIdentityFor(actor.ID); ok {
				attr.GitHubLogin = login
				attr.GitHubNumericID = numericID
			}
			prefix += BuildAttributionBlock(attr)
		}
		prefix += issueBindingPromptMode(issueLines, promptDirect)
	default:
		prefix = investigatePromptPrefix(wtBranch, pol.InvestigateShell)
	}
	if !chat {
		prefix = b.memoryPromptBlock(proj.Name, pol) + b.overlapPromptBlock(threadID, proj.Name, pol) + prefix
	}
	files := b.projectFilesForRun(threadID, proj.Name, pol)
	var repoDirs []string
	if dir := b.openedReposDir(threadID, proj.Name); dir != "" && shipsRepos && !inFolder {
		// This session runs in a repository's worktree, so the others it opens,
		// also during this run, are outside of its folder.
		repoDirs = []string{dir}
	}
	if !chat && pol.PrefixKind != "explain" {
		prefix = strings.TrimRight(prefix, "\n") + "\n" + linkMentions + "\n\n"
		prefix += b.sessionReposPrompt(threadID, proj.Name, b.cfg.ProjectPrimaryBranch(proj.Name), inFolder, shipsRepos, direct, canOpen)
	}
	prefix += files.prompt(runCwd)
	if !chat && b.borrowedPRCheckout(proj, threadID, runCwd, wtBranch) {
		prefix += borrowedCheckoutNote()
	}
	secrets := b.secretsForRun(ctx, proj, threadID, pol)
	prefix += secrets.prompt()
	if !chat && !reviewing && b.suggestsNext(threadID, pol) {
		blocks.fences = append(blocks.fences, nextPromptsFence)
		prefix = strings.TrimRight(prefix, "\n") + "\n\n" + nextPromptsPrompt
	}
	if !chat && b.suggestsNext(threadID, pol) {
		// Gemini ends a run with limited tools at the first read outside its folders.
		inline := agentCLI.Agent == grokrun.AgentAntigravity && pol.Tools != nil
		if block := b.skillsPrompt(proj.Name, prompt, inline); block != "" {
			prefix = strings.TrimRight(prefix, "\n") + "\n\n" + block
		}
	}
	prompt = assembleRunPrompt(prefix, prompt)
	if pol.Coerced && present {
		// One-line notice when D2 coerce applied (best-effort).
		sendChunks(s, threadID, "Policy: running as **investigate** (no ship/write caps for this actor).")
	}

	sessionID, forceNew := b.prebindSessionID(threadID, proj.Name, agentCLI.Agent)
	if sessionID != "" {
		log.Printf("task: session=%s forceNew=%v attempt=%d", sessionID, forceNew, item.attempt)
	}

	maxTurns := b.cfg.MaxTurnsValue()
	timeout := time.Duration(b.cfg.TimeoutMsValue()) * time.Millisecond
	pol.Unattended = !actor.asked()
	mcpPath, agentTok, mcpOK := b.prepareAgentMCP(threadID, proj.Name, actor.ID, agentCLI.Agent, pol)
	if mcpOK {
		prompt += b.agentMCPPromptForToken(agentTok)
		defer b.endAgentChecks(threadID) // after its token is gone
		defer b.revokeAgentThread(threadID)
	}
	if agentCLI.Agent == grokrun.AgentAntigravity {
		prompt += antigravityPathsPrompt
	}
	envPol := b.childEnvPolicyWithAgentToken(proj.Name, agentCLI.Agent, pol, mcpOK)
	// Again here, since the worktree folder can change while the bot runs.
	baseEnv := append(os.Environ(), config.GitCeilingEnv+"="+b.cfg.GitCeilingValue(os.Getenv(config.GitCeilingEnv)))
	if mcpOK && agentTok != "" {
		baseEnv = append(baseEnv, grokrun.AgentTokenEnv+"="+agentTok)
		if sock := b.AgentSockPath(); sock != "" {
			baseEnv = append(baseEnv, grokrun.AgentSockEnv+"="+sock)
		}
	}
	childEnv, droppedEnv := grokrun.FilterChildEnv(baseEnv, envPol)
	if !envPol.IncludeGHToken && b.ghRead != nil {
		// Without GH_TOKEN gh would still find the login that the host has stored.
		if err := b.ghRead.Start(); err != nil {
			log.Printf("warn: github reader: %v (this run cannot read GitHub with gh)", err)
		}
		childEnv = b.ghRead.Env(childEnv)
	}
	// After the filter, which would take out a name such as AWS_ACCESS_KEY_ID. Of two
	// with the same name the last one counts.
	childEnv = append(childEnv, secrets.env...)
	if len(droppedEnv) > 0 {
		log.Printf("task: child env dropped names=%v includeGH=%v projectClaude=%v includeAgent=%v",
			droppedEnv, envPol.IncludeGHToken, envPol.ClaudeToken != "", envPol.IncludeAgentToken)
	}
	log.Printf("task: running agent=%s bin=%s yolo=%v mode=%s allowPR=%v allowDirect=%v tools=%v mcp=%v maxTurns=%d timeout=%s cwd=%s stream=true",
		agentCLI.Agent, agentCLI.Bin, pol.Yolo, pol.Mode, pol.AllowPR, pol.AllowDirectShip, pol.Tools != nil, mcpOK, maxTurns, timeout, runCwd)

	addDirs := append(files.dirs(), repoDirs...)
	if agentCLI.Agent == grokrun.AgentAntigravity {
		// agy refuses to read files outside its folders.
		for _, f := range runFiles {
			if dir := filepath.Dir(f.Path); !slices.Contains(addDirs, dir) {
				addDirs = append(addDirs, dir)
			}
		}
	}

	files = b.projectFilesRunStart(threadID, files)
	compactAt, onCompact := b.chatCompaction(threadID)
	result := grokrun.Run(ctx, grokrun.Options{
		CompactAt:       compactAt,
		OnCompact:       onCompact,
		Agent:           agentCLI.Agent,
		Bin:             agentCLI.Bin,
		Prompt:          prompt,
		Cwd:             runCwd,
		AddDirs:         addDirs,
		ScratchDir:      b.agentScratchDir(threadID, agentCLI.Agent),
		SessionID:       sessionID,
		ForceNewSession: forceNew,
		Yolo:            pol.Yolo,
		Tools:           pol.Tools,
		DisallowedTools: pol.DisallowedTools,
		AllowMCP:        mcpOK,
		NoSubagents:     pol.NoSubagents,
		NoPlan:          pol.NoPlan,
		NoMemory:        pol.NoMemory,
		Env:             childEnv,
		Mask:            b.secretMask(proj.Name), // also for a run without them: a file can have the same value
		MCPConfigPath:   mcpPath,
		AgentToken:      agentTok,
		Model:           agentCLI.Model,
		MaxTurns:        maxTurns,
		Timeout:         timeout,
		ExtraArgs:       agentCLI.ExtraArgs,
		OnTextDelta: func(delta string) {
			if delta = blocks.Feed(delta); delta == "" {
				return
			}
			streamer.OnDelta(delta)
			// Mirror Discord's live message into StatusSnapshot for the web session page.
			b.publishRunLiveText(threadID, streamer.Text())
		},
		OnThought: func(delta string) {
			thoughts.OnDelta(delta)
		},
		OnActivity: func(line string) {
			thoughts.OnActivity(line)
		},
		OnRateLimit: b.recordQuota(proj.Name, agentCLI),
		OnSessionID: b.recordSessionID(threadID, agentCLI.Agent),
		OnStartPID: func(pid int) {
			b.patchJournal(threadID, func(j *runjournal.Journal) {
				j.GrokPID = pid
				j.Agent = agentCLI.Agent.String()
			})
		},
	})
	fileChanges := b.projectFilesRunEnd(threadID, files, actor)
	var caseSummary *sessionstore.Dossier
	if rest := blocks.Rest(); rest != "" {
		streamer.OnDelta(rest)
	}
	if slices.Contains(blocks.fences, nextPromptsFence) {
		// First: a summary without anything else becomes the reply.
		result.Text, result.Next = takeNextPrompts(result.Text)
	}
	if slices.Contains(blocks.fences, caseSummaryFence) {
		result.Text, caseSummary = takeCaseSummary(result.Text)
	}
	var reviewErr error
	if reviewing {
		result.Text, review, reviewErr = b.deepResult(context.WithoutCancel(ctx), reviewPR, review.HeadSHA, result.Text)
	}
	streamer.Flush()
	b.patchJournal(threadID, func(j *runjournal.Journal) {
		j.GrokPID = 0
	})

	close(stopProgress)
	progressWG.Wait()

	elapsed := time.Since(job.start)
	log.Printf("task: grok done elapsed=%s code=%d cancelled=%v session=%s textLen=%d stderrLen=%d ctx=%s text=%q",
		elapsed.Round(time.Millisecond),
		result.Code,
		result.Cancelled,
		result.SessionID,
		len(result.Text),
		len(result.Stderr),
		result.ContextSummary(),
		truncate(result.Text, 400),
	)
	if result.Stderr != "" {
		log.Printf("task: grok stderr=%q", truncate(result.Stderr, 2000))
	}
	if result.Code != 0 && !result.Cancelled {
		log.Printf("error: grok exit code=%d", result.Code)
	}

	b.recordOutage(proj.Name, agentCLI, result.Outage, result.Code == 0)
	if note, moved := b.moveToBackup(ctx, threadID, proj.Name, agentCLI, result); moved {
		streamer.Stop()
		b.publishRunLiveText(threadID, "")
		if present {
			sendChunks(s, threadID, note)
		}
		item.statusMsgID = statusID
		return b.executeTask(ctx, item, job)
	}

	// Keep session/worktree on failure so follow-ups can resume.
	if result.SessionID != "" || wtBranch != "" {
		sid := result.SessionID
		var prev sessionstore.Entry
		if e, ok := b.sessions.Get(threadID); ok {
			prev = e
			if sid == "" {
				sid = e.SessionID
			}
		}
		lastUser := actor.String()
		entry := sessionstore.Entry{
			SessionID:      sid,
			Agent:          agentCLI.Agent.String(),
			Model:          agentCLI.Model,
			Project:        proj.Name,
			Cwd:            b.storedRunCwd(proj, threadID, runCwd, wtBranch, prev.Cwd),
			MainCwd:        proj.Cwd,
			WorktreeBranch: wtBranch,
			Origin:         item.origin,
			CreatedBy:      item.createdBy,
			CreatedByName:  item.createdByName,
			DiscordURL:     item.discordURL,
		}
		if inFolder {
			entry.Cwd = ""
		}
		if chat {
			// The scratch directory is not a checkout; nothing may browse it as one.
			entry.Cwd, entry.MainCwd = "", ""
		}
		// Agent turn complete: this is the turn clock (not Set/Patch metadata).
		entry.StampTurn(lastUser)
		if entry.Origin == "" && item.source != "" {
			entry.Origin = item.source
		}
		if entry.CreatedBy == "" && actor.ID != "" {
			entry.CreatedBy = actor.ID
			entry.CreatedByName = actor.DisplayName
		}
		preservePRFields(&entry, prev)
		// Prefer latest goal/brief msg id if /brief raced in while this run finished.
		// (preserveBriefFields only fills empties; here we overwrite with the live store.)
		if fresh, ok := b.sessions.Get(threadID); ok {
			if fresh.Goal != "" {
				entry.Goal = fresh.Goal
			}
			if fresh.BriefMsgID != "" {
				entry.BriefMsgID = fresh.BriefMsgID
			}
			// session_wake or session_webhook may have been called since prev was read.
			entry.WakeAgentID, entry.WakeActorID = fresh.WakeAgentID, fresh.WakeActorID
			// The owner may have read the chat since then.
			entry.AgentRead = fresh.AgentRead
			entry.WebhookURL, entry.WebhookSecret, entry.WebhookActorID = fresh.WebhookURL, fresh.WebhookSecret, fresh.WebhookActorID
		}
		if actor.ID != "" {
			ensureSessionOwner(&entry, actor.ID, actor.String())
		}
		// Keep lifecycle aligned with session/worktree even when no PR is discovered yet.
		entry.ApplyAutoLabel(entry.SuggestAutoLabel(false))
		if err := b.sessions.Set(threadID, entry); err != nil {
			log.Printf("error: session save: %v", err)
		}
	}

	// Lifecycle markers after session Set so ApplyAutoLabel cannot stomp a
	// manual done/abandoned label the agent requested in the reply.
	// Abandon also gates direct-ship below: shipDirectAfterTask would otherwise
	// stamp Label=done and maybeRemoveDirectWorktree would delete the worktree.
	// Plan mode defers SESSION_DONE until the host has filed the issue (and
	// persisted any DECISION questions). Abandon still applies immediately.
	markerReply := result.Text
	if markerReply == "" {
		markerReply = streamer.Text()
	}
	markerSrc := markerReply
	if pol.PrefixKind == "plan" {
		if _, rem, ok := parsePlanIssue(markerReply); ok {
			markerSrc = rem
		}
	}
	var markerKind sessionMarker
	if chat {
		// The chat has no lifecycle; a quoted marker belongs to another session.
	} else if pol.PrefixKind == "plan" {
		if kind, _ := parseSessionLifecycleMarker(markerSrc); kind == sessionMarkerAbandon {
			markerKind, _ = b.applySessionLifecycleMarkers(threadID, markerSrc, actor.String())
		}
	} else {
		markerKind, _ = b.applySessionLifecycleMarkers(threadID, markerReply, actor.String())
	}

	header := fmt.Sprintf("Done · **%s** · %s", proj.Name, formatElapsed(elapsed))
	switch {
	case markerKind == sessionMarkerAbandon:
		header = fmt.Sprintf("Abandoned by agent · **%s** · %s", proj.Name, formatElapsed(elapsed))
	case result.Cancelled:
		header = fmt.Sprintf("Cancelled · **%s** · %s", proj.Name, formatElapsed(elapsed))
	case result.MaxTurnsReached:
		header = fmt.Sprintf("Stopped · max turns reached · **%s** · %s", proj.Name, formatElapsed(elapsed))
	case result.Code != 0:
		header = fmt.Sprintf("Finished with exit **%d** · **%s** · %s", result.Code, proj.Name, formatElapsed(elapsed))
	}
	if wtBranch != "" || inFolder {
		header += " · worktree"
	}
	if n := b.queueLen(threadID); n > 0 {
		header += fmt.Sprintf(" · %d queued", n)
	}
	if ctxSum := result.ContextSummary(); ctxSum != "" {
		header += " · ctx " + ctxSum
	}
	webURL := b.sessionWebURL(threadID)
	header = withWebSessionLine(header, webURL)
	if present && statusID != "" {
		if err := discordEditComponents(s, threadID, statusID, header, actionBarDone(threadID, webURL), true); err != nil {
			log.Printf("error: edit status: %v", err)
		}
	}

	var fullyStreamed bool
	if result.Cancelled {
		streamer.Abort("cancelled")
		fullyStreamed = streamer.Text() != "" && streamer.Unposted() == ""
	} else {
		fullyStreamed = streamer.Finish()
	}
	if present {
		if !fullyStreamed {
			rem := streamer.Unposted()
			if rem == "" {
				rem = result.Text
			}
			sendChunks(s, threadID, rem)
		} else if result.MaxTurnsReached && !strings.Contains(streamer.Text(), "Reached max turns") {
			// Stream finished before the notice was injected (e.g. stderr-only detection).
			sendChunks(s, threadID, grokrun.MaxTurnsUserMessage)
		}

		if result.Stderr != "" && config.EnvWork("DEBUG") != "" {
			errText := result.Stderr
			if len(errText) > 1500 {
				errText = errText[:1500]
			}
			// Recorded regardless: a web-native unit's stderr had nowhere to go.
			b.appendTimeline(threadID, timeline.KindNotice, timeline.Notice{Level: "warn", Text: "stderr:\n" + errText})
			sendChunks(s, threadID, "stderr:\n```\n"+errText+"\n```")
		}
	}

	var artifactNotes []string
	if pol.AllowUpload && (wtBranch != "" || inFolder) {
		uploadText := result.Text
		if uploadText == "" {
			uploadText = streamer.Text()
		}
		artifactNotes = b.ingestWorktreeArtifacts(threadID, runCwd, uploadText)
	}
	runArts := b.runArtifacts(threadID)
	if present {
		b.discordSendSessionArtifacts(s, threadID, runArts, artifactNotes)
	} else if len(artifactNotes) > 0 && len(runArts) == 0 {
		b.appendTimeline(threadID, timeline.KindNotice, timeline.Notice{
			Level: "warn", Text: strings.Join(artifactNotes, "\n"),
		})
	}

	// A direct ship looks by itself, before it pushes.
	if len(secrets.names) > 0 && pol.AllowPR {
		b.noteSecretsInCommits(s, present, threadID, proj.Name, actor)
	}

	histM := m
	if histM == nil && item.triggerMsgID != "" {
		histM = &discordgo.MessageCreate{Message: &discordgo.Message{ID: item.triggerMsgID}}
	}
	b.recordTurnActorPolicy(threadID, actor, histM, proj.Name, b.userFacingPrompt(threadID, parsed.Prompt), result, elapsed, pol, runFiles, runArts)
	// Durable per-unit record. Outside the !result.Cancelled branch below on
	// purpose: a cancelled run is exactly the case whose output history drops.
	// A chat has history only: the timeline stops at a fixed number of events per
	// unit, and a chat outlives that.
	if !chat {
		b.recordRunTimeline(threadID, streamer.Text(), result, elapsed)
	}

	if !result.Cancelled {
		replyText := result.Text
		if replyText == "" {
			replyText = streamer.Text()
		}
		if caseSummary != nil {
			b.storeCaseSummary(threadID, caseSummary)
		} else if pol.PostCompletion == "dossier" || pol.Mode == ModeCase && !pol.AllowPR {
			if d := ParseDossierFromReply(replyText); d != nil {
				_, _, _ = b.sessions.Patch(threadID, func(e *sessionstore.Entry) {
					e.Dossier = MergeDossier(e.Dossier, d)
					_ = sessionstore.ClampCaseFields(e)
				})
			}
		}
		// Wave 2 decision cards from DECISION: blocks
		decisionText := replyText
		if pol.PrefixKind == "plan" {
			if _, rem, ok := parsePlanIssue(replyText); ok {
				decisionText = rem
			}
		}
		if specs := parseDecisionBlocks(decisionText); len(specs) > 0 && !chat {
			for _, sp := range specs {
				text := sp.Prompt
				if len(sp.Options) > 0 {
					text += " (" + strings.Join(sp.Options, " / ") + ")"
				}
				b.appendTimeline(threadID, timeline.KindDecision, timeline.Notice{Text: text})
			}
			// Buttons are Discord-only; questions persist on web-native too.
			if present {
				b.postDecisionCards(s, threadID, specs)
			} else {
				b.storeOpenQuestions(threadID, specs)
			}
		}
		if pol.PrefixKind == "plan" {
			out := b.maybeFilePlanIssue(threadID, proj.Name, proj.Cwd, actor, replyText,
				result.Cancelled, result.MaxTurnsReached, result.Code)
			if out.Note != "" && !out.Filed {
				b.appendTimeline(threadID, timeline.KindNotice, timeline.Notice{Level: "info", Text: out.Note})
				if present {
					sendChunks(s, threadID, out.Note)
				}
			} else if out.Filed && present && out.Note != "" {
				sendChunks(s, threadID, out.Note)
			}
			if planSessionDoneAllowed(out) {
				if kind, _ := parseSessionLifecycleMarker(markerSrc); kind == sessionMarkerDone {
					if note := b.applySessionDoneMarker(threadID, actor.String()); note != "" && present {
						sendChunks(s, threadID, note)
					}
				}
			}
		}
		// Case shipping: first open PR → phase shipping
		if pol.Mode == ModeCase && pol.AllowPR {
			if e, ok := b.sessions.Get(threadID); ok && e.CasePhase() == sessionstore.PhaseFixing {
				// may update after refreshPR — deferred below
			}
		}
		repoDir := runCwd
		if repoDir == "" {
			repoDir = proj.Cwd
		}
		shipped := false
		// SESSION_ABANDON: skip direct integrate and worktree removal so soft
		// abandon stays non-destructive (and half-finished WIP never lands).
		manyRepos := false
		if e, ok := b.sessions.Get(threadID); ok {
			manyRepos = inFolder || len(e.Repos) > 0
		}
		if pol.AllowDirectIntegrate && direct && manyRepos && markerKind != sessionMarkerAbandon {
			shipped = b.shipSessionRepos(ctx, s, present, threadID, proj.Name, actor, result, false)
		} else if pol.AllowDirectIntegrate && direct && wtBranch != "" && markerKind != sessionMarkerAbandon {
			// No-PR path: bot-owned ff push to primary (uploads already ran above).
			shipped = b.shipDirectAfterTask(ctx, s, present, threadID, proj, runCwd, wtBranch, actor, result, false)
		} else if markerKind == sessionMarkerAbandon && pol.AllowDirectIntegrate && direct {
			log.Printf("ship: skip after SESSION_ABANDON thread=%s", threadID)
		} else if pol.RefreshPR {
			// Bind/discover PRs even when Discord is absent (web-native / soft-degrade).
			b.refreshPRAfterTask(s, threadID, repoDir, wtBranch, replyText, job.start)
			if pol.Mode == ModeCase {
				if e, ok := b.sessions.Get(threadID); ok && e.IsCase() && e.HasOpenPR() {
					_, _, _ = b.sessions.Patch(threadID, func(ent *sessionstore.Entry) {
						if ent.Phase == sessionstore.PhaseFixing {
							ent.Phase = sessionstore.PhaseShipping
						}
					})
				}
			}
		}
		b.ensureThreadGoal(threadID, parsed.Prompt)
		// The completion summary is data, not presentation: it records the diff
		// stats and risky paths for the unit and renders a Discord card only when
		// there is a thread. Calling it outside `present` is what finally gives a
		// web-native unit a completion record at all — it passes s (possibly nil)
		// and decides internally.
		if pol.PostCompletion == "eng" {
			b.postCompletionSummary(s, threadID, proj.Name, runCwd, wtBranch, elapsed, result.Code, result.Cancelled, fileChanges)
		}
		// The brief is a pinned Discord message, so it stays presentation-gated.
		if present {
			if pol.RefreshBrief {
				if _, err := b.refreshBriefCard(s, threadID, runCwd); err != nil {
					log.Printf("brief: post-task refresh thread=%s: %v", threadID, err)
				}
			}
		}
		// Direct ship: remove worktree only after successful ship when no follow-ups.
		// Keep the session entry so Grok resume memory survives.
		// Exception to PR-mode "don't cleanup while job held" — queue-empty only.
		if shipped && manyRepos {
			b.removeShippedRepos(threadID, proj, runCwd, wtBranch)
		} else if shipped && b.queueLen(threadID) == 0 {
			b.maybeRemoveDirectWorktree(threadID, proj, runCwd, wtBranch)
		}
	}

	if reviewing {
		b.finishDeepReview(reviewPR, threadID, review, reviewErr, result)
	}

	msgTag := ""
	if m != nil {
		msgTag = m.ID
	} else {
		msgTag = item.source
	}
	log.Printf("task: finished msg=%s thread=%s source=%s present=%v", msgTag, threadID, item.source, present)

	// Watchers + notifyOnDone author pings. A Discord thread gets an in-thread
	// mention; a web-native unit has no channel, so recipients are DMed — `present`
	// is false for those, which is why it is not the only gate. (A *degraded* Discord
	// thread, where the status message failed to post, still skips: the thread exists
	// but Discord was refusing writes.) Without Discord only the inbox gets it.
	skipNotify := reviewing // finishDeepReview tells who started it
	if b.sessions != nil {
		if e, ok := b.sessions.Get(threadID); ok && e.OwnerOnly() {
			skipNotify = true
		}
	}
	if !skipNotify && (s == nil || present || !b.hasDiscordSurface(threadID)) {
		b.notifyRunDone(s, threadID, b.taskAuthorID(item, m), result, elapsed)
	}
	if reviewErr != nil && !result.Cancelled {
		return outcomeError // whoever follows it waits for a result, and there is none
	}
	return classifyRunOutcome(result)
}

func (b *Bot) recordTurnActor(threadID string, actor Actor, m *discordgo.MessageCreate, project, userPrompt string, result grokrun.Result, elapsed time.Duration) {
	b.recordTurnActorPolicy(threadID, actor, m, project, userPrompt, result, elapsed, RunPolicy{}, nil, nil)
}

func (b *Bot) recordTurnActorPolicy(threadID string, actor Actor, m *discordgo.MessageCreate, project, userPrompt string, result grokrun.Result, elapsed time.Duration, pol RunPolicy, files []savedAttachment, artifacts []history.Attachment) {
	if b.history == nil {
		return
	}
	status := "done"
	errMsg := ""
	switch {
	case result.Cancelled:
		status = "cancelled"
		errMsg = "Cancelled"
		if pol.PrefixKind == "chat" && b.stopping.Load() {
			errMsg = chatInterruptedError(pol.RunKind)
		}
	case result.MaxTurnsReached:
		status = "error"
		errMsg = "Reached max turns before a final reply"
	case result.Code != 0:
		status = "error"
		errMsg = historyErrorFromResult(result)
	}
	user, userID := actor.String(), actor.ID
	if user == "" && m != nil && m.Author != nil {
		user = m.Author.String()
		userID = b.authorActorID(m)
	}
	msgID := ""
	if m != nil {
		msgID = m.ID
	}
	// Only the final reply; keep a hard cap so history files stay manageable.
	// Note this does NOT fall back to the streamed text, so a run that ended
	// without a final reply (cancelled, max turns) records an empty response
	// here. The per-unit timeline is what preserves that output —
	// recordRunTimeline, called unconditionally by the task path.
	response, next := result.Text, result.Next
	if status != "done" {
		next = nil // they were written for an end that did not come
	}
	const maxResponse = 200_000
	if len(response) > maxResponse {
		response = response[:maxResponse] + "\n…(truncated)"
	}
	prompt := userPrompt
	if prompt == "" && len(files) == 0 {
		prompt = "(empty prompt)"
	}
	// Agent + model are resolved through threadCLI, the single place that decides
	// what a run on this thread uses, so the name a spend rollup prices can never
	// disagree with the CLI that was actually billed.
	cli := b.threadCLI(threadID)
	if err := b.history.AppendFiles(threadID, history.Turn{
		User:      user,
		UserID:    userID,
		Via:       actor.Via,
		Prompt:    prompt,
		Response:  response,
		Status:    status,
		ExitCode:  result.Code,
		Error:     errMsg,
		Elapsed:   formatElapsed(elapsed),
		Project:   project,
		SessionID: result.SessionID,
		MessageID: msgID,
		RunKind:   pol.RunKind,
		Mode:      pol.Mode,
		Phase:     pol.Phase,
		Agent:     cli.Agent.String(),
		Model:     cli.Model,
		Usage:     turnUsage(result),
		Artifacts: artifacts,
		Next:      next,
	}, historyFiles(files)); err != nil {
		log.Printf("error: history append thread=%s: %v", threadID, err)
	}
	b.limitChatFiles(threadID, files)
	b.NoteSpend(project)
}

// resolveRunPolicy builds RunPolicy from snapshot and/or live session + capabilities.
// resolveRunPolicy builds the bot-enforced gates for one run. agent is passed in
// rather than read back from the session because on a thread's first run the
// caller has already resolved it and the session does not name it yet — and the
// investigate tool allowlist is agent-specific vocabulary.
func (b *Bot) resolveRunPolicy(threadID, project string, item taskItem, shipMode string, actor Actor, agent grokrun.Agent) RunPolicy {
	sessionMode := ""
	sessionPhase := item.snapPhase
	isAsk, isReview, filesOnly := false, false, false
	if b != nil && b.sessions != nil {
		if e, ok := b.sessions.Get(threadID); ok {
			if e.IsProjectAgent() {
				pol := projectAgentRunPolicy(agent)
				if item.parsed.Kind == KindAgentReport {
					pol.RunKind = RunKindReport
				}
				return pol
			}
			sessionMode = e.Mode
			if sessionPhase == "" {
				sessionPhase = e.Phase
			}
			if shipMode == "" {
				shipMode = e.ShipMode
			}
			isAsk, isReview = e.IsPRAsk(), e.IsPRReview()
			filesOnly = e.FilesOnly
		}
	}
	// Live capability re-check (K19 tighten).
	caps := config.BuiltinCapabilityTemplates["builder"]
	if b.cfg != nil {
		caps = b.cfg.ResolveCapabilities(project, actor.ID)
	}
	// If snapshot present, use snap mode as requested.
	reqMode := item.snapMode
	if reqMode == "" {
		reqMode = sessionMode
	}
	// /start investigate|explain from parsed kind (do not rely on snap alone for first run)
	forceInv := item.snapRunKind == RunKindInvestigate && (reqMode == ModeInvestigate || item.snapMode == ModeInvestigate)
	switch item.parsed.Kind {
	case KindStartInvestigate:
		forceInv = true
		reqMode = ModeInvestigate
	case KindStartExplain:
		forceInv = false
		reqMode = ModeExplain
	case KindStartPlan:
		forceInv = false
		reqMode = ModePlan
		if sessionMode == ModeOperate {
			reqMode = ModeOperate
		}
	case KindStartOperate:
		forceInv = false
		reqMode = ModeOperate
	case KindStartFix:
		if sessionMode == ModeOperate {
			forceInv = false
			reqMode = ModeOperate
		} else {
			reqMode = ModeFix
		}
	}
	tools := ""
	if b.cfg != nil {
		tools = b.cfg.ProjectInvestigateTools(project)
	}
	// Case + start investigate/explain → keep Mode=case; force non-ship run kind.
	reqRunKind := item.snapRunKind
	if sessionMode == ModeCase || reqMode == ModeCase {
		reqMode = ModeCase
		switch item.parsed.Kind {
		case KindStartInvestigate:
			if sessionPhase == "" || sessionPhase == sessionstore.PhaseIntake || sessionPhase == sessionstore.PhaseAnswered {
				sessionPhase = sessionstore.PhaseInvestigate
			}
			forceInv = false
			reqRunKind = RunKindInvestigate
		case KindStartExplain:
			forceInv = false
			reqRunKind = RunKindExplain
		}
		if forceInv || (item.snapRunKind == RunKindInvestigate && item.parsed.Kind != KindStartFix) {
			// snap was investigate; don't wipe case mode
			forceInv = false
			if reqRunKind == "" {
				reqRunKind = RunKindInvestigate
			}
		}
	}
	in := PolicyInput{
		SessionMode:      sessionMode,
		SessionPhase:     sessionPhase,
		ShipMode:         shipMode,
		Caps:             caps,
		ConfigYolo:       b.cfg != nil && b.cfg.YoloEnabled(),
		RequestedMode:    reqMode,
		RequestedRunKind: reqRunKind,
		ForceInvestigate: forceInv,
		InvestigateTools: tools,
		FilesOnly:        filesOnly,
		Agent:            agent,
	}
	// When snap fields present, prefer them for allow flags after build (tighten only).
	applyAsk := func(p RunPolicy) RunPolicy {
		if isReview {
			return reviewRunPolicy(p)
		}
		if !isAsk {
			return p
		}
		p.PostCompletion = "none"
		p.RefreshBrief = false
		p.RefreshPR = false
		p.AllowPR = false
		p.IncludeGHToken = false
		return p
	}

	pol := BuildRunPolicy(in)
	if item.snapMode != "" || item.snapRunKind != "" {
		// Re-apply tighten: never expand AllowPR beyond live caps.
		if !caps.GithubWrites {
			pol.AllowPR = false
			pol.AllowDirectShip = false
			pol.AllowDirectIntegrate = false
			pol.IncludeGHToken = false
			if pol.PrefixKind == "remote" {
				// demote to investigate presentation
				pol2 := BuildRunPolicy(PolicyInput{
					ForceInvestigate: true,
					Caps:             caps,
					ShipMode:         shipMode,
					InvestigateTools: tools,
					FilesOnly:        filesOnly,
					Agent:            in.Agent,
				})
				pol2.Coerced = true
				return applyAsk(pol2)
			}
		}
	}
	return applyAsk(pol)
}

func (b *Bot) ensureSessionMode(threadID, mode string) {
	mode = strings.TrimSpace(strings.ToLower(mode))
	if mode == "" || b.sessions == nil {
		return
	}
	_, _, _ = b.sessions.Patch(threadID, func(e *sessionstore.Entry) {
		if e.Mode == "" {
			e.Mode = mode
		}
	})
}

// stampFixModeOnStartFix is the one-way Mode rewrite for an explicit start-fix
// on a non-case session that is still empty or investigate. ensureSessionMode
// is first-writer-wins, so without this KindStartFix would ship once and the
// next KindTask / Continue would stay investigate.
func (b *Bot) stampFixModeOnStartFix(threadID string) {
	if b == nil || b.sessions == nil || strings.TrimSpace(threadID) == "" {
		return
	}
	_, _, _ = b.sessions.Patch(threadID, func(e *sessionstore.Entry) {
		if e.Mode == "" || e.Mode == ModeInvestigate {
			e.Mode = ModeFix
		}
	})
}

// snapshotPolicyOntoItem fills K19 fields before claimOrEnqueue.
func (b *Bot) snapshotPolicyOntoItem(item *taskItem, project string) {
	if item == nil || b == nil {
		return
	}
	shipMode := ""
	sessionMode := ""
	sessionPhase := ""
	hasOpenPR := false
	if b.sessions != nil {
		if e, ok := b.sessions.Get(item.threadID); ok {
			shipMode = e.ShipMode
			sessionMode = e.Mode
			sessionPhase = e.Phase
			hasOpenPR = e.HasOpenPR()
		}
	}
	if shipMode == "" && hasOpenPR {
		// Imported / Address-bound sessions continue the existing PR even when
		// the project defaults to direct-to-primary.
		shipMode = sessionstore.ShipModePR
	} else if shipMode == "" && b.cfg != nil && b.cfg.ProjectDirectToPrimary(project) {
		shipMode = sessionstore.ShipModeDirect
	} else if shipMode == "" {
		shipMode = sessionstore.ShipModePR
	}
	caps := config.BuiltinCapabilityTemplates["builder"]
	if b.cfg != nil {
		caps = b.cfg.ResolveCapabilities(project, item.actor.ID)
	}
	reqMode := sessionMode
	forceInv := false
	reqRunKind := ""
	switch item.parsed.Kind {
	case KindStartInvestigate:
		if sessionMode == ModeCase {
			// Keep case; promote phase only from non-ship phases; always non-ship run kind
			reqMode = ModeCase
			reqRunKind = RunKindInvestigate
			if sessionPhase == "" || sessionPhase == sessionstore.PhaseIntake || sessionPhase == sessionstore.PhaseAnswered {
				b.promoteCasePhaseBeforeRun(item.threadID, sessionstore.PhaseInvestigate)
				sessionPhase = sessionstore.PhaseInvestigate
			}
			// On fixing/shipping: leave phase; BuildRunPolicy uses RunKindInvestigate → non-ship
		} else {
			reqMode = ModeInvestigate
			forceInv = true
			reqRunKind = RunKindInvestigate
		}
	case KindStartExplain:
		if sessionMode == ModeCase {
			reqMode = ModeCase
			reqRunKind = RunKindExplain
		} else {
			reqMode = ModeExplain
			forceInv = false
			reqRunKind = RunKindExplain
		}
	case KindStartPlan:
		reqMode = ModePlan
		reqRunKind = RunKindPlan
		forceInv = false
		if sessionMode == ModeOperate {
			reqMode = ModeOperate
			reqRunKind = RunKindOperate
		}
	case KindStartOperate:
		reqMode = ModeOperate
		reqRunKind = RunKindOperate
		forceInv = false
	case KindStartFix:
		if sessionMode == ModeCase {
			// Same as /escalate (K17): require escalate caps; never silently promote.
			reqMode = ModeCase
			if canEscalateCase(caps) {
				b.promoteCasePhaseBeforeRun(item.threadID, sessionstore.PhaseFixing)
				sessionPhase = sessionstore.PhaseFixing
			}
			// else: leave phase unchanged; RunPolicy stays non-ship for investigate phase
		} else if sessionMode == ModeOperate {
			reqMode = ModeOperate
			reqRunKind = RunKindOperate
		} else {
			reqMode = ModeFix
			if sessionMode == ModeInvestigate || sessionMode == "" {
				// First-writer-wins would leave Mode=investigate, so Continue after
				// this ship run would go read-only again. Empty is included so a
				// Fix & ship queued while the first investigate run is still in
				// ensureSessionMode cannot lose that race.
				b.stampFixModeOnStartFix(item.threadID)
				sessionMode = ModeFix
			}
		}
	default:
		// Freeform on case: promote intake/answered → investigate before snapshot
		if sessionMode == ModeCase {
			reqMode = ModeCase
			if sessionPhase == sessionstore.PhaseIntake || sessionPhase == sessionstore.PhaseAnswered || sessionPhase == "" {
				b.promoteCasePhaseBeforeRun(item.threadID, sessionstore.PhaseInvestigate)
				sessionPhase = sessionstore.PhaseInvestigate
			}
		}
	}
	// defaultMode for new sessions
	if reqMode == "" && b.cfg != nil {
		reqMode = b.cfg.ProjectDefaultMode(project)
	}
	invTools := ""
	if b.cfg != nil {
		invTools = b.cfg.ProjectInvestigateTools(project)
	}
	pol := BuildRunPolicy(PolicyInput{
		SessionMode:      sessionMode,
		SessionPhase:     sessionPhase,
		ShipMode:         shipMode,
		Caps:             caps,
		ConfigYolo:       b.cfg != nil && b.cfg.YoloEnabled(),
		RequestedMode:    reqMode,
		RequestedRunKind: reqRunKind,
		ForceInvestigate: forceInv,
		InvestigateTools: invTools,
	})
	item.snapMode = pol.Mode
	item.snapPhase = pol.Phase
	item.snapRunKind = pol.RunKind
	if item.parsed.Kind == KindAgentReport {
		item.snapRunKind = RunKindReport // tells a restart whose turn it cut off
	}
	if item.parsed.Kind == KindShip {
		item.snapRunKind = RunKindShip // tells a restart that no agent is needed
	}
	item.snapAllowPR = pol.AllowPR
	item.snapAllowDirect = pol.AllowDirectShip
	item.policyCoerced = pol.Coerced
	if item.authorID == "" {
		item.authorID = item.actor.ID
		item.authorName = item.actor.DisplayName
	}
	if item.intentPreview == "" {
		item.intentPreview = intentPreview(item.parsed.Prompt, 80)
	}
}

// historyErrorFromResult picks a short failure reason for the history detail page.
func historyErrorFromResult(result grokrun.Result) string {
	if result.MaxTurnsReached || strings.Contains(result.Text, "Reached max turns") {
		return "Reached max turns before a final reply"
	}
	// One line: grok reports API errors as indented JSON.
	if msg := strings.Join(strings.Fields(result.Error), " "); msg != "" {
		return truncateRunes(msg, 240)
	}
	text := strings.TrimSpace(result.Text)
	if text != "" {
		first := text
		if i := strings.IndexByte(text, '\n'); i >= 0 {
			first = strings.TrimSpace(text[:i])
		}
		lower := strings.ToLower(first)
		if strings.HasPrefix(lower, "timed out") ||
			strings.HasPrefix(lower, "failed ") ||
			strings.HasPrefix(lower, "error:") {
			if len(first) > 240 {
				first = first[:240] + "…"
			}
			return first
		}
	}
	if result.Code != 0 {
		return fmt.Sprintf("%s exited with code %d", result.Agent.Label(), result.Code)
	}
	return "Run failed"
}

func (b *Bot) progressLoop(s *discordgo.Session, threadID, msgID, project string, job *runJob, thoughts *thoughtTracker, stop <-chan struct{}) {
	ticker := time.NewTicker(progressInterval)
	defer ticker.Stop()
	start := time.Now()
	if job != nil {
		start = job.start
	}
	for {
		select {
		case <-stop:
			return
		case <-ticker.C:
			activity, phases := "", ""
			if thoughts != nil {
				activity, phases = thoughts.Progress()
			}
			// Always publish for web StatusSnapshot / SSE chips.
			if thoughts != nil {
				b.publishRunActivity(threadID, thoughts.webActivity(), phases)
			} else {
				b.publishRunActivity(threadID, "", "")
			}
			if s == nil || msgID == "" || msgID == "noop" {
				continue
			}
			text := workingStatus(project, time.Since(start), activity, phases)
			if _, err := s.ChannelMessageEdit(threadID, msgID, text); err != nil {
				log.Printf("warn: progress edit thread=%s: %v", threadID, err)
			}
		}
	}
}

func workingStatus(project string, elapsed time.Duration, activity, phases string) string {
	var b strings.Builder
	if elapsed < time.Second {
		fmt.Fprintf(&b, "Working in **%s**… · Cancel button or `@Grok /cancel`", project)
	} else {
		fmt.Fprintf(&b, "Working in **%s**… · %s elapsed · Cancel button or `@Grok /cancel`",
			project, formatElapsed(elapsed))
	}
	phases = strings.TrimSpace(phases)
	if phases != "" {
		fmt.Fprintf(&b, "\n%s", phases)
	}
	activity = strings.TrimSpace(activity)
	if activity != "" {
		fmt.Fprintf(&b, "\n_%s_", activity)
	}
	return b.String()
}

func formatElapsed(d time.Duration) string {
	if d < 0 {
		d = 0
	}
	d = d.Round(time.Second)
	h := int(d.Hours())
	m := int(d.Minutes()) % 60
	sec := int(d.Seconds()) % 60
	switch {
	case h > 0:
		return fmt.Sprintf("%dh %dm", h, m)
	case m > 0:
		return fmt.Sprintf("%dm %ds", m, sec)
	default:
		return fmt.Sprintf("%ds", sec)
	}
}

func (b *Bot) ensureThread(s *discordgo.Session, m *discordgo.MessageCreate, name string) (string, error) {
	name = threadNameFromPrompt(name, m.Author.Username)

	if isThread(s, m.ChannelID) {
		if shouldRetitleThread(s, m.ChannelID) {
			if _, err := s.ChannelEdit(m.ChannelID, &discordgo.ChannelEdit{Name: name}); err != nil {
				log.Printf("warn: rename thread %s: %v", m.ChannelID, err)
			} else {
				log.Printf("task: renamed thread %s → %q", m.ChannelID, name)
			}
		}
		return m.ChannelID, nil
	}

	th, err := s.MessageThreadStartComplex(m.ChannelID, m.ID, &discordgo.ThreadStart{
		Name:                name,
		AutoArchiveDuration: 1440,
	})
	if err != nil {
		return "", fmt.Errorf("MessageThreadStartComplex: %w", err)
	}
	log.Printf("task: created thread %s name=%q", th.ID, name)
	return th.ID, nil
}

func threadNameFromPrompt(prompt, username string) string {
	summary := strings.Join(strings.Fields(prompt), " ")
	summary = strings.TrimSpace(summary)
	for _, p := range []string{"please ", "can you ", "could you ", "hey ", "hi "} {
		if len(summary) > len(p) && strings.EqualFold(summary[:len(p)], p) {
			summary = strings.TrimSpace(summary[len(p):])
		}
	}
	if summary == "" {
		summary = "task from " + username
	}

	const max = 100
	if len(summary) <= max {
		return summary
	}
	cut := strings.LastIndex(summary[:max-1], " ")
	if cut < max/3 {
		cut = max - 1
	}
	return strings.TrimSpace(summary[:cut]) + "…"
}

func shouldRetitleThread(s *discordgo.Session, channelID string) bool {
	ch, err := s.State.Channel(channelID)
	if err != nil {
		ch, err = s.Channel(channelID)
		if err != nil {
			return false
		}
	}
	name := strings.ToLower(strings.TrimSpace(ch.Name))
	return name == "" ||
		strings.HasPrefix(name, "grok:") ||
		strings.HasPrefix(name, "task from ")
}

func kindName(k Kind) string {
	switch k {
	case KindEmpty:
		return "empty"
	case KindHelp:
		return "help"
	case KindProjects:
		return "projects"
	case KindReset:
		return "reset"
	case KindStatus:
		return "status"
	case KindCancel:
		return "cancel"
	case KindFixCI:
		return "fix-ci"
	case KindClaim:
		return "claim"
	case KindHandOff:
		return "hand-off"
	case KindBrief:
		return "brief"
	case KindLabel:
		return "label"
	case KindBoard:
		return "board"
	case KindLink:
		return "link"
	case KindReview:
		return "review"
	case KindCheckpoint:
		return "checkpoint"
	case KindUndo:
		return "undo"
	case KindRestore:
		return "restore"
	case KindVerify:
		return "verify"
	case KindSync:
		return "sync"
	case KindComments:
		return "comments"
	case KindAddress:
		return "address"
	case KindWatch:
		return "watch"
	case KindUnwatch:
		return "unwatch"
	case KindTask:
		return "task"
	default:
		return fmt.Sprintf("kind(%d)", k)
	}
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "…"
}

func mentionsUser(m *discordgo.MessageCreate, userID string) bool {
	for _, u := range m.Mentions {
		if u.ID == userID {
			return true
		}
	}
	return strings.Contains(m.Content, "<@"+userID+">") || strings.Contains(m.Content, "<@!"+userID+">")
}

func isThread(s *discordgo.Session, channelID string) bool {
	ch, err := s.State.Channel(channelID)
	if err != nil {
		ch, err = s.Channel(channelID)
		if err != nil {
			return false
		}
	}
	return ch.Type == discordgo.ChannelTypeGuildPublicThread ||
		ch.Type == discordgo.ChannelTypeGuildPrivateThread ||
		ch.Type == discordgo.ChannelTypeGuildNewsThread
}

func ref(m *discordgo.MessageCreate) *discordgo.MessageReference {
	return &discordgo.MessageReference{
		MessageID: m.ID,
		ChannelID: m.ChannelID,
		GuildID:   m.GuildID,
	}
}

func sendChunks(s *discordgo.Session, channelID, text string) {
	sendChunksReply(s, channelID, text, nil)
}

// sendChunksReply posts text in Discord-safe chunks (≤ maxMsg). When reference is
// non-nil, the first chunk is a reply to that message; remaining chunks are plain
// channel messages so the full body can exceed Discord's 2000-char content limit.
func sendChunksReply(s *discordgo.Session, channelID, text string, reference *discordgo.MessageReference) {
	parts := splitMessage(text)
	log.Printf("reply: channel=%s parts=%d totalLen=%d", channelID, len(parts), len(text))
	for i, p := range parts {
		content := p
		if len(parts) > 1 {
			content = fmt.Sprintf("(%d/%d)\n%s", i+1, len(parts), p)
		}
		var err error
		if i == 0 && reference != nil {
			_, err = discordSendReply(s, channelID, content, reference)
		} else {
			_, err = discordSend(s, channelID, content)
		}
		if err != nil {
			log.Printf("error: send chunk %d/%d channel=%s: %v", i+1, len(parts), channelID, err)
			// Surface a short error so the thread is not left silent.
			if _, err2 := discordSend(s, channelID,
				fmt.Sprintf("Failed to post reply chunk %d/%d: %v", i+1, len(parts), err),
			); err2 != nil {
				log.Printf("error: send failure notice: %v", err2)
			}
		}
	}
}

// sanitizeDiscordContent strips bytes Discord rejects (NUL) while keeping
// #, ?, &, and other characters used in issue refs and query strings.
func sanitizeDiscordContent(s string) string {
	if s == "" {
		return s
	}
	s = strings.ReplaceAll(s, "\x00", "")
	if strings.TrimSpace(s) == "" {
		return "(empty response)"
	}
	return s
}

func splitMessage(text string) []string {
	if text == "" {
		return []string{"(empty response)"}
	}
	if len(text) <= maxMsg {
		return []string{text}
	}
	var parts []string
	rest := text
	for len(rest) > maxMsg {
		cut := strings.LastIndex(rest[:maxMsg], "\n")
		if cut < maxMsg/2 {
			cut = maxMsg
		}
		parts = append(parts, rest[:cut])
		rest = strings.TrimLeft(rest[cut:], "\n")
	}
	if rest != "" {
		parts = append(parts, rest)
	}
	return parts
}
