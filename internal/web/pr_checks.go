package web

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/acoshift/grokwork/internal/audit"
	"github.com/acoshift/grokwork/internal/bot"
	"github.com/acoshift/grokwork/internal/checks"
	"github.com/acoshift/grokwork/internal/config"
	"github.com/acoshift/grokwork/internal/ghpr"
)

// Checks of pull requests that run on this machine (internal/checks).

const (
	checksListCap  = 100
	checksLogBytes = 64 << 10
)

func (s *Server) checksSettingsJSON() map[string]any {
	c := s.cfg.ChecksSettings()
	return map[string]any{
		"paused": c.Paused, "maxParallel": c.MaxParallel, "cpus": c.CPUs, "cacheMaxGB": c.CacheMaxGB, "minFreeGB": c.MinFreeGB,
		"lowDisk": s.checksLowDisk(),
	}
}

func (s *Server) checksLowDisk() bool {
	e := s.bot.PRChecks()
	return e != nil && e.LowDisk()
}

// checksWaitJSON is why nothing starts now, or empty.
func (s *Server) checksWaitJSON() string {
	c := s.cfg.ChecksSettings()
	switch {
	case c.Paused:
		return "Checks are paused in Settings."
	case s.checksLowDisk():
		return fmt.Sprintf("The server has less than %d GB of free disk space, so no check starts.", c.MinFreeGB)
	}
	return ""
}

func (s *Server) checksRunJSON(r checks.Run) map[string]any {
	rows := make([]map[string]any, len(r.Checks))
	for i, c := range r.Checks {
		rows[i] = map[string]any{
			"name": c.Name, "dir": c.Dir, "run": c.Run, "status": c.Status, "exitCode": c.ExitCode, "error": c.Error, "logCut": c.LogCut, "from": c.From,
			"startedAt": userMCPTimeJSON(c.StartedAt), "endedAt": userMCPTimeJSON(c.EndedAt), "seconds": checkSeconds(c.StartedAt, c.EndedAt),
		}
	}
	out := map[string]any{
		"id": r.ID, "project": r.Project, "owner": r.Owner, "repo": r.Repo, "number": r.Number, "session": r.Session, "title": r.Title,
		"branch": r.Branch, "base": r.Base, "sha": r.SHA, "status": r.Status, "note": r.Note, "checks": rows,
		"queuedAt": userMCPTimeJSON(r.QueuedAt), "startedAt": userMCPTimeJSON(r.StartedAt), "endedAt": userMCPTimeJSON(r.EndedAt),
		"seconds": checkSeconds(r.StartedAt, r.EndedAt), "by": r.By, "agent": r.Agent, "ship": r.Ship, "baseSha": r.BaseSHA, "merged": r.Commit != "", "conflict": r.Conflict, "ownFile": r.OwnFile, "reportError": r.ReportError,
	}
	// What a session runs for itself is never for GitHub.
	if r.Session == "" {
		out["reports"] = s.cfg.ProjectChecksReport(r.Project)
		out["told"] = len(r.Reported) > 0
	}
	if r.By != "" {
		out["byName"], _ = s.loginTokenProfile(r.By)
	}
	if !r.Status.Ended() {
		out["waiting"] = s.checksWaitJSON()
	}
	return out
}

func checkSeconds(from, to time.Time) int {
	if from.IsZero() {
		return 0
	}
	if to.IsZero() {
		to = time.Now()
	}
	return int(to.Sub(from).Seconds())
}

// prChecksJSON is for the pull request's page, which shows the commit head.
func (s *Server) prChecksJSON(pr checks.PR, head string) map[string]any {
	out := map[string]any{"waiting": s.checksWaitJSON(), "reports": s.cfg.ProjectChecksReport(pr.Project)}
	if r, ok := s.bot.PRChecks().Store().Latest(pr); ok {
		out["run"] = s.checksRunJSON(r)
		out["old"] = head != "" && !strings.EqualFold(head, r.SHA)
	}
	return out
}

func (s *Server) userAPIChecksList(w http.ResponseWriter, r *http.Request, p userMCPPrincipal) {
	project, err := s.userMCPOpsProject(p, r.PathValue("project"))
	if err != nil {
		s.writeUserAPIResult(w, err, nil)
		return
	}
	runs := s.bot.PRChecks().Store().List(func(r checks.Run) bool {
		return r.Project == project && (len(r.Checks) > 0 || r.Status != checks.Skipped)
	})
	rows := make([]map[string]any, 0, len(runs))
	for _, r := range runs[:min(len(runs), checksListCap)] {
		rows = append(rows, s.checksRunJSON(r))
	}
	s.writeUserAPIResult(w, nil, map[string]any{
		"project": project, "enabled": s.cfg.ProjectChecks(project), "waiting": s.checksWaitJSON(), "runs": rows, "total": len(runs), "file": checks.Path,
	})
}

// checksRun finds a run of a project that p can see. Another project's run is missing.
func (s *Server) checksRun(p userMCPPrincipal, project, id string) (checks.Run, error) {
	project, err := s.userMCPOpsProject(p, project)
	if err != nil {
		return checks.Run{}, err
	}
	r, err := s.bot.PRChecks().Store().Get(id)
	if err == nil && r.Project != project {
		err = checks.ErrNoRun
	}
	return r, err
}

func (s *Server) userAPIChecksGet(w http.ResponseWriter, r *http.Request, p userMCPPrincipal) {
	run, err := s.checksRun(p, r.PathValue("project"), r.PathValue("id"))
	if err != nil {
		s.writeUserAPIResult(w, err, nil)
		return
	}
	s.writeUserAPIResult(w, nil, s.checksRunJSON(run))
}

func (s *Server) userAPIChecksLog(w http.ResponseWriter, r *http.Request, p userMCPPrincipal) {
	run, err := s.checksRun(p, r.PathValue("project"), r.PathValue("id"))
	name := r.URL.Query().Get("check")
	if err == nil && !slices.ContainsFunc(run.Checks, func(c checks.Check) bool { return c.Name == name }) {
		err = checks.ErrNoRun
	}
	if err != nil {
		s.writeUserAPIResult(w, err, nil)
		return
	}
	limit := int64(checksLogBytes)
	if r.URL.Query().Get("full") == "true" {
		limit = 0
	}
	text, clipped, err := s.bot.PRChecks().Store().ReadLog(run.ID, name, limit)
	if err != nil {
		err = errors.New("could not read the log")
	}
	s.writeUserAPIResult(w, err, map[string]any{"log": strings.ToValidUTF8(string(text), "\uFFFD"), "clipped": clipped})
}

// checksWrite reports whether p may start and stop checks on the project, and answers
// the request when not.
func (s *Server) checksWrite(w http.ResponseWriter, p userMCPPrincipal, project string) bool {
	err, reason := error(nil), ""
	switch {
	case !s.cfg.FeatureStartSessions():
		err, reason = errUserMCPNotFound, "feature_off"
	case !config.RoleAtLeast(p.Role, config.WebRoleMember):
		err, reason = errUserMCPForbidden, "forbidden"
	default:
		name, perr := s.userMCPOpsProject(p, project)
		if perr != nil {
			s.writeUserAPIResult(w, perr, nil)
			return false
		}
		if !s.cfg.ResolveCapabilities(name, p.ActorID).StartSessions {
			err, reason = errUserMCPForbidden, "forbidden"
		}
	}
	if err == nil {
		return true
	}
	s.auditUserP(p, audit.ActionAccessDeny, err, map[string]any{"reason": reason, "project": project})
	s.writeUserAPIResult(w, err, nil)
	return false
}

func (s *Server) userAPIChecksStop(w http.ResponseWriter, r *http.Request, p userMCPPrincipal) {
	if !s.checksWrite(w, p, r.PathValue("project")) {
		return
	}
	run, err := s.checksRun(p, r.PathValue("project"), r.PathValue("id"))
	if err == nil {
		err = s.bot.PRChecks().Cancel(run.ID)
	}
	s.auditUserP(p, audit.ActionPRChecksStop, err, map[string]any{"project": r.PathValue("project"), "runId": r.PathValue("id")})
	s.writeUserAPIResult(w, err, map[string]any{"ok": err == nil})
}

// userAPIChecksFile says what the main branch of each repository has in its checks file.
func (s *Server) userAPIChecksFile(w http.ResponseWriter, r *http.Request, p userMCPPrincipal) {
	project, err := s.userMCPOpsProject(p, r.PathValue("project"))
	if err != nil {
		s.writeUserAPIResult(w, err, nil)
		return
	}
	repos := []map[string]any{}
	for _, f := range s.bot.ChecksFiles(r.Context(), project) {
		rows := make([]map[string]any, len(f.Specs))
		for i, c := range f.Specs {
			rows[i] = map[string]any{"name": c.Name, "dir": c.Dir, "paths": c.Paths, "run": c.Run}
		}
		repos = append(repos, map[string]any{"repo": f.Repo, "found": f.Error != "" || len(f.Specs) > 0, "error": f.Error, "checks": rows})
	}
	s.writeUserAPIResult(w, nil, map[string]any{"file": checks.Path, "repos": repos})
}

// userAPIChecksFileWrite starts a session that writes the checks file.
func (s *Server) userAPIChecksFileWrite(w http.ResponseWriter, r *http.Request, p userMCPPrincipal) {
	args, ok := s.userAPIBody(w, r)
	if !ok || !s.checksWrite(w, p, r.PathValue("project")) {
		return
	}
	project, err := s.userMCPOpsProject(p, r.PathValue("project"))
	var res bot.FixStartResult
	if err == nil && !s.cfg.ResolveCapabilities(project, p.ActorID).CanShip() {
		err = errUserMCPForbidden
	}
	if err == nil {
		err = s.checkStartRateActor(p.ActorID)
	}
	if err == nil {
		res, err = s.bot.StartChecksFile(project, argString(args, "repo"), strings.TrimSpace(argString(args, "model")), bot.Actor{ID: p.ActorID, DisplayName: p.DisplayName})
	}
	s.auditUserP(p, audit.ActionSessionStart, err, map[string]any{"project": project, "kind": "checks.file", "threadId": res.ThreadID})
	s.writeUserAPIResult(w, err, map[string]any{"ok": err == nil, "sessionId": res.ThreadID})
}

func (s *Server) userAPIPRChecksRun(w http.ResponseWriter, r *http.Request, p userMCPPrincipal) {
	args, ok := s.userAPIPRArgs(r, true, w)
	if !ok || !s.checksWrite(w, p, argString(args, "project")) {
		return
	}
	ref, err := s.userMCPResolvePR(p, args)
	if err != nil {
		s.writeUserAPIResult(w, err, nil)
		return
	}
	run, err := func() (checks.Run, error) {
		if !s.cfg.ProjectChecks(ref.Project) {
			return checks.Run{}, bot.ErrPRChecksOff
		}
		if err := s.checkStartRateActor(p.ActorID); err != nil {
			return checks.Run{}, err
		}
		d, err := ghpr.ViewPRDetailOpts(context.Background(), s.ghRun(), ref.CWD, s.userMCPPRSelector(ref), ghpr.PRDetailOptions{})
		if err != nil {
			return checks.Run{}, err
		}
		if ghpr.IsTerminal(d.State) {
			return checks.Run{}, fmt.Errorf("pull request is %s", strings.ToLower(d.State))
		}
		return s.bot.RunPRChecks(checks.PR{Project: ref.Project, Owner: ref.Owner, Repo: ref.Repo, Number: ref.Number},
			bot.PRCommit{SHA: d.HeadSHA, Branch: d.HeadRef, Base: d.BaseRef, Title: d.Title}, p.ActorID)
	}()
	s.auditUserP(p, audit.ActionPRChecksRun, err, map[string]any{"project": ref.Project, "owner": ref.Owner, "repo": ref.Repo, "number": ref.Number, "runId": run.ID})
	s.writeUserAPIResult(w, err, map[string]any{"ok": err == nil, "id": run.ID, "status": run.Status, "note": run.Note})
}
