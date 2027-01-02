# Role: investigator

**Capability template** for support and customer success.  
Builtin flags: `investigate`, `draftCustomerReply`, `fileEscalation`.

Under **Safe Team Mode**, unmapped allowlisted users default to this template (unless the project’s default template is changed).

---

## Who this is for

- Customer support / success / CS triage  
- Anyone who should dig into product behavior and write customer-facing answers **without** shipping code  
- Default “safe” persona when Safe Team Mode is on  

You need to be a member of the project, directly or through a team. For Discord, a channel must also be mapped to it.

---

## What they can do

- Open support **cases** (`/case`) when they have investigate (or escalate/start) caps  
- Run **investigate** / explain-style work (no PR, no push to primary); investigate may use diagnostic shell (`psql` SELECT, logs, health checks) under an investigation-only prompt — not for mutating systems  
- Freeform messages on cases promote into investigate without shipping  
- Draft sanitized **customer updates** (`/customer-update`)  
- Mark the knowledge path **answered** (`/answer`)  
- **Escalate** a case to engineering (`/escalate` → phase `fixing`)  
- Close a case they **own** (or as co-owner / project admin; on the web, a web admin): `/close`  
- Ask the **project agent**, when it is on  
- Write to colleagues, and offer them a case or session, in the web app  
- Use continuity tools: `/status`, `/brief`, `/board cases`, `/claim`, `/hand-off`, queue helpers  
- Attach logs/screenshots on Discord messages for Grok to read  

There is **no** `startSessions` or `githubWrites`, so a plain task becomes an investigation.

---

## What they cannot do

| Action | Outcome |
|--------|---------|
| Open a PR or push a branch | Becomes an investigation |
| `/start fix …`, `/plan`, `/operate` | Denied. In a case, `/start fix` hands it to engineering, and the run ships nothing |
| Direct-ship to primary | Not available |
| Merge or close a pull request, or stop a merge (web, project agent, user MCP) | **Denied**. In an investigation with a shell, `gh` only reads and `git push` is off |
| Create, comment on, or close a GitHub issue, or comment on a pull request | **Denied** (web, API, project agent, user MCP) |
| Reopen via `/case` on a closed thread | Refused — use `/reopen` (or open a **new** `/case`) |

Escalate does **not** make the investigator a builder: eng with ship caps continues in the same case thread.

---

## Primary Discord commands

Always mention the bot first: `@Grok …`.

| Command | Purpose |
|---------|---------|
| `/case [severity] [ref:ID] <title>` | Open case (phase `intake`) |
| `/investigate <notes>` | Read-only dig |
| `/answer [draft]` | Knowledge path → phase `answered` |
| `/customer-update <text>` | Set sanitized customer-facing text |
| `/escalate [note]` | Hand to eng → phase `fixing` |
| `/close [answered\|fixed\|…]` | Close case (owner/co-owner/project admin) |
| `/reopen [investigate\|fixing]` | Resume a closed case (default investigate; keeps dossier) |
| `/board cases` | List cases by phase, closed ones too |
| `/status`, `/brief`, `/help` | Thread state and help |

Deep case lifecycle detail: [support-case-guide.md](../support-case-guide.md).

Other useful commands: `/claim`, `/hand-off @user`, `/queue`, `/cancel-mine`, `/label` (as allowed).

---

## In the web app

To change anything, you need the web role **member** or **admin**, and the server feature `startSessions` must be on.

| Page | Typical use |
|---------|-------------|
| **Cases** | See all cases and where they are |
| **New case** | Same as Discord `/case` |
| The case’s page | **Write to customer**, **Escalate**, **Mark answered…**, **Close case…**, **Reopen…** |
| The case’s session | Write to Grok to investigate further |
| **Ship** and pull requests | Read only |

The role counts the same in Discord and on the web. Discord server roles do not count.

Without login, the web app can only read.

---

## Typical workflow

1. In the support channel:  
   `@Grok /case high ref:CS-1234 Checkout fails after payment on iOS`
2. Inside the thread:  
   `@Grok /investigate Customer on iOS 18, app 4.2.1; Stripe succeeds but order pending.`
3. **No eng needed:**  
   `@Grok /answer …` → `/customer-update …` → `/close answered`
4. **Needs a code fix:**  
   `@Grok /escalate Repro + stack in thread. Suspect webhook.`  
   After eng ships: `/customer-update …` → `/close fixed`

---

## Common errors

| Bot says… | What to do |
|-----------|------------|
| “You're not allowed to use Grok on project …” | Not a member of the project — ask an admin |
| “You're not allowed to open cases…” | The role lacks investigate, escalate, and start — check it under **Settings → People** |
| “You're not allowed to escalate…” | Need `fileEscalation` or builder-class caps — ask admin |
| “You're not allowed to draft customer updates…” | Need `draftCustomerReply` (or escalate/builder class) |
| “Only the case owner, co-owner, or a project admin can close.” | `/claim` or ask owner |
| “This case is **closed**…” | `/reopen`, or open a **new** `/case` |
| Silent / no reply | The message did not mention the bot, or the bot cannot read the channel |

---

## How an admin assigns this role

In the project’s **Settings**:

1. **People**: make a team for support with the role **Investigator** and add people to it, or add one person as a member with that role.  
2. **People**: put eng in a team with the role **Builder**, **before** step 3.  
3. Optional: turn on **Limit members who have no role**. They then act as investigators, unless you choose another role.  
4. Optional: **General → Start in** = **Case** for a support project.

Somebody with several roles (their own and those of their teams) may do everything that any of them allows.
