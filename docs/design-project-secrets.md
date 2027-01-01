# Project secrets

| Field | Value |
|---|---|
| **Status** | Steps 1 and 2 are built. Step 3 is for later |
| **Date** | 2027-01-01 |

## Goal

Tests often need a value that is not in the repository: the address of a test database, a key for a test account. An admin stores it once for the project, and the agents and checks that run tests get it as an environment variable.

Not in scope: secrets for production, secrets for deploys (they have their own, per environment), files, a secret per person, and secrets from an outside store.

## What is there today

| Who runs the tests | What it gets |
|---|---|
| An agent in a session | The environment of the grokwork process, without known credentials (`grokrun.FilterChildEnv`). Nothing per project |
| A check (`.grokwork/checks.yaml`) | A short fixed list (`checks.Engine.env`). Nothing per project |
| A deploy | Variables and secrets per environment (`projects.<name>.deploy.environments`), masked in its logs |

So a test that needs a value is skipped or fails. People help themselves with the chat, which keeps the value in the history and sends it to the provider of the model, or with the shell settings of the host, which reach every project.

**Which value wins** was tried with the real programs, with the same name also set in `~/.zshrc`:

| Program | The agent's shell sees |
|---|---|
| Claude Code | grokwork's value |
| Antigravity (Gemini) | grokwork's value |
| Grok | **the one from `~/.zshrc`**: its shell reads the settings again |

## What an admin sees

Settings of the project, **Secrets**:

> Agents and checks in this project can read these. Use test accounts and test databases only, never production. Deploys have their own secrets.

- A list of names, with when each was last changed. Values are never shown again.
- Add: a name and a value. The value may have several lines.
- Replace, and Remove.
- Only web admins see the page and change it, as with the secrets of deploys.
- A warning beside a name that the shell settings of this host set too: "On Grok, the value in this server's shell settings is used. Remove it there."

A value that is not secret belongs in the repository, in the script of the check or in the tests.

## Who gets them

| Run | Gets the secrets |
|---|---|
| A session that changes code, also one from a schedule or a merge fix | Yes |
| Checks of a pull request, of a session, and before a direct ship | Yes |
| Questions, explain, investigate, plan, operate | No |
| Pull request and commit reviews | No: they read what others wrote |
| Error investigations | No: a stranger can write the text of an error |
| The project agent's chat | No: it has no shell |
| Anything about a pull request from a fork | No. Its checks do not run here already, and its sessions get none |
| Another project | No |
| Titles, quick reviews, and other one-off calls | No |

They are read at each run, so a change reaches a session with its next message.

The agent is told the names only: "These environment variables are set for tests: `TEST_DB_URL`. Use them by name. Do not print them, and do not write their values into files, commits, pull requests, or replies."

## Names

Letters, digits, and `_`, at most 50 per project, 32 KB each. Names that would change how the agent, git, or the shell works are refused: `PATH`, `HOME`, `SHELL`, `TMPDIR`, `ZDOTDIR`, `BASH_ENV`, `NODE_OPTIONS`, and everything that starts with `GW_`, `GROK`, `CLAUDE`, `ANTHROPIC_`, `GEMINI_`, `AGY_`, `GH_`, `GITHUB_`, `GIT_`, `LD_`, or `DYLD_`.

## Keeping values out of sight

Values are replaced by `••••` in one place for deploys, checks, and agents (`internal/redact`). It holds back text that can be the start of a value, so one that arrives in two pieces is found too. It also finds the forms in which tools print a value: the decoded base64, the password of a URL by itself, the value as it is in JSON, and each long line of a key, because a log prints a key line by line.

| Place | Where it is masked |
|---|---|
| Live text, activity, the reply, the history, Discord | In `grokrun`, as the text leaves the program, like the local paths of Gemini. New code gets it without doing anything |
| Errors and grokwork's own log | The same place: `Result.Text`, `Error`, and `Stderr` |
| Logs of checks | Around the log file, as in deploys |
| What an agent writes through grokwork's tools: messages, project memory, storage | In the bridge (`Service.MaskArgs`) |
| Files that an agent hands out | A file with a value in it is refused (`persistSessionFile`), since a changed file would be worse than none |
| The audit log | Never has a value. It says who set or removed which name |
| The settings API, `config_get`, every agent tool | Names only. No agent tool can set or read a secret |

A value shorter than 8 characters is refused. To hide one such as `test` would also hide that word in every reply about tests.

**Commits.** An agent pushes by itself, so grokwork cannot stop a value in a commit. After each run that changed code it looks for the values in every commit of the session that the main branch does not have (`gitworktree.AddedLines`), in the messages too, and also when a later commit takes the line out again. When it finds one, the session and the inbox of its owner say so, with the file and the name of the secret, and that it has to be replaced. It goes away when the secret gets a new value. Before a direct ship, where grokwork pushes, it holds the push back.

## What this does not protect against

- **An agent that can use a secret can read it.** Masking stops accidents. It does not stop an agent that was talked into sending the value somewhere, or that writes it in another form.
- **There is no wall between projects on the host.** Agents run as the same user as grokwork, so one with a shell can look for `config.json`. That is so today for every other credential in it ([design-agent-sandbox.md](design-agent-sandbox.md)).
- **The programs keep their own transcripts** in the home folder, and the provider of the model sees what a command prints.

This is why the page asks for test accounts only.

## How it is stored

`projects.<name>.secrets` in `config.json`: a name with its value and the time of the last change, and a number that goes up with each one (`config.ProjectSecrets`). The file is readable by its owner only and written in one step, and it holds the secrets of deploys already. The field gets the care that those have: `Snapshot` has names only, and a save of other settings keeps it.

## Checks and results that are taken over

A check is not run again when it passed on the same files within a day (`Engine.reuse`). With secrets that is not enough, since another database can give another result. A run therefore records a number that goes up with each change of the project's secrets, and only results with the same number are taken over. The number says nothing about the values.

## Steps

1. **Secrets for sessions and checks.** Storage, the settings page, who gets them, the note to the agent, masking everywhere in the table, the audit log, results that are taken over, and the warning about the host's shell settings. This is useful by itself and must not ship without the masking.
2. **Secrets in commits.** The look after each run and before a direct ship.
3. **Later, if somebody needs it:** a check that names the secrets it wants, so that the others do not get them; secrets for one repository of a project with several.

## Tests that matter most

- A table of every kind of run that says whether it gets the secrets. A new kind without a row fails.
- A stand-in program that prints a value whole, in two pieces, in an error, and on stderr: it is in no reply, history file, live text, log, or Discord message.
- No answer of the API or of an agent tool has a value, read from all routes as the existing test for deploys does.
- A secret of one project is not in the environment of another.
- A session on a pull request from a fork gets none.
- With the real programs, by hand: each of the three sees the value, and Grok shows the warning when the host sets it too.

## Questions

| Question | Suggestion |
|---|---|
| Who may change them? | Web admins only, as for deploys |
| Do sessions of schedules get them? | Yes. They run tests too, and a schedule belongs to somebody who may ship |
| Do investigations with a shell get them? | No at first. They look for a cause and seldom run tests |
| Every check gets every secret? | Yes at first. Step 3 can narrow it |
