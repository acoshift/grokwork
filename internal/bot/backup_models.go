package bot

import (
	"context"
	"log"
	"os/exec"
	"strings"
	"time"

	"github.com/acoshift/grokwork/internal/config"
	"github.com/acoshift/grokwork/internal/grokrun"
	"github.com/acoshift/grokwork/internal/quota"
	"github.com/acoshift/grokwork/internal/runjournal"
	"github.com/acoshift/grokwork/internal/sessionstore"
	"github.com/acoshift/grokwork/internal/timeline"
)

// A review, a question on a pull request, a title, and Auto's judge move on to a
// backup model (config.AgentCLI.Backups) when theirs is not available. There are two
// chances: before the job starts, from what earlier runs and polls found out, and
// after its first run, if the provider failed before the agent did anything. A
// session never moves later, because its conversation belongs to one CLI.

// unavailable says why cli should not be used now. Empty means nothing speaks
// against it, which is also the answer when nothing is known.
func (b *Bot) unavailable(project string, cli config.AgentCLI) string {
	if _, err := exec.LookPath(cli.CLI().Resolved().Bin); err != nil {
		return "it is not installed on this server"
	}
	gemini := cli.Agent == grokrun.AgentAntigravity
	if gemini && b.agySignedOut.Load() {
		return "nobody is signed in to it"
	}
	model := grokrun.RateModel(cli.Model)
	r := b.quotas.Get(b.cfg.QuotaAccount(project, cli.Agent), time.Now())
	if _, blocked := r.Blocked(model); blocked {
		return "its plan limit is reached"
	}
	if r.Down(model) {
		return "it could not be reached"
	}
	if gemini && !r.Known() && b.cfg.ChosenForAutoOnly(cli.Model) {
		return "its plan limits are not known, so it may be paid by use"
	}
	return ""
}

// nextBackup is the first available model of backups, which keeps the ones after it
// as its own.
func (b *Bot) nextBackup(project string, backups []string) (config.AgentCLI, bool) {
	for i, model := range backups {
		cli, ok := b.cfg.BackupCLI(model)
		if !ok || b.unavailable(project, cli) != "" {
			continue
		}
		cli.Backups = backups[i+1:]
		return cli, true
	}
	return config.AgentCLI{}, false
}

// withBackup is cli, or its first available backup when cli is not available. With
// none available it is cli again: what is known may be out of date, and a run that
// fails says more than a refusal to start one.
func (b *Bot) withBackup(project string, cli config.AgentCLI) config.AgentCLI {
	why := b.unavailable(project, cli)
	if why == "" {
		return cli
	}
	next, ok := b.nextBackup(project, cli.Backups)
	if !ok {
		return cli
	}
	log.Printf("task: backup model project=%s %s %q: %s, using %q", project, cli.Agent, cli.Model, why, next.Model)
	return next
}

// recordOutage remembers how a call to cli ended, for the jobs after it.
func (b *Bot) recordOutage(project string, cli config.AgentCLI, outage grokrun.Outage, answered bool) {
	account, model, now := b.cfg.QuotaAccount(project, cli.Agent), grokrun.RateModel(cli.Model), time.Now()
	switch outage {
	case grokrun.OutageLimit:
		// claude has usually said so already, with the time the limit resets.
		if _, blocked := b.quotas.Get(account, now).Blocked(model); !blocked {
			b.quotas.Record(account, model, quota.Update{Refused: true}, now)
		}
	case grokrun.OutageModel:
		b.quotas.MarkDown(account, model, now)
	case grokrun.OutageAccount:
		b.quotas.MarkDown(account, "", now)
	case grokrun.OutageNone:
		if answered {
			b.quotas.MarkUp(account, model, now)
		}
	}
}

// maxModelTries bounds how long a job without a session waits for an answer.
const maxModelTries = 3

// TryModels calls fn with cli, and after a failure with its backups. When always is
// false, only a failure of the provider counts: fn can fail for a reason that every
// model would share.
//
// Every model call outside of a session goes through here, and the project's spending
// limit refuses it here.
func (b *Bot) TryModels(ctx context.Context, project string, cli config.AgentCLI, always bool, fn func(config.AgentCLI) error) error {
	if err := b.requireSpend(project); err != nil {
		return err
	}
	cli = b.withBackup(project, cli)
	for try := 1; ; try++ {
		err := fn(cli)
		if ctx.Err() != nil {
			return err
		}
		outage := grokrun.OutageOf(err)
		b.recordOutage(project, cli, outage, err == nil)
		if err == nil || try == maxModelTries || (outage == grokrun.OutageNone && !always) {
			return err
		}
		next, ok := b.nextBackup(project, cli.Backups)
		if !ok {
			return err
		}
		log.Printf("task: backup model project=%s %s %q failed, trying %q: %v", project, cli.Agent, cli.Model, next.Model, err)
		cli = next
	}
}

// DefaultReviewModel and DefaultAskModel name the model a new review or question
// would run on now if nobody names one.
func (b *Bot) DefaultReviewModel(project string) string {
	return b.defaultModel(project, b.cfg.ReviewAgentCLI, b.cfg.EffectiveReviewModel)
}

func (b *Bot) DefaultAskModel(project string) string {
	return b.defaultModel(project, b.cfg.AskAgentCLI, b.cfg.EffectiveAskModel)
}

func (b *Bot) defaultModel(project string, resolve func(string) (config.AgentCLI, error), configured func() string) string {
	cli, err := resolve("")
	if err != nil {
		return configured()
	}
	return b.withBackup(project, cli).Model
}

// moveToBackup gives a session its next backup model after a first run in which the
// provider failed before the agent did anything. The caller then runs the task again.
func (b *Bot) moveToBackup(ctx context.Context, threadID, project string, failed config.AgentCLI, res grokrun.Result) (note string, moved bool) {
	if res.Outage == grokrun.OutageNone || res.Worked || res.Cancelled || ctx.Err() != nil || b.stopping.Load() {
		return "", false
	}
	e, ok := b.session(threadID)
	if !ok || strings.TrimSpace(e.SessionID) != "" {
		return "", false
	}
	next, ok := b.nextBackup(project, e.BackupModels)
	if !ok {
		return "", false
	}
	why := map[grokrun.Outage]string{
		grokrun.OutageLimit:   "its plan limit is reached",
		grokrun.OutageModel:   "it did not answer",
		grokrun.OutageAccount: "it could not be reached",
	}[res.Outage]
	was := failed.Agent.Label()
	if failed.Model != "" {
		was = failed.Model
	}
	note = "Moved from " + was + " to " + next.Model + ": " + why + "."
	_, ok, err := b.sessions.Patch(threadID, func(e *sessionstore.Entry) {
		e.Agent, e.Model, e.BackupModels = next.Agent.String(), next.Model, next.Backups
		if e.AutoTier != "" {
			e.AutoReason += " " + note
		}
	})
	if err != nil || !ok {
		log.Printf("warn: move to backup model thread=%s: %v", threadID, err)
		return "", false
	}
	// The failed run's conversation has nothing in it.
	b.patchJournal(threadID, func(j *runjournal.Journal) { j.SessionID, j.Agent = "", next.Agent.String() })
	b.appendTimeline(threadID, timeline.KindNotice, timeline.Notice{Level: "warn", Text: note})
	log.Printf("task: backup model thread=%s: %s", threadID, note)
	return note, true
}
