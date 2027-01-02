package audit

import "strings"

// labels says what each action is, in words for the audit page. They name what
// was attempted and not that it worked: a refused action has the same label. An
// action without one shows its raw name. TestEveryActionHasALabel finds those.
var labels = map[string]string{
	ActionAccessDeny:        "Request without access",
	ActionLoginOK:           "Sign in",
	ActionLoginFail:         "Sign in",
	ActionLoginTokenOK:      "Sign in with a token",
	ActionLoginTokenFail:    "Sign in with a token",
	ActionLoginTokenCreate:  "Create a login token",
	ActionLoginTokenRevoke:  "Revoke a login token",
	ActionAPITokenMint:      "Create an API token",
	ActionAPITokenRevoke:    "Revoke an API token",
	ActionIdentityLink:      "Link a login to an account",
	ActionIdentityUnlink:    "Unlink a login",
	ActionCursorKeySet:      "Save a Cursor key",
	ActionCursorKeyClear:    "Remove a Cursor key",
	"ios.device.register":   "Add an iOS device",
	"ios.device.unregister": "Remove an iOS device",
	"push.device.add":       "Turn on notifications on a device",
	"push.device.remove":    "Turn off notifications on a device",

	ActionConfigSettings:                    "Change server settings",
	ActionConfigAddProject:                  "Add a project",
	ActionConfigRemoveProject:               "Remove a project",
	ActionConfigAddProjectRepo:              "Add a repository to a project",
	ActionConfigRemoveProjectRepo:           "Remove a repository from a project",
	"config.add_project_member":             "Add a project member",
	ActionConfigRemoveUser:                  "Remove a project member",
	ActionConfigSetTeam:                     "Save a team",
	ActionConfigRemoveTeam:                  "Remove a team",
	ActionConfigAddTeamMember:               "Add a team member",
	ActionConfigRemoveTeamMember:            "Remove a team member",
	"config.set_project_capability_user":    "Change a person’s role in a project",
	"config.remove_project_capability_user": "Remove a person’s role in a project",
	ActionConfigAddChannel:                  "Add a Discord channel",
	ActionConfigRemoveChannel:               "Remove a Discord channel",
	"config.set_project_channel":            "Change a project’s Discord channel",
	"config.set_guild":                      "Change the Discord server",
	ActionConfigSetLinear:                   "Change Linear settings",
	ActionConfigSetClickUp:                  "Change ClickUp settings",
	ActionConfigSetFigma:                    "Change Figma settings",
	ActionConfigSetProjectClaude:            "Change a project’s Claude account",
	ActionConfigSetProjectSecret:            "Set a secret of a project",
	ActionConfigRemoveProjectSecret:         "Remove a secret of a project",
	ActionConfigSetErrorsGCP:                "Change Google Cloud error settings",
	ActionConfigSetErrorsSentry:             "Change Sentry settings",
	ActionConfigSetErrorsDeploys:            "Change deploys.app error settings",
	ActionConfigGenerateErrorsDeploysToken:  "Create a deploys.app token",
	ActionConfigSetErrorWatch:               "Change the error watch",
	ActionConfigSetErrorWatchWorkflow:       "Change the deploys that the error watch knows",
	ActionConfigSetProjectChecks:            "Change check settings",
	ActionConfigSetGitHubApp:                "Change the GitHub App",
	ActionConfigSetProjectGitHubApp:         "Change a project’s GitHub App",
	ActionConfigSetProjectStorage:           "Change a project’s file storage",
	ActionConfigSetGlobalStorage:            "Change the global file storage",
	ActionConfigSetProjectPrimaryBranch:     "Change a project’s main branch",
	ActionConfigSetProjectCherryPickTargets: "Change cherry-pick branches",
	ActionConfigSetProjectRepoWorktrees:     "Change how a project opens repositories",
	ActionConfigSetProjectMemory:            "Turn project notes on or off",
	ActionConfigSetProjectMerge:             "Change merge settings",
	ActionConfigSetProjectQuickReview:       "Change quick review settings",
	ActionConfigSetProjectSpendLimit:        "Change a project’s spending limit",
	ActionReadyNoticeSet:                    "Choose ready to merge notices",
	ActionWeeklyNoticeSet:                   "Turn the weekly summary notice on or off",
	"config.set_project_actions_rule":       "Save a GitHub Actions rule",
	"config.remove_project_actions_rule":    "Remove a GitHub Actions rule",
	"config.set_project_agent_mcp":          "Change agent tool settings",
	"config.set_project_case_key":           "Change a project’s case key",
	"config.set_project_deploy_enabled":     "Turn deploys on or off",
	"config.set_project_deploy_env":         "Save a deploy environment",
	"config.remove_project_deploy_env":      "Remove a deploy environment",
	"config.set_project_deploy_env_var":     "Save a deploy variable",
	"config.remove_project_deploy_env_var":  "Remove a deploy variable",
	"config.set_project_disabled":           "Turn a project’s background work on or off",
	"config.set_project_fetch":              "Change fetch settings",
	"config.set_project_github":             "Change a project’s GitHub repositories",
	"config.set_project_mode":               "Change a project’s default mode",
	"config.set_project_safe_team":          "Change safe team mode",
	"config.set_project_ship":               "Change how a project ships",
	"config.set_project_sla":                "Change case deadlines",

	ActionSessionStart:        "Start or continue a session",
	ActionSessionCancel:       "Stop a run",
	ActionSessionReset:        "Reset a session",
	ActionSessionDequeue:      "Remove a queued message",
	ActionSessionQueueEdit:    "Change a queued message",
	ActionSessionLabel:        "Change a session’s label",
	ActionSessionGoal:         "Change a session’s goal",
	ActionSessionClaim:        "Take over a session",
	ActionSessionHandOff:      "Hand a session to someone",
	ActionMessageSend:         "Send a message to someone",
	ActionMessageDiscord:      "Choose messages on Discord",
	ActionHandOverOffer:       "Offer to hand over a session",
	ActionHandOverAnswer:      "Answer a hand-over",
	ActionSessionWatch:        "Watch a session",
	ActionSessionUnwatch:      "Stop watching a session",
	ActionSessionWebhook:      "Change a session’s webhook",
	ActionSessionWake:         "Change which agent a session wakes",
	ActionSessionIssueLink:    "Link an issue to a session",
	ActionSessionIssueUnlink:  "Unlink an issue from a session",
	ActionSessionFileLink:     "Make a download link for a session file",
	ActionSessionShip:         "Ship a session’s work",
	ActionAttachmentUpload:    "Upload an attachment",
	ActionVerifyRun:           "Run a session’s checks",
	ActionCommitReviewStart:   "Start a commit review",
	ActionAgentSessionDone:    "Agent marked its session done",
	ActionAgentSessionAbandon: "Agent gave up its session",
	ActionAgentSessionFile:    "Agent sent a file",
	ActionAgentRepoOpen:       "Agent opened a repository",
	ActionAgentChecksRun:      "Agent ran checks",
	ActionProjectAgentMessage: "Write to the project agent",
	ActionProjectAgentReset:   "Start a new project agent chat",
	ActionNextStepAdd:         "Write down a next step",
	ActionNextStepRun:         "Run a next step",
	ActionNextStepCancel:      "Cancel a next step",
	ActionNextStepStop:        "Next step stopped",
	"inbox.read":              "Mark the inbox as read",

	ActionCaseEscalate:       "Escalate a case",
	ActionCaseAnswer:         "Answer a case",
	ActionCaseClose:          "Close a case",
	ActionCaseReopen:         "Reopen a case",
	ActionCaseCustomerUpdate: "Write a customer update",
	ActionCaseLink:           "Link two cases",
	ActionCaseUnlink:         "Unlink two cases",

	ActionPRComment:          "Comment on a pull request",
	ActionPRClose:            "Close a pull request",
	ActionPRMerge:            "Merge a pull request",
	ActionPRMergeCancel:      "Stop a merge",
	ActionPRUpdateBranch:     "Update a pull request’s branch",
	ActionPRReviewSubmit:     "Give a team review",
	ActionPRReviewRequest:    "Ask for a review",
	ActionPRReviewCancel:     "Cancel a review request",
	ActionPRReviewGitHub:     "Review on GitHub",
	ActionPRReviewStart:      "Start a deep review",
	ActionPRQuickReviewStart: "Start a quick review",
	ActionPRAskStart:         "Ask about a pull request",
	ActionPRImport:           "Import a pull request",
	ActionPRChecksRun:        "Run checks of a pull request",
	ActionPRChecksStop:       "Stop checks of a pull request",
	ActionAgentReviewRequest: "Agent asked for a review",

	ActionIssueCreate:         "Create an issue",
	ActionIssueComment:        "Comment on an issue",
	ActionIssueClose:          "Close an issue",
	ActionIssueChecklistLink:  "Link a session in an issue’s checklist",
	ActionIssueChecklistCheck: "Tick an issue’s checklist",

	ActionGitFetch:              "Fetch from the remote",
	ActionGitCherryPick:         "Cherry-pick commits",
	ActionGitCherryPickContinue: "Continue a cherry-pick",
	ActionGitCherryPickAbort:    "Stop a cherry-pick",
	ActionGitCherryPickSuggest:  "Suggest a fix for a cherry-pick conflict",
	ActionGitForcePush:          "Force-push a branch",
	ActionGitRevert:             "Revert a commit",
	ActionGitSync:               "Update a session’s branch",
	ActionGitCheckpoint:         "Save a checkpoint",
	ActionGitCheckpointRestore:  "Restore a checkpoint",

	"deploy.trigger":      "Deploy",
	"deploy.cancel":       "Stop a deploy",
	"deploy.redeploy":     "Deploy again",
	ActionActionsDispatch: "Start a GitHub Actions workflow",

	ActionErrorResolve:   "Change an error’s status",
	ActionErrorWatchStop: "Error watch stopped",

	ActionStorageUpload:      "Upload a file",
	ActionStorageDelete:      "Delete a file",
	ActionAgentStoragePut:    "Agent uploaded a file",
	ActionAgentStorageDelete: "Agent deleted a file",
	ActionProjectFileWrite:   "Change a project file",
	ActionProjectFileDelete:  "Delete a project file",
	ActionProjectFileRestore: "Restore a project file",

	ActionMemoryWrite:       "Save a project note",
	ActionMemoryDelete:      "Delete a project note",
	ActionMemoryRestore:     "Restore a project note",
	ActionMemorySuggest:     "Ask for suggested notes",
	ActionMemoryReject:      "Reject a suggested note",
	ActionAgentMemoryWrite:  "Agent saved a project note",
	ActionAgentMemoryDelete: "Agent deleted a project note",

	ActionScheduleSave:   "Save a schedule",
	ActionSchedulePause:  "Pause a schedule",
	ActionScheduleResume: "Resume a schedule",
	ActionScheduleRun:    "Run a schedule",
	ActionScheduleDelete: "Delete a schedule",

	ActionWorktreePrune:     "Remove a worktree",
	ActionWorktreePruneIdle: "Remove idle worktrees",
}

// Label is an action in plain words, or its raw name when it has none.
func Label(action string) string {
	if l, ok := labels[action]; ok {
		return l
	}
	return action
}

// Kind is a group of actions, for a filter.
type Kind struct {
	Key, Label string
	prefixes   []string
}

// KindOther holds actions that no prefix covers.
const KindOther = "other"

var kinds = []Kind{
	{"access", "Sign-in and access", []string{"access.", "login.", "api.token.", "identity.", "cursor_key.", "ios.device.", "push.device."}},
	{"settings", "Settings", []string{"config."}},
	{"sessions", "Sessions", []string{"session.", "agent.session.", "agent.repo.", "agent.checks.", "attachment.", "verify.", "commit.review.", "project_agent."}},
	{"messages", "Messages", []string{"message.", "handover."}},
	{"cases", "Cases", []string{"case."}},
	{"prs", "Pull requests", []string{"pr.", "agent.review.", "ready_notice.", "weekly_notice."}},
	{"issues", "Issues", []string{"issue."}},
	{"git", "Git", []string{"git."}},
	{"deploys", "Deploys and Actions", []string{"deploy.", "actions."}},
	{"errors", "Errors", []string{"error.", "error_watch."}},
	{"files", "Files", []string{"storage.", "agent.storage.", "project_file."}},
	{"notes", "Project notes", []string{"memory.", "agent.memory."}},
	{"schedules", "Schedules", []string{"schedule."}},
	{"worktrees", "Worktrees", []string{"worktree."}},
	{KindOther, "Other", nil},
}

// Kinds lists the groups in the order to show them.
func Kinds() []Kind { return kinds }

// KindOf is the key of an action's group.
func KindOf(action string) string {
	for _, k := range kinds {
		for _, p := range k.prefixes {
			if strings.HasPrefix(action, p) {
				return k.Key
			}
		}
	}
	return KindOther
}
