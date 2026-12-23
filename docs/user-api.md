# User JSON API (`/api/user/v1`)

This is the contract the iOS client on this branch calls. The handlers live on `cursor/ios-backend-abe9` at `0fa1aaf39c58de819de6785e23b1972629c5fc6a` (`internal/web/user_api.go`, PR #3). They are not on `main` yet.

Signed-in human REST API. Distinct from `/mcp/user` and `/api/v1` (`gw_` machine tokens).

Enable with `"userAPI": { "enabled": true }`. Also requires `webAuth.enabled`.

## Auth

```
Authorization: Bearer gl_<publicId>_<secret>
```

Cookies are ignored. `gw_` tokens are rejected. Failed Bearer attempts are rate-limited. Hidden and missing resources both return 404.

JSON writes stay capped at 1 MiB. `POST /projects/{project}/files/upload` accepts a body large enough for a 50 MiB file, including base64.

## Routes registered by the backend

Identity and personal: `GET /whoami`, `GET /account`, `GET /projects`, `GET /projects/{project}`, `GET /today`, `GET /projects/{project}/today`, `GET /inbox`, `POST /inbox/read`, `GET /search`, `GET /reviews`, `GET /history`, `GET /history/{sessionId}`, `GET /spend`, `GET /projects/{project}/spend`.

Sessions: `GET /sessions`, `GET /projects/{project}/sessions`, `GET /sessions/{sessionId}` (includes `openQuestions`), `GET /sessions/{sessionId}/status` (includes `startedAt` when the run has started), `POST /projects/{project}/sessions`, `POST /sessions/{sessionId}/continue|cancel|reset|dequeue|claim|label|goal|watch|unwatch`, `POST /sessions/{sessionId}/questions/{qid}/answer`, `GET /sessions/{sessionId}/diff`, turn/run/artifact file downloads.

`GET /sessions` rows include `watcherIds` and `watching`. `GET /sessions/{sessionId}` includes `coOwnerIds`, `watcherIds`, `watching`, `runFiles`, and `artifacts`. Each turn includes `n` and `files` (`name`, `contentType`, `size`). Session GET and status send `phases` as a string. Diff index files include `generated`.

`GET /projects/{project}` is member-visible and includes `forcePushTargets`.

`POST /sessions/{sessionId}/questions/{qid}/answer` records a `DECISION:` answer and queues the follow-up continue. Body is `{ "answer": "Yes" }` or `{ "optionIndex": 0 }`. Gates match continue: member + `startSessions`, and the session must be visible.

Cases: `GET /cases`, `GET /projects/{project}/cases`, `GET /cases/{key}` (a session id is accepted), `POST /projects/{project}/cases`, `POST /sessions/{sessionId}/case/escalate|answer|close|reopen|customer-update|link|unlink`.

Issues, Linear, ClickUp, errors: list/get plus the write and start actions under `/projects/{project}/...`.

PRs: `GET /ship`, `GET /projects/{project}/ship`, `GET /projects/{project}/reviews`, `GET /prs/{owner}/{repo}/{n}`, diff, and the comment/close/review/merge actions.

Commits and code: commits list/get/diff/fetch/review, cherry-pick and conflict actions, force-push, `GET /projects/{project}/code`, `GET /projects/{project}/code/file`, `GET /projects/{project}/code/raw`, `POST /projects/{project}/code/fetch`.

`GET /projects/{project}/code/file` stays the line-oriented read. `GET /projects/{project}/code/raw` returns the blob: UTF-8 text, or base64 when the file is binary.

Deploys, Actions, files, worktrees: the list/get/log/trigger/cancel/redeploy/generate/dispatch/upload/download/prune routes under `/api/user/v1`.

`GET /projects/{project}/deploys` keeps `environments` as names and adds `gated` plus `environmentGates`. A gated environment requires `expectSha` on trigger.

`GET /projects/{project}/files/preview` returns the same base64 download JSON plus `previewKind` (`image` or `pdf`) and refuses types the web preview refuses.

Actions job log: `GET /projects/{project}/actions/runs/{runId}/job?job={jobId}` (also accepts `jobId`). Visible project. Missing or invalid `job` returns 400. The response includes `jobLog` and `jobLogClipped`.

Admin: `GET /config`, `GET /config/skills`, `POST /config/{action}`, API token list/mint/revoke.

`GET /config` returns `modelRates`, `disabledModels`, `resumeActiveRuns`, `riskyPathGlobs`, `riskyPathUseDefault`, `maxConcurrentRuns`, `maxConcurrentRunsUser`, `summarizeModel`, `reviewModel`, `askModel`, `worktreeIdleTTLDays`, `terminalSessionTTLDays`, `autoFixCI`, `autoFixCIMax`, `boardStaleDays`, and `notifyOnDone`. Non-secret `apns` includes `enabled`, `teamId`, `keyId`, `bundleId`, `sandbox`, and `keyFileSet`. It never returns the key path or key bytes. Each project includes `sla`, `verifyCommands`, `teams`, `capabilityByUser`, `memberIds`, `allowedUserIds`, `forcePushTargets`, `githubRepos` (`owner`, `repo`), `clickUpWorkspaceId`, `clickUpListId`, `clickUpCustomIdPrefix`, `figmaAccountLabel`, `preferGrokOrigin`, and `grokOriginRepo`. Error integrations return the non-secret identifiers `gcpProjectId`, `gcpProjectNumber`, `gcpService`, `sentryOrg`, `sentryProject`, `sentryBaseURL`, `deploysErrorsProject`, `deploysErrorsLocation`, and `deploysErrorsDeployment`. The existing `*Set` booleans stay. Secrets stay absent. `GET /config` is web-admin only.

`GET /config` also returns host `grokBin`, `claudeBin`, and `claudeIncludeAnthropicEnv`; global `storage.credentialsFile`; and per project `storageCredentialsFile`, `gcpCredentialsFile`, and `actionsRules` (`repo`, `workflow`, `branches`). Deploy env rows include `stepTimeoutMaxMs`, and each env key includes `secret`. Each team includes `key`, `label`, and `capabilities`. Credential fields are paths only. The phone never displays credential file contents. A blank unloaded credentials path is omitted on save. A team save posts the loaded label and capabilities, and omits a blank unloaded field.

`POST /config/run` accepts `maxConcurrentRuns` and `maxConcurrentRunsUser`. `0` means unlimited.

`POST /config/project-clickup` keeps the stored `customIdPrefix` when that key is omitted. An explicit empty string clears it. Config GET may later return `clickUpCustomIdPrefix`.

`POST /config/apns` accepts `enabled`, `teamId`, `keyId`, `bundleId`, `sandbox`, and `keyFile`. A blank `keyFile` keeps the stored path.

`POST /config/model-rates` is web-admin only. Body: `{ "rates": { "<model>": { "inputPerMTok", "outputPerMTok", "cacheReadPerMTok", "cacheWritePerMTok" } } }`. An empty `rates` object clears the table. Unset pointer fields stay unset.

`POST /config/model-rates/official` is web-admin only. It fills the table from the official docs.

`POST /config/project-verify-generate` is web-admin only. Body includes `project`. It returns suggested verify commands in `text` and does not save them. Save with `project-verify`.

`POST /config/project-errors-deploys-generate-token` is web-admin only. Body includes `project`, `enabled`, `deploysProject`, `location`, and `deployment`. It stores the token and never returns the secret. The response may include `expiresAt`.

Devices: `PUT|DELETE /devices/{deviceId}` with body `{ "apnsToken" }`. Live Activity: `PUT|DELETE /devices/{deviceId}/live-activity` with `{ "sessionId", "liveActivityToken" }`. Live Activity content-state includes `project`, `goal`, `caseKey`, `phase`, `activity`, `elapsed`, `startedAt`, `queueLen`, `label`, `state`, and `stale`. `state` is `running`, `queued`, or `idle`. Payloads omit LiveText, prompts, diffs, and filesystem paths.

Every path above is prefixed with `/api/user/v1`.

## Routes the iOS app does not call

- `GET /sessions/{sessionId}/case` (use `GET /cases/{sessionId}`)
- `POST /devices` and unscoped `/devices/live-activity`
- Nested `/config/projects/{project}/...` writes (use `POST /config/{action}`)
