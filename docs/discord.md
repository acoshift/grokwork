# Discord

Most people use the web app. Discord is for notices, direct messages, and quick tasks from a channel. The bot is optional: without a token, Discord is off and everything else works.

To turn it on, create the bot, set `discordToken` in `config.json` (or `DISCORD_BOT_TOKEN`), and restart. Then give each project a channel under **Settings → Discord**, or in `channels`. When a token is set and Discord refuses it, Grok Work does not start.

To turn it off, empty the token and restart. Sessions that began in a thread go on in the web app, and `channels` stays for later. [Login with Discord](login.md) does not need the bot, but then `discordClientId` must be set.

## Create the bot

1. Open [Discord Developer Portal](https://discord.com/developers/applications) → **New Application**.
2. **Bot** → **Add Bot** → copy token.
3. Under **Privileged Gateway Intents**, enable **Message Content Intent** (required). Leave Server Members / Presence off unless you change the code.
4. **OAuth2 → URL Generator**: scope `bot`; permissions: View Channel, Send Messages, Manage Messages, **Pin Messages** (brief card), Attach Files, Read Message History, Create Public Threads, Send Messages in Threads. Or use **Add the bot to a server** under **Settings → Discord** (same permissions). Pinning is a separate permission from Manage Messages.
5. Invite / re-authorize the bot so those permissions land on its role (changing the URL alone does not upgrade an already-joined bot).

If you see `websocket: close 4014: Disallowed intent(s)`, the bot is requesting a privileged intent that is still off in the portal — turn **Message Content Intent** on and restart.

## Try it

In a channel that is mapped to a project:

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

## Commands

The channel decides the project (inside a thread, its parent channel). Users cannot switch projects in chat. Only members of the project can use the bot there. Use the slash when a command has text after it.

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
| `@Grok /board [running\|queued\|waiting\|stale\|active\|label\|all]` | Team activity board for this channel’s project |
| `@Grok /board cases` | The project’s cases by phase, closed ones too |
| `@Grok /link #N` · `/link ENG-123` | Bind GitHub, Linear, or ClickUp tickets (the last two only when enabled for the project); `/link fix …` stores **Fixes**; `/unlink`; `/link clear` |
| `@Grok /claim` | Take ownership of this thread |
| `@Grok /hand-off @user` | Transfer ownership and post a short hand-off card (owner, co-owner, or project admin) |
| `@Grok /reset` | Forget the conversation, clear the queue, and remove this thread’s git worktree (owner, co-owner, or project admin). Cancel a running task first. The session stays in the web app as abandoned |
| `@Grok /cancel` · `/stop` | Stop the in-progress run (owner, co-owner, or project admin; queued follow-ups still run) |
| `@Grok /queue` · `/dequeue N` · `/cancel-mine` | List the queue; remove item N (your own, or any as owner, co-owner, or project admin); remove all of yours |
| `@Grok /watch` · `/unwatch` | Mention you when each run in this thread ends; stop that |
| `@Grok /start investigate\|fix\|explain\|plan\|operate <task>` | Set the mode and run. `/investigate`, `/plan`, and `/operate` are short forms |
| `@Grok /investigate <task>` | Look into something. No pull request and no direct ship |
| `@Grok /plan <task>` | Write a plan, which the bot files as a GitHub issue (needs a role that can ship) |
| `@Grok /operate <task>` | Operations only, such as deploys, GitHub Actions, and cherry-picks. No code edits (needs a role that can ship) |
| `@Grok /fix-ci` | Fetch failing CI checks for this thread’s PR(s) and queue a minimal fix. Not for threads that ship directly |
| `@Grok /comments` · `/address` | List unresolved PR review comments; queue a run to address them |
| `@Grok /review @user [#N\|PR URL]` | Ask a project member for a team review. Somebody who linked GitHub under **Account** also gets a review request there |
| `@Grok /verify [name]` | Run the checks of `.grokwork/checks.yaml` on this thread’s files, without an agent |
| `@Grok /sync` | Merge the main branch from origin into this thread’s branch |
| `@Grok /checkpoint [label]` | Save the worktree as a local checkpoint |
| `@Grok /undo` · `/restore <id> [force]` | Go back to the last checkpoint, or to one you name. Without `force`, it refuses when there are uncommitted changes |
| `@Grok /case` · `/escalate` · `/answer` · `/customer-update` · `/close` · `/reopen` | Support cases, see the [support case guide](support-case-guide.md) |
| `@Grok <task>` + attachments | Download files for Grok to read (logs, screenshots, patches) |
| Reply to a message with `@Grok <task>` | Include the referenced message text + attachments (e.g. image, then ask Grok) |

What a person may do depends on their [role on the project](roles/README.md). With a role that cannot ship, a plain task becomes an investigation.

A new task is refused when no task model is set in Settings, or when the project has reached a spending limit that stops work.

## While it runs

While a task is running, the bot updates the status message every few seconds with elapsed time, **phase chips** (ship: `read → edit → test → PR`/`ship`; investigate: `read → dig → report`; explain: `draft`; plan: `read → draft → file`; operate: `read → check → run`; bold = current, ✓ = seen), and a short thought/tool activity snippet. Assistant text streams into the thread: a live message shows the **latest** text (tail window), Discord edits run in the background so they never hold up the agent, and when a reply outgrows one Discord message the bot seals that message and continues in a new one (finish does not re-post sealed chunks). Typing is pulsed while streaming. Use `/cancel` (or `/stop`) in that thread to stop the agent (the live stream is finalized without a stuck “streaming…” footer). Follow-ups sent while a run is active are queued in order (max 5) and start automatically when the current run finishes; the bot replies with `Queued (#N)`.

**Buttons:** the live status has **Cancel**. The done message and `/status` have **Continue** (opens a form), **Reset** (asks first), and **History**. **Open on Web** is there too when `webPublicBaseURL` is set. The same ownership rules apply as for the text commands.

**When a run ends:** the bot mentions the person who started it when it failed (`notifyOnDone`: `errors` is the default; also `always`, `long_only`, and `never`), and always mentions people who used `/watch`.

## Thread ownership

The first `@Grok` author on a thread becomes **owner** (stored on the session). Any member of the project may still queue tasks. `@Grok /cancel` and `@Grok /reset` require the owner, a co-owner, or a project admin (a member of a team whose capability template grants `adminProject`). Discord channel permissions no longer grant anything — authorization is per project, not per guild. Any member can take ownership with `@Grok /claim`; the previous owner stays as co-owner, and other co-owners are dropped. `@Grok /hand-off @user` has the same rule as `/cancel`. It transfers ownership and posts a short card (goal, status, PR, queue). Unowned legacy sessions stay open for cancel/reset until someone claims or the next task sets an owner.

## Continuity brief

Each thread keeps **one editable (and preferably pinned) brief card** with sticky goal, recent done turns, what’s left (queue/CI/PR), branch, PR links, key changed files, and open questions scraped from the last assistant reply. It refreshes after each run that can change code and was not cancelled, on `@Grok /hand-off`, and on `@Grok /brief`. Goal defaults to the first task prompt; override with `@Grok /brief goal <text>`. Pinning needs **Pin Messages** for the bot (card still updates without pin). Manage Messages alone is not enough — Discord split pin into its own permission.

## Lifecycle labels

Each thread has a label `open → in_progress → blocked → needs_review → done | abandoned` (empty = open). Auto: first task → `in_progress`; ready (non-draft) open PR → `needs_review`. Draft-only PRs stay `in_progress`. Merged/closed PRs do **not** auto-set `done`/`abandoned` — mark those yourself with `@Grok /label done` (or in the web app), or `@Grok /close` for cases. The agent can also mark its session done or abandoned at the end of a reply, and a direct ship marks it done. `@Grok /label blocked` (etc.) sets a **manual** label and pauses auto until `@Grok /label auto`. Shown on `/status`, brief, and hand-off.

## Team activity board

`@Grok /board` lists non-terminal threads for **this channel’s mapped project**, grouped by **activity**: **running** (an agent works), **queued** (follow-ups waiting), **waiting on human** (blocked / needs review / changes requested / CI failing), **stale** (no session activity for `boardStaleDays`, default 3), and **active** (everything else). Filter with `/board waiting`, `/board stale`, lifecycle label (`/board needs_review`), or `/board all` (includes done/abandoned). An optional digest posts a card for all projects to one channel, first a few minutes after the bot connects and then every 24 hours. Set the channel under **Settings → Discord** (`boardDigestChannel`).

## Issues and tickets

Tasks that mention `#42`, `owner/repo#42`, a GitHub issue URL, or (when Linear or ClickUp is enabled for the project) identifiers like `ENG-123` are bound on the session (max 5). Close-intent wording (`fix` / `closes` / `resolve` near the ref) stores **Fixes**; otherwise **Refs**. `@Grok /link #42` or `/link ENG-123` (or `/link fix …`, full issue URL) binds manually; `/unlink …` and `/link clear` remove. Bound tickets appear on `/status`, brief, and hand-off; Discord thread titles get a `#N` / identifier prefix when retitled; the agent is told to add PR body lines (`Fixes #N` / `Refs #N` or Linear identifiers). PR titles and the first line of commits never have a GitHub number, because GitHub shows the PR's own; Linear and ClickUp ids do go in the title, since those tools look for them there. Binding is one-way into the session (no push of state back to GitHub/Linear except via normal PR body conventions / Linear’s own GitHub integration).

## PR status cards

After a run, the bot resolves **all** PR URLs in the reply plus the worktree-branch PR (`gh pr list --head`), stores them on the session (multi-PR / multi-repo supported), and keeps **one editable status message per PR** (state, checks, review, link). Open PRs are polled about every 90s. On transitions (approved, changes requested, CI green, merged/closed) the poller posts a short **PR event** line in the thread. When a tracked PR is merged, the bot also posts to the project’s channel. Worktree cleanup runs only when **all** tracked PRs are merged or closed (and the thread is idle); the session entry is kept so PR links and final state remain on the sessions UI. `@Grok /status` lists every tracked PR.

## Completion summary

After a run that can change code and was not cancelled, the bot posts a **Summary** card with branch/SHA, base (`origin/main` / `main` / …), `git diff --stat` rollup, name-status file list (capped), optional **risk** paths (migrations, auth, deploy, secrets, …), and PR link when known. No extra model call — pure git. Override globs with optional config `riskyPathGlobs` (omit = defaults; `[]` = disable risk flags). Skipped when there are no commits ahead of base and no dirty files.

## CI triage

While a thread has open PRs, the poller watches checks **per PR**. On failure it posts a **CI failed** digest once per head SHA (per PR) and suggests `@Grok /fix-ci`. That command queues a fix for all currently failing tracked PRs (or one if only a single PR is red). Optional `"autoFixCI": true` auto-queues a fix (default **off**); `"autoFixCIMax"` caps auto attempts **per PR** (default 2).

## Attachments

Files on the `@Grok` message are downloaded to the server, and the agent is told where they are. Limits: 10 files, 25 MiB each, 50 MiB total. A mention with only attachments (no text) still starts a task.

## Replies

If you **reply** to another Discord message when tagging Grok (e.g. someone posts a screenshot, then you reply `@Grok what's wrong?`), the bot includes that referenced message’s text and downloads its attachments as well. A bare `@Grok` reply (no extra text) still starts a review task.
