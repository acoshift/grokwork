package web

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/acoshift/grokwork/internal/audit"
	"github.com/acoshift/grokwork/internal/bot"
	"github.com/acoshift/grokwork/internal/messages"
	"github.com/acoshift/grokwork/internal/usermcp"
)

// Messages between people (internal/messages, internal/bot/messages.go). The pages, the
// API, the user MCP, and the project agent share these handlers. No audit row here holds
// a subject or a text.

// shownConversations is how many one list has.
const shownConversations = 200

func (s *Server) callUserMCPMessages(ctx context.Context, p userMCPPrincipal, name string, args map[string]any) (any, error) {
	if s.bot.Messages() == nil || p.ActorID == "" || !s.cfg.WebAuthEnabled() {
		return nil, errors.New("messages are unavailable on this server")
	}
	switch name {
	case usermcp.ToolPeopleList:
		return s.userMCPPeopleList(p, args)
	case usermcp.ToolMessagesList:
		return s.userMCPMessagesList(p, args)
	case usermcp.ToolMessageGet:
		c, err := s.bot.Conversation(argString(args, "conversationId"), p.ActorID)
		if err != nil {
			return nil, err
		}
		return s.conversationJSON(p, c), nil
	case usermcp.ToolMessageSend:
		return s.userMCPMessageSend(ctx, p, args)
	case usermcp.ToolMessageUpdate:
		return s.userMCPMessageUpdate(p, args)
	case usermcp.ToolHandOverOffer:
		return s.userMCPHandOverOffer(ctx, p, args)
	default:
		return nil, fmt.Errorf("unknown tool %q", name)
	}
}

func (s *Server) userMCPPeopleList(p userMCPPrincipal, args map[string]any) (any, error) {
	project, err := s.userMCPOpsProject(p, argString(args, "project"))
	if err != nil {
		return nil, err
	}
	people := s.bot.MessagePeople(project)
	if people == nil {
		people = []bot.Person{}
	}
	return map[string]any{"project": project, "people": people, "me": p.ActorID, "canWrite": s.bot.MayWriteMessages(project, p.ActorID)}, nil
}

func (s *Server) userMCPMessagesList(p userMCPPrincipal, args map[string]any) (any, error) {
	box := cmp.Or(strings.TrimSpace(argString(args, "box")), "inbox")
	if !slices.Contains([]string{"inbox", "sent", "archived"}, box) {
		return nil, errors.New("box must be inbox, sent, or archived")
	}
	rows, unread := []map[string]any{}, 0
	matched := 0
	for _, c := range s.bot.Conversations(p.ActorID, strings.TrimSpace(argString(args, "project"))) {
		archived := c.Archived(p.ActorID)
		if !archived && c.Unread(p.ActorID) {
			unread++
		}
		wrote := slices.ContainsFunc(c.Messages, func(m messages.Message) bool { return m.From == p.ActorID && m.Event == "" })
		if box == "archived" != archived && box != "sent" || box == "sent" && !wrote {
			continue
		}
		if matched++; matched > shownConversations {
			continue
		}
		rows = append(rows, s.conversationRow(p, c))
	}
	return map[string]any{"box": box, "conversations": rows, "matched": matched, "unread": unread}, nil
}

// viaLabel says which agent wrote a message, or "" for the person.
func viaLabel(v messages.Via) string {
	switch v {
	case messages.ByPerson:
		return ""
	case messages.ByProjectAgent:
		return "project agent"
	case messages.BySessionAgent:
		return "session agent"
	default:
		return "agent"
	}
}

func (s *Server) conversationRow(p userMCPPrincipal, c messages.Conversation) map[string]any {
	people := []map[string]any{}
	for _, id := range c.People {
		people = append(people, map[string]any{"id": id, "name": s.bot.PersonName(id)})
	}
	last := c.Messages[len(c.Messages)-1]
	waits := slices.ContainsFunc(c.Messages, func(m messages.Message) bool {
		return m.Offer != nil && m.Offer.To == p.ActorID && s.bot.OfferState(m) == bot.OfferOpen
	})
	return map[string]any{
		"id": c.ID, "project": c.Project, "subject": c.Subject, "people": people, "url": "/messages/" + c.ID,
		"unread": c.Unread(p.ActorID), "archived": c.Archived(p.ActorID), "count": len(c.Messages),
		"updatedAt": c.UpdatedAt().Format(time.RFC3339), "waitsForYou": waits,
		"last": map[string]any{
			"from": last.From, "name": s.bot.PersonName(last.From), "text": truncateRunes(last.Text, 300),
			"via": viaLabel(last.Via), "event": last.Event, "offer": last.Offer != nil,
		},
	}
}

func (s *Server) conversationJSON(p userMCPPrincipal, c messages.Conversation) map[string]any {
	out := s.conversationRow(p, c)
	rows := []map[string]any{}
	for _, m := range c.Messages {
		row := map[string]any{
			"id": m.ID, "at": m.At.Format(time.RFC3339), "from": m.From, "name": s.bot.PersonName(m.From), "mine": m.From == p.ActorID,
			"text": m.Text, "via": viaLabel(m.Via), "event": m.Event,
		}
		if m.SessionID != "" {
			row["sessionId"] = m.SessionID
		}
		if o := m.Offer; o != nil {
			state := s.bot.OfferState(m)
			open := state == bot.OfferOpen
			row["offer"] = map[string]any{
				"sessionId": o.SessionID, "to": o.To, "toName": s.bot.PersonName(o.To), "state": state, "asEngineer": o.AsEngineer,
				"canAnswer": open && o.To == p.ActorID, "canWithdraw": open && m.From == p.ActorID,
			}
		}
		rows = append(rows, row)
	}
	out["messages"], out["canWrite"] = rows, s.bot.MayWriteMessages(c.Project, p.ActorID)
	if link := s.messageLinkJSON(c); link != nil {
		out["link"] = link
	}
	return out
}

// messageLinkJSON is the card above a conversation. Whoever may read the conversation
// may open it: both take access to the project.
func (s *Server) messageLinkJSON(c messages.Conversation) map[string]any {
	card := func(kind, ref, title, link string) map[string]any {
		return map[string]any{"kind": kind, "ref": ref, "title": title, "url": link}
	}
	project := url.PathEscape(c.Project)
	switch l := c.Link; {
	case l.SessionID != "":
		e, ok := s.sessions.Get(l.SessionID)
		if !ok || e.OwnerOnly() || !strings.EqualFold(e.Project, c.Project) {
			return card("session", "", "", "") // it is gone
		}
		out := card("session", "", cmp.Or(strings.TrimSpace(e.CustomerTitle), strings.TrimSpace(e.Goal)), "/projects/"+project+"/sessions/"+url.PathEscape(l.SessionID))
		if e.CaseKey != "" {
			out = card("case", e.CaseKey, out["title"].(string), "/cases/"+url.PathEscape(e.CaseKey))
		}
		out["sessionId"] = l.SessionID
		return out
	case l.PR != "":
		if owner, repo, n, ok := bot.SplitRepoNumber(l.PR); ok {
			return card("pr", l.PR, l.Title, fmt.Sprintf("/prs/%s/%s/%d?project=%s", owner, repo, n, url.QueryEscape(c.Project)))
		}
	case l.Issue != "":
		if owner, repo, n, ok := bot.SplitRepoNumber(l.Issue); ok {
			return card("issue", l.Issue, l.Title, fmt.Sprintf("/projects/%s/issues/%d?repo=%s", project, n, url.QueryEscape(owner+"/"+repo)))
		}
	}
	return nil
}

// messageVia says who writes for this caller.
func (p userMCPPrincipal) messageVia() messages.Via {
	switch {
	case p.auditSource() == projectAgentSource:
		return messages.ByProjectAgent
	case p.isAgent():
		return messages.ByAgent
	default:
		return messages.ByPerson
	}
}

func (s *Server) sendMessage(ctx context.Context, p userMCPPrincipal, d bot.MessageDraft) (any, error) {
	d.From, d.Via = bot.Actor{ID: p.ActorID}, p.messageVia()
	c, _, err := s.bot.SendMessage(ctx, d)
	action := audit.ActionMessageSend
	if d.HandOver {
		action = audit.ActionHandOverOffer
	}
	detail := map[string]any{"project": cmp.Or(c.Project, d.Project), "conversationId": cmp.Or(c.ID, d.ConversationID), "via": string(d.Via)}
	to := d.To
	if err == nil {
		to = slices.DeleteFunc(slices.Clone(c.People), func(id string) bool { return id == p.ActorID })
	}
	if detail["to"] = to; d.SessionID != "" {
		detail["threadId"] = d.SessionID
	}
	s.auditUserP(p, action, err, detail)
	if err != nil {
		return nil, err
	}
	return map[string]any{"ok": true, "conversationId": c.ID, "url": "/messages/" + c.ID}, nil
}

func (s *Server) userMCPMessageSend(ctx context.Context, p userMCPPrincipal, args map[string]any) (any, error) {
	d := bot.MessageDraft{
		ConversationID: strings.TrimSpace(argString(args, "conversationId")), To: opsArgStringSlice(args, "to"),
		Subject: argString(args, "subject"), Text: argString(args, "text"),
		SessionID: argString(args, "sessionId"), CaseKey: argString(args, "caseKey"), PR: argString(args, "pr"), Issue: argString(args, "issue"),
	}
	project := argString(args, "project")
	if d.ConversationID == "" {
		var err error
		if d.Project, err = s.userMCPOpsProject(p, project); err != nil {
			return nil, err
		}
	}
	return s.sendMessage(ctx, p, d)
}

func (s *Server) userMCPHandOverOffer(ctx context.Context, p userMCPPrincipal, args map[string]any) (any, error) {
	id := strings.TrimSpace(argString(args, "sessionId"))
	_, project, err := s.userMCPLoadVisibleSession(p, id)
	if err != nil {
		return nil, err
	}
	return s.sendMessage(ctx, p, bot.MessageDraft{Project: project, To: []string{argString(args, "to")}, Text: argString(args, "text"), SessionID: id, HandOver: true})
}

func (s *Server) userMCPMessageUpdate(p userMCPPrincipal, args map[string]any) (any, error) {
	id := argString(args, "conversationId")
	read, setRead := opsArgBool(args, "read")
	archived, setArchived := opsArgBool(args, "archived")
	if !setRead && !setArchived {
		return nil, errors.New("give read or archived")
	}
	c, err := s.bot.Conversation(id, p.ActorID)
	if err == nil && setRead {
		c, err = s.bot.SetConversationRead(id, p.ActorID, read)
	}
	if err == nil && setArchived {
		c, err = s.bot.SetConversationArchived(id, p.ActorID, archived)
	}
	if err != nil {
		return nil, err
	}
	return map[string]any{"ok": true, "unread": c.Unread(p.ActorID), "archived": c.Archived(p.ActorID)}, nil
}

// --- the JSON API ---

// messageCall runs a tool once for each idempotencyKey: a phone repeats a request whose
// answer got lost.
func (s *Server) messageCall(w http.ResponseWriter, r *http.Request, p userMCPPrincipal, tool string, set map[string]any) {
	args, ok := s.userAPIBody(w, r)
	if !ok {
		return
	}
	for k, v := range set {
		args[k] = v
	}
	out, err := s.callUserMCPToolOnce(r.Context(), p, tool, args)
	s.writeUserAPIResult(w, err, out)
}

func (s *Server) userAPIPeople(w http.ResponseWriter, r *http.Request, p userMCPPrincipal) {
	s.userAPICall(w, r, p, usermcp.ToolPeopleList, map[string]any{"project": r.PathValue("project")})
}

func (s *Server) userAPIMessages(w http.ResponseWriter, r *http.Request, p userMCPPrincipal) {
	s.userAPICall(w, r, p, usermcp.ToolMessagesList, userAPIQueryArgs(r))
}

func (s *Server) userAPIMessageGet(w http.ResponseWriter, r *http.Request, p userMCPPrincipal) {
	s.userAPICall(w, r, p, usermcp.ToolMessageGet, map[string]any{"conversationId": r.PathValue("id")})
}

func (s *Server) userAPIMessageNew(w http.ResponseWriter, r *http.Request, p userMCPPrincipal) {
	s.messageCall(w, r, p, usermcp.ToolMessageSend, map[string]any{"project": r.PathValue("project"), "conversationId": ""})
}

func (s *Server) userAPIMessageReply(w http.ResponseWriter, r *http.Request, p userMCPPrincipal) {
	s.messageCall(w, r, p, usermcp.ToolMessageSend, map[string]any{"conversationId": r.PathValue("id")})
}

func (s *Server) userAPIMessageUpdate(w http.ResponseWriter, r *http.Request, p userMCPPrincipal) {
	s.messageCall(w, r, p, usermcp.ToolMessageUpdate, map[string]any{"conversationId": r.PathValue("id")})
}

func (s *Server) userAPIHandOverOffer(w http.ResponseWriter, r *http.Request, p userMCPPrincipal) {
	s.messageCall(w, r, p, usermcp.ToolHandOverOffer, map[string]any{"sessionId": r.PathValue("sessionId")})
}

// userAPIHandOverGet is what the form for handing over needs.
func (s *Server) userAPIHandOverGet(w http.ResponseWriter, r *http.Request, p userMCPPrincipal) {
	id := r.PathValue("sessionId")
	ent, _, err := s.userMCPLoadVisibleSession(p, id)
	if err == nil && ent.OwnerOnly() {
		err = errUserMCPNotFound
	}
	if err != nil {
		s.writeUserAPIResult(w, err, nil)
		return
	}
	out := map[string]any{"note": s.bot.HandOverNote(id)}
	if cid, m, ok := s.bot.OpenOffer(id); ok {
		open := map[string]any{"toName": s.bot.PersonName(m.Offer.To), "fromName": s.bot.PersonName(m.From)}
		if _, err := s.bot.Conversation(cid, p.ActorID); err == nil {
			open["url"] = "/messages/" + cid
		}
		out["open"] = open
	}
	s.writeUserAPIResult(w, nil, out)
}

// userAPIHandOverAnswer is no tool, because an agent must not take over or refuse work
// for anybody.
func (s *Server) userAPIHandOverAnswer(w http.ResponseWriter, r *http.Request, p userMCPPrincipal) {
	args, ok := s.userAPIBody(w, r)
	if !ok {
		return
	}
	id := r.PathValue("id")
	answer := map[string]messages.Event{"accept": messages.Accepted, "decline": messages.Declined, "withdraw": messages.Withdrawn}[argString(args, "answer")]
	c, offer, err := s.bot.AnswerOffer(id, argString(args, "messageId"), p.ActorID, answer, argString(args, "text"))
	s.auditUserP(p, audit.ActionHandOverAnswer, err, map[string]any{
		"conversationId": id, "project": c.Project, "threadId": offer.SessionID, "answer": string(answer),
	})
	if err != nil {
		s.writeUserAPIResult(w, err, nil)
		return
	}
	s.writeUserAPIResult(w, nil, s.conversationJSON(p, c))
}

func (s *Server) userAPIMessageDiscord(w http.ResponseWriter, r *http.Request, p userMCPPrincipal) {
	args, ok := s.userAPIBody(w, r)
	if !ok {
		return
	}
	on, given := opsArgBool(args, "on")
	err := errors.New("on must be true or false")
	if given {
		err = s.bot.Messages().SetWantsDiscord(p.ActorID, on)
	}
	s.auditUserP(p, audit.ActionMessageDiscord, err, map[string]any{"on": on})
	if err != nil {
		s.writeUserAPIResult(w, err, nil)
		return
	}
	writeUserAPIJSON(w, http.StatusOK, s.userAPIAccountSettingsJSON(p))
}
