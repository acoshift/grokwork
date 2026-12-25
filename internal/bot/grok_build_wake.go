package bot

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log"
	"strings"
	"time"

	"github.com/acoshift/grokwork/internal/config"
	"github.com/acoshift/grokwork/internal/cursorkey"
	"github.com/acoshift/grokwork/internal/grokbuild"
	"github.com/acoshift/grokwork/internal/sessionstore"
)

const (
	wakeAttempts    = 4
	wakeSendTimeout = 15 * time.Second
	wakeMaxBackoff  = time.Minute
)

// CursorKeys returns the store of personal Cursor API keys, shared with the web
// server. It may be nil, which the store's methods accept.
func (b *Bot) CursorKeys() *cursorkey.Store {
	if b == nil {
		return nil
	}
	return b.cursorKeys
}

// cursorAPIKey is the key that wakes agents for this account: its own, else the
// host's.
func (b *Bot) cursorAPIKey(actorID string) string {
	return cmp.Or(b.CursorKeys().Key(actorID), b.cfg.GrokBuildAPIKey())
}

// GrokBuildWakeAllowed reports whether the hook is on for this account and
// there is a key to send with.
func (b *Bot) GrokBuildWakeAllowed(actorID string) bool {
	return b != nil && b.cfg.GrokBuildHookAllowed(actorID) && b.cursorAPIKey(actorID) != ""
}

// SetGrokBuildWake makes agentID the Grok Build agent that is woken each time
// the session goes idle, or clears it when agentID is empty. The caller has
// checked that actorID may see the session and use the hook.
//
// idle reports that the session is idle already: no wake is coming for the run
// that just ended, so the agent should read it now. The write comes before the
// check, so a run ending in between is reported by idle, by a wake, or by both,
// and never by neither.
func (b *Bot) SetGrokBuildWake(threadID, agentID, actorID string) (idle bool, err error) {
	if agentID == "" {
		actorID = ""
	} else if !grokbuild.ValidAgentID(agentID) {
		return false, errors.New("agentId must be a Grok Build agent id (bc-<uuid>)")
	}
	_, ok, err := b.sessions.Patch(threadID, func(e *sessionstore.Entry) {
		e.WakeAgentID, e.WakeActorID = agentID, actorID
	})
	if err != nil {
		return false, err
	}
	if !ok {
		return false, errors.New("no session")
	}
	return !b.threadBusy(threadID), nil
}

// sessionIdle runs once a session has no run and an empty queue.
func (b *Bot) sessionIdle(threadID string, outcome runOutcome) {
	b.notifyAgentChats(threadID, outcome)
	b.wakeGrokBuild(threadID, outcome)
	b.sendSessionWebhook(threadID, outcome)
}

// wakeGrokBuild tells the Grok Build agent following a session that it is idle.
// It sends in the background; a run never waits on Cursor's API.
func (b *Bot) wakeGrokBuild(threadID string, outcome runOutcome) {
	if b == nil || b.sessions == nil || b.cfg == nil {
		return
	}
	if b.stopping.Load() && b.resumeEnabled() {
		return // the run goes on after the restart
	}
	e, ok := b.sessions.Get(threadID)
	if !ok || e.WakeAgentID == "" {
		return
	}
	// Access can be taken away after the hook was set.
	if !b.GrokBuildWakeAllowed(e.WakeActorID) || !b.mayFollowSession(e, e.WakeActorID) {
		log.Printf("wake: skip thread=%s: the hook is off, has no key, or its user lost access", threadID)
		return
	}
	text := grokBuildWakeText(threadID, e, outcome, b.sessionWebURL(threadID))
	client := &grokbuild.Client{APIKey: b.cursorAPIKey(e.WakeActorID), Endpoint: b.wakeEndpoint}
	b.drainWG.Go(func() { b.sendGrokBuildWake(client, threadID, e.WakeAgentID, text) })
}

// mayFollowSession reports whether the account may still be told about e.
func (b *Bot) mayFollowSession(e sessionstore.Entry, actorID string) bool {
	role, _ := b.cfg.ResolveWebRoleForConfig(actorID)
	return config.RoleAtLeast(role, config.WebRoleMember) &&
		b.cfg.CanAccessProject(e.Project, actorID, role) && e.ReadableBy(actorID)
}

func idleResult(outcome runOutcome) string {
	return map[runOutcome]string{outcomeOK: "completed", outcomeError: "failed", outcomeCancelled: "stopped"}[outcome]
}

func (b *Bot) sendGrokBuildWake(client *grokbuild.Client, threadID, agentID, text string) {
	for attempt := range wakeAttempts {
		// Not bgContext: a restart must not cut off a message being sent.
		ctx, cancel := context.WithTimeout(context.Background(), wakeSendTimeout)
		delivery, err := client.Steer(ctx, agentID, text)
		cancel()
		if err == nil {
			log.Printf("wake: thread=%s agent=%s delivery=%s", threadID, agentID, delivery)
			return
		}
		if !grokbuild.NotDelivered(err) || attempt == wakeAttempts-1 {
			log.Printf("error: wake thread=%s agent=%s: %v", threadID, agentID, err)
			return
		}
		wait := cmp.Or(b.wakeBackoff, 2*time.Second) << attempt
		if e, ok := errors.AsType[*grokbuild.Error](err); ok {
			wait = max(wait, e.RetryAfter)
		}
		if !sleepCtx(b.bgContext(), min(wait, wakeMaxBackoff)) {
			log.Printf("error: wake thread=%s agent=%s: stopped before retry: %v", threadID, agentID, err)
			return
		}
		if b.threadBusy(threadID) {
			log.Printf("wake: drop thread=%s: running again", threadID) // its next idle wakes the agent
			return
		}
	}
}

// grokBuildWakeText carries facts about the session and never its content: no
// goal, prompt, or reply, which the agent reads through the MCP with the
// access checks there.
func grokBuildWakeText(threadID string, e sessionstore.Entry, outcome runOutcome, link string) string {
	result := idleResult(outcome)
	next := "Read it with session_get on the grokwork MCP. If there is a next step, continue it with session_continue."
	if outcome == outcomeCancelled {
		next = "A user stopped it. Do not continue it unless your user asks."
	}
	var sb strings.Builder
	sb.WriteString("Automatic message from grokwork: a session you follow is idle.\n\n")
	fmt.Fprintf(&sb, "Session: %s\nProject: %s\nResult: %s\nLabel: %s\nLink: %s\n\n%s",
		threadID, e.Project, result, e.EffectiveLabel(), cmp.Or(link, "/sessions/"+threadID), next)
	return sb.String()
}
