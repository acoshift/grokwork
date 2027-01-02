package bot

import (
	"encoding/json/v2"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"maps"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/acoshift/grokwork/internal/atomicfile"
	"github.com/acoshift/grokwork/internal/audit"
	"github.com/acoshift/grokwork/internal/config"
	"github.com/acoshift/grokwork/internal/grokrun"
	"github.com/acoshift/grokwork/internal/history"
	"github.com/acoshift/grokwork/internal/inbox"
	"github.com/acoshift/grokwork/internal/spend"
)

// Spending limits: what the agents of a project may cost in a UTC month
// (projects.<name>.spendLimit). At the limit grokwork tells the admins, and refuses
// new agent work if the project says so.
//
// A model is called in two places only: executeTask, which asks requireCanRun, and
// TryModels, for everything outside of a session. Both ask requireSpend. The start
// paths ask it as well, before they create anything, so that a person gets the reason
// at once and no empty session stays behind.
//
// The rule is the same for all: nothing new starts, and what runs goes on. So a
// project can go over its limit by what its runs cost that were going on when it was
// reached: a CLI reports what it used only at its end.
//
// Runs whose cost is not known do not stop a project, unlike a schedule: one model
// without a price would block everybody's work. Every place that shows the figure says
// that it is a minimum, and the admins hear of it once a month.

const (
	spendWarnPercent       = 80
	spendCheckInitialDelay = 2 * time.Minute
	spendCheckInterval     = time.Hour
)

// SpendLimitError refuses new agent work in a project that is at its limit.
type SpendLimitError struct {
	Project string
	Status  SpendLimitStatus
}

func (e *SpendLimitError) Error() string {
	return fmt.Sprintf("this project has reached its spending limit for %s: %s. A web admin can raise the limit in the project's settings. Otherwise new work can start on %s (UTC)",
		e.Status.Start.Format("January"), e.Status.used(), e.Status.End().Format("2 January"))
}

// errSpendUnknown refuses work when the limit cannot be checked. The cause is in the
// log only: it can hold a local path.
var errSpendUnknown = errors.New("the spending limit of this project cannot be checked now, because the record of its runs cannot be read: a web admin can look in the server's log")

// IsSpendLimit reports whether err refused work because of a spending limit.
func IsSpendLimit(err error) bool {
	_, ok := errors.AsType[*SpendLimitError](err)
	return ok || errors.Is(err, errSpendUnknown)
}

// SpendLimitStatus is how much of a project's limit is used.
type SpendLimitStatus struct {
	LimitUSD float64
	// Stops means that new work is refused at the limit, and not only a warning sent.
	Stops bool
	// Start is the first moment of the month.
	Start time.Time
	spend.Month
}

// End is when the next month begins.
func (s SpendLimitStatus) End() time.Time { return s.Start.AddDate(0, 1, 0) }

// Percent is how much of the limit is used, without a fraction. It is 100 only when
// the limit is really reached.
func (s SpendLimitStatus) Percent() int {
	return int(min(s.Dollars/s.LimitUSD*100, 1e6))
}

// Reached reports that the limit is used up.
func (s SpendLimitStatus) Reached() bool { return s.Dollars >= s.LimitUSD }

// used is "$41.20 of $50.00 used", with "at least" when that is not all.
func (s SpendLimitStatus) used() string {
	out := fmt.Sprintf("$%.2f of $%.2f used", s.Dollars, s.LimitUSD)
	if s.Minimum() {
		out = "at least " + out
	}
	return out
}

// unknown explains why the figure is a minimum. Empty when it is not.
func (s SpendLimitStatus) unknown() string {
	if !s.Minimum() {
		return ""
	}
	n := s.Unpriced + s.Unreported
	return fmt.Sprintf("The cost of %d run%s is not known, so the real total is higher.", n, plural(n))
}

func (b *Bot) openSpendLimits(dataDir string) {
	b.spendMonths = spend.NewMonths(b.history, b.quickReviews)
	b.spendNotices = map[string]spendNotice{}
	raw, err := os.ReadFile(spendNoticesPath(dataDir))
	if errors.Is(err, fs.ErrNotExist) {
		return
	}
	if err == nil {
		err = json.Unmarshal(raw, &b.spendNotices)
	}
	if err != nil {
		// The only harm is a notice that comes twice.
		log.Printf("warn: spending limits: read the notices sent: %v", err)
		b.spendNotices = map[string]spendNotice{}
	}
}

func spendNoticesPath(dataDir string) string { return filepath.Join(dataDir, "spend-notices.json") }

// SpendLimit reports how much of project's limit is used now. ok is false when it has
// none.
func (b *Bot) SpendLimit(project string) (st SpendLimitStatus, ok bool, err error) {
	if b == nil || b.cfg == nil || b.spendMonths == nil {
		return st, false, nil
	}
	project = strings.TrimSpace(project)
	limit, ok := b.cfg.ProjectSpendLimit(project)
	if !ok {
		return st, false, nil
	}
	now := time.Now()
	if b.spendNow != nil {
		now = b.spendNow()
	}
	now = now.UTC()
	month, err := b.spendMonths.Project(project, b.cfg, now)
	if err != nil {
		return st, true, err
	}
	return SpendLimitStatus{
		LimitUSD: *limit.MonthlyUSD, Stops: limit.Stops(), Month: month,
		Start: time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, time.UTC),
	}, true, nil
}

// ModelsUsed says when each model last ran in this UTC month.
func (b *Bot) ModelsUsed(now time.Time) (map[string]time.Time, error) {
	if b == nil || b.spendMonths == nil {
		return nil, errors.New("no usage is recorded")
	}
	return b.spendMonths.Models(now)
}

// requireSpend refuses new agent work in a project that is at its limit, if the limit
// stops work. It reads logs that changed, so do not hold a thread's lock.
func (b *Bot) requireSpend(project string) error {
	if limit, ok := b.cfg.ProjectSpendLimit(project); !ok || !limit.Stops() {
		return nil
	}
	st, ok, err := b.SpendLimit(project)
	switch {
	case err != nil:
		log.Printf("error: spending limit project=%s: %v", project, err)
		return errSpendUnknown
	case ok && st.Stops && st.Reached():
		return &SpendLimitError{Project: project, Status: st}
	}
	return nil
}

// auditSpendRefusal records work that was refused without a person waiting for the
// answer: it was in the queue, or grokwork wanted to start it itself. The handlers
// record the refusals that a person gets.
func (b *Bot) auditSpendRefusal(threadID, project string, actor Actor, cause error) {
	if b.audit == nil {
		return
	}
	if err := b.audit.Append(audit.Event{
		Action: audit.ActionSessionStart, Actor: actor.ID, Error: cause.Error(),
		Detail: map[string]any{"project": project, "threadId": threadID, "source": "spend-limit"},
	}); err != nil {
		log.Printf("warn: audit %s: %v", audit.ActionSessionStart, err)
	}
}

// OneOffCLI is cli for one call outside of a session, which is recorded in the
// project's spending as what. Use it with TryModels.
func (b *Bot) OneOffCLI(project string, cli config.AgentCLI, what string) grokrun.CLI {
	out := b.cfg.ProjectCLI(project, cli)
	out.OnResult = func(res grokrun.Result) { b.recordOneOff(project, cli, what, res) }
	return out
}

// recordOneOff records what a call outside of a session used, also when its answer was
// no good. An empty what is a quick review.
func (b *Bot) recordOneOff(project string, cli config.AgentCLI, what string, res grokrun.Result) {
	u := turnUsage(res)
	if u == nil && !res.Worked && res.Code != 0 {
		return // the CLI could not do anything, as when it is not installed
	}
	if err := b.quickReviews.AddTurns(time.Now(), project, history.Turn{User: what, Agent: cli.Agent.String(), Model: cli.Model, Usage: u}); err != nil {
		log.Printf("warn: record usage project=%s: %v", project, err)
	}
	b.NoteSpend(project)
}

// deleteHistoryKeepSpend deletes a session's log and keeps what the session cost,
// because the money is spent all the same.
func (b *Bot) deleteHistoryKeepSpend(threadID string) error {
	th, err := b.history.Get(threadID)
	if err != nil {
		log.Printf("warn: keep the cost of thread=%s: %v", threadID, err)
	}
	// Deleted first: a delete that fails is tried again, and must not count twice.
	if err := b.history.Delete(threadID); err != nil {
		return err
	}
	turns := slices.DeleteFunc(th.Turns, func(t history.Turn) bool { return t.Usage == nil && !spend.Unreported(t) })
	if err := b.quickReviews.AddTurns(time.Now(), th.Project, turns...); err != nil {
		log.Printf("warn: keep the cost of thread=%s: %v", threadID, err)
	}
	return nil
}

// spendNotice is what the admins of a project know. It is stored before a notice goes
// out, so a restart repeats none.
type spendNotice struct {
	Month string `json:"month"`
	// LimitUSD is the limit that Told is about.
	LimitUSD float64 `json:"limitUsd"`
	// Told is the highest step they were told of: 0, spendWarnPercent, or 100.
	Told int `json:"told,omitzero"`
	// ToldUnpriced means they know that some models have no price.
	ToldUnpriced bool `json:"toldUnpriced,omitzero"`
}

// next is n after st, and which notices are due. Each step is told once a month. A new
// limit forgets the steps that it takes back, so they can be told again.
func (n spendNotice) next(st SpendLimitStatus) (out spendNotice, step int, unpriced bool) {
	level := 0
	switch {
	case st.Reached():
		level = 100
	case st.Dollars*100 >= st.LimitUSD*spendWarnPercent:
		level = spendWarnPercent
	}
	if n.Month != st.Key {
		n = spendNotice{Month: st.Key}
	}
	if n.LimitUSD != st.LimitUSD {
		n.LimitUSD, n.Told = st.LimitUSD, min(n.Told, level)
	}
	if level > n.Told {
		n.Told, step = level, level
	}
	if st.Unpriced > 0 && !n.ToldUnpriced {
		n.ToldUnpriced, unpriced = true, true
	}
	return n, step, unpriced
}

// NoteSpend tells the admins of a project when a step of its limit is reached. Call it
// after anything that can change the answer: a run that ended, a new limit, new prices.
func (b *Bot) NoteSpend(project string) {
	if b == nil {
		return
	}
	// Locked before the status is read, or an older one could be compared last.
	b.spendNoticeMu.Lock()
	st, ok, err := b.SpendLimit(project)
	if err != nil {
		log.Printf("error: spending limit project=%s: %v", project, err)
	}
	if !ok || err != nil {
		b.spendNoticeMu.Unlock()
		return
	}
	was := b.spendNotices[project]
	now, step, unpriced := was.next(st)
	if now != was {
		b.spendNotices[project] = now
		maps.DeleteFunc(b.spendNotices, func(_ string, n spendNotice) bool { return n.Month != st.Key })
		raw, err := json.Marshal(b.spendNotices, json.Deterministic(true))
		if err == nil {
			err = atomicfile.Write(spendNoticesPath(b.cfg.DataDir), raw, 0o600)
		}
		if err != nil {
			log.Printf("warn: spending limits: save the notices sent: %v", err)
		}
	}
	b.spendNoticeMu.Unlock()
	if step > 0 {
		b.sendSpendNotice(project, st, step)
	}
	if unpriced {
		b.spendInbox(project, "Some costs are not known · "+project, unpricedNotice(st))
	}
}

func unpricedNotice(st SpendLimitStatus) string {
	names := make([]string, 0, len(st.UnpricedModels))
	for _, m := range st.UnpricedModels {
		if m == "" {
			m = "an unnamed model"
		}
		names = append(names, m)
	}
	return "The spending limit counts only runs whose cost is known. These models have no complete price: " + strings.Join(names, ", ") +
		". A web admin can set prices in Settings under Model prices."
}

func (b *Bot) sendSpendNotice(project string, st SpendLimitStatus, step int) {
	month := st.Start.Format("January")
	subject := "Spending limit reached · " + project
	next := "This is only a warning: work goes on."
	switch {
	case step < 100:
		subject = fmt.Sprintf("%d%% of the spending limit used · %s", st.Percent(), project)
		if st.Stops {
			next = "At the limit, new agent work is refused."
		}
	case st.Stops:
		next = "New agent work is refused until a web admin raises the limit, or until " + st.End().Format("2 January") + " (UTC). Work that is running goes on."
	}
	used := []rune(st.used())
	body := strings.ToUpper(string(used[:1])) + string(used[1:]) + " in " + month + ". " + next
	if u := st.unknown(); u != "" {
		body += " " + u
	}
	log.Printf("spending limit: project=%s step=%d used=%.2f limit=%.2f stops=%v", project, step, st.Dollars, st.LimitUSD, st.Stops)
	b.spendInbox(project, subject, body)
	if err := b.SendProjectMessage(project, subject+"\n"+body); err != nil && !errors.Is(err, config.ErrNoDiscordChannel) {
		log.Printf("warn: spending limit project=%s: discord: %v", project, err)
	}
}

func (b *Bot) spendInbox(project, subject, body string) {
	for _, id := range b.spendAdmins(project) {
		if err := b.QueueInbox(id, inbox.KindSpendLimit, subject, body, "/projects/"+url.PathEscape(project)+"/spend", "", project); err != nil {
			log.Printf("warn: spending limit project=%s: inbox: %v", project, err)
		}
	}
}

// spendAdmins are the web admins, who can change the limit, and the project's admins.
func (b *Bot) spendAdmins(project string) []string {
	var out []string
	add := func(id string) {
		id = b.canonicalActorID(id)
		// An inbox is kept under the id that a login has, and Discord's has no prefix.
		if config.IsDiscordActor(id) {
			id = config.ActorSubject(id)
		}
		if id != "" && !slices.Contains(out, id) {
			out = append(out, id)
		}
	}
	for _, id := range b.cfg.WebAuthAdminIDs() {
		add(id)
	}
	for _, id := range b.cfg.ProjectActorIDs(project) {
		if b.cfg.ResolveCapabilities(project, id).AdminProject {
			add(id)
		}
	}
	return out
}

// CheckSpendLimits looks at every project, as after a change of the prices.
func (b *Bot) CheckSpendLimits() {
	for _, project := range b.cfg.ProjectNames() {
		b.NoteSpend(project)
	}
}

// startSpendCheck catches what the check after each run missed, because the process
// ended in between or somebody edited the settings by hand.
func (b *Bot) startSpendCheck() {
	b.spendCheckOnce.Do(func() {
		go func() {
			ctx := b.bgContext()
			for delay := spendCheckInitialDelay; sleepCtx(ctx, delay); delay = spendCheckInterval {
				b.CheckSpendLimits()
			}
		}()
	})
}
