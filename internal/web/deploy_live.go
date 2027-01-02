package web

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/acoshift/grokwork/internal/audit"
	"github.com/acoshift/grokwork/internal/bot"
	"github.com/acoshift/grokwork/internal/checks"
	"github.com/acoshift/grokwork/internal/deploy"
	"github.com/acoshift/grokwork/internal/ghpr"
	"github.com/acoshift/grokwork/internal/gitworktree"
	"github.com/acoshift/grokwork/internal/redact"
	"github.com/acoshift/grokwork/internal/usermcp"
)

const (
	deployPreviewCommits = 50
	deployAskLogBytes    = 6 << 10
)

// deployLanes is what the run store knows about the lanes of one project.
type deployLanes struct {
	s     *Server
	lanes map[string]deploy.LaneState
	// clipped: older runs were not read, so a lane without a live commit here may
	// have one.
	clipped bool
}

func (s *Server) deployLanesOf(project string) (deployLanes, error) {
	out := deployLanes{s: s, lanes: map[string]deploy.LaneState{}}
	if s.deploys == nil {
		return out, nil
	}
	states, clipped, err := s.deploys.Store().LaneStates(s.deployScanLimit)
	if err != nil {
		return out, err
	}
	out.clipped = clipped
	for _, st := range states {
		if st.Project == project {
			out.lanes[st.Lane] = st
		}
	}
	return out, nil
}

// add puts what is live on a lane on row, and what was last tried there.
func (d deployLanes) add(row map[string]any, lane string) {
	st, ok := d.lanes[lane]
	if ok && st.HasCurrent {
		row["live"] = d.s.deployLiveJSON(st.Current)
	} else if d.clipped {
		row["liveUnknown"] = true
	}
	if ok {
		row["latest"] = d.s.deployProgressJSON(st.Latest)
	}
}

func (s *Server) deployLiveJSON(run deploy.Run) map[string]any {
	s.fillDeployActorName(&run)
	return map[string]any{
		"runId": run.ID, "sha": run.SHA, "shortSha": cmp.Or(strings.TrimSpace(run.ShortSHA), shortSHA(run.SHA)),
		"subject": run.Subject, "ref": run.Ref, "endedAt": run.EndedAt, "actorName": run.ActorName,
	}
}

// deployProgressJSON is how far a run is, for a row that has no room for its steps.
func (s *Server) deployProgressJSON(run deploy.Run) map[string]any {
	s.fillDeployActorName(&run)
	out := map[string]any{
		"runId": run.ID, "project": run.Project, "service": run.Service, "env": run.Env, "status": run.Status,
		"shortSha":  cmp.Or(strings.TrimSpace(run.ShortSHA), shortSHA(run.SHA)),
		"actorName": run.ActorName, "queuedAt": run.QueuedAt, "startedAt": run.StartedAt, "endedAt": run.EndedAt,
		"stepCount": len(run.Steps),
	}
	if i := run.CurrentStep; i >= 0 && i < len(run.Steps) && run.StartedAt != "" {
		out["step"], out["stepName"] = i+1, run.Steps[i].Name
	}
	return out
}

// userAPIDeployPreview says what a deploy of ref would bring to each service of an
// environment: what is live there, and the commits that are not.
func (s *Server) userAPIDeployPreview(w http.ResponseWriter, r *http.Request, p userMCPPrincipal) {
	out, err := s.deployPreview(r.Context(), p, r.PathValue("project"), r.URL.Query().Get)
	s.writeUserAPIResult(w, err, out)
}

func (s *Server) deployPreview(ctx context.Context, p userMCPPrincipal, project string, arg func(string) string) (map[string]any, error) {
	project, err := s.userMCPOpsProject(p, project)
	if err != nil {
		return nil, err
	}
	env := strings.TrimSpace(arg("env"))
	if env == "" {
		return nil, errors.New("env is required")
	}
	dir, slug, err := s.userMCPDeployRepo(p, project, arg("owner"), arg("repo"))
	if err != nil {
		return nil, errors.New(audit.ScrubPaths(err.Error()))
	}
	s.fetchDeployRepo(ctx, project, dir)
	ref := cmp.Or(strings.TrimSpace(arg("ref")), gitworktree.PrimaryStartRef(ctx, dir, s.cfg.ProjectPrimaryBranch(project)))
	head, err := ghpr.ListCommitsWith(ctx, s.ghRun(), dir, ghpr.CommitListOpts{Ref: ref, Limit: 1})
	if err != nil || len(head) == 0 {
		return nil, fmt.Errorf("there is no commit for %q here", ref)
	}
	sha := head[0].SHA
	m, err := deploy.LoadAt(ctx, deploy.Runner(s.ghRun()), dir, sha, s.cfg.ProjectDeployManifestPath(project))
	if err != nil {
		return nil, errors.New(audit.ScrubPaths(err.Error()))
	}
	lanes, err := s.deployLanesOf(project)
	if err != nil {
		return nil, err
	}

	type change struct {
		ghpr.CommitSummary
		services []string
	}
	changes := map[string]*change{}
	compared := map[string]ghpr.CommitRange{}
	clipped := false
	services := []map[string]any{}
	for _, name := range m.ServiceNames() {
		row := map[string]any{"service": name}
		if _, err := m.Resolve(name, env); err != nil {
			row["deployable"], row["reason"] = false, err.Error()
			services = append(services, row)
			continue
		}
		row["deployable"] = true
		lane := deploy.LaneKey(project, slug, name, env)
		lanes.add(row, lane)
		services = append(services, row)
		st, ok := lanes.lanes[lane]
		if !ok || !st.HasCurrent {
			continue
		}
		live := st.Current.SHA
		got, done := compared[live]
		if !done {
			// A commit that is not in this clone any more leaves the numbers out.
			if got, err = ghpr.CompareCommits(ctx, s.ghRun(), dir, live, sha, deployPreviewCommits); err != nil {
				continue
			}
			compared[live] = got
		}
		row["ahead"], row["behind"] = got.Ahead, got.Behind
		clipped = clipped || got.Ahead > len(got.Commits)
		for _, c := range got.Commits {
			if changes[c.SHA] == nil {
				changes[c.SHA] = &change{CommitSummary: c}
			}
			changes[c.SHA].services = append(changes[c.SHA].services, name)
		}
	}
	sorted := slices.SortedFunc(maps.Values(changes), func(a, b *change) int {
		return cmp.Or(b.AuthorDate.Compare(a.AuthorDate), strings.Compare(a.SHA, b.SHA))
	})
	commits := make([]map[string]any, 0, len(sorted))
	for _, c := range sorted {
		row := userMCPCommitJSON(c.CommitSummary)
		row["services"] = c.services
		commits = append(commits, row)
	}
	return map[string]any{
		"project": project, "env": env, "ref": ref, "sha": sha, "shortSha": shortSHA(sha), "subject": head[0].Subject,
		"services": services, "commits": commits, "clipped": clipped,
		"canDeploy": s.userMCPCanDeploy(p, project, env),
	}, nil
}

// userAPIDeployAsk starts an investigation of a deploy that failed. It is an ordinary
// session, started by the same tool as any other, so the same checks apply.
func (s *Server) userAPIDeployAsk(w http.ResponseWriter, r *http.Request, p userMCPPrincipal) {
	args, ok := s.userAPIBody(w, r)
	if !ok {
		return
	}
	run, err := s.userMCPLoadDeployRun(p, r.PathValue("project"), r.PathValue("runId"))
	if err == nil && !run.Status.Terminal() {
		err = errors.New("this deploy has not ended yet")
	}
	if err == nil && run.Status == deploy.StatusSucceeded {
		err = errors.New("this deploy did not fail")
	}
	if err != nil {
		s.writeUserAPIResult(w, err, nil)
		return
	}
	s.userAPICall(w, r, p, usermcp.ToolSessionStart, map[string]any{
		"project": run.Project, "mode": "investigate", "model": argString(args, "model"),
		"title":  fmt.Sprintf("Why the deploy of %s to %s failed", run.Service, run.Env),
		"prompt": s.deployAskPrompt(run, argString(args, "prompt")),
	})
}

func (s *Server) deployAskPrompt(run deploy.Run, question string) string {
	var sb strings.Builder
	fmt.Fprintf(&sb, "The deploy of %s to %s did not work (%s). Find out why, and say what has to change. Do not deploy anything.\n\n", run.Service, run.Env, run.Status)
	// The log page shows what the steps printed. A prompt goes to a model and may be
	// seen in Discord, so the values of the environment and local paths stay out.
	clean := func(text string) string { return audit.ScrubPaths(s.deployEnvValues(run).String(text)) }
	fmt.Fprintf(&sb, "Commit: %s\n", run.SHA)
	if run.Repo != "" {
		fmt.Fprintf(&sb, "Repository: %s\n", run.Repo)
	}
	if run.Error != "" {
		fmt.Fprintf(&sb, "Error: %s\n", clean(run.Error))
	}
	fmt.Fprintf(&sb, "Page: %s/projects/%s/deploys/%s\n", strings.TrimRight(s.cfg.WebPublicBaseURLValue(), "/"), url.PathEscape(run.Project), run.ID)
	if q := strings.TrimSpace(question); q != "" {
		fmt.Fprintf(&sb, "\n%s\n", q)
	}
	i := slices.IndexFunc(run.Steps, func(st deploy.StepRecord) bool { return st.Status == deploy.StatusFailed })
	if i < 0 {
		return sb.String()
	}
	fmt.Fprintf(&sb, "\nIt failed at step %d of %d, %q, with exit code %d.\n", i+1, len(run.Steps), run.Steps[i].Name, run.Steps[i].ExitCode)
	tail, _, err := s.deploys.Store().ReadStepLogTail(run.ID, i, run.Steps[i].Name, deploy.LiveLogTailBytes)
	if err != nil || len(tail) == 0 {
		return sb.String()
	}
	text := clean(string(tail))
	if n := len(text) - deployAskLogBytes; n > 0 {
		text = strings.ToValidUTF8(text[n:], "")
	}
	writeLogTail(&sb, text)
	return sb.String()
}

func (s *Server) deployEnvValues(run deploy.Run) *redact.Set {
	env, ok := s.cfg.ProjectDeployEnv(run.Project, run.Env)
	if !ok {
		return redact.New()
	}
	return redact.New(slices.Collect(maps.Values(env.Env))...)
}

// userAPIRunning is everything that runs now in the projects that p may see.
func (s *Server) userAPIRunning(w http.ResponseWriter, _ *http.Request, p userMCPPrincipal) {
	visible := s.cfg.ProjectsVisibleTo(p.ActorID, p.Role)
	runs, checkRuns, deploys := []map[string]any{}, []map[string]any{}, []map[string]any{}
	if s.bot != nil {
		snap := s.dropPrivateRuns(s.bot.StatusSnapshot(), p.ActorID)
		snap.ActiveRuns = slices.DeleteFunc(snap.ActiveRuns, func(r bot.ActiveRun) bool { return !slices.Contains(visible, r.Project) })
		runs = s.describedRunsJSON(snap.ActiveRuns, s.prFactsFor(p, ""))
		if e := s.bot.PRChecks(); e != nil {
			for _, r := range e.Store().List(func(r checks.Run) bool { return !r.Status.Ended() && slices.Contains(visible, r.Project) }) {
				checkRuns = append(checkRuns, s.checksRunJSON(r))
			}
		}
	}
	if s.deploys != nil {
		states, _, err := s.deploys.Store().LaneStates(s.deployScanLimit)
		if err != nil {
			s.writeUserAPIResult(w, errors.New("could not read the deploys"), nil)
			return
		}
		for _, st := range states {
			if !slices.Contains(visible, st.Project) {
				continue
			}
			for _, run := range st.Active {
				deploys = append(deploys, s.deployProgressJSON(run))
			}
		}
	}
	writeUserAPIJSON(w, http.StatusOK, map[string]any{
		"runs": runs, "checks": checkRuns, "deploys": deploys, "at": time.Now().UTC().Format(time.RFC3339),
	})
}
