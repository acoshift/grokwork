// Package usermcp is the grokwork-user MCP catalog and JSON-RPC transport.
// It is distinct from internal/agentmcp (in-session grokwork tools).
package usermcp

import "github.com/acoshift/grokwork/internal/config"

// ServerName is the MCP serverInfo.name advertised on initialize.
const ServerName = "grokwork-user"

// ProtocolVersion is the MCP protocol this server speaks.
const ProtocolVersion = "2024-11-05"

// Tool names for the first-cut grokwork-user catalog.
const (
	ToolWhoami          = "whoami"
	ToolProjectsList    = "projects_list"
	ToolProjectGet      = "project_get"
	ToolSessionsList    = "sessions_list"
	ToolSessionGet      = "session_get"
	ToolSessionDiff     = "session_diff"
	ToolSearch          = "search"
	ToolUploadCreate    = "upload_create"
	ToolSessionStart    = "session_start"
	ToolSessionContinue = "session_continue"
	ToolSessionCancel   = "session_cancel"
	ToolSessionStatus   = "session_status"
	ToolSessionClaim    = "session_claim"
	ToolSessionLabel    = "session_label"
	ToolSessionGoal     = "session_goal"
	ToolSessionReset    = "session_reset"
	ToolSessionDequeue  = "session_dequeue"
	ToolSessionWatch    = "session_watch"
	ToolSessionUnwatch  = "session_unwatch"
	ToolSessionWake     = "session_wake"

	ToolProjectAgentSend = "project_agent_send"

	ToolCasesList             = "cases_list"
	ToolCaseGet               = "case_get"
	ToolCaseCreate            = "case_create"
	ToolCaseEscalate          = "case_escalate"
	ToolCaseAnswer            = "case_answer"
	ToolCaseClose             = "case_close"
	ToolCaseReopen            = "case_reopen"
	ToolCaseCustomerUpdate    = "case_customer_update"
	ToolCaseLink              = "case_link"
	ToolCaseUnlink            = "case_unlink"
	ToolIssuesList            = "issues_list"
	ToolIssueGet              = "issue_get"
	ToolIssueCreate           = "issue_create"
	ToolIssueComment          = "issue_comment"
	ToolIssueClose            = "issue_close"
	ToolIssueFix              = "issue_fix"
	ToolIssueImplement        = "issue_implement"
	ToolIssuePlan             = "issue_plan"
	ToolIssueItemStart        = "issue_item_start"
	ToolLinearList            = "linear_list"
	ToolLinearGet             = "linear_get"
	ToolLinearFix             = "linear_fix"
	ToolClickUpList           = "clickup_list"
	ToolClickUpGet            = "clickup_get"
	ToolClickUpFix            = "clickup_fix"
	ToolErrorsList            = "errors_list"
	ToolErrorGet              = "error_get"
	ToolErrorInvestigate      = "error_investigate"
	ToolErrorFix              = "error_fix"
	ToolErrorResolve          = "error_resolve"
	ToolPRGet                 = "pr_get"
	ToolPRDiff                = "pr_diff"
	ToolPRComment             = "pr_comment"
	ToolPRClose               = "pr_close"
	ToolPRTeamReview          = "pr_team_review"
	ToolPRGitHubReview        = "pr_github_review"
	ToolPRReviewRequest       = "pr_review_request"
	ToolPRReviewRequestCancel = "pr_review_request_cancel"
	ToolPRAddressCI           = "pr_address_ci"
	ToolPRAddressReview       = "pr_address_review"
	ToolPRAgentReview         = "pr_agent_review"
	ToolPRAsk                 = "pr_ask"
	ToolPRResolveConflicts    = "pr_resolve_conflicts"
	ToolPRUpdateBranch        = "pr_update_branch"
	ToolPRMerge               = "pr_merge"
	ToolCommitsList           = "commits_list"
	ToolCommitGet             = "commit_get"
	ToolCommitDiff            = "commit_diff"
	ToolCommitReview          = "commit_review"
	ToolCodeList              = "code_list"
	ToolCodeRead              = "code_read"
	ToolInboxList             = "inbox_list"
	ToolTodayList             = "today_list"
	ToolShipList              = "ship_list"
	ToolReviewsList           = "reviews_list"

	ToolDeployList                    = "deploy_list"
	ToolDeployGet                     = "deploy_get"
	ToolDeployLog                     = "deploy_log"
	ToolDeployTrigger                 = "deploy_trigger"
	ToolDeployCancel                  = "deploy_cancel"
	ToolDeployRedeploy                = "deploy_redeploy"
	ToolDeployGenerate                = "deploy_generate"
	ToolActionsList                   = "actions_list"
	ToolActionsRun                    = "actions_run"
	ToolActionsDispatch               = "actions_dispatch"
	ToolFilesList                     = "files_list"
	ToolFilesDownload                 = "files_download"
	ToolFilesUpload                   = "files_upload"
	ToolFilesDelete                   = "files_delete"
	ToolCommitsFetch                  = "commits_fetch"
	ToolCodeFetch                     = "code_fetch"
	ToolCommitsCherryPick             = "commits_cherrypick"
	ToolCommitRevert                  = "commit_revert"
	ToolConfigGet                     = "config_get"
	ToolConfigProjectDisabled         = "config_project_disabled"
	ToolConfigProjectMembersAdd       = "config_project_members_add"
	ToolConfigProjectMembersRemove    = "config_project_members_remove"
	ToolConfigProjectTeamSet          = "config_project_team_set"
	ToolConfigProjectTeamRemove       = "config_project_team_remove"
	ToolConfigProjectTeamMemberAdd    = "config_project_team_member_add"
	ToolConfigProjectTeamMemberRemove = "config_project_team_member_remove"
	ToolConfigProjectMode             = "config_project_mode"
	ToolConfigProjectShip             = "config_project_ship"
	ToolConfigProjectSafeTeam         = "config_project_safe_team"
	ToolConfigChannelAdd              = "config_channel_add"
	ToolConfigChannelRemove           = "config_channel_remove"
	ToolConfigRun                     = "config_run"
	ToolConfigUserMCP                 = "config_user_mcp"
	ToolWorktreesList                 = "worktrees_list"
	ToolWorktreesPrune                = "worktrees_prune"
	ToolWorktreesPruneIdle            = "worktrees_prune_idle"
	ToolAPITokensList                 = "api_tokens_list"
	ToolAPITokensMint                 = "api_tokens_mint"
	ToolAPITokensRevoke               = "api_tokens_revoke"
)

// ToolDef is an MCP tools/list entry. Shape matches agentmcp.ToolDef.
type ToolDef struct {
	Name        string         `json:"name"`
	Description string         `json:"description"`
	InputSchema map[string]any `json:"inputSchema"`
}

// Gates is the caller's web role plus host feature flags used to filter tools/list.
// Hiding a tool is not authorization; tools/call re-checks the same gates.
type Gates struct {
	Role          config.WebRole
	StartSessions bool
	GitHubWrites  bool
	Merge         bool
	PRReviews     bool
	Deploy        bool
	Storage       bool
	ProjectAgent  bool
	GrokBuildHook bool
}

// ToolDefs returns the full first-cut grokwork-user catalog.
func ToolDefs() []ToolDef {
	obj := func(props map[string]any, required ...string) map[string]any {
		s := map[string]any{"type": "object", "properties": props}
		if len(required) > 0 {
			s["required"] = required
		}
		return s
	}
	str := map[string]any{"type": "string"}
	num := map[string]any{"type": "integer"}
	boolean := map[string]any{"type": "boolean"}
	uploads := map[string]any{"type": "array", "items": str, "description": "Upload ids from upload_create, to attach files. Up to 10."}
	return []ToolDef{
		{Name: ToolWhoami, Description: "Signed-in identity: actor id, display name, web role, visible projects, feature flags, and per-project capabilities. No secrets.", InputSchema: obj(nil)},
		{Name: ToolProjectsList, Description: "List projects the caller may see.", InputSchema: obj(nil)},
		{Name: ToolProjectGet, Description: "Project overview counts for one visible project. agentSessionId is the caller's chat with the project's agent, once there is one.", InputSchema: obj(map[string]any{"project": str}, "project")},
		{Name: ToolSessionsList, Description: "List visible sessions. Optional filters: project, mine (sessions the caller owns or co-owns), state (all, active, running, closed, or a board label), q (text in the goal, last prompt, user, or id). limit returns the newest N; total is the count before limit. Hidden projects are omitted.", InputSchema: obj(map[string]any{
			"project": str, "mine": boolean, "state": str, "q": str, "limit": num,
		})},
		{Name: ToolSessionGet, Description: "Open one session: metadata, live run state, and capped recent turns. Hidden or missing ids look the same.", InputSchema: obj(map[string]any{"sessionId": str}, "sessionId")},
		{Name: ToolSessionDiff, Description: "Session worktree diff file index, or one file's hunks when path is set.", InputSchema: obj(map[string]any{"sessionId": str, "path": str}, "sessionId")},
		{Name: ToolSearch, Description: "Search visible cases, sessions, PRs, issues, and optionally commits. Visibility is applied before ranking.", InputSchema: obj(map[string]any{"q": str, "project": str}, "q")},
		{Name: ToolUploadCreate, Description: "Get a one-time URL for attaching a file of up to 500 MiB to session_start, session_continue, or case_create. Run the returned curl command (HTTP PUT of the raw bytes, no Authorization header), then pass uploadId in that tool's uploads argument. Call once per file. Do not paste file content into a prompt.", InputSchema: obj(map[string]any{"name": str}, "name")},
		{Name: ToolSessionStart, Description: "Start a freeform session from a project. Discord thread when the gateway is up and a channel is mapped; otherwise a web-native unit. mode is fix, investigate, explain, plan, or operate; empty uses the project default.", InputSchema: obj(map[string]any{
			"project": str, "prompt": str, "title": str, "mode": str, "model": str, "uploads": uploads,
		}, "project", "prompt")},
		{Name: ToolSessionContinue, Description: "Queue a follow-up prompt on a visible session. Any project member may continue; ownership is not required.", InputSchema: obj(map[string]any{
			"sessionId": str, "prompt": str, "uploads": uploads,
		}, "sessionId", "prompt")},
		{Name: ToolSessionCancel, Description: "Cancel the active run on a session the caller may control (owner, co-owner, or web admin).", InputSchema: obj(map[string]any{"sessionId": str}, "sessionId")},
		{Name: ToolSessionStatus, Description: "Live run state for one session: running, queueLen, activity. Idle means running is false and queueLen is 0.", InputSchema: obj(map[string]any{"sessionId": str}, "sessionId")},
		{Name: ToolSessionClaim, Description: "Claim ownership of a visible session.", InputSchema: obj(map[string]any{"sessionId": str}, "sessionId")},
		{Name: ToolSessionLabel, Description: "Set a session board label.", InputSchema: obj(map[string]any{"sessionId": str, "label": str}, "sessionId", "label")},
		{Name: ToolSessionGoal, Description: "Set a session goal.", InputSchema: obj(map[string]any{"sessionId": str, "goal": str}, "sessionId", "goal")},
		{Name: ToolSessionReset, Description: "Abandon a session the caller may control.", InputSchema: obj(map[string]any{"sessionId": str}, "sessionId")},
		{Name: ToolSessionDequeue, Description: "Remove a queued follow-up. index is the queue position.", InputSchema: obj(map[string]any{"sessionId": str, "index": num}, "sessionId")},
		{Name: ToolSessionWatch, Description: "Watch a session for run-finished pings.", InputSchema: obj(map[string]any{"sessionId": str}, "sessionId")},
		{Name: ToolSessionUnwatch, Description: "Stop watching a session.", InputSchema: obj(map[string]any{"sessionId": str}, "sessionId")},

		{Name: ToolSessionWake, Description: "For Grok Build agents: get a message in your own chat each time this session goes idle (its run ended and nothing is queued), instead of polling session_status. Call it once per session, right after the tool that started or continued it. agentId is your own agent id (bc-...); leave it empty to stop. One agent per session: a new id replaces the last. If the reply says idle is true, the session is already idle and no message is coming for that run, so read it now with session_get.", InputSchema: obj(map[string]any{"sessionId": str, "agentId": str}, "sessionId")},

		{Name: ToolProjectAgentSend, Description: "Send a message to the caller's own chat with a project's agent, for example to hand over a plan. The agent starts and follows sessions on that project as the caller. It merges, closes, and deploys with no confirm step when the message asks for it. It sees its own chat and this message, not your conversation, and it cannot open files: put the whole plan in message and say what to do with it. Returns at once with the chat's sessionId; a message sent while the agent works is queued. When session_status shows idle, read the reply with session_get, where a turn of kind notice is a status line and not a reply. The agent does not wait for the sessions it starts, so do not ask it to report back: its reply names them, and session_status and session_get follow them.", InputSchema: obj(map[string]any{
			"project": str, "message": str,
		}, "project", "message")},

		{Name: ToolCasesList, Description: "List visible cases. Optional project, phase, owner, and severity filters.", InputSchema: obj(map[string]any{"project": str, "phase": str, "owner": str, "severity": str})},
		{Name: ToolCaseGet, Description: "Open one case by session id or case key. Forbidden and missing look the same.", InputSchema: obj(map[string]any{"sessionId": str, "key": str})},
		{Name: ToolCaseCreate, Description: "File a new case on a project.", InputSchema: obj(map[string]any{"project": str, "title": str, "notes": str, "severity": str, "customerRef": str, "uploads": uploads}, "project", "title")},
		{Name: ToolCaseEscalate, Description: "Escalate a case to engineering.", InputSchema: obj(map[string]any{"sessionId": str, "note": str}, "sessionId")},
		{Name: ToolCaseAnswer, Description: "Mark a case answered.", InputSchema: obj(map[string]any{"sessionId": str, "note": str}, "sessionId")},
		{Name: ToolCaseClose, Description: "Close a case the caller may control.", InputSchema: obj(map[string]any{"sessionId": str, "note": str}, "sessionId")},
		{Name: ToolCaseReopen, Description: "Reopen a closed case.", InputSchema: obj(map[string]any{"sessionId": str, "note": str}, "sessionId")},
		{Name: ToolCaseCustomerUpdate, Description: "Record a customer-facing update on a case.", InputSchema: obj(map[string]any{"sessionId": str, "body": str}, "sessionId", "body")},
		{Name: ToolCaseLink, Description: "Link a related case in the same project.", InputSchema: obj(map[string]any{"sessionId": str, "key": str}, "sessionId", "key")},
		{Name: ToolCaseUnlink, Description: "Remove an outbound related-case link.", InputSchema: obj(map[string]any{"sessionId": str, "key": str}, "sessionId", "key")},

		{Name: ToolIssuesList, Description: "List GitHub issues for a project repo.", InputSchema: obj(map[string]any{"project": str, "owner": str, "repo": str, "state": str}, "project")},
		{Name: ToolIssueGet, Description: "Open one GitHub issue.", InputSchema: obj(map[string]any{"project": str, "number": num, "owner": str, "repo": str}, "project", "number")},
		{Name: ToolIssueCreate, Description: "Create a GitHub issue. kind is required: feature or bug.", InputSchema: obj(map[string]any{"project": str, "title": str, "body": str, "kind": str, "owner": str, "repo": str}, "project", "title", "kind")},
		{Name: ToolIssueComment, Description: "Comment on a GitHub issue.", InputSchema: obj(map[string]any{"project": str, "number": num, "body": str, "owner": str, "repo": str}, "project", "number", "body")},
		{Name: ToolIssueClose, Description: "Close a GitHub issue with a comment.", InputSchema: obj(map[string]any{"project": str, "number": num, "body": str, "owner": str, "repo": str}, "project", "number", "body")},
		{Name: ToolIssueFix, Description: "Start Fix with Grok for a GitHub issue.", InputSchema: obj(map[string]any{"project": str, "number": num, "owner": str, "repo": str, "model": str, "extra": str}, "project", "number")},
		{Name: ToolIssueImplement, Description: "Start an implement session for a GitHub issue.", InputSchema: obj(map[string]any{"project": str, "number": num, "owner": str, "repo": str, "model": str}, "project", "number")},
		{Name: ToolIssuePlan, Description: "Start a plan session for a GitHub issue.", InputSchema: obj(map[string]any{"project": str, "number": num, "owner": str, "repo": str}, "project", "number")},
		{Name: ToolIssueItemStart, Description: "Start a session for one planned issue item.", InputSchema: obj(map[string]any{"project": str, "number": num, "item": str, "owner": str, "repo": str}, "project", "number", "item")},
		{Name: ToolLinearList, Description: "List Linear issues for a project.", InputSchema: obj(map[string]any{"project": str}, "project")},
		{Name: ToolLinearGet, Description: "Open one Linear issue.", InputSchema: obj(map[string]any{"project": str, "identifier": str}, "project", "identifier")},
		{Name: ToolLinearFix, Description: "Start Fix with Grok for a Linear issue.", InputSchema: obj(map[string]any{"project": str, "identifier": str, "model": str, "extra": str}, "project", "identifier")},
		{Name: ToolClickUpList, Description: "List ClickUp tasks for a project.", InputSchema: obj(map[string]any{"project": str}, "project")},
		{Name: ToolClickUpGet, Description: "Open one ClickUp task.", InputSchema: obj(map[string]any{"project": str, "id": str}, "project", "id")},
		{Name: ToolClickUpFix, Description: "Start Fix with Grok for a ClickUp task.", InputSchema: obj(map[string]any{"project": str, "id": str, "model": str, "extra": str}, "project", "id")},
		{Name: ToolErrorsList, Description: "List production error groups for a project.", InputSchema: obj(map[string]any{"project": str, "src": str}, "project")},
		{Name: ToolErrorGet, Description: "Open one production error group. src deploys also needs location and name from errors_list.", InputSchema: obj(map[string]any{"project": str, "src": str, "id": str, "location": str, "name": str}, "project", "src", "id")},
		{Name: ToolErrorInvestigate, Description: "Start an investigate session for a production error.", InputSchema: obj(map[string]any{"project": str, "src": str, "id": str, "location": str, "name": str, "extra": str}, "project", "src", "id")},
		{Name: ToolErrorFix, Description: "Start a fix session for a production error.", InputSchema: obj(map[string]any{"project": str, "src": str, "id": str, "model": str, "location": str, "name": str, "extra": str}, "project", "src", "id")},
		{Name: ToolErrorResolve, Description: "Mark a production error resolved.", InputSchema: obj(map[string]any{"project": str, "src": str, "id": str}, "project", "src", "id")},

		{Name: ToolPRGet, Description: "Open one pull request.", InputSchema: obj(map[string]any{"owner": str, "repo": str, "number": num, "project": str}, "owner", "repo", "number")},
		{Name: ToolPRDiff, Description: "PR diff file index, or one file's hunks when path is set.", InputSchema: obj(map[string]any{"owner": str, "repo": str, "number": num, "path": str, "project": str}, "owner", "repo", "number")},
		{Name: ToolPRComment, Description: "Comment on a pull request.", InputSchema: obj(map[string]any{"owner": str, "repo": str, "number": num, "body": str, "project": str}, "owner", "repo", "number", "body")},
		{Name: ToolPRClose, Description: "Close a pull request.", InputSchema: obj(map[string]any{"owner": str, "repo": str, "number": num, "project": str}, "owner", "repo", "number")},
		{Name: ToolPRTeamReview, Description: "Record a grokwork-local team review verdict. This is not a GitHub approval.", InputSchema: obj(map[string]any{"owner": str, "repo": str, "number": num, "verdict": str, "body": str, "project": str}, "owner", "repo", "number", "verdict")},
		{Name: ToolPRGitHubReview, Description: "Submit a real GitHub review as the host gh user. verdict is approve, request-changes, or comment.", InputSchema: obj(map[string]any{"owner": str, "repo": str, "number": num, "verdict": str, "body": str, "project": str}, "owner", "repo", "number", "verdict")},
		{Name: ToolPRReviewRequest, Description: "Request a team review.", InputSchema: obj(map[string]any{"owner": str, "repo": str, "number": num, "reviewerId": str, "note": str, "project": str}, "owner", "repo", "number", "reviewerId")},
		{Name: ToolPRReviewRequestCancel, Description: "Cancel a team review request.", InputSchema: obj(map[string]any{"owner": str, "repo": str, "number": num, "project": str}, "owner", "repo", "number")},
		{Name: ToolPRAddressCI, Description: "Start Address CI for a pull request.", InputSchema: obj(map[string]any{"owner": str, "repo": str, "number": num, "project": str, "threadId": str, "forceNew": boolean, "model": str, "extra": str}, "owner", "repo", "number")},
		{Name: ToolPRAddressReview, Description: "Start Address review for a pull request.", InputSchema: obj(map[string]any{"owner": str, "repo": str, "number": num, "project": str, "threadId": str, "forceNew": boolean, "model": str, "extra": str}, "owner", "repo", "number")},
		{Name: ToolPRAgentReview, Description: "Start an agent PR review in a new session. Posts one PR comment; files no issues.", InputSchema: obj(map[string]any{"owner": str, "repo": str, "number": num, "project": str, "model": str, "extra": str}, "owner", "repo", "number")},
		{Name: ToolPRAsk, Description: "Ask a question about a pull request.", InputSchema: obj(map[string]any{"owner": str, "repo": str, "number": num, "prompt": str, "project": str}, "owner", "repo", "number", "prompt")},
		{Name: ToolPRResolveConflicts, Description: "Start a session to resolve PR conflicts.", InputSchema: obj(map[string]any{"owner": str, "repo": str, "number": num, "project": str, "extra": str}, "owner", "repo", "number")},
		{Name: ToolPRUpdateBranch, Description: "Update the PR branch from its base via GitHub.", InputSchema: obj(map[string]any{"owner": str, "repo": str, "number": num, "project": str}, "owner", "repo", "number")},
		{Name: ToolPRMerge, Description: "Merge a pull request. Runs in the background: waits for checks and may start a fix session before it merges. Requires features.merge.", InputSchema: obj(map[string]any{"owner": str, "repo": str, "number": num, "method": str, "project": str}, "owner", "repo", "number")},

		{Name: ToolCommitsList, Description: "List recent commits for a project repo.", InputSchema: obj(map[string]any{"project": str, "repo": str, "ref": str}, "project")},
		{Name: ToolCommitGet, Description: "Open one commit.", InputSchema: obj(map[string]any{"project": str, "sha": str, "repo": str}, "project", "sha")},
		{Name: ToolCommitDiff, Description: "Commit diff file index, or one file's hunks when path is set.", InputSchema: obj(map[string]any{"project": str, "sha": str, "path": str, "repo": str}, "project", "sha")},
		{Name: ToolCommitReview, Description: "Start a commit review session.", InputSchema: obj(map[string]any{"project": str, "sha": str, "repo": str, "model": str, "extra": str}, "project", "sha")},
		{Name: ToolCodeList, Description: "List files in a project checkout.", InputSchema: obj(map[string]any{"project": str, "path": str, "repo": str, "ref": str}, "project")},
		{Name: ToolCodeRead, Description: "Read one file from a project checkout.", InputSchema: obj(map[string]any{"project": str, "path": str, "repo": str, "ref": str}, "project", "path")},
		{Name: ToolInboxList, Description: "List the caller's inbox.", InputSchema: obj(nil)},
		{Name: ToolTodayList, Description: "List today / waiting-on-you items. Optional project filter.", InputSchema: obj(map[string]any{"project": str})},
		{Name: ToolShipList, Description: "List the ship board. Optional project filter.", InputSchema: obj(map[string]any{"project": str, "state": str})},
		{Name: ToolReviewsList, Description: "List team reviews assigned to the caller. Optional project filter.", InputSchema: obj(map[string]any{"project": str})},

		{Name: ToolDeployList, Description: "List deploy runs for a project.", InputSchema: obj(map[string]any{"project": str}, "project")},
		{Name: ToolDeployGet, Description: "Open one deploy run.", InputSchema: obj(map[string]any{"project": str, "runId": str}, "project", "runId")},
		{Name: ToolDeployLog, Description: "Read the tail of one step of a deploy run log. step is the step index; omitted reads the current step.", InputSchema: obj(map[string]any{"project": str, "runId": str, "step": num}, "project", "runId")},
		{Name: ToolDeployTrigger, Description: "Trigger a deploy. Gated environments require expectSha.", InputSchema: obj(map[string]any{"project": str, "env": str, "ref": str, "expectSha": str, "service": str, "owner": str, "repo": str}, "project", "env")},
		{Name: ToolDeployCancel, Description: "Cancel a running deploy.", InputSchema: obj(map[string]any{"project": str, "runId": str}, "project", "runId")},
		{Name: ToolDeployRedeploy, Description: "Redeploy a previous run's pinned SHA.", InputSchema: obj(map[string]any{"project": str, "runId": str}, "project", "runId")},
		{Name: ToolDeployGenerate, Description: "Start a session that writes the deploy pipeline.", InputSchema: obj(map[string]any{"project": str}, "project")},
		{Name: ToolActionsList, Description: "List GitHub Actions runs and dispatchable workflows.", InputSchema: obj(map[string]any{"project": str, "owner": str, "repo": str}, "project")},
		{Name: ToolActionsRun, Description: "Open one Actions run.", InputSchema: obj(map[string]any{"project": str, "runId": str, "owner": str, "repo": str}, "project", "runId")},
		{Name: ToolActionsDispatch, Description: "Dispatch a GitHub Actions workflow.", InputSchema: obj(map[string]any{"project": str, "workflow": str, "ref": str, "owner": str, "repo": str}, "project", "workflow", "ref")},
		{Name: ToolFilesList, Description: "List project storage files.", InputSchema: obj(map[string]any{"project": str, "prefix": str}, "project")},
		{Name: ToolFilesDownload, Description: "Download one project storage object as base64.", InputSchema: obj(map[string]any{"project": str, "key": str}, "project", "key")},
		{Name: ToolFilesUpload, Description: "Upload a project storage object. encoding is text or base64.", InputSchema: obj(map[string]any{"project": str, "key": str, "content": str, "encoding": str, "contentType": str}, "project", "key", "content")},
		{Name: ToolFilesDelete, Description: "Delete a project storage object.", InputSchema: obj(map[string]any{"project": str, "key": str}, "project", "key")},
		{Name: ToolCommitsFetch, Description: "Fetch origin for a project repo.", InputSchema: obj(map[string]any{"project": str, "repo": str}, "project")},
		{Name: ToolCodeFetch, Description: "Fetch origin for the code browser.", InputSchema: obj(map[string]any{"project": str, "repo": str}, "project")},
		{Name: ToolCommitRevert, Description: "Revert one commit on a branch that has it. Empty target is the project primary. commit_get revertTargets lists the branches and whether each opens a pull request or is pushed directly. Never force-pushes and never merges: status pr_opened means a person still has to merge the pull request. A conflict is an error and pushes nothing.", InputSchema: obj(map[string]any{"project": str, "sha": str, "target": str, "repo": str}, "project", "sha")},
		{Name: ToolCommitsCherryPick, Description: "Cherry-pick commits onto an allowlisted branch.", InputSchema: obj(map[string]any{"project": str, "target": str, "shas": map[string]any{"type": "array", "items": str}, "repo": str}, "project", "target", "shas")},
		{Name: ToolConfigGet, Description: "Read non-secret host and project config. Web admin only.", InputSchema: obj(map[string]any{"project": str})},
		{Name: ToolConfigProjectDisabled, Description: "Turn a project's background jobs on or off. Web admin only.", InputSchema: obj(map[string]any{"project": str, "disabled": boolean}, "project", "disabled")},
		{Name: ToolConfigProjectMembersAdd, Description: "Add a direct project member (allowedUserIds). Optional template sets an explicit role. Web admin only.", InputSchema: obj(map[string]any{"project": str, "id": str, "template": str}, "project", "id")},
		{Name: ToolConfigProjectMembersRemove, Description: "Remove a direct project member from allowedUserIds. Web admin only.", InputSchema: obj(map[string]any{"project": str, "id": str}, "project", "id")},
		{Name: ToolConfigProjectTeamSet, Description: "Create or update a project team label and capability template. Web admin only.", InputSchema: obj(map[string]any{"project": str, "key": str, "label": str, "capabilities": str}, "project", "key")},
		{Name: ToolConfigProjectTeamRemove, Description: "Remove a project team and every grant it carried. Web admin only.", InputSchema: obj(map[string]any{"project": str, "key": str}, "project", "key")},
		{Name: ToolConfigProjectTeamMemberAdd, Description: "Add a member to a project team. Web admin only.", InputSchema: obj(map[string]any{"project": str, "key": str, "id": str}, "project", "key", "id")},
		{Name: ToolConfigProjectTeamMemberRemove, Description: "Remove a member from a project team. Web admin only.", InputSchema: obj(map[string]any{"project": str, "key": str, "id": str}, "project", "key", "id")},
		{Name: ToolConfigProjectMode, Description: "Set a project's default session mode. Web admin only.", InputSchema: obj(map[string]any{"project": str, "defaultMode": str}, "project")},
		{Name: ToolConfigProjectShip, Description: "Set a project's ship workflow: directToPrimary true is No-PR mode. Web admin only.", InputSchema: obj(map[string]any{"project": str, "directToPrimary": boolean}, "project", "directToPrimary")},
		{Name: ToolConfigProjectSafeTeam, Description: "Set a project's safe-team policy and optional default template. Web admin only.", InputSchema: obj(map[string]any{"project": str, "safeTeamMode": boolean, "safeTeamDefaultTemplate": str}, "project", "safeTeamMode")},
		{Name: ToolConfigChannelAdd, Description: "Map a Discord channel id to a project. Web admin only.", InputSchema: obj(map[string]any{"channelId": str, "project": str}, "channelId", "project")},
		{Name: ToolConfigChannelRemove, Description: "Remove a Discord channel mapping. Web admin only.", InputSchema: obj(map[string]any{"channelId": str}, "channelId")},
		{Name: ToolConfigRun, Description: "Set run limits: maxTurns, timeoutMs, and optional host/per-user concurrency caps. Omitted fields keep current values. Web admin only.", InputSchema: obj(map[string]any{"maxTurns": num, "timeoutMs": num, "maxConcurrentRuns": num, "maxConcurrentRunsUser": num})},
		{Name: ToolConfigUserMCP, Description: "Enable or disable grokwork-user MCP (userMCP.enabled). Web admin only.", InputSchema: obj(map[string]any{"enabled": boolean}, "enabled")},
		{Name: ToolWorktreesList, Description: "List worktrees. Optional project filter. Paths omitted.", InputSchema: obj(map[string]any{"project": str})},
		{Name: ToolWorktreesPrune, Description: "Prune one worktree. Web admin only.", InputSchema: obj(map[string]any{"project": str, "threadId": str}, "project", "threadId")},
		{Name: ToolWorktreesPruneIdle, Description: "Prune idle worktrees. Web admin only.", InputSchema: obj(nil)},
		{Name: ToolAPITokensList, Description: "List machine API tokens (no secrets). Web admin only.", InputSchema: obj(nil)},
		{Name: ToolAPITokensMint, Description: "Mint a machine API token. Secret is returned once. Web admin only.", InputSchema: obj(map[string]any{"label": str, "projects": map[string]any{"type": "array", "items": str}, "githubWrites": boolean})},
		{Name: ToolAPITokensRevoke, Description: "Revoke a machine API token. Web admin only.", InputSchema: obj(map[string]any{"id": str}, "id")},
	}
}

// ToolsFor returns the catalog filtered by role and feature flags, the same
// way the web UI hides write CTAs from viewers and when a feature is off.
func ToolsFor(g Gates) []ToolDef {
	all := ToolDefs()
	out := make([]ToolDef, 0, len(all))
	for _, t := range all {
		if ToolAllowed(t.Name, g) {
			out = append(out, t)
		}
	}
	return out
}

func viewer(g Gates) bool { return config.RoleAtLeast(g.Role, config.WebRoleViewer) }
func member(g Gates) bool { return config.RoleAtLeast(g.Role, config.WebRoleMember) }
func admin(g Gates) bool  { return config.RoleAtLeast(g.Role, config.WebRoleAdmin) }

// ToolAllowed reports whether name is visible for these gates.
func ToolAllowed(name string, g Gates) bool {
	switch name {
	case ToolWhoami, ToolProjectsList, ToolProjectGet, ToolSessionsList, ToolSessionGet, ToolSessionDiff, ToolSearch, ToolSessionStatus,
		ToolCasesList, ToolCaseGet, ToolIssuesList, ToolIssueGet, ToolLinearList, ToolLinearGet, ToolClickUpList, ToolClickUpGet,
		ToolErrorsList, ToolErrorGet, ToolPRGet, ToolPRDiff, ToolCommitsList, ToolCommitGet, ToolCommitDiff, ToolCodeList, ToolCodeRead,
		ToolInboxList, ToolTodayList, ToolShipList, ToolReviewsList, ToolDeployList, ToolDeployGet, ToolDeployLog, ToolActionsList, ToolActionsRun,
		ToolFilesList, ToolFilesDownload, ToolWorktreesList:
		return viewer(g)
	case ToolUploadCreate, ToolSessionStart, ToolSessionContinue, ToolSessionCancel, ToolSessionClaim, ToolSessionLabel, ToolSessionGoal, ToolSessionReset, ToolSessionDequeue,
		ToolCaseCreate, ToolCaseEscalate, ToolCaseAnswer, ToolCaseClose, ToolCaseReopen, ToolCaseCustomerUpdate, ToolCaseLink, ToolCaseUnlink,
		ToolIssueFix, ToolIssueImplement, ToolIssuePlan, ToolIssueItemStart, ToolLinearFix, ToolClickUpFix, ToolErrorInvestigate, ToolErrorFix, ToolErrorResolve,
		ToolPRAddressCI, ToolPRAddressReview, ToolPRAgentReview, ToolPRAsk, ToolPRResolveConflicts, ToolCommitReview, ToolDeployGenerate:
		return g.StartSessions && member(g)
	case ToolSessionWatch, ToolSessionUnwatch, ToolCommitsFetch, ToolCodeFetch, ToolCommitsCherryPick, ToolCommitRevert:
		return member(g)
	case ToolIssueCreate, ToolIssueComment, ToolIssueClose, ToolPRComment, ToolPRClose, ToolPRGitHubReview, ToolPRUpdateBranch, ToolActionsDispatch:
		return g.GitHubWrites && member(g)
	case ToolPRTeamReview, ToolPRReviewRequest, ToolPRReviewRequestCancel:
		return g.PRReviews && member(g)
	case ToolPRMerge:
		return g.Merge && member(g)
	case ToolSessionWake:
		return g.GrokBuildHook && member(g)
	case ToolProjectAgentSend:
		return g.ProjectAgent && member(g)
	case ToolDeployTrigger, ToolDeployCancel, ToolDeployRedeploy:
		return g.Deploy && member(g)
	case ToolFilesUpload, ToolFilesDelete:
		return g.Storage && member(g)
	case ToolConfigGet, ToolConfigProjectDisabled, ToolConfigProjectMembersAdd, ToolConfigProjectMembersRemove,
		ToolConfigProjectTeamSet, ToolConfigProjectTeamRemove, ToolConfigProjectTeamMemberAdd, ToolConfigProjectTeamMemberRemove,
		ToolConfigProjectMode, ToolConfigProjectShip, ToolConfigProjectSafeTeam, ToolConfigChannelAdd, ToolConfigChannelRemove,
		ToolConfigRun, ToolConfigUserMCP,
		ToolWorktreesPrune, ToolWorktreesPruneIdle, ToolAPITokensList, ToolAPITokensMint, ToolAPITokensRevoke:
		return admin(g)
	default:
		return false
	}
}
