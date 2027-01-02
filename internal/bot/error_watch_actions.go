package bot

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log"
	"strconv"
	"strings"
	"time"

	"github.com/acoshift/grokwork/internal/audit"
	"github.com/acoshift/grokwork/internal/config"
	"github.com/acoshift/grokwork/internal/deploy"
	"github.com/acoshift/grokwork/internal/errwatch"
	"github.com/acoshift/grokwork/internal/ghpr"
	"github.com/acoshift/grokwork/internal/gitworktree"
)

// Deploys that GitHub Actions does, for the error watch. The workflow runs are read, and
// not GitHub's list of deployments: that one has only the jobs that name an environment,
// and a later deploy changes the state of the one before.

const (
	actionsDeployCall  = 20 * time.Second
	actionsDeployCheck = time.Minute
	// ActionsDeployRuns is how many good runs of a workflow are read. An older one that
	// runs again is not seen.
	ActionsDeployRuns = 50
)

// errorWatchDeployWait is how long new errors wait for GitHub before they are
// investigated. Tests change it.
var errorWatchDeployWait = 10 * time.Second

// CheckActionsDeploys reads the workflows of a project now, for a setting that was just
// saved. It does nothing while the watch is off.
func (b *Bot) CheckActionsDeploys(ctx context.Context, project string) {
	if w := b.cfg.ProjectErrorWatch(project); w.Enabled && b.errorWatch != nil && b.errorSource != nil {
		b.checkActionsDeploys(ctx, project, w, time.Now())
	}
}

// checkActionsDeploys reads the workflows that deploy, and records the runs that ended
// well since the last time. Only one check of a project runs at a time.
func (b *Bot) checkActionsDeploys(ctx context.Context, project string, w config.ProjectErrorWatchConfig, now time.Time) {
	known := b.errorWatch.Get(project).Workflows
	if len(w.ActionsDeploys) == 0 && len(known) == 0 {
		return
	}
	if _, busy := b.actionsChecks.LoadOrStore(project, true); busy {
		return
	}
	defer b.actionsChecks.Delete(project)
	cctx, cancel := context.WithTimeout(ctx, actionsDeployCheck)
	defer cancel()

	type answer struct {
		runs []ghpr.RunInfo
		err  error
	}
	answers := map[string]answer{} // a workflow with several environments is read once
	next := map[string]*errwatch.Workflow{}
	var news []errwatch.Deploy
	for _, d := range w.ActionsDeploys {
		file := strings.ToLower(d.Repo) + "/" + d.Workflow
		got, ok := answers[file]
		if !ok {
			got.runs, got.err = b.goodRuns(cctx, project, d)
			answers[file] = got
		}
		runs, err := got.runs, got.err
		if err == nil {
			runs, err = b.runsOf(cctx, project, d, runs)
		}
		if ctx.Err() != nil {
			return
		}
		state := cmp.Or(known[d.Key()], &errwatch.Workflow{})
		next[d.Key()] = state
		// Turning the watch on again is a new start, like other branches or another title.
		target := fmt.Sprintf("%s %q %q", w.Since.Format(time.RFC3339), d.Branches, d.Title)
		if err != nil {
			why := truncateRunes(audit.ScrubPaths(err.Error()), 200)
			if why != state.Error {
				log.Printf("warn: error watch project=%s workflow=%s: %s", project, file, why)
			}
			state.Fail(target, why)
			continue
		}
		for _, r := range state.News(target, runs, now) {
			news = append(news, b.actionsDeploy(cctx, project, d, state, r))
		}
	}
	if err := b.errorWatch.Update(project, func(p *errwatch.Project) error {
		p.Workflows = next
		p.AddDeploy(news...)
		return nil
	}); err != nil {
		log.Printf("warn: error watch project=%s: %v", project, err)
		return
	}
	for _, d := range news {
		log.Printf("error watch: project=%s deploy of %s to %s by GitHub Actions run %s", project, d.Repo, d.Env, d.RunID)
	}
}

// goodRuns lists the newest runs of a workflow that ended well.
func (b *Bot) goodRuns(ctx context.Context, project string, d config.ActionsDeploy) ([]ghpr.RunInfo, error) {
	owner, repo, _ := strings.Cut(d.Repo, "/")
	at, err := b.agentGitHubRepo(ctx, project, owner, repo)
	if err != nil {
		return nil, err
	}
	cctx, cancel := context.WithTimeout(ctx, actionsDeployCall)
	defer cancel()
	runs, err := ghpr.ListRunsWith(cctx, ghpr.WithRepo(b.ghRun(), at.Owner, at.Repo), at.Dir,
		ghpr.RunListOpts{Workflow: d.Workflow, Status: "success", Limit: ActionsDeployRuns})
	if cctx.Err() != nil {
		return nil, errors.New("GitHub did not answer in time")
	}
	if err != nil {
		// Only what GitHub said, without the command and the address.
		why := err.Error()
		if _, said, ok := strings.Cut(why, "--repo "+at.Owner+"/"+at.Repo+": "); ok {
			why = said
		}
		why, _, _ = strings.Cut(strings.TrimSpace(why), "\n")
		why, _, _ = strings.Cut(why, " (https://")
		return nil, errors.New(why)
	}
	return runs, nil
}

// runsOf keeps the runs that deploy to the environment of d. A run of a pull request
// never does: a fork can give its branch any name.
func (b *Bot) runsOf(ctx context.Context, project string, d config.ActionsDeploy, runs []ghpr.RunInfo) ([]ghpr.RunInfo, error) {
	branches := d.Branches
	if len(branches) == 0 {
		owner, repo, _ := strings.Cut(d.Repo, "/")
		root, _ := b.cfg.ProjectPath(project)
		dir, err := gitworktree.ResolveLocalRepo(ctx, root, owner, repo)
		if err == nil {
			branches = make([]string, 1)
			branches[0], _, err = gitworktree.ResolvePrimaryBranch(ctx, dir, b.cfg.ProjectPrimaryBranch(project))
		}
		if err != nil {
			return nil, errors.New("the main branch is not known here, so name the branch")
		}
	}
	var out []ghpr.RunInfo
	for _, r := range runs {
		if r.ID > 0 && r.Status == "completed" && r.Conclusion == "success" && len(r.HeadSHA) >= 7 && !r.StartedAt.IsZero() && !r.UpdatedAt.IsZero() &&
			!strings.HasPrefix(r.Event, "pull_request") && deploy.RefAllowed(r.Branch, branches) &&
			strings.Contains(strings.ToLower(r.Title), strings.ToLower(d.Title)) {
			out = append(out, r)
		}
	}
	return out, nil
}

// actionsDeploy is a new good run as a deploy, which follows the last one in state.
func (b *Bot) actionsDeploy(ctx context.Context, project string, d config.ActionsDeploy, state *errwatch.Workflow, r ghpr.RunInfo) errwatch.Deploy {
	owner, repo, _ := strings.Cut(d.Repo, "/")
	out := errwatch.Deploy{
		RunID: strconv.FormatInt(r.ID, 10), Repo: d.Repo, Workflow: d.Workflow, Service: repo, Env: d.Env, ShortSHA: r.HeadSHA[:7],
		StartedAt: r.StartedAt.UTC(), EndedAt: r.UpdatedAt.UTC(),
	}
	// A run can wait for days until somebody approves it.
	if at := out.EndedAt.Add(-errwatch.DeployWindow); out.StartedAt.Before(at) {
		out.StartedAt = at
	}
	if out.EndedAt.Before(state.DeployedAt) {
		return out // listed late, and another commit is live since
	}
	if state.SHA != "" && state.SHA != r.HeadSHA {
		cctx, cancel := context.WithTimeout(ctx, actionsDeployCall)
		defer cancel()
		prs, err := b.errorSource.PRsBetween(cctx, project, owner, repo, state.SHA, r.HeadSHA)
		if err != nil {
			log.Printf("warn: error watch project=%s run=%d: pull requests: %v", project, r.ID, err)
		}
		out.PRs = prs
	}
	state.SHA, state.DeployedAt = r.HeadSHA, out.EndedAt
	return out
}
