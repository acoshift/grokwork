package web

import "strings"

// resolveDiscordUserNames maps Discord user snowflakes to display names.
// Best-effort: durable web-users profiles, active web sessions, past thread
// owners, then live Discord User lookup.
func (s *Server) resolveDiscordUserNames(ids []string) map[string]string {
	out := make(map[string]string, len(ids))
	need := make(map[string]struct{}, len(ids))
	for _, id := range ids {
		id = strings.TrimSpace(id)
		if id == "" {
			continue
		}
		need[id] = struct{}{}
	}
	if len(need) == 0 {
		return out
	}
	take := func(id, name string) {
		name = strings.TrimSpace(name)
		if name == "" {
			return
		}
		if _, ok := need[id]; !ok {
			return
		}
		out[id] = name
		delete(need, id)
	}
	// Prefer durable profiles (survive logout) over ephemeral sessions.
	if s.webUsers != nil {
		for id, name := range s.webUsers.displayNames() {
			take(id, name)
		}
	}
	if s.webSessions != nil {
		for id, name := range s.webSessions.displayNames() {
			take(id, name)
		}
	}
	if s.sessions != nil {
		for _, listed := range s.sessions.List() {
			e := listed.Entry
			take(e.OwnerID, e.OwnerName)
			if created := strings.TrimSpace(e.CreatedBy); created != "" && !strings.HasPrefix(created, "web:") {
				take(created, e.CreatedByName)
			}
			if len(need) == 0 {
				return out
			}
		}
	}
	if len(need) == 0 || s.bot == nil {
		return out
	}
	dg := s.bot.Discord()
	if dg == nil {
		return out
	}
	for id := range need {
		u, err := dg.User(id)
		if err != nil || u == nil {
			continue
		}
		take(id, u.DisplayName())
	}
	return out
}

// personName is how an account is called in messages. Somebody who never signed in has no
// profile here, so their name comes from past work or from Discord. That takes a while, so
// the answer is kept until the next start.
func (s *Server) personName(actorID string) string {
	if name := s.displayNameFor(actorID); name != "" {
		return name
	}
	if name, ok := s.foundNames.Load(actorID); ok {
		return name.(string)
	}
	name := s.resolveDiscordUserNames([]string{actorID})[actorID]
	if name != "" || s.bot.DiscordReady() || !s.cfg.DiscordEnabled() {
		s.foundNames.Store(actorID, name)
	}
	return name
}
