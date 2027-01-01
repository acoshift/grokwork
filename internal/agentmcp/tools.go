// Package agentmcp adapts agentapi to MCP tool names and a small JSON-RPC stdio loop.
package agentmcp

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/acoshift/grokwork/internal/agentapi"
	"github.com/acoshift/grokwork/internal/agentauth"
)

// Tool names exposed to the coding CLI.
const (
	ToolSessionGet        = "session_get"
	ToolSessionDone       = "session_done"
	ToolSessionAbandon    = "session_abandon"
	ToolSessionSendFile   = "session_send_file"
	ToolPRsList           = "prs_list"
	ToolIssuesList        = "issues_list"
	ToolIssueGet          = "issue_get"
	ToolPRGet             = "pr_get"
	ToolPRDiff            = "pr_diff"
	ToolCIRuns            = "ci_runs"
	ToolCIRunGet          = "ci_run_get"
	ToolCILog             = "ci_log"
	ToolCaseGet           = "case_get"
	ToolReviewRequest     = "review_request"
	ToolStoragePut        = "storage_put"
	ToolStorageGet        = "storage_get"
	ToolStorageList       = "storage_list"
	ToolStorageDelete     = "storage_delete"
	ToolMemoryList        = "memory_list"
	ToolMemoryRead        = "memory_read"
	ToolMemoryWrite       = "memory_write"
	ToolMemoryDelete      = "memory_delete"
	ToolRepoOpen          = "repo_open"
	ToolChecksRun         = "checks_run"
	ToolChecksGet         = "checks_get"
	ToolRepoList          = "repo_list"
	ToolRepoSearch        = "repo_search"
	ToolClickUpGetTask    = "clickup_get_task"
	ToolClickUpList       = "clickup_list_tasks"
	ToolLinearGetIssue    = "linear_get_issue"
	ToolLinearList        = "linear_list_issues"
	ToolFigmaGet          = "figma_get"
	ToolFigmaImage        = "figma_image"
	ToolDeploysErrorsList = "deploys_errors_list"
	ToolDeploysErrorsGet  = "deploys_errors_get"
	ToolSentryListIssues  = "sentry_list_issues"
	ToolSentryGetIssue    = "sentry_get_issue"
	ToolGCPErrorsList     = "gcp_errors_list"
	ToolGCPErrorsGet      = "gcp_errors_get"
	ToolReviewersList     = "reviewers_list"
	ToolPeopleList        = "people_list"
	ToolMessageSend       = "message_send"
	ToolHandOverOffer     = "handover_offer"
	ToolOpsCatalog        = "ops_catalog"
	ToolOpsWorkflows      = "ops_workflows"
	ToolOpsLog            = "ops_log"
	ToolOpsDeploy         = "ops_deploy"
	ToolOpsDeployGet      = "ops_deploy_get"
	ToolOpsDeployLog      = "ops_deploy_log"
	ToolOpsDispatch       = "ops_dispatch"
	ToolOpsCherryPick     = "ops_cherry_pick"
	ToolOpsFastForward    = "ops_fast_forward"
	ToolOpsRevert         = "ops_revert"
)

// ToolDef is an MCP tools/list entry.
type ToolDef struct {
	Name        string         `json:"name"`
	Description string         `json:"description"`
	InputSchema map[string]any `json:"inputSchema"`
}

// figmaCacheNote ends the description of both Figma tools.
const figmaCacheNote = " Answers are kept for five minutes, because Figma limits how often an account may read. Pass fresh true only when the design changed since."

// repoArg ends the description of each tool that reads one GitHub repository.
const repoArg = " In a project with several repositories, pass repo (a name, or owner and repo)."

// ToolDefs returns the grokwork MCP tool catalog.
func ToolDefs() []ToolDef {
	obj := func(props map[string]any, required ...string) map[string]any {
		if props == nil {
			props = map[string]any{} // agy leaves out a tool whose properties are null
		}
		s := map[string]any{"type": "object", "properties": props}
		if len(required) > 0 {
			s["required"] = required
		}
		return s
	}
	str := map[string]any{"type": "string"}
	num := map[string]any{"type": "integer"}
	return []ToolDef{
		{Name: ToolSessionGet, Description: "Get this bound session (goal, label, PRs).", InputSchema: obj(nil)},
		{Name: ToolSessionSendFile, Description: "Send a file to this session for web download. Prefer path (worktree-relative). Or pass name + content (encoding text or base64).", InputSchema: obj(map[string]any{
			"path": str, "name": str, "content": str, "contentType": str, "encoding": str,
		})},
		{Name: ToolSessionDone, Description: "Mark this session done (manual board label).", InputSchema: obj(nil)},
		{Name: ToolSessionAbandon, Description: "Soft-abandon this session (label + clear queue; keeps worktree).", InputSchema: obj(map[string]any{"reason": str})},
		{Name: ToolCaseGet, Description: "Read one support case of this project by key, such as WEBAPP-14: phase, resolution, and what its investigation found. Use it on the relatedCases from session_get.", InputSchema: obj(map[string]any{"key": str}, "key")},
		{Name: ToolPRsList, Description: "List the pull requests grokwork tracks. scope is session (default) or project. pr_get reads any pull request by number.", InputSchema: obj(map[string]any{"scope": str})},
		{Name: ToolPRGet, Description: "Read one pull request: body, checks, reviews, unresolved review threads, and the newest comments. A failing check carries the runId and jobId for ci_log." + repoArg, InputSchema: obj(map[string]any{"number": num, "owner": str, "repo": str}, "number")},
		{Name: ToolPRDiff, Description: "List the files a pull request changes. Pass path to get one file's patch." + repoArg, InputSchema: obj(map[string]any{"number": num, "path": str, "owner": str, "repo": str}, "number")},
		{Name: ToolIssuesList, Description: "List GitHub issues. state is open (default), closed, or all." + repoArg, InputSchema: obj(map[string]any{"state": str, "limit": num, "owner": str, "repo": str})},
		{Name: ToolIssueGet, Description: "Read one GitHub issue: body, newest comments, labels, and linked pull requests." + repoArg, InputSchema: obj(map[string]any{"number": num, "owner": str, "repo": str}, "number")},
		{Name: ToolCIRuns, Description: "List recent GitHub Actions runs, newest first. workflow is a file name, path, or id. Limit defaults to 10, max 30." + repoArg, InputSchema: obj(map[string]any{"workflow": str, "branch": str, "limit": num, "owner": str, "repo": str})},
		{Name: ToolCIRunGet, Description: "Read one GitHub Actions run with its jobs and failed steps. waitSeconds (max 90) waits for the run to finish. done false means it is still going." + repoArg, InputSchema: obj(map[string]any{"runId": num, "waitSeconds": num, "owner": str, "repo": str}, "runId")},
		{Name: ToolCILog, Description: "Read the end of one GitHub Actions job log. Take runId and jobId from pr_get or ci_run_get. GitHub serves a log only after the job ends." + repoArg, InputSchema: obj(map[string]any{"runId": num, "jobId": num, "owner": str, "repo": str}, "runId", "jobId")},
		{Name: ToolReviewRequest, Description: "Request a team review (not GitHub formal).", InputSchema: obj(map[string]any{
			"owner": str, "repo": str, "number": num, "reviewerId": str, "note": str, "headSha": str,
		}, "owner", "repo", "number", "reviewerId")},
		{Name: ToolStoragePut, Description: "Put a project storage object. encoding is text (default) or base64.", InputSchema: obj(map[string]any{
			"key": str, "content": str, "contentType": str, "encoding": str,
		}, "key", "content")},
		{Name: ToolStorageGet, Description: "Get a project storage object. encoding is text for UTF-8 content, otherwise base64.", InputSchema: obj(map[string]any{"key": str}, "key")},
		{Name: ToolStorageList, Description: "List project storage keys.", InputSchema: obj(map[string]any{"prefix": str, "limit": num})},
		{Name: ToolStorageDelete, Description: "Delete a project storage object.", InputSchema: obj(map[string]any{"key": str}, "key")},
		{Name: ToolMemoryList, Description: "List this project's notes from earlier sessions: name, description, revision, and who changed them last. No bodies.", InputSchema: obj(nil)},
		{Name: ToolMemoryRead, Description: "Read one project note by name, with its revision.", InputSchema: obj(map[string]any{"name": str}, "name")},
		{Name: ToolMemoryWrite, Description: "Save a project note that every later session on this project can read. One fact per note. Leave revision out to create a note. To edit one, read it first, then send its revision and the whole new description and body. The description is one line of up to 160 characters, and the body is Markdown up to 8 KB. Never save secrets or customer data.", InputSchema: obj(map[string]any{
			"name": map[string]any{"type": "string", "description": "Lowercase letters, digits, and dashes, such as test-database-setup."}, "description": str, "body": str, "revision": num,
		}, "name", "description", "body")},
		{Name: ToolMemoryDelete, Description: "Delete a project note that is wrong or no longer needed. Send the revision from memory_read or memory_list. A person can restore it.", InputSchema: obj(map[string]any{"name": str, "revision": num}, "name", "revision")},
		{Name: ToolRepoOpen, Description: "Get your own worktree in one of this project's repositories, on this session's branch, started from the latest primary branch. Call it before changing a repository you do not have open, in any turn. repo is the repository's folder name in the project. Opening one again returns the same worktree. Never run git worktree add yourself.", InputSchema: obj(map[string]any{"repo": str}, "repo")},
		{Name: ToolChecksRun, Description: "Run the repository's own checks (.grokwork/checks.yaml) on a clean copy of your files as they are now, also what is not committed. Only the checks that your change needs run. At most 3 times in one turn, and a new call stops one that still runs. waitSeconds (max 90) waits for the end. Follow it with checks_get.", InputSchema: obj(map[string]any{"waitSeconds": num})},
		{Name: ToolChecksGet, Description: "Read how the checks from checks_run do. waitSeconds (max 90) waits for the end, or for the first failure. done false means some still run. A failed check has the end of its log.", InputSchema: obj(map[string]any{"waitSeconds": num})},
		{Name: ToolRepoList, Description: "List one folder of your working directory. path is relative to it; leave it out for the top. A folder's name ends with a slash.", InputSchema: obj(map[string]any{"path": str})},
		{Name: ToolRepoSearch, Description: "Search your working directory for a text, ignoring case. Files git ignores are left out. path narrows it to a folder or file. regex true reads query as an extended regular expression. At most 200 lines come back.", InputSchema: obj(map[string]any{"query": str, "path": str, "regex": map[string]any{"type": "boolean"}}, "query")},
		{Name: ToolClickUpGetTask, Description: "Get a ClickUp task and its newest comments by custom id, native id, or ClickUp URL. Uses the grokwork project key; do not call ClickUp HTTP.", InputSchema: obj(map[string]any{"ref": str}, "ref")},
		{Name: ToolClickUpList, Description: "List recent ClickUp tasks on this project's configured list.", InputSchema: obj(map[string]any{"limit": num})},
		{Name: ToolLinearGetIssue, Description: "Get one Linear issue and its newest comments by TEAM-N or a Linear issue URL. Uses this project's Linear key; do not call Linear HTTP.", InputSchema: obj(map[string]any{"ref": str}, "ref")},
		{Name: ToolLinearList, Description: "List recent Linear issues on this project's configured team.", InputSchema: obj(map[string]any{"limit": num})},
		{Name: ToolFigmaGet, Description: "Read a Figma design this project's token can see. ref is a figma.com/design or /file URL, or a file key. node is a node id when ref has none (URL node-id=1-2 is accepted). Returns a trimmed outline. Do not call api.figma.com." + figmaCacheNote, InputSchema: obj(map[string]any{"ref": str, "node": str, "fresh": map[string]any{"type": "boolean"}}, "ref")},
		{Name: ToolFigmaImage, Description: "Render one Figma node to PNG with this project's token. ref is a URL or file key; node is required when the URL has no node-id. A render that is too large says to narrow the node. Do not call api.figma.com." + figmaCacheNote, InputSchema: obj(map[string]any{"ref": str, "node": str, "fresh": map[string]any{"type": "boolean"}}, "ref")},
		{Name: ToolDeploysErrorsList, Description: "List deploys.app error groups for this project's configured deploys.app project. Optional location/name narrow the list; do not call deploys.app HTTP.", InputSchema: obj(map[string]any{
			"status": str, "sort": str, "limit": num, "cursor": str, "location": str, "name": str,
		})},
		{Name: ToolDeploysErrorsGet, Description: "Get one deploys.app error by id, location/name/id, or console URL. Uses this project's deploys.app key; do not call deploys.app HTTP.", InputSchema: obj(map[string]any{"ref": str}, "ref")},
		{Name: ToolSentryListIssues, Description: "List Sentry issues for this project's configured org/project. Do not call Sentry HTTP.", InputSchema: obj(map[string]any{"query": str, "sort": str, "limit": num, "cursor": str})},
		{Name: ToolSentryGetIssue, Description: "Get one Sentry issue by numeric id, short id, or Sentry URL. Uses this project's org; do not call Sentry HTTP.", InputSchema: obj(map[string]any{"ref": str}, "ref")},
		{Name: ToolGCPErrorsList, Description: "List Google Cloud Error Reporting groups for this project's configured GCP project. Do not call GCP HTTP.", InputSchema: obj(map[string]any{"period": str, "sort": str, "limit": num, "cursor": str, "service": str})},
		{Name: ToolGCPErrorsGet, Description: "Get one GCP error group by id or Cloud Console URL. Do not call GCP HTTP.", InputSchema: obj(map[string]any{"ref": str, "period": str}, "ref")},
		{Name: ToolReviewersList, Description: "List team-review-eligible project members (canonical actor ids for review_request).", InputSchema: obj(nil)},
		{Name: ToolPeopleList, Description: "List the people on this project you can write to, with their ids.", InputSchema: obj(nil)},
		{Name: ToolMessageSend, Description: "Write to people on this project in the name of the person you work for. They read it in Grok Work, marked as written by an agent, with a link to this session. to holds ids from people_list, at most 5. text is Markdown. It cannot be changed or taken back, and everyone who can open this session can see it here. You do not get the answer.", InputSchema: obj(map[string]any{
			"to": map[string]any{"type": "array", "items": str}, "subject": str, "text": str,
		}, "to", "subject", "text")},
		{Name: ToolHandOverOffer, Description: "Offer this session, or the case it is, to one person on this project. It moves only if they accept. to is an id from people_list, and text tells them what they need to go on.", InputSchema: obj(map[string]any{
			"to": str, "text": str,
		}, "to", "text")},
		{Name: ToolOpsCatalog, Description: "List deploy environments, cherry-pick targets, revert targets, repos, and the primary tip SHA for this session's project. When cherryPick.forcePush is true, move those targets with ops_fast_forward; otherwise use ops_cherry_pick. No local paths. Does not change anything.", InputSchema: obj(map[string]any{"owner": str, "repo": str})},
		{Name: ToolOpsWorkflows, Description: "List dispatchable GitHub Actions workflows (name, path, inputs, allowed refs). Disabled workflows are omitted.", InputSchema: obj(map[string]any{"owner": str, "repo": str})},
		{Name: ToolOpsLog, Description: "List recent commits on a ref (sha and subject) so you can pick SHAs or expectSha. Empty ref is the project primary; a branch name reads that branch on origin. Fetches first; fetchFailed means the answer may be old. Limit defaults to 15, max 30.", InputSchema: obj(map[string]any{"ref": str, "limit": num, "owner": str, "repo": str})},
		{Name: ToolOpsDeploy, Description: "Trigger a deploy through the same gates as the web UI. Empty ref deploys the project primary. For a gated environment pass expectSha from ops_catalog or ops_log. If the tool says the ref moved, stop. This only starts the deploy: follow it with ops_deploy_get.", InputSchema: obj(map[string]any{
			"service": str, "env": str, "ref": str, "expectSha": str, "owner": str, "repo": str,
		}, "service", "env")},
		{Name: ToolOpsDeployGet, Description: "Read a deploy's status and steps by the runId from ops_deploy. waitSeconds (max 90) waits for it to end. done false means it is still going; only status succeeded means it worked.", InputSchema: obj(map[string]any{"runId": str, "waitSeconds": num}, "runId")},
		{Name: ToolOpsDeployLog, Description: "Read the end of one deploy step's log. step is the index from ops_deploy_get; leave it out for the current or last step.", InputSchema: obj(map[string]any{"runId": str, "step": num}, "runId")},
		{Name: ToolOpsDispatch, Description: "Dispatch a GitHub Actions workflow. inputs is an object of workflow_dispatch input names. A refusal is final. GitHub returns no run id: find the run with ci_runs, then follow it with ci_run_get.", InputSchema: obj(map[string]any{
			"workflow": str, "ref": str, "inputs": map[string]any{"type": "object"}, "owner": str, "repo": str,
		}, "workflow", "ref")},
		{Name: ToolOpsCherryPick, Description: "Cherry-pick commits onto an allowlisted branch and fast-forward push. Never force-pushes. On conflict, returns a page for a human to resolve — do not edit the files.", InputSchema: obj(map[string]any{
			"target": str, "shas": map[string]any{"type": "array", "items": str}, "owner": str, "repo": str,
		}, "target", "shas")},
		{Name: ToolOpsFastForward, Description: "Fast-forward an allowlisted branch to one exact commit sha and push. Fetches first, never force-pushes, and refuses when the branch has commits the sha does not. A missing branch is created. Pass expectFrom (full sha) to refuse if the branch moved. Only for projects where ops_catalog says cherryPick.forcePush is true; others use ops_cherry_pick.", InputSchema: obj(map[string]any{
			"target": str, "sha": str, "expectFrom": str, "owner": str, "repo": str,
		}, "target", "sha")},
		{Name: ToolOpsRevert, Description: "Revert one commit. Empty target is the project primary; ops_catalog revert.targets lists the branches and whether each goes through a pull request or a direct push. The commit must be on that branch. A merge commit is reverted against its first parent. Never force-pushes and never merges: status pr_opened means a person still has to merge the pull request. On conflict nothing is pushed.", InputSchema: obj(map[string]any{
			"sha": str, "target": str, "owner": str, "repo": str,
		}, "sha")},
	}
}

func toolAllowed(name string, c agentauth.Caps) bool {
	switch name {
	case ToolSessionGet, ToolCaseGet:
		return c.SessionRead
	case ToolSessionSendFile:
		return c.SessionFiles
	case ToolSessionDone:
		return c.SessionDone
	case ToolSessionAbandon:
		return c.SessionAbandon
	case ToolPRsList, ToolPRGet, ToolPRDiff:
		return c.PRsList
	case ToolIssuesList, ToolIssueGet:
		return c.IssuesList
	case ToolCIRuns, ToolCIRunGet, ToolCILog:
		return c.CIRead
	case ToolReviewRequest, ToolReviewersList:
		return c.ReviewRequest
	case ToolStoragePut, ToolStorageDelete:
		return c.StorageWrite
	case ToolStorageGet, ToolStorageList:
		return c.StorageRead
	case ToolMemoryList, ToolMemoryRead:
		return c.MemoryRead
	case ToolMemoryWrite, ToolMemoryDelete:
		return c.MemoryWrite
	case ToolRepoOpen:
		return c.RepoOpen
	case ToolChecksRun, ToolChecksGet:
		return c.ChecksRun
	case ToolRepoList, ToolRepoSearch:
		return c.RepoRead
	case ToolClickUpGetTask, ToolClickUpList:
		return c.ClickUpRead
	case ToolLinearGetIssue, ToolLinearList:
		return c.LinearRead
	case ToolFigmaGet, ToolFigmaImage:
		return c.FigmaRead
	case ToolDeploysErrorsList, ToolDeploysErrorsGet:
		return c.DeploysErrorsRead
	case ToolSentryListIssues, ToolSentryGetIssue:
		return c.SentryRead
	case ToolGCPErrorsList, ToolGCPErrorsGet:
		return c.GCPErrorsRead
	case ToolPeopleList, ToolMessageSend, ToolHandOverOffer:
		return c.MessageSend
	case ToolOpsCatalog, ToolOpsWorkflows, ToolOpsLog, ToolOpsDeploy, ToolOpsDeployGet, ToolOpsDeployLog, ToolOpsDispatch, ToolOpsCherryPick, ToolOpsFastForward, ToolOpsRevert:
		return c.Operate
	default:
		return false
	}
}

// ToolDefsFor returns the catalog subset the minted caps allow.
func ToolDefsFor(c agentauth.Caps) []ToolDef {
	all := ToolDefs()
	out := make([]ToolDef, 0, len(all))
	for _, d := range all {
		if toolAllowed(d.Name, c) {
			out = append(out, d)
		}
	}
	return out
}

// CatalogForToken verifies the token and returns the cap-filtered catalog.
func CatalogForToken(svc *agentapi.Service, token string) ([]ToolDef, error) {
	if svc == nil || svc.Auth == nil {
		return nil, fmt.Errorf("service unavailable")
	}
	cred, err := svc.Auth.Verify(token)
	if err != nil {
		return nil, err
	}
	return ToolDefsFor(cred.Caps), nil
}

// Call dispatches a tool by name with JSON args object.
func Call(ctx context.Context, svc *agentapi.Service, token, name string, args map[string]any) (any, error) {
	if svc == nil {
		return nil, fmt.Errorf("service unavailable")
	}
	if args == nil {
		args = map[string]any{}
	}
	switch name {
	case ToolSessionGet:
		return svc.SessionGet(token)
	case ToolSessionSendFile:
		return svc.SessionSendFile(token, strArg(args, "path"), strArg(args, "name"), strArg(args, "content"), strArg(args, "contentType"), strArg(args, "encoding"))
	case ToolSessionDone:
		return map[string]string{"status": "ok"}, svc.SessionDone(token)
	case ToolSessionAbandon:
		return map[string]string{"status": "ok"}, svc.SessionAbandon(token, strArg(args, "reason"))
	case ToolPRsList:
		return svc.ListPRs(token, strArg(args, "scope"))
	case ToolIssuesList:
		return svc.ListIssues(ctx, token, strArg(args, "owner"), strArg(args, "repo"), strArg(args, "state"), intArg(args, "limit"))
	case ToolIssueGet:
		return svc.GetIssue(ctx, token, strArg(args, "owner"), strArg(args, "repo"), intArg(args, "number"))
	case ToolPRGet:
		return svc.GetPR(ctx, token, strArg(args, "owner"), strArg(args, "repo"), intArg(args, "number"))
	case ToolPRDiff:
		return svc.GetPRDiff(ctx, token, strArg(args, "owner"), strArg(args, "repo"), intArg(args, "number"), strArg(args, "path"))
	case ToolCIRuns:
		return svc.ListCIRuns(ctx, token, strArg(args, "owner"), strArg(args, "repo"), strArg(args, "workflow"), strArg(args, "branch"), intArg(args, "limit"))
	case ToolCIRunGet:
		return svc.GetCIRun(ctx, token, strArg(args, "owner"), strArg(args, "repo"), int64(intArg(args, "runId")), intArg(args, "waitSeconds"))
	case ToolCILog:
		return svc.GetCILog(ctx, token, strArg(args, "owner"), strArg(args, "repo"), int64(intArg(args, "runId")), int64(intArg(args, "jobId")))
	case ToolCaseGet:
		return svc.GetCase(token, strArg(args, "key"))
	case ToolReviewRequest:
		n := intArg(args, "number")
		return svc.RequestTeamReview(token, strArg(args, "owner"), strArg(args, "repo"), n,
			strArg(args, "reviewerId"), strArg(args, "note"), strArg(args, "headSha"))
	case ToolStoragePut:
		return svc.StoragePut(token, strArg(args, "key"), strArg(args, "content"), strArg(args, "contentType"), strArg(args, "encoding"))
	case ToolStorageGet:
		data, meta, err := svc.StorageGet(token, strArg(args, "key"))
		if err != nil {
			return nil, err
		}
		content, encoding := storageContent(data)
		return map[string]any{"content": content, "encoding": encoding, "meta": meta}, nil
	case ToolStorageList:
		return svc.StorageList(token, strArg(args, "prefix"), intArg(args, "limit"))
	case ToolStorageDelete:
		return map[string]string{"status": "ok"}, svc.StorageDelete(token, strArg(args, "key"))
	case ToolMemoryList:
		return svc.MemoryList(token)
	case ToolMemoryRead:
		return svc.MemoryRead(token, strArg(args, "name"))
	case ToolMemoryWrite:
		return svc.MemoryWrite(token, strArg(args, "name"), strArg(args, "description"), strArg(args, "body"), int64(intArg(args, "revision")))
	case ToolMemoryDelete:
		return map[string]string{"status": "ok"}, svc.MemoryDelete(token, strArg(args, "name"), int64(intArg(args, "revision")))
	case ToolPeopleList:
		return svc.PeopleList(token)
	case ToolMessageSend:
		return svc.SendMessage(ctx, token, strsArg(args, "to"), strArg(args, "subject"), strArg(args, "text"), false)
	case ToolHandOverOffer:
		return svc.SendMessage(ctx, token, []string{strArg(args, "to")}, "", strArg(args, "text"), true)
	case ToolRepoOpen:
		return svc.RepoOpen(ctx, token, strArg(args, "repo"))
	case ToolChecksRun:
		return svc.ChecksRun(ctx, token, intArg(args, "waitSeconds"))
	case ToolChecksGet:
		return svc.ChecksGet(ctx, token, intArg(args, "waitSeconds"))
	case ToolRepoList:
		return svc.RepoList(token, strArg(args, "path"))
	case ToolRepoSearch:
		return svc.RepoSearch(ctx, token, strArg(args, "query"), strArg(args, "path"), boolArg(args, "regex"))
	case ToolClickUpGetTask:
		return svc.GetClickUpTask(ctx, token, strArg(args, "ref"))
	case ToolClickUpList:
		return svc.ListClickUpTasks(ctx, token, intArg(args, "limit"))
	case ToolLinearGetIssue:
		return svc.GetLinearIssue(ctx, token, strArg(args, "ref"))
	case ToolLinearList:
		return svc.ListLinearIssues(ctx, token, intArg(args, "limit"))
	case ToolFigmaGet:
		return svc.GetFigma(ctx, token, strArg(args, "ref"), strArg(args, "node"), boolArg(args, "fresh"))
	case ToolFigmaImage:
		return svc.FigmaImage(ctx, token, strArg(args, "ref"), strArg(args, "node"), boolArg(args, "fresh"))
	case ToolDeploysErrorsList:
		return svc.ListDeploysErrors(ctx, token, strArg(args, "status"), intArg(args, "limit"),
			strArg(args, "cursor"), strArg(args, "sort"), strArg(args, "location"), strArg(args, "name"))
	case ToolDeploysErrorsGet:
		return svc.GetDeploysError(ctx, token, strArg(args, "ref"))
	case ToolSentryListIssues:
		rows, cursor, err := svc.ListSentryIssues(ctx, token, strArg(args, "query"), intArg(args, "limit"),
			strArg(args, "cursor"), strArg(args, "sort"))
		if err != nil {
			return nil, err
		}
		return map[string]any{"issues": rows, "nextCursor": cursor}, nil
	case ToolSentryGetIssue:
		return svc.GetSentryIssue(ctx, token, strArg(args, "ref"))
	case ToolGCPErrorsList:
		rows, cursor, err := svc.ListGCPErrors(ctx, token, strArg(args, "period"), strArg(args, "sort"),
			intArg(args, "limit"), strArg(args, "cursor"), strArg(args, "service"))
		if err != nil {
			return nil, err
		}
		return map[string]any{"issues": rows, "nextCursor": cursor}, nil
	case ToolGCPErrorsGet:
		return svc.GetGCPError(ctx, token, strArg(args, "ref"), strArg(args, "period"))
	case ToolReviewersList:
		return svc.ListReviewers(token)
	case ToolOpsCatalog:
		return svc.OpsCatalog(ctx, token, strArg(args, "owner"), strArg(args, "repo"))
	case ToolOpsWorkflows:
		return svc.OpsWorkflows(ctx, token, strArg(args, "owner"), strArg(args, "repo"))
	case ToolOpsLog:
		return svc.OpsLog(ctx, token, strArg(args, "ref"), strArg(args, "owner"), strArg(args, "repo"), intArg(args, "limit"))
	case ToolOpsDeploy:
		return svc.OpsDeploy(ctx, token, agentapi.OpsDeployRequest{
			Service: strArg(args, "service"), Env: strArg(args, "env"), Ref: strArg(args, "ref"),
			ExpectSHA: strArg(args, "expectSha"), Owner: strArg(args, "owner"), Repo: strArg(args, "repo"),
		})
	case ToolOpsDeployGet:
		return svc.OpsDeployGet(ctx, token, strArg(args, "runId"), intArg(args, "waitSeconds"))
	case ToolOpsDeployLog:
		var step *int
		if args["step"] != nil {
			step = new(intArg(args, "step"))
		}
		return svc.OpsDeployLog(ctx, token, strArg(args, "runId"), step)
	case ToolOpsDispatch:
		return svc.OpsDispatch(ctx, token, agentapi.OpsDispatchRequest{
			Workflow: strArg(args, "workflow"), Ref: strArg(args, "ref"),
			Inputs: mapStringArg(args, "inputs"), Owner: strArg(args, "owner"), Repo: strArg(args, "repo"),
		})
	case ToolOpsCherryPick:
		return svc.OpsCherryPick(ctx, token, agentapi.OpsCherryPickRequest{
			Target: strArg(args, "target"), SHAs: shaListArg(args, "shas"),
			Owner: strArg(args, "owner"), Repo: strArg(args, "repo"),
		})
	case ToolOpsFastForward:
		return svc.OpsFastForward(ctx, token, agentapi.OpsFastForwardRequest{
			Target: strArg(args, "target"), SHA: strArg(args, "sha"), ExpectFrom: strArg(args, "expectFrom"),
			Owner: strArg(args, "owner"), Repo: strArg(args, "repo"),
		})
	case ToolOpsRevert:
		return svc.OpsRevert(ctx, token, agentapi.OpsRevertRequest{
			SHA: strArg(args, "sha"), Target: strArg(args, "target"),
			Owner: strArg(args, "owner"), Repo: strArg(args, "repo"),
		})
	default:
		return nil, fmt.Errorf("unknown tool %q", name)
	}
}

// storageContent encodes a blob the way storage_put takes it. A NUL is valid
// UTF-8 but marks a binary file.
func storageContent(data []byte) (content, encoding string) {
	if utf8.Valid(data) && !bytes.ContainsRune(data, 0) {
		return string(data), "text"
	}
	return base64.StdEncoding.EncodeToString(data), "base64"
}

func strArg(args map[string]any, k string) string {
	v, ok := args[k]
	if !ok || v == nil {
		return ""
	}
	switch t := v.(type) {
	case string:
		return t
	case json.Number:
		return t.String()
	case float64:
		return strconv.FormatInt(int64(t), 10)
	default:
		return strings.TrimSpace(fmt.Sprint(t))
	}
}

// strsArg reads a list of strings. One string is a list of one.
func strsArg(args map[string]any, k string) []string {
	list, ok := args[k].([]any)
	if !ok {
		list = []any{args[k]}
	}
	var out []string
	for _, v := range list {
		if s, ok := v.(string); ok && strings.TrimSpace(s) != "" {
			out = append(out, strings.TrimSpace(s))
		}
	}
	return out
}

func shaListArg(args map[string]any, k string) []string {
	v, ok := args[k]
	if !ok || v == nil {
		return nil
	}
	switch t := v.(type) {
	case string:
		return splitSHAs(t)
	case []string:
		return cleanArgSHAs(t)
	case []any:
		var out []string
		for _, item := range t {
			s := strings.TrimSpace(fmt.Sprint(item))
			if s != "" {
				out = append(out, splitSHAs(s)...)
			}
		}
		return out
	default:
		return splitSHAs(fmt.Sprint(t))
	}
}

func splitSHAs(s string) []string {
	s = strings.ReplaceAll(s, ",", " ")
	var out []string
	for part := range strings.FieldsSeq(s) {
		if part != "" {
			out = append(out, part)
		}
	}
	return out
}

func cleanArgSHAs(in []string) []string {
	var out []string
	for _, s := range in {
		out = append(out, splitSHAs(s)...)
	}
	return out
}

func mapStringArg(args map[string]any, k string) map[string]string {
	v, ok := args[k]
	if !ok || v == nil {
		return nil
	}
	switch t := v.(type) {
	case map[string]string:
		return t
	case map[string]any:
		return stringifyMap(t)
	case string:
		var m map[string]any
		if json.Unmarshal([]byte(t), &m) != nil {
			return nil
		}
		return stringifyMap(m)
	default:
		return nil
	}
}

func stringifyMap(m map[string]any) map[string]string {
	if len(m) == 0 {
		return nil
	}
	out := make(map[string]string, len(m))
	for k, v := range m {
		if v == nil {
			continue
		}
		switch t := v.(type) {
		case string:
			out[k] = t
		case bool:
			if t {
				out[k] = "true"
			} else {
				out[k] = "false"
			}
		case json.Number:
			out[k] = t.String()
		case float64:
			if t == float64(int64(t)) {
				out[k] = strconv.FormatInt(int64(t), 10)
			} else {
				out[k] = strconv.FormatFloat(t, 'f', -1, 64)
			}
		default:
			out[k] = strings.TrimSpace(fmt.Sprint(t))
		}
	}
	return out
}

func boolArg(args map[string]any, k string) bool {
	switch t := args[k].(type) {
	case bool:
		return t
	case string:
		b, _ := strconv.ParseBool(t)
		return b
	default:
		return false
	}
}

func intArg(args map[string]any, k string) int {
	v, ok := args[k]
	if !ok || v == nil {
		return 0
	}
	switch t := v.(type) {
	case float64:
		return int(t)
	case json.Number:
		n, _ := t.Int64()
		return int(n)
	case int:
		return t
	case string:
		n, _ := strconv.Atoi(t)
		return n
	default:
		return 0
	}
}
