package agentapi

import (
	"context"
	"errors"

	"github.com/acoshift/grokwork/internal/agentauth"
	"github.com/acoshift/grokwork/internal/audit"
)

// MessageHost writes to people in the name of the person whose message started the turn.
// Who may be written to, and how much, is decided there.
type MessageHost interface {
	AgentPeople(cred agentauth.Cred) []PersonRow
	AgentSendMessage(ctx context.Context, cred agentauth.Cred, to []string, subject, text string, handOver bool) (conversationID string, err error)
}

// PersonRow is somebody the agent may write to.
type PersonRow struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

var errNoMessages = errors.New("forbidden: this run cannot write to people")

// PeopleList lists who the agent may write to.
func (s *Service) PeopleList(token string) ([]PersonRow, error) {
	cred, err := s.verify(token)
	if err != nil {
		return nil, err
	}
	if !cred.Caps.MessageSend || s.Messages == nil {
		return nil, errNoMessages
	}
	return s.Messages.AgentPeople(cred), nil
}

// SendMessage writes to people, or offers the session to one of them.
func (s *Service) SendMessage(ctx context.Context, token string, to []string, subject, text string, handOver bool) (map[string]any, error) {
	cred, err := s.verify(token)
	if err != nil {
		return nil, err
	}
	action := audit.ActionMessageSend
	if handOver {
		action = audit.ActionHandOverOffer
	}
	id := ""
	if !cred.Caps.MessageSend || s.Messages == nil {
		err = errNoMessages
	} else {
		id, err = s.Messages.AgentSendMessage(ctx, cred, to, subject, text, handOver)
	}
	s.deny(cred, action, err, map[string]any{"conversationId": id, "to": to, "via": "session-agent"})
	if err != nil {
		return nil, err
	}
	return map[string]any{"ok": true, "conversationId": id, "url": "/messages/" + id}, nil
}
