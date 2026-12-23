# User JSON API (`/api/user/v1`)

Signed-in human REST API for the native iOS app. Distinct from `/mcp/user` (external agents) and `/api/v1` (machine `gw_` tokens).

Enable with `"userAPI": { "enabled": true }` in `config.json`. Default off. Also requires `webAuth.enabled`. Independent of `userMCP.enabled`.

## Auth

```
Authorization: Bearer gl_<publicId>_<secret>
```

Mint the secret at `/account/tokens`. Cookies are ignored. CSRF does not apply. Success does not set a cookie.

`gw_` API tokens are rejected here. `gl_` login tokens are still rejected on `/api/v1`. Failed Bearer attempts are rate-limited per client IP. Role, project visibility, feature flags, and capability templates are re-checked on every request.

When `webAuth` is off the API refuses (404), even if `userAPI.enabled` is true.

## Push

Inbox remains the durable notification record. When `apns.enabled` is true and team/key/bundle/keyFile are set, a successful `inbox.Append` also sends an APNs alert to that actor's registered devices. A failed push does not drop the inbox row.

The operator holds the APNs `.p8` at `apns.keyFile`. Config GET never returns the key bytes or the path.

Live Activity content-state is pushed while a focused session is running (`running` or `queueLen > 0`). Payloads omit LiveText, prompts, diffs, and filesystem paths. Lock-screen case copy is the case key plus a truncated title.

Discord DMs and thread pings are unchanged.

## Operator notes

Keep `webAuth` on. Point the app at `webPublicBaseURL` (HTTPS). The load balancer must forward `Authorization` on `/api/user/v1`. Device tokens live in `data/ios-devices.json` and are dropped when the registering `gl_` is revoked.
