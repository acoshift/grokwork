package bot

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log"
	"slices"
	"strings"
	"time"

	"github.com/acoshift/grokwork/internal/config"
	"github.com/acoshift/grokwork/internal/grokrun"
	"github.com/acoshift/grokwork/internal/quota"
	"github.com/acoshift/grokwork/internal/sessionstore"
)

const autoActivity = "choosing a model"

// AutoPending reports whether Auto has still to choose the session's model.
func (b *Bot) AutoPending(threadID string) bool {
	if b == nil || b.cfg == nil || !b.cfg.AutoTaskModel() {
		return false
	}
	e, _ := b.session(threadID)
	return strings.TrimSpace(e.Agent) == "" && strings.TrimSpace(e.SessionID) == "" && !e.IsProjectAgent() && !e.IsCaseClosed()
}

// chooseAutoModel gives a new session its model when the task model is Auto. It
// runs once: the stamp it leaves is what later runs and a restart read. It may take
// seconds, so it belongs to the run and never to the request that started it.
func (b *Bot) chooseAutoModel(ctx context.Context, project string, item taskItem) error {
	candidates := b.cfg.AutoCandidates()
	level := grokrun.TaskStandard
	task := strings.TrimSpace(item.parsed.Prompt)
	// With one list there is nothing to judge.
	if task != "" && (len(candidates[grokrun.TaskLight]) > 0 || len(candidates[grokrun.TaskHard]) > 0) {
		if judge, err := b.cfg.AutoClassifierCLI(); err != nil {
			log.Printf("warn: auto model thread=%s: %v", item.threadID, err)
		} else {
			kind := cmp.Or(item.snapRunKind, item.snapMode, "task")
			var got grokrun.Difficulty
			err := b.TryModels(ctx, project, judge, true, func(cli config.AgentCLI) (err error) {
				got, err = grokrun.ClassifyTask(ctx, b.OneOffCLI(project, cli, "Auto model choice"), kind, task, b.recordQuota(project, cli))
				return err
			})
			if ctx.Err() != nil {
				return errors.New("stopped while choosing a model")
			}
			if err != nil {
				log.Printf("warn: auto model thread=%s: %v", item.threadID, err)
			} else {
				level = got
			}
		}
	}
	now := time.Now()
	cli, reason, err := pickAutoModel(candidates, level, b.cfg.AutoMaxUsedPercent(), func(cli config.AgentCLI) quota.Reading {
		return b.quotas.Get(b.cfg.QuotaAccount(project, cli.Agent), now)
	})
	if err != nil {
		return err
	}
	for _, l := range autoFallback[level] {
		for _, c := range candidates[l] {
			if c.Model != cli.Model && !slices.Contains(cli.Backups, c.Model) &&
				(c.Agent != grokrun.AgentAntigravity || b.quotas.Get(b.cfg.QuotaAccount(project, c.Agent), now).Known()) {
				cli.Backups = append(cli.Backups, c.Model)
			}
		}
	}
	_, ok, err := b.sessions.Patch(item.threadID, func(e *sessionstore.Entry) {
		e.Agent, e.Model = cli.Agent.String(), cli.Model
		e.AutoTier, e.AutoReason = string(level), reason
		e.BackupModels = cli.Backups
	})
	if err != nil {
		return fmt.Errorf("save the chosen model: %w", err)
	}
	if !ok {
		return errors.New("save the chosen model: the session does not exist")
	}
	log.Printf("task: auto model thread=%s level=%s agent=%s model=%q reason=%q", item.threadID, level, cli.Agent, cli.Model, reason)
	return nil
}

// autoFallback is the order in which levels are tried when one has nothing left.
var autoFallback = map[grokrun.Difficulty][]grokrun.Difficulty{
	grokrun.TaskLight:    {grokrun.TaskLight, grokrun.TaskStandard, grokrun.TaskHard},
	grokrun.TaskStandard: {grokrun.TaskStandard, grokrun.TaskHard, grokrun.TaskLight},
	grokrun.TaskHard:     {grokrun.TaskHard, grokrun.TaskStandard, grokrun.TaskLight},
}

// pickAutoModel takes the first model of the level whose account is under
// maxUsed percent, else the one with the most left. An account with nothing left
// is never used, even when its plan would go on for extra money. An account with
// no reading counts as having room: not knowing must not stop work. Gemini is the
// exception, because agy says nothing exactly when it is paid by use.
func pickAutoModel(candidates map[grokrun.Difficulty][]config.AgentCLI, level grokrun.Difficulty, maxUsed int, reading func(config.AgentCLI) quota.Reading) (config.AgentCLI, string, error) {
	reasons := []string{strings.ToUpper(string(level[:1])) + string(level[1:]) + " task."}
	skip := func(cli config.AgentCLI, why string) {
		if line := cli.Agent.Label() + " skipped: " + why + "."; !slices.Contains(reasons, line) {
			reasons = append(reasons, line)
		}
	}
	var reset time.Time
	var down *config.AgentCLI
	found, unknown := false, false
	for i, l := range autoFallback[level] {
		if len(candidates[l]) == 0 {
			continue
		}
		var best config.AgentCLI
		bestUsed := -1.0
		// What was passed over is a reason only if something after it was taken.
		before := len(reasons)
		for _, cli := range candidates[l] {
			found = true
			r := reading(cli)
			if until, blocked := r.Blocked(grokrun.RateModel(cli.Model)); blocked {
				if !until.IsZero() && (reset.IsZero() || until.Before(reset)) {
					reset = until
				}
				skip(cli, "its plan limit is reached")
				continue
			}
			if cli.Agent == grokrun.AgentAntigravity && !r.Known() {
				unknown = true
				skip(cli, "its plan limits are not known, so it may be paid by use")
				continue
			}
			if r.Down(grokrun.RateModel(cli.Model)) {
				if down == nil {
					down = &cli
				}
				skip(cli, "it could not be reached")
				continue
			}
			full := r.Fullest()
			if full.UsedPercent < float64(maxUsed) {
				if i > 0 && len(candidates[level]) > 0 {
					reasons = append(reasons, fmt.Sprintf("No %s model has any limit left.", level))
				}
				return cli, strings.Join(reasons, " "), nil
			}
			skip(cli, fmt.Sprintf("%.0f%% of its %s limit is used", full.UsedPercent, limitName(full.Name)))
			if bestUsed < 0 || full.UsedPercent < bestUsed {
				best, bestUsed = cli, full.UsedPercent
			}
		}
		if bestUsed >= 0 {
			reasons = append(reasons[:before], fmt.Sprintf("Every account is over %d%%, and %s has the most left (%.0f%% used).", maxUsed, best.Agent.Label(), bestUsed))
			return best, strings.Join(reasons, " "), nil
		}
	}
	if down != nil {
		// Nothing else is left, and it may be back.
		return *down, strings.Join(append(reasons, "No other model is available, so "+down.Agent.Label()+" is tried again."), " "), nil
	}
	if !found {
		return config.AgentCLI{}, "", fmt.Errorf("%w: Auto has no enabled model", config.ErrNoTaskModel)
	}
	msg := "every model Auto can choose has reached its plan limit"
	if !reset.IsZero() {
		msg += ": the first limit resets at " + reset.UTC().Format("15:04 UTC on 2 January")
	}
	if unknown {
		msg += "; Gemini is left out because its plan limits are not known"
	}
	return config.AgentCLI{}, "", errors.New(msg)
}

func limitName(window string) string {
	switch window {
	case "five_hour":
		return "5-hour"
	case "seven_day":
		return "7-day"
	default:
		return window
	}
}
