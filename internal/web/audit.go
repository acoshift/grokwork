package web

import (
	"github.com/acoshift/grokwork/internal/audit"
	"github.com/moonrhythm/hime"
)

// auditAction records a web mutation (auth-off → actor anonymous).
func (s *Server) auditAction(ctx *hime.Context, action string, err error, detail map[string]any) {
	if s == nil || s.audit == nil {
		return
	}
	actor, role := s.auditActor(ctx)
	ev := audit.Event{
		Action: action,
		Actor:  actor,
		Role:   role,
		Detail: detail,
		OK:     err == nil,
	}
	if err != nil {
		ev.Error = err.Error()
	}
	_ = s.audit.Append(ev)
}

func (s *Server) auditActor(ctx *hime.Context) (actor, role string) {
	if ctx == nil {
		return audit.ActorAnonymous, ""
	}
	sess := sessionFromContext(ctx.Context())
	if sess == nil {
		sess = s.sessionFromRequest(ctx.Request)
	}
	if sess == nil {
		return audit.ActorAnonymous, ""
	}
	actor = sess.DiscordUserID
	if actor == "" {
		actor = sess.DisplayName
	}
	if actor == "" {
		actor = audit.ActorAnonymous
	}
	return actor, string(sess.Role)
}
