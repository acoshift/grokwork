# Web role: admin

Web role `admin` (`config.WebRoleAdmin`).  
Runs the server: all settings, all projects, and everything a [member](./web-member.md) can do.

This is **independent** of the project role [`admin`](./admin.md) (**Project admin** in the app), though the same person often has both.

---

## Who this is for

- People who change settings in the web app (projects, channels, members, models, limits)  
- Operators who must see **all** projects regardless of membership lists  
- Bootstrap: `GROK_WORK_BOOTSTRAP_ADMIN_DISCORD_ID` when `adminDiscordIds` is empty  

Listed in `webAuth.adminDiscordIds`, by account id: a Discord id, `google:…`, or `github:…`. Resolution prefers admin over member/viewer.

---

## What they see

- Everything members see, on **all** projects  
- **Settings** of the server (`/config`): models, prices, general, skills, CI and safety, deploys, worktrees, Discord, storage, API and MCP  
- **Settings** of each project (`/projects/{name}/settings`): among others **People** (members, teams, roles, Safe Team Mode), **Workflow rules** (shipping, reviews, spending limit), **Checks**, **Deploys**, and **Secrets**  
- **Audit log** (`/audit`): who did what in every project, and what was refused  

When login is **off** (`webAuth.enabled: false`), everybody who can open the address is an admin and can change settings, but the **write features stay off**.

---

## What they can do

| Area | Gate |
|------|------|
| Everything a member can change | Feature flag and project role, as for a member |
| All settings, members, teams, and roles | Web admin only |
| Project secrets and spending limits | Web admin only. Project admins are told about the limit, but cannot change it |
| Create a project | Web admin only. The creator becomes its project admin |
| Change files in the project folder; remove worktrees | Web admin only |
| Cancel, reset, close, or hand over anyone’s session or case | Web admin, its owner, or a co-owner |

Feature flags (`webAuth.features`) are set in `config.json` on the server, not in the app. They apply to admins too: without `merge`, nobody merges here.

---

## Project visibility

`ProjectsVisibleTo` / `CanAccessProject`: **web admin sees every configured project**.  
They do not need to be a member of each project for that. In a project where they have no role, they act as a [member without one](./safe-team-unmapped.md).

In Discord this does not count: `@Grok` answers only members of the project.

---

## Relation to capability template `admin`

| | Web admin | Project admin |
|--|-----------|---------------------------|
| Settings | Yes | No (unless also web admin) |
| See all projects | Yes | No, only the ones they are a member of |
| Ship, cases, GitHub | By their role on the project | Everything |
| Merge a PR on its page | Feature `merge`, and a project role with `githubWrites` or `merge` | The same, and they have both |
| Merge through the project agent | Only with a project role that has `merge` | Yes |

Recommended: a few people are **web admin**; engineers are web **member** with the project role `builder`.

---

## Safe Team configuration (admin duty)

On each project with both support and engineers, under **Settings → People**:

1. Put engineers in a team with the role **Builder** (or higher).  
2. Put support in a team with the role **Investigator** or **Operator**.  
3. Turn on **Limit members who have no role** and choose what they act as (usually Investigator).  
4. Check the members shown as **Project default**.  
5. For a support project, set **General → Start in** to **Case**.  

See [safe-team-unmapped.md](./safe-team-unmapped.md) and [support-case-guide.md](../support-case-guide.md).

---

## Typical workflow

1. Turn on the features you want in `config.json` (`startSessions`, and `githubWrites`, `merge`, `prReviews`, `deploy`, `storage`, `projectAgent` as needed) and restart.  
2. Log in, and choose a task model under **Settings → Agent and models**.  
3. Create projects, and add members and teams with roles.  
4. Optional: map Discord channels under **Settings → Discord**.  
5. Check with a person who is no admin that they can do what they should, and no more.

---

## Common errors

| Symptom | Cause |
|---------|-------|
| “login is on, which is the default, and config.json does not have what it needs” at start | No complete login provider, no `webPublicBaseURL`, or no first admin |
| No settings, or 403 | Their account id is not in `adminDiscordIds` |
| Features never turn on | Login is off (`webAuth.enabled: false`), or the flag is not set in `config.json` |
| Changed Safe Team, eng broken | Engineers without a role were demoted — give them one first |

---

## How to assign

1. Set up [login](../login.md): a provider, `webPublicBaseURL`, and the first admin.  
2. Put the account ids in `webAuth.adminDiscordIds`. Name the account, not a login that is linked to it.  
3. Optionally give the same people the role **Project admin** on their projects.  
4. Keep web admins few; most people are web members with a project role.
