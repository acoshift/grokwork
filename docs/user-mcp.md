# User MCP (`grokwork-user`)

Private MCP server so an external agent can act as a signed-in web user. Distinct from the in-session `grokwork` MCP (same-machine coding run) and from `/api/v1` (machine `gw_` tokens).

Enable with `"userMCP": { "enabled": true }` in `config.json`. Default off. Also requires `webAuth.enabled`. The client must already reach `httpListen` (Tailscale / private bind).

## Auth

```
Authorization: Bearer gl_<publicId>_<secret>
```

Mint the secret at `/account/tokens` (same login token used for browser `POST /login`). Cookies are ignored. CSRF does not apply. Success does not set a cookie.

`gw_` API tokens are rejected here. `gl_` login tokens are still rejected on `/api/v1`.

Role, project visibility, feature flags, and capability templates are the same as the web UI, re-checked on every request.

## Endpoint

```
POST /mcp/user
```

JSON-RPC MCP (`initialize`, `tools/list`, `tools/call`, `ping`). GET is 405.

## Start destination

`session_start` prefers a Discord thread when the gateway is up and a channel is mapped, same as the web composer. Otherwise it allocates a web-native `w_*` unit.

## Hand work to a project's agent

`project_agent_send` posts a message to your own chat with a project's agent, the same chat as `/projects/{project}/agent`. Use it to hand over a plan: the agent starts and follows the sessions. It needs `webAuth.features.projectAgent` and the member role.

- The agent sees that chat and your `message`, not the conversation you are sending from, and it cannot open files. Put the whole plan in the message and say what to do with it.
- There is no confirm step. If the message asks for a merge or a deploy, the agent does it with your permissions.
- The call returns at once with the chat's `sessionId`. Poll `session_status` until it is idle, then read the reply with `session_get`. A turn whose `kind` is `notice` is a status line from grokwork, not a reply. One whose `kind` is `report` is the agent reporting on sessions that ended, which nobody sent a message for. `project_get` also returns the id, as `agentSessionId`.
- The agent does not wait for the sessions it starts. Its reply names them, and it writes a report in the chat when they finish or fail. To follow one yourself, use `session_status` and `session_get`.
- `session_cancel` stops the agent and `session_dequeue` drops a waiting message. The other session and case tools refuse a chat.
- A message sent while the agent works is queued. While it works **on Grok** the message is refused instead: a Grok chat can reach the MCP servers in the host's Grok login, and if this server is one of them, the agent could keep messaging itself.

## Wake a Grok Build agent when a session goes idle

A Grok Build agent does not have to poll `session_status`. It calls `session_wake` with the `sessionId` and its own `agentId` (`bc-…`), and grokwork messages that agent through the Cursor Cloud Agents API each time the session goes idle. The agent then reads the session with `session_get` and goes on with `session_continue`.

Turn it on in `config.json` and restart grokwork:

```json
"grokBuildHook": { "enabled": true, "userIds": ["<your actor id, from whoami>"] }
```

Then each person saves their own Cursor API key at `/account/settings` (**Settings**, next to your name). Use a key of the Cursor account that owns the agent. grokwork sends with the key of whoever called `session_wake`. The page says only whether a key is set. Keys are stored in `data/cursor-keys.json`, in plain text, readable by the host user only. Coding agents run as that user, so an agent with a shell can read the file, as it can `config.json`.

A host key is optional, in the `GROK_WORK_CURSOR_API_KEY` environment variable or `grokBuildHook.apiKey`. It is used for listed people who saved no key of their own. If their own key is refused, the host key is not tried. Set `webPublicBaseURL` too, or the message carries only the path of the session page.

- **Who may use it.** The host key can message every agent its owner has, so only the accounts in `userIds` can set a wake, also with a key of their own. For everyone else, and for a listed account with no key to use, the tool does not exist. An empty list allows nobody.
- **When it sends.** Once per idle: the run ended and nothing is queued. A run with a follow-up behind it sends nothing.
- **What it sends.** Session id, project, result (`completed`, `failed`, or `stopped` when a user stopped it), label, and link. Never the goal, a prompt, or a reply.
- **Busy agents.** The message is sent as a steer, so a working agent gets it in its current turn.
- **Already idle.** If the reply to `session_wake` has `idle: true`, no message is coming for the run that ended. Read the session right away.
- **Which agent.** One per session; a new `agentId` replaces the last, and an empty one stops the messages. Use the id of a top-level chat: Cursor refuses messages to a subagent that only its parent can drive.
- **Failures.** Only a rate limit or a failed connection is retried, a few times. Other errors are logged and not retried, because the API could deliver the message twice. A message still waiting for a retry is lost if grokwork restarts.

## Attach files

`session_start`, `session_continue`, and `case_create` take `uploads`, a list of up to 10 upload ids. File bytes do not go through the MCP call (its body is capped at 1 MiB, and base64 would fill the model's context):

1. Call `upload_create` with the file `name`. It returns `uploadId`, `url`, and a ready `curl` command.
2. Send the raw file: `curl --fail-with-body -T ./app.log '<url>'`. No `Authorization` header: the id in the URL is the credential, and it can only write that one file, once.
3. Pass the id: `"uploads": ["<uploadId>"]`.

Each file may be up to 500 MiB. An unused upload expires after an hour (counted again from when the file arrives) or when grokwork restarts, and each account may hold 10 at a time. Only the account that created an upload can attach it. A start that is refused does not spend its uploads, so it can be retried without sending the files again.

The URL uses `webPublicBaseURL`, or the host the client called when that is unset. A reverse proxy in front of grokwork must allow request bodies this large.

## Revoke

Revoking a login token at `/account/tokens/revoke`:

- stops MCP Bearer immediately
- stops new `POST /login` with that secret
- does **not** delete an already-minted browser cookie (sessions are not keyed by token id)

## Out of scope on this MCP

Account link/unlink, login-token mint/revoke, OAuth, in-session `grokwork` tools, and `/api/v1` machine operations.
