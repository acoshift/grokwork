# Role: approver

**Capability template** for senior engineers and tech leads.  
Builtin flags:

- From support-class: `investigate`, `draftCustomerReply`, `fileEscalation`  
- From builder-class: `startSessions`, `githubWrites`  
- Plus: **`approve`**

Does **not** include `merge` or `adminProject` (those are on **admin**).

---

## Who this is for

- Tech leads who ship **and** handle support-style case actions end-to-end  
- People who may deploy to environments that only approvers can use  
- Mixed CS+eng hybrids that need escalate + draft + ship without full project-admin flags  

---

## What they can do

Everything a **builder** can do for ship/PR/direct (when project allows), **plus**:

- Full case lifecycle without relying only on builder-class side doors: draft customer replies and **file escalation** flags are explicit  
- **`approve`** — deploys to environments whose **Who can deploy** is **Approvers**. It also allows restoring checkpoints in other people’s threads, which builders can do anyway  
- Investigate, open cases, answer, customer-update, escalate, close (ownership rules still apply for close)  

---

## What they cannot do

| Action | Notes |
|--------|-------|
| Merge by telling the **project agent** | Needs `merge`, which only **admin** has. An approver merges on the pull request’s page |
| Change settings, secrets, or spending limits | Requires the **web admin** role |
| Close cases they do not own | Needs owner, co-owner, or project admin (on the web: a web admin) |
| Work on projects they are not a member of | Membership comes before the role |

---

## Primary Discord commands

Same eng set as [builder.md](./builder.md), plus full case set as [investigator.md](./investigator.md):

| Area | Commands |
|------|----------|
| Ship | freeform, `/start fix`, `/fix-ci`, `/address`, `/sync`, `/checkpoint`, `/verify` |
| Cases | `/case`, `/investigate`, `/escalate`, `/answer`, `/customer-update`, `/close`, `/reopen`, `/board cases` |
| Continuity | `/status`, `/brief`, `/label`, `/link`, `/review`, ownership/queue |

`@Grok /help` for the live list.

---

## In the web app

Same as builder when web **member+** and features are enabled:

- **New session**, **Ship**, fixing issues and tickets, session controls, schedules  
- **Cases**: open, answer, write to the customer, escalate  
- Comments, merging, reviews, and deploys when the server’s flags are on  

The role counts the same in Discord and on the web, whether it comes from a team or is given directly.

---

## Typical workflow

**Lead on a support-originated bug**

1. Support opened and investigated; or approver opens `/case` themselves.  
2. `@Grok /escalate` with eng package (or already `fixing`).  
3. `@Grok /start fix …` implement and open PR.  
4. Drive review loop (`/address`, `/fix-ci`).  
5. `@Grok /customer-update` safe release note → `/close fixed`.  

**Pure eng work** — same as builder freeform fix.

---

## Common errors

Same denial strings as builder and investigator. Additionally:

| Situation | Meaning |
|-----------|---------|
| Expected approve but blocked | Gate may require ownership still (e.g. `/close`, cancel/reset) |
| Web cannot open case | Need `startSessions` feature + member+ **and** a project role with investigate, escalate, or start |
| Custom template missing Approve | Builtin approver has it; project overlay templates can strip flags |

---

## How an admin assigns this role

1. In the project’s **Settings → People**, add them as a member with the role **Approver**, or to a team that has it.  
2. With Safe Team Mode on, do not leave leads without a role (the default, investigator, cannot ship).  
3. Turn on the server’s feature flags as needed.
