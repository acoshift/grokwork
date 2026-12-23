# User JSON API (`/api/user/v1`)

This is the contract the iOS client on this branch calls. The handlers live on `cursor/ios-backend-abe9` (`internal/web/user_api.go`, PR #3). They are not on `main` yet.

Signed-in human REST API. Distinct from `/mcp/user` and `/api/v1` (`gw_` machine tokens).

Enable with `"userAPI": { "enabled": true }`. Also requires `webAuth.enabled`.

## Auth

```
Authorization: Bearer gl_<publicId>_<secret>
```

Cookies are ignored. `gw_` tokens are rejected. Failed Bearer attempts are rate-limited. Hidden and missing resources both return 404.

## Routes registered by the backend

Identity and personal: `GET /whoami`, `GET /account`, `GET /projects`, `GET /projects/{project}`, `GET /today`, `GET /inbox`, `POST /inbox/read`, `GET /search`, `GET /reviews`, `GET /history`, `GET /history/{sessionId}`, `GET /spend`.

Sessions: `GET /sessions`, `GET /sessions/{sessionId}`, `GET /sessions/{sessionId}/status`, `POST /projects/{project}/sessions`, `POST /sessions/{sessionId}/continue|cancel|reset|dequeue|claim|label|goal|watch|unwatch`, `GET /sessions/{sessionId}/diff`, turn/run/artifact file downloads.

Cases: `GET /cases`, `GET /cases/{key}` (a session id is accepted), `POST /projects/{project}/cases`, `POST /sessions/{sessionId}/case/escalate|answer|close|reopen|customer-update|link|unlink`.

Issues, Linear, ClickUp, errors: list/get plus the write and start actions under `/projects/{project}/...`.

PRs: `GET /ship`, `GET /prs/{owner}/{repo}/{n}`, diff, and the comment/close/review/merge actions.

Commits and code: commits list/get/diff/fetch/review, cherry-pick and conflict actions, force-push, `GET /projects/{project}/code`, `GET /projects/{project}/code/file`, `POST /projects/{project}/code/fetch`.

Deploys, Actions, files, worktrees: the list/get/log/trigger/cancel/redeploy/generate/dispatch/upload/download/prune routes under `/api/user/v1`.

Admin: `GET /config`, `GET /config/skills`, `POST /config/{action}`, API token list/mint/revoke.

Devices: `PUT|DELETE /devices/{deviceId}` with body `{ "apnsToken" }`. Live Activity: `PUT|DELETE /devices/{deviceId}/live-activity` with `{ "sessionId", "liveActivityToken" }`.

Every path above is prefixed with `/api/user/v1`.

## Routes the iOS app does not call

The backend does not register these, so the app does not request them:

- `POST /sessions/{sessionId}/questions/{qid}/answer`
- `GET /sessions/{sessionId}/case` (use `GET /cases/{sessionId}`)
- `GET /projects/{project}/code/raw` (use `GET /projects/{project}/code/file`)
- `GET /projects/{project}/actions/runs/{runId}/job`
- `POST /devices` and unscoped `/devices/live-activity`
- Nested `/config/projects/{project}/...` writes (use `POST /config/{action}`)
