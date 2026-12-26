# Projects with several repositories

| Field | Value |
|---|---|
| **Status** | Built |
| **Date** | 2026-12-26 |
| **Decided** | Only web admins create projects. One session can change several repositories. Agents open the repositories they change with an MCP tool. Agents can change project files that are outside the repositories. |

## Goal

- An admin who cannot reach the host creates a project from a Git URL, and Grok Work clones it.
- An admin creates an empty project and adds repositories later.
- One session can change several repositories, for example `api` and `ui` for one feature, with a pull request in each.
- Agents can read everything in the project folder and change the files there that are not in a repository, such as a design spec.

## Before this

- `project-clone` (`internal/web/project_clone.go`) already clones from a URL, for admins. It runs inside the HTTP request for up to 10 minutes, so a closed tab or a proxy timeout stops it. It makes the clone the project folder itself, so a second repository cannot be added.
- `project-remove` keeps the folder, so the same name cannot be cloned again without access to the host.
- A project folder that is not a repository gets no worktree. `resolveRunCwd` (`internal/bot/bot.go`) runs the agent in the shared folder, so parallel sessions edit the same files.
- Git searches parent folders. In an empty folder under `data/repos`, it finds the repository that contains `data/`. An empty project could show Grok Work's own repository, and an agent could commit to it.
- Idle fetch skips a project folder that is not a repository, so its children go stale.
- `ResolveLocalRepo` accepts a child folder by name before it looks at the origin, so `a/api` and `b/api` can be confused.

## Layout

```
data/repos/shop/                 project folder
  AGENTS.md                      project files, shared by all sessions
  design-spec/
  api/                           main checkouts
  ui/

data/session-repos/shop/<session>/   session folder, where the agent starts
  api/                           worktree, branch grokwork/<session>
  ui/
```

Up to 20 repositories. Every project created on the web uses this layout, also with no repository or one.

| Repositories when the session starts | Where the agent starts |
|---|---|
| 0 | The session is refused: "Add a repository first." The project agent chat still works |
| 1 | In that repository's worktree, as today |
| 2 or more | In the session folder, which is empty at first |

A session keeps its starting folder for life, because claude finds its conversation by that path. The folder is kept, or made again at the same path, after its worktrees are removed.

## What agents can use

| Location | Read | Change |
|---|---|---|
| Project files | yes | yes, in place |
| Main checkouts | yes | no |
| Repositories the session opened | yes | yes, with a commit and a pull request |

- Only runs that can ship may change anything. Investigate, plan, and review runs read.
- Explain runs do not get the project folder. Their text goes to customers, and project memory is kept from them for the same reason.
- The CLI gets the project folder through `--add-dir`. The prompt gives its path, lists what is at the top, and says to read a root `AGENTS.md` and the `AGENTS.md` of each repository.
- These limits are instructions, not locks: agents normally run with permission checks off. Enforcing them needs an OS sandbox (`design-agent-sandbox.md`).

## Opening a repository

New tool `repo_open` on the in-session `grokwork` MCP server, for runs that can ship:

```
repo_open(repo: "api")  ->  path, branch, base
```

- It takes the name of a repository in this project. The project comes from the token. A path or a branch is never accepted.
- Grok Work fetches, creates the worktree from the latest primary branch, and records it on the session. Agents do not run `git worktree add`: diffs, pull requests, shipping, and cleanup would not know about the result.
- Opening a repository twice returns the same worktree, also when two calls run at once.
- It works in any turn. A repository added to the project after the session started can be opened too.
- After a merged pull request and cleanup, it gives a new worktree from the latest primary branch, and new changes get a new pull request.
- There is no tool to close one. Cleanup belongs to Grok Work.
- Opened repositories are kept apart from `data/worktrees`, so `ListOnDisk` never takes one for another session. A session in a project with several repositories starts in that folder. One that started in a single repository stays in its own worktree.
- Every turn's prompt lists the project's repositories and marks the open ones.

Grok Work opens repositories itself in these cases:

| Case | Opened before the run |
|---|---|
| Fix CI, address review | The pull request's repository, on its own branch |
| PR review, PR question, commit review | Only the target repository, checked out at that commit |
| Later turns | Every open repository whose worktree is missing, unless its work is finished |
| No MCP in the run (grok investigate, `agentMCP: false`) | All repositories |

## Session data

`Entry.Repos` holds one item per open repository: name, main checkout, worktree path, branch, and shipped commit. It must be added to `Entry.clone`. One helper returns a session's repositories, and gives one item for a session that has only the old fields. All callers below use it.

| Area | Change |
|---|---|
| Diff page, summary card | Grouped by repository |
| Pull request lookup | The session branch in every open repository |
| Prompt | One pull request per changed repository, each linking to the others |
| `/sync`, checkpoint, undo | All open repositories as one set |
| `/verify` | A command can name its repository |
| Cleanup, idle TTL, Worktrees page | Each worktree is removed through its own repository |

**Cleanup must not lose work.** Today a worktree is removed once every known pull request is closed. If `api` merges before the `ui` pull request exists, that would delete the `ui` work. A worktree stays while it has uncommitted changes, or commits that are in no pull request and on no other branch. A squash merge leaves such commits, so they are compared with the pull request's head commit.

**Direct to primary is not atomic.** Check every repository first, then push one at a time. If one fails, say which shipped, and do not label the session done. A second try skips the ones that shipped.

## Project files

- Agents edit them in place with their own tools. A change is live for every session at once, with no approval, like project memory.
- Grok Work keeps history in a hidden Git repository outside the project folder, with the child repositories left out. It takes a snapshot before and after each run that can ship.
- The session page and the summary card list the project files that changed. When runs overlap, a change is shown as made while both were running.
- Admins can restore an earlier version. A version overwritten between two snapshots is lost.
- Files over 20 MB are not in the history, and the page marks them.
- The prompt tells agents to read a file again just before a change, make small changes, and delete a file only when the task needs it.
- Do not keep secrets there: anyone who can start a session can ask for the contents.
- Paths in Discord activity are made relative to the project folder too, so no local path leaks.

## Creating a project

One "New project…" form for admins, in Config and on the launcher:

| Field | Notes |
|---|---|
| Git repository | Optional. Empty makes an empty project |
| Branch | Optional |
| Name | Filled in from the repository, and can be changed |

- The project is registered at once. The clone runs in the background, two at a time on the host, and does not depend on the request.
- The current checks stay: no `file://`, local paths, or credentials in the URL. The clone goes to a temporary folder and is renamed when it is complete.
- If a clone fails, the project stays and shows the error with Retry. Temporary folders left by a restart are removed at startup.
- If the folder name is taken, the next free one is used, such as `shop-2`.
- Clones use the host's Git login, which may read repositories the person cannot. This is why creating stays with admins.
- The person who creates a project becomes its first member, with the `admin` capability template. Nobody else but web admins sees it yet, so the form leads to the members page. With web auth off there is no person to add, and it starts with no members. "Add folder…" does the same.
- "Add folder…" stays for folders that are already on the host.

## Repositories of a project

- Config actions: `project-create`, `project-repo-add`, `project-repo-remove`. `project-clone` stays as another name for create, and now returns before the clone is done.
- Adding one clears the 5-minute catalog cache, and adds it to `github.repos` when that list is set.
- A repository that is already in the project, or whose folder name is taken, is refused.
- Removing one is refused while a worktree uses it. Its folder moves to `data/repos/.removed/`. Nothing is deleted.
- Every action writes an audit row without paths or credentials.

## Main checkouts

- Idle fetch covers every child repository.
- In projects created on the web, a checkout that is clean and on its primary branch is fast-forwarded after a fetch, so agents read current files. One with local changes is left alone, with a warning.
- `GIT_CEILING_DIRECTORIES` stops Git from searching above project and session folders, for repository discovery and for agent runs.
- `ResolveLocalRepo` checks the origin of a folder it finds by name.

## Existing projects

They work as before. A folder with several repositories keeps running in the shared folder until an admin turns the new mode on for that project. A project that is itself one repository cannot get a second one: create a new project instead.

## Steps

Each step ships alone, with its own tests, in this order.

1. **Safe folders.** The ceiling, child fetches, fast-forward, and origin check.
2. **Create projects.** The form, background clone, retry, and name reuse. One repository at most. Read and change access to project files, with snapshots and restore on the server.
3. **Sessions with several repositories.** `Entry.Repos`, `repo_open`, the fallback without MCP, and every area in the table above. The switch for existing folders.
4. **Manage in the web app.** Add and remove repositories, which allows the second one. Upload, view, remove, and restore project files.
5. **Docs.** README, `docs/user-api.md`, and `AGENTS.md`, where "one thread = one worktree" changes.

A second repository is not allowed before step 4, so nobody gets sessions without isolation.

## Tests

- An empty project inside another Git repository shows no repository.
- A clone goes on after the browser closes. A failed clone can be tried again. A restart during a clone leaves nothing behind.
- A removed project's name can be used again.
- One session changes `api` and `ui`, opens two pull requests, and `api` merges first. The `ui` work stays.
- A repository is opened in a later turn, opened again after its pull request merged, and added to a session that started with one.
- Two calls open the same repository at once. A name from another project is refused.
- Direct ship where the second repository fails, and the second try.
- A restart in the middle of a run with one of two repositories open.
- Two sessions change the same project file, and the earlier version is restored.
- No local path of the project folder reaches Discord.

## To check early

- **Step 2:** `--add-dir` works in both CLIs for every run mode that needs it.
- **Step 3:** the agent starts one level above the repositories, so a repository's own skills and settings may not load by themselves in either CLI.

## Not included

- An order for merging. The agent can write it in the pull requests, and people choose.
- A primary branch per repository. The setting stays per project: leave it empty when the defaults differ, since a repository without the named branch fails.
- Git credentials per person.
- Locking agents out of the main checkouts.
