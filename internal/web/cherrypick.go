package web

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"sync"
	"unicode/utf8"

	"github.com/acoshift/grokwork/internal/audit"
	"github.com/acoshift/grokwork/internal/config"
	"github.com/acoshift/grokwork/internal/gitworktree"
)

func jobAllowsPath(ctx context.Context, j gitworktree.Job, path string) bool {
	path = strings.TrimSpace(path)
	if path == "" {
		return false
	}
	if slices.Contains(j.Files, path) {
		return true
	}
	cur, err := gitworktree.ConflictedFiles(ctx, j.Checkout)
	return err == nil && slices.Contains(cur, path)
}

// continueCherryPick applies the resolved files and saves where the job got to.
// A *gitworktree.ConflictError means the next commit stopped too. The job stays
// open when the person can still finish it here: files left unresolved, or a
// target branch that moved.
func (s *Server) continueCherryPick(ctx context.Context, j gitworktree.Job) (gitworktree.Job, gitworktree.CherryPickResult, error) {
	after := j.Remaining
	if len(after) > 0 && strings.TrimSpace(after[0]) == strings.TrimSpace(j.Current) {
		after = after[1:]
	}
	res, err := gitworktree.ContinueCherryPick(ctx, gitworktree.ContinueOpts{
		Repo:         j.RepoPath,
		Checkout:     j.Checkout,
		Target:       j.Target,
		FromSHA:      j.FromSHA,
		Current:      j.Current,
		AfterCurrent: after,
		Files:        j.Files,
	})
	if cerr, ok := errors.AsType[*gitworktree.ConflictError](err); ok {
		j.Picked = append(j.Picked, res.Picked...)
		j.Current = cerr.SHA
		j.Remaining = cerr.Remaining
		j.Files = cerr.Files
		j.Status = gitworktree.JobStatusConflict
		_ = gitworktree.SaveJob(s.cfg.DataDir, j)
		return j, res, err
	}
	if err != nil {
		if !errors.Is(err, gitworktree.ErrTargetMoved) &&
			!errors.Is(err, gitworktree.ErrUnresolvedConflicts) &&
			!gitworktree.SequencerLive(ctx, j.Checkout) {
			j.Status = gitworktree.JobStatusFailed
			j.Error = err.Error()
			_ = gitworktree.SaveJob(s.cfg.DataDir, j)
		}
		return j, res, err
	}
	j.Status = gitworktree.JobStatusPushed
	j.Picked = append(j.Picked, res.Picked...)
	j.Skipped = append(j.Skipped, res.Skipped...)
	_ = gitworktree.SaveJob(s.cfg.DataDir, j)
	return j, res, nil
}

func cherryPickNonce() string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "cp_" + strings.Repeat("0", 32)
	}
	return "cp_" + hex.EncodeToString(b[:])
}

// gitRefusal is a refusal the JSON API answers with its own status. The user MCP
// returns only text, so mcp can name the tool to call instead.
type gitRefusal struct {
	status int
	code   string
	msg    string
	mcp    string
}

func (e *gitRefusal) Error() string { return e.msg }

func badGitRequest(msg, mcp string) error {
	return &gitRefusal{status: http.StatusBadRequest, code: "invalid_request", msg: msg, mcp: mcp}
}

func (s *Server) writeGitResult(w http.ResponseWriter, err error, out map[string]any) {
	if ref, ok := errors.AsType[*gitRefusal](err); ok {
		writeUserAPIError(w, ref.status, ref.code, ref.msg)
		return
	}
	s.writeUserAPIResult(w, err, out)
}

func (s *Server) loadCherryPickJob(p userMCPPrincipal, project, id string) (gitworktree.Job, error) {
	if err := s.userMCPBrowseEnsureProject(p, project); err != nil {
		return gitworktree.Job{}, err
	}
	j, err := gitworktree.LoadJob(s.cfg.DataDir, id)
	if err != nil || j.Project != project {
		return gitworktree.Job{}, errUserMCPNotFound
	}
	return j, nil
}

func cherryPickJobJSON(ctx context.Context, j gitworktree.Job) map[string]any {
	files := j.Files
	if cur, err := gitworktree.ConflictedFiles(ctx, j.Checkout); err == nil && len(cur) > 0 {
		files = cur
	}
	views := make([]map[string]any, 0, len(files))
	for _, path := range files {
		fv := map[string]any{"path": path}
		raw, readErr := gitworktree.ReadWorkingFile(j.Checkout, path, cherryPickFileLimit)
		if readErr != nil && strings.Contains(readErr.Error(), "too large") {
			fv["tooBig"] = true
		} else if readErr == nil {
			if !utf8.Valid(raw) || strings.Contains(string(raw), "\x00") {
				fv["binary"] = true
			} else {
				fv["content"] = string(raw)
			}
		}
		views = append(views, fv)
	}
	return map[string]any{
		"id": j.ID, "project": j.Project, "target": j.Target, "status": j.Status,
		"files": views, "current": j.Current,
		"picked": len(j.Picked), "remaining": len(j.Remaining), "error": audit.ScrubPaths(j.Error),
	}
}

// cherryPickFileLimit is the largest file a continue accepts.
const cherryPickFileLimit = 512 << 10

// editableCherryPickJob loads a job for someone who may change it. A refusal is
// audited under action.
func (s *Server) editableCherryPickJob(p userMCPPrincipal, project, id, action string) (gitworktree.Job, error) {
	j, err := s.loadCherryPickJob(p, project, id)
	if err != nil {
		return gitworktree.Job{}, err
	}
	if !config.RoleAtLeast(p.Role, config.WebRoleMember) || !s.cfg.ResolveCapabilities(project, p.ActorID).CanShip() {
		s.auditUserP(p, action, errors.New("not allowed to cherry-pick for this project"), map[string]any{"project": project, "job": id})
		return gitworktree.Job{}, errUserMCPForbidden
	}
	return j, nil
}

func (s *Server) openCherryPickJob(p userMCPPrincipal, project, id, action string) (gitworktree.Job, error) {
	j, err := s.editableCherryPickJob(p, project, id, action)
	if err == nil && !j.Open() {
		return gitworktree.Job{}, errCherryPickClosed(j)
	}
	return j, err
}

func errCherryPickClosed(j gitworktree.Job) error {
	const msg = "cherry-pick is no longer in conflict"
	return &gitRefusal{status: http.StatusConflict, code: "conflict", msg: msg, mcp: msg + ": its status is " + j.Status}
}

var cherryPickJobLocks sync.Map // job id to *sync.Mutex

// lockCherryPickJob keeps two calls off one job and reads it again. Without it a
// repeated continue finds the checkout gone and marks a pushed job failed.
func (s *Server) lockCherryPickJob(j gitworktree.Job) (gitworktree.Job, func(), error) {
	v, _ := cherryPickJobLocks.LoadOrStore(j.ID, new(sync.Mutex))
	mu := v.(*sync.Mutex)
	mu.Lock()
	cur, err := gitworktree.LoadJob(s.cfg.DataDir, j.ID)
	if err != nil {
		mu.Unlock()
		return j, nil, errUserMCPNotFound
	}
	return cur, mu.Unlock, nil
}

// resolveCherryPickFile writes one conflicted file: a side of the conflict, or
// content when side is empty. It does not stage it.
func (s *Server) resolveCherryPickFile(ctx context.Context, j gitworktree.Job, path, side, content string) error {
	j, unlock, err := s.lockCherryPickJob(j)
	if err != nil {
		return err
	}
	defer unlock()
	if !j.Open() {
		return errCherryPickClosed(j)
	}
	path = strings.TrimSpace(path)
	if !jobAllowsPath(ctx, j, path) {
		return badGitRequest("unknown conflict path", "unknown conflict path: use a path from the files of cherrypick_get")
	}
	if side != "" {
		return gitworktree.CheckoutConflictSide(ctx, j.Checkout, path, side)
	}
	return gitworktree.WriteWorkingFile(j.Checkout, path, []byte(content))
}

// continueCherryPickJob is continueCherryPick for a caller: checked and audited.
// A *gitworktree.ConflictError means the next commit stopped too.
func (s *Server) continueCherryPickJob(ctx context.Context, p userMCPPrincipal, project, id string) (gitworktree.Job, gitworktree.CherryPickResult, error) {
	j, err := s.openCherryPickJob(p, project, id, audit.ActionGitCherryPickContinue)
	if err != nil {
		return j, gitworktree.CherryPickResult{}, err
	}
	j, unlock, err := s.lockCherryPickJob(j)
	if err != nil {
		return j, gitworktree.CherryPickResult{}, err
	}
	defer unlock()
	if !j.Open() {
		return j, gitworktree.CherryPickResult{}, errCherryPickClosed(j)
	}
	j, res, err := s.continueCherryPick(ctx, j)
	auditErr := err
	if _, ok := errors.AsType[*gitworktree.ConflictError](err); ok {
		auditErr = nil
	}
	s.auditUserP(p, audit.ActionGitCherryPickContinue, auditErr, map[string]any{"project": j.Project, "job": j.ID, "target": j.Target})
	return j, res, err
}

func (s *Server) abortCherryPickJob(ctx context.Context, p userMCPPrincipal, project, id string) (gitworktree.Job, error) {
	j, err := s.editableCherryPickJob(p, project, id, audit.ActionGitCherryPickAbort)
	if err != nil {
		return j, err
	}
	j, unlock, err := s.lockCherryPickJob(j)
	if err != nil {
		return j, err
	}
	defer unlock()
	// A failed job still has its checkout, so it can be aborted too.
	if !j.Open() && j.Status != gitworktree.JobStatusFailed {
		return j, errCherryPickClosed(j)
	}
	abortErr := gitworktree.AbortCherryPick(ctx, j.RepoPath, j.Checkout)
	j.Status = gitworktree.JobStatusAborted
	if abortErr != nil {
		j.Error = abortErr.Error()
	}
	_ = gitworktree.SaveJob(s.cfg.DataDir, j)
	s.auditUserP(p, audit.ActionGitCherryPickAbort, abortErr, map[string]any{"project": j.Project, "job": j.ID})
	return j, abortErr
}

// forcePushTarget points an allowlisted target branch at one commit. The caller
// checks the web role. expectedTargetSha in args is the commit the target must be
// at; needExpected refuses a call without it.
func (s *Server) forcePushTarget(ctx context.Context, p userMCPPrincipal, project string, args map[string]any, needExpected bool) (map[string]any, error) {
	if err := s.userMCPBrowseEnsureProject(p, project); err != nil {
		return nil, err
	}
	target := strings.TrimSpace(argString(args, "target"))
	detail := map[string]any{"project": project, "target": target}
	refuse := func(err error) (map[string]any, error) {
		s.auditUserP(p, audit.ActionGitForcePush, err, detail)
		return nil, err
	}
	if !s.cfg.ResolveCapabilities(project, p.ActorID).CanShip() {
		_, _ = refuse(errors.New("not allowed to force-push for this project"))
		return nil, errUserMCPForbidden
	}
	if !s.cfg.ProjectForcePushTargets(project) {
		return refuse(badGitRequest("this project cherry-picks onto target branches; use Cherry-pick",
			"this project cherry-picks onto target branches; use commits_cherrypick"))
	}
	sha := strings.TrimSpace(argString(args, "sha"))
	if sha == "" {
		if shas := opsArgStringSlice(args, "shas"); len(shas) == 1 {
			sha = shas[0]
		}
	}
	if sha == "" {
		return refuse(badGitRequest("force-push requires exactly one commit", ""))
	}
	expected := strings.TrimSpace(argString(args, "expectedTargetSha"))
	if (needExpected || expected != "") && (len(expected) != 40 || !gitworktree.IsHexSHA(expected)) {
		return refuse(badGitRequest("expectedTargetSha must be the full 40-character commit the target branch points at now",
			"expectedTargetSha must be the full 40-character commit the target branch points at now: see targetBranches in commits_list"))
	}
	active, cwd, err := s.userMCPOpsRepo(p, project, argString(args, "owner"), argString(args, "repo"))
	if err != nil {
		return refuse(err)
	}
	detail["owner"], detail["repo"] = active.Owner, active.Repo
	if target == "" || !slices.Contains(s.userMCPCherryPickTargets(project, cwd), target) {
		return refuse(badGitRequest("force-push target is not allowlisted", ""))
	}
	// Moving the branch now would strand the conflict someone is resolving on it.
	// An error, not a result with a job id: the iOS app reads any 200 as a push.
	if open, ok := gitworktree.OpenJobForTarget(s.cfg.DataDir, project, cwd, target); ok {
		detail["job"] = open.ID
		return refuse(&gitRefusal{
			status: http.StatusConflict, code: "conflict",
			msg: fmt.Sprintf("%s has an unresolved cherry-pick; finish or abort it first", target),
			mcp: fmt.Sprintf("%s has an unresolved cherry-pick, %s; finish it with cherrypick_continue or stop it with cherrypick_abort first", target, open.ID),
		})
	}
	res, err := gitworktree.ForcePush(ctx, gitworktree.ForcePushOpts{
		Repo: cwd, Target: target, SHA: sha, PreferredPrimary: s.cfg.ProjectPrimaryBranch(project), ExpectFrom: expected,
	})
	detail["from"], detail["to"] = shortSHA(res.FromSHA), shortSHA(res.ToSHA)
	detail["noop"], detail["forced"], detail["created"] = res.Noop, res.Forced, res.Created
	s.auditUserP(p, audit.ActionGitForcePush, err, detail)
	if err != nil {
		return nil, err
	}
	return map[string]any{
		"ok": true, "project": project, "target": target, "from": res.FromSHA, "to": res.ToSHA,
		"noop": res.Noop, "forced": res.Forced, "created": res.Created,
	}, nil
}
