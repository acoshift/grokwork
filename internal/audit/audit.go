// Package audit appends structured JSONL events under data/audit/.
package audit

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// Common action kinds (extensible — any non-empty Action is allowed).
const (
	ActionConfigAddProject        = "config.add_project"
	ActionConfigAddProjectRepo    = "config.add_project_repo"
	ActionConfigRemoveProjectRepo = "config.remove_project_repo"
	ActionConfigRemoveProject     = "config.remove_project"
	ActionConfigSetLinear         = "config.set_project_linear"
	ActionConfigSetClickUp        = "config.set_project_clickup"
	ActionConfigSetProjectClaude  = "config.set_project_claude"
	ActionConfigSetFigma          = "config.set_project_figma"
	ActionConfigSetErrorsGCP      = "config.set_project_errors_gcp"
	ActionConfigSetErrorsSentry   = "config.set_project_errors_sentry"
	ActionConfigSetErrorsDeploys  = "config.set_project_errors_deploys"

	// Both rows name the secret and never have its value.
	ActionConfigSetProjectSecret    = "config.set_project_secret"
	ActionConfigRemoveProjectSecret = "config.remove_project_secret"

	ActionConfigGenerateErrorsDeploysToken = "config.generate_project_errors_deploys_token"

	ActionConfigRemoveUser       = "config.remove_user"
	ActionConfigSetTeam          = "config.set_team"
	ActionConfigRemoveTeam       = "config.remove_team"
	ActionConfigAddTeamMember    = "config.add_team_member"
	ActionConfigRemoveTeamMember = "config.remove_team_member"
	ActionConfigAddChannel       = "config.add_channel"
	ActionConfigRemoveChannel    = "config.remove_channel"
	ActionConfigSettings         = "config.settings"
	ActionWorktreePrune          = "worktree.prune"
	ActionWorktreePruneIdle      = "worktree.prune_idle"
	ActionLoginFail              = "login.fail"
	ActionLoginOK                = "login.ok"
	// Browser login tokens (internal/logintoken). Distinct from ActionLoginOK,
	// which is an OAuth callback, and from ActionAPITokenMint, which is a
	// machine credential. The plaintext secret is never an event field.
	ActionLoginTokenOK        = "login.token.ok"
	ActionLoginTokenFail      = "login.token.fail"
	ActionLoginTokenCreate    = "login.token.create"
	ActionLoginTokenRevoke    = "login.token.revoke"
	ActionIssueComment        = "issue.comment"
	ActionIssueClose          = "issue.close"
	ActionIssueCreate         = "issue.create"
	ActionIssueChecklistLink  = "issue.checklist.link"  // bot appended a session link to a tasklist line
	ActionIssueChecklistCheck = "issue.checklist.check" // bot flipped a tasklist box after all session PRs merged
	ActionPRComment           = "pr.comment"
	ActionPRClose             = "pr.close"
	ActionScheduleSave        = "schedule.save"
	ActionSchedulePause       = "schedule.pause"
	ActionScheduleResume      = "schedule.resume"
	ActionScheduleRun         = "schedule.run" // each start, by the clock or by hand
	ActionScheduleDelete      = "schedule.delete"
	ActionErrorWatchStop      = "error_watch.stop"
	ActionConfigSetErrorWatch = "config.set_project_error_watch"
	// ActionConfigSetErrorWatchWorkflow adds, changes, or removes a workflow that deploys.
	ActionConfigSetErrorWatchWorkflow = "config.set_project_error_watch_workflow"

	ActionConfigSetProjectChecks = "config.set_project_checks"
	// The GitHub App that sends check results. Rows never hold its key.
	ActionConfigSetGitHubApp        = "config.set_github_app"
	ActionConfigSetProjectGitHubApp = "config.set_project_github_app"
	// Checks of a pull request that a person started or stopped.
	ActionPRChecksRun      = "pr.checks.run"
	ActionPRChecksStop     = "pr.checks.stop"
	ActionPRMerge          = "pr.merge"
	ActionPRMergeCancel    = "pr.merge.cancel"  // taken out of the merge queue
	ActionPRUpdateBranch   = "pr.update_branch" // GitHub merge or rebase of the base into the PR head; not a PR merge
	ActionPRReviewSubmit   = "pr.review.submit"
	ActionPRReviewRequest  = "pr.review.request"
	ActionPRReviewCancel   = "pr.review.cancel"
	ActionPRReviewGitHub   = "pr.review.github"  // real gh pr review as the host gh user; unlike ActionPRReviewSubmit it can satisfy branch protection
	ActionPRImport         = "pr.import"         // background importer bound a GitHub PR grokwork did not open
	ActionAttachmentUpload = "attachment.upload" // file sent for a later session start
	ActionSessionFileLink  = "session.file.link" // one-time URL to download a session file over user MCP
	ActionSessionStart     = "session.start"     // Fix with Grok / web session start
	ActionSessionCancel    = "session.cancel"
	ActionSessionReset     = "session.reset"
	ActionSessionDequeue   = "session.dequeue"
	ActionSessionQueueEdit = "session.queue_edit"
	ActionSessionLabel     = "session.label"
	ActionSessionGoal      = "session.goal"
	ActionSessionClaim     = "session.claim"
	ActionSessionHandOff   = "session.handoff"
	// Messages between people. Their rows never hold a subject or text.
	ActionMessageSend           = "message.send"
	ActionMessageDiscord        = "message.discord"
	ActionHandOverOffer         = "handover.offer"
	ActionHandOverAnswer        = "handover.answer"
	ActionSessionWatch          = "session.watch"
	ActionSessionUnwatch        = "session.unwatch"
	ActionSessionWebhook        = "session.webhook"      // set or clear the URL called on idle
	ActionSessionWake           = "session.wake"         // set or clear the Grok Build agent woken on idle
	ActionSessionIssueLink      = "session.issue.link"   // bind a GitHub/Linear ticket to a unit
	ActionSessionIssueUnlink    = "session.issue.unlink" // drop one binding (or all, detail.scope=all)
	ActionErrorResolve          = "error.resolve"        // web write-back: provider status resolved|open
	ActionCommitReviewStart     = "commit.review.start"
	ActionPRQuickReviewStart    = "pr.quick_review.start"
	ActionPRReviewStart         = "pr.review.start" // agentic PR review → PR comment
	ActionProjectAgentMessage   = "project_agent.message"
	ActionProjectAgentReset     = "project_agent.reset"
	ActionPRAskStart            = "pr.ask.start" // throwaway in-page PR Q&A; never a session list row
	ActionGitFetch              = "git.fetch"
	ActionGitCherryPick         = "git.cherrypick"          // cherry-pick SHAs onto an allowlisted target branch and push
	ActionGitCherryPickContinue = "git.cherrypick.continue" // resolve conflict and continue/push
	ActionGitCherryPickAbort    = "git.cherrypick.abort"
	ActionGitCherryPickSuggest  = "git.cherrypick.suggest" // one-shot conflict resolution, no session
	ActionGitForcePush          = "git.forcepush"          // point an allowlisted target branch at one SHA (create, FF, or lease)
	ActionGitRevert             = "git.revert"             // revert one commit through a PR or a push
	ActionGitSync               = "git.sync"               // fetch + merge origin primary into a unit branch
	ActionGitCheckpoint         = "git.checkpoint"         // bot-owned local checkpoint ref
	ActionGitCheckpointRestore  = "git.checkpoint_restore" // hard reset a unit worktree to a checkpoint
	ActionSessionShip           = "session.ship"           // a held back direct ship, started by a person
	ActionVerifyRun             = "verify.run"             // project verify commands (shell, no model)
	ActionAccessDeny            = "access.deny"            // refused before any command ran
	// Next steps of a project-agent chat. Stop is what Grok Work ends by itself, and
	// its error is the reason.
	ActionNextStepAdd    = "project_agent.step.add"
	ActionNextStepRun    = "project_agent.step.run"
	ActionNextStepCancel = "project_agent.step.cancel"
	ActionNextStepStop   = "project_agent.step.stop"
	// Identity linking (internal/identity). A link changes which grants, threads
	// and spend a login resolves to, so both the grant and every refusal are
	// events — a refused link is exactly what a "someone tried to attach a login
	// to my account" report is checked against.
	ActionCursorKeySet   = "cursor_key.set" // a person's own key; detail never carries it
	ActionCursorKeyClear = "cursor_key.clear"
	// ActionReadyNoticeSet is a person's own switch: ready notices for a whole project.
	ActionReadyNoticeSet = "ready_notice.set"
	// ActionWeeklyNoticeSet is a person's own switch: the weekly summary in the inbox.
	ActionWeeklyNoticeSet = "weekly_notice.set"
	ActionIdentityLink    = "identity.link"
	ActionIdentityUnlink  = "identity.unlink"
	ActionAPITokenMint    = "api.token.mint"
	ActionAPITokenRevoke  = "api.token.revoke"
	// Case actions. Both surfaces write these strings; keep them here so the
	// Discord and web halves of one workflow cannot drift into two action names.
	ActionCaseEscalate       = "case.escalate"
	ActionCaseAnswer         = "case.answer"
	ActionCaseClose          = "case.close"
	ActionCaseReopen         = "case.reopen"
	ActionCaseCustomerUpdate = "case.customer_update"
	ActionCaseLink           = "case.link"
	ActionCaseUnlink         = "case.unlink"
	// GitHub Actions (workflow_dispatch from the web Actions page).
	ActionActionsDispatch = "actions.dispatch"
	// Project file storage (GCS). Local staging paths never enter details.
	ActionStorageUpload                     = "storage.upload"
	ActionStorageDelete                     = "storage.delete"
	ActionConfigSetProjectStorage           = "config.set_project_storage"
	ActionConfigSetGlobalStorage            = "config.set_global_storage"
	ActionConfigSetProjectPrimaryBranch     = "config.set_project_primary_branch"
	ActionConfigSetProjectCherryPickTargets = "config.set_project_cherry_pick_targets"
	// Agent control plane (markers + MCP). source=agent|agent-marker in detail.
	ActionAgentSessionDone    = "agent.session.done"
	ActionAgentSessionAbandon = "agent.session.abandon"
	ActionAgentReviewRequest  = "agent.review.request"
	ActionAgentStoragePut     = "agent.storage.put"
	ActionAgentStorageDelete  = "agent.storage.delete"
	ActionAgentSessionFile    = "agent.session.file"
	ActionAgentMemoryWrite    = "agent.memory.write"
	ActionAgentMemoryDelete   = "agent.memory.delete"
	ActionAgentRepoOpen       = "agent.repo.open"
	ActionAgentChecksRun      = "agent.checks.run"
	// Project notes changed by a person, or by an agent acting as one. Details
	// name the note and never hold its text.
	ActionMemoryWrite  = "memory.write"
	ActionMemoryDelete = "memory.delete"
	// Suggest reads past sessions for notes. Keeping one is a memory.write.
	ActionMemorySuggest = "memory.suggest"
	ActionMemoryReject  = "memory.reject"
	// Files of a project folder that a person changed on the page.
	ActionProjectFileWrite              = "project_file.write"
	ActionProjectFileDelete             = "project_file.delete"
	ActionProjectFileRestore            = "project_file.restore"
	ActionMemoryRestore                 = "memory.restore"
	ActionConfigSetProjectRepoWorktrees = "config.set_project_repo_worktrees"
	ActionConfigSetProjectMemory        = "config.set_project_memory"
	ActionConfigSetProjectMerge         = "config.set_project_merge"
	ActionConfigSetProjectQuickReview   = "config.set_project_quick_review"
	ActionConfigSetProjectSpendLimit    = "config.set_project_spend_limit"
)

// ActorAnonymous is used when web auth is off or no session is present.
const ActorAnonymous = "anonymous"

// Event is one append-only audit record.
type Event struct {
	Time   time.Time      `json:"time"`
	Action string         `json:"action"`
	Actor  string         `json:"actor"` // Discord snowflake, display name, or ActorAnonymous
	Role   string         `json:"role,omitempty"`
	Detail map[string]any `json:"detail,omitempty"`
	OK     bool           `json:"ok"`
	Error  string         `json:"error,omitempty"`
}

// Logger writes date-partitioned JSONL under dataDir/audit/YYYY-MM-DD.jsonl (0600).
type Logger struct {
	dir string
	mu  sync.Mutex
	now func() time.Time // tests inject
}

// New returns a logger rooted at dataDir/audit. dataDir is typically config.DataDir.
func New(dataDir string) (*Logger, error) {
	dir := filepath.Join(dataDir, "audit")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, fmt.Errorf("audit mkdir: %w", err)
	}
	return &Logger{dir: dir, now: time.Now}, nil
}

// Dir returns the audit directory path.
func (l *Logger) Dir() string {
	if l == nil {
		return ""
	}
	return l.dir
}

// Append writes one event. Nil logger is a no-op.
func (l *Logger) Append(ev Event) error {
	if l == nil {
		return nil
	}
	ev.Action = strings.TrimSpace(ev.Action)
	if ev.Action == "" {
		return fmt.Errorf("audit: empty action")
	}
	if strings.TrimSpace(ev.Actor) == "" {
		ev.Actor = ActorAnonymous
	}
	if ev.Time.IsZero() {
		if l.now != nil {
			ev.Time = l.now().UTC()
		} else {
			ev.Time = time.Now().UTC()
		}
	} else {
		ev.Time = ev.Time.UTC()
	}

	// Scrub here rather than at the call sites. Most of what lands in Error is
	// subprocess stderr — git, gh, a project's verify command — whose wording is
	// nobody's to control, and the audit file is kept, so one forgotten call site
	// is a permanent leak. Doing it in Append also makes the guarantee uniform
	// across surfaces: the Discord path scrubbed while the web path wrote gh
	// stderr verbatim, so the same action logged a path or not depending on which
	// button the operator happened to press.
	ev.Error = ScrubPaths(ev.Error)
	ev.Detail = scrubDetail(ev.Detail)

	l.mu.Lock()
	defer l.mu.Unlock()

	path := filepath.Join(l.dir, ev.Time.Format("2006-01-02")+".jsonl")
	raw, err := json.Marshal(ev)
	if err != nil {
		return err
	}
	raw = append(raw, '\n')

	f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return fmt.Errorf("audit open: %w", err)
	}
	defer f.Close()
	// Ensure mode stays 0600 even if umask widened create.
	_ = f.Chmod(0o600)
	if _, err := f.Write(raw); err != nil {
		return fmt.Errorf("audit write: %w", err)
	}
	return nil
}

// ReadDay loads all events from a single day file (for tests; the audit page uses Read).
func (l *Logger) ReadDay(day time.Time) ([]Event, error) {
	if l == nil {
		return nil, fmt.Errorf("audit: nil logger")
	}
	path := filepath.Join(l.dir, day.UTC().Format("2006-01-02")+".jsonl")
	raw, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	var out []Event
	for line := range strings.SplitSeq(string(raw), "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		var ev Event
		if err := json.Unmarshal([]byte(line), &ev); err != nil {
			return out, fmt.Errorf("audit parse: %w", err)
		}
		out = append(out, ev)
	}
	return out, nil
}
