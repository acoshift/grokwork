# Questions to the project agent

| Field | Value |
|---|---|
| **Status** | Built |
| **Date** | 2026-12-30 |
| **Decided** | The builtin **operator** role is the one for questions. There is no new role and no switch. |

## Goal

A person who cannot change code asks how the product works, and the project agent reads the code and answers in plain words.

Not in scope: a new role, a separate page for questions, embeddings, answers from a database or from customer data, and answers for customers (that is an explain session).

## Who gets what

The role on the project decides, read again at every message and every tool call.

| Role | In the chat with the agent |
|---|---|
| Operator, or a role that no longer exists | Reads the project and opens cases. Every other tool is refused |
| Investigator | The same way of answering, and can start investigations |
| Builder and above | Works as before, with code search |

`Capabilities.AsksOnly()` is the first row: a role with no more than `investigate` and `draftCustomerReply`. A capability that it does not know counts as more. `!CanShip()` is the first two rows and picks the way of answering.

On the web pages and through the user MCP, the first two rows cannot merge a pull request either, take one out of the merge queue (`Capabilities.CanMergePRs()`), or close one (`githubWrites`). The last row can, with the web role member and the server's feature flags. The `merge` capability alone counts only in the chat, which merges without a confirm step: a builder does not have it, and merges from the page.

The rest of the limit is for the chat only. The web pages offer closing an issue, and commenting on an issue or a pull request, only to a role with `githubWrites`, but **the API and the user MCP accept these from any web member**, whatever the role on the project is.

## Finding the answer

Two tools, for every chat and for agents on the user MCP:

- `code_search` runs `git grep` on the commit that origin's main branch is at, never on a working tree. Without `repo` it searches every repository in the project's catalog. The catalog is the limit: a checkout that is not in it is refused. An answer has at most 200 lines, or 40 for each repository when there are many, so the first one cannot use up the answer. Since 2026-12-31 it also shows the lines around each match and takes a `ref`, see `design-user-mcp-code-reading.md`. A repository that cannot be read is named with an `error`, because silence would read as "not there".
- `code_read` takes `from` and `to`, and gives at most 1000 lines or 60 KB at once. `clipped` says that there is more. The code page still gets whole files.

Both give the address of the file's page, so an answer can link to the lines.

There is no lookup session. The agent finds the answer in its own turn, which is faster, stays private, and opens no Discord thread.

## The answer

The prompt (`projectAgentPromptPrefix`) asks for the answer first, in the person's language and without code, then the files that it comes from, for a developer who checks it. It says what the agent cannot know: customer data, settings outside the code, and whether the newest code is deployed. For money, legal, and security questions it adds that a developer should confirm. A key or password in the code is never repeated. For a change or a bug it offers a case, and opens it only once the person says yes, because others see a case and it can start a thread on Discord.

Ten real questions on a big project were asked before this shipped, and each answer was checked against the code. Every main answer was right, a password was refused, and a request for a change ended in the offer of a case. The mistakes were in details, mostly one integration described as if it were all of them, which is why the prompt has a rule about that and why a developer should confirm answers about money.

These are instructions to a model and not a guarantee. The table above is enforced by the server.

## Grok

Grok cannot be limited to grokwork's tools: a chat on it reaches every tool server of the host's Grok login, and only the prompt says not to. So Grok needs a role that may already run commands on this host (`CanInvestigateShell`):

- A chat is refused with the reason while the agent's model is one of Grok's (`ProjectAgentAllowed`). It is checked when a message is sent, when a turn starts, and before a report.
- `agentMCPAlways` has no effect on investigations by the others (`AgentMCPAlwaysFor`).

## No new access

Members of a project can already read all its code on the code page. A password in the code was visible to them before this.
