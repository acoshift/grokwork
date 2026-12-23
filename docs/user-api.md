# Human JSON user API (iOS / signed-in clients)

This is the contract the native iOS app codes against. The Go handlers for these routes are **not on `main` yet**; a separate backend change is expected to serve them on the same public HTTPS origin as the web UI.

The catalog reuses the signed-in user MCP handlers (`docs/user-mcp.md`) and fills the web-only gaps listed in the iOS plan: inbox mark-read, spend, history, session files, cherry-pick conflicts, force-push, full admin config, devices, and Live Activity focus.

Do **not** use `/api/v1` (`gw_` machine tokens) or cookie HTML as the phone identity. Do **not** accept `gl_` on `/api/v1`.

## Auth

```
Authorization: Bearer gl_<publicId>_<secret>
```

- HTTPS only.
- Cookies and CSRF are ignored.
- `webAuth` must be on. When the user API is disabled, routes return **404**.
- Failed Bearer attempts are rate-limited. Failures return a generic **401**.
- Role, project visibility, feature flags, and capability templates are re-checked on every request. Hiding a button is not authorization.
- JSON errors use `{ "error": { "code": "...", "message": "..." } }` (same envelope as `/api/v1`). Hidden and missing resources both return **404**.
- Mutating calls audit with `detail.source=ios` (or `user-api`). No prompts, paths, or secrets in the audit row.

Session and status JSON **never** include `cwd`, worktree paths, `branch` of a local checkout, or `LiveText`.

Idle for pollers: `running == false && queueLen == 0`. Do not wait for label `done`.

## Identity and personal queues

| Method | Path | Notes |
|---|---|---|
| GET | `/api/user/whoami` | Same JSON as user MCP `whoami` |
| GET | `/api/user/projects` | `{ "projects": [ { "name" } ] }` |
| GET | `/api/user/projects/{project}` | Project overview counts + `recent` sessions |
| GET | `/api/user/today?project=` | Waiting-on-you + owned in-flight sessions |
| GET | `/api/user/inbox` | `{ "items": [ { seq, at, kind, subject, body, url, unitId, project, unread } ] }` |
| POST | `/api/user/inbox/read` | `{ "seq": n }` or `{ "all": true }` |
| GET | `/api/user/search?q=&project=` | Visibility before ranking. Exact case key may return `{ "redirect": { sessionId, project, caseKey } }` |
| GET | `/api/user/reviews?project=` | Team reviews assigned to the caller |
| GET | `/api/user/history` | History list |
| GET | `/api/user/history/{threadID}` | History detail + turns |
| GET | `/api/user/spend?project=` | Spend rollup. Tokens and dollars stay separate; unpriced models stay unpriced |
| GET | `/api/user/account` | Signed-in identity display. No link/unlink, no login-token mint |

Inbox kinds: `run.done`, `review.requested`, `sla.breached`, `deploy.done`.

## Sessions

| Method | Path | Notes |
|---|---|---|
| GET | `/api/user/sessions?project=` | Visible sessions. Include `ownerId`, `watcherIds`, `running` when known |
| GET | `/api/user/sessions/{id}` | Metadata, live run, capped recent turns. Project-visible, not owner-only |
| GET | `/api/user/sessions/{id}/status` | `running`, `queueLen`, `activity`, `idle`, plus `elapsed`, `phases`, `startedAt`, `label`, `goal`, `caseKey`, `casePhase`, `openQuestionCount` |
| POST | `/api/user/projects/{project}/sessions` | `{ prompt, title?, mode?, model? }`. Discord thread when mapped and the gateway is up; otherwise `w_*` |
| POST | `/api/user/sessions/{id}/continue` | `{ prompt }` |
| POST | `/api/user/sessions/{id}/cancel` | Control check |
| POST | `/api/user/sessions/{id}/reset` | Control check |
| POST | `/api/user/sessions/{id}/dequeue` | `{ index? }` |
| POST | `/api/user/sessions/{id}/claim` | |
| POST | `/api/user/sessions/{id}/label` | `{ label }` |
| POST | `/api/user/sessions/{id}/goal` | `{ goal }` |
| POST | `/api/user/sessions/{id}/watch` | |
| POST | `/api/user/sessions/{id}/unwatch` | |
| GET | `/api/user/sessions/{id}/diff?path=&base=` | File index, or one file's hunks when `path` is set |
| GET | `/api/user/sessions/{id}/turns/{n}/files/{name}` | Turn file download |
| GET | `/api/user/sessions/{id}/run/files/{name}` | Run file download |
| GET | `/api/user/sessions/{id}/artifacts/{name}` | Artifact download |
| POST | `/api/user/sessions/{id}/questions/{qid}/answer` | `{ answer }` when the web session rail exposes open `DECISION:` questions |

Start destination matches the web composer (Discord-prefer). Model selection requires builder-class `CanShip()`.

## Cases

| Method | Path |
|---|---|
| GET | `/api/user/cases?project=&phase=&owner=&severity=&sla=` |
| GET | `/api/user/cases/{key}` |
| GET | `/api/user/sessions/{id}/case` |
| POST | `/api/user/projects/{project}/cases` |
| POST | `/api/user/sessions/{id}/case/escalate` |
| POST | `/api/user/sessions/{id}/case/answer` |
| POST | `/api/user/sessions/{id}/case/close` |
| POST | `/api/user/sessions/{id}/case/reopen` |
| POST | `/api/user/sessions/{id}/case/customer-update` |
| POST | `/api/user/sessions/{id}/case/link` |
| POST | `/api/user/sessions/{id}/case/unlink` |

Forbidden case keys look like missing.

## Issues, Linear, ClickUp, errors

| Method | Path |
|---|---|
| GET | `/api/user/projects/{project}/issues?state=&owner=&repo=` |
| GET | `/api/user/projects/{project}/issues/{n}` |
| POST | `/api/user/projects/{project}/issues` | `kind` required: `feature` or `bug` |
| POST | `/api/user/projects/{project}/issues/{n}/comments` |
| POST | `/api/user/projects/{project}/issues/{n}/close` |
| POST | `/api/user/projects/{project}/issues/{n}/fix` |
| POST | `/api/user/projects/{project}/issues/{n}/implement` |
| POST | `/api/user/projects/{project}/issues/{n}/plan` |
| POST | `/api/user/projects/{project}/issues/{n}/items/start` |
| GET | `/api/user/projects/{project}/linear` |
| GET | `/api/user/projects/{project}/linear/{identifier}` |
| POST | `/api/user/projects/{project}/linear/{identifier}/fix` |
| GET | `/api/user/projects/{project}/clickup` |
| GET | `/api/user/projects/{project}/clickup/{id}` |
| POST | `/api/user/projects/{project}/clickup/{id}/fix` |
| GET | `/api/user/projects/{project}/errors?src=` |
| GET | `/api/user/projects/{project}/errors/{src}/{id}` |
| POST | `/api/user/projects/{project}/errors/{src}/{id}/investigate` |
| POST | `/api/user/projects/{project}/errors/{src}/{id}/fix` |
| POST | `/api/user/projects/{project}/errors/{src}/{id}/resolve` |

## Pull requests

Three review kinds stay three routes, as on the web.

| Method | Path |
|---|---|
| GET | `/api/user/ship?project=&state=` |
| GET | `/api/user/prs/{owner}/{repo}/{n}?project=` |
| GET | `/api/user/prs/{owner}/{repo}/{n}/diff?path=` |
| POST | `/api/user/prs/{owner}/{repo}/{n}/comments` |
| POST | `/api/user/prs/{owner}/{repo}/{n}/close` |
| POST | `/api/user/prs/{owner}/{repo}/{n}/reviews` | Team verdict. Not a GitHub approval |
| POST | `/api/user/prs/{owner}/{repo}/{n}/github-reviews` | `approve` / `request-changes` / `comment` |
| POST | `/api/user/prs/{owner}/{repo}/{n}/review-requests` |
| POST | `/api/user/prs/{owner}/{repo}/{n}/review-requests/cancel` |
| POST | `/api/user/prs/{owner}/{repo}/{n}/agent-review` |
| POST | `/api/user/prs/{owner}/{repo}/{n}/address-ci` |
| POST | `/api/user/prs/{owner}/{repo}/{n}/address-review` |
| POST | `/api/user/prs/{owner}/{repo}/{n}/ask` |
| POST | `/api/user/prs/{owner}/{repo}/{n}/resolve-conflicts` |
| POST | `/api/user/prs/{owner}/{repo}/{n}/update-branch` |
| POST | `/api/user/prs/{owner}/{repo}/{n}/merge` | Human merge. Same background job as the web button |

## Commits, code, cherry-pick

| Method | Path |
|---|---|
| GET | `/api/user/projects/{project}/commits?repo=&ref=&page=` |
| GET | `/api/user/projects/{project}/commits/{sha}` |
| GET | `/api/user/projects/{project}/commits/{sha}/diff?path=` |
| POST | `/api/user/projects/{project}/commits/fetch` |
| POST | `/api/user/projects/{project}/commits/{sha}/review` |
| GET | `/api/user/projects/{project}/code?path=&repo=&ref=` |
| GET | `/api/user/projects/{project}/code/raw?path=` |
| POST | `/api/user/projects/{project}/code/fetch` |
| POST | `/api/user/projects/{project}/commits/cherrypick` | `{ target, shas, repo? }` |
| GET | `/api/user/projects/{project}/cherrypick/{id}` |
| POST | `/api/user/projects/{project}/cherrypick/{id}/file` |
| POST | `/api/user/projects/{project}/cherrypick/{id}/ours` |
| POST | `/api/user/projects/{project}/cherrypick/{id}/theirs` |
| POST | `/api/user/projects/{project}/cherrypick/{id}/continue` |
| POST | `/api/user/projects/{project}/cherrypick/{id}/abort` |
| POST | `/api/user/projects/{project}/cherrypick/{id}/suggest` |
| POST | `/api/user/projects/{project}/commits/force-push` |

`?repo=` containment is unchanged: one clean path element inside the project.

## Deploys, Actions, files, worktrees

| Method | Path |
|---|---|
| GET | `/api/user/deploys` | Global board (read) |
| GET | `/api/user/projects/{project}/deploys` |
| GET | `/api/user/projects/{project}/deploys/{runID}` |
| GET | `/api/user/projects/{project}/deploys/{runID}/log?step=` |
| POST | `/api/user/projects/{project}/deploys` | `{ env, ref?, expectSha?, service? }`. Gated envs require `expectSha` |
| POST | `/api/user/projects/{project}/deploys/{runID}/cancel` |
| POST | `/api/user/projects/{project}/deploys/{runID}/redeploy` |
| POST | `/api/user/projects/{project}/deploys/generate` |
| GET | `/api/user/projects/{project}/actions` |
| GET | `/api/user/projects/{project}/actions/runs/{runID}` |
| GET | `/api/user/projects/{project}/actions/runs/{runID}/job?job=` |
| POST | `/api/user/projects/{project}/actions/dispatch` |
| GET | `/api/user/projects/{project}/files?prefix=` |
| GET | `/api/user/projects/{project}/files/download?key=` |
| POST | `/api/user/projects/{project}/files/upload` |
| POST | `/api/user/projects/{project}/files/delete` |
| GET | `/api/user/worktrees?project=` | Paths omitted |
| POST | `/api/user/worktrees/prune` | Web admin |
| POST | `/api/user/worktrees/prune-idle` | Web admin |

## Admin (web role admin)

| Method | Path |
|---|---|
| GET | `/api/user/config?project=` | Non-secret snapshot, same as `config_get` |
| POST | `/api/user/config/projects` | Add project |
| POST | `/api/user/config/projects/remove` | Remove project |
| POST | `/api/user/config/projects/{project}/...` | Members, teams, capabilities, workflow, integrations, deploy, SLA, verify |
| POST | `/api/user/config/channels` | Map a Discord channel |
| POST | `/api/user/config/channels/remove` | Remove a channel mapping |
| POST | `/api/user/config/guild` | Set guild |
| POST | `/api/user/config/run` | Run limits |
| POST | `/api/user/config/agent` | Agent and model |
| POST | `/api/user/config/notify` | notify-on-done |
| POST | `/api/user/config/user-mcp` | `userMCP.enabled` |
| POST | `/api/user/config/...` | Remaining `/config` writes (model rates, storage, worktrees, board, CI, PR links, risky paths, resume) |
| GET | `/api/user/config/api-tokens` |
| POST | `/api/user/config/api-tokens` | Secret returned once |
| POST | `/api/user/config/api-tokens/revoke` |

Config GET never returns Discord tokens, OAuth secrets, or the APNs `.p8`.

## Devices and Live Activity

| Method | Path | Notes |
|---|---|---|
| POST | `/api/user/devices` | `{ token, platform: "ios", bundleId }` APNs device token. No token echo |
| DELETE | `/api/user/devices` | Unregister this device (logout / token revoke) |
| PUT | `/api/user/devices/live-activity` | `{ sessionId, pushToken }` Focus one session. Empty `sessionId` unfocuses |
| DELETE | `/api/user/devices/live-activity` | End focus |

Push payloads stay at inbox subject/body: no paths, no prompts, no customer-update drafts. Inbox remains the durable record; a failed APNs send must not drop the inbox row.

## Gates the client hides against

The server still refuses. The app hides CTAs using `whoami`:

1. Web role `viewer` / `member` / `admin`
2. Host features: `startSessions`, `githubWrites`, `merge`, `prReviews`, `deploy`, `storage`
3. Per-project capabilities, including `canShip` for model selection

Worktree prune and `/config` require web role admin. Merge still needs `features.merge`. GitHub review needs `githubWrites` plus the project `githubWrites` capability. Team review needs `prReviews`.
