# Role: admin (capability template)

**Project capability template** named `admin` — **not** the same as Discord “Server Admin” and **not** automatically the same as **web admin**.

Builtin flags (full set):

| Flag | |
|------|--|
| `investigate` | ✓ |
| `draftCustomerReply` | ✓ |
| `fileEscalation` | ✓ |
| `startSessions` | ✓ |
| `githubWrites` | ✓ |
| `approve` | ✓ |
| `merge` | ✓ |
| `adminProject` | ✓ |

This is the largest set of permissions on one **project**. The web app calls it **Project admin**.

---

## Who this is for

- Project owners who both ship and own process (cases, approvals, full flags)  
- A small set of people who should never hit capability denials on that project  
- **Not** a substitute for host **web admin** (server and project settings still need the web role admin)  

---

## What they can do

- Everything **approver** and **builder** can do (ship, investigate, cases)  
- **Merge through the project agent**, which needs the `merge` flag  
- Deploy to environments that require `merge`, `approve`, or `adminProject`  
- Pause, run, and delete other people’s schedules, and get the notices about the spending limit  
- Open cases, escalate, draft, close (with ownership/project-admin rules for close)  
- In Discord, cancel, reset, hand over, and close any thread of this project. On the web this needs the owner, a co-owner, or a **web admin**  

**Merging is always a person’s act.** There is no Discord command for it, and the agent in a session never merges. A person merges:

- on GitHub,  
- on the pull request’s page in the web app (feature `merge`, web **member+**, and `githubWrites` or `merge` on the project), or  
- by telling the project agent, which needs the `merge` flag.

---

## What they cannot do (alone)

| Gap | How to get it |
|-----|----------------|
| Change server or project settings, secrets, or spending limits | **Web role admin** (`webAuth.adminDiscordIds`) |
| Web write features when flags are off | Turn on `webAuth.features.*` in `config.json` |
| Act on projects without allowlist membership | Be a member, directly or through a team (a web admin sees all projects in the web app, but not in Discord) |
| Change other people’s roles | A web admin does that under **Settings → People** |

---

## Primary Discord commands

Full surface of builder + investigator (see those docs). Live list: `@Grok /help`.

Highlights:

- Freeform fix / `/start fix|investigate|explain|plan|operate`  
- Case lifecycle: `/case`, `/investigate`, `/escalate`, `/answer`, `/customer-update`, `/close`, `/reopen`  
- Ship hygiene: `/fix-ci`, `/address`, `/sync`, `/checkpoint`, `/verify`, `/comments`  
- Continuity: `/status`, `/brief`, `/board`, `/label`, `/link`, `/review`  

---

## In the web app

These depend on the **web role** too, not only on this role:

| Need | Requirement |
|------|-------------|
| Browse all projects | Web **admin** |
| Settings of the server and of projects | Web **admin** |
| Start sessions, open cases, merge | Web **member+**, the feature flag, and the project role |

A person can be capability-template `admin` on Discord and still be web **viewer** if only listed in viewer IDs—fix those lists deliberately.

---

## Typical workflow

1. A web admin gives support the role `investigator` and eng `builder`.  
2. Uses Discord as a full eng + case actor on critical threads.  
3. Uses web **as web admin** to change members, teams, and Safe Team Mode.  

---

## Common errors

| Situation | Fix |
|-----------|-----|
| Settings are missing | Project admin ≠ web admin — add to `webAuth.adminDiscordIds` |
| Still demoted to investigator | Not given the role `admin`, directly or through a team; the Safe Team default applies |
| Merge button missing | Enable `webAuth.features.merge`, and check web member+ and the project role |
| “You're not allowed to use Grok…” | Not a member of the project |

---

## How an admin assigns this role

1. In the project’s **Settings → People**, add them as a member with the role **Project admin**, or to a team that has it.  
2. Creating a project in the web app gives this role to its creator.  
3. Separately, for host config: put their account id in **`webAuth.adminDiscordIds`** (or bootstrap env).  
4. Prefer few capability-template admins; use `builder` / `approver` for day-to-day eng.

---

## Related roles

| Name | Meaning |
|------|---------|
| Capability **admin** (this doc) | All permissions on one project |
| [Web admin](./web-admin.md) | Web role for settings and all projects |
| Discord server Administrator | **Grants nothing in grokwork.** Guild/channel permissions are deliberately irrelevant — `/cancel`/`/reset` need owner, co-owner, or this template’s `adminProject` |
