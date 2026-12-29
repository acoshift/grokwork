package bot

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/acoshift/grokwork/internal/agentapi"
	"github.com/acoshift/grokwork/internal/agentauth"
	"github.com/acoshift/grokwork/internal/checks"
	"github.com/acoshift/grokwork/internal/gitworktree"
	"github.com/acoshift/grokwork/internal/sessionstore"
)

// The agent of a session runs its checks before it pushes (checks_run and checks_get).
// It is the same engine and file as for a pull request, so the pull request takes over
// what passed when the pushed files are the same (checks.Run.Reuse).

const (
	// agentChecksMax is how often an agent may run the checks in one turn.
	agentChecksMax = 3
	// agentChecksStop is how long a new try waits for the last one to stop.
	agentChecksStop = 20 * time.Second
	agentChecksPoll = time.Second
	// agentChecksLog is how much of the logs one answer has, in characters.
	agentChecksLog = 12_000
)

// agentChecksRules go into the prompt of a run that has the tools.
var agentChecksRules = []string{
	"This project has its own checks. When your code change is complete and reviewed, and before you push (or before you finish, when the host ships for you), call checks_run. It checks a clean copy of your files as they are now, also what is not committed, merged with the latest base branch that this machine knows. Skip it when you changed nothing.",
	"Then call checks_get with waitSeconds until done is true. That can take many minutes, and waiting is fine. Do not run the same commands yourself.",
	"Fix what your change broke, and call checks_run again: at most 3 times in one turn. When one fails while others still run, you may fix it and call checks_run at once.",
	"When all pass, commit and push exactly those files. The pull request then takes over the results.",
	"When some still fail, fail for a reason that is not in your change, or cannot run, go on with your work as told above. Say in the pull request and in your final reply which ones, and why. Never say that a check passed when it did not. When the host ships for you, it pushes nothing while a check fails.",
}

// agentChecks is what the agent of a session did in this turn.
type agentChecks struct {
	cred  string // the turn's token
	tries int
	runs  []sessionRun
	ended chan struct{}
	// shown are the failed checks whose log the agent has seen.
	shown map[string]bool
}

func (a *agentChecks) running() bool {
	if a == nil || a.ended == nil {
		return false
	}
	select {
	case <-a.ended:
		return false
	default:
		return true
	}
}

// agentCanCheck reports whether a run gets the tools: it ships, and a repository of the
// project has a checks file.
func (b *Bot) agentCanCheck(ctx context.Context, threadID, project string, pol RunPolicy) bool {
	if b.prChecks == nil || !pol.AllowPR && !pol.AllowDirectShip {
		return false
	}
	e, ok := b.sessions.Get(threadID)
	if !ok || noChecksFor(e) || e.SessionKind == sessionstore.SessionKindPRReview {
		return false
	}
	if b.CanVerify(e) {
		return true
	}
	// One that the agent opens during the run.
	ctx, cancel := context.WithTimeout(ctx, prChecksGitTimeout)
	defer cancel()
	return slices.ContainsFunc(b.projectRepoDirs(project), func(dir string) bool {
		specs, err := checks.Load(ctx, dir, gitworktree.PrimaryStartRef(ctx, dir, b.cfg.ProjectPrimaryBranch(project)))
		return len(specs) > 0 || err != nil
	})
}

func (b *Bot) runChecksForAgent(ctx context.Context, cred agentauth.Cred, waitSeconds int) (agentapi.ChecksState, error) {
	deadline := time.Now().Add(agentapi.WaitFor(waitSeconds))
	a, err := b.startAgentChecks(cred)
	if err != nil {
		return agentapi.ChecksState{}, err
	}
	return b.waitAgentChecks(ctx, cred.Project, a, deadline)
}

func (b *Bot) getChecksForAgent(ctx context.Context, cred agentauth.Cred, waitSeconds int) (agentapi.ChecksState, error) {
	deadline := time.Now().Add(agentapi.WaitFor(waitSeconds))
	b.agentChecksMu.Lock()
	a := b.agentChecks[cred.ThreadID]
	b.agentChecksMu.Unlock()
	if a == nil || a.cred != cred.ID || a.ended == nil {
		return agentapi.ChecksState{}, errors.New("no checks ran in this turn: call checks_run first")
	}
	return b.waitAgentChecks(ctx, cred.Project, a, deadline)
}

// startAgentChecks begins a try. One that still runs is stopped, because the agent has
// changed its files since.
func (b *Bot) startAgentChecks(cred agentauth.Cred) (*agentChecks, error) {
	threadID := cred.ThreadID
	e, ok := b.sessions.Get(threadID)
	if !ok {
		return nil, errors.New("no session")
	}
	if b.stopping.Load() {
		return nil, ErrShuttingDown
	}
	b.agentChecksMu.Lock()
	last := b.agentChecks[threadID]
	b.agentChecksMu.Unlock()
	a := &agentChecks{cred: cred.ID, shown: map[string]bool{}}
	if last != nil && last.cred == cred.ID {
		a.tries = last.tries
	}
	if a.tries >= agentChecksMax {
		return nil, fmt.Errorf("the checks ran %d times in this turn, and that is the limit. Finish your work now, and say which checks still fail and why", agentChecksMax)
	}
	if last.running() {
		b.cancelRuns(last.runs)
		select {
		case <-last.ended:
		case <-time.After(agentChecksStop):
			return nil, errors.New("the last checks are still stopping: try again in a minute")
		}
	}
	if _, busy := b.verifying.LoadOrStore(threadID, ""); busy {
		return nil, errors.New("somebody else runs the checks of this session now: try again in a minute")
	}
	v, err := b.prepareVerify(threadID, e, "", "", true)
	if err != nil {
		b.verifying.Delete(threadID)
		return nil, err
	}
	b.verifying.Store(threadID, v.runID)
	a.tries, a.runs, a.ended = a.tries+1, v.runs, make(chan struct{})
	b.agentChecksMu.Lock()
	b.agentChecks[threadID] = a
	b.agentChecksMu.Unlock()
	b.drainWG.Go(func() {
		defer close(a.ended)
		defer b.verifying.Delete(threadID)
		results := v.run()
		// One that was stopped is no result.
		if b.bgContext().Err() == nil && !slices.ContainsFunc(b.currentRuns(v.runs), func(r checks.Run) bool { return r.Status == checks.Cancelled }) {
			b.storeLastVerify(threadID, results, v.runID, "")
		}
	})
	return a, nil
}

// endAgentChecks forgets a turn that is over, and stops what the agent did not wait for.
func (b *Bot) endAgentChecks(threadID string) {
	b.agentChecksMu.Lock()
	a := b.agentChecks[threadID]
	delete(b.agentChecks, threadID)
	b.agentChecksMu.Unlock()
	if a.running() {
		b.cancelRuns(a.runs)
	}
}

func (b *Bot) cancelRuns(runs []sessionRun) {
	for _, s := range runs {
		_ = b.prChecks.Cancel(s.run.ID) // it may have ended already
	}
}

// dropRuns ends runs whose work never began, or they would be queued for ever.
func (b *Bot) dropRuns(runs []sessionRun) {
	b.cancelRuns(runs)
	for _, s := range runs {
		s.work()
	}
}

// currentRuns reads the runs again. One that is gone keeps its last state.
func (b *Bot) currentRuns(runs []sessionRun) []checks.Run {
	out := make([]checks.Run, len(runs))
	for i, s := range runs {
		out[i] = s.run
		if r, err := b.prChecks.Store().Get(s.run.ID); err == nil {
			out[i] = r
		}
	}
	return out
}

// waitAgentChecks returns when all is over, a check failed that the agent does not know
// of, or the time is up.
func (b *Bot) waitAgentChecks(ctx context.Context, project string, a *agentChecks, deadline time.Time) (agentapi.ChecksState, error) {
	for {
		done := !a.running() // before the runs are read, or their end could be missed
		st, news := b.agentChecksState(project, a, done)
		left := time.Until(deadline)
		if done || news || st.Note != "" || left <= 0 {
			return st, nil
		}
		select {
		case <-ctx.Done():
			return agentapi.ChecksState{}, ctx.Err()
		case <-a.ended:
		case <-time.After(min(left, agentChecksPoll)):
		}
	}
}

func (b *Bot) agentChecksState(project string, a *agentChecks, done bool) (st agentapi.ChecksState, news bool) {
	st = agentapi.ChecksState{Done: done, Passed: done, TriesLeft: agentChecksMax - a.tries, Checks: []agentapi.CheckResult{}}
	var with []string
	type failure struct {
		i int
		r checks.Run
		c checks.Check
	}
	var logs []failure
	started := false
	for i, r := range b.currentRuns(a.runs) {
		if r.Status != checks.Passed {
			st.Passed = false
		}
		if r.Commit != "" {
			with = append(with, fmt.Sprintf("origin/%s at %.7s", r.Base, r.BaseSHA))
		}
		if done && r.Status != checks.Passed && r.Status != checks.Failed {
			st.Note = "Somebody stopped the checks, or a restart did. That is no result."
		}
		for _, c := range r.Checks {
			x := agentapi.CheckResult{Name: a.runs[i].checkName(c), Status: string(c.Status), ExitCode: c.ExitCode, Error: c.Error}
			switch {
			case c.Status == checks.Skipped:
				x.Status = "not needed"
			case !c.StartedAt.IsZero() && c.EndedAt.IsZero():
				x.Seconds = int(time.Since(c.StartedAt).Seconds())
			case !c.StartedAt.IsZero():
				x.Seconds = int(c.EndedAt.Sub(c.StartedAt).Seconds())
			}
			started = started || !c.StartedAt.IsZero()
			st.Checks = append(st.Checks, x)
			if c.Status == checks.Failed && (done || b.firstLook(a, x.Name)) {
				news = true
				logs = append(logs, failure{len(st.Checks) - 1, r, c})
			}
		}
	}
	if len(with) > 0 {
		st.MergedWith = strings.Join(with, ", ") + " has changes that your branch does not have. Your files were checked merged with them: merge it into your branch if a failure is about code that you do not have."
	}
	for _, f := range logs {
		x := &st.Checks[f.i]
		raw, clipped, err := b.prChecks.Store().ReadLog(f.r.ID, f.c.Name, 64<<10)
		if err != nil {
			continue
		}
		text := strings.TrimSpace(b.prChecks.CleanLog(f.r, f.c, strings.ToValidUTF8(string(raw), "")))
		x.Log, x.LogClipped = agentapi.TailRunes(text, agentChecksLog/len(logs))
		x.LogClipped = x.LogClipped || clipped
	}
	if !done && !started {
		if s := b.cfg.ChecksSettings(); s.Paused {
			st.Note = "Checks are paused on this server, so none starts. Do not wait for them."
		} else if b.prChecks.LowDisk() {
			st.Note = "The server has too little free disk space, so no check starts. Do not wait for them."
		}
	}
	return st, news
}

// firstLook reports whether the agent has not heard of a failed check yet.
func (b *Bot) firstLook(a *agentChecks, name string) bool {
	b.agentChecksMu.Lock()
	defer b.agentChecksMu.Unlock()
	if a.shown[name] {
		return false
	}
	a.shown[name] = true
	return true
}
