package bot

import (
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/acoshift/grokwork/internal/config"
	"github.com/acoshift/grokwork/internal/messages"
	"github.com/acoshift/grokwork/internal/sessionstore"
)

// Handing over a session or case: an offer in a message, and nothing moves until the
// other person accepts it.

// The states of an offer.
const (
	OfferOpen = "open"
	// OfferEnded is an offer that no longer fits: the session has another owner, or is
	// closed or gone.
	OfferEnded = "ended"
)

var errOfferOver = errors.New("this offer is no longer open")

// mayHandOver is the rule for cancelling a run as well: owner, co-owner, or web admin.
func (b *Bot) mayHandOver(e sessionstore.Entry, actorID string) bool {
	role, _ := b.cfg.ResolveWebRoleForConfig(actorID)
	return config.RoleAtLeast(role, config.WebRoleAdmin) || !e.HasOwner() || e.CanControl(actorID)
}

func handOverClosed(e sessionstore.Entry) bool {
	return e.EffectiveLabel() == sessionstore.LabelAbandoned || e.IsCaseClosed()
}

func (b *Bot) newOffer(sessionID string, e sessionstore.Entry, project, from, to string) (*messages.Offer, error) {
	// The engineer of somebody else's case hands over the engineering, not the case.
	asEngineer := e.IsCase() && e.EngineerID == from && e.OwnerID != from
	switch {
	case handOverClosed(e):
		return nil, errors.New("this is closed, so there is nothing to hand over")
	case !asEngineer && !b.mayHandOver(e, from):
		return nil, errors.New("only its owner, a co-owner, or a web admin can hand this over")
	case !b.MayWriteMessages(project, to):
		return nil, fmt.Errorf("%s can only read here, so they cannot take it over", b.PersonName(to))
	case asEngineer && !b.cfg.ResolveCapabilities(project, to).CanShip():
		return nil, fmt.Errorf("%s has no role on this project that can fix a case", b.PersonName(to))
	case !asEngineer && e.OwnerID == to, asEngineer && e.EngineerID == to:
		return nil, fmt.Errorf("%s has it already", b.PersonName(to))
	}
	return &messages.Offer{SessionID: sessionID, To: to, Owner: e.OwnerID, AsEngineer: asEngineer}, nil
}

// OfferState is where the offer in m stands. It is worked out and not stored, because a
// session changes hands in other ways too.
func (b *Bot) OfferState(m messages.Message) string {
	o := m.Offer
	if o == nil {
		return ""
	}
	if o.Answer != "" {
		return string(o.Answer)
	}
	e, ok := b.sessions.Get(o.SessionID)
	if !ok {
		return OfferEnded
	}
	has, had := e.OwnerID, o.Owner
	if o.AsEngineer {
		has, had = e.EngineerID, m.From
	}
	switch {
	case has == o.To:
		return string(messages.Accepted) // also after a crash between the two writes
	case has != had, handOverClosed(e), !o.AsEngineer && !b.mayHandOver(e, m.From):
		return OfferEnded
	}
	return OfferOpen
}

// AnswerOffer accepts, declines, or takes back an offer, and adds a line about it.
func (b *Bot) AnswerOffer(conversationID, messageID, actorID string, answer messages.Event, reason string) (messages.Conversation, messages.Offer, error) {
	var offer messages.Offer
	line := messages.Message{ID: messages.NewID(), At: time.Now().UTC(), From: actorID, Event: answer}
	if line.Text = strings.TrimSpace(reason); line.Text != "" {
		var err error
		if line.Text, err = cleanMessageText(reason, 0); err != nil {
			return messages.Conversation{}, offer, err
		}
	}
	// Finding a name can ask Discord and read the sessions, so not while either is locked.
	names := map[string]string{actorID: b.PersonName(actorID)}
	if c, err := b.Conversation(conversationID, actorID); err == nil {
		if m := c.Find(messageID); m != nil {
			names[m.From] = b.PersonName(m.From)
		}
	}
	c, err := b.changeConversation(conversationID, actorID, func(c *messages.Conversation) error {
		m := c.Find(messageID)
		if m == nil || m.Offer == nil {
			return errors.New("this message offers nothing")
		}
		offer = *m.Offer
		switch answer {
		case messages.Accepted, messages.Declined:
			if offer.To != actorID {
				return errors.New("only the person it was offered to can answer")
			}
		case messages.Withdrawn:
			if m.From != actorID {
				return errors.New("only the person who offered it can take it back")
			}
		default:
			return errors.New("answer must be accept, decline, or withdraw")
		}
		if b.OfferState(*m) != OfferOpen {
			return errOfferOver
		}
		if answer == messages.Accepted && !b.MayWriteMessages(c.Project, actorID) {
			return errors.New("your role on this project cannot take over work")
		}
		from := m.From
		m.Offer.Answer, m.Offer.At = answer, line.At
		if err := c.Add(line); err != nil {
			return err
		}
		if answer != messages.Accepted {
			return nil
		}
		return b.takeOver(offer, c.Project, from, actorID, names)
	})
	if err != nil {
		return messages.Conversation{}, offer, err
	}
	b.tellMessage(c, line)
	return c, offer, nil
}

// takeOver moves a session or case. What the offer was made on is compared again in the
// same write, so two people can never both get it.
func (b *Bot) takeOver(o messages.Offer, project, from, to string, names map[string]string) error {
	name := names[to]
	canFix := b.cfg.ResolveCapabilities(project, to).CanShip()
	moved := false
	_, ok, err := b.sessions.Patch(o.SessionID, func(e *sessionstore.Entry) {
		if o.AsEngineer {
			if moved = e.EngineerID == from; moved {
				e.EngineerID, e.EngineerName = to, name
				e.AddCoOwner(to)
			}
			return
		}
		if moved = e.OwnerID == o.Owner; !moved {
			return
		}
		if !e.HasOwner() {
			e.SetOwner(from, names[from])
		}
		e.HandOff(to, name)
		if e.IsCase() && e.EngineerID == from && canFix {
			e.EngineerID, e.EngineerName = to, name
		}
	})
	if err == nil && (!ok || !moved) {
		err = errOfferOver
	}
	return err
}

// OpenOffer is the offer of a session that waits for an answer, if there is one.
func (b *Bot) OpenOffer(sessionID string) (conversationID string, m messages.Message, ok bool) {
	b.messages.List(func(c messages.Conversation) bool {
		for _, x := range c.Messages {
			if !ok && x.Offer != nil && x.Offer.SessionID == sessionID && b.OfferState(x) == OfferOpen {
				conversationID, m, ok = c.ID, x, true
			}
		}
		return false
	})
	return conversationID, m, ok
}

// HandOverNote is a start for the text of a hand-over, from what the session has. It
// asks no model, and the person edits it before it is sent.
func (b *Bot) HandOverNote(sessionID string) string {
	e, ok := b.sessions.Get(sessionID)
	if !ok {
		return ""
	}
	e.NormalizePRs()
	var sb strings.Builder
	line := func(label, text string) {
		if text = strings.Join(strings.Fields(text), " "); text != "" {
			fmt.Fprintf(&sb, "**%s:** %s\n\n", label, truncateRunes(text, 600))
		}
	}
	line("What it is about", sessionSubject(e))
	if e.IsCase() {
		line("Customer", strings.TrimSpace(e.CustomerRef))
		line("Severity", e.Severity)
	}
	if d := e.Dossier; d != nil {
		line("Found so far", d.Summary)
		if n := len(d.NextActions); n > 0 {
			line("Next", d.NextActions[n-1])
		}
	}
	for _, p := range e.PRs {
		line("Pull request", fmt.Sprintf("%s/%s#%d %s (%s)", p.Owner, p.Repo, p.Number, p.Title, strings.ToLower(p.State)))
	}
	for _, q := range e.OpenQuestions {
		if q.Status == "" || q.Status == "open" {
			line("Open question", q.Text)
		}
	}
	if b.history != nil {
		if th, err := b.history.Get(sessionID); err == nil && len(th.Turns) > 0 {
			line("Last result", th.Turns[len(th.Turns)-1].Response)
		}
	}
	return strings.TrimSpace(sb.String())
}
