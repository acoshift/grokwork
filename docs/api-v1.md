# Machine API v1

Private JSON API for remote agents (cloud VM, CI, MCP). Not a public SaaS.

Enable with `"api": { "enabled": true }` in `config.json`. Default off, and then every route but `health` is a 404.

## Auth

```
Authorization: Bearer gw_<publicId>_<secret>
```

Cookies are ignored. CSRF does not apply. `GET /api/v1/health` is unauthenticated.

An error is `{"error": {"code", "message"}}`. What the token may not see is a 404. Request bodies are capped at 1 MiB.

## Operator recipe

1. Create a project capability template `automation-runner` with **only** `startSessions`.
2. Create a team that names that template; add the token actor `token:<id>`.
3. Mint at `/config?pane=access` (web auth + admin). Copy the secret once.
4. Set `api.enabled` true. The VM must already reach `httpListen` (Tailscale / private bind).

Open-LAN mint is refused. First token without web auth: set `GROK_WORK_API_BOOTSTRAP_TOKEN` (full wire token) and `GROK_WORK_API_BOOTSTRAP_PROJECTS` (comma list). Bootstrap inserts only if that public id is **absent** (a revoked row blocks re-insert). Caps default to startSessions-only.

Such a token can start `investigate` and `explain` sessions, and nothing that changes code or GitHub. To create issues, or to start `fix`, `plan`, or `operate` or choose a `model`, both the token (minted with GitHub writes) and its template need `githubWrites`. Without it the answer is 403.

## Endpoints

| Method | Path | Notes |
|--------|------|--------|
| GET | `/api/v1/health` | `{ok, api}`, where `api` is false when the API is off — no secrets |
| GET | `/api/v1/whoami` | actor, label, projects, effective caps, and `expiresAt` when the token ends |
| GET | `/api/v1/projects` | names only |
| POST | `/api/v1/projects/{p}/issues` | `title` and `kind` (`feature` or `bug`) required; `body`; `owner` and `repo` when the project has several repositories |
| POST | `/api/v1/projects/{p}/sessions` | `prompt` required; `title`, `mode`, `model`. Always web-native `w_*`; poll status |
| GET | `/api/v1/sessions/{id}` | owner/co-owner only; else 404 |
| POST | `/api/v1/sessions/{id}/continue` | `prompt`; owner/co-owner + startSessions. A closed case is a 409 |
| POST | `/api/v1/sessions/{id}/cancel` | owner/co-owner |

Without `mode`, a session uses the project's default, which is `fix` when none is set. So a startSessions-only token has to send `"mode": "investigate"`.

Creating POSTs (issues, sessions, and continue) accept `Idempotency-Key`. Same body replays for 24 hours; different body → 409.

A start can also be refused with 409 `no_task_model` (an admin has to choose a task model), 409 `spend_limit` (the project is at its spending limit), 409 `conflict` (the session's queue is full), or 429 `rate_limited`.

Idle for pollers: `running == false && queueLen == 0`. Do not wait for label `done`.

## Examples

```bash
curl -sS -X POST "$GROKWORK_URL/api/v1/projects/app/sessions" \
  -H "Authorization: Bearer $GROKWORK_TOKEN" \
  -H "Content-Type: application/json" \
  -H "Idempotency-Key: $(uuidgen)" \
  -d '{"prompt":"Fix the nil panic in checkout","mode":"investigate"}'
```

```bash
curl -sS -X POST "$GROKWORK_URL/api/v1/projects/app/issues" \
  -H "Authorization: Bearer $GROKWORK_TOKEN" \
  -H "Content-Type: application/json" \
  -d '{"title":"Mobile checkout flaky","kind":"bug","body":"Seen in prod"}'
```

See `docs/design-remote-agent-api.md` for the full design (K22–K26).
