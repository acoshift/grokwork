# Support guide: cases

How to open and run support cases with Grok Work, in Discord or in the web app.  
You do **not** need Git or an IDE. In Discord, everything happens in a thread. In the web app, each case has its own page ([below](#in-the-web-app)).

**Audience:** customer support / success (investigators).  
**Prerequisite:** you are a member of the project, directly or through a team. Discord server roles do not count. For Discord, the channel must also be mapped to that project. If `@Grok` refuses or does nothing, ask an admin.

---

## Mental model (30 seconds)

| Concept | Meaning |
|--------|---------|
| **Case** | One customer problem = one **thread** (or one page in the web app) = one session |
| **Case key** | The short name of a case, such as `WEBAPP-14`. It never changes. The web app shows it, and `/c/WEBAPP-14` opens the case |
| **Phase** | Where the case is in its lifecycle (`intake` → `investigate` → `answered`, or `fixing` → `shipping` → `closed`) |
| **Investigate** | Read-only: Grok can search code/logs and explain; it **does not open PRs** or ship code. “What we know” on the case page is filled from its reply |
| **Escalate** | Hand the case to engineering for a code fix (phase becomes `fixing`) |
| **Answer** | Knowledge path: you have a reply for the customer; no code change needed |

Always mention the bot first: `@Grok …`.

---

## Quick start (happy path)

1. In the support channel, open a case:

   ```text
   @Grok /case high Checkout fails on iOS after payment
   ```

   Optional severity: `low` · `medium` (default) · `high` · `critical`  
   Optional ticket id: `ref:CS-1234`

   Example with both:

   ```text
   @Grok /case high ref:CS-1234 Customer cannot complete checkout on iOS
   ```

2. Grok opens a **thread** (phase **intake**). Work inside that thread, or on the case’s page in the web app.

3. Investigate (paste customer notes, screenshots, error text):

   ```text
   @Grok /investigate Customer on iOS 18, app 4.2.1. Payment succeeds in Stripe but order stays pending. Screenshot attached.
   ```

   You can also send a normal freeform message after the case is open; it usually promotes the case into investigate and runs the same way.

4. When you know the customer-facing answer (no eng needed):

   ```text
   @Grok /answer Please reinstall the app and update to 4.2.2; known race fixed last week.
   @Grok /customer-update Please reinstall the app and update to 4.2.2. If it still fails, reply with your order id.
   @Grok /close answered
   ```

5. When eng must change code:

   ```text
   @Grok /escalate Repro steps in thread; stack trace in attachment. Suspect order-status webhook.
   ```

   Engineering continues in the **same thread**. When fixed and the customer can be told:

   ```text
   @Grok /customer-update We shipped a fix in 4.2.3; please update and try again.
   @Grok /close fixed
   ```

---

## Command reference

Every command requires `@Grok` first.

### `/case` — open a case

```text
@Grok /case [severity] [ref:ID] <customer-facing title>
```

| Piece | Required | Notes |
|-------|----------|--------|
| severity | no | `low` / `medium` / `high` / `critical`, or `sev4` to `sev1` (`sev1` is critical) |
| `ref:ID` | no | External ticket / CRM id |
| title | **yes** | Short description; becomes the case title |

- Opens a thread if you are in a parent channel.  
- Sets **Mode=case**, phase **intake**.  
- In a thread that is already a fix or another kind of session, `/case` is refused; start a new message in the parent channel.  
- `/case` again in an open case files it again with the new title and severity: the phase goes back to intake, and the key stays.  
- Closed cases cannot be reopened with `/case` — use `@Grok /reopen` (or `/reopen fixing`) in the same thread, or open a **new** case.

### `/investigate` — dig without shipping

```text
@Grok /investigate <what you know / what to check>
```

- Read-only analysis (code search, explain, gather evidence).  
- **No pull request, no push to main.**  
- Prefer this over freeform if you want to be explicit.  
- Attach logs/screenshots on the Discord message when possible.

### `/escalate` — hand to engineering

```text
@Grok /escalate [optional note for eng]
```

- Case only; run **inside the case thread**.  
- Phase → **fixing** (Mode stays **case**).  
- An engineer who escalates takes the case. When support escalates, the board shows that it needs an engineer until one takes it. Escalating again does not remove the engineer.  
- Needs escalate permission (`fileEscalation` or builder-class caps). The **Investigator** role includes this and **Operator** does not; if you get “not allowed,” ask an admin.  
- Next eng run gets an escalation package (context for the fix).

### `/answer` — knowledge / non-code resolution path

```text
@Grok /answer [optional draft text for the customer]
```

- Phase → **answered**.  
- Optional text is stored as a sanitized customer update.  
- Follow with `/customer-update` if you need to refine the wording, then `/close answered`.

### `/customer-update` — set what you can send the customer

```text
@Grok /customer-update <text safe for the customer>
```

- Or `@Grok /customer-update` alone to **show** the current text.  
- The bot **redacts secrets** (tokens, keys, internal paths, etc.). Prefer plain language; no internal repo paths or stack dumps.  
- Use this as the source of truth for what you paste into email/CRM.

### `/close` — finish the case

```text
@Grok /close [resolution] [optional note]
```

| Resolution | Typical use | Label |
|------------|-------------|--------|
| `answered` | (default) knowledge / config / how-to | done |
| `fixed` | eng shipped a fix | done |
| `duplicate` | same as another case | done |
| `wontfix` | not fixing | abandoned |
| `escalated_external` | handed outside the team | abandoned |

- Only the case **owner**, co-owner, or a **project admin** (a team whose `capabilities` template grants `adminProject`) can close (investigators who own the case can close).  
- Closed cases are **frozen** (no more investigate/answer/customer-update) until `@Grok /reopen` (or `/reopen fixing`).

### `/reopen` — resume a closed case

```text
@Grok /reopen [investigate|fixing]
```

- Default phase is **investigate**; use `fixing` when eng work should continue.  
- Clears resolution fields; **keeps Mode=case and dossier**.  
- Investigators (investigate / fileEscalation / startSessions) or the case owner can reopen.  
- Do **not** use `/case` on the same closed thread — that refuses clobber.

### `/board cases` — list cases

```text
@Grok /board cases
```

Lists the cases of **this channel’s project**, grouped by phase, closed ones too.  
Other board filters (`running`, `queued`, `waiting`, `stale`, labels, `all`) still work for team activity.

---

## In the web app

You need the web role **member** or **admin**, and the server must allow starting sessions. The same project roles apply as in Discord.

**Open a case:** project → **Cases** → **New case**. Give a title, how bad it is, and optionally the customer’s reference, what happened, and files, then **File case**. With a description or files, Grok starts to investigate at once.

**Find a case:** **Cases** in a project, or for all projects. You can show your own cases, those without an engineer, late ones, and closed ones.

On the case’s page:

| Button | Same as |
|--------|---------|
| **Open session** | The conversation with Grok. Write there to investigate further |
| **Write to customer** | `/customer-update` |
| **Mark answered…** | `/answer` |
| **Escalate** | `/escalate` |
| **Close case…** | `/close`, for the owner, a co-owner, or a web admin |
| **Reopen…** | `/reopen` |
| **Link a case…** | Connects another case of the same project by its key |
| **Send to someone…** · **Hand over…** | Writes to a colleague, or offers them the case. It moves only when they accept |

---

## Lifecycle (phases)

```text
  /case
    ↓
 intake ──/investigate or freeform──► investigate
    │                                      │
    │                    /answer           │ /escalate
    │                         ↓            ↓
    │                     answered      fixing  (eng implements)
    │                         │            │ first open PR
    │                         │         shipping
    │                         │            │
    └──────── /close ─────────┴────────────┘
                         closed
                            │
                     /reopen [investigate|fixing]
```

| Phase | You can… |
|-------|----------|
| **intake** | Investigate, freeform, escalate, answer, close |
| **investigate** | Keep investigating, escalate, answer, close |
| **answered** | Refine `/customer-update`, close; freeform may re-open investigate |
| **fixing** | Eng work in-thread; still set customer update and close when done |
| **shipping** | The fix has an open pull request. Same as fixing |
| **closed** | Read-only until `/reopen`; or start a **new** `/case` |

---

## What support **cannot** do (by design)

With the **Investigator** role, which members without a role get when Safe Team Mode is on:

| Action | Result |
|--------|--------|
| Freeform “please fix this in code and open a PR” | Blocked or coerced to investigate-only — **no PR** |
| `/start fix …` without escalate rights | Denied |
| Ship, or merge or close a pull request | Not available to support templates, in the web app either |
| Reopen a closed case with `/case` in the same thread | Refused — use `/reopen` (or open a new case) |

If you need a code change: **`/escalate`**, then ping eng in the thread.

---

## Tips that save time

1. **Put facts in the first investigate message** — OS/app version, steps, expected vs actual, order/user id (non-secret), timestamps.  
2. **One case per problem** — don’t pile unrelated issues into one thread.  
3. **Use `ref:`** so CRM and Discord stay linked.  
4. **Customer text goes only through `/customer-update`** — never paste raw secrets or internal paths into customer channels.  
5. **`/status`** — owner, phase/label, queue, PR (if eng opened one).  
6. **`/brief`** — sticky summary of goal / done / left (useful after hand-off).  
7. **Queue** — if Grok is busy, follow-ups queue; `/queue`, `/cancel-mine` if needed.  
8. **Attachments** — screenshots and logs on the Discord message are included in the run context.

---

## Escalation checklist (for eng)

When you `/escalate`, leave eng a complete package:

- [ ] Repro steps (or “not reproducible; customer report only”)  
- [ ] Environment (prod/staging, app version, platform)  
- [ ] Relevant IDs (`ref:`, order id, account id — non-secret)  
- [ ] What you already checked (and ruled out)  
- [ ] Desired customer outcome  

Eng continues in the **same thread** (Mode stays **case**). Support can still draft `/customer-update` and `/close fixed` after the fix lands.

---

## Common errors

| Bot says… | What to do |
|-----------|------------|
| “You're not allowed to open cases…” | Ask an admin to give you a role on the project that can investigate |
| “This thread is already a **fix** session…” | `/case` belongs in a **new** thread from the parent channel |
| “This case is **closed**…” | `@Grok /reopen` (or open a **new** `/case`) |
| “You're not allowed to escalate…” | Need escalate/fileEscalation or builder mapping — ask admin |
| “Customer update empty after sanitizer” | Text was only secrets/paths; rewrite in plain language |
| “You're not allowed to use Grok on project …” | You are not a member of the project; ask an admin |
| Silent / no reply | Check that you mentioned the bot and that it can read the channel |

---

## Admin note (for ops setting up support)

In the project’s **Settings** (web admins only):

1. **People**: put engineers in a team with the role **Builder**. Do this first, or step 3 makes them investigators.  
2. **People**: put support in a team with the role **Investigator** or **Operator**.  
3. **People → Members with no role**: turn on **Limit members who have no role** (Safe Team Mode), and choose what they act as. Investigator is the default.  
4. **General → New sessions**: set **Start in** to **Case** if the project is for support.  
5. **General → Cases**: optionally choose the first part of a case’s key.  
6. **Case deadlines**: optionally set minutes for each severity. An empty field means no deadline.

---

## SLA clocks (if your project has them)

Admins can set deadlines per severity (project **Settings → Case deadlines**).
When they are set, each case carries two clocks:

| Clock | Starts | Stops |
|---|---|---|
| **First answer** | when the case is filed (or reopened) | the first `/customer-update` or `/answer` |
| **Solved** | same | `/close` |

Three things worth knowing:

- **`/escalate` is not a response.** It tells engineering, not the customer. Only
  an answer to the customer stops the first clock.
- **`answered` pauses the second clock.** While the case waits on the
  customer, it shows *Paused* instead of counting — that wait is
  theirs. If the case comes back to you, the clock runs again.
- **`/reopen` starts a fresh round.** The customer is waiting again, so the case
  needs a new first answer.

Late cases say so in red on the case board and on the case page, and the
board's filter **Late** (**Only late ones** on a desktop) shows only those.
Nothing is stored as "late": it is worked out from the timestamps each time a page is drawn, so a
target changed in settings re-judges every open case immediately.

---

## Cheat sheet

```text
@Grok /case high ref:CS-99 Title here
@Grok /investigate <notes + context>
@Grok /answer [optional draft]
@Grok /customer-update <safe text for customer>
@Grok /close answered

@Grok /escalate <note for eng>
@Grok /close fixed

@Grok /board cases
@Grok /status
@Grok /help
```
