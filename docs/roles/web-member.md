# Web role: member

Web role `member` (`config.WebRoleMember`).  
For everybody who works here: can change things when the **server’s feature flags** and their project role allow it.

---

## Who this is for

- Engineers and support staff who start tasks, open cases, comment on PRs/issues, or submit team reviews from the browser  
- Every member of a project, directly or through a team, is a web **member** by itself, unless the admin or viewer list names them  

Resolution order: admin → member → viewer → **member of any project → member** → deny.

---

## What they see

- Everything a viewer sees, for **their** projects  
- With the features on, and if their project role allows it: **New session**, **New case**, the project’s **Agent**, buttons on issues and pull requests, merging, reviews, deploys, and session controls  
- **Messages**: they can write to people on their projects and offer them a session or case. This needs login and no feature flag  
- **No** settings of the server or of projects  

---

## Feature flags (whole server)

Set under `webAuth.features` in `config.json`. All are off by default, and always off when login is off.

| Flag | Enables |
|------|---------|
| `startSessions` | Starting and continuing sessions and everything in them, cases, fixing issues and tickets, addressing CI and reviews, deep and commit reviews, schedules |
| `githubWrites` | Creating, commenting on, and closing issues; commenting on and closing pull requests; GitHub reviews; starting workflows |
| `merge` | Merging pull requests (`webMergeMethod`: squash, merge, or rebase; default squash) |
| `prReviews` | Team reviews: give, request, cancel |
| `deploy` | Starting, stopping, and repeating deploys |
| `storage` | Uploading and deleting stored files |
| `projectAgent` | The chat with a project’s agent |

---

## Project capability interaction

The web role alone is often not enough. The [role on the project](./README.md) counts too:

| Action | Extra gate |
|--------|------------|
| Open a case | `investigate`, `fileEscalation`, or `startSessions` |
| Escalate a case | `fileEscalation`, `githubWrites`, or `startSessions` |
| Write to the customer, mark answered | `draftCustomerReply`, or one that can escalate |
| Start a fix, plan, or operate session; choose a model; make a schedule | `startSessions` and `githubWrites` |
| Any write to GitHub, and closing a pull request | `githubWrites` |
| Merge a pull request | `githubWrites` or `merge`. Through the project agent, `merge` |
| Deploy | One that can ship, or the one that the environment requires |
| Cancel or reset a session, close a case | None: its owner, a co-owner, or a web admin |

Project roles count the same in Discord and on the web. Account ids are a Discord id, `google:<sub>`, or `github:<numeric id>`.

Under Safe Team Mode, members without a role act as **investigator** (or the role that was chosen): they can open cases, but their work ships nothing.

---

## Project visibility

Only projects they are a member of, directly or through a team.  
Somebody who is only in the member list can log in, but sees no projects.

---

## Relation to Discord

Membership of a project and the role on it are the same in both places, for the same account. Somebody who logs in with Google or GitHub and also uses Discord can link the two under [**Account**](../login.md#link-your-logins-account).

The web role itself does not count in Discord: `@Grok` answers only members of the project.

---

## Typical workflows

**Eng:** open the project → **New session** → watch it → **Ship** or the pull request’s page → review or merge.

**Support:** **Cases** → **New case** → read what Grok found → **Write to customer** and **Close case…**, or **Escalate**.

---

## Common errors

| Symptom | Cause |
|---------|-------|
| A button is missing, or 404 “not found” | The feature flag or login is off |
| 403 “forbidden” | The project role does not allow it, or the web role is viewer |
| Work starts but opens no PR | The role on the project cannot ship |
| Cannot see a project | Not a member of it |

---

## How an admin assigns this role

1. In a project’s **Settings → People**, add them as a member or to a team, with a role. That alone makes them a web member. (`webAuth.memberDiscordIds` is for people without a project.)  
2. Turn on the feature flags they need in `config.json`.  
3. Give engineers the role **Builder** before you turn on Safe Team Mode.
