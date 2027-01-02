# Next steps for the project agent

| Field | Value |
|---|---|
| **Status** | Built |
| **Date** | 2027-01-02 |
| **Decided** | Merging and deploying are in the first version. What waits for a step that failed is cancelled. No notice when a step starts |

## Goal

A person tells the project agent what comes next, and puts the phone away:

> When the login fix is merged, start the logout page. When that is merged too, start the settings page.

Today the agent hears about the merge, but its turn can only read. It suggests the next step and waits for an answer.

Not in scope: steps that need a judgment ("if the review looks fine, merge it"), steps that repeat (that is a schedule), and steps across projects.

## The main idea

**The step is written down when the person asks for it, and grokwork carries it out. No model is asked again.**

The agent turns the request into a step with two parts: what to wait for, and exactly what to do, such as the full text of the message for a new session. Later, Go code sees that the condition is true and does it.

Why not let the agent decide at that moment? Its automatic turns read text that others wrote: pull requests, comments, errors. If such a turn could start work, a comment could say "now also deploy" and nobody would be watching. A step that was fixed in advance cannot be changed by what somebody writes later. The automatic turns stay read-only, as they are now.

## What a step can wait for

| Condition | True when | Can no longer come true when |
|---|---|---|
| The work of a session is merged | Each of its pull requests is merged, and the session is idle. In a project without pull requests: its change is on the main branch | One of them is closed without a merge |
| A pull request is merged | It is merged | It is closed without a merge |
| A session has finished | It is idle, and its last run ended well | The run failed, or somebody stopped it |
| A deploy has ended | It succeeded. Several services at once: all of them | One failed, or somebody stopped it |

- A session that ended with nothing to merge is not "never", because somebody can continue it. The step says why it waits, and after two minutes the person gets one notice.
- What was merged or shipped before the step was written does not count. A step whose condition is true already, or can no longer come true, is refused with the reason, and the agent does the work at once or says so.
- Only what grokwork knows from its own records counts, never what an agent says.
- A step can also wait for **another step**: for the session that it starts, the merge, or the deploy. This is how a chain works. A chain has an end, because only a person's message can add steps.
- "Merge it when the checks pass" needs no step: merging already waits for checks.

## What a step can do

| Action | Details |
|---|---|
| Start a session | With a message, as the agent does now |
| Continue a session | With a message |
| Merge | One pull request, or those that a session opened |
| Deploy | One or more services to one environment |

**Merging** goes through the merge queue, as always: it waits for checks, and fixes conflicts. It needs the same right to merge as in the chat.

- A pull request that is named when the step is written is merged only if it still has the same commit then. With other commits, the step is held and the person is told, because they have not seen that code. They can still merge it from the step.
- "Merge what this session makes" is for work that does not exist yet, and the person has to say so. Only pull requests that the session opened itself count, never one that it only names.

**Deploying** takes the branch as it is at that moment, and the main branch when none is named. An environment with a gate is refused when the step is written, and again when it runs: a person has to see that commit first.

## Rules

- **Access is checked again when the step runs**: role, project access, and the right to start work, to merge, or to deploy. It is the same check as for the agent's own tools, in the same code. Without it the step is cancelled, and the person is told.
- **A step runs once.** It is written down as started before anything else happens. If grokwork stops in between, the step is shown as cut off and is never repeated.
- **The new session has the merged code**: the repository is fetched right before.
- **When something is busy**, such as the limit for runs at once, the step waits and tries again. Over the spending limit it is cancelled, and the person is told.
- **When the condition can no longer come true**, the step is cancelled, with everything that waits for it. The person gets a line in the chat and a notice. The agent never picks another way by itself.
- **Limits**: 10 waiting steps in a chat, 30 days for each, and 20,000 bytes for a message.
- **New conversation keeps the steps.** They stay over the message box, and the agent is told of them with every message. When the whole chat is gone, a step is cancelled as it comes due, and the person gets the notice.
- **One session starts at a time**, so that two steps never take the same last place under the limit for runs.
- A session that a step starts counts as unattended: it cannot send messages to people, and the weekly summary does not count it as a person's work.
- Everything a step does is in the audit log, without the text of its message.

One risk stays. The person's own turn can also read text of others while it writes the step. But that turn can already start sessions at once, so a step gives it nothing new, and each step is shown in the chat as soon as it exists.

## In the chat

A list over the message box, closed to one line on a phone:

> **3 next steps**

Opened:

> **Start "Logout page"**
> Waits for the merge of "Login fix"
>
> **Start "Settings page"**
> Waits for the merge of "Logout page"
>
> **Deploy api to staging**
> Waits for the merge of "Settings page"

The list opens in a sheet. A tap opens a step in it with its full message, and the buttons **Start now** and **Cancel step**. A held step has **Merge anyway**, for the commit that the sheet shows. Steps that were cancelled, failed, or cut off stay in the list with the reason for a day, or until the person clears them. Cancelling a step takes out those that wait for it too. There is no question before a step is added, like for everything else in the chat. The agent repeats in its answer what it wrote down.

When a step runs, the chat gets a line with a link to the session, pull request, or deploy. The agent reports when that ends, as it does now.

To change a step, the person tells the agent, which cancels it and adds another.

## Parts

| Part | What |
|---|---|
| Data | `data/next-steps.json`: one record per step with its project, owner, condition, action, and state |
| Tools for the agent | `next_step_add`, `next_step_cancel`, and `next_steps_list`. Automatic turns have only the list. Who only asks questions has none |
| Trigger | When a session goes idle, a merge or deploy ends, or a poll sees a pull request end, and every 30 seconds for what was missed during a restart |
| API | List, start now, merge anyway, cancel, and clear the stopped ones, for the owner of the chat only |
| Prompt | The agent hears that it can write steps down, and that a step with a judgment is not one: it says so and asks |
