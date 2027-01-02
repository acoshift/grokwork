# TODO

Feature backlog for **Grok Work** (`grokwork`): coding agents for a team, used in the web app, mostly on a phone. Discord is optional.

Order is suggested priority, not a commitment. **Code on `main` wins** if this file and a design doc disagree.

**In Discord:** keep **@Grok + text commands**. Native slash commands stay demoted (see Later) — registration is guild-wide by default and needs channel-permission sync to avoid showing in unmapped channels.

**Related:** `docs/design-agentic-team-runtime.md` (rev 7 status), `docs/roles/`, `docs/support-case-guide.md`, `docs/design-per-user-github-identity.md`, `docs/design-agent-sandbox.md`, `docs/design-web-primary.md`.

---

## Design principles (team workflow)

1. **One session = one worktree (per repository) = one branch = one agent conversation** — collaboration metadata wraps that, does not split it.
2. **Bot owns deterministic git/gh; Grok owns judgment** (fix, address review, investigate).
3. **Human authority is explicit** — owner, optional gates; model does not vote, and merges only as a project-agent chat carrying out what its person asked, with their `merge` capability.
4. **Queue is a social object** — authors and intents visible, not an opaque buffer.
5. **Pins/cards over chat archaeology** — one updated status/brief beats perfect history search.
6. **Prefer `gh` + session fields** over new infrastructure.
7. **Never merge on the bot's own initiative** — a person merges, from the PR page or through their project agent, and the background job waits for checks.
8. **The web app comes first** — a new feature is complete without Discord, which gets notices. In Discord, commands are `@Grok /…`; slash only if channel-scoped visibility is solved.

---

## Done

### Core bot / Discord

- [x] Channel → project mapping, per-project allowlist, thread sessions
- [x] Commands: `/help`, `/projects`, `/reset`, `/status` (mention + text parse)
- [x] Grok-named Discord thread titles; hide local project paths from Discord
- [x] Live progress + `/cancel`; attachments + reply context into prompts
- [x] Per-thread git worktree isolation; idle worktree TTL + idle repo fetch
- [x] Stream Grok output; queue when busy (max 5)
- [x] **Queue social object** — author + intent; `/queue`, `/dequeue`, `/cancel-mine`; same user may queue multiple follow-ups (thread cap 5)
- [x] Thread ownership & hand-off (`/claim`, `/hand-off`); cancel/reset owner/co/mod
- [x] Continuity / brief card; labels + lifecycle; `/board` (activity + **cases**)
- [x] Issue binding (GitHub + Linear L1 bind/prompt); PR multi-card + poller + CI triage + `/fix-ci`
- [x] Run action bar (Cancel · Continue · Reset · History)
- [x] Phase chips / activity from session updates

### Modes, Safe Team, IDE-free (Waves 1–2)

- [x] Session **Mode** (`investigate` / `explain` / `fix` / `case`) + RunPolicy hard gates
- [x] Capabilities + **SafeTeamMode** + templates + project config UI
- [x] Layer A Grok child env (denylist / strip secrets; omit GH when !ship)
- [x] `/start` presets; freeform inherits mode; half-fix coerce to investigate
- [x] Checkpoints `/checkpoint` `/undo` `/restore` (local refs, K8 checklist)
- [x] `/verify` + session last-verify panel (the project setting **verifyCommands** is removed; checks come from `.grokwork/checks.yaml`)
- [x] `/sync` (fetch + merge origin primary)
- [x] Decision cards (`DECISION:` → Discord buttons → OpenQuestions)
- [x] `/comments` + `/address` (unresolved review threads → address run)

### Support / cases (Wave 3)

- [x] Discord `/case` lifecycle: investigate, escalate, answer, customer-update, close
- [x] Web cases board, create case, session case panel, phase POSTs, overview case counts
- [x] Ship board “from case” badge; keep case sessions after terminal PR cleanup (as shipped)
- [x] Role docs (`docs/roles/`); support case guide (`docs/support-case-guide.md`)
- [x] Real-project smoke of support + eng paths (ops)
- [x] **Case SLA** — per-project, per-severity `firstResponseMinutes` / `resolutionMinutes`; breach computed at render time (never stored), board badge + `?sla=breached` filter, `answered` pauses only the resolution clock, reopen restarts the round
- [x] **SLA notifications** (`docs/design-sla-inbox-notifications.md`) — one notice for each deadline that a case misses, to its owner, co-owners, engineer, and watchers

### Web UI (selected)

- [x] Project-first shell; ship board; sessions; worktrees; config; web login, on by default
- [x] **Multi-provider login** — Discord, Google and GitHub behind one `oauthStart`/`oauthCallback` pair (`GET /auth/{provider}`); a button renders only for a provider holding **both** credential halves, and the same predicate gates the route, so a hidden button is never the only gate. Identity is the provider's immutable subject (Google `sub`, GitHub numeric `id`) under a per-provider namespace (`google:` / `github:`); Discord's actor id stays bare. Credentials at `webAuth.providers.<p>.{clientId,clientSecret}` with a secret-only env fallback
  - [ ] No admin UI for provider credentials — `webAuth.providers` is hand-edited in `config.json`; `/config` neither shows nor edits it (deliberate: it would be the first place the web UI renders a client secret)
- [x] **Account linking** (`/account`, `internal/identity`) — one person can bind several logins to one account; any signed-in user may link/unlink their own (no capability gate). Architecture is **canonical-at-mint**: an actor id is resolved to its account where it is *born* (`web.oauthCallback`, `bot.actorFromUser`), so every existing comparison — `config.SameActor`, plain `==` on the run cap, map keys in `webUsers`/inbox/spend — keeps working untouched. Alias awareness was deliberately **not** added to `SameActor`. Linking absorbs the alias's grants/ownership (`config.RewriteActorID`, `sessionstore.RewriteActor`) and cannot activate a dormant `capabilityByUser` entry; unlink is refused when it would leave no mintable login. Link start is `POST /account/link` (CSRF + session-bound state cookie), never a GET
  - [ ] No account **merge** — linking a login that is already an alias, or that is itself an account with aliases, is refused rather than merged. Two people who each built up history under separate logins cannot be combined
  - [ ] Grants must name the **account**, not an alias, and nothing in the roster UI flags an allowlist/team entry that names an alias and therefore can never match
- [x] Start task web; session continue / cancel / reset / label / goal / claim
- [x] Issues / Linear list / commits / PR detail / diff review / team PR reviews
- [x] Bulk fix, commit-review-as-session, markdown bodies, live SSE regions
- [x] **Search** (`/search?q=`) over cases, sessions, tracked PRs/issues and one project's recent commits; exact case key redirects; visibility applied before ranking; per-kind caps printed on the page
- [x] **Spend** (`/spend`, `/projects/{p}/spend`, session strip) from per-turn token usage in `internal/history`, priced against `config.modelRates` — tokens always, dollars only where the rate table is complete
- [x] **Cross-project deploy board** (`/deploys`) — pure read of the run store, bounded scan, says so when clipped
- [x] **Real GitHub reviews** (`POST /prs/…/github-reviews` → `gh pr review`), kept a separate route and rail action from the grokwork-local team verdict and the agentic review
- [x] **Audit reader UI** (`/audit`, web admins only) — newest first, with filters by person, project, kind of action, result, and dates; bounded reads that say when a search stopped early
- [x] **Spending limits** (`projects.<name>.spendLimit`) — a monthly limit in dollars for each project: only warn, or stop new agent work. Notices at 80% and 100%, and once a month when a model has no price
- [x] **Messages between people** (`docs/design-messages.md`) — write to colleagues from the inbox, or from a session, case, pull request, or issue; hand work over with an offer they accept or decline; agents send when asked, always marked as an agent
- [x] **Messages: attached files, search, and a reminder when nobody answers** (2027-01-02)
- [x] **Add and remove models in Settings** (`models`) — one list that web admins control, the models that Grok Work comes with too. New ones come from what the Grok or Gemini program offers, or are typed, and each effort is tested before it is added
  - [ ] A run's cost is known only at its end, so runs that are going on can take a project over its limit
- **The iOS app is deprecated** (2027-01-02): push needs a paid Apple Developer account. The phone design of the web app takes its place, and nothing new goes into `ios/`
- [x] **Push notifications from the web app**: the same notices as the inbox, on each device where a person turns them on, with a test button. Works for a web app on the iPhone Home Screen and needs no Apple Developer account
  - [ ] Delivery to a real iPhone is not tested yet
- [x] **Quick view of files** in the web app: PDF, pictures, text, Markdown, CSV, sound, and video open over the page, on an iPhone too

### Linear L1

- [x] Parse/bind `ENG-123` / URLs; GraphQL resolve; session fields; `/link`; prompt + PR identifier convention
- [x] Per-project Linear config (+ env key suffix)

---

## Next up (planned 2026-12-29)

Agents finish work faster than people pick it up, so this list is about the time between "agent done" and "merged". In order.

### N1. Ready to merge, with a merge queue — **shipped 2026-12-29**

- [x] **Today: Ready to merge**: every pull request of the project that only needs a person to merge it, imported ones included, with a Merge button (not on a phone, where the pull request page has it)
- [x] **Inbox item and iOS push**, once per head commit, to the people who worked on it
- [x] **Old open PRs**: no commit or run for two weeks. Off the ready list, with their own filter on the ship board
- [x] **Merge queue**: one merge at a time per repository and base branch. Ready ones first, one conflict fix at a time, stop a merge, and a notice when a merge fails
- [x] **Test again before each merge**: a project setting, off by default
- [x] **The ready notice for every PR in a project**, not only a person's own: each person's own switch, off by default, under the bell on the project's Ship page
- A person still merges (design principle 7)

### N2. Quick review of every PR — **shipped 2026-12-29**

Two reviews with separate models. The **deep review** is the agent review: a person starts it, it uses `reviewModel` with a high-effort model, and it is for code that must not go wrong, such as money paths. The **quick review** runs by itself.

- [x] `quickReviewModel` with backups, and a switch per project. It never uses the Tasks or deep review models
- [x] One call without tools, so it cannot push, comment, or merge, whatever the PR's text says
- [x] The result on the PR page, the Ready row, and in the ready notice: what changed, what to check, and the findings. They block nothing
- [x] It suggests a deep review for a change under the project's sensitive paths, or when the model thinks so
- [x] Two tries per commit and 15 automatic looks per PR
- [x] **Fix findings**: one button sends them to the session that worked on the PR
- [x] **Does a person have to read it?** (2027-01-01): can merge without review, take a quick look, or needs a review. Fixed rules first, and the model can only be stricter. Tried on 837 merged PRs: the rules alone leave 34 green, mostly because few projects run tests in their checks
- [x] **Deep review beside it** (2027-01-02): it starts and shows its result on the PR page like the quick review, not as a session, and agents on the user MCP read the same result
- [ ] After a few weeks, count how many green PRs needed a fix or a revert. Only then talk about merging them without a person, as a switch per project

### N3. Scheduled sessions — **shipped 2026-12-29**

- [x] A schedule per project: task, mode, model, hour, day, week, or month in a time zone. It runs with the access of whoever saved it last
- [x] A run missed while the bot was down starts as soon as it is back. Several missed runs start only one
- [x] The start is written down first, so a restart does not run it twice
- [x] Skip a run while the last one is still going
- [x] Spending limit per month, Run now, Pause, and an audit event for each start
- [x] The owner's role, project access, and capability are read again at every run
- First uses: dependency updates, a weekly security review, a regular data report

### N4. Fewer conflicts — **shipped 2026-12-29**

The merge queue fixes each conflict once. This is about having fewer of them.

- [x] Warn when two active sessions of a project change the same files, on the session page and in the agent's prompt. A test merge says whether they conflict
- [x] Today lists every PR of the project that conflicts, with a Resolve button. The ship board has a filter for them
- [ ] Tell an agent that is running now. It learns of other sessions only when its run starts

### N5. Error watch — **shipped 2026-12-29**

- [x] A switch per project, off by default. Sources are read every 10 minutes, and every 2 minutes for an hour after a deploy
- [x] One read-only investigation per new error, up to a daily limit, with the access of whoever turned it on. The cause goes to the inbox, and the error's page has it with a Fix button
- [x] A new error shows the deploy it came after and the PRs that were new in it, and the PR's page shows the error
- [x] A source that does not answer for six hours is told to the owner
- [x] Deploys through GitHub Actions (2027-01-02): the settings name the workflows, one for each environment, and their good runs count like grokwork's own deploys
- [ ] An old error that comes back after it was resolved

### N6. Checks of pull requests on this server

In place of GitHub Actions for projects with many checks, and of self-hosted runners that go down. Image builds and deploys stay where they are, and so do public repositories.

- [x] Step 1 (2026-12-29): a switch per project, `.grokwork/checks.yaml`, a fresh checkout per check, logs, limits for the machine, and cleanup. Results show only in grokwork
- [ ] Step 2: a week next to the checks of one busy project, and compare the results
- [x] Step 3 (2026-12-29): a second switch reports to GitHub as commit statuses. The ready list and the merge queue wait for them, and an auto fix gets the logs. A pull request may change its own checks file, and is marked when it does
- [x] Test the merge with the base branch (2026-12-29), as GitHub Actions does, and again in the merge queue when that branch moved
- [x] Projects without pull requests (2026-12-29): the checks run before each push and hold it back when one fails, and the pushed commit gets the results on GitHub
- [x] Results come from a GitHub App with its own name and logo (2026-12-30): one for all projects, or a project's own
- [ ] Check commits that people push to the main branch themselves
- [x] The Checks page of a project (2026-12-29) has everything: the switches, what each repository checks, and a button that has an agent write the file. Run checks on a session's page uses the same file
- [x] Step 4 (2026-12-29): agents run the same checks before they push (`checks_run`, `checks_get`), and fix what fails, at most 3 tries in one turn. The pull request takes over what passed on the same files
- [ ] Step 5: try Apple's `container` with real checks: speed of a cold and a warm build, disk use, and whether two containers can share a cache

### N7. Agents wake up on events — **shipped 2026-12-29**

- [x] The project agent, Grok Build agents, and webhooks hear when a pull request passes or fails checks, is reviewed, conflicts, merges, or is deployed, and the project agent also how its own merges and deploys end. `pr_wait` is for agents that nobody can wake
- [x] Next steps, 2027-01-02: a person tells the project agent what comes after something else ("when it is merged, start the next one"), and grokwork carries it out without a model. Its report turns still only read, because they read text that others wrote (`docs/design-project-agent-next-steps.md`)

### N8. Questions to the project agent — **shipped 2026-12-30**

- [x] `code_search` in every repository, and parts of a file with `code_read`
- [x] The operator role: the chat only reads and opens cases, answers in plain words, and never runs on Grok
- [x] Ten real questions on a big project, each answer checked against the code: every main answer was right. Some details were too general, mostly where one integration was taken for all of them, so the prompt now has a rule for that
- [x] Operators and investigators cannot merge or close a pull request on the web pages or through the user MCP either (2026-12-31)
- [x] The server refuses creating, commenting on, and closing issues, and commenting on pull requests, without `githubWrites` on the project (2026-12-31)
- [x] Runs that may not write to GitHub read it with `gh` through grokwork, without the host's login, and cannot push (2026-12-31)

### N9. Agents from outside read the code — **built 2026-12-31**

Plan: `docs/design-user-mcp-code-reading.md`

- [x] Step 1 (2026-12-31): the user MCP's guide names the code tools, `code_search` shows the lines around a match and searches other branches, `code_read` opens several files in one call, and a branch that does not exist is refused
- [x] Step 2 (2026-12-31): read-only login tokens, only for the user MCP
- [x] Step 3 (2026-12-31): search filters, an overview of a project's code, and the history of a file

### N10. Project secrets — **shipped 2027-01-01** ([design](docs/design-project-secrets.md))

Values that tests need, such as the address of a test database.

- [x] Step 1: secrets for sessions that change code and for checks, never shown again, and masked in replies, logs, and history
- [x] Step 2: say so when a value is in a commit, and hold back a direct ship
- [ ] Later, if somebody needs it: a check that names the secrets it wants, and secrets for one repository of a project

### Small ones

- [x] **Fill project memory from past sessions** (2026-12-29): a model suggests notes, and a person keeps, edits, or rejects each one. The rule that made agents save nothing is changed too
- [ ] Check in two weeks whether agents write notes by themselves now, and whether the notes are good
- [x] **Weekly summary** (2027-01-02): `/weekly` shows merges, time waiting for a person, rework, and spend for each project, and a notice every Monday for those who turn it on. Merge dates and merge waits are recorded from now on, so older weeks are incomplete. The iOS app does not have it
- [x] **Status of links** (2027-01-01): a link to a pull request, session, case, issue, deploy, or run shows what it is now, and a plain `#42` becomes a link when it is certain which repository it means. The iOS app and Discord do not have it
- [x] **Help while writing a message** (2027-01-01): `#` and Control-Space list pull requests, issues, cases, and sessions, and the agent suggests what to send next. The iOS app does not have it
- [x] **Queued and earlier messages** (2027-01-02): a message that waits can be changed by its author, and the up arrow, or a button on a phone, brings back what was sent before
- [x] **Skills with `/`** (2027-01-02): a list of the skills of the project and the server, and each works with Grok, Claude, and Gemini. The iOS app and Discord do not have the list
- [x] **Files with `@`** (2027-01-02): found by name or path, in every repository of the project and in its project files. The iOS app does not have the list

### On hold until someone needs them

These have little or no use so far: more case and SLA features, checkpoints (`autoCheckpoint`), Discord slash commands, and Linear L2 to L4.

---

## Earlier backlog

### 1. Attribution trailers (Tier A) — **shipped**

See `docs/design-per-user-github-identity.md` Tier A. **Host still pushes/opens PRs.**

- [x] ~~Discord user → GitHub login map (`config.discordUserGitHub` + web Config UI)~~ — **removed**. Replaced by a link the person *proved* by signing in with GitHub at `/account` (`internal/identity`, `Store.GitHubFor`), keyed on the account rather than a snowflake. `config.Load` warns naming the ignored ids; an unlinked user gets no trailer, exactly as an unmapped one did
- [x] Ship prompt trailers + Co-authored-by; PR footer: display name + optional `@login` + session id (no Discord snowflake / thread jump link in human-visible text). Trailer email is `<numericID>+<login>@users.noreply.github.com` — GitHub matches the numeric id, so it survives a rename and leaks no personal address
- [x] Web comment prefix “On behalf of @login …” when linked
- [x] `/review @user` → formal GitHub review request when linked (`gh pr edit --add-reviewer`)
- [ ] The cached GitHub handle expires after 30 days and can only be re-proved by a **GitHub** sign-in; a Discord-only user who linked GitHub once silently stops being mentioned (the trailer email still works). `/account` asks for a GitHub sign-in on that row, but nothing pings them

### 2. Team DX — daily notifications — **shipped**

- [x] **Watchers** — `@Grok /watch` / `/unwatch`; mention once on complete/fail
- [x] **Notification hygiene** — `notifyOnDone: never | errors | always | long_only` (author @mention policy; Config → Run notifications)

### 3. Governance depth — **partial**

| Item | Status |
|------|--------|
| Web auth + feature flags + project visibility | **Done** — login is on by default (Discord / Google / GitHub, each gated on having both credential halves) and can be turned off; people link their logins at `/account`. Provider credentials are hand-edited in `config.json` |
| Per-project **teams** replace Discord roles | **Done** — `projects.<name>.teams` grants access *and* capabilities; `allowedRoleIds` / `capabilityByRole` removed, the Discord mod bypass for `/cancel` `/reset` with them. A named-but-unresolvable capability template fails closed (it used to fall through to *builder*) and `Load` warns for every dangling reference |
| Layer A env filter | **Done** |
| Layer B full env allowlist (per-project / host flag) | **Not started** |
| Audit log (web mutations, case/session actions) | **Done for the command surface** — both web mutations and every Discord command, denials included, in one `audit.Event` shape with `detail.source`; run dispatches record which affordance started them. **Still not a tool/run trail:** individual tool calls, file writes and model output are not audited. Web admins read the log at `/audit` |
| Rate limits + concurrency caps | **Done** — `maxConcurrentRuns` (host) + `maxConcurrentRunsUser` (per actor), checked outside the thread lock, not charged to same-thread follow-ups; case-investigate now goes through the same start rate limit as Fix and bulk Fix costs N |
| Crash-safe state writes | **Done** — `config.json` and `sessions.json` write tmp+fsync+rename+dir-fsync; the session store hands out deep copies so callers cannot alias (or race) its backing slices |
| OS sandbox for Grok children | **Design only** — `docs/design-agent-sandbox.md` |

### 4. Team DX leftovers — **partial / open**

- [ ] **Discord `/review` depth** — optional `#code-review` radar (formal GH review-request via map is shipped)
- [ ] **`/rerequest` / re-review** after address (if still desired)
- [ ] **Path scope (monorepo)** — `/scope api/`; warn if diff escapes
- [ ] **Project conventions blurb** — config or repo `GROK_DISCORD.md` (capped); `/conventions`
- [ ] **Worktree fleet in Discord** — `/worktrees` list (web worktrees page already exists)
- [ ] **autoCheckpoint** before fix runs (opt-in)

### 5. Linear L2+ (still open)

- [ ] L2 — Discord thread attachment on Linear issue; refresh on run/PR; optional complete comment; `/linear comment`; optional `/linear new`
- [ ] L3 — inbound Linear webhooks → Discord notify / brief refresh
- [ ] L4 — Linear Agent (Developer Preview; later)

### 5b. Deploy pipeline (manual) — **shipped**

Replaces GitHub Actions for **deploys only** (not CI). See `docs/design-deploy-pipeline.md`.

- [x] In-repo `.grokwork/deploy.yaml`, read from the deployed SHA; per-env pipelines + step `envs` filter
- [x] Per-project policy + per-environment credentials in `config.json` (masked, redacted in logs)
- [x] Step runner: own process-group kill path, env allowlist, log redaction, head+tail log cap
- [x] Trigger / cancel / run page / live log; `deploy` SSE domain
- [x] FIFO queue per service+environment; restart recovery (never auto-resumed)
- [x] Redeploy a past commit (the phase-1 rollback story); Discord notice with inbox fallback
- [x] `kubectl` and `gcloud` settings of its own for each run, so that deploys cannot switch each other's cluster
- [x] Several services at once, at one commit and with one notice; over the host's cap a deploy waits
- [ ] Automatic triggers (push / cron / merge) — explicit non-goal for now

### 6. Safety beyond minimum

- [ ] Tiered tool policy (safe auto / notify / Discord approve)
- [ ] Secrets hygiene (redact stream/history; high-entropy pre-push warn)
- [ ] Push/PR gate modes (`auto | propose | owner-only`)
- [ ] Plan → approve → implement preset + buttons

### 7. Wave 4 power (deferred)

From `design-agentic-team-runtime.md` — only after gates proven:

- Conflict clinic after `/sync`
- Ephemeral previews / investigate sandboxes
- SafeOps runbooks; multi-env policy
- Voice → task; “needs you” personal feed
- `/fork-fix`, case reopen / `/detach-case` (explicit non-goals for Wave 3)

---

## Later / nice-to-have (P2)

### Native Discord slash commands (demoted)

- Guild-scoped commands + **channel permission allowlist = `config.channels`**
- Re-sync on map change; handler still rejects unmapped channels
- Mention path remains primary

### Other

- [ ] `/model` or per-channel model override
- [ ] Cross-thread dedupe + link related threads
- [x] Worktrees in several repositories of a project (`docs/design-project-repos.md`)
- [ ] Searchable `/history` in Discord + fork-continue
- [ ] Message context menu: **Ask Grok…**
- [ ] Dual-control for blast-radius config changes
- [ ] History retention TTL
- [ ] Split PR by scope (`/split-pr`)
- [ ] Optional human push approval after local commits
- [ ] True per-user GitHub write identity (**Tier B** — large; after Tier A)

### Engineering / Discord library

**Stay on `discordgo` for now.** Do not migrate until a real trigger (API break we cannot patch). Prefer [disgo](https://github.com/disgoorg/disgo) if migrating. Own lagging permission constants locally.

---

## Suggested build slices (updated)

| Slice | Status | Outcome |
|-------|--------|---------|
| **A. Multi-person basics** | **Done** | Ownership, claim/hand-off, queue social |
| **B. PR-aware thread** | **Done** | PR cards, completion, CI triage, timeline |
| **C. Safe team mode** | **Mostly done** | Caps/modes/env Layer A + **attribution Tier A** + **per-project teams** + command-surface audit + concurrency caps shipped; **Layer B env allowlist and a tool/run-level audit trail remain** |
| **D. Team artifacts** | **Mostly done** | Brief, labels, board, action bar, watchers/notifyOnDone, case SLA badges, spend report; SLA notifications and spending limits done |
| **E. Review loop** | **Mostly done** | Issue bind, `/comments`+`/address`, map→GH review request; radar optional |
| **F. Support / cases** | **Done** | Discord + web case lifecycle |
| **G. IDE-free (Wave 2)** | **Done** | Checkpoint, verify, sync, decisions |
| **H. Linear bridge** | **L1 done** | L2–L4 open |
| **I. Slash (optional)** | Open | Channel-scoped registration |
| **J. Sandbox / Tier B identity** | Design | Separate trains |

---

## Explicit non-goals (for now)

- Multi-agent debate or multiple Grok processes per thread
- In-chat project switching (channel map stays source of truth)
- Replacing GitHub PR review / branch protection
- Bot auto-merge (unless a future role-gated design lands)
- Full Linear/Jira field-level two-way sync
- Replacing Linear’s native GitHub PR status automation
- Multi-tenant hard isolation between hostile coworkers
- Auth-heavy **public** web app (the web app stays on a private network)
- Slash commands that appear in every channel of the server
- Reusing Go's test results or compiled code between checks (decided 2027-01-02). Go keeps a passed result when a file outside the module or a file that another program reads changed (both tried), and it does not know about databases either, and a check that passes wrongly is worse than a slow one. Compiled code alone would be safe, but it needs the same folders again and again: runs at the same time kept apart, and cleanup after a crash. A new folder for each check is simpler. For a slow check: split it, give it `paths`, or try `GOFLAGS="-trimpath -count=1"` in the project's own script (not tried here, and it can break tests that look up where their own file is)
