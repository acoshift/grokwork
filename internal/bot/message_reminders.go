package bot

import (
	"errors"
	"fmt"
	"log"
	"time"

	"github.com/acoshift/grokwork/internal/inbox"
	"github.com/acoshift/grokwork/internal/messages"
)

// "Remind me if nobody answers": one notice to the person who wrote last, and to nobody
// else. What counts as an answer is in messages.Conversation.Add.

const (
	maxRemindDays    = 30
	remindersChecked = time.Minute
)

var (
	errRemindDays = fmt.Errorf("a reminder can come after 1 to %d days", maxRemindDays)
	errNotDue     = errors.New("nothing to remind of")
)

// newReminder waits also for the offer of actorID that is open now.
func (b *Bot) newReminder(c messages.Conversation, actorID string, days int) messages.Reminder {
	r := messages.Reminder{At: time.Now().UTC().Add(time.Duration(days) * 24 * time.Hour)}
	for _, m := range c.Messages {
		if m.From == actorID && b.OfferState(m) == OfferOpen {
			r.Offer = m.ID
		}
	}
	return r
}

// Reminder is the reminder of actorID, if there still is something to wait for. An offer
// can also end in ways that write nothing here (OfferState).
func (b *Bot) Reminder(c messages.Conversation, actorID string) (messages.Reminder, bool) {
	r := c.State[actorID].Remind
	if r.At.IsZero() {
		return r, false
	}
	if r.Offer != "" {
		if m := c.Find(r.Offer); m == nil || b.OfferState(*m) != OfferOpen {
			return r, false
		}
	}
	return r, true
}

// CanRemind reports whether actorID wrote last, and can still get an answer to that.
func (b *Bot) CanRemind(c messages.Conversation, actorID string) bool {
	last := c.Messages[len(c.Messages)-1]
	return last.From == actorID && last.Event == "" && (last.Offer == nil || b.OfferState(last) == OfferOpen)
}

// SetReminder sets or moves the reminder of actorID. 0 days turns it off.
func (b *Bot) SetReminder(id, actorID string, days int) (messages.Conversation, error) {
	return b.changeConversation(id, actorID, func(c *messages.Conversation) error {
		switch {
		case days == 0:
			c.SetReminder(actorID, messages.Reminder{})
			return nil
		case days < 0 || days > maxRemindDays:
			return errRemindDays
		case !b.CanRemind(*c, actorID):
			return errors.New("there is nothing to wait for: only whoever wrote the last message can set a reminder")
		}
		c.SetReminder(actorID, b.newReminder(*c, actorID, days))
		return nil
	})
}

// runMessageReminders first looks after a minute. By then the web server listens to the
// inbox, which is what sends a notice on to people's devices.
func (b *Bot) runMessageReminders() {
	for ctx := b.bgContext(); sleepCtx(ctx, remindersChecked); {
		b.sendMessageReminders(time.Now())
	}
}

// sendMessageReminders tells everybody whose reminder is due. Each one is saved as sent
// before the notice goes out, so a crash in between can lose the notice and never repeat
// it, and the conversation says it anyway.
func (b *Bot) sendMessageReminders(now time.Time) {
	due := func(r messages.Reminder) bool { return !r.At.IsZero() && !r.Sent && !r.At.After(now) }
	var found [][2]string // conversation, person
	b.messages.List(func(c messages.Conversation) bool {
		for id, mine := range c.State {
			if due(mine.Remind) {
				found = append(found, [2]string{c.ID, id})
			}
		}
		return false
	})
	for _, f := range found {
		id, actorID := f[0], f[1]
		tell := false
		c, err := b.messages.Update(id, func(c *messages.Conversation) error {
			r := c.State[actorID].Remind
			if !due(r) {
				return errNotDue // answered a moment ago
			}
			_, waits := b.Reminder(*c, actorID)
			if tell = waits && len(c.People) > 1 && c.Has(actorID) && b.MayReadMessages(c.Project, actorID); !tell {
				c.SetReminder(actorID, messages.Reminder{})
				return nil
			}
			r.Sent = true
			c.SetReminder(actorID, r)
			// As with a new message: it is in the inbox again, and reading it reads the notice.
			c.SetRead(actorID, false)
			c.SetArchived(actorID, false)
			return nil
		})
		if err != nil {
			if !errors.Is(err, errNotDue) {
				log.Printf("error: messages: save a reminder: %v", err)
			}
			continue
		}
		if !tell {
			continue
		}
		if err := b.QueueInbox(actorID, inbox.KindMessage, truncateRunes("Nobody has answered: "+c.Subject, 200), "", messagePath(c.ID), "", c.Project); err != nil {
			log.Printf("warn: messages: notice: %v", err)
		}
	}
}
