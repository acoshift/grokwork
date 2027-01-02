# Configuration

Settings live in `config.json`, in the folder that Grok Work is started in, or where `GROK_WORK_CONFIG` says. Most of them can be changed in the app while it runs, under **Settings** and in each project's settings. The file is read only at start, and the app writes the whole file when somebody saves, so stop Grok Work before you edit it by hand. Start with [config.example.json](../config.example.json).

| Field | Purpose |
|--------|---------|
| `discordToken` | Bot token (or `DISCORD_BOT_TOKEN` env). Empty = Discord is off, and the log says so at start |
| `discordClientId` | Application/client ID for the install URL and for login with Discord. Decoded from the token when empty, so without a bot, login with Discord needs it |
| `projects` | Name → **absolute** path, or an object with `path` (required) and the `projects.<name>` settings in this table. At least one project is needed to start |
| `projects.<name>.allowedUserIds` | Per-project direct members. Namespaced actor ids (`discord:123`, `google:<sub>`, `github:<numeric id>`); a bare id still means Discord. |
| `projects.<name>.teams` | `{ "<key>": { "label", "members", "capabilities" } }`. Team membership grants **both** project access and the named capability template. Fail-closed when there are no `allowedUserIds` and no team with members. Replaces the removed `allowedRoleIds` / `capabilityByRole`. **Teams are per project and are not shared:** a `support` team on eight projects is eight `members` lists to keep in sync — for one person on many projects, `allowedUserIds` + `capabilityByUser` is less to maintain. Editable on project settings → People |
| `projects.<name>.capabilityByUser` | Actor id → capability template, for one person. It adds to what their teams give. It gives no access by itself, so the person also has to be in `allowedUserIds` or a team |
| `projects.<name>.capabilityTemplates` | Your own templates, next to `investigator`, `operator`, `builder`, `approver`, and `admin`: name → flags that are `true`, from `investigate`, `draftCustomerReply`, `fileEscalation`, `safeOps`, `startSessions`, `githubWrites`, `merge`, `approve`, `adminProject`. A template name that does not exist gives no capabilities at all. See [roles](roles/README.md). File only |
| `projects.<name>.safeTeamMode` · `projects.<name>.safeTeamDefaultTemplate` | What members without a role may do. Off by default: they act as `builder`. When on, they get `safeTeamDefaultTemplate` (default `investigator`). Editable on project settings → People |
| `projects.<name>.disabled` | `true` makes the project inactive: background fetches and pull request updates stop, and so do its schedules, error watch, and automatic checks and reviews. Default false. Editable on project settings → General |
| `projects.<name>.defaultMode` | Mode of new sessions: `fix`, `investigate`, `explain`, or `case`. Empty is the normal mode, which makes changes when the person's role allows it. Editable on project settings → General |
| `projects.<name>.caseKey` | Override the prefix new case keys take (`WEBAPP` → `WEBAPP-14`). Empty derives it from the project name; a non-ASCII name falls back to `CASE`. Read **only when minting**, so changing it never renames a case already quoted. Editable on project settings → General |
| `projects.<name>.sla` | Per-severity case deadlines: `{ "<severity>": { "firstResponseMinutes", "resolutionMinutes" } }`. Both are tri-state — omit one and that clock simply does not run, so a project with no SLA reads as nothing being late rather than everything. An unknown severity key is a **load error**, not an inert row. Editable on project settings → Case deadlines |
| `channels` | Discord channel ID → project name. Optional; in Discord it is the only way to select a project. Does nothing without a bot token |
| `grokBin` · `extraArgs` | The Grok CLI (default `grok` on PATH), and extra flags for it |
| `claudeBin` · `claudeExtraArgs` | The Claude Code CLI (default `claude` on PATH), and extra flags for it |
| `agyBin` · `agyExtraArgs` | The Antigravity CLI that runs Gemini models (default `agy` on PATH), and extra flags for it |
| `model` | The Tasks model, which new sessions run on. Its name decides the CLI: `grok…`, `claude…`, or `gemini…`. **Required:** while it is empty, turned off, or unknown, a session that names no model does not start. `auto` picks one for each session from `autoModel`. This and the other model settings are in Settings → Agent and models |
| `autoModel` | For `"model": "auto"`. `classifierModel` judges how hard each task is (empty = `summarizeModel`, then the first standard model). `light`, `standard`, and `hard` are lists of models in order; `standard` is required, and an empty `light` or `hard` uses it. A model whose account has used more than `maxUsedPercent` of its plan is passed over (1 to 100, default `85`) |
| `reviewModel` · `askModel` · `summarizeModel` | The models for reviews, for questions on a pull request, and for session titles. Empty `reviewModel` and `summarizeModel` use `model`. Empty `askModel` uses `reviewModel`, then `model` |
| `projectAgentModel` | The model for every project agent chat. Empty uses `model`, and without that Claude |
| `projectAgentCompactTokens` | The size in tokens, from 100000, at which a short summary replaces the older messages of a project agent's chat. The agent reads the whole chat again for every message, so a long one uses more of the plan, and after a summary it can forget details. `0` leaves it to Claude Code, which waits until the chat is almost full. The chat shows a line where it happened. Chats on Claude only. |
| `quickReviewModel` · `quickReviewBackupModels` | The model that takes a quick look at every pull request in projects with `quickReview` on, again on each new commit, and its backups in order. It also helps to say if a person has to read the change. Choose a small, fast, cheap one. Empty turns quick reviews off everywhere: the Tasks and `reviewModel` models are never used for them |
| `projects.<name>.quickReview` · `projects.<name>.sensitivePaths` | `true` has `quickReviewModel` look at every open pull request of the project. The result is shown in Grok Work only and blocks nothing. A change that matches one of the `sensitivePaths` globs (such as `**/payment/**`) always needs a review, and suggests a deep one, which a person starts and which runs on `reviewModel`. See [Does a person have to read it?](features.md#does-a-person-have-to-read-it) |
| `models` | Names of the models that people can choose. Unset is the list that Grok Work comes with. Web admins add and remove models in Settings → Agent and models, and each new one is tested first. After the first change the whole list is stored here, and an update of Grok Work no longer adds to it |
| `disabledModels` | Models in the list that are turned off. Nobody can choose one, and a setting that names one counts as empty |
| `projects.<name>.spendLimit` | `{ "monthlyUsd", "atLimit" }`: what the project's agents may cost in a UTC month, in dollars by `modelRates`. Unset is no limit, and 0 is refused. `atLimit` is `"warn"` (default) or `"stop"`, which refuses new agent work until the limit is raised or the month ends. A bad value is a **load error**. Editable on project settings → Workflow rules (web admin) |
| `reviewBackupModels` · `askBackupModels` · `summarizeBackupModels` | Models to use, in order, when the one for reviews, questions on a pull request, or session titles is over its plan limit or its provider is down. The Tasks models come after them (with Auto, its standard list). A review or question that fails before the agent has done anything moves on by itself; after that it stays on its model. A model that did not answer is passed over for 10 minutes. A model that a person picked has no backup |
| `yolo` | Lets runs that change code use every tool without asking, on each CLI (default true). Keep it on: nobody is there to approve a tool during a run. Investigations, plans, questions, and operate runs never get it |
| `maxTurns` | Most turns of the agent in one run (default `40`). Gemini has no such limit. Settings → General |
| `timeoutMs` | Longest time for one run (default `1800000`, 30 minutes). Settings → General |
| `summarizeThreadTitle` | Ask `summarizeModel` once for a title of each new session or Discord thread (default true). When off, the title comes from the message |
| `summarizeTimeoutMs` | Timeout for the title summary call (default 45000) |
| `notifyOnDone` · `notifyOnDoneLongMs` | When the person who started a run is told that it ended: `never`, `errors` (default), `always`, or `long_only`, which means failures and runs longer than `notifyOnDoneLongMs` (default `300000`, 5 minutes). Settings → General |
| `riskyPathGlobs` | Paths that a run's summary points out as risky (`*` and `**` work). Unset uses a built-in list. Settings → CI and safety |
| `agentMCP` | Gives agents Grok Work's own tools during a run (default true). `false` turns them off everywhere, and the project agent with them |
| `projects.<name>.agentMCPAlways` | `true` gives those tools also to investigations on Grok, for people whose role may run commands on the host. Default false, because Grok then also gets **every MCP server of the host's own Grok login**. Editable on project settings → Integrations |
| `projects.<name>.investigateTools` | Comma-separated Grok tool names that replace the default list for investigations. Ignored on Claude and Gemini. File only |
| `grokEnvDenylist` | More environment variables to keep from agents, on every CLI: names, or prefixes that end in `_`. Common secrets are kept from them already |
| `worktreeIsolation` | Per-thread git worktree under the worktree root (default true; non-git projects use main cwd) |
| `worktreeDir` | Root folder for new worktrees (`<root>/<project>/<threadId>`). Empty → `data/worktrees` next to config. Absolute or relative to the config file dir. Settings → Worktrees; existing sessions keep their cwd until reset |
| `worktreeIdleTTLDays` | Days of inactivity before pruning idle worktrees (default `30`; `0` disables). Settings → Worktrees |
| `terminalSessionTTLDays` | Days after which sessions that are done or abandoned are removed from the lists, with their attached files. The log of their turns stays, and open cases are kept. Default `0`, which is never. Settings → Worktrees |
| `logTailLines` | Lines kept of each log file, `data/stdout.log` and `data/stderr.log`, trimmed once a day (default `100000`; `0` keeps all) |
| `projects.*.repoFetchIntervalMinutes` | Idle background `git fetch` interval for the main checkout (default `5`; `0` disables). Editable on project settings → Repository. A new worktree fetches first, unless the last fetch was under 5 seconds ago. |
| `projects.*.preferGrokOrigin` | When true, and `grokOriginRepo` is set, fetches that refresh remote-tracking refs read that Grok Origin repo (`origin.cursor.com`, formerly Cursor Origin) before GitHub, and skip GitHub when that succeeds. When false (default), GitHub is fetched first and Grok Origin is used only if that fetch is rate-limited. Ignored when `grokOriginRepo` is empty. Branches land on `origin/*`. Pushes still go to GitHub. Editable on project settings → Repository. |
| `projects.*.grokOriginRepo` | `owner/repo` on Grok Origin (GitHub `org/app`, Origin `user/app`). Empty means grokwork never reads Grok Origin, including on a GitHub rate limit and when `preferGrokOrigin` is set. SSH or HTTPS still follows the checkout's GitHub `origin` remote. A value that is not `owner/repo` is a config load error. Editable on project settings → Repository, which shows whether that repo is reachable. |
| `projects.*.directToPrimary` | When true, new sessions use **No-PR / direct-to-primary** ship: worktree per session, bot fast-forwards primary and pushes (default false / PR mode). Editable on project settings → Workflow rules. Sticky per thread after first run. |
| `projects.*.repoWorktrees` | For a folder of several repositories that was already on the host: when true, each session gets its own worktree in every repository it changes. Folders made by Grok Work always work so. Editable on project settings → Repository. |
| `projects.*.memory` | Notes that agents keep for later sessions on the project, managed at `/projects/{p}/memory`. On by default; `false` hides them from agents and keeps the notes. Editable on project settings → Workflow rules. |
| `projects.*.primaryBranch` | Optional short branch name grokwork treats as this project's primary (worktree base, direct ship, `/sync`, commits default, deploy empty allowlist, Actions tip). Empty = `origin/HEAD` + common names. May differ from GitHub's default. Single path component only. Editable on project settings → Repository. |
| `projects.*.cherryPickTargets` | Short branch names the commits UI may update (typically `staging`, `production`). Empty = feature off. The project primary is never a valid target even if listed. Single path component each, at most 8. Editable on project settings → Repository. Default operation is cherry-pick; a content conflict parks a checkout and opens `/projects/{p}/cherrypick/{id}` (Ours/Theirs/edit, Apply, Abort, optional suggestion from the Tasks model — no session). The commit page's **Revert** (and `ops_revert` in Operate sessions) also pushes onto these branches, except with `forcePushTargets`; on the primary it opens a pull request, or pushes when `directToPrimary` is on. A revert that conflicts pushes nothing. |
| `projects.*.forcePushTargets` | When true, the commits UI points **one** SHA at each name in `cherryPickTargets` instead of cherry-picking. A branch that does not exist yet is created with a regular push (first deploy). An existing branch is fast-forwarded when possible; otherwise `--force-with-lease` (never a bare force). Operate sessions use `ops_fast_forward` in this mode, which never takes the lease path. Default false. Editable next to the target list. |
| `projects.*.retestBeforeMerge` | When true, the merge queue brings each pull request up to date with its base branch and waits for its checks again before it merges. Default false. Editable on project settings → Workflow rules |
| `projects.*.checks` · `projects.*.checksReport` | `checks: true` runs the project's `.grokwork/checks.yaml` on this machine for each new commit of a pull request. `checksReport: true` also sends the results to GitHub, and then merging waits for them. Both are off by default. Everyone who can push to the repository can then run code here. Editable on project settings → Checks. See [Checks on this server](features.md#checks-on-this-server) |
| `checks` | Limits for those checks on the whole machine: `maxParallel` (default `2`), `cpus` that they share (default half of the machine), `cacheMaxGB` (default `50`), `minFreeGB`, the free disk space without which none starts (default `20`), and `paused`. Settings → CI and safety |
| `githubApp` · `projects.*.githubApp` | The GitHub App that sends check results, so that they have its logo: `appId`, `privateKey`, `name`, `url`. Without one, the host's `gh` login sends them. A project can have its own with `{ "app": { … } }`, or none with `{ "off": true }`. Set both up in the app: Settings → CI and safety, or project settings → Checks |
| `resumeActiveRuns` | Persist in-flight runs under `data/runs/` and auto-resume after restart (default `true`). Settings → General |
| `autoFixCI` / `autoFixCIMax` | Auto-queue CI fixes when checks fail (default off; max attempts per PR, default 2). Settings → CI and safety |
| `maxConcurrentRuns` | Host-wide cap on simultaneous agent runs (nil/`0` = unlimited). Settings → General |
| `maxConcurrentRunsUser` | Per-actor cap on simultaneous agent runs (nil/`0` = unlimited). A follow-up queued on a thread the actor is *already* running is not charged against it — the cap counts concurrent runs, not queued work. Settings → General |
| `shutdownTimeoutMs` | How long a stop waits for running work to wind down (default `15000`) |
| `modelRates` | Model name → `{ inputPerMTok, outputPerMTok, cacheReadPerMTok, cacheWritePerMTok }`, dollars per **million** tokens. Every field is tri-state because **unset ≠ free**: a turn is priced only when its model has a rate for every class it used, and `/spend` reports the rest as `≥ $X` plus an unpriced count rather than a total that is quietly too low. Cache **write** is its own column on purpose — providers charge a premium for it (1.25× on Anthropic) and defaulting it to the input rate is a wrong number wearing a right one's clothes. Editable at `/config?pane=prices`, which lists the curated models plus any uncurated name a model setting holds; saving there deletes the rates of every other (removed) model, so its past runs report tokens only |
| `maxConcurrentDeploys` | Host-wide cap on simultaneous deploy runs (default `4`). More than that wait for a free slot. |
| `deployPath` | Folders with programs that deploy steps can use, searched after those in the service's `PATH` (Settings → Deploys). For example `["/Users/me/google-cloud-sdk/bin"]`, because the service does not load your shell profile. An environment's own `PATH` variable replaces the whole list. Agents and checks do not use it |
| `deployRunRetention` | Meant as the number of deploy runs to keep. It has no effect yet: all runs are kept |
| `projects.*.deploy.enabled` | Turn deploys on for a project. Editable on project settings → Deploys |
| `projects.*.deploy.manifestPath` | Override the in-repo manifest path (default `.grokwork/deploy.yaml`) |
| `projects.*.deploy.environments.<env>.requireCapability` | Capability needed to deploy here: `approve`, `adminProject`, `safeOps`, `merge`. Empty = builder-class |
| `projects.*.deploy.environments.<env>.allowedRefs` | Refs deployable to this environment. Empty = the project primary branch only; `*` allows any. **This is what stops a pushed branch rewriting the pipeline and reaching production credentials** |
| `projects.*.deploy.environments.<env>.env` | Environment variables injected into every step (highest precedence). Never rendered back in the UI |
| `projects.*.deploy.environments.<env>.secretKeys` | Which of those keys the log redactor masks. Marked, not inferred from length: `K8S_NAMESPACE` should stay readable in a failed deploy's log, `DB_URL` should not |
| `projects.*.deploy.environments.<env>.stepTimeoutMaxMs` | Lower the per-step ceiling for this environment (hard max 1h) |
| `projects.*.actions.dispatchRules` | Which GitHub Actions workflows people may start from the app, and on which branches: `[{ "repo", "workflow", "branches" }]`. `repo` is only needed with several repositories. Editable on project settings → Deploys |
| `boardStaleDays` | Days without session activity before `/board` lists a thread as **stale** (default `3`). Settings → Discord |
| `boardDigestChannel` | Optional Discord channel ID for a nightly team board post (empty = disabled). Settings → Discord |
| `discordPRLink` | Where pull request links in Discord go: `github` (default) or `web`, the page in Grok Work, which needs `webPublicBaseURL`. Settings → Discord |
| `api.enabled` | Machine JSON API (`/api/v1`). Default off. See `api-v1.md` |
| `userMCP.enabled` | External-agent MCP (`POST /mcp/user`) as a signed-in web user. Default off. Requires `webAuth`. See `user-mcp.md` |
| `userAPI.enabled` | Signed-in JSON API (`/api/user/v1`) for the iOS app (deprecated) and other clients. Default off. Requires `webAuth`. Independent of `userMCP`. See `user-api.md` |
| `apns` | Token-auth Apple push for the iOS app (deprecated): inbox alerts and Live Activities. Default off. Needs a paid Apple Developer account. Operator holds the `.p8` at `apns.keyFile`. |
| `webPush` | Notifications in the browser and in the Home Screen app. On by default with `webAuth`; `false` turns them off. Needs a `webPublicBaseURL` that starts with `https` |
| `grokBuildHook` | Message a Grok Build agent each time a session it follows goes idle with the Cursor API key that each person saves at `/account`. On by default; `enabled: false` turns it off. Requires `userMCP`. See `user-mcp.md` |
| `sessionWebhook` | Let people have grokwork POST to their own URL each time a session goes idle or something happens to its pull requests (`enabled`, and `allowedHosts`, the only hosts it sends to). Default off. Requires `userMCP`. See `user-mcp.md` |
| `httpListen` | Private-network web UI bind address (default `:8787`; override with `GROK_WORK_HTTP_LISTEN`) |
| `webPublicBaseURL` | Absolute origin for OAuth redirect URIs (e.g. `http://100.x.y.z:8787`). Required for login |
| `webMergeMethod` | How pull requests are merged from the app: `squash` (default), `merge`, or `rebase` |
| `discordClientSecret` | Discord OAuth2 client secret for web login (or env `DISCORD_CLIENT_SECRET` / `GROK_WORK_DISCORD_CLIENT_SECRET`) |
| `webAuth` | Login for the web UI with Discord, Google, or GitHub (see [login.md](login.md)). **On by default**, also when it is left out: Grok Work does not start until login is set up. `"enabled": false` turns it off, and then everyone who can open the address is an admin. Before January 2027 it was off when left out, so an older installation without login needs that line after an update |
| `webAuth.adminDiscordIds` · `webAuth.memberDiscordIds` · `webAuth.viewerDiscordIds` | Who may sign in, and with which web role. Despite the names, ids of every login work (`google:<sub>`, `github:<numeric id>`, or a Discord id). Members of a project can sign in without being listed. See [login.md](login.md) |
| `webAuth.providers.google` | `{ clientId, clientSecret }` for Google login; secret may instead come from env `GOOGLE_CLIENT_SECRET` / `GROK_WORK_GOOGLE_CLIENT_SECRET` |
| `webAuth.providers.github` | `{ clientId, clientSecret }` for GitHub login; secret may instead come from env `GITHUB_CLIENT_SECRET` / `GROK_WORK_GITHUB_CLIENT_SECRET` |
| `discordGuildId` | Optional default Discord server id for deep links when a project omits its own |
| `projects.<name>.discordGuildId` | Per-project Discord server id (multi-guild); used for “Open in Discord” / web thread URLs |
| `projects.*.github.repos` | Optional multi-repo catalog (`owner`/`repo`) for Issues UI; omit to discover from the git remotes of the project folder, or of the repositories directly inside it |
| `projects.*.linear` | Linear issues: `enabled`, `apiKey`, `teamKey` (such as `ENG`). Key may also be `LINEAR_API_KEY_<PROJECT>`. Editable on project settings → Integrations |
| `projects.*.clickup` | ClickUp tasks: `enabled`, `apiKey`, `workspaceId`, `listId` (the list that the project page shows), `customIdPrefix` (such as `DEV`, to recognize `DEV-12`). Key may also be `CLICKUP_API_KEY_<PROJECT>`. Project settings → Integrations |
| `projects.*.figma` | Lets agents read Figma designs: `enabled`, `apiKey`, and `accountLabel`, a name for the account that people see. Key may also be `FIGMA_TOKEN_<PROJECT>`. Project settings → Integrations |
| `projects.*.claudeToken` | A token from `claude setup-token`. The project's Claude runs then use that account in place of the host's login. Project settings → Integrations |
| `projects.<name>.secrets` | Values that the project's tests need, such as `TEST_DB_URL`, set on the project's **Secrets** page by a web admin. Sessions that change code and the project's checks get them as environment variables. Questions, investigations, reviews, and pull requests from forks do not, and neither do deploys, which have their own. They are hidden in replies, logs, and history, and nobody can read them again. An agent that can use one can read it, so **use test accounts and test databases only** ([more](design-project-secrets.md)) |
| `projects.*.errors.gcp` | Errors from Google Cloud Error Reporting: `enabled`, `projectId`, `projectNumber`, `service` (only this service), and `credentialsFile`, the absolute path of a service account key. Without a key, the host's Google Cloud login is used. This and the next three are on project settings → Error sources |
| `projects.*.errors.sentry` | Errors from Sentry: `enabled`, `org`, `project`, `authToken` (or `SENTRY_AUTH_TOKEN_<PROJECT>`), and `baseURL` for your own server, which must use `https` |
| `projects.*.errors.deploys` | Errors from deploys.app: `enabled`, `project`, `location`, `deployment`, `apiToken` (or `DEPLOYS_API_TOKEN_<PROJECT>`) |
| `projects.*.errors.watch` | Investigates new errors by itself: `dailyLimit` (1 to 50, default `5`), and `actionsDeploys`, up to 10 GitHub Actions workflows that count as deploys. Turn it on in the app and not in the file, because it runs with the access of the person who does. See [Error watch](features.md#error-watch) |
| `storage` | Shared files for all projects, in Google Cloud Storage or Google Drive. `backend` is `gcs` (with `gcsBucket` and an optional `prefix`) or `gdrive` (with `driveFolderId`). `credentialsFile` is the absolute path of a service account key: Drive needs one, and Cloud Storage uses the host's `gcloud` login without it. Each project gets a folder of its own. Settings → Storage |
| `projects.*.storage` | The same fields, for a project with a place of its own, or `{ "disabled": true }` for none. Without it, the project uses `storage` above, and an empty `credentialsFile` uses the one from there. Project settings → Storage |
| `projects.*.discordChannelId` | Preferred Discord channel for web-started threads; must be mapped to this project in `channels` |

`config.json` is gitignored. Never commit tokens, user IDs, client secrets, or private project paths.

## What people may change from the web

These need `webAuth.enabled`, see [login.md](login.md). All are off by default and are set in the file.

**Web writes (optional, require `webAuth.enabled`):**

| Feature flag | Effect |
|--------------|--------|
| `webAuth.features.githubWrites` | Members can comment / close issues & PRs, and submit a **real GitHub review** (`gh pr review --approve\|--request-changes\|--comment`) from the PR page. Closing a pull request and the GitHub review additionally need the per-project `githubWrites` capability, checked in the handler and not merely hidden in the rail. The GitHub review is the only one of grokwork's three "review" actions branch protection counts, and it files under the host `gh` account |
| `webAuth.features.merge` | Members can merge where their role on the project has `githubWrites` or `merge`, so not as an **operator** or **investigator** (default `webMergeMethod`: `squash`). Never passes `--admin` |
| `webAuth.features.startSessions` | Members can start, continue, and manage sessions and cases, start a fix from an issue or a pull request, ask for a review, and save schedules. The error watch needs it too. What a session may do follows the person's role on the project |
| `webAuth.features.prReviews` | Members can ask each other for a review and give a team review on a pull request. It is kept in Grok Work and does not count as an approval on GitHub |
| `webAuth.features.deploy` | Members can start, cancel, and repeat deploys where the project has `deploy.enabled` and their role allows the environment |
| `webAuth.features.storage` | Members can upload and delete files on a project's Files page, except as an **operator** |
| `webAuth.features.projectAgent` | Each person gets one private chat per project with an agent that starts and continues sessions and works with PRs, issues, and deploys **as that person**. Every call is checked against their role, the flags above, and their project capabilities, and there is no confirm step: merging needs the `merge` capability, closing and commenting need `githubWrites`. When a session it started or continued finishes or fails, the agent takes a turn by itself to report the result; that turn can read but not change anything, and it uses tokens like any other. With `userMCP` on, an external agent can hand it a plan through `project_agent_send`. Needs `agentMCP` on. For someone who does not code, use the **operator** role: they ask how the product works and get an answer in plain words from the code, and the chat can only read and open cases ([more](design-project-agent-questions.md)). Every chat runs on `projectAgentModel` (Settings → Agent and models); empty follows `model`, and with both empty it is Claude. A change reaches existing chats on their next message. They keep their memory, except that a move between Claude and Grok carries over only the recent messages. **On Grok the chat also reaches every MCP server the host's Grok login has** (mail, drives, …), because Grok cannot be limited to one server, so the operator role cannot use the chat then |

Bind for Tailscale or LAN with `"httpListen": "0.0.0.0:8787"` (or a Tailscale IP).

## Environment variables

| Variable | Purpose |
|----------|---------|
| `DISCORD_BOT_TOKEN` | Bot token. Wins over `discordToken` |
| `GROK_WORK_CONFIG` | Path to the config file (default `config.json` in the current folder). `data/` is next to it |
| `GROK_WORK_HTTP_LISTEN` | Override `httpListen` for the web UI |
| `GROK_WORK_DEBUG` | Any value shows what the agent's CLI writes to stderr, in the session and its Discord thread |
| `GROK_WORK_PUBLIC_BASE_URL` | Used when `webPublicBaseURL` is empty |
| `GROK_WORK_DISCORD_CLIENT_SECRET` / `DISCORD_CLIENT_SECRET` | Discord OAuth client secret (`discordClientSecret` wins) |
| `GROK_WORK_GOOGLE_CLIENT_SECRET` / `GOOGLE_CLIENT_SECRET` | Google login client secret (`webAuth.providers.google.clientSecret` wins) |
| `GROK_WORK_GITHUB_CLIENT_SECRET` / `GITHUB_CLIENT_SECRET` | GitHub login client secret (`webAuth.providers.github.clientSecret` wins). Distinct from `GH_TOKEN`/`GITHUB_TOKEN`, which are push credentials |
| `GROK_WORK_SESSION_SECRET` | Reserved, like `webAuth.sessionSecret`. Neither does anything now |
| `GROK_WORK_BOOTSTRAP_ADMIN_DISCORD_ID` | First admin when `webAuth.adminDiscordIds` is empty. Ids of every login work |
| `GROK_WORK_API_BOOTSTRAP_TOKEN` · `GROK_WORK_API_BOOTSTRAP_PROJECTS` | The first token for `/api/v1`, and its projects, separated by commas. Added once at start. See `api-v1.md` |
| `LINEAR_API_KEY_<PROJECT>` | Per-project Linear API key when not set in config (`PROJECT` uppercased; non-alnum → `_`) |
| `CLICKUP_API_KEY_<PROJECT>` · `FIGMA_TOKEN_<PROJECT>` · `SENTRY_AUTH_TOKEN_<PROJECT>` · `DEPLOYS_API_TOKEN_<PROJECT>` | The same for ClickUp, Figma, Sentry, and deploys.app |
| `DEPLOYS_AUTH_USER_<PROJECT>` · `DEPLOYS_AUTH_PASS_<PROJECT>` | A user and password for deploys.app, in place of the token |
| `GH_TOKEN` / `GITHUB_TOKEN` | GitHub login for `gh`, in place of the one stored on the host. Only runs that may write to GitHub get it |
| `GOOGLE_APPLICATION_CREDENTIALS` · `CLOUDSDK_CONFIG` | Where to find the Google Cloud login for `errors.gcp` without a `credentialsFile` |
| `GROK_HOME` | Folder of the Grok CLI, when it is not `~/.grok` |
| `GEMINI_API_KEY`, `AGY_ADC_AUTH`, `AGY_CLI_FORCE_FILE_TOKEN_STORAGE` | Sign-in of the Gemini CLI. See [gemini.md](gemini.md) |

`XAI_API_KEY` and `ANTHROPIC_API_KEY` do nothing: Grok Work keeps them from the agents, so sign in to `grok` and `claude` on the host.

## Removed settings

These are ignored, and the log says so at start.

| Setting | Instead |
|---------|---------|
| `projects.<name>.allowedRoleIds` · `projects.<name>.capabilityByRole` | `projects.<name>.teams` |
| `projects.<name>.verifyCommands` | `.grokwork/checks.yaml` in the repository, see [Checks on this server](features.md#checks-on-this-server) |
| `discordUserGitHub` | Each person links their GitHub login under Account |
| `claudeIncludeAnthropicEnv` | The host's `claude` login, or `projects.<name>.claudeToken` |
| `grokBuildHook.apiKey` · `grokBuildHook.userIds` · `GROK_WORK_CURSOR_API_KEY` | Each person saves their own Cursor API key under Account |
