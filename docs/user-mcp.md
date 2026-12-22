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

## Revoke

Revoking a login token at `/account/tokens/revoke`:

- stops MCP Bearer immediately
- stops new `POST /login` with that secret
- does **not** delete an already-minted browser cookie (sessions are not keyed by token id)

## Out of scope on this MCP

Account link/unlink, login-token mint/revoke, OAuth, in-session `grokwork` tools, and `/api/v1` machine operations.
