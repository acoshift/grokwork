# Reading code from outside

| Field | Value |
|---|---|
| **Status** | Built |
| **Date** | 2026-12-31 |

## Goal

An agent that runs somewhere else, with no access to the files, answers questions about a project's code through the user MCP: with few calls, from the right branch, with links to the lines, and with a token that can do nothing else.

Not in scope: search by meaning, a symbol index, OAuth sign-in for MCP clients, tokens for a single project, and how the client reaches the server.

## What is there today

`code_list`, `code_search`, and `code_read` do the basic work, but:

| Problem | Effect |
|---|---|
| The server's guide (`instructions.go`) describes sessions and never names the code tools | An agent starts a session, or guesses, where it could read |
| `code_search` returns only the matching line | Nearly every match needs a `code_read` |
| One common word fills the answer from a few files: `project` in this repository gives 200 lines out of 8 files | The file that matters is never listed |
| `code_read` opens one file | Following logic through five files takes five round trips |
| A `ref` that does not exist, `main` instead of `origin/main` included, is answered from the main branch. In `commits_list`, `main` is the checkout's own branch, which can be behind GitHub | A wrong answer that looks right |
| `code_search` reads only the main branch | No search in a pull request's branch |
| A login token has all the rights of its owner, and signs in to the web app too | An agent that only answers questions can merge and deploy, and it reads text that others wrote |

## Step 1: fewer calls, right branch

**The guide** gets a part on questions about code: search, read around the match, follow the logic to where it is decided, compare several places when they do the same job, and give the `url` with line numbers. It also says that project notes (`memory_list`) can hold what the code does not, and that a session is for work or for a question too wide to read this way. The three tools' descriptions say when to use which.

**`code_search`**

- `context`: lines before and after each match, 2 by default and 10 at most. Matches close together become one block.
- `lines` in the answer is replaced by `blocks`. A block has `from`, `in`, and `text`: one string with line numbers and a mark on the lines that match, which costs far less than one JSON object for each line. `in` is the nearest line above that starts in the first column with a letter, `_`, or `$`. That is git's own rule for files that it has no rule for: it finds the function in Go, and only the class in Java or TypeScript.
- At most 10 matches from one file, with `moreInFile` for the rest, so that every file is seen.
- `ref`, as in `code_read`. It needs a repository when the project has several.
- The whole answer stays at about 40 KB. Repositories with little to show keep all of it, and the others share the rest. A search that does not fit first loses the lines around its matches, unless `context` was given, because a wide search is a first look. `truncated` says that something was left out, and `alsoIn` names the files. Repositories without a match are only names, in `noMatchIn`.
- **Several repositories and none named** is an error for `code_read` and `code_list`, which took the first one without a word.

**`code_read`**

- `files`: up to 10 places in one call, each with `path` and, where needed, `from`, `to`, `owner`, `repo`, `ref`, and `commit`. The one-file form stays.
- They share the limit of 60 KB, in the order given. A file that no longer fits comes back with `clipped` and no content, and one that cannot be read has an `error`, while the others are still answered.

**A `ref` that is not known** is refused for agents, with close names, in `code_search`, `code_read`, `code_list`, and `commits_list`. `main` is accepted for `origin/main`. The web pages keep the old behavior, because a branch that was deleted must not break a bookmark.

How it is built:

- `codetree.Grep` stays as it is, and in-session `repo_search` with it. A second step reads the matched files with one `git cat-file --batch` and cuts the blocks in Go. `git grep -C` does not work here: with `-z`, which file names need, it prints matches and context lines with the same separator.
- Measured on this repository: 60 to 90 ms for the search and about 20 ms for the files. Two lines of context make the answer 2 to 3 times as long, which is still less than one `code_read`.
- The project agent runs the same handlers, so it gets all of this, and its prompt changes with the tools. The code page and the iOS app do not use `code_search`, and read files through `userMCPCodeRead`, which does not change.

## Step 2: read-only tokens

The person picks **Read only** when they make a token on `/account`. Old tokens stay as they are.

- **What it can do.** It acts with the web role `viewer`, whatever the role of its owner. `usermcp.ToolAllowed` then offers and accepts only the tools that read, and also asks for their `ReadOnlyHint`, so there is no second list to keep. An admin's read-only token sees only projects that the admin is a member of, because seeing all of them comes with the admin role. `inbox_read` is taken out: an agent should not mark a person's inbox as read.
- **Where it works.** Only on `/mcp/user`. `/api/user/v1` refuses it, and so does `POST /login`. That one matters most: a token that could be exchanged for a session would not be limited at all.
- **Every place that reads the role again must lower it again**: file downloads (`user_mcp_downloads.go`) and long waits (`user_mcp_session_loop.go`). One function gives the role of a principal (`userMCPRole`), and these use it. An upload link does not need it, because a read-only token cannot ask for one.
- **Its own prefix**, `gr_`. The stored hash covers the whole token, so a changed prefix does not match. An older grokwork, after a rollback, refuses it instead of giving it full rights.
- `whoami` says `readOnly: true` and lists no capabilities, and the token list and the audit log show it.

It limits what the agent can do, not what it can read: sessions, cases, logs, and notes of its owner's projects are still open to it.

## Step 3: better answers to harder questions

- **`code_search` filters**: `glob` (`*.go`), `exclude`, `matchCase`, `filesOnly` (paths and counts), and `after` for the next page, which is the path in `next` of the last answer. git sorts files by path, so no list has to be kept between calls. git knows no `{a,b}` in a pattern, so `codetree.GlobList` writes such a pattern out.
- **`code_overview`**, a new tool: for each repository its main branch and commit, the biggest folders with their number of files, the common file types, and where the README and `AGENTS.md` files are. For one repository it also gives the start of the main one, and looks one level deeper into big folders.
- **History**: `commits_list` takes `path`, and with it `from` and `to` for some lines only. It answers when, by whom, and with which pull request, where the commit's subject names one. It has a time limit of 20 seconds, because git reads the whole history for some lines.

**Tool descriptions steer agents, so measure them.** The first texts said to begin with `code_overview` and to list the files first with `filesOnly`. The 10 questions below then took 22.5 to 23.5 calls for the one in the middle (three rounds), against 16 to 17 with step 1 alone (three rounds). With texts that say what each is for, and that a search for lines comes first, it is 17 to 18.5 (two rounds). So step 3 does not make these questions faster. It answers others: where every use of something is, what a project looks like, and why a line is as it is.

The log has a line for every call, with the tool, the time, and the size but never what was asked, and shows what is missing.

## How to know that it works

Before step 1, and again after it: the same 10 real questions, on a project with several repositories, asked by an agent that has only these tools. For each one, count the calls and the size of the answers, and check the answer against the code.

- No answer gets worse.
- Half as many calls in the middle case.
- Every answer links to lines that say what it claims.

**Result** (2026-12-31, project agent on Claude Opus, one big repository):

| Version | Rounds | Calls for the question in the middle | Calls for all 10 |
|---|---|---|---|
| Before | 1 | 33 | 328 |
| Step 1 | 3 | 16 to 17 | 175 to 198 |
| All steps | 2 | 17 to 18.5 | 191 to 196 |

The answers together are about as long as before. A reader who did not know which version wrote which answer checked those of step 1 against the code. Every main answer was right on both sides. Two were better before and two after, and six were the same. One left out an exception that the answer before had. Asked five more times on each version, the old one never found that exception and the new one found it once, so this was chance. The answers with all steps were not checked like this.

The first try at step 1 had only the lines around each match, and took 21.5 calls: wide searches filled up with the files that come first in the alphabet. Showing fewer lines of more files, and naming the rest, made the difference.

Tests: a match on the first and the last line, blocks that touch, a file without a newline at its end, very long lines, binary files, the 40 KB limit, a repository that cannot be searched, an unknown `ref`, and `files` with one bad path. For tokens: every tool that is not a read is refused, for the token of an admin too, `/login` and `/api/user/v1` refuse it, and a download does not bring the role back.

## Order

| Step | Size | Ships alone |
|---|---|---|
| 1. Guide, search with context, several files, branches | Medium | Yes |
| 2. Read-only tokens | Medium. Changes access, so it is reviewed by itself | Yes |
| 3. Filters, overview, history | Medium, in three parts | Yes |

Whoever connects an agent from outside the team's own machines should wait for step 2.
