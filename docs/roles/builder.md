# Role: builder

**Capability template** for engineering.  
Builtin flags: `investigate`, `startSessions`, `githubWrites`.

`CanShip()` is true (start + github writes). This is the usual role for engineers. Members without a role get it too while Safe Team Mode is off.

**Not** included on the builtin: `draftCustomerReply`, `fileEscalation`, `approve`, `merge`, `adminProject`.  
Escalation and customer-draft gates still succeed for builders via **builder-class** rules (`startSessions` / `githubWrites` count as escalate/draft-capable for case commands).

---

## Who this is for

- Software engineers implementing fixes  
- Anyone who should open PRs (or direct-ship when the project allows) from Discord/web sessions  
- Eng roles that must be **mapped before Safe Team Mode** is enabled on a shared project  

---

## What they can do

- Start **fix** sessions: **New session** in the web app, freeform `@Grok <task>`, `/start fix <task>`  
- **Choose the model** of a session they start in the web app (not in Discord)  
- **Plan** and **operate**: `/plan`, `/operate`  
- **Investigate** and **explain** without shipping: `/investigate`, `/start investigate|explain`  
- Commit on the thread branch, push, open PRs via the bot’s eng contract (PR mode)  
- **Direct ship** when the project/session is in No-PR / direct-to-primary mode (the bot ships after the checks pass)  
- **Merge and close** pull requests, comment on and close issues, and file GitHub reviews in the web app, when the server’s flags are on  
- Make **schedules**, deploy to environments without a special requirement, cherry-pick, and revert  
- `/fix-ci`, `/address` (review comments), `/sync`, `/checkpoint` (ship-class)  
- `/verify`, `/comments`, `/link`, `/review @user`, labels, board  
- On **cases** (after escalate or while collaborating): implement in phase `fixing` with ship policy when caps allow  
- Escalate / answer / customer-update on cases via builder-class gates (even without the draft/escalate flag bits)  
- Claim ownership, queue tasks, cancel/reset when owner/co-owner/project admin  

---

## What they cannot do

| Action | Notes |
|--------|-------|
| Merge by telling the **project agent** | Needs the `merge` flag, which only **admin** has. On the pull request’s page a builder can merge |
| Merge from Discord | There is no command for it, and the agent in a session never merges |
| Change settings, secrets, or spending limits | Needs the **web admin** role |
| Deploy to an environment that requires approvers, project admins, or people who can merge | Needs that flag |

`requestChange` is reserved: nothing checks it yet.

---

## Primary Discord commands

Always `@Grok …` first.

| Command | Purpose |
|---------|---------|
| `@Grok <task>` | Freeform fix (empty mode + ship caps → fix policy) |
| `/start fix\|investigate\|explain\|plan\|operate <task>` | Explicit mode |
| `/investigate <task>` | Read-only dig |
| `/fix-ci` | Queue CI fix on PR branch |
| `/address` | Address unresolved review comments |
| `/sync` | Merge origin primary into thread branch |
| `/checkpoint` · `/undo` · `/restore` | Local git checkpoints |
| `/verify [name]` | Run the checks of `.grokwork/checks.yaml` |
| `/comments` | Unresolved PR review comments |
| `/link` · `/unlink` | Bind GitHub, Linear, or ClickUp tickets |
| `/review @user` | Request team review |
| `/status` · `/brief` · `/board` · `/label` | Continuity |
| `/claim` · `/hand-off` · `/cancel` · `/reset` · queue cmds | Ownership / lifecycle |
| Case cmds when collaborating | `/escalate`, `/answer`, `/customer-update`, `/close`, `/reopen`, `/board cases` |

Full help: `@Grok /help`. Case detail: [support-case-guide.md](../support-case-guide.md).

---

## In the web app

With the web role **member** or **admin**, and the server’s feature flags:

| Feature flag | What it allows |
|--------------|----------|
| `startSessions` | Start and continue sessions, fix issues and tickets, address CI and reviews, deep and commit reviews, cases, schedules |
| `githubWrites` | Create, comment on, and close issues; comment on and close pull requests; GitHub reviews; start workflows |
| `merge` | Merge a pull request (`webMergeMethod`, squash by default) |
| `prReviews` | Team reviews: give, request, cancel |
| `deploy` | Deploys |
| `storage` | Upload and delete stored files |
| `projectAgent` | The project agent, which can also start work |

Also: **Ship**, **Sessions**, **Commits**, **Code**, **Issues**, **Linear** and **ClickUp** (if enabled), **Memory**, **Worktrees**, and **Spend**. With login on, they can write to colleagues and offer them a session.

Project visibility: they must be a member of the project, directly or through a team (web **admin** sees all projects).

The role is the same on the web and in Discord: the one given directly plus those of every team they are in.

---

## Typical workflow

1. In an eng channel (or escalated case thread):  
   `@Grok Fix null deref in checkout webhook when Stripe omits order_id`
2. Bot creates/uses thread + worktree, runs Grok, opens PR (PR mode) or prepares direct ship.  
3. Watch checks; on failure: `@Grok /fix-ci` or freeform follow-up.  
4. Review loop: `@Grok /comments` → `/address` as needed.  
5. Human merges on GitHub (or on the pull request’s page in the web app).  

**From a support case:** support escalates; eng in the same thread:  
`@Grok /start fix …` or freeform with ship caps while phase is `fixing`.

---

## Common errors

| Bot says… | What to do |
|-----------|------------|
| It investigates and opens no PR | The role lacks `githubWrites` (such as investigator) — an admin must give the role `builder` |
| “You're not allowed to start fix tasks…” | The role cannot ship |
| “You're not allowed to `/sync` (need builder caps or thread control).” | Not CanShip and not thread owner/co-owner/project admin |
| “You're not allowed to `/address`…” | Same as sync |
| Demoted after Safe Team Mode on | No role → default investigator — put them in a team with the role Builder, or give it directly |
| Web: 404 “not found” | The feature flag or login is off |
| Web: 403 “forbidden” | The web role is **viewer** only, or the project role does not allow it |

---

## How an admin assigns this role

1. In the project’s **Settings → People**, put engineers in a **team** with the role **Builder** (that gives access too).  
2. For one person, add them as a member with that role.  
3. Turn on **Safe Team Mode** only **after** engineers have a role.  
4. Optional: leave **General → Start in** on **Standard** for eng projects; use **Case** only for support projects.  
5. For web-first eng: a `builder` team membership is enough — it grants login, project visibility and ship caps in one place.
