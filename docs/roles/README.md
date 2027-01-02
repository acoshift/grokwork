# Grok Work roles

Operator-facing guide to **who can do what** in Grok Work (`grokwork`).

There are two separate permission systems:

| Layer | Where it applies | What it controls |
|-------|------------------|------------------|
| **Capability templates** (Safe Team Mode) | Every project, in Discord, the web app, the project agent, and the user MCP | Investigate vs ship, merge, escalate, customer draft, approve, project-admin flags |
| **Web roles** | The web app. [Login](../login.md) is on by default, with Discord, Google, or GitHub | Login, project visibility, settings, and writing at all |

Membership still comes first: an actor must be on the project’s allowlist — either directly (`allowedUserIds`) or as a member of one of its `teams` — before capability templates apply. A project with no direct members and no team that names anyone is fail-closed. Discord-role authorization (`allowedRoleIds` / `capabilityByRole`) has been removed; a team’s `capabilities` field names the template its members get.

---

## Capability templates (Discord / project membership)

| Role | Audience | One-line purpose | Doc |
|------|----------|------------------|-----|
| **investigator** | Support / CS | Open cases, investigate without changing code, draft customer replies, escalate to eng | [investigator.md](./investigator.md) |
| **operator** | Support / people who only ask questions | Investigate, draft customer replies, ask the project agent; **cannot escalate** | [operator.md](./operator.md) |
| **builder** | Engineering | Investigate + start fix sessions with GitHub writes (PR / direct ship when project allows) | [builder.md](./builder.md) |
| **approver** | Senior eng / tech lead | Builder-class ship + case draft/escalate + approve-class gates | [approver.md](./approver.md) |
| **admin** | Project admin | Full project capability set (ship, merge through the project agent, approve, adminProject) | [admin.md](./admin.md) |

Built-in flag matrix (source: `internal/config/capabilities.go`):

| Flag | investigator | operator | builder | approver | admin |
|------|:------------:|:--------:|:-------:|:--------:|:-----:|
| `investigate` | ✓ | ✓ | ✓ | ✓ | ✓ |
| `draftCustomerReply` | ✓ | ✓ | | ✓ | ✓ |
| `fileEscalation` | ✓ | | | ✓ | ✓ |
| `safeOps` | | | | | |
| `startSessions` | | | ✓ | ✓ | ✓ |
| `githubWrites` | | | ✓ | ✓ | ✓ |
| `approve` | | | | ✓ | ✓ |
| `merge` | | | | | ✓ |
| `adminProject` | | | | | ✓ |

`requestChange` is reserved: nothing checks it yet. No built-in role has `safeOps`, but a template of your own can. It allows the investigate shell, changing stored files, and deploys to environments that require it.

The web app calls these roles **Investigator**, **Operator**, **Builder**, **Approver**, and **Project admin**.

**Ship rule:** PR/direct ship requires **both** `startSessions` and `githubWrites` (`CanShip()`). Without it, a plain task in Discord becomes an investigation, and a start of a fix is refused. Choosing a model for a new session needs the same.

**Pull requests:** merging, or stopping a merge, needs `githubWrites` or `merge`. Closing one, and every other write to GitHub (comments, issues, GitHub reviews), needs `githubWrites`. So an investigator and an operator can do neither. The project agent merges only for a role with `merge`, because it has no confirm step.

**Investigate shell:** diagnostic host shell (`psql`, logs, …) on investigate runs is granted when `fileEscalation`, `safeOps`, or `CanShip()` is true (`CanInvestigateShell()`). Builtin **investigator** and upper roles get shell; **operator** stays file-only. The investigate prompt requires **investigation-only** use (read/diagnose; no writes, DDL, restarts, or code “fixes”).

---

## Unmapped users and Safe Team Mode

| Safe Team Mode | Unmapped allowlisted user | Effective template |
|----------------|---------------------------|--------------------|
| **On** | No `capabilityByUser` hit and no team naming a template | `safeTeamDefaultTemplate` (**default `investigator`**) |
| **Off** / unset | Same | Builtin **`builder`** |

Details and rollout warnings: [safe-team-unmapped.md](./safe-team-unmapped.md).

**Rollout:** put engineers on a team whose `capabilities` is `builder` (or higher) **before** enabling Safe Team Mode, or engineers are demoted immediately—including already-queued tasks.

Set it in the web app: project → **Settings → People**. Teams and members are at the top, and Safe Team Mode is **Limit members who have no role**.

---

## Web roles

| Role | Audience | One-line purpose | Doc |
|------|----------|------------------|-----|
| **viewer** | Read-only stakeholders | Look at everything in their projects; change nothing | [web-viewer.md](./web-viewer.md) |
| **member** | Everybody who works here | Writes, when the server’s feature flags are on and the project role allows it | [web-member.md](./web-member.md) |
| **admin** | Who runs the server | Settings, all projects, and everything a member can do | [web-admin.md](./web-admin.md) |

Web write features (`webAuth.features` in `config.json`, for the whole server; all off when login is off):

- `startSessions` — start and control sessions, open and work on cases, schedules, deep reviews  
- `githubWrites` — issues, comments, closing, GitHub reviews, and workflow runs. Each also needs `githubWrites` on the project  
- `merge` — merge PR from web, for a role on the project with `githubWrites` or `merge` (not **operator** or **investigator**)  
- `prReviews` — team PR review actions  
- `deploy` — deploys, for a role that can ship, or the one that the environment requires  
- `storage` — upload and delete files, for a role with `fileEscalation` or `safeOps`, or one that can ship  
- `projectAgent` — the chat with a project’s agent  

[Messages and hand-overs](../design-messages.md) between people have no flag. They need login, and the web role member to write.

Resolution order for an actor id: **admin list → member list → viewer list → membership of any project (`allowedUserIds` or a `teams.<key>.members` list) → deny**. `webAuth.adminDiscordIds` (and the member/viewer lists) accept namespaced actor ids; a bare snowflake still means Discord.

Login providers: Discord, plus Google and GitHub when `webAuth.providers.google` / `webAuth.providers.github` carry a client id and secret (the secret may come from `GOOGLE_CLIENT_SECRET` / `GITHUB_CLIENT_SECRET` instead). A provider missing either half renders no button **and** its `/auth/<provider>` routes refuse. Non-Discord logins are spelled `google:<sub>` and `github:<numeric id>` — the provider's immutable subject, never an email or a login handle, and one namespace per provider so the same number arriving from two issuers is two different actors. Those are the spellings to put in an allowlist or a team; a denied login names its own actor id in the error message so it can be copied verbatim.

Web and Discord capability checks resolve from the **actor id only** — there is no guild-role lookup on either path, so a team membership means the same thing in chat and in the web UI.

---

## Related docs

- [Support case guide](../support-case-guide.md) — cases in Discord and the web app  
- [Discord](../discord.md) — all commands  
- Design background: `docs/design-agentic-team-runtime.md` (code wins if design and code disagree)

---

## Mental model for leadership

In Grok Work, **one task = one session = one worktree and branch**, whether it starts in the web app or in a Discord thread. Safe Team Mode splits **support** (cases, investigate, customer draft) from **engineering** (fix sessions that can open PRs or direct-ship). The web app adds a second axis, viewer / member / admin: who may only look, who may work, and who runs the server. Feature flags decide which kinds of writes the server allows at all. Roles that do not exist allow nothing; members without a role under Safe Team Mode become investigators by default, not builders.
