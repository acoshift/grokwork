# Grok Work

Run coding agents on your own machine, and work with them from your phone.

Tell an agent what you need. It works in its own copy of your code, runs the checks, and opens a pull request. You get a notification when something needs you, read it, and merge. Grok Work is one Go program for a team or for one person, and it runs the Grok, Claude, and Gemini command line tools that you already use.

![Today, the list of projects, and a chat with a project's agent, on a phone](docs/images/phone.png)

## What it does

**Tell an agent what to do**
- Each project has an agent that you chat with. It answers questions about the code, starts and continues sessions, and can merge and deploy when you ask and your role allows it.
- Say what comes next, such as "when that is merged, start the next one", and it happens without you.
- Start a session yourself, or from a GitHub issue, a Linear or ClickUp ticket, a customer case, an error, or a review.
- Each session has its own git worktree and branch, so many can run at once.
- Schedules start work every hour, day, week, or month.

**Know what needs you**
- **Today** shows what waits for you, what is ready to merge, and what conflicts.
- **Notifications** come to your phone and computer: a run ended, a pull request is ready, a new error, a missed deadline.
- **Messages** let the people of a project write to each other, and hand work over. An agent can write one for you.

**Review and ship**
- A quick review says if a person has to read a pull request, and why. A deep review looks closer when you ask for it.
- Checks can run on your machine instead of a CI service, on the change as it will be after the merge.
- The merge queue waits for checks, and starts an agent when something fails or conflicts.
- Deploys follow a pipeline that is in your repository. The error watch looks for the cause of new errors after them.

**Keep control**
- Roles for each project say who can ask, change code, merge, and deploy.
- Spending limits, prices for each model, and the plan limits of each account.
- An audit log of what people and agents did.

![Today on a computer](docs/images/desktop.png)

The web app has a design each for phone, tablet, and desktop. On a phone, add it to the Home Screen: it then opens like an app and can send notifications.

## Where Discord fits in

Discord is optional. Without a bot, everything works in the web app. With one, notices and direct messages also go to Discord, and `@Grok fix the flaky test` in a channel starts a session in a thread. See [docs/discord.md](docs/discord.md).

## Set it up

You need:

- Go 1.27.5 or later, and [Bun](https://bun.sh) to build the web app
- `git`, and `gh` signed in with access to your repositories
- at least one agent, signed in: [`grok`](https://x.ai), `claude`, or `agy` for [Gemini models](#gemini-models)
- an OAuth app at GitHub, Google, or Discord, for [login](docs/login.md)

```bash
git clone https://github.com/acoshift/grokwork.git
cd grokwork
cp config.example.json config.json
```

Change these in `config.json`, and remove the sample projects and settings that you do not use:

| Setting | What |
|---|---|
| `projects` | A name for each project, and the full path of its folder |
| `model` | The model for new sessions |
| `webPublicBaseURL` | The address that people open. Notifications need `https` |
| `webAuth` | Login with GitHub, Google, or Discord, the admins, and the features that are on, such as `startSessions` |

Login is on by default, and Grok Work does not start until it is [set up](docs/login.md). To try it on your own machine first, turn login off with `"webAuth": { "enabled": false }`, and set `httpListen` to `127.0.0.1:8787` so that only your machine reaches it. Without login, everyone who can open the address is an admin, who can read everything and change the settings, and nobody can start work from the app.

Then build and start:

```bash
./build.sh
```

```bash
./grokwork
```

Open `http://localhost:8787`. Most other settings are in the app, under **Settings** and in each project.

On a Mac, [launchd](docs/macos-service.md) keeps it running. There is also a [Docker image](docs/docker.md).

## Security

- **Agents run commands on your machine as your user.** With `yolo` on, which unattended work needs, they do not ask first. Use a machine and accounts where that is fine.
- **Login is on by default.** When you turn it off, everyone who can open the address is an admin. By default that is every machine in your network, not only your own.
- Keep it on a private network, such as Tailscale, also with login.
- A project with no members is closed to everyone but web admins.
- `config.json` holds tokens and is ignored by git. Never commit it.

## Gemini models

Gemini runs on Google's Antigravity CLI, `agy`, with your own sign-in or key. [docs/gemini.md](docs/gemini.md) has the setup, and what to do when you signed in over SSH on a Mac.

## Documentation

| | |
|---|---|
| [How it works](docs/features.md) | Worktrees, reviews, checks, deploys, error watch, spending, notifications |
| [Configuration](docs/configuration.md) | Every setting and environment variable |
| [Login and accounts](docs/login.md) | Login providers, linked logins, names on commits |
| [Roles](docs/roles/README.md) | Who can do what |
| [Discord](docs/discord.md) | The bot and its commands |
| [Support cases](docs/support-case-guide.md) | From a customer's report to a fix |
| [User MCP](docs/user-mcp.md) | Let your own agents use Grok Work |
| [User API](docs/user-api.md), [Machine API](docs/api-v1.md) | JSON APIs |

## Develop

```bash
go test ./...
```

`./build.sh` builds the web app and then the program that holds it. `go build` alone takes the web app that was built last, however old it is, and in a fresh checkout there is none. To work on the web app, run the server and `bun run dev` in `webapp/`.

[AGENTS.md](AGENTS.md) explains the code, and [webapp/DESIGN.md](webapp/DESIGN.md) the design of the web app.
