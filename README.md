# grokwork

**Grok Work** — Discord-first Grok workflow, with a full web ship surface.

Tag **@Grok** in Discord; a Go bot on **your machine** runs [Grok Build](https://x.ai) headless against local project code. Your team can investigate bugs and propose fixes without sitting at the desk.

```
Discord  @Grok fix payment timeout
    → bot on your machine
    → grok -p "..." --cwd /path/to/project --yolo
    → reply in a Discord thread (session resumes on follow-up)
```

## Prerequisites

- Go 1.27.5+
- `grok` installed and signed in (`grok login` or `XAI_API_KEY`)
- Optional: `claude` (Claude models), and `agy`, Google's [Antigravity CLI](https://antigravity.google/docs/cli/headless) (Gemini models). See [Gemini models](#gemini-models)
- A Discord server you can add bots to
- This process running while the team uses it
- **Pre-ship review skill:** this repo vendors `.grok/skills/scrutinize/` (full procedure) and `.grok/skills/scrutinize-before-ship/` (gate). Shipping runs also inject a pre-ship scrutinize contract into the agent prompt for **every** mapped project. For non-grokwork projects, either install a host user skill (`~/.grok/skills/scrutinize/`, Claude: `~/.claude/skills/scrutinize/`, Gemini: `~/.agents/skills/scrutinize/`) or copy the vendored skill into that project’s `.grok/skills/`. Extra skill dirs: `~/.grok/config.toml` → `[skills] paths = ["~/team-skills"]`.

## 1. Create the Discord bot

1. Open [Discord Developer Portal](https://discord.com/developers/applications) → **New Application**.
2. **Bot** → **Add Bot** → copy token.
3. Under **Privileged Gateway Intents**, enable **Message Content Intent** (required). Leave Server Members / Presence off unless you change the code.
4. **OAuth2 → URL Generator**: scope `bot`; permissions: View Channel, Send Messages, Manage Messages, **Pin Messages** (brief card), Attach Files, Read Message History, Create Public Threads, Send Messages in Threads. Or use the install URL on the admin Config page (same bit set). Pinning is a separate permission from Manage Messages.
5. Invite / re-authorize the bot so those permissions land on its role (changing the URL alone does not upgrade an already-joined bot).

If you see `websocket: close 4014: Disallowed intent(s)`, the bot is requesting a privileged intent that is still off in the portal — turn **Message Content Intent** on and restart.

## 2. Configure

```bash
git clone https://github.com/acoshift/grokwork.git
cd grokwork
cp config.example.json config.json
# edit token, user IDs, project paths, channel map
```

| Field | Purpose |
|--------|---------|
| `discordToken` | Bot token (or `DISCORD_BOT_TOKEN` env) |
| `discordClientId` | Optional application/client ID for the install URL (decoded from the token when empty) |
| `projects.<name>.allowedUserIds` | Per-project direct members. Namespaced actor ids (`discord:123`, `oidc:alice`); a bare id still means Discord. |
| `projects.<name>.teams` | `{ "<key>": { "label", "members", "capabilities" } }`. Team membership grants **both** project access and the named capability template. Fail-closed when there are no `allowedUserIds` and no team with members. Replaces the removed `allowedRoleIds` / `capabilityByRole`. **Teams are per project and are not shared:** a `support` team on eight projects is eight `members` lists to keep in sync — for one person on many projects, `allowedUserIds` + `capabilityByUser` is less to maintain. |
| `projects.<name>.caseKey` | Override the prefix new case keys take (`WEBAPP` → `WEBAPP-14`). Empty derives it from the project name; a non-ASCII name falls back to `CASE`. Read **only when minting**, so changing it never renames a case already quoted. Editable on project settings → Workflow |
| `projects.<name>.sla` | Per-severity case deadlines: `{ "<severity>": { "firstResponseMinutes", "resolutionMinutes" } }`. Both are tri-state — omit one and that clock simply does not run, so a project with no SLA reads as nothing being late rather than everything. An unknown severity key is a **load error**, not an inert row. Editable on project settings → Workflow |
| `projects` | Name → **absolute** path string, or object `{ "path", "github", "linear", "discordChannelId", "discordGuildId", "repoFetchIntervalMinutes", "preferGrokOrigin", "grokOriginRepo", "caseKey", "sla" }` |
| `channels` | Discord channel ID → project name (**required**; only way to select a project) |
| `agyBin` · `agyExtraArgs` | The Antigravity CLI that runs Gemini models (default `agy` on PATH), and extra flags for it |
| `quickReviewModel` · `quickReviewBackupModels` | The model that takes a quick look at every pull request in projects with `quickReview` on, again on each new commit, and its backups in order. It also helps to say if a person has to read the change. Choose a small, fast, cheap one. Empty turns quick reviews off everywhere: the Tasks and `reviewModel` models are never used for them |
| `projects.<name>.quickReview` · `projects.<name>.sensitivePaths` | `true` has `quickReviewModel` look at every open pull request of the project. The result is shown in Grok Work only and blocks nothing. A change that matches one of the `sensitivePaths` globs (such as `**/payment/**`) always needs a review, and suggests a deep one, which a person starts and which runs on `reviewModel`. See "Does a person have to read it?" below |
| `models` | Names of the models that people can choose. Unset is the list that Grok Work comes with. Web admins add and remove models in Settings → Agent and models, and each new one is tested first. After the first change the whole list is stored here, and an update of Grok Work no longer adds to it |
| `projects.<name>.spendLimit` | `{ "monthlyUsd", "atLimit" }`: what the project's agents may cost in a UTC month, in dollars by `modelRates`. Unset is no limit, and 0 is refused. `atLimit` is `"warn"` (default) or `"stop"`, which refuses new agent work until the limit is raised or the month ends. A bad value is a **load error**. Editable on project settings → General (web admin) |
| `reviewBackupModels` · `askBackupModels` · `summarizeBackupModels` | Models to use, in order, when the one for reviews, questions on a pull request, or session titles is over its plan limit or its provider is down. The Tasks models come after them (with Auto, its standard list). A review or question that fails before the agent has done anything moves on by itself; after that it stays on its model. A model that did not answer is passed over for 10 minutes. A model that a person picked has no backup |
| `yolo` | Auto-approve Grok tools (needed for unattended fix/investigate) |
| `summarizeThreadTitle` | Call Grok once to name the Discord thread before work (default true) |
| `summarizeTimeoutMs` | Timeout for the title summary call (default 45000) |
| `worktreeIsolation` | Per-thread git worktree under the worktree root (default true; non-git projects use main cwd) |
| `worktreeDir` | Root folder for new worktrees (`<root>/<project>/<threadId>`). Empty → `data/worktrees` next to config. Absolute or relative to the config file dir. Editable on the Config page; existing sessions keep their cwd until reset |
| `worktreeIdleTTLDays` | Days of inactivity before pruning idle worktrees (default `30`; `0` disables). Editable on the Config page |
| `projects.*.repoFetchIntervalMinutes` | Idle background `git fetch` interval for the main checkout (default `5`; `0` disables). Editable on the project settings page. New worktrees always fetch with a hardcoded 5s throttle. |
| `projects.*.preferGrokOrigin` | When true, and `grokOriginRepo` is set, fetches that refresh remote-tracking refs read that Grok Origin repo (`origin.cursor.com`, formerly Cursor Origin) before GitHub, and skip GitHub when that succeeds. When false (default), GitHub is fetched first and Grok Origin is used only if that fetch is rate-limited. Ignored when `grokOriginRepo` is empty. Branches land on `origin/*`. Pushes still go to GitHub. Editable on project settings → Integrations. |
| `projects.*.grokOriginRepo` | `owner/repo` on Grok Origin (GitHub `org/app`, Origin `user/app`). Empty means grokwork never reads Grok Origin, including on a GitHub rate limit and when `preferGrokOrigin` is set. SSH or HTTPS still follows the checkout's GitHub `origin` remote. A value that is not `owner/repo` is a config load error. Editable on project settings → Integrations, which shows whether that repo is reachable. |
| `projects.*.directToPrimary` | When true, new sessions use **No-PR / direct-to-primary** ship: worktree per session, bot fast-forwards primary and pushes (default false / PR mode). Editable on project settings. Sticky per thread after first run. |
| `projects.*.repoWorktrees` | For a folder of several repositories that was already on the host: when true, each session gets its own worktree in every repository it changes. Folders made by Grok Work always work so. Editable on project settings. |
| `projects.*.memory` | Notes that agents keep for later sessions on the project, managed at `/projects/{p}/memory`. On by default; `false` hides them from agents and keeps the notes. Editable on project settings. |
| `projects.*.primaryBranch` | Optional short branch name grokwork treats as this project's primary (worktree base, direct ship, `/sync`, commits default, deploy empty allowlist, Actions tip). Empty = `origin/HEAD` + common names. May differ from GitHub's default. Single path component only. Editable on project Workflow settings. |
| `projects.*.cherryPickTargets` | Short branch names the commits UI may update (typically `staging`, `production`). Empty = feature off. The project primary is never a valid target even if listed. Single path component each, at most 8. Editable on project Workflow settings. Default operation is cherry-pick; a content conflict parks a checkout and opens `/projects/{p}/cherrypick/{id}` (Ours/Theirs/edit, Apply, Abort, optional Suggest with Grok — no session). The commit page's **Revert** (and `ops_revert` in Operate sessions) also pushes onto these branches, except with `forcePushTargets`; on the primary it opens a pull request, or pushes when `directToPrimary` is on. A revert that conflicts pushes nothing. |
| `projects.*.forcePushTargets` | When true, the commits UI points **one** SHA at each name in `cherryPickTargets` instead of cherry-picking. A branch that does not exist yet is created with a regular push (first deploy). An existing branch is fast-forwarded when possible; otherwise `--force-with-lease` (never a bare force). Operate sessions use `ops_fast_forward` in this mode, which never takes the lease path. Default false. Same Workflow form as the target list. |
| `resumeActiveRuns` | Persist in-flight runs under `data/runs/` and auto-resume after restart (default `true`). Editable on the Config page |
| `autoFixCI` / `autoFixCIMax` | Auto-queue CI fixes when checks fail (default off; max attempts per PR, default 2) |
| `maxConcurrentRuns` | Host-wide cap on simultaneous agent runs (nil/`0` = unlimited). Editable on the Config page |
| `maxConcurrentRunsUser` | Per-actor cap on simultaneous agent runs (nil/`0` = unlimited). A follow-up queued on a thread the actor is *already* running is not charged against it — the cap counts concurrent runs, not queued work. Editable on the Config page |
| `modelRates` | Model name → `{ inputPerMTok, outputPerMTok, cacheReadPerMTok, cacheWritePerMTok }`, dollars per **million** tokens. Every field is tri-state because **unset ≠ free**: a turn is priced only when its model has a rate for every class it used, and `/spend` reports the rest as `≥ $X` plus an unpriced count rather than a total that is quietly too low. Cache **write** is its own column on purpose — providers charge a premium for it (1.25× on Anthropic) and defaulting it to the input rate is a wrong number wearing a right one's clothes. Editable at `/config/model-rates`, which lists the curated models plus any uncurated name a model setting holds; saving there deletes the rates of every other (removed) model, so its past runs report tokens only |
| `maxConcurrentDeploys` | Host-wide cap on simultaneous deploy runs (default `4`). More than that wait for a free slot. |
| `deployPath` | Folders with programs that deploy steps can use, searched after those in the service's `PATH` (Config → Deploys). For example `["/Users/me/google-cloud-sdk/bin"]`, because the service does not load your shell profile. An environment's own `PATH` variable replaces the whole list. Agents and checks do not use it |
| `deployRunRetention` | Deploy runs kept per service+environment (default `50`). |
| `projects.*.deploy.enabled` | Turn deploys on for a project. Editable on project settings → Deploy |
| `projects.*.deploy.manifestPath` | Override the in-repo manifest path (default `.grokwork/deploy.yaml`) |
| `projects.*.deploy.environments.<env>.requireCapability` | Capability needed to deploy here: `approve`, `adminProject`, `safeOps`, `merge`. Empty = builder-class |
| `projects.*.deploy.environments.<env>.allowedRefs` | Refs deployable to this environment. Empty = the project primary branch only; `*` allows any. **This is what stops a pushed branch rewriting the pipeline and reaching production credentials** |
| `projects.*.deploy.environments.<env>.env` | Environment variables injected into every step (highest precedence). Never rendered back in the UI |
| `projects.*.deploy.environments.<env>.secretKeys` | Which of those keys the log redactor masks. Marked, not inferred from length: `K8S_NAMESPACE` should stay readable in a failed deploy's log, `DB_URL` should not |
| `projects.*.deploy.environments.<env>.stepTimeoutMaxMs` | Lower the per-step ceiling for this environment (hard max 1h) |
| `boardStaleDays` | Days without session activity before `/board` lists a thread as **stale** (default `3`). Editable on the Config page |
| `boardDigestChannel` | Optional Discord channel ID for a nightly team board post (empty = disabled). Editable on the Config page |
| `api.enabled` | Machine JSON API (`/api/v1`). Default off. See `docs/api-v1.md` |
| `userMCP.enabled` | External-agent MCP (`POST /mcp/user`) as a signed-in web user. Default off. Requires `webAuth`. See `docs/user-mcp.md` |
| `userAPI.enabled` | Signed-in JSON API (`/api/user/v1`) for the iOS app (deprecated) and other clients. Default off. Requires `webAuth`. Independent of `userMCP`. See `docs/user-api.md` |
| `apns` | Token-auth Apple push for the iOS app (deprecated): inbox alerts and Live Activities. Default off. Needs a paid Apple Developer account. Operator holds the `.p8` at `apns.keyFile`. |
| `webPush` | Notifications in the browser and in the Home Screen app. On by default with `webAuth`; `false` turns them off. Needs a `webPublicBaseURL` that starts with `https` |
| `grokBuildHook` | Message a Grok Build agent each time a session it follows goes idle with the Cursor API key that each person saves at `/account`. On by default; `enabled: false` turns it off. Requires `userMCP`. See `docs/user-mcp.md` |
| `sessionWebhook` | Let people have grokwork POST to their own URL each time a session goes idle or something happens to its pull requests (`enabled`, and `allowedHosts`, the only hosts it sends to). Default off. Requires `userMCP`. See `docs/user-mcp.md` |
| `httpListen` | Private-network web UI bind address (default `:8787`; override with `GROK_WORK_HTTP_LISTEN`) |
| `webPublicBaseURL` | Absolute origin for OAuth redirect URIs (e.g. `http://100.x.y.z:8787`). Required when `webAuth.enabled` |
| `discordClientSecret` | Discord OAuth2 client secret for web login (or env `DISCORD_CLIENT_SECRET` / `GROK_WORK_DISCORD_CLIENT_SECRET`) |
| `webAuth` | Optional OAuth login for the web UI — Discord, Google and/or GitHub (see below). Default / omitted = open LAN mode (no login) |
| `webAuth.providers.google` | `{ clientId, clientSecret }` for Google login; secret may instead come from env `GOOGLE_CLIENT_SECRET` / `GROK_WORK_GOOGLE_CLIENT_SECRET` |
| `webAuth.providers.github` | `{ clientId, clientSecret }` for GitHub login; secret may instead come from env `GITHUB_CLIENT_SECRET` / `GROK_WORK_GITHUB_CLIENT_SECRET` |
| `discordGuildId` | Optional default Discord server id for deep links when a project omits its own |
| `projects.<name>.discordGuildId` | Per-project Discord server id (multi-guild); used for “Open in Discord” / web thread URLs |
| `projects.*.github.repos` | Optional multi-repo catalog (`owner`/`repo`) for Issues UI; omit to discover from the git remotes of the project folder, or of the repositories directly inside it |
| `projects.*.linear` | Optional Linear ticket binding (`enabled`, `apiKey`, `teamKey`). Key may also be `LINEAR_API_KEY_<PROJECT>` |
| `projects.*.discordChannelId` | Preferred Discord channel for web-started threads; must be mapped to this project in `channels` |

`config.json` is gitignored. Never commit tokens, user IDs, client secrets, or private project paths.

### Web UI (private network / Tailscale)

While the process runs it also serves an admin UI, a single-page app over the JSON API. The shell is project-first and its mode is derived from the URL alone. Global nav: **Projects · Ship · Cases · Reviews · Deploys · Sessions · Worktrees · Spend · Inbox · Config**; inside `/projects/{name}` it becomes that project's workspace (**Overview · Start task · Ship · Cases · Reviews · Issues · Linear · Commits · Deploys · Sessions · Worktrees · Spend · Settings**). A search box sits above both.

| Path | View |
|------|------|
| `/` | Dashboard — live active runs / session counts (SSE refresh) |
| `/ship` | Ship board — all bot-tracked PRs per project, CI/review status, copyable lead digest |
| `/sessions` | Work units (history + session store); open a thread for status, PR links, continue/cancel when gated |
| `/sessions/{id}` · `/sessions/{id}/diff` | Session detail and worktree unified diff |
| `/search?q=` | One box over cases, sessions, tracked PRs/issues and recent commits; an exact case key (`WEBAPP-14`) jumps straight to the case |
| `/worktrees` | List per-thread git worktrees; prune one or all past idle TTL |
| `/deploys` | Cross-project deploy board — one row per project × service × environment: what is live, how old, and what has happened since. A pure read of the run store (no manifest is opened), bounded to the most recently touched runs and it says so when the scan clipped |
| `/spend` · `/projects/{project}/spend` | What the agent runs cost, by project, actor and session. Tokens always; dollars only for models `modelRates` fully covers, otherwise `≥ $X` plus the unpriced models named |
| `/config` | Create projects from a Git URL or empty, add folders of the host, remove projects, channel→project map, allowed users and teams, Linear/GitHub project fields, worktree idle TTL, concurrency caps, team board digest, CI auto-fix, completion risk globs |
| `/audit` · `/audit/{id}` | Audit log (admin) — who did what, newest first, with refusals. Filter by person, project, kind of action, result, and dates. Read-only |
| `/config?pane=prices` | Per-model token prices behind `/spend` (admin) |
| `/login` | OAuth login — one button per **configured** provider (only when `webAuth.enabled`) |
| `/projects/{project}/agent` | Your private chat with the project's agent, and the sessions it started (when `webAuth.features.projectAgent` is on) |
| `/projects/{project}/issues` | Issue list with multi-repo picker |
| `/projects/{project}/folder` | Project files: the files of the project folder that are in no repository, with their history. Admins upload, delete, and restore |
| `/projects/{project}/linear` | Linear issues (when Linear enabled on the project) |
| `/prs/{owner}/{repo}/{n}` | PR detail (ship board links here); address CI / address review / review-in-new-session when `startSessions` is on |
| `/prs/.../diff` | Unified diff browser for a PR |

**Web writes (optional, require `webAuth.enabled`):**

| Feature flag | Effect |
|--------------|--------|
| `webAuth.features.githubWrites` | Members can comment / close issues & PRs, and submit a **real GitHub review** (`gh pr review --approve\|--request-changes\|--comment`) from the PR page. Closing a pull request and the GitHub review additionally need the per-project `githubWrites` capability, checked in the handler and not merely hidden in the rail. The GitHub review is the only one of grokwork's three "review" actions branch protection counts, and it files under the host `gh` account |
| `webAuth.features.merge` | Members can merge where their role on the project has `githubWrites` or `merge`, so not as an **operator** or **investigator** (default `webMergeMethod`: `squash`). Never passes `--admin` |
| `webAuth.features.startSessions` | Members can **Fix** from a GitHub/Linear issue, **Address CI / Address review** from a PR, and **Review** a PR or commit (a PR review posts one PR comment; a commit review files issues) |
| `webAuth.features.projectAgent` | Each person gets one private chat per project with an agent that starts and continues sessions and works with PRs, issues, and deploys **as that person**. Every call is checked against their role, the flags above, and their project capabilities, and there is no confirm step: merging needs the `merge` capability, closing and commenting need `githubWrites`. When a session it started or continued finishes or fails, the agent takes a turn by itself to report the result; that turn can read but not change anything, and it uses tokens like any other. With `userMCP` on, an external agent can hand it a plan through `project_agent_send`. Needs `agentMCP` on. For someone who does not code, use the **operator** role: they ask how the product works and get an answer in plain words from the code, and the chat can only read and open cases ([more](docs/design-project-agent-questions.md)). Every chat runs on `projectAgentModel` (set at `/config?pane=models`); empty follows `model`, and with both empty it is Claude. A change reaches existing chats on their next message. They keep their memory, except that a move between Claude and Grok carries over only the recent messages. **On Grok the chat also reaches every MCP server the host's Grok login has** (mail, drives, …), because Grok cannot be limited to one server, so the operator role cannot use the chat then |
| `projects.<name>.secrets` | Values that the project's tests need, such as `TEST_DB_URL`, set on the project's **Secrets** page by a web admin. Sessions that change code and the project's checks get them as environment variables. Questions, investigations, reviews, and pull requests from forks do not, and neither do deploys, which have their own. They are hidden in replies, logs, and history, and nobody can read them again. An agent that can use one can read it, so **use test accounts and test databases only** ([more](docs/design-project-secrets.md)) |
| `projectAgentCompactTokens` | The size in tokens, from 100000, at which a short summary replaces the older messages of a project agent's chat. The agent reads the whole chat again for every message, so a long one uses more of the plan, and after a summary it can forget details. `0` leaves it to Claude Code, which waits until the chat is almost full. The chat shows a line where it happened. Chats on Claude only. |

Bind for Tailscale or LAN with `"httpListen": "0.0.0.0:8787"` (or a Tailscale IP).

#### Building the web app

The web UI at `/` is a SvelteKit single-page app in `webapp/`. It looks like a Mac app on a desktop, an iPad app on a tablet, and an iOS app on a phone. The binary holds the built app, so nothing that changes on disk later reaches a running server. One command builds both in the right order:

```bash
./build.sh                       # writes ./grokwork
./build.sh -o /path/to/grokwork  # or somewhere else
```

**`go build` alone takes the web app that is in `internal/web/app/dist`, however old it is.** In a fresh checkout there is none, and every page says the app was not built. Discord, the APIs, and MCP are not affected. To work on it, run the server on `:8787` and `bun run dev` in `webapp/`.

Addresses from the server-rendered UI that was here before redirect to the matching page in the app (`webAppMoved` in `internal/web/web_app.go`).

#### Web auth (optional OAuth: Discord / Google / GitHub)

By default the UI stays **open on the private network** (no login) so existing configs keep working. To require Discord login:

1. Developer Portal → your app → **OAuth2** → add redirect  
   `http://{host}:8787/auth/discord/callback` (use your real `webPublicBaseURL`).
2. Copy the **Client Secret** into `discordClientSecret` (or `DISCORD_CLIENT_SECRET`).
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
| `webAuth.enabled` | Turn on OAuth gates |
| `webAuth.sessionSecret` | Optional / reserved (web sessions are opaque server-side IDs, not HMAC cookies) |
| `webAuth.adminDiscordIds` | Actors who may change config / prune worktrees. Namespaced actor ids (`discord:123`, `google:<sub>`, `github:<numeric id>`); a bare snowflake still means Discord. The JSON key keeps its historical name |
| `webAuth.memberDiscordIds` / `viewerDiscordIds` | Optional explicit lists, same namespaced-actor-id form |
| `webAuth.providers.google` / `.github` | `{ clientId, clientSecret }` per provider — see **Login providers** below |
| `webAuth.features.*` | `githubWrites`, `merge`, `startSessions`, `projectAgent` (see table above; all default false) |
| Project membership | Actors on any project (`allowedUserIds` **or** a `teams.<key>.members` list) get **member** if not in the lists above |
| `GROK_WORK_BOOTSTRAP_ADMIN_DISCORD_ID` | If `adminDiscordIds` is empty, merged on boot as the first admin |

When enabled: unauthenticated page GETs redirect to `/login`; config and worktree **POST**s require an **admin** session + CSRF. Static assets stay public. Discord `@Grok` is unchanged (still uses the bot allowlist).

#### Login providers

`/login` renders **one button per fully configured provider** — a provider missing either half of its credential pair shows no button **and** its `/auth/<provider>` + `/auth/<provider>/callback` routes refuse before any network call. At least one provider must be complete when `webAuth.enabled`, or the process refuses to boot; a deployment that logs people in with Google needs no Discord OAuth app.

| Provider | Credentials | Env fallback for the secret | Redirect URI to register | Scopes |
|----------|-------------|-----------------------------|--------------------------|--------|
| Discord | `discordClientId` (or decoded from the bot token) + `discordClientSecret` | `DISCORD_CLIENT_SECRET`, `GROK_WORK_DISCORD_CLIENT_SECRET` | `{webPublicBaseURL}/auth/discord/callback` | `identify` |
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

### Linking your logins (`/account`)

By default each login is its own actor, so one person arriving through Discord and Google is two strangers — separate sessions, grants, ownership, spend and run caps. **`/account`** fixes that: any signed-in user can attach another login to the account they are signed in as, and detach it again. There is no capability gate, deliberately — gating it would leave the least-privileged person permanently split in two with no way to ask for a fix.

The account you were signed in as when you linked stays **canonical**; the login you attached becomes an **alias**, and signing in with it afterwards lands you in the canonical account. Existing Discord-only deployments therefore need no migration: the snowflake everyone is already allowlisted under remains the account id.

Two consequences worth knowing before you configure anything:

- **Grants must name the account, never an alias.** An `allowedUserIds`, team-member or `capabilityByUser` entry naming an alias will never match, because a session never carries one. Linking *absorbs* what the alias already had — its web-role entries, project access, team memberships, ownership, watcher and case-role ids are rewritten onto the account — so a login that already had access does not lose it. Absorbing is one-way: **unlinking does not give the grants back**, and the confirm text says so.
- **Unlink is refused if it would lock you out** — you cannot detach the only login that can still be minted for your account (on a Google-only deployment, that is the Google alias of a Discord-canonical account).

Linking a login that is already an alias elsewhere, or that is itself an account with aliases of its own, is refused: that is an account *merge*, which is out of scope. Both link and unlink are audited (`identity.link` / `identity.unlink`), **including refusals** — "someone tried to attach a login to my account" is exactly the report that answers.

### Git attribution comes from a linked GitHub login

The GitHub `@login` that shows up in public output — the PR footer and `Co-authored-by` trailer on ship prompts, the "On behalf of @…" on web-posted comments, and `@Grok /review`'s `gh pr edit --add-reviewer` — now comes **only** from a GitHub login the person proved by signing in with it at `/account`. No admin asserts it any more.

The trailer address is `<numericID>+<login>@users.noreply.github.com`. GitHub matches on the **numeric id**, so the commit lands on that person's profile and contribution graph, no personal email enters public git history, and a later rename keeps working. Both halves are required: an unlinked (or handle-expired) actor gets **no trailer and no mention at all**, which is deliberate — a trailer that attributes to nobody looks like the feature worked.

The cached login is **re-proved on every GitHub sign-in** and **expires after 30 days**, because signing in with Discord proves nothing about a GitHub name and a renamed-then-squatted handle must not keep being mentioned. `/account` marks such a row `handle unverified`; recovery is one GitHub sign-in. This needs no extra OAuth scope — `read:user` already returns the id and login.

> **Removed config key:** `discordUserGitHub` (and its `/config/github-identities` page) is **gone**. A config that still carries it loads fine and prints a startup warning naming the affected ids so you can ask those people to link GitHub themselves; the mappings are ignored. There are no env vars to change — the key never had an env fallback, and the replacement adds none: the GitHub credentials under `webAuth.providers.github` you already need for login are the whole requirement. Until a user links, they simply get no trailer, exactly like an unmapped user before.

## 3. Run

```bash
./build.sh
./grokwork
```

### Docker

```bash
docker build -t grokwork .
```

The image is a distroless binary of `grokwork` (Discord bot **and** web UI). It does **not** include `grok`, `git`, or `gh` — mount those (and auth, config, project trees) at runtime:

```bash
docker run --rm \
  -v "$PWD/config.json:/config/config.json:ro" \
  -v "$HOME/.grok:/home/nonroot/.grok" \
  -v /path/to/your/code:/path/to/your/code \
  -v "$(which grok):/usr/local/bin/grok:ro" \
  -e GROK_WORK_CONFIG=/config/config.json \
  -e HOME=/home/nonroot \
  -p 8787:8787 \
  grokwork
```

Project paths in `config.json` must match paths **inside** the container. Set `"grokBin": "/usr/local/bin/grok"` if needed. For day-to-day use on a laptop, the host binary (or launchd) is simpler than Docker.

### Smoke test

In a channel listed under `channels` in config:

```
@Grok /help
@Grok /projects
@Grok summarize the repo layout in 5 bullets
```

Real task (uses that channel’s project only):

```
@Grok investigate the flaky test; don't change code yet
```

Continue in the **same thread**:

```
@Grok ok, now propose a minimal fix
```

## Team usage

Project is chosen **only** from `channels` config (parent channel when inside a thread). Users cannot switch projects in chat.

| Message | Effect |
|---------|--------|
| `@Grok <task>` | Run against this channel’s project |
| `@Grok <follow-up>` in thread | Resume session (same project) |
| `@Grok <follow-up>` while busy | Queue the follow-up (up to 5); runs after the current task |
| `@Grok /help` | Command help |
| `@Grok /projects` | Show this channel’s mapped project |
| `@Grok /status` | Show owner, project, session, lifecycle label, worktree branch, PR, and queue depth |
| `@Grok /brief` | Pin/update the continuity card (goal, label, done/left, branch, PR, key files) |
| `@Grok /brief goal <text>` | Set the sticky goal, then refresh the brief card |
| `@Grok /label` | Show lifecycle label; `/label <state>` sets manual; `/label auto` re-enables auto |
| `@Grok /board [running\|queued\|waiting\|stale\|label\|all]` | Team activity board for this channel’s project (running, queued, waiting on human, stale) |
| `@Grok /link #N` · `/link ENG-123` | Bind GitHub/Linear tickets (Linear only when enabled for the project); `/link fix …` stores **Fixes**; `/unlink`; `/link clear` |
| `@Grok /claim` | Take ownership of this thread |
| `@Grok /hand-off @user` | Transfer ownership and post a short hand-off card |
| `@Grok /reset` | Drop session + remove this thread’s git worktree (owner, co-owner, or project admin) |
| `@Grok /cancel` · `/stop` | Stop the in-progress run (owner, co-owner, or project admin; queued follow-ups still run) |
| `@Grok /fix-ci` | Fetch failing CI checks for this thread’s PR(s) and queue a minimal fix |
| `@Grok <task>` + attachments | Download files for Grok to read (logs, screenshots, patches) |
| Reply to a message with `@Grok <task>` | Include the referenced message text + attachments (e.g. image, then ask Grok) |

**Run action bar:** buttons on the live status / done message and on `/status` — **Cancel · Continue** (modal) · **Reset** (confirm) · **History** (admin UI path). Same ownership rules as the text commands.

**Thread ownership:** the first `@Grok` author on a thread becomes **owner** (stored on the session). Anyone on the allowlist may still queue tasks (soft open). `@Grok /cancel` and `@Grok /reset` require the owner, a co-owner, or a project admin (a member of a team whose capability template grants `adminProject`). Discord channel permissions no longer grant anything — authorization is per project, not per guild. `@Grok /claim` takes primary ownership (previous owner stays as co-owner). `@Grok /hand-off @user` transfers ownership and posts a short card (goal, status, PR, queue). Unowned legacy sessions stay open for cancel/reset until someone claims or the next task sets an owner.

**Audit:** both surfaces write the same JSONL records under `data/audit/<date>.jsonl`. The web UI logs its mutations; the Discord command surface logs every mutating command **and every refusal**, since a refused `/reset` is exactly what an operator goes looking for. `detail.source` names which surface produced a row, and run dispatches record which affordance started them (a thread task, a completion-card button, `/fix-ci`, `/address`, a decision card) — the action name alone cannot tell them apart. Two things never reach the log on the Discord side: message content and prompts (a task or a customer update can carry customer data — free-text arguments like a checkpoint label are dropped, not trimmed), and local filesystem paths, which are stripped centrally because most strings that land there are git/gh stderr nobody controls.

Web admins read it at `/audit` (**More → Audit log** on a phone, the sidebar elsewhere). The filters are in the address, so a link shows the same rows. One request reads at most about 8 MB of the log; when a search stops there, the page says how far back it looked and offers to go on. Damaged lines are skipped and counted. Local paths are removed again on reading, because old rows can be from before that rule. Nothing on the page changes the log, and no MCP tool, project agent, or read-only token reads it.

**Continuity brief:** each thread keeps **one editable (and preferably pinned) brief card** with sticky goal, recent done turns, what’s left (queue/CI/PR), branch, PR links, key changed files, and open questions scraped from the last assistant reply. It refreshes after each non-cancelled run, on `@Grok /hand-off`, and on `@Grok /brief`. Goal defaults to the first task prompt; override with `@Grok /brief goal <text>`. Pinning needs **Pin Messages** for the bot (card still updates without pin). Manage Messages alone is not enough — Discord split pin into its own permission.

**Lifecycle labels:** each thread has a label `open → in_progress → blocked → needs_review → done | abandoned` (empty = open). Auto: first task → `in_progress`; ready (non-draft) open PR → `needs_review`. Draft-only PRs stay `in_progress`. Merged/closed PRs do **not** auto-set `done`/`abandoned` — mark those yourself with `@Grok /label done` (or the session rail), or `@Grok /close` for cases. `@Grok /label blocked` (etc.) sets a **manual** label and pauses auto until `@Grok /label auto`. Shown on `/status`, brief, and hand-off.

**Team activity board:** `@Grok /board` lists non-terminal threads for **this channel’s mapped project**, grouped by **activity**: **running** (active Grok job), **queued** (follow-ups waiting), **waiting on human** (blocked / needs review / changes requested / CI failing), **stale** (no session activity for `boardStaleDays`, default 3), and **active** (everything else). Filter with `/board waiting`, `/board stale`, lifecycle label (`/board needs_review`), or `/board all` (includes done/abandoned). Optional nightly digest posts an all-projects card to `boardDigestChannel` (Config page or `config.json`).

**Issue / ticket binding:** tasks that mention `#42`, `owner/repo#42`, a GitHub issue URL, or (when Linear is enabled for the project) identifiers like `ENG-123` are bound on the session (max 5). Close-intent wording (`fix` / `closes` / `resolve` near the ref) stores **Fixes**; otherwise **Refs**. `@Grok /link #42` or `/link ENG-123` (or `/link fix …`, full issue URL) binds manually; `/unlink …` and `/link clear` remove. Bound tickets appear on `/status`, brief, and hand-off; Discord thread titles get a `#N` / identifier prefix when retitled; the Grok remote-work prompt requires PR body lines (`Fixes #N` / `Refs #N` or Linear identifiers). PR titles and the first line of commits never have a GitHub number, because GitHub shows the PR's own; Linear and ClickUp ids do go in the title, since those tools look for them there. Binding is one-way into the session (no push of state back to GitHub/Linear except via normal PR body conventions / Linear’s own GitHub integration).

While a task is running, the bot updates the status message every few seconds with elapsed time, **phase chips** (ship: `read → edit → test → PR`/`ship`; investigate: `read → dig → report`; explain: `draft`; bold = current, ✓ = seen), and a short thought/tool activity snippet. Tool activity is read live from the Grok session’s `updates.jsonl` (streaming-json only emits thought/text/end). Assistant text streams into the thread via Grok’s `streaming-json` output: a live message shows the **latest** text (tail window), Discord edits run asynchronously so they never block reading Grok’s stdout, and when a reply outgrows one Discord message the bot seals that message and continues in a new one (finish does not re-post sealed chunks). Typing is pulsed while streaming. Use `/cancel` (or `/stop`) in that thread to kill the Grok process (the live stream is finalized without a stuck “streaming…” footer). Follow-ups sent while a run is active are queued in order (max 5) and start automatically when the current run finishes; the bot replies with `Queued (#N)`.

**Does a person have to read it?** A quick review also gives each pull request one of three answers, with the reasons: **Can merge without review**, **Take a quick look**, or **Needs a review**. Fixed rules come first, and the model can only make the answer stricter.

- *Needs a review*: it touches sign-in, permissions, secrets, money, the database, or how the project is checked and deployed; it is under a sensitive path; it removes or skips tests; it has more than 600 changed lines; it comes from a fork; its checks failed; a reviewer asked for changes; or the model found something serious.
- *Take a quick look*: more than 200 changed lines; the changed lines deal with money, access, or deleting data; mock or temporary code outside the tests; files that the model did not read in full; what the project depends on; instructions for agents; a base branch that is not the main one; or no test ran for the changed code.
- *Can merge without review*: none of these. For that, a check that runs tests for every changed code file must have passed. Grok Work finds those checks in `.github/workflows` and `.grokwork/checks.yaml` of the base branch: a check that only builds does not count, and neither does one with `go test -run`, a test step with its own `if:`, or a reusable workflow.

It is advice. Nothing merges by itself, and the rules of GitHub still apply.

**Search:** the sidebar box and `/search?q=` answer over cases (key, customer ref, title), sessions (goal, label, thread id), tracked pull requests and issues, and recent commits, grouped by kind. Results only ever include projects the signed-in viewer can open, and an exact case key resolves straight to that case exactly as `/c/<key>` does — a key in a project you cannot open answers identically to one that does not exist. Work per query is bounded and printed at the foot of the page: each kind returns at most 20 matches, and commits are read as the newest 300 on the primary ref of **one** project (pick it in the Project dropdown; an unscoped search reads no git log at all).

**Spend:** every finished turn records the agent, the model it ran on, and its token usage, and `/spend` (plus `/projects/<name>/spend`) folds those into a report by project, actor and session. Tokens and dollars are separate answers on purpose: a turn always contributes its tokens, but contributes dollars only when `modelRates` covers **every** class it used, so a half-filled rate table yields `≥ $X`, a count of unpriced turns, and the offending model names — never a total that is quietly too low. Visibility is applied per turn, so the actor and session tables cannot carry a hidden project's burn rate. The session page carries the same figure for one thread.

**Spending limits:** a web admin can give a project a limit for each month, in the project's settings under General. The web admins and the project's admins get a notice in their inbox (and push) at 80% and at 100%, once each, and the project's Discord channel gets it too. With **Stop new work**, everything that would call a model in the project is refused at the limit: sessions, follow-ups, reviews, titles, schedules, automatic fixes, and the project agent. Work that waits in the queue, or that a restart cut off, is refused when its turn comes. A run that is going on is never stopped, so the month can end a little over the limit. Merging, shipping finished work, checks, and deploys need no model and go on. Raising the limit works at once. Runs whose cost is not known do not count, and do not stop a project: the page and the notices then say that the figure is a minimum. So set prices for the models you use.

**Case SLA:** with `projects.<name>.sla` set, the case board and case pages badge a first-response or resolution deadline that has passed, and `?sla=breached` filters to them. Nothing is stored but timestamps — breach is computed at render time, because a stored flag is wrong the moment a deadline passes with no writer running (the live-region fingerprint folds the flag in, so a clock crossing refreshes the badge without anyone navigating). A round is one open period: reopening a case restarts its response clocks, because a customer who came back is waiting again. Phase `answered` freezes the resolution clock only while the case sits there — the wait is the customer's — and the first-response clock is unaffected, since reaching `answered` *is* a response. A case filed before the stamps existed never breaches.

**Deploys:** `/deploys` is the cross-project board — one row per project × service × environment, with what is live, its age, and whether a newer run failed or is still going. It reads only the run store, so it costs the same for forty services as for one, and it says out loud when the scan clipped rather than reporting a long-quiet lane as "never deployed". `/projects/<name>/deploys` shows the pipeline the repo declares in `.grokwork/deploy.yaml`, read from the deployed commit rather than the working tree, as a services × environments board. With deploys enabled and the `deploy` feature flag on, each cell gets a Deploy button behind a confirm modal naming service, environment and short SHA; protected environments read as dangerous and need the capability their config demands. A run gets its own page with per-step status and a live log tail, a Cancel button while it runs, and Redeploy once it is terminal — replaying that run's frozen steps at its own commit, which is the phase-1 rollback. **Deploy several** sends out up to all services of an environment at one commit, with one notice at the end. Every run has `kubectl` and `gcloud` settings of its own, which start empty, so two deploys cannot switch each other's cluster. A pipeline that uses them has to sign in and select its cluster in its own steps, for example with a service account key in a secret variable of the environment: `printf '%s' "$GCP_KEY" > "$CLOUDSDK_CONFIG/key.json" && gcloud auth activate-service-account --key-file "$CLOUDSDK_CONFIG/key.json"`. Runs queue per service+environment rather than being refused, and are never auto-resumed after a restart (shell steps are not idempotent): an interrupted run is marked as such and recovery is an explicit Redeploy. Note the deploy feature flag is fail-closed with web auth off, like every other write feature — a production deploy needs a signed-in identity for the audit trail and the capability check. See `docs/design-deploy-pipeline.md`.

**Worktrees:** when `worktreeIsolation` is on (default) and the project is a git repo, each Discord thread gets its own worktree at `<worktreeDir>/<project>/<threadId>` (default `data/worktrees/…` next to config; override with global `worktreeDir`) on branch `grokwork/<threadId>` (legacy `grok/discord/<threadId>` branches remain managed). New worktrees always run a short-throttle `git fetch --all --prune` (hardcoded 5s) on the main checkout and branch from `origin/*` when present (else local `HEAD`). Separately, an idle background loop keeps remotes fresh for the Commits UI using per-project `repoFetchIntervalMinutes` (default 5; `0` off). When `grokOriginRepo` is set, a GitHub rate limit on those fetches falls back to that Grok Origin repo, and `preferGrokOrigin` reads it first; with no repo configured those fetches stay on GitHub. Grok runs with `--cwd` set to that worktree so concurrent threads do not share a working tree. `/reset` removes the worktree and deletes the branch. If the branch’s PR is already **merged** or **closed**, the next task (and the PR poller) automatically removes the worktree/branch but **keeps the session entry** so PR links and the closed state stay visible on the sessions list and detail. A follow-up task starts a fresh worktree the same way. Idle worktrees are also pruned after **`worktreeIdleTTLDays`** days without activity (default 30; session `updatedAt`, or directory mtime for orphans). Set to `0` to disable. A background sweep runs daily and skips threads that are currently running or queued. Set `"worktreeIsolation": false` to always use the main project path.

**Projects with several repositories:** an admin creates a project from a Git URL or empty, and adds repositories later in its settings (Repository). Grok Work clones them with the host's own Git login into `data/repos/<project>/`. With two or more, a session starts in its own folder, `data/session-repos/<project>/<session>/`, and the agent calls the `repo_open` tool for each repository it changes, in any turn. Each one gets a worktree on the session's branch and its own pull request. A worktree with work that is in no pull request is not cleaned up by itself. Files in the project folder that are in no repository, such as a design spec, are shared: agents read them, and runs that can ship change them in place. Every change is in the history at `/projects/{project}/folder`, except files over 20 MB. Members of the project can read them, so keep no secrets there. A folder that was already on the host works as before until an admin turns on "Give sessions their own worktrees" in its settings (`projects.*.repoWorktrees`). See `docs/design-project-repos.md`.

**Pull requests (default):** Discord runs are remote, so Grok is instructed to never leave changes as local-only commits. When it makes code changes it should commit on the thread branch (or a feature branch), `git push`, and open/update a PR with `gh pr create`, then include the PR URL in the reply. Requires `gh` auth on the host (`gh auth login` or `GH_TOKEN`) and push access to the project remotes.

**Direct to primary (No-PR mode):** per-project opt-in (`directToPrimary` on project settings). New threads stamp sticky direct ship mode. Grok still works on a managed worktree branch; after a successful run (exit 0, not cancelled, not max-turns, clean tracked tree) the bot fast-forwards the project primary via `git push origin <sessionSHA>:refs/heads/<primary>` (never force) and does **not** open a PR. If primary has moved (another session or a human push), the bot merges `origin/<primary>` into the session branch and retries once; a merge conflict is aborted so the worktree stays clean — continue in the session to resolve, or `@Grok /sync` then re-run. Session entry is kept for follow-ups; the worktree is removed when the queue is empty. There is no CI watcher on primary after a direct ship (v1). Requires push access to the primary branch for the bot host identity.

**PR status cards:** after a run, the bot resolves **all** PR URLs in the reply plus the worktree-branch PR (`gh pr list --head`), stores them on the session (multi-PR / multi-repo supported), and keeps **one editable status message per PR** (state, checks, review, link). Open PRs are polled about every 90s. On transitions (approved, changes requested, CI green, merged/closed) the poller posts a short **PR event** line in the thread. Worktree cleanup runs only when **all** tracked PRs are merged or closed (and the thread is idle); the session entry is kept so PR links and final state remain on the sessions UI. `@Grok /status` lists every tracked PR.

**Schedules:** on a project's Schedules page (web), a member who may ship can have a task run every hour, day, week, or month: a dependency update, a security review, a report. Each run is a new session with the access of the person who saved the schedule. A run that was missed while the bot was down starts once, as soon as it is back. A schedule can have a monthly spending limit of its own, which uses the prices in Settings. A project at its own limit skips the run.

**Checks on this server** (on trial): grokwork can run a project's checks for each new commit of a pull request, in place of a CI runner. Everything is in the project's settings, under Checks: turn it on, see what each repository checks, and press **Write it** to have an agent port the existing workflows to `.grokwork/checks.yaml` as a pull request:

```yaml
version: 1
checks:
  api:
    dir: api                      # where it runs; the top of the repository when left out
    paths: [api/**, proto/**]     # run only when one of these changed; always when left out
    timeout: 10m                  # 20m when left out, 1h at most
    run: |
      go vet ./...
      go build ./...
  web:
    dir: web
    paths: [web/**]
    run: |
      bun install --frozen-lockfile
      bun run build
```

Each check runs in a fresh checkout, stops at the first command that fails, and leaves nothing behind. The checkout has the change **merged into the latest base branch**, because two changes can each be right alone and break that branch together. When the two conflict, the branch is checked alone, and the page says so. `GW_SHA` is the commit of the branch, and not of that merge. Submodules are not fetched. Checks run at the same time, so one cannot use the files of another. They get `CI=true`, `GW_SHA`, `GW_BRANCH`, `GW_BASE`, `GW_PR`, and `GW_CPUS`, and no token. The limits for the whole machine (checks at once, cores, cache size, free disk space, and Pause) are in Settings, under CI and safety. A pull request from a fork never runs.

Results show only in grokwork and block nothing until you turn on **Report results to GitHub** in the same place. Then each check is a commit status called `grokwork/<check>`, and `grokwork` sums them up. Ready to merge and the merge queue wait for them, and a fix for failing checks gets their logs. When the base branch moved since the checks ran, the merge queue runs them again before it merges, without a push. To block merging on GitHub too, require the status `grokwork` in the branch's protection rules, and not the single checks, whose names can change. The bot's `gh` login needs to be able to push to the repository. A check that somebody stopped stays pending until the checks run again. A branch from before the checks file gets that of its base branch. A change that deletes the file fails. A pull request can still change the file: `grokwork` and the pull request's page say so, so read that change before you trust the result. With `grokwork` required, a pull request from a fork cannot merge until somebody pushes its commits to a branch of the repository.
 **Everyone who can push to the repository can run code on the server with the bot's user**, as on a self-hosted runner.

**Notifications on your phone or computer:** each notice in your inbox can also come as a notification. Turn it on under **Account**, once on each device; **Send a test** shows whether it works. On an iPhone or iPad, first open Grok Work in Safari, tap Share, then **Add to Home Screen**, and open it from there (iOS 16.4 or later). It needs web login and an address that starts with `https`. Signing out on a device turns it off there. The server sends to Apple, Google, Mozilla, or Microsoft, whichever the browser uses, and they cannot read the text.

**Ready to merge notices:** when a pull request only needs a person to merge it, the people who worked on it get one notice per commit, in the inbox. To hear of every pull request in a project, open its Ship page and choose **Tell me when any pull request is ready** under the bell. This changes only your own notices. You are told of what becomes ready from then on, not of what is ready already. It needs web login.

**Your own logo on the results:** GitHub shows the name and logo of the app that sends a result, and those of the `gh` login otherwise. In Config, under CI and safety, **Set up…** opens GitHub's form for a new GitHub App with the right settings filled in: no webhook, and one repository permission, Commit statuses: Read and write. Enter its App ID and private key, then install it on the repositories. **Check** says where it is installed. A project can use an app of its own (its settings, under Checks), for another logo or when its repository belongs to another GitHub account, or no app at all. Where the app cannot send a result, the `gh` login does, and the settings say why. A new app starts with new results, and a branch protection rule that requires `grokwork` from one app has to name the new one.

**Checks of a session:** Run checks on the session's page (or `@Grok /verify [name]`) runs the same file on what the session has now, also changes that are not committed. It works on a copy, so the session's files stay as they are. It does not need the switch for pull requests. Without a checks file there is nothing to run. An agent can write one: **Write it…** in the project's settings, under Checks.

**Agents check their work before they push:** in a project with a checks file, an agent that changes code runs the same checks on its files first, fixes what it broke, and tries again, up to 3 times in one turn. When some still fail, it opens the pull request anyway and says which. The pull request then takes over each check that passed in the last 24 hours, if none of its files changed since: the ones that its `paths` name, or any file when it has none. So it does not run twice. A script that names `git`, `GW_SHA`, `GW_BRANCH`, `GW_BASE`, or `GW_PR` always runs again, and so does everything when a person presses Run again. It needs the in-session MCP server (`agentMCP`), and it does not need the switch for pull requests.

**Without pull requests:** in a project that ships straight to its main branch, the checks run before each push, on the change merged with the latest main branch. Nothing is pushed while one fails, or while the checks cannot run. The session keeps the work, says why, and has two buttons: **Check again and ship**, and **Ship anyway** for people who may ship. Sending a message works too: the session ships after that run. With **Report results to GitHub** on, the commit gets the results after the push. What people push themselves, and reverts and cherry-picks from the web app, are not checked.

**Project memory:** agents keep short notes about a project, and every later session starts with the list. To fill it for a project that has history, press **Suggest notes** on its Memory page: a model reads past sessions and suggests notes, and you choose which ones to keep. Agents see only what you kept.

**Fewer conflicts:** once a minute the bot compares the files that active sessions of a project change. A session's page warns when another one changes the same files, and says whether the two would conflict. Agents that change code get the list in their prompt, so they can keep out of each other's way. Nobody is stopped. Today lists every pull request that conflicts with its base branch, with a Resolve button.

**The project agent hears what happens next:** after a session that it started, its chat gets a line and a short report when the pull request passes or fails its checks, is reviewed, conflicts, merges, or is deployed by grokwork, and when a merge or deploy that it started ends. Such a turn can only read, so it tells you and suggests a next step, and you decide. Agents outside get the same news through the [user MCP](docs/user-mcp.md).

**Error watch:** with an error source on (Google Cloud Error Reporting, Sentry, or deploys.app), a web admin can turn on the error watch in the project's settings, under Error sources. The bot then looks for new errors every 10 minutes, and every 2 minutes for an hour after a deploy. Each new error gets one investigation that only reads, up to a daily limit (5 unless changed). The cause goes to the inbox of the person who turned it on, and of the people whose pull requests were in the deploy just before the error. The error's page shows the cause with a Fix button. Errors that were there when the watch was turned on are not new, and neither is an old one that comes back.

**Deploys with GitHub Actions:** the bot knows the deploys that it ran itself. For a project that deploys with GitHub Actions, choose the workflows under **Deploys with GitHub Actions**, next to the error watch (`projects.<name>.errors.watch.actionsDeploys` in the config). Each has a name for the environment, and can be limited to branches or tags (only the main branch unless you name some) and to runs with some words in their title. A workflow that deploys to several environments is added once for each. For one that is started by hand and told where to deploy, have its `run-name` say it, such as `run-name: Deploy to ${{ inputs.environment }}`. The workflow does not need `environment:`. The bot reads the runs each time it looks for errors, and a run that ended well counts as a deploy from when it ended. Runs of pull requests never count, and neither do runs from before the workflow was added. Running an old run again counts, if it is one of the last 50 good runs of the workflow. The settings and the errors page say when no run matches or GitHub cannot be read.

**Completion summary:** after a non-cancelled run in a git checkout, the bot posts a **Summary** card with branch/SHA, base (`origin/main` / `main` / …), `git diff --stat` rollup, name-status file list (capped), optional **risk** paths (migrations, auth, deploy, secrets, …), and PR link when known. No extra model call — pure git. Override globs with optional config `riskyPathGlobs` (omit = defaults; `[]` = disable risk flags). Skipped when there are no commits ahead of base and no dirty files.

**CI triage:** while a thread has open PRs, the poller watches checks **per PR**. On failure it posts a **CI failed** digest once per head SHA (per PR) and suggests `@Grok /fix-ci`. That command queues a fix for all currently failing tracked PRs (or one if only a single PR is red). Optional `"autoFixCI": true` auto-queues a fix (default **off**); `"autoFixCIMax"` caps auto attempts **per PR** (default 2).

**Attachments (user → Grok):** files on the `@Grok` message are downloaded under `data/attachments/<messageId>/`, absolute paths are added to the prompt, and the directory is deleted when the run finishes. Limits: 10 files, 25 MiB each, 50 MiB total. A mention with only attachments (no text) still starts a task.

**Session files (agent → session):** in every mode that has a worktree (investigate, plan, ship, …) the agent can send files back by writing them under the worktree and ending the reply with an `ARTIFACT:` block (or the older `DISCORD_UPLOAD:` alias), or by calling grokwork MCP `session_send_file`. Files are copied onto the session (downloadable from the web session page) and, when the unit has a Discord thread, attached there too. Paths outside the worktree are rejected. Limits: 10 files per run, 25 MiB each, 50 files / 200 MiB per session. Discord attach still needs the bot **Attach Files** permission (included in the Config page install URL).

**Replies:** if you **reply** to another Discord message when tagging Grok (e.g. someone posts a screenshot, then you reply `@Grok what's wrong?`), the bot includes that referenced message’s text and downloads its attachments as well. A bare `@Grok` reply (no extra text) still starts a review task.

## Gemini models

Models named `gemini-…` run on Google's Antigravity CLI, `agy`. Grok Work keeps no Gemini key and has no plan setting: it runs the CLI with whatever account and billing you set up for it on the host.

1. Install `agy`, then sign in as the OS user that runs Grok Work: `agy login` (`agy login --no-browser` over SSH). `agy login --status` shows the result. Settings → Agent and models says so too when nobody is signed in, while a Gemini model is on.

   **Signed in over SSH on macOS?** The CLI then keeps the sign-in in a file, because the Keychain is locked there, but a service in your login session looks only in the Keychain and finds nobody signed in. Either run `agy login` again in a terminal on the Mac itself, or give Grok Work `AGY_CLI_FORCE_FILE_TOKEN_STORAGE=1` (under launchd, in the plist's `EnvironmentVariables`) and restart it. To check: `AGY_CLI_FORCE_FILE_TOKEN_STORAGE=1 agy login --status`.
2. To pay by use instead, set up the CLI with a Gemini API key (`"modelProvider": "gemini"` in `~/.gemini/antigravity-cli/settings.json`) or Google Cloud (`AGY_ADC_AUTH=true`), and give Grok Work the variables they need. `GEMINI_API_KEY` and `AGY_ADC_AUTH` reach `agy` only, and with `AGY_ADC_AUTH` so do `GOOGLE_APPLICATION_CREDENTIALS` and `GOOGLE_CLOUD_PROJECT`, `_LOCATION`, and `_QUOTA_PROJECT`.
3. Choose a Gemini model in Settings, or for one session in the start form.

What to know:

- **One account for everyone.** Google's [terms](https://antigravity.google/terms) do not allow sharing one person's plan among several users. For a team, use a plan or a key that covers it.
- **An API key can be read by the agent.** A run that has a shell also has the key in its environment.
- **Repositories with their own Antigravity setup.** `agy` starts hooks, plugins, agents, and MCP servers from a repository's `.agents` folder without asking. Runs that must not change anything (investigate, plan, explain, operate) are therefore refused there. Fix runs are not.
- **No turn limit.** `agy` has none, so `maxTurns` does not apply. `timeoutMs` does.
- **Auto** uses a Gemini model only while `agy usage --json` reports plan limits.
- **Prices** come from Google's pay-as-you-go price page with the button that fetches prices. It has none for the orchestrator models, so enter those by hand.

After an `agy` update, `GROKWORK_TEST_AGY=1 go test ./internal/grokrun -run TestAntigravityLive` checks the installed CLI against a fake Gemini API. It needs no account and costs nothing.

## Security

- Per-project members (users/roles). Empty both lists on a project → nobody can `@Grok` there.
- Prefer a private Discord server/channels.
- `yolo: true` lets Grok edit files and run commands under project cwd. Review diffs.
- Keep `config.json` local only (gitignored).

## Keep running (macOS launchd)

User agent that starts on login, restarts on crash, and keeps the process in the background. Label used below: `com.acoshift.grokwork` — change it if you prefer another reverse-DNS name (plist filename, `Label`, and every `launchctl` command must match).

### 1. Build and prepare

```bash
cd /path/to/grokwork
./build.sh
mkdir -p data
```

### 2. Install the plist (does not start)

Write `~/Library/LaunchAgents/com.acoshift.grokwork.plist` (adjust absolute paths, `HOME`, and `PATH` so `grok`, `gh`, `git`, etc. resolve under launchd — it does **not** load your shell profile):

```xml
<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
  <key>Label</key>
  <string>com.acoshift.grokwork</string>
  <key>ProgramArguments</key>
  <array>
    <string>/path/to/grokwork/grokwork</string>
  </array>
  <key>WorkingDirectory</key>
  <string>/path/to/grokwork</string>
  <key>RunAtLoad</key>
  <true/>
  <key>KeepAlive</key>
  <true/>
  <key>StandardOutPath</key>
  <string>/path/to/grokwork/data/stdout.log</string>
  <key>StandardErrorPath</key>
  <string>/path/to/grokwork/data/stderr.log</string>
  <key>EnvironmentVariables</key>
  <dict>
    <key>HOME</key>
    <string>/Users/YOU</string>
    <key>PATH</key>
    <string>/Users/YOU/.grok/bin:/opt/homebrew/bin:/usr/local/bin:/usr/bin:/bin:/usr/sbin:/sbin</string>
  </dict>
</dict>
</plist>
```

Do not add `ProcessType` with `Background`: macOS then keeps grokwork and everything it starts (agents, checks, deploys) on the efficiency cores, and builds can take 5 times as long. Without it, they still have a lower priority than your desktop apps.

```bash
plutil -lint ~/Library/LaunchAgents/com.acoshift.grokwork.plist
```

Copying the file into `~/Library/LaunchAgents/` only installs it for this session until you bootstrap. On the next login, launchd loads agents in that directory automatically (`RunAtLoad` starts the binary).

### 3. Start / stop / restart

```bash
# Start (loads the job; RunAtLoad starts the binary immediately)
launchctl bootstrap gui/$(id -u) ~/Library/LaunchAgents/com.acoshift.grokwork.plist

# Stop (unload job; process exits)
launchctl bootout gui/$(id -u)/com.acoshift.grokwork

# Restart after rebuilding the binary (keeps the same installed plist).
# kickstart alone is not enough: replacing the binary changes its cdhash,
# launchd SIGKILLs the new image (exit 78, Launch Constraint Violation),
# and the repair stays stuck on the old registration. bootout + bootstrap
# pins the constraint to this build.
./build.sh
launchctl bootout gui/$(id -u)/com.acoshift.grokwork
launchctl bootstrap gui/$(id -u) ~/Library/LaunchAgents/com.acoshift.grokwork.plist
launchctl enable gui/$(id -u)/com.acoshift.grokwork
launchctl kickstart gui/$(id -u)/com.acoshift.grokwork
```

A build overwrites the file on disk but does not replace the running process. Re-register the job after every rebuild.

`bootout` on a job that is not loaded prints “No such process”; that is fine. If `bootstrap` fails with “service already loaded”, bootout first, then bootstrap again.

### 4. Status and logs

```bash
launchctl print gui/$(id -u)/com.acoshift.grokwork
tail -f data/stdout.log data/stderr.log
```

### 5. Uninstall

```bash
# Stop if running, then remove the plist
launchctl bootout gui/$(id -u)/com.acoshift.grokwork 2>/dev/null || true
rm -f ~/Library/LaunchAgents/com.acoshift.grokwork.plist
```

### Notes

- Prefer modern `bootstrap` / `bootout` / `kickstart` over legacy `launchctl load` / `unload`.
- `WorkingDirectory` must be the repo root so relative `config.json` and `data/` resolve correctly (or set `GROK_WORK_CONFIG` in `EnvironmentVariables`).
- Process logs (`data/stdout.log`, `data/stderr.log`) are trimmed in place daily to the last `logTailLines` lines (default 100000; `0` disables). Truncation is in-place so launchd’s still-open FDs keep writing to the same file.
- Do not put secrets in the plist; keep tokens in `config.json` (gitignored) or env vars you inject carefully.

## Env vars

| Variable | Purpose |
|----------|---------|
| `DISCORD_BOT_TOKEN` | Override token |
| `GROK_WORK_CONFIG` | Path to config.json |
| `GROK_WORK_HTTP_LISTEN` | Override `httpListen` for the web UI |
| `GROK_WORK_DEBUG` | Post grok stderr into the thread |
| `GROK_WORK_PUBLIC_BASE_URL` | OAuth public base URL override |
| `GROK_WORK_DISCORD_CLIENT_SECRET` / `DISCORD_CLIENT_SECRET` | Discord OAuth client secret (`discordClientSecret` wins) |
| `GROK_WORK_GOOGLE_CLIENT_SECRET` / `GOOGLE_CLIENT_SECRET` | Google login client secret (`webAuth.providers.google.clientSecret` wins) |
| `GROK_WORK_GITHUB_CLIENT_SECRET` / `GITHUB_CLIENT_SECRET` | GitHub login client secret (`webAuth.providers.github.clientSecret` wins). Distinct from `GH_TOKEN`/`GITHUB_TOKEN`, which are push credentials |
| `GROK_WORK_SESSION_SECRET` | Optional / reserved (`webAuth.sessionSecret`) |
| `GROK_WORK_BOOTSTRAP_ADMIN_DISCORD_ID` | First admin when `adminDiscordIds` empty |
| `LINEAR_API_KEY_<PROJECT>` | Per-project Linear API key when not set in config (`PROJECT` uppercased; non-alnum → `_`) |
| `XAI_API_KEY` | Auth for headless grok if not logged in |

## Layout

```
main.go
internal/config/       # config.json loader + runtime add/persist
internal/bot/          # Discord handlers, prompt parsing, status snapshot
internal/web/          # web app host, JSON API, login, MCP endpoints, SSE
webapp/                # the web UI (SvelteKit), embedded into the binary
internal/grokrun/      # exec grok, claude, or agy
internal/gitworktree/  # per-thread git worktree isolation
internal/projfiles/    # project files that are in no repository, and their history (data/project-files)
internal/sessionstore/ # thread → session persistence
internal/cursorkey/    # each account's own Cursor API key (data/cursor-keys.json)
internal/weekly/       # the weekly summary, and who gets its notice (data/weekly-summary.json)
internal/readynotice/  # who asked for the ready notices of a whole project (data/ready-notices.json)
internal/identity/     # login → account links (data/identity-links.json) + GitHub attribution
internal/atomicfile/   # crash-safe file writes (temp → fsync → rename → fsync dir)
internal/history/      # per-turn conversation log + token usage for the web UI
internal/spend/        # folds history turns into a cost report against modelRates
internal/ghpr/         # gh CLI wrapper (PR/issue state, checks, writes)
internal/linear/       # Linear GraphQL client
internal/audit/        # write and read the audit log under data/audit/ (web *and* Discord commands)
config.example.json
```
