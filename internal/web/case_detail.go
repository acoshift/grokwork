package web

import (
	"cmp"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/acoshift/grokwork/internal/bot"
	"github.com/acoshift/grokwork/internal/history"
	"github.com/acoshift/grokwork/internal/sessionstore"
)

// caseTextRunes caps the two long texts in a case. session_get has all of them.
const caseTextRunes = 4000

// caseEvent is one line of what happened on a case.
type caseEvent struct {
	at   time.Time
	kind string
	by   string
	more map[string]any
}

// addCaseStory fills in what was reported, the newest reply of the agent, and what
// happened when. Everything in it is already in the session the case belongs to.
func (s *Server) addCaseStory(out map[string]any, threadID string, ent sessionstore.Entry) {
	var turns []history.Turn
	if s.history != nil {
		if th, err := s.history.Get(threadID); err == nil {
			turns = th.Turns
		}
	}
	first := ""
	if len(turns) > 0 {
		first = turns[0].Prompt
		out["reportFiles"] = userMCPAttachmentJSON(turns[0].Attachments)
	} else if live, ok := s.userAPILiveRun(threadID)["prompt"].(string); ok {
		// The first run is in the history only once it has ended.
		first = live
	}
	// A case from Discord has no notes: what it is about is in the first message.
	notes, intake := bot.CaseIntakeNotes(first)
	if !intake && !slices.Contains([]string{ent.CustomerTitle, ent.Goal}, strings.TrimSpace(first)) {
		notes = first
	}
	report := caseTextJSON(notes)
	report["intake"] = intake
	out["report"] = report
	for i, t := range slices.Backward(turns) {
		if t.RunKind == bot.RunKindNotice || strings.TrimSpace(t.Response) == "" {
			continue
		}
		reply := caseTextJSON(t.Response)
		reply["turn"], reply["at"], reply["kind"] = i+1, t.At, t.RunKind
		out["lastReply"] = reply
		break
	}
	out["events"] = s.caseEventsJSON(ent, turns)
}

func caseTextJSON(text string) map[string]any {
	text = strings.TrimSpace(text)
	runes := []rune(text)
	if len(runes) <= caseTextRunes {
		return map[string]any{"text": text, "truncated": false}
	}
	return map[string]any{"text": string(runes[:caseTextRunes]), "truncated": true}
}

// caseEventsJSON is built from stamps, so a second answer or a reopen replaces what
// it overwrote. Newest first.
func (s *Server) caseEventsJSON(ent sessionstore.Entry, turns []history.Turn) []map[string]any {
	var events []caseEvent
	add := func(stamp, kind, by string, more map[string]any) {
		if at, ok := sessionstore.ParseStamp(stamp); ok {
			events = append(events, caseEvent{at: at, kind: kind, by: by, more: more})
		}
	}
	add(ent.OpenedAt, "opened", cmp.Or(ent.ReporterName, s.caseActorName(ent, ent.ReporterID)), nil)
	// Marking a case answered is also the first reply when there was none.
	if ent.FirstResponseAt != ent.AnsweredAt {
		add(ent.FirstResponseAt, "replied", "", nil)
	}
	add(ent.AnsweredAt, "answered", "", nil)
	add(ent.EscalatedAt, "escalated", s.caseActorName(ent, ent.EscalatedBy), nil)
	add(ent.ShippedAt, "shipped", "", map[string]any{"sha": ent.ShippedSHA})
	add(ent.ReopenedAt, "reopened", s.caseActorName(ent, ent.ReopenedBy), nil)
	add(ent.ResolvedAt, "closed", s.caseActorName(ent, ent.ResolvedBy), map[string]any{"resolution": ent.Resolution})
	for _, pr := range ent.PRs {
		if !pr.CreatedAt.IsZero() {
			events = append(events, caseEvent{at: pr.CreatedAt.UTC(), kind: "pr", more: map[string]any{
				"owner": pr.Owner, "repo": pr.Repo, "number": pr.Number,
			}})
		}
	}
	for _, t := range turns {
		if t.RunKind != bot.RunKindNotice && t.RunKind != bot.RunKindShip {
			add(t.At, "run", t.User, map[string]any{"status": t.Status, "count": 1})
		}
	}
	slices.SortStableFunc(events, func(a, b caseEvent) int { return a.at.Compare(b.at) })

	out := []map[string]any{}
	var last caseEvent
	for _, e := range events {
		// Runs with nothing between them are one line, or a long investigation
		// would hide everything else.
		if e.kind == "run" && last.kind == "run" {
			e.more["count"] = last.more["count"].(int) + 1
			if e.by != last.by {
				e.by = ""
			}
			out = out[:len(out)-1]
		}
		last = e
		row := map[string]any{"at": e.at.Format(time.RFC3339), "kind": e.kind, "by": e.by}
		maps.Copy(row, e.more)
		out = append(out, row)
	}
	slices.Reverse(out)
	return out
}

// caseActorName answers "" for someone without a known name: an id tells nobody who
// it was.
func (s *Server) caseActorName(ent sessionstore.Entry, id string) string {
	if id == "" {
		return ""
	}
	if name := s.displayNameFor(id); name != "" {
		return name
	}
	switch id {
	case ent.EngineerID:
		return ent.EngineerName
	case ent.OwnerID:
		return ent.OwnerName
	case ent.ReporterID:
		return ent.ReporterName
	}
	return ""
}

// slaClockJSON carries when a running clock ends, so a client can count on its own.
func slaClockJSON(ent sessionstore.Entry, c bot.SLAClock) map[string]any {
	out := map[string]any{
		"active":         c.Active,
		"stopped":        c.Stopped,
		"held":           c.Held,
		"breached":       c.Breached,
		"targetMinutes":  int(c.Target.Minutes()),
		"elapsedMinutes": int(c.Elapsed.Minutes()),
	}
	if start, ok := ent.SLARoundStart(); ok && c.Active && !c.Stopped && !c.Held {
		out["dueAt"] = start.Add(c.Target).Format(time.RFC3339)
	}
	return out
}
