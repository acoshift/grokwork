# Web role: viewer

Web role `viewer` (`config.WebRoleViewer`).  
Read-only access to the web app.

---

## Who this is for

- Stakeholders who should **browse** sessions, ship status, cases, and history  
- People who must not trigger GitHub writes, merges, or start Grok runs from the web  

Assigned via `webAuth.viewerDiscordIds` (the admin and member lists win over it).

---

## What they see

- The list of their projects, and the pages of each  
- Sessions, **Ship**, cases, issues, tickets, commits, code, deploys, pull requests, reviews, memory, spend, and worktrees, all read only  
- Their inbox, and messages that people send them (they cannot answer)  
- Live updates  

Write actions are hidden, and the server refuses them for roles below member.

Settings and the audit log are for web **admins** only.

---

## What they can do

| Action | Viewer |
|--------|--------|
| Log in and read | Yes, in their projects |
| Start or continue a session, open a case, use the project agent | **No** |
| Issue/PR comment, close | **No** |
| Merge PR | **No** |
| Team PR review submit | **No** |
| Session cancel/reset/claim | **No** |
| Escalate, answer, or close a case | **No** |
| Write messages, accept a hand-over | **No** |
| Deploy, upload files, change notes or schedules | **No** |
| Change settings | **No** |

The server answers **403** `forbidden` (or 404 when the feature is off).

---

## Project visibility

- Only projects they are a member of, directly or through a team  
- Discord server roles do not count  
- A viewer who is a member of no project sees an empty list  

This is the same for members. Web admins see all projects.

---

## Relation to Discord and project roles

| Layer | Viewer impact |
|-------|----------------|
| Discord bot | The viewer list does not count there. As a member of the project, they can use `@Grok` with their project role |
| Project role | Changes nothing in the web app while they are a viewer |

**Careful:** to see a project, a viewer must be a member of it, so they can also use it from Discord if it has a channel. Give them a project role that fits, such as Operator.

Somebody in support who opens cases in the web app needs to be a **web member**, not a viewer.

---

## How an admin assigns this role

1. Set up [login](../login.md), which is on by default.  
2. Add their account id to `webAuth.viewerDiscordIds` in `config.json`, and restart.  
3. Add them as a member of each project that they should see, under **Settings → People**.  
4. Do **not** put them in the member or admin list too, because those win.

---

## Common errors

| Symptom | Cause |
|---------|-------|
| Login denied | In none of the three lists and a member of no project. The page shows their account id |
| Empty project list | A member of no project |
| Buttons missing | Expected for viewer |
| 403 | Expected — needs web member |
