package web

import (
	"strings"
	"time"

	"github.com/acoshift/grokwork/internal/config"
)

// memberRow is one actor on the Access roster: membership (direct or via a
// team) plus optional explicit capability template, with the effective
// capabilities ResolveCapabilities would grant.
type memberRow struct {
	ID       string
	Name     string   // display name (best-effort)
	Template string   // explicit template; "" = default fallback
	Caps     []string // effective capability chips
	// TemplateUnknown: explicit template that resolves to nothing (typo in a
	// hand-edited config). The select shows it as "(unknown)" instead of
	// silently falling back to default; the actor's effective capabilities are
	// none, because ResolveCapabilities fails closed on a broken mapping.
	TemplateUnknown bool
	// Direct: on allowedUserIds, so the row's × removes a direct membership.
	// A row that is not direct is either a live team member or inert, and its ×
	// can only remove the capabilityByUser entry.
	Direct bool
	// ViaTeam: not on allowedUserIds but on one of the project's teams, so the
	// grant is live and the capabilityByUser override is in force. Rendering
	// these as Inert claimed the opposite of the truth.
	ViaTeam bool
	// Via names the teams carrying a ViaTeam row's access ("via team eng").
	Via string
	// Inert: capability map entry with neither a direct membership nor a team
	// (legacy or hand-edited config) — the bot never grants these access, so the
	// roster surfaces them for cleanup instead of hiding them.
	Inert bool
}

// teamRosterRow is one team on the Access tab: the capability template it
// grants, the effective capabilities of that template, and its members.
type teamRosterRow struct {
	Key             string
	Label           string // display; falls back to Key
	Capabilities    string // template name; "" = default fallback
	TemplateUnknown bool
	Caps            []string // effective capability chips for the template
	Members         []memberRow
}

// capColumns orders capability flags for chips and the legend matrix.
// RequestChange stays reserved (no command gates) and is omitted.
// safeOps gates diagnostic shell on investigate runs.
var capColumns = []struct {
	Label string
	Get   func(config.Capabilities) bool
}{
	{"investigate", func(c config.Capabilities) bool { return c.Investigate }},
	{"draft reply", func(c config.Capabilities) bool { return c.DraftCustomerReply }},
	{"escalate", func(c config.Capabilities) bool { return c.FileEscalation }},
	{"safe ops", func(c config.Capabilities) bool { return c.SafeOps }},
	{"sessions", func(c config.Capabilities) bool { return c.StartSessions }},
	{"github", func(c config.Capabilities) bool { return c.GithubWrites }},
	{"merge", func(c config.Capabilities) bool { return c.Merge }},
	{"approve", func(c config.Capabilities) bool { return c.Approve }},
	{"admin", func(c config.Capabilities) bool { return c.AdminProject }},
}

func capChips(c config.Capabilities) []string {
	var out []string
	for _, col := range capColumns {
		if col.Get(c) {
			out = append(out, col.Label)
		}
	}
	return out
}

// displayName resolves an actor id to a name. Lookup is keyed by bare Discord
// snowflake, so a namespaced id has to be reduced first; a non-Discord actor has
// no directory to ask, so its row renders the full namespaced id instead.
func displayName(names map[string]string, id string) string {
	if !config.IsDiscordActor(id) {
		return ""
	}
	return names[config.ActorSubject(id)]
}

// buildMemberRoster merges the direct allowlist and the capabilityByUser map
// into one roster: direct members in config order, then map-only rows.
// Team members are NOT listed for their team grant — that lives on the team
// roster, because removing it means leaving the team. A team member *with* a
// capabilityByUser override does get a row, because the override is editable
// only here; it is a live grant, not an inert one, so it renders its effective
// capabilities rather than the "cannot use Grok" warning. This page is the audit
// surface for adminProject, so a real grant shown as dead is worse than noise.
func (s *Server) buildMemberRoster(item *config.ProjectItem, names map[string]string) []memberRow {
	// Key on the normalized id: every lookup below normalizes, so keying on the raw
	// spelling loses an override whose id is written differently from the allowlist
	// entry for the same person ("123" vs "discord:123") — the grant then vanished
	// from this page entirely rather than merely misrendering.
	tplByUser := make(map[string]string, len(item.CapabilityByUser))
	for _, m := range item.CapabilityByUser {
		tplByUser[config.NormalizeActorID(m.ID)] = m.Template
	}
	known := make(map[string]bool, len(item.CapabilityTemplateNames))
	for _, n := range item.CapabilityTemplateNames {
		known[n] = true
	}
	// Teams carrying each actor, in the snapshot's key order.
	teamsByActor := make(map[string][]string)
	for _, t := range item.Teams {
		for _, id := range t.Members {
			n := config.NormalizeActorID(id)
			teamsByActor[n] = append(teamsByActor[n], t.Key)
		}
	}
	var rows []memberRow
	member := make(map[string]bool, len(item.AllowedUserIDs))
	for _, id := range item.AllowedUserIDs {
		member[config.NormalizeActorID(id)] = true
		tpl := tplByUser[config.NormalizeActorID(id)]
		name := displayName(names, id)
		rows = append(rows, memberRow{
			ID:              id,
			Name:            name,
			Template:        tpl,
			TemplateUnknown: tpl != "" && !known[tpl],
			Direct:          true,
			Caps:            capChips(s.cfg.ResolveCapabilities(item.Name, id)),
		})
	}
	for _, m := range item.CapabilityByUser {
		id := config.NormalizeActorID(m.ID)
		if member[id] {
			continue
		}
		teams := teamsByActor[id]
		row := memberRow{
			ID: m.ID, Name: displayName(names, m.ID),
			Template:        m.Template,
			TemplateUnknown: m.Template != "" && !known[m.Template],
			ViaTeam:         len(teams) > 0,
			Inert:           len(teams) == 0,
		}
		if row.ViaTeam {
			row.Via = "via team " + strings.Join(teams, ", ")
			row.Caps = capChips(s.cfg.ResolveCapabilities(item.Name, m.ID))
		}
		rows = append(rows, row)
	}
	return rows
}

// defaultRoleFallback is the template members without an explicit role resolve
// to: the policy default under safe team, else builder (backward compat).
func defaultRoleFallback(item *config.ProjectItem) string {
	if item.SafeTeamMode {
		return item.SafeTeamDefaultTemplate
	}
	return "builder"
}

// buildTeamRoster renders one row per team with the capabilities its template
// grants and its members. A team naming no template shows the policy fallback's
// capabilities, which is what its members actually get. A team naming an
// *unknown* template shows no capabilities at all, because that is what
// ResolveCapabilities gives them — a broken mapping fails closed instead of
// falling through to the unmapped default.
func (s *Server) buildTeamRoster(item *config.ProjectItem, names map[string]string) []teamRosterRow {
	if len(item.Teams) == 0 {
		return nil
	}
	fallback := defaultRoleFallback(item)
	rows := make([]teamRosterRow, 0, len(item.Teams))
	for _, t := range item.Teams {
		var caps config.Capabilities
		if !t.TemplateUnknown {
			tpl := t.Capabilities
			if tpl == "" {
				tpl = fallback
			}
			caps, _ = s.cfg.ResolveTemplate(item.Name, tpl)
		}
		row := teamRosterRow{
			Key:             t.Key,
			Label:           t.Label,
			Capabilities:    t.Capabilities,
			TemplateUnknown: t.TemplateUnknown,
			Caps:            capChips(caps),
		}
		if row.Label == "" {
			row.Label = t.Key
		}
		for _, id := range t.Members {
			name := displayName(names, id)
			row.Members = append(row.Members, memberRow{
				// Normalized for display: a hand-written config may spell the
				// same person "123" and "discord:123", and the roster should not
				// suggest those are different kinds of member when every match
				// goes through SameActor. Any write normalizes anyway.
				ID:   config.NormalizeActorID(id),
				Name: name,
			})
		}
		rows = append(rows, row)
	}
	return rows
}

// grokOriginProbeTimeout bounds the settings-page badge. It has its own
// route, so a slow ls-remote cannot hold the rest of Integrations.
const grokOriginProbeTimeout = 8 * time.Second
