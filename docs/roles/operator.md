# Role: operator

**Capability template** for support-style work that stays on the knowledge path.  
Builtin flags: `investigate`, `draftCustomerReply` only.

**Does not include** `fileEscalation` — operators cannot hand a case to engineering for a code fix unless an admin upgrades their template.

---

## Who this is for

- People who do not code and want to ask how the product works ([more](../design-project-agent-questions.md))  
- Support staff who should investigate and draft customer replies  
- Environments where **only eng** (or a smaller investigator set) may escalate  
- Lighter-weight than investigator when escalation must stay controlled  

They must be a member of the project, directly or through a team. For Discord, a channel must also be mapped to it.

---

## What they can do

- Open cases when investigate caps resolve (`/case`)  
- Run **investigate** / explain work with **file-only tools** (no host shell / `psql`)  
- Draft **customer updates** and mark **answered**  
- Ask the **project agent** how the product works. It reads the code and answers in plain words. In that chat it can only read, open a case, and write to colleagues. It is not available while it runs on Grok  
- Close cases they own (owner, co-owner, or project admin; on the web, a web admin)  
- Write to colleagues, and offer them a case or session, in the web app  
- Board, status, brief, claim/hand-off, queue helpers  

---

## What they cannot do

| Action | Outcome |
|--------|---------|
| `/escalate` | **Denied** — need `fileEscalation` or builder-class (`startSessions` / `githubWrites`) |
| Ship / open PR / direct-ship | A plain task becomes an investigation |
| Host shell on investigate (`psql`, logs via CLI, …) | **Denied** — need investigator+ (`fileEscalation`), `safeOps`, or builder-class |
| Merge or close a pull request, or stop a merge (web, project agent, user MCP) | **Denied** |
| Create, comment on, or close a GitHub issue, or comment on a pull request | **Denied** (web, API, project agent, user MCP) |
| `/start fix`, `/plan`, `/operate` | **Denied** |
| **Escalate** on a case’s page in the web app | Not offered, and **denied** |

Compared to **investigator**: same investigate + draft surface, **minus escalate**.

Compared to **builder**: no ship path; freeform stays non-shipping.

---

## Primary Discord commands

Always `@Grok …` first.

| Command | Purpose |
|---------|---------|
| `/case [severity] [ref:ID] <title>` | Open case |
| `/investigate <notes>` | Read-only dig |
| `/answer [draft]` | Phase → answered |
| `/customer-update <text>` | Sanitized customer text |
| `/close [resolution]` | Close (owner/co-owner/project admin) |
| `/board cases` | Case list |
| `/status`, `/brief`, `/help` | Continuity |

Case deep-dive: [support-case-guide.md](../support-case-guide.md).

**Do not expect** `/escalate` to succeed for pure operators.

---

## In the web app

The same as for an [investigator](./investigator.md#in-the-web-app), without escalating:

- **Cases**, **New case**, and on the case’s page **Write to customer**, **Mark answered…**, and **Close case…** (their own)  
- **Agent**, to ask about the project, when the server’s `projectAgent` feature is on  
- **New session** is not offered  

The role counts the same in Discord and on the web.

---

## Typical workflow

1. `@Grok /case medium ref:CS-88 How do I reset 2FA?`  
2. `@Grok /investigate Check docs for self-serve reset path.`  
3. `@Grok /answer` + `/customer-update` with customer-safe steps.  
4. `@Grok /close answered`  

If code must change: ping someone with **investigator** (escalate) or **builder**, or ask an admin to give the operator one of these roles on that project.

---

## Common errors

| Bot says… | What to do |
|-----------|------------|
| “You're not allowed to escalate cases (need fileEscalation or builder caps).” | Expected for operator — ask an investigator or engineer, or an admin for another role |
| “You're not allowed to open cases…” | The role lacks investigate — check it under **Settings → People** |
| “You're not allowed to draft customer updates…” | Template missing `draftCustomerReply` (should not happen for builtin operator) |
| “You're not allowed to start fix tasks…” | No ship caps — correct for operator |

---

## How an admin assigns this role

1. In the project’s **Settings → People**, make a team with the role **Operator** and add people to it, or add one person as a member with that role.  
2. To make it the role of everybody without one, turn on **Limit members who have no role** and choose **Operator** under **They act as**.  
3. Put eng in a team with the role Builder, Approver, or Project admin.

Roles add up: somebody who is also in a team with the role Investigator can escalate.
