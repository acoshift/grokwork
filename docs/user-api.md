# User JSON API (`/api/user/v1`)

Signed-in human REST API for the native iOS app. Distinct from `/mcp/user` (external agents) and `/api/v1` (machine `gw_` tokens).

Enable with `"userAPI": { "enabled": true }` in `config.json`. Default off. Also requires `webAuth.enabled`. Independent of `userMCP.enabled`.

## Auth

```
Authorization: Bearer gl_<publicId>_<secret>
```

Mint the secret on the Account page (`/account`). Cookies are ignored. CSRF does not apply. Success does not set a cookie.

`gw_` API tokens are rejected here. `gl_` login tokens are still rejected on `/api/v1`. Failed Bearer attempts are rate-limited per client IP. The limiter key is the request `RemoteAddr` host, the same address the rest of this web process sees. Forwarded headers are ignored, matching web auth. Role, project visibility, feature flags, and capability templates are re-checked on every request.

When `webAuth` is off the API refuses (404), even if `userAPI.enabled` is true.

## The browser mount (`/api/web/v1`)

The web app at `/` uses the same routes under `/api/web/v1`. Only the way a caller is identified differs:

- The browser session cookie, not a Bearer token. `Authorization` is ignored. It does not need `userAPI.enabled`.
- Every write must send the session's CSRF token in `X-CSRF-Token`. `GET /whoami` returns it as `csrf`, with `authEnabled` and `avatarUrl`. A missing or wrong token is 403 `bad_csrf`.
- With `webAuth` off the caller is an unnamed admin, as on the HTML pages, and the CSRF token is the fixed word `open`.
- Every response is an attachment with a sandbox CSP, so a session file opened directly cannot run as a page with the viewer's cookie.
- Device and APNs routes do not exist here.
- `GET /account/tokens`, `POST /account/tokens` (`expires`, optional), and `POST /account/tokens/revoke` (`id`) manage login tokens. They exist only here, and a session that signed in with a login token gets 403. The secret is in the create response only.

## Push

Inbox remains the durable notification record. When `apns.enabled` is true and team/key/bundle/keyFile are set, a successful `inbox.Append` also sends an APNs alert to that actor's registered devices. A failed push does not drop the inbox row.

The operator holds the APNs `.p8` at `apns.keyFile`. Config GET never returns the key bytes or the path.

Live Activity content-state is pushed while a focused session is running or queued. The phone decodes `project`, `goal`, `caseKey`, `phase`, `activity`, `elapsed`, `startedAt`, `queueLen`, `label`, `state`, and `stale`. `state` is `running`, `queued`, or `idle`. `stale` is false on each push. `startedAt` is present when the run has started. Unchanged content-state is not pushed again; `elapsed` alone does not count as a change because the client can derive it from `startedAt`. Payloads omit LiveText, prompts, diffs, and filesystem paths. Lock-screen case copy is the case key plus a truncated title. The APNs badge counts unread inbox rows for projects the actor can see. Review alerts include `owner`, `repo`, and `number`. Deploy alerts include `runId`. Those keys are filled from the inbox URL when present, and from the review subject or deploy run id when the URL is absent.

JSON writes stay capped at 1 MiB. `POST /projects/{project}/files/upload`, start, continue, and case create accept a body large enough for a 50 MiB file (base64 included).

Discord DMs and thread pings are unchanged.

## Routes

Every path is prefixed with `/api/user/v1`. Hidden and missing resources both return 404.

Projects: `GET /projects`, `GET /projects/{project}`. The project GET is member-visible and includes `forcePushTargets`. The list also returns `runs`, every run going now in the visible projects (`sessionId`, `project`, `elapsed`, `queueLen`, `activity`, `goal`, `startedById`, `startedByName`, `startedAt`, `sessionKind`, `askPrKey`). The caller's own private conversations are included; nobody else's are.

Project agent: `GET /projects/{project}/agent`, `POST /projects/{project}/agent`, `POST /projects/{project}/agent/cancel`, `POST /projects/{project}/agent/new`, `POST /projects/{project}/agent/queue/remove`. Same gates as the web page: member role and `features.projectAgent`. Feature off returns 404. The chat is looked up by the signed-in actor; the request never names a session id. GET returns the newest 30 turns, live run fields, queue, and the sessions that chat started. When older turns exist, JSON includes `older` (the count left out). `?all=1` returns the full transcript, same as the web "Show N older" link. JSON omits `cwd` and `branch`.

GitHub attachment images: `GET /projects/{project}/github-images?u=` is the Bearer equivalent of the cookie web proxy. The same allowlist applies. Hidden projects look missing.

Sessions: `GET /sessions`, `GET /sessions/{sessionId}` (includes `openQuestions`), `GET /sessions/{sessionId}/status`, `POST /projects/{project}/sessions`, `POST /sessions/{sessionId}/continue|cancel|reset|dequeue|claim|label|goal|watch|unwatch`, `POST /sessions/{sessionId}/questions/{qid}/answer`, `GET /sessions/{sessionId}/diff`, turn/run/artifact file downloads.

`GET /sessions` with no query returns every visible session. Optional filters: `project`, `mine` (sessions the caller owns or co-owns; `owner=mine` is accepted as the same filter), `state` (`all`, `active`, `running`, `closed`, or a board label; anything else is an error), `q` (text in the goal, last prompt, user, or id), and `limit` (the newest N). `total` is the match count before `limit`. Private units, such as an in-page PR question, are never listed, and only their owner can open one by id. Rows include `watcherIds` and `watching`. `GET /sessions/{sessionId}` includes `coOwnerIds`, `watcherIds`, `watching`, `runFiles`, `artifacts`, `queue` (`taskId`, `authorId`, `authorName`, `mode`, `intent`, `position`), `phase`, `closed` (true when the case is closed), and `spend` (`turns`, `tokens`, `dollars`, `hasCost`, `partial`, `unpriced`) when the session has billed turns. Continue stays refused on a closed case until reopen. `turns` holds the newest 20; `turnCount` is the number of the last one, and `GET /history/{sessionId}` returns them all. `transcript` is what the newest run wrote when it ended without a reply. `stored` is false when only the history of a session is left. `notice` is a limit to know about, or empty. Each pull request includes `failing`: it is open and a check failed. Each turn includes `n` and `files` (`name`, `contentType`, `size`). Diff index files include `generated`, the same flag the web diff review uses. `GET /prs/{owner}/{repo}/{n}/diff` uses that same index, so a generated file such as `go.sum` is marked and stays gated until the phone user taps it. `POST /sessions/{sessionId}/dequeue` accepts `taskId` or `index`.

`GET /sessions/{sessionId}` and `GET /sessions/{sessionId}/status` return `phases` as a string, the same value `SessionRuntime` already exposes.

`GET /projects/{project}` is member-visible and includes `forcePushTargets`, `defaultMode`, `githubRepos` (`owner`, `repo`), `errorSources` (`src`, `label`) for the enabled error tabs, and `linearEnabled`, `clickUpEnabled`, `deployEnabled`, and `storageEnabled` for the optional screens a client should show. When `forcePushTargets` is true, the commits UI force-pushes one SHA onto the cherry-pick targets instead of cherry-picking, same as the web commit view. The field is a boolean and never carries a secret.

`POST /projects/{project}/sessions` prefers a Discord thread when the gateway is up and a channel is mapped, same as the web composer. Otherwise it allocates a web-native `w_*` unit. Body accepts `mode` (`fix`, `investigate`, `explain`, `plan`, `operate`; empty uses the project default) and optional `attachments` (`name`, base64 `content`). `POST /sessions/{sessionId}/continue` accepts the same `attachments` and `intent=fix` to promote an investigate session, same as the web Fix & ship follow-up. `POST /projects/{project}/cases` accepts `attachments` the same way. Those three writes use the upload body limit so a 50 MiB attachment batch can arrive as base64.

`POST /projects/{project}/issues/fix` starts a Fix session for each selected issue (`numbers`, optional `owner`/`repo`/`extra`/`model`), same as the web bulk Fix.

`POST /sessions/{sessionId}/questions/{qid}/answer` records a `DECISION:` answer and queues the follow-up continue. Body is `{ "answer": "Yes" }` or `{ "optionIndex": 0 }`. Gates match continue: member + `startSessions`, and the session must be visible. The audit row stores the question id, never the option label.

`GET /whoami` capability maps include `safeOps` with the other template flags. Storage writes use the same `CanStorageWrite` composition as the web: `fileEscalation`, `safeOps`, or `canShip`.

`GET /projects/{project}/errors/{src}/{id}` forwards query `location` and `name`. A deploys.app error needs both. The get returns the group fields (`status`, `count`, `url`, `culprit`, `lastSeen`), `sample`, and `recent` events. Investigate, fix, and resolve read the same locator keys from the body. Resolve accepts `status` `resolved` or `open`; empty defaults to `resolved`. `GET /projects/{project}/errors` accepts `cursor`, `status`, and `sort` and returns `nextCursor` plus `sources` (`src`, `label`). An empty `src` uses the first enabled source, same as the web errors landing. Issue GET includes `linkedPRs` (`number`, `url`, `title`, `state`, `isDraft`, `owner`, `repo`) from GitHub closing references. Issue, Linear, ClickUp, error, and PR GET include `sessions` bound to that ticket (history, including terminal units and PR-review units). Issue, Linear, ClickUp, and PR GET also include `fixHits`: the reuse picker list. Issue, Linear, and ClickUp `fixHits` omit terminal labels. PR `fixHits` matches the web Address picker (`FindByPR` with terminal and agent-review units excluded). A client posts `threadId` from `fixHits`.

`GET /projects/{project}/commits` accepts `ref` and `page` and returns `refs`, `hasNext`, and the shown `ref`. `GET /projects/{project}/code` accepts `owner`, `repo`, `ref`, and `commit` and returns `branches`, `tags`, and recent `commits` for those pickers.

`GET /projects/{project}/commits/{sha}` includes `revertTargets` (`branch`, `pullRequest`), the primary first; it is empty when the caller cannot revert. `POST /projects/{project}/commits/{sha}/revert` accepts `target` (empty is the primary), `owner`, and `repo`, same as the web Revert. It returns `status` (`pr_opened`, `pr_exists`, `pushed`, or `noop`), `target`, `sha`, `from`, `to`, and `branch`, plus `number`, `url`, and `pullRequest` (the GitHub link) for the two pull request statuses. A conflict is an error and pushes nothing. The user MCP tool is `commit_revert`.

Actions: `GET /projects/{project}/actions`, `GET /projects/{project}/actions/runs/{runId}`, `GET /projects/{project}/actions/runs/{runId}/job?job={jobId}` (also accepts `jobId`), `POST /projects/{project}/actions/dispatch`. The list accepts `branch` and `workflow` to filter runs, same as the web Actions page. Each workflow includes `branches` and `locked`. A locked workflow lists only the allowed branches; an unlocked workflow lists remote branches. Dispatchable workflows include `inputs` (`name`, `description`, `required`, `default`, `type`, `options`). Dispatch accepts an `inputs` object. Job log is visible-project, same as the web Actions job fragment. Missing or invalid `job` returns 400. The answer includes `jobLogImages` (`ref`, `digest`), the container images the log names.

Admin writes use `POST /config/{action}` and the web-admin gate. `POST /config/project-clickup` and `POST /config/project-figma` keep the stored `workspaceId`, `listId`, `customIdPrefix`, or `accountLabel` when that key is omitted. An explicit empty string clears that field. An empty `apiKey` keeps the current key. `POST /config/worktrees`, `board`, `project-fetch`, and `ci` keep the stored value for any omitted key. An explicit value still writes. A `ci` save of only `autoFixCI` keeps the stored `autoFixCIMax`. The same omit-preserve rule applies to the other admin writes that share a form with sibling fields: `agent` (`grokBin`, `claudeBin`, `claudeIncludeAnthropicEnv`, and the model fields), `storage` and `project-storage` (`credentialsFile` and the other storage fields), `project-errors-gcp` (`credentialsFile` and the GCP identifiers), `project-errors-sentry`, `project-errors-deploys`, `project-linear`, `project-deploy-env` (`stepTimeoutMaxMs`, `requireCapability`, `allowedRefs`), `project-deploy-var` (`secret`), `project-actions-rule` (`branches`), `apns`, `notify`, `risky`, `models`, `project-github`, `project-cherry-pick-targets`, `project-safe-team`, `project-mode`, and `project-team-set`. On `project-team-set`, an omitted `label` or `capabilities` keeps the stored value of an existing team. Members stay unchanged. An explicit empty string or empty list still clears that field. `POST /config/project-verify-generate` returns suggested verify commands and does not save them; save with `project-verify`. `POST /config/project-errors-sentry` accepts `authToken` and `clearToken`. An empty `authToken` keeps the stored token. `clearToken` true clears it. `POST /config/project-errors-deploys` accepts `apiToken` and `clearToken` the same way. `POST /config/project-linear`, `project-clickup`, and `project-figma` accept `clearApiKey`. An empty `apiKey` keeps the stored key; `clearApiKey` true clears it. Config GET never echoes those secrets. `POST /config/project-storage` accepts `action` `save` (default), `disable`, or `clear`, matching the web Integrations storage form. `disable` turns Files off for the project. `clear` re-inherits the global default, or unlinks storage when no global default is set. Empty identity on `save` is still rejected. `POST /config/project-discord` writes the preferred Discord channel and the per-project guild ID through `SetProjectDiscord`, same as web Save Discord. An omitted `channelId` or `guildId` keeps the stored value. An explicit empty string clears that field. `channel-add` and `channel-remove` still map and unmap channels. `POST /config/project-errors-deploys-generate-token` mints a deploys.app token, stores it, and never returns the secret. `POST /config/model-rates` replaces the spend price table, same as `/config/model-rates` on the web. Body: `{ "rates": { "grok-4.6": { "inputPerMTok": 3, "outputPerMTok": 15, "cacheReadPerMTok": 0.75, "cacheWritePerMTok": 3.75 } } }`. An empty `rates` object clears the table. `POST /config/model-rates/official` fills the table from the official docs, same as the web button. `GET /config` is admin-only and returns the numeric `modelRates` map plus `disabledModels`, `resumeActiveRuns`, `riskyPathGlobs`, `riskyPathUseDefault`, `worktreeDir`, `boardDigestChannel`, `notifyOnDoneLongMs`, `grokBin`, `claudeBin`, and `claudeIncludeAnthropicEnv`. Global `storage` includes `credentialsFile`, the stored path only. Each project includes `sla`, `verifyCommands`, `teams` (`key`, `label`, `capabilities`, `members`), `capabilityByUser`, and `actionsRules` (`repo`, `workflow`, `branches`). Each project also returns `githubRepos` (`owner`, `repo`), `clickUpWorkspaceId`, `clickUpListId`, `clickUpCustomIdPrefix`, `figmaAccountLabel`, `storageCredentialsFile`, and `gcpCredentialsFile`. Those credential fields are paths, never file contents. Error integrations return the non-secret identifiers the web form shows: `gcpProjectId`, `gcpProjectNumber`, `gcpService`, `sentryOrg`, `sentryProject`, `sentryBaseURL`, `deploysErrorsProject`, `deploysErrorsLocation`, and `deploysErrorsDeployment`. The existing `*Set` booleans stay. Unset pointer fields stay unset; they are not treated as free. Config GET never returns Discord tokens, OAuth secrets, API keys, auth tokens, deploys tokens, credential file contents, or the APNs key path. It does return the non-secret Discord bot install fields the web hub shows: `clientId`, `inviteURL`, `invitePermissions`, and `inviteError`. `inviteURL` is the same authorize link the web page opens for invite or re-authorize. `GET /config` also returns `worktreesRoot`, `projectAgentRuns`, `storageInheritCount`, and each project's `path`. With `?project=`, that one project also has `access` (members, teams, and roles, with names and what each can do), `storageEffective`, `storageWarning`, the raw `cherryPickTargetsText`, and the names of environment variables that supply a key. `POST /config/project-clone` clones `remote` (optional `branch`) as project `name`, next to `project-add` for a folder that is already on the server. Every config write leaves an audit row.

`GET /projects/{project}/deploys` keeps `environments` as names and adds `gated` plus `environmentGates`. Optional query `owner`/`repo` selects the catalog repo. JSON includes `repos`, `rows` (service × environment cells), the shown `sha`/`ref`, `canGenerate`, `canDeploy` (by environment, for the caller), and `notConfigured`. One run has `canDeploy` for its own environment. Trigger still needs `service` plus `owner`/`repo` when the project has a catalog. A gated environment requires `expectSha` on trigger, same as the web. `POST /projects/{project}/deploys/generate` reads `requirements`, `model`, `owner`, and `repo` from the body and requires `CanShip()`, same as the web form.

`GET /projects/{project}/files` lists the current folder. Same gates as the web Files page: signed-in project visibility. When the listing is a Google Drive folder, JSON includes `folderOpenURL`, the same current-folder link the web "Open in Drive" control uses. GCS listings omit that field. Hidden projects look missing and never return the URL.

`GET /config/projects/{project}/grok-origin` is admin-only, same as the web Integrations badge. It probes the saved `grokOriginRepo` and returns `state` (`connected`, `failed`, or `unconfigured`), `label` (`connected`, `not connected`, or `not configured`), and on failure a sanitized `detail`. The repo is never taken from the query string. JSON omits checkout paths, remotes, and credentials.

`GET /projects/{project}/commits` and `GET /projects/{project}/commits/{sha}` include `cherryPickTargets`, the branches the caller may cherry-pick or force-push onto; it is empty when they may not.

`GET /projects/{project}/models` returns `groups` (`agent`, `label`, `models` of `value`, `label`, `limits`) and `defaults` for `task`, `review`, and `ask` (`label`, `limits`). `groups` is empty for a caller who may not choose a model.

`GET /sessions/{sessionId}/live` returns `running` and `queueLen`, plus `elapsed`, `activity`, `phases`, `prompt`, and `liveText` while a run is active. It is small enough to poll. `GET /sessions/{sessionId}/status` and push payloads still leave out the prompt and the live text.

`GET /prs/{owner}/{repo}/{n}` includes `mergeMethod`, the configured default, and `reviewers` (`id`, `name`): who the caller may ask for a team review. A team review includes `ghCommentUrl` for its GitHub comment, or `ghMirrorErr` when posting that comment failed.

Cherry-pick conflicts: `GET /projects/{project}/cherrypick/{id}` includes `picked` and `remaining` counts and `error`. `POST` to `…/continue` with files still unresolved, or when the target branch moved, is an error that leaves the job open. `…/abort` also accepts a failed job.

`GET /prs/{owner}/{repo}/{n}/ask` returns the caller's own Ask thread for that pull request: the same live fields plus `turns`. `sessionId` is absent when they have not asked yet. `POST` to the same path asks.

`GET /account/settings` returns `available`, `cursorKeySet`, `cursorKeySavedAt`, `wakeOn`, and `actorId`. `POST /account/settings/cursor-key` with `key` saves the caller's own Cursor API key and `POST /account/settings/cursor-key/clear` removes it. The key itself is never returned.

`GET /projects/{project}/code/file` includes `tokens` for a known language: one row per line of `[class, text]` pairs, where the class is `kw`, `str`, `com`, `num`, `typ`, or empty.

`GET /projects/{project}/files/preview` returns the same base64 download JSON plus `previewKind` (`image` or `pdf`) and refuses types the web preview refuses. `GET /projects/{project}/code/file` stays the line-oriented read. `GET /projects/{project}/code/raw` returns the blob: UTF-8 text, or base64 when the file is binary.

## Operator notes

Keep `webAuth` on. Point the app at `webPublicBaseURL` (HTTPS). The load balancer must forward `Authorization` on `/api/user/v1`. Device tokens live in `data/ios-devices.json` and are dropped when the registering `gl_` is revoked.
