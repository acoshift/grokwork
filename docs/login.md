# Login and accounts

## Set up login

Login is **on by default**. Grok Work does not start until it knows three things: one login provider, `webPublicBaseURL`, and the first admin. The message at start lists what is missing.

To start without a login, set `"webAuth": { "enabled": false }`. The app is then **open to everyone who can reach the address**, and each of them is an admin who can read everything and change the settings. Starting sessions, messages, notifications, the project agent, and everything else that changes something need a login. An older installation that had no login needs this line after an update, or it does not start.

**The first admin** is an id, not a name or an email. For GitHub it is `github:` and the `id` in `https://api.github.com/users/YOUR_LOGIN`. For Discord it is your user ID. Google shows its id nowhere: put `google:unknown` in `adminDiscordIds`, start, and log in once. The login is refused, and the page shows your id, such as `google:1029384756`. Put that one in instead, and restart. This works for every provider.

[Providers](#providers) has the settings for GitHub and Google. For a login with Discord, which needs no bot:

1. Developer Portal → your app → **OAuth2** → add redirect  
   `http://{host}:8787/auth/discord/callback` (use your real `webPublicBaseURL`).
2. Copy the **Client Secret** into `discordClientSecret` (or `DISCORD_CLIENT_SECRET`), and without a bot token also the **Client ID** into `discordClientId`.
3. Set config (or env):

```json
"webPublicBaseURL": "http://100.x.y.z:8787",
"webAuth": {
  "enabled": true,
  "adminDiscordIds": ["YOUR_DISCORD_USER_ID"],
  "memberDiscordIds": [],
  "viewerDiscordIds": [],
  "features": { "githubWrites": false, "merge": false, "startSessions": false }
}
```

| Field / env | Purpose |
|-------------|---------|
| `webAuth.enabled` | On when left out. `false` turns login off |
| `webAuth.sessionSecret` | Optional / reserved (web sessions are opaque server-side IDs, not HMAC cookies) |
| `webAuth.adminDiscordIds` | Actors who may change config / prune worktrees. Namespaced actor ids (`discord:123`, `google:<sub>`, `github:<numeric id>`); a bare snowflake still means Discord. The JSON key keeps its historical name |
| `webAuth.memberDiscordIds` / `viewerDiscordIds` | Optional explicit lists, same namespaced-actor-id form |
| `webAuth.providers.google` / `.github` | `{ clientId, clientSecret }` per provider — see [Providers](#providers) |
| `webAuth.features.*` | `githubWrites`, `merge`, `startSessions`, `prReviews`, `deploy`, `storage`, `projectAgent` (see [what people may change](configuration.md#what-people-may-change-from-the-web); all default false) |
| Project membership | Actors on any project (`allowedUserIds` **or** a `teams.<key>.members` list) get **member** if not in the lists above |
| `GROK_WORK_BOOTSTRAP_ADMIN_DISCORD_ID` | If `adminDiscordIds` is empty, merged on boot as the first admin |

With login on, somebody who is not signed in is sent to `/login`. The app's own files stay public and hold no data. Discord `@Grok` asks for no login and goes by the project's members.

## Providers

`/login` renders **one button per fully configured provider** — a provider missing either half of its credential pair shows no button **and** its `/auth/<provider>` + `/auth/<provider>/callback` routes refuse before any network call. At least one provider must be complete while login is on, or the process refuses to boot; a deployment that logs people in with Google needs no Discord OAuth app.

| Provider | Credentials | Env fallback for the secret | Redirect URI to register | Scopes |
|----------|-------------|-----------------------------|--------------------------|--------|
| Discord | `discordClientId` (decoded from the bot token when empty) + `discordClientSecret` | `DISCORD_CLIENT_SECRET`, `GROK_WORK_DISCORD_CLIENT_SECRET` | `{webPublicBaseURL}/auth/discord/callback` | `identify` |
| Google | `webAuth.providers.google.clientId` + `.clientSecret` | `GOOGLE_CLIENT_SECRET`, `GROK_WORK_GOOGLE_CLIENT_SECRET` | `{webPublicBaseURL}/auth/google/callback` | `openid email profile` |
| GitHub | `webAuth.providers.github.clientId` + `.clientSecret` | `GITHUB_CLIENT_SECRET`, `GROK_WORK_GITHUB_CLIENT_SECRET` | `{webPublicBaseURL}/auth/github/callback` | `read:user` |

Client **ids** are read from config only (they are public and travel in the authorize URL); only the **secret** has an env fallback, and a config value always wins over the environment.

```json
"webAuth": {
  "enabled": true,
  "adminDiscordIds": ["YOUR_DISCORD_USER_ID", "google:1029384756", "github:583231"],
  "providers": {
    "google": { "clientId": "…apps.googleusercontent.com", "clientSecret": "" },
    "github": { "clientId": "Iv1.…", "clientSecret": "" }
  }
}
```

**Actor ids.** A non-Discord login is identified by the provider's **immutable subject**, never by an email or a login handle — both can be changed by their owner and the freed value re-registered by a stranger. Google contributes its OIDC `sub`, GitHub its numeric account `id`, and each provider gets its own namespace (`google:` / `github:`), so the same number arriving from two issuers is two different actors. Discord's actor id stays a **bare** snowflake, unchanged from before. Those namespaced strings are what goes in `adminDiscordIds` / `memberDiscordIds` / `viewerDiscordIds`, `projects.*.allowedUserIds` and `projects.*.teams.*.members`.

A brand-new provider account that is a member of nothing logs in at the provider and is then **denied by name**: the login page reports the exact actor id an admin has to allowlist. That is the intended fail-closed path, not an error.

Finding your ids: `curl -sH "Authorization: Bearer <token>" https://api.github.com/user | jq .id`, or read the actor id straight off the denial message after one attempt.

## Link your logins (`/account`)

By default each login is its own actor, so one person arriving through Discord and Google is two strangers — separate sessions, grants, ownership, spend and run caps. **`/account`** fixes that: any signed-in user can attach another login to the account they are signed in as, and detach it again. There is no capability gate, deliberately — gating it would leave the least-privileged person permanently split in two with no way to ask for a fix.

The account you were signed in as when you linked stays **canonical**; the login you attached becomes an **alias**, and signing in with it afterwards lands you in the canonical account. Existing Discord-only deployments therefore need no migration: the snowflake everyone is already allowlisted under remains the account id.

Two consequences worth knowing before you configure anything:

- **Grants must name the account, never an alias.** An `allowedUserIds`, team-member or `capabilityByUser` entry naming an alias will never match, because a session never carries one. Linking *absorbs* what the alias already had — its web-role entries, project access, team memberships, ownership, watcher and case-role ids are rewritten onto the account — so a login that already had access does not lose it. Absorbing is one-way: **unlinking does not give the grants back**, and the confirm text says so.
- **Unlink is refused if it would lock you out** — you cannot detach the only login that can still be minted for your account (on a Google-only deployment, that is the Google alias of a Discord-canonical account).

Linking a login that is already an alias elsewhere, or that is itself an account with aliases of its own, is refused: that is an account *merge*, which is out of scope. Both link and unlink are audited (`identity.link` / `identity.unlink`), **including refusals** — "someone tried to attach a login to my account" is exactly the report that answers.

## Your name on commits and pull requests

The GitHub `@login` that shows up in public output — the PR footer and `Co-authored-by` trailer on ship prompts, the "On behalf of @…" on web-posted comments, and `@Grok /review`'s `gh pr edit --add-reviewer` — now comes **only** from a GitHub login the person proved by signing in with it at `/account`. No admin asserts it any more.

The trailer address is `<numericID>+<login>@users.noreply.github.com`. GitHub matches on the **numeric id**, so the commit lands on that person's profile and contribution graph, no personal email enters public git history, and a later rename keeps working. Both halves are required: an unlinked (or handle-expired) actor gets **no trailer and no mention at all**, which is deliberate — a trailer that attributes to nobody looks like the feature worked.

The cached login is **re-proved on every GitHub sign-in** and **expires after 30 days**, because signing in with Discord proves nothing about a GitHub name and a renamed-then-squatted handle must not keep being mentioned. `/account` then says **Sign in with GitHub again to confirm the name**, and one GitHub sign-in is enough. This needs no extra OAuth scope — `read:user` already returns the id and login.

> **Removed config key:** `discordUserGitHub` (and its `/config/github-identities` page) is **gone**. A config that still carries it loads fine and prints a startup warning naming the affected ids so you can ask those people to link GitHub themselves; the mappings are ignored. There are no env vars to change — the key never had an env fallback, and the replacement adds none: the GitHub credentials under `webAuth.providers.github` you already need for login are the whole requirement. Until a user links, they simply get no trailer, exactly like an unmapped user before.
