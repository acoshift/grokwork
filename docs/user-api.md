# User JSON API (`/api/user/v1`)

This is the contract the iOS client on this branch calls. The handlers live on `cursor/ios-backend-abe9` at `3819031007b62cdb558ca6868db9dddaf06da244` (`internal/web/user_api.go`, PR #3). They are not on `main` yet.

Signed-in human REST API. Distinct from `/mcp/user` and `/api/v1` (`gw_` machine tokens).

Enable with `"userAPI": { "enabled": true }`. Also requires `webAuth.enabled`.

## Auth

```
Authorization: Bearer gl_<publicId>_<secret>
```

Cookies are ignored. `gw_` tokens are rejected. Failed Bearer attempts are rate-limited. Hidden and missing resources both return 404.

## Routes registered by the backend

Identity and personal: `GET /whoami`, `GET /account`, `GET /projects`, `GET /projects/{project}`, `GET /today`, `GET /projects/{project}/today`, `GET /inbox`, `POST /inbox/read`, `GET /search`, `GET /reviews`, `GET /history`, `GET /history/{sessionId}`, `GET /spend`, `GET /projects/{project}/spend`.

Sessions: `GET /sessions`, `GET /projects/{project}/sessions`, `GET /sessions/{sessionId}` (includes `openQuestions`), `GET /sessions/{sessionId}/status`, `POST /projects/{project}/sessions`, `POST /sessions/{sessionId}/continue|cancel|reset|dequeue|claim|label|goal|watch|unwatch`, `POST /sessions/{sessionId}/questions/{qid}/answer`, `GET /sessions/{sessionId}/diff`, turn/run/artifact file downloads.

`POST /sessions/{sessionId}/questions/{qid}/answer` records a `DECISION:` answer and queues the follow-up continue. Body is `{ "answer": "Yes" }` or `{ "optionIndex": 0 }`. Gates match continue: member + `startSessions`, and the session must be visible.

Cases: `GET /cases`, `GET /projects/{project}/cases`, `GET /cases/{key}` (a session id is accepted), `POST /projects/{project}/cases`, `POST /sessions/{sessionId}/case/escalate|answer|close|reopen|customer-update|link|unlink`.

Issues, Linear, ClickUp, errors: list/get plus the write and start actions under `/projects/{project}/...`.

PRs: `GET /ship`, `GET /projects/{project}/ship`, `GET /projects/{project}/reviews`, `GET /prs/{owner}/{repo}/{n}`, diff, and the comment/close/review/merge actions.

Commits and code: commits list/get/diff/fetch/review, cherry-pick and conflict actions, force-push, `GET /projects/{project}/code`, `GET /projects/{project}/code/file`, `POST /projects/{project}/code/fetch`.

Deploys, Actions, files, worktrees: the list/get/log/trigger/cancel/redeploy/generate/dispatch/upload/download/prune routes under `/api/user/v1`.

Actions job log: `GET /projects/{project}/actions/runs/{runId}/job?job={jobId}` (also accepts `jobId`). Visible project. Missing or invalid `job` returns 400. The response includes `jobLog` and `jobLogClipped`.

Admin: `GET /config` (includes numeric `modelRates`), `GET /config/skills`, `POST /config/{action}`, API token list/mint/revoke.

`POST /config/model-rates` is web-admin only. Body: `{ "rates": { "<model>": { "inputPerMTok", "outputPerMTok", "cacheReadPerMTok", "cacheWritePerMTok" } } }`. An empty `rates` object clears the table. Unset pointer fields stay unset.

Devices: `PUT|DELETE /devices/{deviceId}` with body `{ "apnsToken" }`. Live Activity: `PUT|DELETE /devices/{deviceId}/live-activity` with `{ "sessionId", "liveActivityToken" }`.

Every path above is prefixed with `/api/user/v1`.

## Routes the iOS app does not call

- `GET /sessions/{sessionId}/case` (use `GET /cases/{sessionId}`)
- `GET /projects/{project}/code/raw` (alias of `GET /projects/{project}/code/file`)
- `GET /projects/{project}/files/preview` (alias of download)
- `POST /devices` and unscoped `/devices/live-activity`
- Nested `/config/projects/{project}/...` writes (use `POST /config/{action}`)
