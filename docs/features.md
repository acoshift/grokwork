# How Grok Work works

The details behind the [README](../README.md). Settings are in [configuration.md](configuration.md), and what is special about Discord is in [discord.md](discord.md).

## Worktrees

When `worktreeIsolation` is on (default) and the project is a git repo, each session gets its own worktree at `<worktreeDir>/<project>/<session>` (default `data/worktrees/…` next to config; override with global `worktreeDir`) on branch `grokwork/<session>` (branches from before, `grok/discord/…`, are still managed). New worktrees always run a short-throttle `git fetch --all --prune` (hardcoded 5s) on the main checkout and branch from `origin/*` when present (else local `HEAD`). Separately, an idle background loop keeps remotes fresh for the Commits UI using per-project `repoFetchIntervalMinutes` (default 5; `0` off). When `grokOriginRepo` is set, a GitHub rate limit on those fetches falls back to that Grok Origin repo, and `preferGrokOrigin` reads it first; with no repo configured those fetches stay on GitHub. The agent runs in that worktree, so sessions that run at the same time do not share files. Resetting a session (`/reset` in Discord) removes the worktree and deletes the branch, also with work that is not committed. When all pull requests of a session are **merged** or **closed**, its worktree and branch are removed, but the session stays in the lists with its links and state. A follow-up starts a fresh worktree the same way. The worktree of an open case stays. Idle worktrees are also pruned after **`worktreeIdleTTLDays`** days without activity (default 30; session `updatedAt`, or directory mtime for orphans). Set to `0` to disable. A background sweep runs daily. It skips sessions that run or have work in the queue, and worktrees with work that is nowhere else. Set `"worktreeIsolation": false` to always use the project's own folder.

## Projects with several repositories

An admin creates a project from a Git URL or empty, and adds repositories later in its settings (Repository). Grok Work clones them with the host's own Git login into `data/repos/<project>/`. With two or more, a session starts in its own folder, `data/session-repos/<project>/<session>/`, and the agent calls the `repo_open` tool for each repository it changes, in any turn. Each one gets a worktree on the session's branch and its own pull request. A worktree with work that is in no pull request is not cleaned up by itself. Files in the project folder that are in no repository, such as a design spec, are shared: agents read them, and runs that can ship change them in place. Every change is in the history at `/projects/{project}/folder`, except files over 20 MB. Members of the project can read them, so keep no secrets there. A folder that was already on the host works as before until an admin turns on "Give sessions their own worktrees" in its settings (`projects.*.repoWorktrees`). See `design-project-repos.md`.

## Pull requests

Nobody sits at the machine where agents work, so they are told never to leave changes there only. An agent that changes code commits on the session's branch, pushes it, opens or updates a pull request with `gh pr create`, and links it in its reply. Requires `gh` auth on the host (`gh auth login` or `GH_TOKEN`) and push access to the project remotes.

## Without pull requests: direct to the main branch

Off unless a project turns it on: **Finished work goes: Straight to main** in its settings, under Workflow rules (`directToPrimary`). It counts for new sessions. The agent still works on the session's branch; after a successful run (exit 0, not cancelled, not max-turns, clean tracked tree) the bot fast-forwards the project primary via `git push origin <sessionSHA>:refs/heads/<primary>` (never force) and does **not** open a PR. If primary has moved (another session or a human push), the bot merges `origin/<primary>` into the session branch and retries once; a merge conflict is aborted so the worktree stays clean — continue in the session to resolve it. The session is kept for follow-ups; the worktree is removed when the queue is empty. Nobody watches CI on the main branch after that, but the project's own [checks](#checks-without-pull-requests) run before the push. The host's git login needs push access to the main branch.

## Agents review before they ship

This repo vendors `.grok/skills/scrutinize/` (full procedure) and `.grok/skills/scrutinize-before-ship/` (gate). Shipping runs also inject a pre-ship scrutinize contract into the agent prompt for **every** mapped project. For non-grokwork projects, either install a host user skill (`~/.grok/skills/scrutinize/`, Claude: `~/.claude/skills/scrutinize/`, Gemini: `~/.agents/skills/scrutinize/`) or copy the vendored skill into that project’s `.grok/skills/`. Extra skill dirs: `~/.grok/config.toml` → `[skills] paths = ["~/team-skills"]`.

## Does a person have to read it?

A quick review also gives each pull request one of three answers, with the reasons: **Can merge without review**, **Take a quick look**, or **Needs a review**. Fixed rules come first, and the model can only make the answer stricter.

- *Needs a review*: it touches sign-in, permissions, secrets, money, the database, or how the project is checked and deployed; it is under a sensitive path; it removes or skips tests; it has more than 600 changed lines; it comes from a fork; its checks failed; a reviewer asked for changes; or the model found something serious.
- *Take a quick look*: more than 200 changed lines; the changed lines deal with money, access, or deleting data; mock or temporary code outside the tests; files that the model did not read in full; what the project depends on; instructions for agents; a base branch that is not the main one; or no test ran for the changed code.
- *Can merge without review*: none of these. For that, a check that runs tests for every changed code file must have passed. Grok Work finds those checks in `.github/workflows` and `.grokwork/checks.yaml` of the base branch: a check that only builds does not count, and neither does one with `go test -run`, a test step with its own `if:`, or a reusable workflow.

It is advice. Nothing merges by itself, and the rules of GitHub still apply.

## Ready to merge notices

When a pull request only needs a person to merge it, the people who worked on it get one notice per commit, in the inbox. To hear of every pull request in a project, open its Ship page and choose **Tell me when any pull request is ready** under the bell. This changes only your own notices. You are told of what becomes ready from then on, not of what is ready already. It needs web login.

## Fewer conflicts

Once a minute the bot compares the files that active sessions of a project change. A session's page warns when another one changes the same files, and says whether the two would conflict. Agents that change code get the list in their prompt, so they can keep out of each other's way. Nobody is stopped. Today lists every pull request that conflicts with its base branch, with a Resolve button.

## Checks on this server

On trial.

Grok Work can run a project's checks for each new commit of a pull request, in place of a CI runner. Everything is in the project's settings, under Checks: turn it on, see what each repository checks, and press **Write it** to have an agent port the existing workflows to `.grokwork/checks.yaml` as a pull request:

```yaml
version: 1
checks:
  api:
    dir: api                      # where it runs; the top of the repository when left out
    paths: [api/**, proto/**]     # run only when one of these changed; always when left out
    timeout: 10m                  # 20m when left out, 1h at most
    run: |
      go vet ./...
      go build ./...
  web:
    dir: web
    paths: [web/**]
    run: |
      bun install --frozen-lockfile
      bun run build
```

Each check runs in a fresh checkout, stops at the first command that fails, and leaves nothing behind. The checkout has the change **merged into the latest base branch**, because two changes can each be right alone and break that branch together. When the two conflict, the branch is checked alone, and the page says so. `GW_SHA` is the commit of the branch, and not of that merge. Submodules are not fetched. Checks run at the same time, so one cannot use the files of another. They get `CI=true`, `GW_SHA`, `GW_BRANCH`, `GW_BASE`, `GW_PR`, and `GW_CPUS`, and no token. The limits for the whole machine (checks at once, cores, cache size, free disk space, and Pause) are in Settings, under CI and safety. A pull request from a fork never runs.

Results show only in grokwork and block nothing until you turn on **Report results to GitHub** in the same place. Then each check is a commit status called `grokwork/<check>`, and `grokwork` sums them up. Ready to merge and the merge queue wait for them, and a fix for failing checks gets their logs. When the base branch moved since the checks ran, the merge queue runs them again before it merges, without a push. To block merging on GitHub too, require the status `grokwork` in the branch's protection rules, and not the single checks, whose names can change. The host's `gh` login needs to be able to push to the repository. A check that somebody stopped stays pending until the checks run again. A branch from before the checks file gets that of its base branch. A change that deletes the file fails. A pull request can still change the file: `grokwork` and the pull request's page say so, so read that change before you trust the result. With `grokwork` required, a pull request from a fork cannot merge until somebody pushes its commits to a branch of the repository.

**Everyone who can push to the repository can run code on the server as the user that runs Grok Work**, as on a self-hosted runner.

## Your own logo on the results

GitHub shows the name and logo of the app that sends a result, and those of the `gh` login otherwise. In Settings, under CI and safety, **Set up…** opens GitHub's form for a new GitHub App with the right settings filled in: no webhook, and one repository permission, Commit statuses: Read and write. Enter its App ID and private key, then install it on the repositories. **Check** says where it is installed. A project can use an app of its own (its settings, under Checks), for another logo or when its repository belongs to another GitHub account, or no app at all. Where the app cannot send a result, the `gh` login does, and the settings say why. A new app starts with new results, and a branch protection rule that requires `grokwork` from one app has to name the new one.

## Checks of a session

Run checks on the session's page (or `@Grok /verify [name]`) runs the same file on what the session has now, also changes that are not committed. It works on a copy, so the session's files stay as they are. It does not need the switch for pull requests. Without a checks file there is nothing to run. An agent can write one: **Write it…** in the project's settings, under Checks.

## Agents check their work before they push

In a project with a checks file, an agent that changes code runs the same checks on its files first, fixes what it broke, and tries again, up to 3 times in one turn. When some still fail, it opens the pull request anyway and says which. The pull request then takes over each check that passed in the last 24 hours, if none of its files changed since: the ones that its `paths` name, or any file when it has none. So it does not run twice. A script that names `git`, `GW_SHA`, `GW_BRANCH`, `GW_BASE`, or `GW_PR` always runs again, and so does everything when a person presses Run again. It needs the in-session MCP server (`agentMCP`), and it does not need the switch for pull requests.

## Checks without pull requests

In a project that ships straight to its main branch, the checks run before each push, on the change merged with the latest main branch. Nothing is pushed while one fails, or while the checks cannot run. The session keeps the work, says why, and has two buttons: **Check again and ship**, and **Ship anyway** for people who may ship. Sending a message works too: the session ships after that run. With **Report results to GitHub** on, the commit gets the results after the push. What people push themselves, and reverts and cherry-picks from the web app, are not checked.

## Deploys

`/deploys` is the cross-project board — one row per project × service × environment, with what is live, its age, and whether a newer run failed or is still going. It reads only the run store, so it costs the same for forty services as for one, and it says out loud when the scan clipped rather than reporting a long-quiet lane as "never deployed". `/projects/<name>/deploys` shows the pipeline the repo declares in `.grokwork/deploy.yaml`, read from the deployed commit rather than the working tree, as a services × environments board. With deploys allowed in the project and the `deploy` feature flag on, **New deploy** asks for the services, the environment, and the branch, tag, or commit, and lists the commits that go out. Several services go out at one commit, with one notice at the end. An environment with a gate needs the capability that its settings name, takes only the main branch, and is refused when that branch moved after you looked. Each run has a page with its steps and a live log. It can be stopped while it runs, and **Deploy again** repeats it later with the same steps at the same commit, which is also how you go back to an older version. Every run has `kubectl` and `gcloud` settings of its own, which start empty, so two deploys cannot switch each other's cluster. A pipeline that uses them has to sign in and select its cluster in its own steps, for example with a service account key in a secret variable of the environment: `printf '%s' "$GCP_KEY" > "$CLOUDSDK_CONFIG/key.json" && gcloud auth activate-service-account --key-file "$CLOUDSDK_CONFIG/key.json"`. Runs queue per service+environment rather than being refused, and are never auto-resumed after a restart (shell steps are not idempotent): a run that was cut off is marked as interrupted, and a person decides whether to deploy again. Deploys need web login, like everything else that changes something. See `design-deploy-pipeline.md`.

## Deploys with GitHub Actions

The bot knows the deploys that it ran itself. For a project that deploys with GitHub Actions, choose the workflows under **Deploys with GitHub Actions**, next to the error watch (`projects.<name>.errors.watch.actionsDeploys` in the config). Each has a name for the environment, and can be limited to branches or tags (only the main branch unless you name some) and to runs with some words in their title. A workflow that deploys to several environments is added once for each. For one that is started by hand and told where to deploy, have its `run-name` say it, such as `run-name: Deploy to ${{ inputs.environment }}`. The workflow does not need `environment:`. The bot reads the runs each time it looks for errors, and a run that ended well counts as a deploy from when it ended. Runs of pull requests never count, and neither do runs from before the workflow was added. Running an old run again counts, if it is one of the last 50 good runs of the workflow. The settings and the errors page say when no run matches or GitHub cannot be read.

## Error watch

With an error source on (Google Cloud Error Reporting, Sentry, or deploys.app), a web admin can turn on the error watch in the project's settings, under Error sources. The bot then looks for new errors every 10 minutes, and every 2 minutes for an hour after a deploy. Each new error gets one investigation that only reads, up to a daily limit (5 unless changed). The cause goes to the inbox of the person who turned it on, and of the people whose pull requests were in the deploy just before the error. The error's page shows the cause with a Fix button. Errors that were there when the watch was turned on are not new, and neither is an old one that comes back.

## What the project agent hears

After a session that it started, its chat gets a line and a short report when the pull request passes or fails its checks, is reviewed, conflicts, merges, or is deployed by grokwork, and when a merge or deploy that it started ends. Such a turn can only read, so it tells you and suggests a next step, and you decide. Agents outside get the same news through the [user MCP](user-mcp.md).

## Next steps for the project agent

You can also tell the project agent what comes next: "When the login fix is merged, start the logout page. When that is merged too, deploy api to staging." It writes each step down, and grokwork carries it out later without asking a model again. A step can wait for the merge or the end of a session, for a pull request, a deploy, or another step, and it can start or continue a session, merge, or deploy. The steps are listed over the message box of the chat, where you can read, start, or cancel each one. Your access is checked again when a step runs. A step that can no longer happen is cancelled with all that wait for it, and you get a notice. A pull request that got new commits since you asked is not merged until you say so, and an environment with a gate cannot be used in a step. At most 10 steps can wait in a project, for 30 days each.

## Project memory

Agents keep short notes about a project, and every later session starts with the list. To fill it for a project that has history, press **Suggest notes** on its Memory page: a model reads past sessions and suggests notes, and you choose which ones to keep. Agents see only what you kept.

## Schedules

On a project's Schedules page (web), a member who may ship can have a task run every hour, day, week, or month: a dependency update, a security review, a report. Each run is a new session with the access of the person who saved the schedule. A run that was missed while the bot was down starts once, as soon as it is back. A schedule can have a monthly spending limit of its own, which uses the prices in Settings. A project at its own limit skips the run.

## Messages between people

People who share a project write to each other in the inbox: a subject, a text, and replies. A message can be about a session, a case, a pull request, or an issue. A hand-over is a message with an offer on it, and nothing moves until the other person accepts. Files can go with every message. A search looks in all of your conversations, and you can ask for a reminder when nobody has answered after some days. Agents can write for you when you ask them to, and every message from an agent says so. Only the people in a conversation can open it. Somebody with a Discord login also gets a direct message that names only the sender, and can turn that off. Nothing is sent as email. It needs web login. See [design-messages.md](design-messages.md).

## Notices

The inbox has one list of notices for each person: a run that ended, a review that is asked for, a pull request that is ready or could not be merged, a case that missed its deadline, a new error, a spending limit. They also come as notifications, see the next section.

## Notifications on your phone or computer

Each notice in your inbox can also come as a notification. Turn it on under **Account**, once on each device; **Send a test** shows whether it works. On an iPhone or iPad, first open Grok Work in Safari, tap Share, then **Add to Home Screen**, and open it from there (iOS 16.4 or later). It needs web login and an address that starts with `https`. Signing out on a device turns it off there. The server sends to Apple, Google, Mozilla, or Microsoft, whichever the browser uses, and they cannot read the text.

## Photos and files in a message

A message to a session or to a project's agent, a question on a pull request, a new session, a new case, and a message to a person can have up to 10 files (25 MB each, 50 MB together). Drop them on the box, paste them with Command-V, or press **+** or **Attach files**. On a phone or tablet that button has **Paste photo** too, for a photo or screenshot that you copied; your phone asks once more before it gives it to the page. It needs an address that starts with `https`. When you paste cells or text from an office app, you get the text and not the picture of it that comes along.

The project agent opens photos and screenshots (PNG, JPEG, GIF) and text files itself. It cannot open other files, such as a PDF, and says so. It can give any file of your chat to a session that it starts or continues, or to a case that it files. Everybody who can open that session or case then sees the file; before that, only you do. **New conversation** makes the agent forget earlier files, but you still see them. A chat keeps about 200 MB and then drops the oldest files.

Claude sees the photos. With Grok or Gemini as the project agent's model this is not tested; the agent is told to say so when it gets no picture. To let an agent see it in any case, attach the photo to a session.

## Files from a session

In every mode that has a worktree (investigate, plan, ship, …) the agent can send files back by writing them under the worktree and ending the reply with an `ARTIFACT:` block (or the older `DISCORD_UPLOAD:` alias), or by calling grokwork MCP `session_send_file`. Files are copied onto the session (downloadable from the web session page) and, when the unit has a Discord thread, attached there too. Paths outside the worktree are rejected. Limits: 10 files per run, 25 MiB each, 50 files / 200 MiB per session. In Discord the bot needs the **Attach Files** permission, which the install link in Settings, under Discord, asks for.

## Search

Search (`/search?q=`, Command-K on a Mac) looks through cases (key, customer ref, title), sessions (goal, label, id), tracked pull requests and issues, and recent commits, grouped by kind. Results only ever include projects the signed-in viewer can open, and an exact case key resolves straight to that case exactly as `/c/<key>` does — a key in a project you cannot open answers identically to one that does not exist. Each kind shows at most 20 matches and says how many there are. Commits are searched in one project only, so choose one first, and only its newest 300 on the main branch.

## Spend

Every finished turn records the agent, the model it ran on, and its token usage, and `/spend` (plus `/projects/<name>/spend`) folds those into a report by project, actor and session. Tokens and dollars are separate answers on purpose: a turn always contributes its tokens, but contributes dollars only when `modelRates` covers **every** class it used, so with a price missing the page says **At least $X** and names the models without one, and never shows a total that is quietly too low. Visibility is applied per turn, so the actor and session tables cannot carry a hidden project's burn rate. The session page carries the same figure for one thread.

## Spending limits

A web admin can give a project a limit for each month, in the project's settings under Workflow rules. The web admins and the project's admins get a notice in their inbox (and push) at 80% and at 100%, once each, and the project's Discord channel gets it too. With **Stop new work**, everything that would call a model in the project is refused at the limit: sessions, follow-ups, reviews, titles, schedules, automatic fixes, and the project agent. Work that waits in the queue, or that a restart cut off, is refused when its turn comes. A run that is going on is never stopped, so the month can end a little over the limit. Merging, shipping finished work, checks, and deploys need no model and go on. Raising the limit works at once. Runs whose cost is not known do not count, and do not stop a project: the page and the notices then say that the figure is a minimum. So set prices for the models you use.

## Case SLA

With `projects.<name>.sla` set, the case list and case pages mark a first-response or resolution deadline that has passed, and the filter **Late** shows only those. The people of the case also get one notice for each missed deadline. Nothing is stored but timestamps — breach is computed at render time, because a stored flag is wrong the moment a deadline passes with no writer running (the live-region fingerprint folds the flag in, so a clock crossing refreshes the badge without anyone navigating). A round is one open period: reopening a case restarts its response clocks, because a customer who came back is waiting again. Phase `answered` freezes the resolution clock only while the case sits there — the wait is the customer's — and the first-response clock is unaffected, since reaching `answered` *is* a response. A case filed before the stamps existed never breaches.

## Audit

Both surfaces write the same JSONL records under `data/audit/<date>.jsonl`. The web UI logs its mutations; the Discord command surface logs every mutating command **and every refusal**, since a refused `/reset` is exactly what an operator goes looking for. `detail.source` says which of the two wrote a row, and a run that is started records what started it (a message, a button, `/fix-ci`, `/address`, a decision card). Two things never reach the log on the Discord side: message content and prompts (a task or a customer update can carry customer data — free-text arguments like a checkpoint label are dropped, not trimmed), and local filesystem paths, which are stripped centrally because most strings that land there are git/gh stderr nobody controls.

Web admins read it at `/audit` (**More → Audit log** on a phone, the sidebar elsewhere). The filters are in the address, so a link shows the same rows. One request reads at most about 8 MB of the log; when a search stops there, the page says how far back it looked and offers to go on. Damaged lines are skipped and counted. Local paths are removed again on reading, because old rows can be from before that rule. Nothing on the page changes the log, and no MCP tool, project agent, or read-only token reads it.
