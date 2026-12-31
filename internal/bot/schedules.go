package bot

import (
	"cmp"
	"errors"
	"fmt"
	"log"
	"slices"
	"strings"
	"time"

	"github.com/acoshift/grokwork/internal/audit"
	"github.com/acoshift/grokwork/internal/config"
	"github.com/acoshift/grokwork/internal/history"
	"github.com/acoshift/grokwork/internal/inbox"
	"github.com/acoshift/grokwork/internal/schedule"
	"github.com/acoshift/grokwork/internal/sessionstore"
	"github.com/acoshift/grokwork/internal/spend"
)

// Scheduled sessions. A schedule (internal/schedule) starts an ordinary web session
// at its times, with the access that its owner has at that moment.

const scheduleTick = 20 * time.Second

// ViaSchedule is Actor.Via for a session a schedule started.
const ViaSchedule = "schedule"

// Schedules is the store. It is nil when its file could not be read.
func (b *Bot) Schedules() *schedule.Store {
	if b == nil {
		return nil
	}
	return b.schedules
}

// ThreadRunning reports whether a session runs or has work waiting.
func (b *Bot) ThreadRunning(threadID string) bool { return b.threadBusy(threadID) }

func (b *Bot) startSchedules() {
	if b.schedules == nil {
		return
	}
	b.schedulesOnce.Do(func() {
		go func() {
			ctx := b.bgContext()
			for sleepCtx(ctx, scheduleTick) {
				b.runDueSchedules(time.Now())
			}
		}()
	})
}

// runDueSchedules starts what is due. What was missed while grokwork was down is still
// due, once, however many times it was missed.
func (b *Bot) runDueSchedules(now time.Time) {
	// Claims are refused until the runs of the last process are recovered.
	if b.schedules == nil || !b.Ready() || b.stopping.Load() || !b.cfg.FeatureStartSessions() {
		return
	}
	for _, s := range b.schedules.Due(now) {
		if _, err := b.runSchedule(s.Project, s.ID, "", now); err != nil {
			log.Printf("schedule: %s project=%s: %v", s.ID, s.Project, err)
		}
	}
}

var (
	errScheduleSkipped = errors.New("skipped")
	errScheduleWaits   = errors.New("waits for a free slot")
)

// RunScheduleNow starts a schedule by hand, for actorID. Its owner's access is used,
// and its next time stays.
func (b *Bot) RunScheduleNow(project, id, actorID string) (sessionID string, err error) {
	if b == nil || b.schedules == nil {
		return "", errors.New("schedules are unavailable on this server")
	}
	return b.runSchedule(project, id, cmp.Or(actorID, "someone"), time.Now())
}

// runSchedule starts one session of a schedule. by is empty for a start by the clock.
func (b *Bot) runSchedule(project, id, by string, now time.Time) (sessionID string, err error) {
	// One at a time, so that a start by hand and one by the clock see each other.
	b.scheduleMu.Lock()
	defer b.scheduleMu.Unlock()
	s, err := b.schedules.Get(project, id)
	if err != nil {
		return "", err
	}
	if by == "" && (s.Paused || s.NextAt.After(now)) {
		return "", nil
	}
	if why := b.scheduleRefusal(s); why != "" {
		b.stopSchedule(s, why)
		return "", errors.New(why)
	}
	if why := b.scheduleSkip(s, now); why != "" {
		if by != "" {
			return "", errors.New(why)
		}
		_, err := b.schedules.Update(project, id, func(s *schedule.Schedule) error {
			s.NextAt = s.When.Next(now)
			s.AddRun(schedule.Run{At: now.UTC(), Skipped: why})
			return nil
		})
		return "", cmp.Or(err, fmt.Errorf("%w: %s", errScheduleSkipped, why))
	}
	if err := b.runCapError(s.OwnerID); err != nil {
		if by != "" {
			return "", err
		}
		return "", errScheduleWaits // still due at the next tick
	}

	// Written down first. If the process ends before the session exists, the run is
	// shown as cut off, and never started twice.
	at := now.UTC()
	s, err = b.schedules.Update(project, id, func(s *schedule.Schedule) error {
		if by == "" {
			s.NextAt = s.When.Next(now)
		}
		s.AddRun(schedule.Run{At: at, By: by})
		return nil
	})
	if err != nil {
		return "", err
	}
	res, err := b.StartWebTask(StartWebTaskOpts{
		Project: project, Prompt: b.schedulePrompt(s), Title: s.Name, Mode: s.Mode, Model: s.Model,
		Actor: Actor{ID: s.OwnerID, DisplayName: s.OwnerName, Via: ViaSchedule}, WebNative: true,
	})
	if _, uerr := b.schedules.Update(project, id, func(s *schedule.Schedule) error {
		i := len(s.Runs) - 1
		if i < 0 || !s.Runs[i].At.Equal(at) {
			return errors.New("the run is gone")
		}
		if errors.Is(err, ErrShuttingDown) {
			// Refused before it began, so it is due again after the restart.
			s.Runs = s.Runs[:i]
			if by == "" {
				s.NextAt = at
			}
			return nil
		}
		s.Runs[i].SessionID = res.ThreadID
		if err != nil {
			s.Runs[i].Error = truncateRunes(err.Error(), 300)
		}
		return nil
	}); uerr != nil {
		log.Printf("warn: schedule %s: record the run: %v", id, uerr)
	}
	b.auditSchedule(s, by, res.ThreadID, err)
	if err != nil {
		return "", err
	}
	if _, _, err := b.sessions.Patch(res.ThreadID, func(e *sessionstore.Entry) { e.ScheduleID = id }); err != nil {
		log.Printf("warn: schedule %s: stamp session %s: %v", id, res.ThreadID, err)
	}
	log.Printf("schedule: %s project=%s started %s", id, project, res.ThreadID)
	return res.ThreadID, nil
}

// CheckSchedule reports why actorID may not have a schedule that starts such a task.
// It spends money again and again without anybody asking, so it takes the capability
// to ship in every mode.
func (b *Bot) CheckSchedule(project, actorID, mode, model string) error {
	if !b.cfg.ResolveCapabilities(project, actorID).CanShip() {
		return errors.New("your role on this project does not include scheduling sessions: it needs the same capability as shipping")
	}
	if m := strings.TrimSpace(mode); m != "" && webTaskKind(m) == KindTask {
		return fmt.Errorf("unknown mode %q", m)
	}
	_, err := b.checkWebTask(project, actorID, mode, model)
	return err
}

// scheduleRefusal reads the owner's access again. A reason stops the schedule until a
// person saves or resumes it.
func (b *Bot) scheduleRefusal(s schedule.Schedule) string {
	if !b.memberOfProject(s.Project, s.OwnerID) {
		return "its owner no longer has access to the project"
	}
	if !b.cfg.ResolveCapabilities(s.Project, s.OwnerID).CanShip() {
		return "its owner may no longer schedule sessions on the project"
	}
	return ""
}

// memberOfProject reports whether an account may start work on a project now. Work
// that starts by itself asks each time, because access can be taken away.
func (b *Bot) memberOfProject(project, actorID string) bool {
	role, ok := b.cfg.ResolveWebRoleForConfig(actorID)
	return actorID != "" && ok && config.RoleAtLeast(role, config.WebRoleMember) && b.cfg.CanAccessProject(project, actorID, role)
}

func (b *Bot) stopSchedule(s schedule.Schedule, why string) {
	if _, err := b.schedules.Update(s.Project, s.ID, func(s *schedule.Schedule) error {
		s.Paused, s.Stopped = true, why
		return nil
	}); err != nil {
		log.Printf("warn: schedule %s: stop: %v", s.ID, err)
		return
	}
	b.auditSchedule(s, "", "", errors.New(why))
	if s.OwnerID == "" {
		return
	}
	if err := b.QueueInbox(s.OwnerID, inbox.KindScheduleStopped, "Schedule stopped · "+s.Name, why, "", "", s.Project); err != nil {
		log.Printf("warn: schedule %s: inbox: %v", s.ID, err)
	}
}

// scheduleSkip is why this run is left out. The next one is tried again.
func (b *Bot) scheduleSkip(s schedule.Schedule, now time.Time) string {
	if b.cfg.ProjectDisabled(s.Project) {
		return "the project is inactive"
	}
	if last := s.LastSession(); last != "" && b.threadBusy(last) {
		return "the last run is still going"
	}
	if err := b.requireSpend(s.Project); err != nil {
		return err.Error()
	}
	if s.LimitUSD <= 0 {
		return ""
	}
	used, unpriced := b.ScheduleSpend(s, now)
	switch {
	case len(unpriced) > 0:
		return "the spending limit cannot be checked, because the cost of these models is not known: " + strings.Join(unpriced, ", ")
	case used >= s.LimitUSD:
		return "this month's spending limit is used up"
	}
	return ""
}

// ScheduleSpend is what the sessions of a schedule cost in now's month (UTC, as in the
// spend report), and the models whose runs have no known cost: they have no price, or
// their CLI did not say what they used.
func (b *Bot) ScheduleSpend(s schedule.Schedule, now time.Time) (usd float64, unpriced []string) {
	month := now.UTC().Format("2006-01")
	seen := map[string]bool{}
	for _, r := range s.Runs {
		if r.SessionID == "" || seen[r.SessionID] {
			continue
		}
		seen[r.SessionID] = true
		th, err := b.history.Get(r.SessionID)
		if err != nil {
			continue // it has not finished its first run
		}
		for _, turn := range th.Turns {
			if at, err := time.Parse(time.RFC3339, turn.At); err != nil || at.UTC().Format("2006-01") != month {
				continue
			}
			row := spend.ForThread(history.Thread{Turns: []history.Turn{turn}}, b.cfg)
			usd += row.Dollars
			// A run that worked and reported no tokens cost something all the same.
			unknown := row.Unpriced > 0 || (turn.Usage == nil || turn.Usage.BilledTokens() == 0) && turn.Status == "done" && turn.RunKind != RunKindNotice
			if name := cmp.Or(turn.Model, "unknown"); unknown && !slices.Contains(unpriced, name) {
				unpriced = append(unpriced, name)
			}
		}
	}
	return usd, unpriced
}

// schedulePrompt adds what a session cannot know: that nobody waits for its answer,
// and what the runs before it left open.
func (b *Bot) schedulePrompt(s schedule.Schedule) string {
	var sb strings.Builder
	fmt.Fprintf(&sb, "%s\n\n---\nThis is a run of the schedule %q (%s, %s). Nobody is watching it, so do not wait for an answer. If you cannot decide something, say so in your last message.", s.Prompt, s.Name, s.When, s.When.Zone)
	if last := s.LastSession(); last != "" {
		fmt.Fprintf(&sb, "\nThe session of the run before this one: %s.", last)
	}
	var open []string
	for _, r := range slices.Backward(s.Runs) {
		e, ok := b.sessions.Get(r.SessionID)
		if !ok || r.SessionID == "" {
			continue
		}
		e.NormalizePRs()
		for _, pr := range e.OpenPRs() {
			if pr.URL != "" && !slices.Contains(open, pr.URL) && len(open) < 5 {
				open = append(open, pr.URL)
			}
		}
	}
	if len(open) > 0 {
		fmt.Fprintf(&sb, "\nPull requests of earlier runs that are still open: %s. Do not open another one for the same change.", strings.Join(open, ", "))
	}
	return sb.String()
}

func (b *Bot) auditSchedule(s schedule.Schedule, by, sessionID string, err error) {
	if b.audit == nil {
		return
	}
	ev := audit.Event{
		Action: audit.ActionScheduleRun, Actor: s.OwnerID, OK: err == nil,
		Detail: map[string]any{"project": s.Project, "scheduleId": s.ID, "source": ViaSchedule},
	}
	if by != "" {
		ev.Detail["by"] = by
	}
	if sessionID != "" {
		ev.Detail["threadId"] = sessionID
	}
	if err != nil {
		ev.Error = err.Error()
	}
	if aerr := b.audit.Append(ev); aerr != nil {
		log.Printf("warn: audit %s: %v", ev.Action, aerr)
	}
}
