package bot

import (
	"context"
	"errors"
	"fmt"
	"log"
	"slices"
	"strings"
	"time"

	"github.com/bwmarrin/discordgo"

	"github.com/acoshift/grokwork/internal/audit"
	"github.com/acoshift/grokwork/internal/checks"
	"github.com/acoshift/grokwork/internal/gitworktree"
	"github.com/acoshift/grokwork/internal/grokrun"
	"github.com/acoshift/grokwork/internal/inbox"
	"github.com/acoshift/grokwork/internal/sessionstore"
)

// A session that ships without a pull request has nobody to look at red checks before
// they are on the primary branch. So its checks run before the push, on the commit
// merged with that branch, and nothing is pushed while one fails. The session keeps the
// work and says why (Entry.ShipBlocked), and a person can have it checked again or ship
// it anyway.

const (
	// shipTries is how often a ship is checked again because the primary branch moved.
	shipTries = 4
	// shipUnfinished stays on the session when a restart cuts the checks off.
	shipUnfinished = "The checks before the push did not finish."

	// RunKindShip marks a task that ships a session that was held back.
	RunKindShip = "ship"

	shipAnywayPrompt = "Ship anyway"
	shipAgainPrompt  = "Check again and ship"
)

// shipRepo is one repository to ship.
type shipRepo struct {
	sessionstore.SessionRepo
	primary string
}

// shipTested is what the checks looked at. The push is only for that.
type shipTested struct {
	shipRepo
	head, base string
}

var errShipStopped = errors.New("stopped")

// checkBeforeShip runs the checks of every repository that has some, and waits. It
// returns what they looked at, and an error for people when nothing may be pushed.
func (b *Bot) checkBeforeShip(ctx context.Context, threadID, project string, repos []shipRepo) ([]shipTested, error) {
	if err := b.shipSecrets(ctx, project, repos); err != nil {
		return nil, err
	}
	b.endAgentChecks(threadID)
	for start := time.Now(); ; {
		if _, busy := b.verifying.LoadOrStore(threadID, ""); !busy {
			break
		}
		if time.Since(start) > agentChecksStop {
			return nil, errors.New("Other checks of this session still run.")
		}
		if !sleepCtx(ctx, 200*time.Millisecond) {
			return nil, errShipStopped
		}
	}
	defer b.verifying.Delete(threadID)

	e, _ := b.sessions.Get(threadID)
	e.Project = project
	var tested []shipTested
	var runs []sessionRun
	started := false
	defer func() {
		if !started {
			b.dropRuns(runs)
		}
	}()
	for _, r := range repos {
		x, run, err := b.startShipChecks(ctx, threadID, e, r)
		if err != nil {
			if len(repos) > 1 {
				err = fmt.Errorf("%s: %w", r.Name, err)
			}
			return nil, err
		}
		if run == nil {
			continue
		}
		if len(repos) > 1 {
			run.repo = r.Name
		}
		tested, runs = append(tested, x), append(runs, *run)
	}
	if len(runs) == 0 {
		return nil, nil
	}
	started = true
	b.setShipBlocked(threadID, shipUnfinished)
	b.publishRunActivity(threadID, "Running the checks before the push", "")
	v := b.verifyOfRuns(runs)
	b.verifying.Store(threadID, v.runID)
	ended := make(chan struct{})
	var results []verifyResult
	b.drainWG.Go(func() {
		defer close(ended)
		results = v.run()
	})
	select {
	case <-ended:
	case <-ctx.Done():
		b.cancelRuns(runs)
		<-ended
	}
	if ctx.Err() != nil || b.bgContext().Err() != nil {
		return nil, errShipStopped
	}
	b.storeLastVerify(threadID, results, v.runID, "")
	var failed []string
	for _, r := range b.currentRuns(runs) {
		if r.Status != checks.Passed && r.Status != checks.Failed {
			return nil, errors.New("Somebody stopped the checks.")
		}
	}
	for _, r := range results {
		if !r.OK {
			failed = append(failed, r.Name)
		}
	}
	if len(failed) > 0 {
		return nil, fmt.Errorf("These checks fail: %s.", strings.Join(failed, ", "))
	}
	return tested, nil
}

// shipSecrets holds a push back that would bring a secret of the project to GitHub. When
// it cannot look, it holds it back too.
func (b *Bot) shipSecrets(ctx context.Context, project string, repos []shipRepo) error {
	places := make([]sessionstore.SessionRepo, 0, len(repos))
	for _, r := range repos {
		places = append(places, r.SessionRepo)
	}
	finds, err := b.findSecrets(ctx, project, places)
	switch {
	case ctx.Err() != nil:
		return errShipStopped
	case len(finds) > 0:
		return fmt.Errorf("A secret of this project is in a commit: %s. Nothing was pushed, so it is enough to take it out of the commits of this session, also out of the older ones.", finds[0].Where())
	case err != nil:
		log.Printf("ship: look for secrets: %v", err)
		return errors.New("The commits could not be searched for the project's secrets.")
	}
	return nil
}

// startShipChecks gives no run for a repository without checks, or without a change.
func (b *Bot) startShipChecks(ctx context.Context, threadID string, e sessionstore.Entry, r shipRepo) (x shipTested, run *sessionRun, err error) {
	ctx, cancel := context.WithTimeout(ctx, prChecksGitTimeout)
	defer cancel()
	b.fetchForShip(ctx, r)
	head, err := gitworktree.HeadSHA(ctx, r.Cwd)
	if err != nil {
		return x, nil, errors.New("Its commit could not be read.")
	}
	t, err := loadCheckTarget(ctx, r.Cwd, originRef(r.primary), head)
	switch {
	case t.conflict:
		return x, nil, nil // the ship itself says what to do
	case t.known && len(t.changed) == 0:
		return x, nil, nil
	case err != nil:
		return x, nil, err
	case t.missing:
		return x, nil, fmt.Errorf("This change removes %s.", checks.Path)
	case t.specs == nil:
		return x, nil, nil
	case b.prChecks == nil:
		return x, nil, errors.New("Checks are unavailable on this server.")
	case b.cfg.ChecksSettings().Paused:
		return x, nil, errors.New("Checks are paused in Settings, so this could not be checked.")
	case b.prChecks.LowDisk():
		return x, nil, errors.New("The server has too little free disk space, so this could not be checked.")
	}
	cr := b.sessionRunOf(ctx, threadID, e, r.SessionRepo)
	cr.Base, cr.Ship, cr.Reuse = r.primary, true, true
	t.onto(ctx, r.Cwd, &cr)
	cr, work, err := b.prChecks.Start(b.bgContext(), cr, r.MainCwd, t.specs, t.wants())
	if err != nil {
		log.Printf("error: ship: start checks thread=%s: %v", threadID, err)
		return x, nil, errors.New("The checks could not start.")
	}
	return shipTested{shipRepo: r, head: head, base: t.base}, &sessionRun{run: cr, work: work}, nil
}

func (b *Bot) fetchForShip(ctx context.Context, r shipRepo) {
	g := b.cfg.GrokOriginSettingsForPath(r.MainCwd)
	if err := gitworktree.FetchOriginOpts(ctx, r.MainCwd, gitworktree.FetchOpts{PreferGrokOrigin: g.Prefer, GrokOriginRepo: g.Repo}); err != nil {
		log.Printf("ship: fetch repo=%s: %v", r.Name, err)
	}
}

// shipMoved reports whether there is something new since the checks: on the primary
// branch, or in the session. Hold the repository's ship lock, so no other session ships
// in between.
func (b *Bot) shipMoved(ctx context.Context, tested []shipTested, mainCwd string) bool {
	return slices.ContainsFunc(tested, func(x shipTested) bool {
		if x.MainCwd != mainCwd {
			return false
		}
		b.fetchForShip(ctx, x.shipRepo)
		head, err := gitworktree.HeadSHA(ctx, x.Cwd)
		return err != nil || head != x.head || gitworktree.CommitOf(ctx, x.MainCwd, originRef(x.primary)) != x.base
	})
}

// passShipChecks reports whether the ship may go on. It tells people when not.
func (b *Bot) passShipChecks(ctx context.Context, s *discordgo.Session, present bool, threadID, project string, by Actor, repos []shipRepo) ([]shipTested, bool) {
	tested, err := b.checkBeforeShip(ctx, threadID, project, repos)
	if err == nil {
		return tested, true
	}
	log.Printf("ship: checks thread=%s: %v", threadID, err)
	if errors.Is(err, errShipStopped) {
		if ctx.Err() != nil {
			b.setShipBlocked(threadID, "The checks before the push were stopped.")
		}
		return nil, false // after a restart the run is driven again
	}
	b.blockShip(s, present, threadID, by, err.Error())
	return nil, false
}

// blockShip keeps the work in the session, and tells the person who asked for it.
func (b *Bot) blockShip(s *discordgo.Session, present bool, threadID string, by Actor, reason string) {
	reason = truncateRunes(audit.ScrubPaths(reason), 500)
	e := b.setShipBlocked(threadID, reason)
	b.shipNotice(s, present, threadID, "warn", "**Not shipped.** "+reason+"\nThe work stays in this session. Continue here to fix it, or use Check again or Ship anyway on the session's page.")
	if by.ID == "" || present {
		return // the thread has it
	}
	if err := b.QueueInbox(by.ID, inbox.KindShipBlocked, "Not shipped · "+truncateRunes(strings.TrimSpace(e.Goal), 120), reason, "/sessions/"+threadID, threadID, e.Project); err != nil {
		log.Printf("warn: inbox ship blocked actor=%s: %v", by.ID, err)
	}
}

// setShipBlocked also takes back a done label: the work is on no shared branch yet.
func (b *Bot) setShipBlocked(threadID, reason string) sessionstore.Entry {
	e, _, err := b.sessions.Patch(threadID, func(e *sessionstore.Entry) {
		e.ShipBlocked = reason
		if e.Label == sessionstore.LabelDone || !e.LabelManual {
			e.Label, e.LabelManual = sessionstore.LabelBlocked, false
		}
	})
	if err != nil {
		log.Printf("ship: session patch thread=%s: %v", threadID, err)
	}
	return e
}

// reportShipped gives a commit that went to the primary branch the result of the same
// files, so GitHub hears of it like of a pull request's.
func (b *Bot) reportShipped(ctx context.Context, project, repo, sha, primary string) {
	if b.prChecks == nil || sha == "" {
		return
	}
	tree := gitworktree.TreeHash(ctx, repo, sha)
	list := b.prChecks.Store().List(func(r checks.Run) bool {
		return r.Session != "" && r.Project == project && tree != "" && r.Tree == tree && r.Owner != "" && (r.Status == checks.Passed || r.Status == checks.Failed)
	})
	if len(list) == 0 {
		return
	}
	r := list[0]
	old := r.ID
	r.Session, r.SHA, r.Commit, r.Conflict, r.Branch, r.Base, r.Agent, r.Ship, r.By = "", sha, "", false, primary, "", false, true, ""
	for i := range r.Checks {
		if c := &r.Checks[i]; c.Status != checks.Skipped && c.From == "" {
			c.From = old
		}
	}
	if err := b.prChecks.Record(r); err != nil {
		log.Printf("warn: ship: record the checks of %.7s: %v", sha, err)
	}
}

// ShipAgain ships a session that was held back: after its checks, or without them.
func (b *Bot) ShipAgain(threadID string, anyway bool, by Actor) error {
	e, ok := b.sessions.Get(threadID)
	if !ok {
		return errors.New("no session")
	}
	if !e.IsDirectShip() || e.ShipBlocked == "" {
		return errors.New("this session has nothing that waits to be shipped")
	}
	if b.isThreadBusy(threadID) {
		return errSessionBusy
	}
	if !b.cfg.ResolveCapabilities(e.Project, by.ID).CanShip() {
		return errors.New("you may not ship in this project")
	}
	cwd, ok := b.cfg.ProjectPath(e.Project)
	if !ok {
		return fmt.Errorf("unknown project %q", e.Project)
	}
	prompt := shipAgainPrompt
	if anyway {
		prompt = shipAnywayPrompt
	}
	_, err := b.startWebTask(threadID, e.Project, cwd, prompt, KindShip, by, "", nil, false)
	return err
}

// executeShip is a task without an agent: it ships what the session has.
func (b *Bot) executeShip(ctx context.Context, s *discordgo.Session, present bool, item taskItem, proj projectRef, by Actor) runOutcome {
	threadID := item.threadID
	e, ok := b.sessions.Get(threadID)
	if !ok || !e.IsDirectShip() || e.ShipBlocked == "" || !b.cfg.ResolveCapabilities(proj.Name, by.ID).CanShip() {
		return outcomeError // it changed while this waited
	}
	anyway := item.parsed.Prompt == shipAnywayPrompt
	if anyway {
		b.shipNotice(s, present, threadID, "info", by.String()+" ships this without passing checks. The reason it was held back: "+e.ShipBlocked)
	}
	b.publishRunActivity(threadID, "Shipping", "")
	shipped := false
	if b.startsInFolder(proj) || len(e.Repos) > 0 {
		if shipped = b.shipSessionRepos(ctx, s, present, threadID, proj.Name, by, grokrun.Result{}, anyway); shipped {
			b.removeShippedRepos(threadID, proj, e.Cwd, e.WorktreeBranch)
		}
	} else if shipped = b.shipDirectAfterTask(ctx, s, present, threadID, proj, e.Cwd, e.WorktreeBranch, by, grokrun.Result{}, anyway); shipped {
		b.maybeRemoveDirectWorktree(threadID, proj, e.Cwd, e.WorktreeBranch)
	}
	switch {
	case shipped:
		return outcomeOK
	case ctx.Err() != nil:
		return outcomeCancelled
	default:
		return outcomeError
	}
}
