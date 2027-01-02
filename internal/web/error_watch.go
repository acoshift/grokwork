package web

import (
	"context"
	"errors"
	"log"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/acoshift/grokwork/internal/deploy"
	"github.com/acoshift/grokwork/internal/errsrc"
	"github.com/acoshift/grokwork/internal/errsrc/deploys"
	"github.com/acoshift/grokwork/internal/errwatch"
	"github.com/acoshift/grokwork/internal/ghpr"
	"github.com/acoshift/grokwork/internal/gitworktree"
	"github.com/acoshift/grokwork/internal/sessionstore"
)

// startErrorWatch gives the bot's error watch its sources, and the deploys to put new
// errors next to.
func (s *Server) startErrorWatch() {
	if s.bot == nil {
		return
	}
	s.bot.SetErrorSource(watchedSource{s})
	if s.deploys != nil {
		s.deploys.SetOnFinished(s.deployFinished)
	}
	if !testing.Testing() {
		s.bot.StartErrorWatch()
	}
}

type watchedSource struct{ s *Server }

func (w watchedSource) WatchedErrors(ctx context.Context, project, provider string, q errsrc.ListQuery) (errsrc.ListResult, error) {
	location, name := "", ""
	if cfg := w.s.cfg.ProjectDeploysErrors(project); cfg != nil {
		location, name = cfg.Location, cfg.Deployment
	}
	return w.s.listErrors(ctx, project, provider, q, location, name)
}

func (w watchedSource) WatchedError(ctx context.Context, project string, g errsrc.Group) (errsrc.GroupDetail, error) {
	return w.s.userMCPFetchError(ctx, project, g.Provider, g.ID, g.Location, g.Resource, "")
}

// listErrors reads one page of a project's error source. location and name are for
// deploys.app only.
func (s *Server) listErrors(ctx context.Context, project, src string, q errsrc.ListQuery, location, name string) (errsrc.ListResult, error) {
	switch src {
	case errsrc.ProviderDeploys:
		if !s.cfg.ProjectDeploysErrorsCanResolve(project) {
			return errsrc.ListResult{}, errors.New("deploys.app is enabled but no API token or Basic auth")
		}
		cfg := s.cfg.ProjectDeploysErrors(project)
		if cfg == nil || strings.TrimSpace(cfg.Project) == "" {
			return errsrc.ListResult{}, errors.New("deploys.app is enabled but no deploys.app project is configured")
		}
		return s.deploysClient(project).List(ctx, deploys.ListReq{
			Project: cfg.Project, Location: location, Name: name, Status: q.Status, Sort: q.Sort, Limit: q.Limit, Cursor: q.Cursor,
		})
	case errsrc.ProviderSentry:
		if !s.cfg.ProjectSentryCanResolve(project) {
			return errsrc.ListResult{}, errors.New("Sentry is enabled but no auth token")
		}
		cfg := s.cfg.ProjectSentry(project)
		if cfg == nil || cfg.Org == "" || cfg.Project == "" {
			return errsrc.ListResult{}, errors.New("Sentry is enabled but org/project is not configured")
		}
		return s.sentryClient(project).List(ctx, q)
	case errsrc.ProviderGCP:
		if !s.cfg.ProjectGCPErrorsCanResolve(project) {
			return errsrc.ListResult{}, errors.New("GCP Error Reporting is enabled but no project id is configured")
		}
		return s.gcpClient(project).List(ctx, q)
	default:
		return errsrc.ListResult{}, errors.New("this error source is enabled but not yet available on this host")
	}
}

func (s *Server) deployFinished(run deploy.Run) {
	s.tellDeployAsker(run)
	s.noteDeploy(run)
}

// noteDeploy tells the error watch about a deploy that ended well, and which pull
// requests are new in it. The people and agents who follow those hear of it too.
func (s *Server) noteDeploy(run deploy.Run) {
	watch := s.cfg.ProjectErrorWatch(run.Project).Enabled
	if run.Status != deploy.StatusSucceeded || !watch && !s.bot.FollowsPRs(run.Project) {
		return
	}
	d := errwatch.Deploy{RunID: run.ID, Service: run.Service, Env: run.Env, ShortSHA: run.ShortSHA}
	d.StartedAt, _ = time.Parse(time.RFC3339, run.StartedAt)
	d.EndedAt, _ = time.Parse(time.RFC3339, run.EndedAt)
	if d.StartedAt.IsZero() || d.EndedAt.IsZero() {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	prs, err := s.deployedPRs(ctx, run)
	if err != nil {
		log.Printf("warn: deploy=%s: pull requests: %v", run.ID, err)
	}
	d.PRs = prs
	if watch {
		s.bot.NoteDeploy(run.Project, d)
	}
	live := make([]sessionstore.TrackedPR, len(prs))
	for i, pr := range prs {
		live[i] = sessionstore.TrackedPR{Owner: pr.Owner, Repo: pr.Repo, Number: pr.Number}
	}
	s.bot.TellDeployed(run.Project, run.Env, live)
}

const maxDeployedPRs = 20

// deployedPRs are the pull requests between the last good deploy of the same service
// and environment, and run.
func (s *Server) deployedPRs(ctx context.Context, run deploy.Run) ([]errwatch.PR, error) {
	lane, err := s.deploys.Store().ListForLane(run.Lane(), 0)
	if err != nil {
		return nil, err
	}
	i := slices.IndexFunc(lane, func(r deploy.Run) bool {
		return r.ID != run.ID && r.Status == deploy.StatusSucceeded && r.EndedAt <= run.EndedAt
	})
	if i < 0 || lane[i].SHA == run.SHA {
		return nil, nil
	}
	root, err := s.projectPath(run.Project)
	if err != nil {
		return nil, err
	}
	owner, repo, _ := strings.Cut(run.Repo, "/")
	dir, err := gitworktree.ResolveLocalRepo(ctx, root, owner, repo)
	if err != nil {
		return nil, err
	}
	if repo == "" {
		slug, _ := gitworktree.OriginSlug(ctx, dir)
		owner, repo, _ = strings.Cut(slug, "/")
	}
	if owner == "" || repo == "" {
		return nil, nil // not on GitHub
	}
	subjects, err := ghpr.SubjectsBetween(ctx, s.ghRun(), dir, lane[i].SHA, run.SHA)
	if err != nil {
		return nil, err
	}
	var prs []errwatch.PR
	for _, subject := range subjects {
		n := prInSubject(subject)
		pr := errwatch.PR{Owner: owner, Repo: repo, Number: n}
		if n > 0 && !slices.Contains(prs, pr) && len(prs) < maxDeployedPRs {
			prs = append(prs, pr)
		}
	}
	return prs, nil
}

// GitHub writes these when it merges: a merge commit, and a squashed one.
var prSubjectRe = regexp.MustCompile(`^Merge pull request #(\d+) from |\(#(\d+)\)$`)

func prInSubject(subject string) int {
	m := prSubjectRe.FindStringSubmatch(strings.TrimSpace(subject))
	if m == nil {
		return 0
	}
	n, _ := strconv.Atoi(m[1] + m[2])
	return n
}

// errorFoundJSON is what the error watch knows about one error.
func (s *Server) errorFoundJSON(f errwatch.Found, project string, facts *prFacts) map[string]any {
	out := map[string]any{
		"foundAt": f.FoundAt.Format(time.RFC3339), "sessionId": f.SessionID, "note": f.Note, "cause": f.Cause,
		"running": f.SessionID != "" && !f.Reported,
	}
	if f.Deploy != nil {
		out["deploy"] = map[string]any{
			"runId": f.Deploy.RunID, "service": f.Deploy.Service, "env": f.Deploy.Env, "shortSha": f.Deploy.ShortSHA,
			"endedAt": f.Deploy.EndedAt.Format(time.RFC3339), "prs": errorPRsJSON(f.Deploy.PRs, project, facts),
		}
	}
	return out
}

func errorPRsJSON(prs []errwatch.PR, project string, facts *prFacts) []map[string]any {
	out := make([]map[string]any, 0, len(prs))
	for _, pr := range prs {
		row := map[string]any{"owner": pr.Owner, "repo": pr.Repo, "number": pr.Number}
		if r, ok := facts.row(project, pr.Owner, pr.Repo, pr.Number); ok {
			row["title"], row["facts"] = r.Title, facts.s.prFactsJSON(r)
		}
		out = append(out, row)
	}
	return out
}

// errorWatchJSON is the state of a project's error watch, or nil when it was never on.
func (s *Server) errorWatchJSON(project string, p errwatch.Project) map[string]any {
	w := s.cfg.ProjectErrorWatch(project)
	if !w.Enabled && w.Stopped == "" {
		return nil
	}
	sources := []map[string]any{}
	for _, tab := range s.errorTabs(project) {
		row := map[string]any{"src": tab.Src, "label": tab.Label}
		if src := p.Sources[tab.Src]; src != nil {
			row["error"] = src.Error
			if src.Target != "" {
				row["checkedAt"] = src.CheckedAt.Format(time.RFC3339)
			}
		}
		sources = append(sources, row)
	}
	return map[string]any{
		"enabled": w.Enabled, "stopped": w.Stopped, "owner": w.OwnerName, "limit": w.Limit(),
		"started": p.StartedSince(time.Now().Add(-24 * time.Hour)), "sources": sources,
	}
}

// errorsAfterPR lists the new errors that came after a deploy with this pull request.
func (s *Server) errorsAfterPR(project string, pr errwatch.PR) []map[string]any {
	var out []map[string]any
	for _, f := range slices.Backward(s.bot.ErrorWatch().Get(project).Found) {
		if f.Deploy == nil || !slices.ContainsFunc(f.Deploy.PRs, func(x errwatch.PR) bool {
			return x.Number == pr.Number && strings.EqualFold(x.Owner, pr.Owner) && strings.EqualFold(x.Repo, pr.Repo)
		}) {
			continue
		}
		e := f.Error
		out = append(out, map[string]any{
			"src": e.Provider, "id": e.ID, "title": e.Title, "location": e.Location, "resource": e.Resource,
			"cause": f.Cause, "env": f.Deploy.Env, "firstSeen": f.FirstSeen.Format(time.RFC3339),
		})
	}
	return out
}
