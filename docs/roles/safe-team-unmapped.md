# Unmapped members and Safe Team Mode

What a member of a project may do when nobody gave them a role: neither their own (`capabilityByUser`) nor one of a team (`capabilities`).

Safe Team Mode is **Limit members who have no role** in the web app, under the project’s **Settings → People**.

Source: `Config.ResolveCapabilities` in `internal/config/capabilities.go`.

---

## Resolution order

The person must be a member of the project (or a web admin, in the web app). Then:

1. If the **actor id** maps in `capabilityByUser` → resolve that template (project overlay, then builtin).  
2. Else/also: every **team** the actor belongs to, in sorted-key order → OR-merge the flags of its `capabilities` template. A team with no `capabilities` grants access only and is not a hit.  
3. If any of them names a template that exists → return the merged caps. If they name only ones that do not exist → **zero caps**, never the default below.  
4. **Unmapped:**  
   - **Safe Team Mode on** → `safeTeamDefaultTemplate` (default **`investigator`**). Unknown template name → **zero caps** (fail closed).  
   - **Safe Team Mode off / unset** → builtin **`builder`** (for projects with engineers only).

Multiple templates OR-merge boolean flags (any true wins).

---

## Safe Team Mode **on** (default unmapped = investigator)

| Effect | Detail |
|--------|--------|
| Unmapped allowlisted users | Get investigator-class caps (unless default template overridden) |
| No silent eng elevation | Eng **must** be mapped to `builder` / `approver` / `admin` |
| Queued tasks | Execute-time re-check can **tighten** already-queued work (PR/token off) when caps demote |
| Settings | **People** lists members without a role as **Project default**, with the role they act as |

**Default template** is configurable (`safeTeamDefaultTemplate`). Common choices:

- `investigator` — support-safe (default)  
- `operator` — investigate + draft, no escalate  

---

## Safe Team Mode **off**

| Effect | Detail |
|--------|--------|
| Unmapped | Builtin **builder** (`investigate` + `startSessions` + `githubWrites`) |
| Intent | The whole project acts as eng |
| Risk | Support on the same allowlist can freeform-fix |

Turn Safe Team Mode **on** for mixed support+eng projects.

---

## Rollout checklist

1. Put eng on a team with `capabilities: "builder"` (or higher).  
2. Give the support team `investigator` or `operator` (optional if the default is already investigator).  
3. Under **Settings → People**, look for members shown as **Project default**.  
4. Turn on **Limit members who have no role**.  
5. Spot-check: support freeform does not open PRs; eng freeform still ships.  

---

## Web and Discord resolve identically

Both call `ResolveCapabilities(project, userID)`. There is no guild-role lookup on either path, so a team membership means the same thing in chat and in the web UI.

| Implication | Action |
|-------------|--------|
| Nothing is Discord-only any more | One team grant covers both surfaces |
| Unmapped actor under Safe Team | Gets the default template (investigator) on both paths |

---

## Common denials after enabling Safe Team

| Symptom | Cause |
|---------|-------|
| Eng cannot open PRs | Unmapped → investigator |
| “You're not allowed to start fix tasks” | Zero or investigate-only caps |
| Support suddenly can ship | Safe Team **off** (builder default) or mis-mapped to builder |
| Nothing is allowed | The role that was given, or the default one, does not exist |

See individual role docs and [support-case-guide.md](../support-case-guide.md) admin note.
