package web

import (
	"cmp"
	"errors"
	"net/http"
	"time"

	"github.com/acoshift/grokwork/internal/audit"
	"github.com/acoshift/grokwork/internal/config"
	"github.com/acoshift/grokwork/internal/schedule"
	"github.com/acoshift/grokwork/internal/usermcp"
)

// Scheduled sessions (internal/schedule, internal/bot/schedules.go). Everyone on the
// project sees them. Whoever saves one becomes its owner, and its runs have that
// person's access.

// shownScheduleRuns is how many runs a schedule is shown with.
const shownScheduleRuns = 20

func (s *Server) callUserMCPSchedules(p userMCPPrincipal, name string, args map[string]any) (any, error, bool) {
	switch name {
	case usermcp.ToolSchedulesList:
		out, err := s.userMCPSchedulesList(p, args)
		return out, err, true
	case usermcp.ToolScheduleSave:
		out, err := s.userMCPScheduleSave(p, args)
		return out, err, true
	case usermcp.ToolSchedulePause:
		out, err := s.userMCPSchedulePause(p, args)
		return out, err, true
	case usermcp.ToolScheduleResume:
		out, err := s.userMCPScheduleResume(p, args)
		return out, err, true
	case usermcp.ToolScheduleRun:
		out, err := s.userMCPScheduleRun(p, args)
		return out, err, true
	case usermcp.ToolScheduleDelete:
		out, err := s.userMCPScheduleDelete(p, args)
		return out, err, true
	default:
		return nil, nil, false
	}
}

// userMCPSchedules resolves the project and the store for one call.
func (s *Server) userMCPSchedules(p userMCPPrincipal, name string) (string, *schedule.Store, error) {
	project, err := s.userMCPOpsProject(p, name)
	if err != nil {
		return "", nil, err
	}
	store := s.bot.Schedules()
	if store == nil {
		return "", nil, errors.New("schedules are unavailable on this server")
	}
	return project, store, nil
}

func (s *Server) userMCPSchedulesList(p userMCPPrincipal, args map[string]any) (map[string]any, error) {
	project, store, err := s.userMCPSchedules(p, argString(args, "project"))
	if err != nil {
		return nil, err
	}
	facts := s.prFactsFor(p, project)
	rows := []map[string]any{}
	for _, x := range store.List(project) {
		rows = append(rows, s.scheduleJSON(p, x, facts))
	}
	return map[string]any{
		"project": project, "schedules": rows,
		"canCreate": s.cfg.FeatureStartSessions() && s.cfg.ResolveCapabilities(project, p.ActorID).CanShip(),
	}, nil
}

func (s *Server) userMCPScheduleSave(p userMCPPrincipal, args map[string]any) (map[string]any, error) {
	project, store, err := s.userMCPSchedules(p, argString(args, "project"))
	if err != nil {
		return nil, err
	}
	x, err := s.saveSchedule(p, store, project, argString(args, "id"), args)
	return s.scheduleChanged(p, audit.ActionScheduleSave, project, cmp.Or(x.ID, argString(args, "id")), x, err)
}

func (s *Server) userMCPSchedulePause(p userMCPPrincipal, args map[string]any) (map[string]any, error) {
	return s.changeSchedule(p, argString(args, "project"), argString(args, "id"), audit.ActionSchedulePause, func(x *schedule.Schedule) error {
		x.Paused = true
		return nil
	})
}

func (s *Server) userMCPScheduleResume(p userMCPPrincipal, args map[string]any) (map[string]any, error) {
	return s.changeSchedule(p, argString(args, "project"), argString(args, "id"), audit.ActionScheduleResume, func(x *schedule.Schedule) error {
		x.Paused, x.Stopped, x.NextAt = false, "", x.When.Next(time.Now())
		return nil
	})
}

func (s *Server) changeSchedule(p userMCPPrincipal, project, id, action string, change func(*schedule.Schedule) error) (map[string]any, error) {
	project, store, err := s.userMCPSchedules(p, project)
	if err != nil {
		return nil, err
	}
	x, err := s.managedSchedule(p, store, project, id)
	if err == nil {
		x, err = store.Update(project, id, change)
	}
	return s.scheduleChanged(p, action, project, id, x, err)
}

func (s *Server) userMCPScheduleDelete(p userMCPPrincipal, args map[string]any) (map[string]any, error) {
	project, store, err := s.userMCPSchedules(p, argString(args, "project"))
	if err != nil {
		return nil, err
	}
	id := argString(args, "id")
	if _, err = s.managedSchedule(p, store, project, id); err == nil {
		err = store.Delete(project, id)
	}
	s.auditUserP(p, audit.ActionScheduleDelete, err, map[string]any{"project": project, "scheduleId": id})
	if err != nil {
		return nil, err
	}
	return map[string]any{"ok": true, "id": id, "project": project}, nil
}

func (s *Server) userMCPScheduleRun(p userMCPPrincipal, args map[string]any) (map[string]any, error) {
	project, store, err := s.userMCPSchedules(p, argString(args, "project"))
	if err != nil {
		return nil, err
	}
	id := argString(args, "id")
	var sessionID string
	if _, err = s.managedSchedule(p, store, project, id); err == nil {
		if err = s.checkStartRateActor(p.ActorID); err == nil {
			sessionID, err = s.bot.RunScheduleNow(project, id, p.ActorID)
		}
	}
	// The bot records each start itself, as it does for those by the clock.
	if err != nil {
		s.auditUserP(p, audit.ActionScheduleRun, err, map[string]any{"project": project, "scheduleId": id})
		return nil, err
	}
	return map[string]any{
		"ok": true, "id": id, "project": project, "sessionId": sessionID, "url": s.sessionPublicURL(sessionID),
	}, nil
}

func (s *Server) scheduleChanged(p userMCPPrincipal, action, project, id string, x schedule.Schedule, err error) (map[string]any, error) {
	s.auditUserP(p, action, err, map[string]any{"project": project, "scheduleId": id})
	if err != nil {
		return nil, err
	}
	return map[string]any{"ok": true, "id": id, "project": project, "schedule": s.scheduleJSON(p, x, s.prFactsFor(p, project))}, nil
}

// managedSchedule returns a schedule that p may change.
func (s *Server) managedSchedule(p userMCPPrincipal, store *schedule.Store, project, id string) (schedule.Schedule, error) {
	x, err := store.Get(project, id)
	if err == nil && !s.mayManageSchedule(p, x) {
		err = errUserMCPForbidden
	}
	return x, err
}

// mayManageSchedule lets the owner, a project admin, and a web admin change a schedule.
func (s *Server) mayManageSchedule(p userMCPPrincipal, x schedule.Schedule) bool {
	return config.RoleAtLeast(p.Role, config.WebRoleAdmin) ||
		p.ActorID != "" && config.SameActor(p.ActorID, x.OwnerID) ||
		s.cfg.ResolveCapabilities(x.Project, p.ActorID).AdminProject
}

func (s *Server) saveSchedule(p userMCPPrincipal, store *schedule.Store, project, id string, args map[string]any) (schedule.Schedule, error) {
	if p.ActorID == "" {
		return schedule.Schedule{}, errors.New("login required to schedule sessions")
	}
	if id != "" {
		if _, err := s.managedSchedule(p, store, project, id); err != nil {
			return schedule.Schedule{}, err
		}
	}
	d := schedule.Draft{
		Name: argString(args, "name"), Prompt: argString(args, "prompt"),
		Mode: argString(args, "mode"), Model: argString(args, "model"),
		When: schedule.Cadence{Every: argString(args, "every"), Time: argString(args, "time"), Zone: argString(args, "timezone")},
	}
	d.When.Day, _ = opsArgInt(args, "day")
	if days, ok := args["days"].([]any); ok {
		for _, v := range days {
			n, ok := opsArgInt(map[string]any{"day": v}, "day")
			if !ok {
				return schedule.Schedule{}, errors.New("days must be numbers from 0 to 6")
			}
			d.When.Days = append(d.When.Days, n)
		}
	}
	switch v := args["limitUsd"].(type) {
	case nil:
	case float64:
		d.LimitUSD = v
	default:
		// Never read as no limit.
		return schedule.Schedule{}, errors.New("limitUsd must be a number")
	}
	if err := s.bot.CheckSchedule(project, p.ActorID, d.Mode, d.Model); err != nil {
		return schedule.Schedule{}, err
	}
	return store.Save(project, id, d, p.ActorID, cmp.Or(p.DisplayName, p.ActorID), time.Now())
}

func (s *Server) scheduleJSON(p userMCPPrincipal, x schedule.Schedule, facts *prFacts) map[string]any {
	runs := []map[string]any{}
	for i := len(x.Runs) - 1; i >= 0 && len(runs) < shownScheduleRuns; i-- {
		r := x.Runs[i]
		row := map[string]any{"at": r.At, "skipped": r.Skipped, "error": r.Error}
		if r.By != "" {
			row["by"], _ = s.loginTokenProfile(r.By)
		}
		if r.SessionID != "" {
			row["sessionId"] = r.SessionID
			row["running"] = s.bot.ThreadRunning(r.SessionID)
			if e, ok := s.sessions.Get(r.SessionID); ok {
				row["label"], row["goal"] = e.EffectiveLabel(), e.Goal
			}
			row["prs"] = facts.ofSession(r.SessionID)
			usd, unpriced, known := s.bot.SessionCost(r.SessionID)
			if known {
				row["costUsd"] = usd
			}
			if len(unpriced) > 0 {
				row["unpriced"] = unpriced
			}
		}
		runs = append(runs, row)
	}
	out := map[string]any{
		"id": x.ID, "project": x.Project, "name": x.Name, "prompt": x.Prompt, "mode": x.Mode, "model": x.Model,
		"every": x.When.Every, "time": x.When.Time, "timezone": x.When.Zone, "days": x.When.Days, "day": x.When.Day,
		"when": x.When.String(), "limitUsd": x.LimitUSD,
		"ownerId": x.OwnerID, "ownerName": x.OwnerName, "canManage": s.mayManageSchedule(p, x),
		"paused": x.Paused, "stopped": x.Stopped, "runs": runs, "updatedAt": x.UpdatedAt,
	}
	if !x.Paused {
		out["nextAt"] = x.NextAt
	}
	// This is a minimum while unpriced names a model.
	out["spentUsd"], out["unpriced"] = s.bot.ScheduleSpend(x, time.Now())
	return out
}

func (s *Server) userAPISchedule(tool string) userAPIHandler {
	return func(w http.ResponseWriter, r *http.Request, p userMCPPrincipal) {
		args := map[string]any{}
		if r.Method == http.MethodPost {
			var ok bool
			if args, ok = s.userAPIBody(w, r); !ok {
				return
			}
		}
		args["project"], args["id"] = r.PathValue("project"), r.PathValue("id")
		s.userAPICall(w, r, p, tool, args)
	}
}
