package web

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log"
	"mime"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/acoshift/grokwork/internal/audit"
	"github.com/acoshift/grokwork/internal/bot"
	"github.com/acoshift/grokwork/internal/config"
	"github.com/acoshift/grokwork/internal/deploy"
	"github.com/acoshift/grokwork/internal/errsrc/deploys"
	"github.com/acoshift/grokwork/internal/gitworktree"
	"github.com/acoshift/grokwork/internal/grokrun"
	"github.com/acoshift/grokwork/internal/history"
	"github.com/acoshift/grokwork/internal/iosdevice"
	"github.com/acoshift/grokwork/internal/sessionstore"
	"github.com/acoshift/grokwork/internal/skills"
	"github.com/acoshift/grokwork/internal/spend"
)

// userAPIGrokOriginStatus is GET /config/projects/{project}/grok-origin. Admin only. The repo
// comes from saved config, never the query string, so the probe cannot be
// pointed at an arbitrary URL. JSON carries state, the web badge label, and
// a sanitized failure detail — never a checkout path or credentials.
func (s *Server) userAPIGrokOriginStatus(w http.ResponseWriter, r *http.Request, p userMCPPrincipal) {
	if err := s.userMCPRequireAdmin(p); err != nil {
		s.auditUserMCP(p.ActorID, string(p.Role), audit.ActionAccessDeny, err, map[string]any{
			"reason": "forbidden", "source": p.auditSource(),
		}, p.TokenID)
		writeUserAPIError(w, http.StatusForbidden, "forbidden", "forbidden")
		return
	}
	name := strings.TrimSpace(r.PathValue("project"))
	path, err := s.projectPath(name)
	if err != nil {
		writeUserAPIError(w, http.StatusNotFound, "not_found", "not found")
		return
	}
	link := gitworktree.GrokOriginLink{State: gitworktree.GrokOriginUnconfigured}
	repo := s.cfg.ProjectGrokOriginSettings(name).Repo
	if norm, ok := gitworktree.NormalizeGrokOriginRepo(repo); ok && norm != "" {
		probeCtx, cancel := context.WithTimeout(r.Context(), grokOriginProbeTimeout)
		defer cancel()
		link = gitworktree.ProbeGrokOrigin(probeCtx, path, norm)
	}
	out := map[string]any{
		"project": name,
		"state":   link.State,
		"label":   grokOriginStatusLabel(link.State),
	}
	if link.State == gitworktree.GrokOriginFailed && link.Detail != "" {
		out["detail"] = link.Detail
	}
	writeUserAPIJSON(w, http.StatusOK, out)
}

func grokOriginStatusLabel(state string) string {
	switch state {
	case gitworktree.GrokOriginConnected:
		return "connected"
	case gitworktree.GrokOriginFailed:
		return "not connected"
	default:
		return "not configured"
	}
}

// userAPIAnswerQuestion records a DECISION answer and queues the follow-up
// continue, matching Discord handleDecisionClick. Gates match continue:
// member + startSessions, and the session must be visible.
func (s *Server) userAPIAnswerQuestion(p userMCPPrincipal, sessionID, qid string, args map[string]any) (map[string]any, error) {
	if !s.cfg.FeatureStartSessions() {
		s.auditUserP(p, audit.ActionAccessDeny, errUserMCPNotFound, map[string]any{
			"reason": "feature_off", "threadId": sessionID, "questionId": qid,
		})
		return nil, errUserMCPNotFound
	}
	if !config.RoleAtLeast(p.Role, config.WebRoleMember) {
		s.auditUserP(p, audit.ActionAccessDeny, errUserMCPForbidden, map[string]any{
			"reason": "forbidden", "threadId": sessionID, "questionId": qid,
		})
		return nil, errUserMCPForbidden
	}
	sessionID = strings.TrimSpace(sessionID)
	qid = strings.TrimSpace(qid)
	ent, project, err := s.userMCPLoadVisibleSession(p, sessionID)
	if err != nil {
		return nil, err
	}
	if ent.IsCaseClosed() {
		return nil, errors.New("case is closed — reopen first")
	}
	var found sessionstore.OpenQuestion
	ok := false
	for _, q := range ent.OpenQuestions {
		if q.ID == qid {
			found = q
			ok = true
			break
		}
	}
	if !ok {
		return nil, errUserMCPNotFound
	}
	if found.Status == "answered" {
		return nil, errors.New("already answered")
	}
	answer, err := userAPIQuestionAnswer(found, args)
	if err != nil {
		return nil, err
	}
	origin := p.auditSource() + "-decision"
	if err := s.checkStartRateActor(p.ActorID); err != nil {
		s.auditUserP(p, audit.ActionSessionStart, err, map[string]any{
			"kind": "task", "threadId": sessionID, "project": project, "questionId": qid, "origin": origin,
		})
		return nil, err
	}
	reopen, err := s.bot.AnswerQuestion(sessionID, qid, answer)
	if err != nil {
		return nil, err
	}
	follow := fmt.Sprintf(
		"Human answered decision `%s`.\nQuestion: %s\nAnswer: %s\nContinue with this choice.",
		qid, found.Text, answer,
	)
	res, startErr := s.bot.StartContinue(bot.ContinueOpts{
		ThreadID: sessionID, Project: project, Prompt: follow,
		Actor: bot.Actor{ID: p.ActorID, DisplayName: p.DisplayName},
	})
	s.auditUserP(p, audit.ActionSessionStart, startErr, map[string]any{
		"kind": "task", "threadId": sessionID, "project": project, "questionId": qid, "origin": origin,
	})
	if startErr != nil {
		reopen()
		return nil, startErr
	}
	return map[string]any{
		"ok":         true,
		"sessionId":  sessionID,
		"questionId": qid,
		"answer":     answer,
		"status":     string(res.Status),
		"queuePos":   res.QueuePos,
		"url":        s.sessionPublicURL(sessionID),
	}, nil
}

func userAPIQuestionAnswer(q sessionstore.OpenQuestion, args map[string]any) (string, error) {
	if idx, ok := opsArgInt64(args, "optionIndex"); ok {
		if idx < 0 || int(idx) >= len(q.Options) {
			return "", errors.New("unknown option")
		}
		if a := strings.TrimSpace(argString(args, "answer")); a != "" && a != q.Options[idx] {
			return "", errors.New("answer and optionIndex name different options")
		}
		return q.Options[idx], nil
	}
	answer := strings.TrimSpace(argString(args, "answer"))
	if answer == "" {
		return "", errors.New("answer is required")
	}
	if len(q.Options) > 0 && !slices.Contains(q.Options, answer) {
		return "", errors.New("unknown option")
	}
	return answer, nil
}

func (s *Server) userAPIAccount(w http.ResponseWriter, r *http.Request, p userMCPPrincipal) {
	out := s.userMCPWhoami(p)
	if s.identity != nil {
		out["aliases"] = s.identity.AliasesOf(p.ActorID)
		if login, id, ok := s.identity.GitHubFor(p.ActorID); ok {
			out["githubLogin"] = login
			out["githubId"] = id
		}
	}
	if u, ok := s.webUsers.Get(p.ActorID); ok && s.avatars.isFrom(p.ActorID, u.AvatarURL) {
		if _, provider, ok := avatarSource(u.AvatarURL); ok {
			out["pictureFrom"] = providerLabel(provider)
		}
	}
	out["logins"] = s.userAPIAccountLogins(p)
	links := []map[string]any{}
	for _, o := range s.accountLinkOptions(s.accountIdentities(p.ActorID, p.DisplayName)) {
		links = append(links, map[string]any{"key": o.Key, "label": o.Label})
	}
	out["linkOptions"] = links
	out["linkingAvailable"] = s.linkingAvailable()
	writeUserAPIJSON(w, http.StatusOK, out)
}

func (s *Server) userAPIAccountLogins(p userMCPPrincipal) []map[string]any {
	rows := s.accountIdentities(p.ActorID, p.DisplayName)
	out := make([]map[string]any, 0, len(rows))
	for _, row := range rows {
		out = append(out, map[string]any{
			"actorId":          row.ActorID,
			"provider":         row.Provider,
			"label":            row.Label,
			"subject":          row.Subject,
			"name":             row.Name,
			"linkedAt":         row.LinkedAt,
			"handleUnverified": row.HandleStale,
			"canonical":        row.Canonical,
		})
	}
	return out
}

func (s *Server) userAPIInboxRead(w http.ResponseWriter, r *http.Request, p userMCPPrincipal) {
	args, ok := s.userAPIBody(w, r)
	if !ok {
		return
	}
	if s.bot == nil || s.bot.Inbox() == nil {
		writeUserAPIError(w, http.StatusNotFound, "not_found", "not found")
		return
	}
	all, _ := opsArgBool(args, "all")
	seq, hasSeq := opsArgInt64(args, "seq")
	if !all && (!hasSeq || seq <= 0) {
		writeUserAPIError(w, http.StatusBadRequest, "invalid_request", "seq or all required")
		return
	}
	// A failed write leaves the items unread, which the next list shows.
	_ = s.userInboxMarkRead(p, seq, all)
	s.auditUserP(p, "inbox.read", nil, nil)
	writeUserAPIJSON(w, http.StatusOK, map[string]any{"ok": true})
}

// userInboxMarkRead marks one item of p's own inbox read, or all of them.
func (s *Server) userInboxMarkRead(p userMCPPrincipal, seq int64, all bool) error {
	if all {
		return s.bot.Inbox().MarkAllRead(p.ActorID)
	}
	return s.bot.Inbox().MarkRead(p.ActorID, seq)
}

func (s *Server) userAPIHistoryList(w http.ResponseWriter, r *http.Request, p userMCPPrincipal) {
	s.userAPICall(w, r, p, "sessions_list", userAPIQueryArgs(r))
}

func (s *Server) userAPIHistoryDetail(w http.ResponseWriter, r *http.Request, p userMCPPrincipal) {
	sessionID := r.PathValue("sessionId")
	if _, _, err := s.userMCPLoadVisibleSession(p, sessionID); err != nil {
		s.writeUserAPIResult(w, err, nil)
		return
	}
	if s.history == nil {
		writeUserAPIError(w, http.StatusNotFound, "not_found", "not found")
		return
	}
	th, err := s.history.Get(sessionID)
	if err != nil {
		writeUserAPIError(w, http.StatusNotFound, "not_found", "not found")
		return
	}
	turns := make([]map[string]any, 0, len(th.Turns))
	for i, t := range th.Turns {
		turns = append(turns, map[string]any{
			"n": i + 1, "at": t.At, "user": t.User, "userId": t.UserID, "prompt": bot.TypedPrompt(t.Prompt),
			"response": t.Response, "status": t.Status, "error": t.Error, "elapsed": t.Elapsed,
			"exitCode": t.ExitCode, "sessionId": t.SessionID,
			"files":     userMCPAttachmentJSON(t.Attachments),
			"artifacts": userMCPAttachmentJSON(t.Artifacts),
		})
	}
	arts := make([]map[string]any, 0, len(th.Artifacts))
	for _, a := range th.Artifacts {
		arts = append(arts, map[string]any{"name": a.Name, "contentType": a.ContentType, "size": a.Size})
	}
	writeUserAPIJSON(w, http.StatusOK, map[string]any{
		"sessionId": sessionID, "project": th.Project, "turns": turns, "artifacts": arts,
		"turnCount": len(th.Turns),
	})
}

func (s *Server) userAPISpend(w http.ResponseWriter, r *http.Request, p userMCPPrincipal) {
	project := strings.TrimSpace(r.PathValue("project"))
	if project == "" {
		project = strings.TrimSpace(r.URL.Query().Get("project"))
	}
	actor := strings.TrimSpace(r.URL.Query().Get("actor"))
	if project != "" {
		if err := s.userMCPBrowseEnsureProject(p, project); err != nil {
			s.writeUserAPIResult(w, err, nil)
			return
		}
	}
	rep, err := s.userSpendReport(p, project, actor)
	if err != nil {
		writeUserAPIError(w, http.StatusInternalServerError, "internal", "spend rollup failed")
		return
	}
	out := spendReportJSON(rep)
	if project != "" {
		if err := s.addSpendLimitJSON(out, project); err != nil {
			writeUserAPIError(w, http.StatusInternalServerError, "internal", "spend rollup failed")
			return
		}
	}
	writeUserAPIJSON(w, http.StatusOK, out)
}

// userSpendReport is the rollup as p may see it: turns of visible projects only,
// and no labels from other people's private units.
func (s *Server) userSpendReport(p userMCPPrincipal, project, actor string) (spend.Report, error) {
	rep, err := s.spendReport(s.visibleProjectSetFor(p.ActorID, p.Role), project, actor)
	if err != nil {
		return spend.Report{}, err
	}
	s.hidePrivateSpendLabels(rep.BySession, p.ActorID)
	s.labelDeepReviewSpend(rep.BySession)
	return rep, nil
}

func spendReportJSON(rep spend.Report) map[string]any {
	row := func(r spend.Row) map[string]any {
		out := map[string]any{
			"key": r.Key, "label": r.Label, "project": r.Project, "turns": r.Turns,
			"tokens": r.Tokens.Total(), "input": r.Tokens.Input, "cacheRead": r.Tokens.CacheRead,
			"cacheCreation": r.Tokens.CacheCreation, "output": r.Tokens.Output,
			"dollars": r.Dollars, "priced": r.Priced, "unpriced": r.Unpriced,
			"models": r.Models, "lastAt": r.LastAt,
		}
		if r.URL != "" {
			out["url"] = r.URL
		}
		return out
	}
	rows := func(in []spend.Row) []map[string]any {
		out := make([]map[string]any, 0, len(in))
		for _, r := range in {
			out = append(out, row(r))
		}
		return out
	}
	return map[string]any{
		"total": row(rep.Total), "byProject": rows(rep.ByProject), "byActor": rows(rep.ByActor),
		"bySession": rows(rep.BySession), "byMonth": rows(rep.ByMonth),
		"unpricedModels": rep.UnpricedModels, "partial": rep.Total.Partial(),
	}
}

// Where a session file is listed: on the session, on one turn, or on the run in
// progress. These are also the values of session_file_get's source argument.
const (
	sessionFileArtifact = "artifact"
	sessionFileTurn     = "turn"
	sessionFileRun      = "run"
)

// openSessionFile opens a file of a session p may see. The stores match name
// against the files they recorded, so it cannot name anything else on disk.
// Every failure is errUserMCPNotFound: the real error can hold a local path.
func (s *Server) openSessionFile(p userMCPPrincipal, sessionID, source string, turn int, name string) (*os.File, history.Attachment, error) {
	sessionID = strings.TrimSpace(sessionID)
	if _, _, err := s.userMCPLoadVisibleSession(p, sessionID); err != nil {
		return nil, history.Attachment{}, err
	}
	var f *os.File
	var meta history.Attachment
	err := errUserMCPNotFound
	switch source {
	case sessionFileArtifact:
		f, meta, err = s.history.OpenArtifact(sessionID, name)
	case sessionFileTurn:
		f, meta, err = s.history.OpenFile(sessionID, turn, name)
	case sessionFileRun:
		f, meta, err = s.bot.OpenRunAttachment(sessionID, name)
	}
	if err != nil {
		return nil, history.Attachment{}, errUserMCPNotFound
	}
	return f, meta, nil
}

func (s *Server) userAPISessionTurnFile(w http.ResponseWriter, r *http.Request, p userMCPPrincipal) {
	n, _ := strconv.Atoi(r.PathValue("n")) // 0 on error, which is no turn
	s.serveUserAPISessionFile(w, r, p, sessionFileTurn, n)
}

func (s *Server) userAPISessionRunFile(w http.ResponseWriter, r *http.Request, p userMCPPrincipal) {
	s.serveUserAPISessionFile(w, r, p, sessionFileRun, 0)
}

func (s *Server) userAPISessionArtifact(w http.ResponseWriter, r *http.Request, p userMCPPrincipal) {
	s.serveUserAPISessionFile(w, r, p, sessionFileArtifact, 0)
}

func (s *Server) serveUserAPISessionFile(w http.ResponseWriter, r *http.Request, p userMCPPrincipal, source string, turn int) {
	f, meta, err := s.openSessionFile(p, r.PathValue("sessionId"), source, turn, r.PathValue("name"))
	if err != nil {
		s.writeUserAPIResult(w, err, nil)
		return
	}
	defer f.Close()
	serveUserAPIFile(w, r, f, meta.Name, sessionFileType(meta))
}

// serveUserAPIFile sends a file that somebody uploaded. On the web app's mount it can only
// be downloaded (setDownloadOnlyHeaders).
func serveUserAPIFile(w http.ResponseWriter, r *http.Request, f *os.File, name, contentType string) {
	fi, err := f.Stat()
	if err != nil {
		writeUserAPIError(w, http.StatusInternalServerError, "internal", "read file")
		return
	}
	w.Header().Set("Content-Type", contentType)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	// Another run can have another file of the same name, at the same address.
	w.Header().Set("Cache-Control", "private, no-cache")
	http.ServeContent(w, r, name, fi.ModTime(), f)
}

func sessionFileType(meta history.Attachment) string {
	return cmp.Or(mediaTypeOnly(meta.ContentType), fileTypeByName(meta.Name))
}

func fileTypeByName(name string) string {
	return cmp.Or(mediaTypeOnly(mime.TypeByExtension(filepath.Ext(name))), "application/octet-stream")
}

func (s *Server) userAPIForcePush(w http.ResponseWriter, r *http.Request, p userMCPPrincipal) {
	if !config.RoleAtLeast(p.Role, config.WebRoleMember) {
		writeUserAPIError(w, http.StatusForbidden, "forbidden", "forbidden")
		return
	}
	args, ok := s.userAPIBody(w, r)
	if !ok {
		return
	}
	out, err := s.forcePushTarget(r.Context(), p, r.PathValue("project"), args, false)
	s.writeGitResult(w, err, out)
}

func (s *Server) userAPICherryPickJob(w http.ResponseWriter, r *http.Request, p userMCPPrincipal) {
	j, err := s.loadCherryPickJob(p, r.PathValue("project"), r.PathValue("id"))
	if err != nil {
		s.writeGitResult(w, err, nil)
		return
	}
	writeUserAPIJSON(w, http.StatusOK, cherryPickJobJSON(r.Context(), j))
}

func (s *Server) userAPICherryPickOpen(w http.ResponseWriter, r *http.Request, p userMCPPrincipal, action string) (gitworktree.Job, bool) {
	j, err := s.openCherryPickJob(p, r.PathValue("project"), r.PathValue("id"), action)
	if err != nil {
		s.writeGitResult(w, err, nil)
		return gitworktree.Job{}, false
	}
	return j, true
}

func (s *Server) userAPICherryPickResolve(w http.ResponseWriter, r *http.Request, p userMCPPrincipal, side string) {
	j, ok := s.userAPICherryPickOpen(w, r, p, audit.ActionGitCherryPick)
	if !ok {
		return
	}
	args, ok := s.userAPIBody(w, r)
	if !ok {
		return
	}
	err := s.resolveCherryPickFile(r.Context(), j, argString(args, "path"), side, argString(args, "content"))
	s.writeGitResult(w, err, map[string]any{"ok": true})
}

func (s *Server) userAPICherryPickFile(w http.ResponseWriter, r *http.Request, p userMCPPrincipal) {
	s.userAPICherryPickResolve(w, r, p, "")
}
func (s *Server) userAPICherryPickOurs(w http.ResponseWriter, r *http.Request, p userMCPPrincipal) {
	s.userAPICherryPickResolve(w, r, p, "ours")
}
func (s *Server) userAPICherryPickTheirs(w http.ResponseWriter, r *http.Request, p userMCPPrincipal) {
	s.userAPICherryPickResolve(w, r, p, "theirs")
}

func (s *Server) userAPICherryPickContinue(w http.ResponseWriter, r *http.Request, p userMCPPrincipal) {
	j, res, err := s.continueCherryPickJob(r.Context(), p, r.PathValue("project"), r.PathValue("id"))
	if cerr, ok := errors.AsType[*gitworktree.ConflictError](err); ok {
		writeUserAPIJSON(w, http.StatusOK, map[string]any{"ok": false, "conflict": true, "jobId": j.ID, "files": cerr.Files})
		return
	}
	s.writeGitResult(w, err, map[string]any{"ok": true, "to": res.ToSHA, "noop": res.Noop})
}

func (s *Server) userAPICherryPickAbort(w http.ResponseWriter, r *http.Request, p userMCPPrincipal) {
	_, err := s.abortCherryPickJob(r.Context(), p, r.PathValue("project"), r.PathValue("id"))
	s.writeGitResult(w, err, map[string]any{"ok": true})
}

func (s *Server) userAPICherryPickSuggest(w http.ResponseWriter, r *http.Request, p userMCPPrincipal) {
	text, err := s.suggestCherryPick(r.Context(), p, r.PathValue("project"), r.PathValue("id"))
	s.writeGitResult(w, err, map[string]any{"ok": true, "text": text})
}

// suggestCherryPick asks the task model how to resolve the job's conflicts.
func (s *Server) suggestCherryPick(ctx context.Context, p userMCPPrincipal, project, id string) (string, error) {
	j, err := s.openCherryPickJob(p, project, id, audit.ActionGitCherryPickSuggest)
	if err != nil {
		return "", err
	}
	suggest := s.suggestConflict
	if suggest == nil {
		suggest = grokrun.SuggestConflictResolution
	}
	cli, err := s.cfg.TaskAgentCLI()
	if err != nil {
		return "", err
	}
	var text string
	err = s.bot.TryModels(ctx, j.Project, cli, false, func(cli config.AgentCLI) (err error) {
		text, err = suggest(ctx, s.bot.OneOffCLI(j.Project, cli, "Conflict suggestions"), j.Checkout, 3*time.Minute, j.Files, j.Target, j.Current, nil)
		return err
	})
	s.auditUserMCP(p.ActorID, string(p.Role), audit.ActionGitCherryPickSuggest, err, map[string]any{
		"project": j.Project, "job": j.ID, "source": p.auditSource(),
	}, p.TokenID)
	return text, err
}

func (s *Server) userAPIDeploysBoard(w http.ResponseWriter, _ *http.Request, p userMCPPrincipal) {
	out, err := s.userDeploysBoard(p, "")
	if err != nil {
		writeUserAPIError(w, http.StatusInternalServerError, "internal", "deploy board failed")
		return
	}
	writeUserAPIJSON(w, http.StatusOK, out)
}

// userDeploysBoard is the board of every project p may see. project, when set,
// narrows it and never widens it.
func (s *Server) userDeploysBoard(p userMCPPrincipal, project string) (map[string]any, error) {
	limit := s.deployScanLimit
	if limit <= 0 {
		limit = deploy.DefaultLaneScanLimit
	}
	if s.deploys == nil {
		return map[string]any{
			"lanes": []any{}, "truncated": false, "projects": 0, "live": 0, "attention": 0,
			"scanLimit": limit,
		}, nil
	}
	states, truncated, err := s.deploys.Store().LaneStates(limit)
	if err != nil {
		return nil, err
	}
	// An allowlist for admins too: runs of a project that is no longer in the
	// config stay on disk, and the board says what is live now.
	visible := s.cfg.ProjectsVisibleTo(p.ActorID, p.Role)
	rows := make([]map[string]any, 0, len(states))
	seen := map[string]struct{}{}
	live, attention := 0, 0
	for _, st := range states {
		if !slices.Contains(visible, st.Project) || (project != "" && st.Project != project) {
			continue
		}
		boardRow := deployBoardRow{
			HasCurrent:     st.HasCurrent,
			CurrentUnknown: truncated && !st.HasCurrent,
			LatestStatus:   string(st.Latest.Status),
		}
		row := map[string]any{
			"project": st.Project, "repo": st.Repo, "service": st.Service, "env": st.Env,
			"hasCurrent": st.HasCurrent, "currentUnknown": boardRow.CurrentUnknown,
			"latestRunId": st.Latest.ID, "latestStatus": st.Latest.Status,
			"latest": s.deployProgressJSON(st.Latest),
		}
		if st.HasCurrent {
			cur := st.Current
			s.fillDeployActorName(&cur)
			actor := strings.TrimSpace(cur.ActorName)
			if actor == "" {
				actor = strings.TrimSpace(cur.ActorID)
			}
			row["runId"] = cur.ID
			row["sha"] = cur.SHA
			short := strings.TrimSpace(cur.ShortSHA)
			if short == "" {
				short = shortSHA(cur.SHA)
			}
			row["shortSha"] = short
			row["subject"] = cur.Subject
			row["actor"] = actor
			row["age"] = relativeAge(deployRunStamp(cur))
			live++
		}
		if boardRow.NeedsAttention() {
			attention++
		}
		seen[st.Project] = struct{}{}
		rows = append(rows, row)
	}
	return map[string]any{
		"lanes": rows, "truncated": truncated,
		"projects": len(seen), "live": live, "attention": attention,
		"scanLimit": limit,
	}, nil
}

func (s *Server) userAPIDevicePut(w http.ResponseWriter, r *http.Request, p userMCPPrincipal) {
	store := s.ensureIOSDevices()
	if store == nil {
		writeUserAPIError(w, http.StatusInternalServerError, "internal", "device store unavailable")
		return
	}
	args, ok := s.userAPIBody(w, r)
	if !ok {
		return
	}
	deviceID := r.PathValue("deviceId")
	tok := strings.TrimSpace(argString(args, "apnsToken"))
	if err := store.Upsert(iosdevice.Device{
		ActorID: p.ActorID, DeviceID: deviceID, TokenID: p.TokenID, APNsToken: tok,
	}); err != nil {
		writeUserAPIError(w, http.StatusBadRequest, "invalid_request", err.Error())
		return
	}
	s.auditUserMCP(p.ActorID, string(p.Role), "ios.device.register", nil, map[string]any{
		"deviceId": deviceID, "source": p.auditSource(),
	}, p.TokenID)
	writeUserAPIJSON(w, http.StatusOK, map[string]any{"ok": true, "deviceId": deviceID})
}

func (s *Server) userAPIDeviceDelete(w http.ResponseWriter, r *http.Request, p userMCPPrincipal) {
	store := s.ensureIOSDevices()
	if store == nil {
		writeUserAPIJSON(w, http.StatusOK, map[string]any{"ok": true})
		return
	}
	_ = store.Delete(p.ActorID, r.PathValue("deviceId"))
	s.auditUserMCP(p.ActorID, string(p.Role), "ios.device.unregister", nil, map[string]any{
		"deviceId": r.PathValue("deviceId"), "source": p.auditSource(),
	}, p.TokenID)
	writeUserAPIJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) userAPILiveActivityPut(w http.ResponseWriter, r *http.Request, p userMCPPrincipal) {
	store := s.ensureIOSDevices()
	if store == nil {
		writeUserAPIError(w, http.StatusInternalServerError, "internal", "device store unavailable")
		return
	}
	args, ok := s.userAPIBody(w, r)
	if !ok {
		return
	}
	sessionID := strings.TrimSpace(argString(args, "sessionId"))
	if sessionID != "" {
		if _, _, err := s.userMCPLoadVisibleSession(p, sessionID); err != nil {
			s.writeUserAPIResult(w, err, nil)
			return
		}
	}
	if err := store.SetFocus(p.ActorID, r.PathValue("deviceId"), argString(args, "liveActivityToken"), sessionID); err != nil {
		writeUserAPIError(w, http.StatusBadRequest, "invalid_request", err.Error())
		return
	}
	s.pushLiveActivities()
	writeUserAPIJSON(w, http.StatusOK, map[string]any{"ok": true, "sessionId": sessionID})
}

func (s *Server) userAPILiveActivityDelete(w http.ResponseWriter, r *http.Request, p userMCPPrincipal) {
	store := s.ensureIOSDevices()
	if store != nil {
		_ = store.ClearFocus(p.ActorID, r.PathValue("deviceId"))
	}
	writeUserAPIJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) userAPIConfigWrite(w http.ResponseWriter, r *http.Request, p userMCPPrincipal) {
	action := r.PathValue("action")
	if action == "" && strings.HasSuffix(r.URL.Path, "/config/model-rates/official") {
		action = "model-rates/official"
	}
	if err := s.userMCPRequireAdmin(p); err != nil {
		s.auditUserP(p, audit.ActionAccessDeny, err, map[string]any{"config": action, "reason": "forbidden"})
		writeUserAPIError(w, http.StatusForbidden, "forbidden", "forbidden")
		return
	}
	args, ok := s.userAPIBody(w, r)
	if !ok {
		return
	}
	if out, ok, err := s.userAPIProjectRepoAction(p, action, args); ok {
		s.writeUserAPIResult(w, err, out)
		return
	}
	out, err := s.userAPIApplyConfig(p, action, args)
	s.auditConfigWrite(p, action, userMCPConfigProjectName(args), args, err)
	s.writeUserAPIResult(w, err, out)
}

func (s *Server) userAPIApplyConfig(p userMCPPrincipal, action string, args map[string]any) (map[string]any, error) {
	project := strings.TrimSpace(cmpOr(argString(args, "project"), argString(args, "name")))
	switch action {
	case "project-disabled":
		return s.userMCPConfigProjectDisabled(p, args)
	case "project-members-add":
		return s.userMCPConfigProjectMembersAdd(p, args)
	case "project-members-remove":
		return s.userMCPConfigProjectMembersRemove(p, args)
	case "project-team-set":
		return s.userMCPConfigProjectTeamSet(p, args)
	case "project-team-remove":
		return s.userMCPConfigProjectTeamRemove(p, args)
	case "project-team-member-add":
		return s.userMCPConfigProjectTeamMemberAdd(p, args)
	case "project-team-member-remove":
		return s.userMCPConfigProjectTeamMemberRemove(p, args)
	case "project-mode":
		return s.userMCPConfigProjectMode(p, args)
	case "project-ship":
		return s.userMCPConfigProjectShip(p, args)
	case "project-safe-team":
		return s.userMCPConfigProjectSafeTeam(p, args)
	case "channel-add":
		return s.userMCPConfigChannelAdd(p, args)
	case "channel-remove":
		return s.userMCPConfigChannelRemove(p, args)
	case "run":
		return s.userMCPConfigRun(p, args)
	case "user-mcp":
		return s.userMCPConfigUserMCP(p, args)
	case "user-api":
		on, ok := opsArgBool(args, "enabled")
		if !ok {
			return nil, errors.New("enabled is required")
		}
		err := s.cfg.SetUserAPIEnabled(on)
		s.auditUserMCP(p.ActorID, string(p.Role), audit.ActionConfigSettings, err, map[string]any{"section": "userAPI", "source": p.auditSource()}, p.TokenID)
		return map[string]any{"ok": err == nil, "userAPIEnabled": s.cfg.UserAPIEnabled()}, err
	case "apns":
		prev := s.cfg.APNsSnapshot()
		in := config.APNsConfig{
			Enabled:  argBoolOrStored(args, "enabled", prev.Enabled),
			TeamID:   argStringOrStored(args, "teamId", prev.TeamID),
			KeyID:    argStringOrStored(args, "keyId", prev.KeyID),
			BundleID: argStringOrStored(args, "bundleId", prev.BundleID),
			KeyFile:  argStringOrStored(args, "keyFile", prev.KeyFile),
			Sandbox:  argBoolOrStored(args, "sandbox", prev.Sandbox),
		}
		err := s.cfg.SetAPNs(in)
		s.auditUserMCP(p.ActorID, string(p.Role), audit.ActionConfigSettings, err, map[string]any{"section": "apns", "source": p.auditSource()}, p.TokenID)
		if err == nil {
			s.startIOSPush()
		}
		return map[string]any{"ok": err == nil, "apnsEnabled": s.cfg.APNsEnabled()}, err
	case "project-add":
		err := s.cfg.AddProject(project, argString(args, "path"), p.ActorID)
		s.auditUserMCP(p.ActorID, string(p.Role), audit.ActionConfigAddProject, err, map[string]any{"name": project, "via": "path", "source": p.auditSource()}, p.TokenID)
		return map[string]any{"ok": err == nil, "project": project}, err
	case "project-remove":
		err := s.cfg.RemoveProject(project)
		if err == nil {
			// A later project with this name must not start with these notes.
			if err := s.bot.Memory().Archive(project); err != nil {
				log.Printf("error: set aside memory of removed project=%s: %v", project, err)
			}
		}
		return map[string]any{"ok": err == nil}, err
	case "guild":
		err := s.cfg.SetDiscordGuildID(argStringOrStored(args, "discordGuildId", s.cfg.DiscordGuildIDValue()))
		return map[string]any{"ok": err == nil}, err
	case "project-case-key":
		item, _ := s.userMCPProjectConfigItem(project)
		err := s.cfg.SetProjectCaseKey(project, argStringOrStored(args, "caseKey", item.CaseKey))
		return map[string]any{"ok": err == nil}, err
	case "project-primary-branch":
		item, _ := s.userMCPProjectConfigItem(project)
		err := s.cfg.SetProjectPrimaryBranch(project, argStringOrStored(args, "primaryBranch", item.PrimaryBranch))
		return map[string]any{"ok": err == nil}, err
	case "project-cherry-pick-targets":
		item, _ := s.userMCPProjectConfigItem(project)
		targets := argStringSliceOrStored(args, "targets", item.CherryPickTargets)
		force := argBoolOrStored(args, "forcePush", item.ForcePushTargets)
		err := s.cfg.SetProjectCherryPickConfig(project, targets, force)
		return map[string]any{"ok": err == nil}, err
	case "project-capability-user":
		id := argString(args, "id")
		template := argString(args, "template")
		if _, ok := args["template"]; !ok {
			item, _ := s.userMCPProjectConfigItem(project)
			for _, row := range item.CapabilityByUser {
				if row.ID == strings.TrimSpace(id) {
					template = row.Template
					break
				}
			}
		}
		err := s.cfg.SetProjectCapabilityByUser(project, id, template)
		return map[string]any{"ok": err == nil}, err
	case "project-capability-user-remove":
		err := s.cfg.RemoveProjectCapabilityByUser(project, argString(args, "id"))
		return map[string]any{"ok": err == nil}, err
	case "project-linear":
		enabled := argBoolOrStored(args, "enabled", s.cfg.ProjectLinearEnabled(project))
		clear, _ := opsArgBool(args, "clearApiKey")
		err := s.cfg.SetProjectLinear(project, enabled, argStringOrStored(args, "teamKey", s.cfg.ProjectLinearTeamKey(project)), argString(args, "apiKey"), clear)
		return map[string]any{"ok": err == nil}, err
	case "project-clickup":
		enabled := argBoolOrStored(args, "enabled", s.cfg.ProjectClickUpEnabled(project))
		clear, _ := opsArgBool(args, "clearApiKey")
		err := s.cfg.SetProjectClickUp(
			project, enabled,
			argStringOrStored(args, "workspaceId", s.cfg.ProjectClickUpWorkspaceID(project)),
			argStringOrStored(args, "listId", s.cfg.ProjectClickUpListID(project)),
			argStringOrStored(args, "customIdPrefix", s.cfg.ProjectClickUpCustomIdPrefix(project)),
			argString(args, "apiKey"), clear,
		)
		return map[string]any{"ok": err == nil}, err
	case "project-figma":
		enabled := argBoolOrStored(args, "enabled", s.cfg.ProjectFigmaEnabled(project))
		clear, _ := opsArgBool(args, "clearApiKey")
		err := s.cfg.SetProjectFigma(
			project, enabled,
			argStringOrStored(args, "accountLabel", s.cfg.ProjectFigmaAccountLabel(project)),
			argString(args, "apiKey"), clear,
		)
		return map[string]any{"ok": err == nil}, err
	case "project-claude":
		clear, _ := opsArgBool(args, "clearToken")
		err := s.cfg.SetProjectClaudeToken(project, argString(args, "token"), clear)
		return map[string]any{"ok": err == nil}, err
	case "project-secret":
		err := s.cfg.SetProjectSecretBy(project, argString(args, "key"), argString(args, "value"), cmp.Or(p.DisplayName, p.ActorID))
		return map[string]any{"ok": err == nil}, err
	case "project-secret-remove":
		err := s.cfg.RemoveProjectSecret(project, argString(args, "key"))
		return map[string]any{"ok": err == nil}, err
	case "project-secrets-host":
		// Starts a shell on the host, so the page asks for it by itself.
		if _, ok := s.cfg.ProjectPath(project); !ok {
			return nil, errUserMCPNotFound
		}
		return map[string]any{"names": userMCPStringList(s.bot.SecretsSetByHost(context.Background(), project))}, nil
	case "project-github":
		repos := githubReposFromArgs(args)
		if _, ok := args["repos"]; !ok {
			item, _ := s.userMCPProjectConfigItem(project)
			repos = githubReposFromText(item.GitHubReposText)
		}
		// The setter leaves a row it cannot use out, and that would remove the
		// repository someone only mistyped.
		for i, ref := range repos {
			if !ref.Valid() {
				return nil, fmt.Errorf("repository %d is not in the form owner/name", i+1)
			}
		}
		sortGitHubRepos(repos)
		err := s.cfg.SetProjectGitHubRepos(project, repos)
		return map[string]any{"ok": err == nil}, err
	case "project-fetch":
		origin := s.cfg.ProjectGrokOriginSettings(project)
		mins := argIntOrStored(args, "repoFetchIntervalMinutes", s.cfg.ProjectRepoFetchIntervalMinutes(project))
		prefer := argBoolOrStored(args, "preferGrokOrigin", origin.Prefer)
		err := s.cfg.SetProjectRepoFetch(project, mins, prefer, argStringOrStored(args, "grokOriginRepo", origin.Repo))
		return map[string]any{"ok": err == nil}, err
	case "project-agent-mcp":
		on := argBoolOrStored(args, "enabled", s.cfg.ProjectAgentMCPAlways(project))
		err := s.cfg.SetProjectAgentMCPAlways(project, on)
		return map[string]any{"ok": err == nil}, err
	case "project-quick-review":
		on := argBoolOrStored(args, "enabled", s.cfg.ProjectQuickReview(project))
		paths := argStringsOrStored(args, "sensitivePaths", s.cfg.ProjectSensitivePaths(project))
		err := s.cfg.SetProjectQuickReview(project, on, paths)
		return map[string]any{"ok": err == nil}, err
	case "project-checks":
		item, _ := s.userMCPProjectConfigItem(project)
		err := s.cfg.SetProjectChecks(project, argBoolOrStored(args, "enabled", item.Checks), argBoolOrStored(args, "report", item.ChecksReport))
		return map[string]any{"ok": err == nil}, err
	case "deploys":
		if _, ok := args["path"]; !ok {
			return nil, errors.New("path is required")
		}
		if err := s.cfg.SetDeployPath(opsArgStringSlice(args, "path")); err != nil {
			return nil, err
		}
		return map[string]any{"path": userMCPStringList(s.cfg.DeployPathValue())}, nil
	case "checks":
		now := s.cfg.ChecksSettings()
		err := s.cfg.SetChecksSettings(config.ChecksConfig{
			Paused:      argBoolOrStored(args, "paused", now.Paused),
			MaxParallel: argIntOrStored(args, "maxParallel", now.MaxParallel),
			CPUs:        argIntOrStored(args, "cpus", now.CPUs),
			CacheMaxGB:  argIntOrStored(args, "cacheMaxGB", now.CacheMaxGB),
			MinFreeGB:   argIntOrStored(args, "minFreeGB", now.MinFreeGB),
		})
		return map[string]any{"ok": err == nil}, err
	case "github-app":
		return s.setGlobalGitHubApp(args)
	case "project-github-app":
		return s.setProjectGitHubApp(project, args)
	case "github-app-check":
		return s.checkGitHubApp(project)
	case "project-merge":
		on := argBoolOrStored(args, "retestBeforeMerge", s.cfg.ProjectRetestBeforeMerge(project))
		err := s.cfg.SetProjectRetestBeforeMerge(project, on)
		return map[string]any{"ok": err == nil}, err
	case "project-spend-limit":
		return s.setProjectSpendLimit(project, args)
	case "project-repo-worktrees":
		on, _ := opsArgBool(args, "enabled")
		err := s.cfg.SetProjectRepoWorktrees(project, on)
		return map[string]any{"ok": err == nil}, err
	case "project-memory":
		on := argBoolOrStored(args, "enabled", s.cfg.ProjectMemoryEnabled(project))
		err := s.cfg.SetProjectMemory(project, on)
		return map[string]any{"ok": err == nil}, err
	case "project-deploy-enabled":
		on := argBoolOrStored(args, "enabled", s.cfg.ProjectDeployEnabled(project))
		err := s.cfg.SetProjectDeployEnabled(project, on)
		return map[string]any{"ok": err == nil}, err
	case "notify":
		long := argIntOrStored(args, "notifyOnDoneLongMs", s.cfg.NotifyOnDoneLongMsValue())
		err := s.cfg.SetNotifyOnDone(argStringOrStored(args, "notifyOnDone", s.cfg.NotifyOnDoneValue()), long)
		return map[string]any{"ok": err == nil}, err
	case "resume":
		on := argBoolOrStored(args, "enabled", s.cfg.ResumeActiveRunsEnabled())
		err := s.cfg.SetResumeActiveRuns(on)
		return map[string]any{"ok": err == nil}, err
	case "ci":
		on := argBoolOrStored(args, "autoFixCI", s.cfg.AutoFixCIEnabled())
		max := argIntOrStored(args, "autoFixCIMax", s.cfg.AutoFixCIMaxAttempts())
		err := s.cfg.SetAutoFixCI(on, max)
		return map[string]any{"ok": err == nil}, err
	case "pr-links":
		err := s.cfg.SetDiscordPRLink(argStringOrStored(args, "discordPRLink", s.cfg.DiscordPRLinkValue()))
		return map[string]any{"ok": err == nil}, err
	case "worktrees":
		days := argIntOrStored(args, "worktreeIdleTTLDays", s.cfg.WorktreeIdleTTLDaysValue())
		term := argIntOrStored(args, "terminalSessionTTLDays", s.cfg.TerminalSessionTTLDaysValue())
		err := s.cfg.SetWorktreeSettings(days, argStringOrStored(args, "worktreeDir", s.cfg.WorktreeDirValue()), term)
		return map[string]any{"ok": err == nil}, err
	case "board":
		days := argIntOrStored(args, "boardStaleDays", s.cfg.BoardStaleDaysValue())
		err := s.cfg.SetBoardSettings(days, argStringOrStored(args, "boardDigestChannel", s.cfg.BoardDigestChannelValue()))
		return map[string]any{"ok": err == nil}, err
	case "project-sla":
		targets, err := slaTargetsFromArgs(args)
		if err == nil {
			err = s.cfg.SetProjectSLA(project, targets)
		}
		return map[string]any{"ok": err == nil}, err
	case "project-errors-deploys-generate-token":
		return s.userAPIGenerateDeploysErrorsToken(p, project, args)
	case "project-errors-gcp":
		item, _ := s.userMCPProjectConfigItem(project)
		enabled := argBoolOrStored(args, "enabled", item.GCPErrorsEnabled)
		err := s.cfg.SetProjectErrorsGCP(
			project, enabled,
			argStringOrStored(args, "projectId", item.GCPProjectID),
			argStringOrStored(args, "projectNumber", item.GCPProjectNumber),
			argStringOrStored(args, "credentialsFile", item.GCPCredentialsFile),
			argStringOrStored(args, "service", item.GCPService),
		)
		return map[string]any{"ok": err == nil}, err
	case "project-errors-watch":
		w := s.cfg.ProjectErrorWatch(project)
		on, limit := argBoolOrStored(args, "enabled", w.Enabled), w.Limit()
		if n, ok := browseArgInt(args, "dailyLimit"); ok {
			limit = n
		}
		if on {
			if s.bot.ErrorWatch() == nil || !s.cfg.FeatureStartSessions() {
				return nil, errors.New("the error watch needs web login and the feature to start sessions")
			}
			if !s.cfg.ResolveCapabilities(project, p.ActorID).CanShip() {
				return nil, errors.New("the error watch runs with your access, and your role on this project does not include starting work that ships")
			}
		}
		err := s.cfg.SetProjectErrorWatch(project, on, limit, p.ActorID, p.DisplayName, time.Now())
		return map[string]any{"ok": err == nil}, err
	case "project-errors-watch-workflow":
		err := s.setActionsDeploy(userMCPCtx(), project, args)
		return map[string]any{"ok": err == nil}, err
	case "project-errors-watch-workflow-remove":
		d, err := s.actionsDeployArgs(userMCPCtx(), project, args)
		if err == nil {
			err = s.cfg.RemoveActionsDeploy(project, d)
		}
		return map[string]any{"ok": err == nil}, err
	case "project-errors-watch-workflows":
		return s.listActionsWorkflows(userMCPCtx(), project)
	case "project-errors-sentry":
		item, _ := s.userMCPProjectConfigItem(project)
		enabled := argBoolOrStored(args, "enabled", item.SentryEnabled)
		clear, _ := opsArgBool(args, "clearToken")
		err := s.cfg.SetProjectErrorsSentry(
			project, enabled,
			argStringOrStored(args, "org", item.SentryOrg),
			argStringOrStored(args, "sentryProject", item.SentryProject),
			argString(args, "authToken"),
			argStringOrStored(args, "baseURL", item.SentryBaseURL),
			clear,
		)
		return map[string]any{"ok": err == nil}, err
	case "project-errors-deploys":
		item, _ := s.userMCPProjectConfigItem(project)
		enabled := argBoolOrStored(args, "enabled", item.DeploysErrorsEnabled)
		clear, _ := opsArgBool(args, "clearToken")
		err := s.cfg.SetProjectErrorsDeploys(
			project, enabled,
			argStringOrStored(args, "deploysProject", item.DeploysErrorsProject),
			argStringOrStored(args, "location", item.DeploysErrorsLocation),
			argStringOrStored(args, "deployment", item.DeploysErrorsName),
			argString(args, "apiToken"),
			clear,
		)
		return map[string]any{"ok": err == nil}, err
	case "project-storage":
		// Same actions as POST /config/projects/storage: save (default), disable, clear.
		// Empty identity on save is still rejected; clear re-inherits or unlinks.
		action := strings.ToLower(strings.TrimSpace(argString(args, "action")))
		if action == "" {
			action = "save"
		}
		var err error
		switch action {
		case "clear":
			err = s.cfg.ClearProjectStorage(project)
		case "disable":
			err = s.cfg.SetProjectStorageDisabled(project)
		case "save":
			item, _ := s.userMCPProjectConfigItem(project)
			err = s.cfg.SetProjectStorage(project, storageInputFromArgs(args, config.StorageInput{
				Backend: item.StorageBackend, GCSBucket: item.StorageBucket, Prefix: item.StoragePrefix,
				DriveFolderID: item.StorageDriveFolderID, CredentialsFile: item.StorageCredentialsFile,
			}))
		default:
			err = fmt.Errorf("unknown storage action %q", action)
		}
		return map[string]any{"ok": err == nil, "action": action}, err
	case "project-discord":
		// Same write as POST /config/projects/channel: preferred channel + project guild.
		// Channel map/unmap stay on channel-add / channel-remove.
		item, ok := s.userMCPProjectConfigItem(project)
		if !ok {
			return nil, fmt.Errorf("project %q not found", project)
		}
		channelID := argStringOrStored(args, "channelId", item.DiscordChannelID)
		guildID := argStringOrStored(args, "guildId", item.DiscordGuildID)
		err := s.cfg.SetProjectDiscord(project, channelID, guildID)
		return map[string]any{"ok": err == nil}, err
	case "storage":
		snap := s.cfg.Snapshot()
		err := s.cfg.SetGlobalStorage(storageInputFromArgs(args, config.StorageInput{
			Backend: snap.StorageBackend, GCSBucket: snap.StorageBucket, Prefix: snap.StoragePrefix,
			DriveFolderID: snap.StorageDriveFolderID, CredentialsFile: snap.StorageCredentialsFile,
		}))
		return map[string]any{"ok": err == nil}, err
	case "project-deploy-env":
		envName := argString(args, "env")
		pol := config.DeployEnvPolicy{}
		if stored, ok := s.cfg.ProjectDeployEnv(project, envName); ok {
			pol.RequireCapability = stored.RequireCapability
			pol.AllowedRefs = slices.Clone(stored.AllowedRefs)
			pol.StepTimeoutMaxMs = stored.StepTimeoutMaxMs
		}
		if _, ok := args["requireCapability"]; ok {
			pol.RequireCapability = argString(args, "requireCapability")
		}
		if _, ok := args["allowedRefs"]; ok {
			pol.AllowedRefs = opsArgStringSlice(args, "allowedRefs")
		}
		if _, ok := args["stepTimeoutMaxMs"]; ok {
			if n, ok := opsArgInt(args, "stepTimeoutMaxMs"); ok && n > 0 {
				pol.StepTimeoutMaxMs = new(n)
			} else {
				pol.StepTimeoutMaxMs = nil
			}
		}
		err := s.cfg.SetProjectDeployEnvPolicy(project, envName, pol)
		return map[string]any{"ok": err == nil}, err
	case "project-deploy-env-remove":
		err := s.cfg.RemoveProjectDeployEnv(project, argString(args, "env"))
		return map[string]any{"ok": err == nil}, err
	case "project-deploy-var":
		envName, key := argString(args, "env"), argString(args, "key")
		secret := false
		if stored, ok := s.cfg.ProjectDeployEnv(project, envName); ok {
			secret = stored.IsSecretKey(key)
		}
		secret = argBoolOrStored(args, "secret", secret)
		err := s.cfg.SetProjectDeployEnvVar(project, envName, key, argString(args, "value"), secret)
		return map[string]any{"ok": err == nil}, err
	case "project-deploy-var-remove":
		err := s.cfg.RemoveProjectDeployEnvVar(project, argString(args, "env"), argString(args, "key"))
		return map[string]any{"ok": err == nil}, err
	case "project-actions-rule":
		rule := config.ActionsDispatchRule{
			Repo: argString(args, "repo"), Workflow: argString(args, "workflow"), Branches: opsArgStringSlice(args, "branches"),
		}
		if _, ok := args["branches"]; !ok {
			item, _ := s.userMCPProjectConfigItem(project)
			for _, stored := range item.ActionsRules {
				if strings.EqualFold(stored.Repo, rule.Repo) && strings.EqualFold(stored.Workflow, rule.Workflow) {
					rule.Branches = slices.Clone(stored.Branches)
					break
				}
			}
		}
		err := s.cfg.SetProjectActionsRule(project, rule)
		return map[string]any{"ok": err == nil}, err
	case "project-actions-rule-remove":
		err := s.cfg.RemoveProjectActionsRule(project, argString(args, "repo"), argString(args, "workflow"))
		return map[string]any{"ok": err == nil}, err
	case "agent":
		snap := s.cfg.Snapshot()
		auto, err := s.autoModelArgs(args)
		if err != nil {
			return nil, err
		}
		err = s.cfg.SetAgentSettings(config.AgentSettings{
			QuickReviewModel:   argStringOrStored(args, "quickReviewModel", snap.QuickReviewModel),
			QuickReviewBackups: argStringsOrStored(args, "quickReviewBackupModels", snap.QuickReviewBackupModels),

			Auto:                auto,
			Model:               argStringOrStored(args, "model", snap.Model),
			SummarizeModel:      argStringOrStored(args, "summarizeModel", snap.SummarizeModel),
			ReviewModel:         argStringOrStored(args, "reviewModel", snap.ReviewModel),
			AskModel:            argStringOrStored(args, "askModel", snap.AskModel),
			SummarizeBackups:    argStringsOrStored(args, "summarizeBackupModels", snap.SummarizeBackupModels),
			ReviewBackups:       argStringsOrStored(args, "reviewBackupModels", snap.ReviewBackupModels),
			AskBackups:          argStringsOrStored(args, "askBackupModels", snap.AskBackupModels),
			ProjectAgentModel:   argStringOrStored(args, "projectAgentModel", snap.ProjectAgentModel),
			ProjectAgentCompact: argIntOrStored(args, "projectAgentCompactTokens", snap.ProjectAgentCompactTokens),

			GrokBin:   argStringOrStored(args, "grokBin", snap.GrokBin),
			ClaudeBin: argStringOrStored(args, "claudeBin", snap.ClaudeBin),
			AgyBin:    argStringOrStored(args, "agyBin", snap.AgyBin),
		})
		return map[string]any{"ok": err == nil}, err
	case "models":
		disabled := opsArgStringSlice(args, "disabled")
		if _, ok := args["disabled"]; !ok {
			disabled = s.cfg.DisabledModelNames()
		}
		err := s.cfg.SetDisabledModels(disabled)
		return map[string]any{"ok": err == nil}, err
	case "model-list":
		return s.listProgramModels(args)
	case "model-test":
		return s.testModels(args)
	case "model-add":
		return s.addModels(args)
	case "model-remove":
		return s.removeModels(args)
	case "risky":
		snap := s.cfg.Snapshot()
		useDefault := argBoolOrStored(args, "useDefault", snap.RiskyPathUseDefault)
		err := s.cfg.SetRiskyPathGlobsFromText(argStringOrStored(args, "globs", snap.RiskyPathGlobsText), useDefault)
		return map[string]any{"ok": err == nil}, err
	case "model-rates":
		if _, ok := args["rates"]; !ok {
			err := errors.New("rates is required")
			s.auditUserP(p, audit.ActionConfigSettings, err, map[string]any{"section": "modelRates"})
			return nil, err
		}
		rates, err := modelRatesFromArgs(args)
		if err == nil {
			err = s.cfg.SetModelRates(rates)
		}
		s.auditUserP(p, audit.ActionConfigSettings, err, map[string]any{"section": "modelRates"})
		if err != nil {
			return nil, err
		}
		s.bot.CheckSpendLimits()
		return map[string]any{"ok": true, "modelRates": s.cfg.ModelRatesCopy()}, nil
	case "model-rates/official":
		cat, err := config.FetchOfficialRates(context.Background(), s.officialRateHTTP, s.officialRateURLs)
		if err != nil {
			s.auditUserP(p, audit.ActionConfigSettings, err, map[string]any{"section": "modelRates.official"})
			return nil, err
		}
		res, err := s.cfg.ApplyOfficialRates(cat)
		s.auditUserP(p, audit.ActionConfigSettings, err, map[string]any{
			"section": "modelRates.official", "updated": len(res.Updated), "unmatched": len(res.Unmatched),
		})
		if err != nil {
			return nil, err
		}
		s.bot.CheckSpendLimits()
		return map[string]any{
			"ok": true, "updated": res.Updated, "unmatched": res.Unmatched,
			"sources": res.Sources, "errors": res.Errors, "modelRates": s.cfg.ModelRatesCopy(),
		}, nil
	default:
		return nil, fmt.Errorf("unknown config action %q", action)
	}
}

func cmpOr(a, b string) string {
	if strings.TrimSpace(a) != "" {
		return a
	}
	return b
}

func (s *Server) userAPIConfigSkills(w http.ResponseWriter, r *http.Request, p userMCPPrincipal) {
	if err := s.userMCPRequireAdmin(p); err != nil {
		writeUserAPIError(w, http.StatusForbidden, "forbidden", "forbidden")
		return
	}
	rows := make([]map[string]any, 0)
	for _, sk := range s.listInstalledSkills() {
		rows = append(rows, map[string]any{
			"name": sk.Name, "description": sk.Description, "source": sk.Source,
		})
	}
	writeUserAPIJSON(w, http.StatusOK, map[string]any{"skills": rows})
}

// slaTargetsFromArgs refuses a deadline that is not a number: left out, it
// would clear the target that is there.
func slaTargetsFromArgs(args map[string]any) (map[string]config.SLATarget, error) {
	raw, _ := args["sla"].(map[string]any)
	out := map[string]config.SLATarget{}
	for sev, v := range raw {
		m, _ := v.(map[string]any)
		if m == nil {
			continue
		}
		minutes := func(key string) (*int, error) {
			if v := m[key]; v == nil || v == "" {
				return nil, nil
			}
			n, ok := opsArgInt(m, key)
			if !ok {
				return nil, fmt.Errorf("%s: %s is not a number of minutes", sev, key)
			}
			return new(n), nil
		}
		first, err := minutes("firstResponseMinutes")
		if err != nil {
			return nil, err
		}
		resolution, err := minutes("resolutionMinutes")
		if err != nil {
			return nil, err
		}
		out[sev] = config.SLATarget{FirstResponseMinutes: first, ResolutionMinutes: resolution}
	}
	return out, nil
}

// modelRatesFromArgs reads the whole rate table. A figure that is not a price is
// an error: this replaces the table, so a dropped one would delete the stored
// rate and turn off its dollars.
func modelRatesFromArgs(args map[string]any) (map[string]config.ModelRate, error) {
	raw, ok := args["rates"].(map[string]any)
	if !ok {
		return nil, errors.New("rates must be an object")
	}
	out := map[string]config.ModelRate{}
	for name, v := range raw {
		if v == nil {
			continue
		}
		m, ok := v.(map[string]any)
		if !ok {
			return nil, fmt.Errorf("%s: rate must be an object", name)
		}
		var r config.ModelRate
		for _, f := range []struct {
			key string
			dst **float64
		}{
			{"inputPerMTok", &r.InputPerMTok},
			{"outputPerMTok", &r.OutputPerMTok},
			{"cacheReadPerMTok", &r.CacheReadPerMTok},
			{"cacheWritePerMTok", &r.CacheWritePerMTok},
		} {
			val, ok := m[f.key]
			if !ok || val == nil {
				continue
			}
			n, ok := val.(float64)
			if !ok || n < 0 {
				return nil, fmt.Errorf("%s %s must be a number, zero or more", name, f.key)
			}
			*f.dst = new(n)
		}
		out[name] = r
	}
	return out, nil
}

// argStringOrStored keeps the stored value when the JSON key is omitted.
// An explicit empty string still clears the field.
// autoModelArgs is the stored Auto settings with the submitted keys written over
// them. Nil means none was submitted.
func (s *Server) autoModelArgs(args map[string]any) (*config.AutoModel, error) {
	auto := s.cfg.AutoModelSettings()
	found := false
	has := func(key string) bool {
		_, ok := args[key]
		found = found || ok
		return ok
	}
	if has("autoClassifierModel") {
		auto.ClassifierModel = argString(args, "autoClassifierModel")
	}
	for _, l := range []struct {
		key  string
		list *[]string
	}{{"autoLight", &auto.Light}, {"autoStandard", &auto.Standard}, {"autoHard", &auto.Hard}} {
		if has(l.key) {
			*l.list = opsArgStringSlice(args, l.key)
		}
	}
	if has("autoMaxUsedPercent") {
		n, ok := opsArgInt(args, "autoMaxUsedPercent")
		if !ok {
			return nil, errors.New("autoMaxUsedPercent must be a whole number")
		}
		auto.MaxUsedPercent = new(n)
	}
	if !found {
		return nil, nil
	}
	return &auto, nil
}

func argStringOrStored(args map[string]any, key, stored string) string {
	if args == nil {
		return stored
	}
	if _, ok := args[key]; !ok {
		return stored
	}
	return argString(args, key)
}

func argStringsOrStored(args map[string]any, key string, stored []string) []string {
	if _, ok := args[key]; !ok {
		return stored
	}
	return opsArgStringSlice(args, key)
}

func argIntOrStored(args map[string]any, key string, stored int) int {
	if n, ok := opsArgInt(args, key); ok {
		return n
	}
	return stored
}

func argBoolOrStored(args map[string]any, key string, stored bool) bool {
	if v, ok := opsArgBool(args, key); ok {
		return v
	}
	return stored
}

func argStringSliceOrStored(args map[string]any, key string, stored []string) []string {
	if args == nil {
		return slices.Clone(stored)
	}
	if _, ok := args[key]; !ok {
		return slices.Clone(stored)
	}
	return opsArgStringSlice(args, key)
}

func storageInputFromArgs(args map[string]any, stored config.StorageInput) config.StorageInput {
	return config.StorageInput{
		Backend:         argStringOrStored(args, "backend", stored.Backend),
		GCSBucket:       argStringOrStored(args, "gcsBucket", stored.GCSBucket),
		Prefix:          argStringOrStored(args, "prefix", stored.Prefix),
		DriveFolderID:   argStringOrStored(args, "driveFolderId", stored.DriveFolderID),
		CredentialsFile: argStringOrStored(args, "credentialsFile", stored.CredentialsFile),
	}
}

func githubReposFromText(text string) []config.GitHubRepoRef {
	var out []config.GitHubRepoRef
	for _, line := range strings.Split(text, "\n") {
		owner, repo, ok := strings.Cut(strings.TrimSpace(line), "/")
		if !ok || owner == "" || repo == "" {
			continue
		}
		out = append(out, config.GitHubRepoRef{Owner: owner, Repo: repo})
	}
	return out
}

func githubReposFromArgs(args map[string]any) []config.GitHubRepoRef {
	raw, _ := args["repos"].([]any)
	var out []config.GitHubRepoRef
	for _, item := range raw {
		m, _ := item.(map[string]any)
		out = append(out, config.GitHubRepoRef{Owner: argString(m, "owner"), Repo: argString(m, "repo")})
	}
	return out
}

func (s *Server) userAPIGenerateDeploysErrorsToken(p userMCPPrincipal, project string, args map[string]any) (map[string]any, error) {
	if project == "" {
		return nil, errors.New("project name is required")
	}
	if _, ok := s.cfg.ProjectPath(project); !ok {
		return nil, errUserMCPNotFound
	}
	item, _ := s.userMCPProjectConfigItem(project)
	enabled := argBoolOrStored(args, "enabled", item.DeploysErrorsEnabled)
	deploysProject := strings.TrimSpace(argStringOrStored(args, "deploysProject", item.DeploysErrorsProject))
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	tok, err := deploys.GenerateToken(ctx, s.deploysCLI, deploysProject)
	if err != nil {
		s.auditUserP(p, audit.ActionConfigGenerateErrorsDeploysToken, err, map[string]any{
			"name": project, "deploysProject": deploysProject,
		})
		return nil, err
	}
	err = s.cfg.SetProjectErrorsDeploys(
		project, enabled, deploysProject,
		argStringOrStored(args, "location", item.DeploysErrorsLocation),
		argStringOrStored(args, "deployment", item.DeploysErrorsName),
		tok.Value, false,
	)
	detail := map[string]any{"name": project, "enabled": enabled, "deploysProject": deploysProject}
	if !tok.ExpiresAt.IsZero() {
		detail["expiresAt"] = tok.ExpiresAt.UTC().Format(time.RFC3339)
	}
	s.auditUserP(p, audit.ActionConfigGenerateErrorsDeploysToken, err, detail)
	if err != nil {
		return nil, err
	}
	out := map[string]any{"ok": true, "project": project, "deploysAPITokenSet": true}
	if !tok.ExpiresAt.IsZero() {
		out["expiresAt"] = tok.ExpiresAt.UTC().Format(time.RFC3339)
	}
	return out, nil
}

// listInstalledSkills inventories user/bundled/project skill packages the
// coding CLIs typically load. Pure filesystem read — no agent exec.
func (s *Server) listInstalledSkills() []skills.Info {
	projects := map[string]string{}
	if s.cfg != nil {
		for _, p := range s.cfg.Snapshot().Projects {
			if p.Name == "" || p.Path == "" {
				continue
			}
			projects[p.Name] = p.Path
			if dir, ok := s.cfg.ProjectPath(p.Name); ok {
				projects[p.Name] = dir
			}
		}
	}
	return skills.List(skills.ListOpts{Projects: projects})
}

func mediaTypeOnly(ctype string) string {
	ct := strings.ToLower(strings.TrimSpace(ctype))
	if i := strings.IndexByte(ct, ';'); i >= 0 {
		ct = strings.TrimSpace(ct[:i])
	}
	return ct
}
