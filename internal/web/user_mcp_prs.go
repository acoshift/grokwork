package web

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/acoshift/grokwork/internal/audit"
	"github.com/acoshift/grokwork/internal/bot"
	"github.com/acoshift/grokwork/internal/checks"
	"github.com/acoshift/grokwork/internal/config"
	"github.com/acoshift/grokwork/internal/errwatch"
	"github.com/acoshift/grokwork/internal/ghpr"
	"github.com/acoshift/grokwork/internal/gitworktree"
	"github.com/acoshift/grokwork/internal/reviewstore"
	"github.com/acoshift/grokwork/internal/sessionstore"
	"github.com/acoshift/grokwork/internal/usermcp"
)

// callUserMCPPRs handles pull-request tools including merge.
func (s *Server) callUserMCPPRs(p userMCPPrincipal, name string, args map[string]any) (any, error, bool) {
	switch name {
	case usermcp.ToolPRGet:
		out, err := s.userMCPPRGet(p, args)
		return out, err, true
	case usermcp.ToolPRDiff:
		out, err := s.userMCPPRDiff(p, args)
		return out, err, true
	case usermcp.ToolPRComment:
		out, err := s.userMCPPRComment(p, args)
		return out, err, true
	case usermcp.ToolPRClose:
		out, err := s.userMCPPRClose(p, args)
		return out, err, true
	case usermcp.ToolPRTeamReview:
		out, err := s.userMCPPRTeamReview(p, args)
		return out, err, true
	case usermcp.ToolPRGitHubReview:
		out, err := s.userMCPPRGitHubReview(p, args)
		return out, err, true
	case usermcp.ToolPRReviewRequest:
		out, err := s.userMCPPRReviewRequest(p, args)
		return out, err, true
	case usermcp.ToolPRReviewRequestCancel:
		out, err := s.userMCPPRReviewRequestCancel(p, args)
		return out, err, true
	case usermcp.ToolPRAddressCI:
		out, err := s.userMCPPRAddressCI(p, args)
		return out, err, true
	case usermcp.ToolPRAddressReview:
		out, err := s.userMCPPRAddressReview(p, args)
		return out, err, true
	case usermcp.ToolPRFixFindings:
		out, err := s.userMCPPRFixFindings(p, args)
		return out, err, true
	case usermcp.ToolPRQuickReview:
		out, err := s.userMCPPRQuickReview(p, args)
		return out, err, true
	case usermcp.ToolPRAgentReview:
		out, err := s.userMCPPRAgentReview(p, args)
		return out, err, true
	case usermcp.ToolPRAsk:
		out, err := s.userMCPPRAsk(p, args)
		return out, err, true
	case usermcp.ToolPRResolveConflicts:
		out, err := s.userMCPPRResolveConflicts(p, args)
		return out, err, true
	case usermcp.ToolPRUpdateBranch:
		out, err := s.userMCPPRUpdateBranch(p, args)
		return out, err, true
	case usermcp.ToolPRMerge:
		out, err := s.userMCPPRMerge(p, args)
		return out, err, true
	case usermcp.ToolPRMergeCancel:
		out, err := s.userMCPPRMergeCancel(p, args)
		return out, err, true
	default:
		return nil, nil, false
	}
}

type userMCPPRRef struct {
	Project string
	Owner   string
	Repo    string
	Number  int
	CWD     string
}

func (s *Server) userMCPResolvePR(p userMCPPrincipal, args map[string]any) (userMCPPRRef, error) {
	owner := strings.TrimSpace(argString(args, "owner"))
	repo := strings.TrimSpace(argString(args, "repo"))
	n := userMCPPRInt(args, "number")
	project := strings.TrimSpace(argString(args, "project"))
	if n <= 0 || owner == "" || repo == "" {
		return userMCPPRRef{}, errors.New("invalid PR number")
	}
	proj, ref, cwd, err := s.userMCPResolveCatalogRepo(p, project, owner, repo)
	if err != nil {
		return userMCPPRRef{}, err
	}
	return userMCPPRRef{Project: proj, Owner: ref.Owner, Repo: ref.Repo, Number: n, CWD: cwd}, nil
}

// userMCPResolveCatalogRepo is resolveCatalogRepoAccess for an MCP principal:
// CanAccessProject plus the project catalog. Hidden projects look like missing.
func (s *Server) userMCPResolveCatalogRepo(p userMCPPrincipal, project, owner, repo string) (string, config.GitHubRepoRef, string, error) {
	ctx := context.Background()
	project = strings.TrimSpace(project)
	if project != "" {
		if _, ok := s.cfg.ProjectPath(project); !ok || !s.cfg.CanAccessProject(project, p.ActorID, p.Role) {
			return "", config.GitHubRepoRef{}, "", errUserMCPNotFound
		}
		proj, ref, cwd, err := s.resolveCatalogRepo(ctx, project, owner, repo)
		if err != nil {
			return "", config.GitHubRepoRef{}, "", err
		}
		return proj, ref, cwd, nil
	}
	for _, name := range s.cfg.ProjectsVisibleTo(p.ActorID, p.Role) {
		proj, ref, cwd, err := s.resolveCatalogRepo(ctx, name, owner, repo)
		if err == nil {
			return proj, ref, cwd, nil
		}
	}
	return "", config.GitHubRepoRef{}, "", errUserMCPNotFound
}

func (s *Server) userMCPPRSelector(ref userMCPPRRef) string {
	return fmt.Sprintf("https://github.com/%s/%s/pull/%d", ref.Owner, ref.Repo, ref.Number)
}

func (s *Server) userMCPPRAttributeComment(p userMCPPrincipal, body string) string {
	login := ""
	if s.identity != nil {
		login, _, _ = s.identity.GitHubFor(p.ActorID)
	}
	return bot.OnBehalfOfCommentBody(p.DisplayName, login, body)
}

func userMCPPRActor(p userMCPPrincipal) bot.Actor {
	name := strings.TrimSpace(p.DisplayName)
	if name == "" {
		name = p.ActorID
	}
	return bot.Actor{ID: p.ActorID, DisplayName: name}
}

func (s *Server) userMCPAuditPR(p userMCPPrincipal, action string, err error, detail map[string]any) {
	if detail == nil {
		detail = map[string]any{}
	}
	s.auditUserP(p, action, err, detail)
}

func userMCPPRDetailMap(owner, repo string, n int, project string) map[string]any {
	return map[string]any{"owner": owner, "repo": repo, "number": n, "project": project}
}

func (s *Server) userMCPPRGet(p userMCPPrincipal, args map[string]any) (map[string]any, error) {
	ref, err := s.userMCPResolvePR(p, args)
	if err != nil {
		return nil, err
	}
	ctx := context.Background()
	selector := s.userMCPPRSelector(ref)
	detail, viewErr := ghpr.ViewPRDetailOpts(ctx, s.ghRun(), ref.CWD, selector, ghpr.PRDetailOptions{Comments: true})
	if viewErr != nil {
		return nil, viewErr
	}
	s.applyCachedMergeStatus(ctx, ref.Project, ref.CWD, ref.Owner, ref.Repo, ref.Number, &detail)
	s.bot.NotePREnded(ref.Owner, ref.Repo, ref.Number, detail.State)

	out := userMCPPRJSON(ref, detail)
	if store := s.reviewsStore(); store != nil {
		bucket := store.ListForPR(ref.Owner, ref.Repo, ref.Number)
		head := detail.HeadSHA
		if head == "" {
			head = bucket.LastHeadSHA
		}
		label, _, _ := reviewstore.TeamRollup(bucket, head)
		out["teamRollup"] = label
		reviews := make([]map[string]any, 0, len(bucket.Reviews))
		for _, r := range bucket.Reviews {
			reviews = append(reviews, userMCPTeamReviewJSON(r))
		}
		out["teamReviews"] = reviews
		pending := []map[string]any{}
		for _, req := range bucket.Requests {
			if req.Status != reviewstore.StatusPending {
				continue
			}
			pending = append(pending, userMCPPendingReviewJSON(req))
		}
		out["pendingReviewRequests"] = pending
	}
	sessions := []map[string]any{}
	fixHits := []map[string]any{}
	if s.bot != nil && ref.Project != "" {
		sessions = s.userMCPBoundSessionsJSON(s.bot.FindPRSessions(ref.Project, ref.Owner, ref.Repo, ref.Number))
		fixHits = s.userMCPBoundSessionsJSON(s.bot.FindByPR(ref.Project, ref.Owner, ref.Repo, ref.Number, false))
		if job, ok := s.bot.MergeJobFor(ref.Owner, ref.Repo, ref.Number); ok {
			out["mergeJob"] = s.userMCPMergeJobJSON(job)
		}
		quick := s.quickReviewJSON(ref, detail.HeadSHA)
		if !ghpr.IsTerminal(detail.State) {
			asked := strings.EqualFold(detail.ReviewDecision, "CHANGES_REQUESTED") || out["teamRollup"] == reviewstore.RollupChangesRequested
			reviewNeedJSON(quick, s.bot.ReviewNeedFor(ref.Project, ref.Owner, ref.Repo, ref.Number, detail.HeadSHA, detail.Checks, asked))
		}
		out["quickReview"] = quick
		out["deepReview"] = s.prDeepReviewJSON(ref, detail.HeadSHA)
		if s.cfg.ProjectChecks(ref.Project) {
			out["serverChecks"] = s.prChecksJSON(checks.PR{Project: ref.Project, Owner: ref.Owner, Repo: ref.Repo, Number: ref.Number}, detail.HeadSHA)
		}
		if after := s.errorsAfterPR(ref.Project, errwatch.PR{Owner: ref.Owner, Repo: ref.Repo, Number: ref.Number}); after != nil {
			out["errorsAfterDeploy"] = after
		}
	}
	out["mergeMethod"] = string(ghpr.NormalizeMergeMethod(s.cfg.WebMergeMethodValue()))
	reviewers := []map[string]any{}
	if s.cfg.FeaturePRReviews() && config.RoleAtLeast(p.Role, config.WebRoleMember) {
		for _, o := range s.reviewerOptions(ref.Project) {
			reviewers = append(reviewers, map[string]any{"id": o.ID, "name": o.Name})
		}
	}
	out["reviewers"] = reviewers
	out["sessions"] = sessions
	out["fixHits"] = fixHits
	if githubURL, _ := out["url"].(string); githubURL != "" {
		out["githubUrl"] = githubURL
	}
	out["url"] = fmt.Sprintf("/prs/%s/%s/%d", ref.Owner, ref.Repo, ref.Number)
	return out, nil
}

func userMCPPendingReviewJSON(req reviewstore.Request) map[string]any {
	return map[string]any{
		"id": req.ID, "reviewerId": req.ReviewerID, "reviewerName": req.ReviewerName,
		"requesterId": req.RequesterID, "requesterName": req.RequesterName,
		"note": req.Note, "headSha": req.HeadSHA,
	}
}

func userMCPTeamReviewJSON(r reviewstore.Review) map[string]any {
	return map[string]any{
		"id": r.ID, "verdict": string(r.Verdict), "body": r.Body,
		"reviewerId": r.ReviewerID, "reviewerName": r.ReviewerName,
		"headSha": r.HeadSHA, "at": r.At, "ghCommentUrl": r.GHCommentURL,
		"ghMirrorErr": r.GHMirrorErr,
	}
}

func userMCPPRJSON(ref userMCPPRRef, d ghpr.PRDetail) map[string]any {
	comments := make([]map[string]any, 0, len(d.Comments))
	for _, c := range d.Comments {
		comments = append(comments, map[string]any{
			"author": c.Author, "body": c.Body, "url": c.URL, "createdAt": c.CreatedAt,
		})
	}
	return map[string]any{
		"project":          ref.Project,
		"owner":            ref.Owner,
		"repo":             ref.Repo,
		"number":           ref.Number,
		"title":            d.Title,
		"state":            d.State,
		"isDraft":          d.IsDraft,
		"url":              d.URL,
		"body":             d.Body,
		"author":           d.Author,
		"headSha":          d.HeadSHA,
		"headRef":          d.HeadRef,
		"baseRef":          d.BaseRef,
		"baseSha":          d.BaseSHA,
		"reviewDecision":   d.ReviewDecision,
		"checks":           d.Checks,
		"mergeable":        d.Mergeable,
		"mergeStateStatus": d.MergeStateStatus,
		"additions":        d.Additions,
		"deletions":        d.Deletions,
		"changedFiles":     d.ChangedFiles,
		"comments":         comments,
		"commentsOmitted":  d.CommentsOmitted,
		"truncated":        d.Truncated,
		"createdAt":        userMCPTimeJSON(d.CreatedAt),
		"updatedAt":        userMCPTimeJSON(d.UpdatedAt),
		"checkRuns":        userMCPCheckRunsJSON(d.CheckRuns),
	}
}

func userMCPCheckRunsJSON(list []ghpr.Check) []map[string]any {
	out := make([]map[string]any, 0, len(list))
	for _, c := range list {
		row := map[string]any{"name": c.Name, "state": c.State, "result": c.Bucket, "url": c.Link}
		if !c.StartedAt.IsZero() {
			row["startedAt"] = userMCPTimeJSON(c.StartedAt)
		}
		if !c.CompletedAt.IsZero() {
			row["finishedAt"] = userMCPTimeJSON(c.CompletedAt)
		}
		out = append(out, row)
	}
	return out
}

func (s *Server) userMCPMergeJobJSON(job bot.MergeJob) map[string]any {
	return map[string]any{
		"project": job.Project, "owner": job.Owner, "repo": job.Repo, "number": job.Number,
		"method": job.Method, "status": job.Status, "phase": job.Phase, "error": job.Error,
		"title": job.Title, "url": job.URL, "headRef": job.HeadRef, "baseRef": job.BaseRef,
		"headSha": job.HeadSHA, "fixThreadId": job.FixThreadID,
		"ahead": s.bot.MergeJobsAhead(job), "active": job.Active(),
	}
}

func (s *Server) userMCPPRDiff(p userMCPPrincipal, args map[string]any) (map[string]any, error) {
	ref, err := s.userMCPResolvePR(p, args)
	if err != nil {
		return nil, err
	}
	ctx := context.Background()
	selector := s.userMCPPRSelector(ref)
	raw, diffErr := s.prPatch(ctx, ref.CWD, selector)
	if diffErr != nil {
		return nil, diffErr
	}
	path := strings.TrimSpace(argString(args, "path"))
	if path == "" {
		index := ghpr.StatPatch(raw, ghpr.DefaultMaxIndexFiles)
		out := userMCPDiffIndexJSON(index)
		out["project"] = ref.Project
		out["owner"] = ref.Owner
		out["repo"] = ref.Repo
		out["number"] = ref.Number
		return out, nil
	}
	reqPath, ok := cleanDiffPath(path)
	if !ok {
		return nil, errors.New("invalid path")
	}
	diff := ghpr.ParseUnifiedDiff(ghpr.ExtractFilePatch(raw, reqPath), ghpr.FileCaps())
	hunks := []map[string]any{}
	for _, f := range diff.Files {
		if f.PathNew != reqPath && !(f.PathNew == "" && f.PathOld == reqPath) && len(diff.Files) != 1 {
			continue
		}
		for _, h := range f.Hunks {
			hunks = append(hunks, map[string]any{"header": h.Header, "lines": h.Lines})
		}
		break
	}
	return map[string]any{
		"project": ref.Project, "owner": ref.Owner, "repo": ref.Repo, "number": ref.Number,
		"path": reqPath, "hunks": hunks, "truncated": diff.Truncated,
	}, nil
}

func (s *Server) userMCPPRComment(p userMCPPrincipal, args map[string]any) (map[string]any, error) {
	ref, err := s.userMCPResolvePR(p, args)
	if err != nil {
		s.userMCPAuditPR(p, audit.ActionPRComment, err, map[string]any{
			"owner": argString(args, "owner"), "repo": argString(args, "repo"),
			"number": userMCPPRInt(args, "number"), "project": argString(args, "project"),
		})
		return nil, err
	}
	body := strings.TrimSpace(argString(args, "body"))
	if body == "" {
		err := errors.New("comment body required")
		s.userMCPAuditPR(p, audit.ActionPRComment, err, userMCPPRDetailMap(ref.Owner, ref.Repo, ref.Number, ref.Project))
		return nil, err
	}
	if err := s.userMCPMayWriteGitHub(p, ref.Project, "comment on pull requests"); err != nil {
		s.userMCPAuditPR(p, audit.ActionPRComment, err, userMCPPRDetailMap(ref.Owner, ref.Repo, ref.Number, ref.Project))
		return nil, err
	}
	body = s.userMCPPRAttributeComment(p, body)
	err = ghpr.CommentPRWith(context.Background(), s.ghRun(), ref.CWD, ref.Owner, ref.Repo, ref.Number, body)
	s.userMCPAuditPR(p, audit.ActionPRComment, err, userMCPPRDetailMap(ref.Owner, ref.Repo, ref.Number, ref.Project))
	if err != nil {
		return nil, err
	}
	return map[string]any{"ok": true, "owner": ref.Owner, "repo": ref.Repo, "number": ref.Number, "project": ref.Project}, nil
}

// userMCPMayWriteGitHub refuses a person whose role on the project may not write to
// GitHub. The feature flag and the web role say nothing about the project, so every
// write with the host's login asks this. what completes "not allowed to … for this
// project".
func (s *Server) userMCPMayWriteGitHub(p userMCPPrincipal, project, what string) error {
	if s.cfg.ResolveCapabilities(project, p.ActorID).GithubWrites {
		return nil
	}
	return fmt.Errorf("not allowed to %s for this project", what)
}

func (s *Server) userMCPPRClose(p userMCPPrincipal, args map[string]any) (map[string]any, error) {
	ref, err := s.userMCPResolvePR(p, args)
	if err != nil {
		s.userMCPAuditPR(p, audit.ActionPRClose, err, map[string]any{
			"owner": argString(args, "owner"), "repo": argString(args, "repo"),
			"number": userMCPPRInt(args, "number"), "project": argString(args, "project"),
		})
		return nil, err
	}
	if err := s.userMCPMayWriteGitHub(p, ref.Project, "close pull requests"); err != nil {
		s.userMCPAuditPR(p, audit.ActionPRClose, err, userMCPPRDetailMap(ref.Owner, ref.Repo, ref.Number, ref.Project))
		return nil, err
	}
	err = ghpr.ClosePRWith(context.Background(), s.ghRun(), ref.CWD, ref.Owner, ref.Repo, ref.Number)
	s.userMCPAuditPR(p, audit.ActionPRClose, err, userMCPPRDetailMap(ref.Owner, ref.Repo, ref.Number, ref.Project))
	if err != nil {
		return nil, err
	}
	if s.bot != nil {
		s.bot.ApplyPRTerminalState(ref.Owner, ref.Repo, ref.Number, "CLOSED")
	}
	return map[string]any{"ok": true, "owner": ref.Owner, "repo": ref.Repo, "number": ref.Number, "project": ref.Project}, nil
}

func (s *Server) userMCPPRTeamReview(p userMCPPrincipal, args map[string]any) (map[string]any, error) {
	store := s.reviewsStore()
	if store == nil {
		return nil, errors.New("review store unavailable")
	}
	ref, err := s.userMCPResolvePR(p, args)
	if err != nil {
		s.userMCPAuditPR(p, audit.ActionPRReviewSubmit, err, map[string]any{
			"owner": argString(args, "owner"), "repo": argString(args, "repo"),
			"number": userMCPPRInt(args, "number"), "project": argString(args, "project"),
		})
		return nil, err
	}
	verdict := reviewstore.NormalizeVerdict(argString(args, "verdict"))
	body := strings.TrimSpace(argString(args, "body"))
	headSHA := strings.TrimSpace(argString(args, "headSha"))
	mirror := userMCPPRBool(args, "mirror")
	if p.ActorID == "" {
		return nil, errors.New("login required to submit a review")
	}
	if verdict == "" {
		err := errors.New("invalid verdict")
		s.userMCPAuditPR(p, audit.ActionPRReviewSubmit, err, userMCPPRDetailMap(ref.Owner, ref.Repo, ref.Number, ref.Project))
		return nil, err
	}
	threadID := ""
	if s.bot != nil {
		if threads := s.bot.FindThreadsByPR(ref.Owner, ref.Repo, ref.Number); len(threads) > 0 {
			threadID = threads[0]
		}
	}
	saved, err := store.SubmitReview(reviewstore.Review{
		Owner: ref.Owner, Repo: ref.Repo, Number: ref.Number, Project: ref.Project,
		ThreadID: threadID, HeadSHA: headSHA, Verdict: verdict, Body: body,
		ReviewerID: p.ActorID, ReviewerName: p.DisplayName,
	})
	detail := userMCPPRDetailMap(ref.Owner, ref.Repo, ref.Number, ref.Project)
	detail["verdict"] = string(verdict)
	detail["headSha"] = headSHA
	detail["reviewId"] = saved.ID
	if err != nil {
		s.userMCPAuditPR(p, audit.ActionPRReviewSubmit, err, detail)
		return nil, err
	}
	// The verdict counts here without the comment on GitHub, so it is kept.
	wantMirror := mirror && s.cfg.FeatureGitHubWrites() && s.userMCPMayWriteGitHub(p, ref.Project, "comment on pull requests") == nil
	detail["mirrorRequested"] = wantMirror
	s.userMCPAuditPR(p, audit.ActionPRReviewSubmit, nil, detail)
	if wantMirror {
		go s.mirrorTeamReviewToGitHub(ref.CWD, ref.Owner, ref.Repo, ref.Number, saved)
	}
	return map[string]any{
		"ok": true, "reviewId": saved.ID, "verdict": string(verdict), "mirrored": wantMirror,
		"owner": ref.Owner, "repo": ref.Repo, "number": ref.Number, "project": ref.Project,
	}, nil
}

func (s *Server) userMCPPRGitHubReview(p userMCPPrincipal, args map[string]any) (map[string]any, error) {
	ref, err := s.userMCPResolvePR(p, args)
	if err != nil {
		s.userMCPAuditPR(p, audit.ActionPRReviewGitHub, err, map[string]any{
			"owner": argString(args, "owner"), "repo": argString(args, "repo"),
			"number": userMCPPRInt(args, "number"), "project": argString(args, "project"),
		})
		return nil, err
	}
	verdict := ghpr.NormalizeReviewVerdict(argString(args, "verdict"))
	detail := userMCPPRDetailMap(ref.Owner, ref.Repo, ref.Number, ref.Project)
	detail["verdict"] = string(verdict)
	if err := s.userMCPMayWriteGitHub(p, ref.Project, "submit GitHub reviews"); err != nil {
		s.userMCPAuditPR(p, audit.ActionPRReviewGitHub, err, detail)
		return nil, err
	}
	if verdict == "" {
		bad := errors.New("invalid review verdict")
		s.userMCPAuditPR(p, audit.ActionPRReviewGitHub, bad, detail)
		return nil, bad
	}
	body := s.userMCPPRAttributeComment(p, argString(args, "body"))
	err = ghpr.SubmitReviewWith(context.Background(), s.ghRun(), ref.CWD, ref.Owner, ref.Repo, ref.Number, verdict, body)
	s.userMCPAuditPR(p, audit.ActionPRReviewGitHub, err, detail)
	if err != nil {
		return nil, err
	}
	return map[string]any{
		"ok": true, "verdict": string(verdict),
		"owner": ref.Owner, "repo": ref.Repo, "number": ref.Number, "project": ref.Project,
	}, nil
}

func (s *Server) userMCPPRReviewRequest(p userMCPPrincipal, args map[string]any) (map[string]any, error) {
	store := s.reviewsStore()
	if store == nil {
		return nil, errors.New("review store unavailable")
	}
	ref, err := s.userMCPResolvePR(p, args)
	if err != nil {
		s.userMCPAuditPR(p, audit.ActionPRReviewRequest, err, map[string]any{
			"owner": argString(args, "owner"), "repo": argString(args, "repo"),
			"number": userMCPPRInt(args, "number"), "project": argString(args, "project"),
		})
		return nil, err
	}
	reviewerID := strings.TrimSpace(argString(args, "reviewerId"))
	note := strings.TrimSpace(argString(args, "note"))
	headSHA := strings.TrimSpace(argString(args, "headSha"))
	if p.ActorID == "" {
		return nil, errors.New("login required")
	}
	if reviewerID == "" {
		return nil, errors.New("reviewer required")
	}
	if !s.canRequestReviewer(ref.Project, reviewerID) {
		return nil, errors.New("reviewer is not eligible (builder-class required)")
	}
	threadID := ""
	if s.bot != nil {
		if threads := s.bot.FindThreadsByPR(ref.Owner, ref.Repo, ref.Number); len(threads) > 0 {
			threadID = threads[0]
		}
	}
	req, err := store.RequestReview(reviewstore.Request{
		Owner: ref.Owner, Repo: ref.Repo, Number: ref.Number, Project: ref.Project,
		ThreadID: threadID, HeadSHA: headSHA,
		RequesterID: p.ActorID, RequesterName: p.DisplayName,
		ReviewerID: reviewerID, ReviewerName: s.displayNameFor(reviewerID),
		Note: note,
	})
	detail := userMCPPRDetailMap(ref.Owner, ref.Repo, ref.Number, ref.Project)
	detail["reviewerId"] = reviewerID
	detail["requestId"] = req.ID
	s.userMCPAuditPR(p, audit.ActionPRReviewRequest, err, detail)
	if err != nil {
		return nil, err
	}
	if s.bot != nil {
		s.bot.NotifyTeamReviewRequested(req)
	}
	return map[string]any{
		"ok": true, "requestId": req.ID,
		"owner": ref.Owner, "repo": ref.Repo, "number": ref.Number, "project": ref.Project,
	}, nil
}

func (s *Server) userMCPPRReviewRequestCancel(p userMCPPrincipal, args map[string]any) (map[string]any, error) {
	store := s.reviewsStore()
	if store == nil {
		return nil, errors.New("review store unavailable")
	}
	ref, err := s.userMCPResolvePR(p, args)
	if err != nil {
		s.userMCPAuditPR(p, audit.ActionPRReviewCancel, err, map[string]any{
			"owner": argString(args, "owner"), "repo": argString(args, "repo"),
			"number": userMCPPRInt(args, "number"), "project": argString(args, "project"),
		})
		return nil, err
	}
	requestID := strings.TrimSpace(argString(args, "requestId"))
	if requestID == "" {
		return nil, errors.New("requestId is required")
	}
	cancelActor := p.ActorID
	if config.RoleAtLeast(p.Role, config.WebRoleAdmin) {
		cancelActor = ""
	}
	_, ok, err := store.CancelRequest(ref.Owner, ref.Repo, ref.Number, requestID, cancelActor)
	detail := userMCPPRDetailMap(ref.Owner, ref.Repo, ref.Number, ref.Project)
	detail["requestId"] = requestID
	if err != nil {
		s.userMCPAuditPR(p, audit.ActionPRReviewCancel, err, detail)
		return nil, err
	}
	if !ok {
		return nil, errors.New("request not found or not pending")
	}
	s.userMCPAuditPR(p, audit.ActionPRReviewCancel, nil, detail)
	return map[string]any{
		"ok": true, "requestId": requestID,
		"owner": ref.Owner, "repo": ref.Repo, "number": ref.Number, "project": ref.Project,
	}, nil
}

func (s *Server) userMCPPRAddressCI(p userMCPPrincipal, args map[string]any) (map[string]any, error) {
	ref, err := s.userMCPResolvePR(p, args)
	if err != nil {
		return nil, err
	}
	if err := s.checkStartRateActor(p.ActorID); err != nil {
		s.userMCPAuditPR(p, audit.ActionSessionStart, err, map[string]any{
			"kind": "address_ci", "project": ref.Project, "owner": ref.Owner, "repo": ref.Repo, "number": ref.Number,
		})
		return nil, err
	}
	ctx := context.Background()
	selector := s.userMCPPRSelector(ref)
	info, _ := ghpr.ViewWith(ctx, s.ghRun(), ref.CWD, selector)
	checks, _ := ghpr.ListChecksWith(ctx, s.ghRun(), ref.CWD, selector)
	failed := ghpr.FailedChecks(checks)
	snippet := ""
	if info.HeadRef != "" || info.HeadSHA != "" {
		snippet = ghpr.FailedLogSnippetWith(ctx, s.ghRun(), ref.CWD, info.HeadRef, info.HeadSHA, 4000)
	}
	if info.Number == 0 {
		info.Number = ref.Number
		info.Owner, info.Repo = ref.Owner, ref.Repo
		info.URL = selector
	}
	model := strings.TrimSpace(argString(args, "model"))
	res, startErr := s.bot.StartAddressCI(bot.AddressCIOpts{
		Project: ref.Project, Actor: userMCPPRActor(p),
		ForceNew: userMCPPRBool(args, "forceNew"), ThreadID: strings.TrimSpace(argString(args, "threadId")),
		Owner: ref.Owner, Repo: ref.Repo, Number: ref.Number,
		Title: info.Title, URL: info.URL, State: info.State,
		HeadSHA: info.HeadSHA, HeadRef: info.HeadRef, Checks: info.Checks,
		Failed: failed, LogSnippet: snippet,
		Model: model, Extra: argString(args, "extra"),
	})
	return s.userMCPAddressResult(p, startErr, res, "address_ci", ref, model)
}

func (s *Server) userMCPPRAddressReview(p userMCPPrincipal, args map[string]any) (map[string]any, error) {
	ref, err := s.userMCPResolvePR(p, args)
	if err != nil {
		return nil, err
	}
	if err := s.checkStartRateActor(p.ActorID); err != nil {
		s.userMCPAuditPR(p, audit.ActionSessionStart, err, map[string]any{
			"kind": "address_review", "project": ref.Project, "owner": ref.Owner, "repo": ref.Repo, "number": ref.Number,
		})
		return nil, err
	}
	ctx := context.Background()
	comments, listErr := ghpr.ListUnresolvedReviewCommentsWith(ctx, s.ghRun(), ref.CWD, ref.Owner, ref.Repo, ref.Number)
	if listErr != nil {
		err := fmt.Errorf("could not list review comments: %w", listErr)
		s.userMCPAuditPR(p, audit.ActionSessionStart, err, map[string]any{
			"kind": "address_review", "project": ref.Project, "owner": ref.Owner, "repo": ref.Repo, "number": ref.Number,
		})
		return nil, err
	}
	selector := s.userMCPPRSelector(ref)
	detail, _ := ghpr.ViewPRDetailWith(ctx, s.ghRun(), ref.CWD, selector)
	if len(comments) == 0 && len(detail.Comments) == 0 {
		s.userMCPAuditPR(p, audit.ActionSessionStart, bot.ErrNoReviewComments, map[string]any{
			"kind": "address_review", "project": ref.Project, "owner": ref.Owner, "repo": ref.Repo, "number": ref.Number,
		})
		return nil, bot.ErrNoReviewComments
	}
	prURL := detail.URL
	if prURL == "" {
		prURL = selector
	}
	model := strings.TrimSpace(argString(args, "model"))
	res, startErr := s.bot.StartAddressReview(bot.AddressReviewOpts{
		Project: ref.Project, Actor: userMCPPRActor(p),
		ForceNew: userMCPPRBool(args, "forceNew"), ThreadID: strings.TrimSpace(argString(args, "threadId")),
		Owner: ref.Owner, Repo: ref.Repo, Number: ref.Number, Title: detail.Title, URL: prURL,
		Comments: comments, Conversation: detail.Comments,
		Model: model, Extra: argString(args, "extra"),
	})
	return s.userMCPAddressResult(p, startErr, res, "address_review", ref, model)
}

func (s *Server) userMCPPRAgentReview(p userMCPPrincipal, args map[string]any) (map[string]any, error) {
	ref, err := s.userMCPResolvePR(p, args)
	if err != nil {
		return nil, err
	}
	if err := s.checkStartRateActor(p.ActorID); err != nil {
		s.userMCPAuditPR(p, audit.ActionPRReviewStart, err, userMCPPRDetailMap(ref.Owner, ref.Repo, ref.Number, ref.Project))
		return nil, err
	}
	ctx := context.Background()
	selector := s.userMCPPRSelector(ref)
	detail, _ := ghpr.ViewPRDetailOpts(ctx, s.ghRun(), ref.CWD, selector, ghpr.PRDetailOptions{})
	prURL := strings.TrimSpace(detail.URL)
	if prURL == "" {
		prURL = selector
	}
	model := strings.TrimSpace(argString(args, "model"))
	res, startErr := s.bot.StartPRReview(bot.PRReviewOpts{
		Project: ref.Project, Actor: userMCPPRActor(p),
		Owner: ref.Owner, Repo: ref.Repo, Number: ref.Number,
		Title: detail.Title, URL: prURL, State: detail.State,
		HeadSHA: detail.HeadSHA, HeadRef: detail.HeadRef, BaseRef: detail.BaseRef,
		Body: detail.Body, Author: detail.Author,
		Additions: detail.Additions, Deletions: detail.Deletions, ChangedFiles: detail.ChangedFiles,
		Model: model, Extra: argString(args, "extra"),
	})
	detailMap := userMCPPRDetailMap(ref.Owner, ref.Repo, ref.Number, ref.Project)
	detailMap["model"] = model
	detailMap["threadId"] = res.ThreadID
	detailMap["status"] = string(res.Status)
	detailMap["queuePos"] = res.QueuePos
	detailMap["created"] = res.Created
	if res.AlreadyRunning {
		detailMap["alreadyRunning"] = true
	}
	s.userMCPAuditPR(p, audit.ActionPRReviewStart, startErr, detailMap)
	if startErr != nil {
		return nil, startErr
	}
	out := s.userMCPFixStartJSON(res.FixStartResult)
	out["alreadyRunning"] = res.AlreadyRunning
	s.addSessionDeepReview(out, res.ThreadID, sessionstore.Entry{SessionKind: sessionstore.SessionKindPRReview})
	return out, nil
}

func (s *Server) userMCPPRQuickReview(p userMCPPrincipal, args map[string]any) (map[string]any, error) {
	ref, err := s.userMCPResolvePR(p, args)
	if err != nil {
		return nil, err
	}
	detail := userMCPPRDetailMap(ref.Owner, ref.Repo, ref.Number, ref.Project)
	if err := s.checkStartRateActor(p.ActorID); err != nil {
		s.userMCPAuditPR(p, audit.ActionPRQuickReviewStart, err, detail)
		return nil, err
	}
	err = s.bot.StartQuickReview(ref.Project, ref.Owner, ref.Repo, ref.Number, s.ghRun())
	s.userMCPAuditPR(p, audit.ActionPRQuickReviewStart, err, detail)
	if err != nil {
		return nil, err
	}
	out := s.quickReviewJSON(ref, "")
	out["ok"] = true
	return out, nil
}

// userMCPPRFixFindings sends the findings of a review to the session behind the pull
// request.
func (s *Server) userMCPPRFixFindings(p userMCPPrincipal, args map[string]any) (map[string]any, error) {
	ref, err := s.userMCPResolvePR(p, args)
	if err != nil {
		return nil, err
	}
	deep := false
	switch review := strings.TrimSpace(argString(args, "review")); review {
	case "", "quick":
	case "deep":
		deep = true
	default:
		return nil, fmt.Errorf("review must be quick or deep, not %q", review)
	}
	model := strings.TrimSpace(argString(args, "model"))
	res, err := func() (bot.FixStartResult, error) {
		if err := s.checkStartRateActor(p.ActorID); err != nil {
			return bot.FixStartResult{}, err
		}
		detail, err := ghpr.ViewPRDetailOpts(context.Background(), s.ghRun(), ref.CWD, s.userMCPPRSelector(ref), ghpr.PRDetailOptions{})
		if err != nil {
			return bot.FixStartResult{}, err
		}
		if ghpr.IsTerminal(detail.State) {
			return bot.FixStartResult{}, fmt.Errorf("pull request is %s", strings.ToLower(detail.State))
		}
		return s.bot.StartFixFindings(bot.FixFindingsOpts{
			Deep:    deep,
			Project: ref.Project, Actor: userMCPPRActor(p),
			Owner: ref.Owner, Repo: ref.Repo, Number: ref.Number,
			Title: detail.Title, URL: cmp.Or(detail.URL, s.userMCPPRSelector(ref)),
			HeadSHA: detail.HeadSHA, HeadRef: detail.HeadRef, BaseRef: detail.BaseRef, Checks: detail.Checks,
			Model: model, Extra: argString(args, "extra"),
		})
	}()
	return s.userMCPAddressResult(p, err, res, "fix_findings", ref, model)
}

// quickReviewJSON is the whole quick review for the pull request's page. head is the
// commit the page shows.
func (s *Server) quickReviewJSON(ref userMCPPRRef, head string) map[string]any {
	q := s.bot.QuickReviewFor(ref.Project, ref.Owner, ref.Repo, ref.Number)
	_, canRun := s.cfg.QuickReviewCLI()
	out := map[string]any{
		"running": q.Running, "canRun": canRun, "automatic": s.cfg.ProjectQuickReview(ref.Project),
	}
	if q.FailedSHA != "" || q.Error != "" {
		out["error"] = q.Error
		out["failedAt"] = userMCPTimeJSON(q.FailedAt)
	}
	if q.HeadSHA == "" {
		return out
	}
	findings := make([]map[string]any, 0, len(q.Review.Findings))
	for _, f := range q.Review.Findings {
		findings = append(findings, map[string]any{
			"severity": f.Severity, "file": f.File, "line": f.Line, "title": f.Title, "detail": f.Detail,
		})
	}
	out["headSha"] = q.HeadSHA
	out["old"] = head != "" && !strings.EqualFold(head, q.HeadSHA)
	out["at"] = userMCPTimeJSON(q.At)
	out["model"] = q.Model
	out["summary"] = q.Review.Summary
	out["check"] = userMCPStringList(q.Review.Check)
	out["findings"] = findings
	out["high"] = q.High()
	out["deep"] = q.Deep()
	out["deepReason"] = q.Review.DeepReason
	out["sensitive"] = userMCPStringList(q.Sensitive)
	out["files"] = q.Files
	out["unread"] = userMCPStringList(q.Unread)
	out["fixSession"] = q.FixSession
	return out
}

// reviewNeedJSON adds how closely a person has to read the commit, when that is known.
func reviewNeedJSON(out map[string]any, n bot.ReviewNeed) {
	if n.Need == "" {
		return
	}
	reasons := make([]map[string]any, 0, len(n.Reasons))
	for _, r := range n.Reasons {
		reasons = append(reasons, map[string]any{"need": r.Need, "text": r.Text, "files": userMCPStringList(r.Files)})
	}
	out["need"] = n.Need
	out["reasons"] = reasons
}

func (s *Server) userMCPPRAsk(p userMCPPrincipal, args map[string]any) (map[string]any, error) {
	ref, err := s.userMCPResolvePR(p, args)
	if err != nil {
		return nil, err
	}
	question := strings.TrimSpace(argString(args, "prompt"))
	if files, _ := args["attachments"].([]any); question == "" && len(files) > 0 {
		question = "Look at the attached files."
	}
	if question == "" {
		return nil, errors.New("prompt is required")
	}
	if err := s.checkStartRateActor(p.ActorID); err != nil {
		s.userMCPAuditPR(p, audit.ActionPRAskStart, err, userMCPPRDetailMap(ref.Owner, ref.Repo, ref.Number, ref.Project))
		return nil, err
	}
	ctx := context.Background()
	selector := s.userMCPPRSelector(ref)
	detail, _ := ghpr.ViewPRDetailOpts(ctx, s.ghRun(), ref.CWD, selector, ghpr.PRDetailOptions{})
	prURL := strings.TrimSpace(detail.URL)
	if prURL == "" {
		prURL = selector
	}
	diff := ""
	if patch, err := ghpr.PRPatchWith(ctx, s.ghRun(), ref.CWD, selector); err == nil {
		diff = truncateRunes(string(patch), prAskPatchCap)
	}
	model := strings.TrimSpace(argString(args, "model"))
	paths, cleanup, err := s.userMCPStageAttachments(args)
	if err != nil {
		s.userMCPAuditPR(p, audit.ActionPRAskStart, errFilesRefused, userMCPPRDetailMap(ref.Owner, ref.Repo, ref.Number, ref.Project))
		return nil, err
	}
	res, startErr := s.bot.StartPRAsk(bot.PRAskOpts{
		Project: ref.Project, Actor: userMCPPRActor(p),
		Owner: ref.Owner, Repo: ref.Repo, Number: ref.Number,
		Title: detail.Title, URL: prURL, State: detail.State,
		HeadSHA: detail.HeadSHA, HeadRef: detail.HeadRef, BaseRef: detail.BaseRef,
		Body: detail.Body, Author: detail.Author,
		Additions: detail.Additions, Deletions: detail.Deletions, ChangedFiles: detail.ChangedFiles,
		Diff: diff, Question: question, Model: model, AttachmentPaths: paths,
	})
	detailMap := userMCPPRDetailMap(ref.Owner, ref.Repo, ref.Number, ref.Project)
	detailMap["model"] = model
	detailMap["attachments"] = len(paths)
	detailMap["threadId"] = res.ThreadID
	detailMap["status"] = string(res.Status)
	detailMap["queuePos"] = res.QueuePos
	detailMap["created"] = res.Created
	s.userMCPAuditPR(p, audit.ActionPRAskStart, startErr, detailMap)
	if startErr != nil {
		cleanup()
		return nil, startErr
	}
	out := s.userMCPFixStartJSON(res)
	out["ask"] = true
	return out, nil
}

func (s *Server) userMCPPRResolveConflicts(p userMCPPrincipal, args map[string]any) (map[string]any, error) {
	ref, err := s.userMCPResolvePR(p, args)
	if err != nil {
		return nil, err
	}
	if err := s.checkStartRateActor(p.ActorID); err != nil {
		s.userMCPAuditPR(p, audit.ActionSessionStart, err, map[string]any{
			"kind": "resolve_conflicts", "project": ref.Project, "owner": ref.Owner, "repo": ref.Repo, "number": ref.Number,
		})
		return nil, err
	}
	ctx := context.Background()
	selector := s.userMCPPRSelector(ref)
	detail, viewErr := ghpr.ViewPRDetailOpts(ctx, s.ghRun(), ref.CWD, selector, ghpr.PRDetailOptions{})
	if viewErr != nil {
		s.userMCPAuditPR(p, audit.ActionSessionStart, viewErr, map[string]any{
			"kind": "resolve_conflicts", "project": ref.Project, "owner": ref.Owner, "repo": ref.Repo, "number": ref.Number,
		})
		return nil, viewErr
	}
	if ghpr.IsTerminal(detail.State) {
		closed := fmt.Errorf("pull request is %s", strings.ToLower(detail.State))
		s.userMCPAuditPR(p, audit.ActionSessionStart, closed, map[string]any{
			"kind": "resolve_conflicts", "project": ref.Project, "owner": ref.Owner, "repo": ref.Repo, "number": ref.Number,
		})
		return nil, closed
	}
	primary := ""
	if s.cfg != nil {
		primary = s.cfg.ProjectPrimaryBranch(ref.Project)
	}
	if gitworktree.IsProtectedBranch(detail.HeadRef, primary) {
		denied := fmt.Errorf("refusing to resolve conflicts on protected branch %q", detail.HeadRef)
		s.userMCPAuditPR(p, audit.ActionSessionStart, denied, map[string]any{
			"kind": "resolve_conflicts", "project": ref.Project, "owner": ref.Owner, "repo": ref.Repo, "number": ref.Number,
		})
		return nil, denied
	}
	model := strings.TrimSpace(argString(args, "model"))
	res, startErr := s.bot.StartResolveConflicts(bot.ResolveConflictsOpts{
		Project: ref.Project, Actor: userMCPPRActor(p),
		Owner: ref.Owner, Repo: ref.Repo, Number: ref.Number,
		Title: detail.Title, URL: detail.URL, State: detail.State,
		HeadSHA: detail.HeadSHA, HeadRef: detail.HeadRef, BaseRef: detail.BaseRef,
		Model: model, Extra: argString(args, "extra"),
	})
	return s.userMCPAddressResult(p, startErr, res, "resolve_conflicts", ref, model)
}

func (s *Server) userMCPPRUpdateBranch(p userMCPPrincipal, args map[string]any) (map[string]any, error) {
	ref, err := s.userMCPResolvePR(p, args)
	if err != nil {
		s.userMCPAuditPR(p, audit.ActionPRUpdateBranch, err, map[string]any{
			"owner": argString(args, "owner"), "repo": argString(args, "repo"),
			"number": userMCPPRInt(args, "number"), "project": argString(args, "project"),
		})
		return nil, err
	}
	rawMethod := strings.TrimSpace(argString(args, "method"))
	if rawMethod == "" {
		rawMethod = "merge"
	}
	method, methodOK := ghpr.NormalizeBranchUpdateMethod(rawMethod)
	detailMap := userMCPPRDetailMap(ref.Owner, ref.Repo, ref.Number, ref.Project)
	detailMap["method"] = string(method)
	if !s.cfg.ResolveCapabilities(ref.Project, p.ActorID).GithubWrites {
		denied := errors.New("not allowed to update branches for this project")
		s.userMCPAuditPR(p, audit.ActionPRUpdateBranch, denied, detailMap)
		return nil, denied
	}
	if !methodOK {
		bad := errors.New("choose merge or rebase")
		s.userMCPAuditPR(p, audit.ActionPRUpdateBranch, bad, detailMap)
		return nil, bad
	}
	ctx := context.Background()
	snap, viewErr := ghpr.ViewPRBranchWith(ctx, s.ghRun(), ref.CWD, ref.Owner, ref.Repo, ref.Number)
	if viewErr != nil {
		s.userMCPAuditPR(p, audit.ActionPRUpdateBranch, viewErr, detailMap)
		return nil, viewErr
	}
	primary := ""
	if s.cfg != nil {
		primary = s.cfg.ProjectPrimaryBranch(ref.Project)
	}
	if gitworktree.IsProtectedBranch(snap.HeadName, primary) {
		denied := fmt.Errorf("refusing to update protected branch %q", snap.HeadName)
		s.userMCPAuditPR(p, audit.ActionPRUpdateBranch, denied, detailMap)
		return nil, denied
	}
	if s.bot != nil && snap.HeadOID != "" && snap.BaseOID != "" {
		if st, ok := s.bot.CurrentMergeStatus(ref.Owner, ref.Repo, ref.Number, snap.HeadOID, snap.BaseOID); ok {
			switch {
			case strings.EqualFold(st.MergeStateStatus, "DIRTY"), strings.EqualFold(st.Mergeable, "CONFLICTING"):
				conflict := errors.New("this pull request has merge conflicts; use Resolve conflicts")
				s.userMCPAuditPR(p, audit.ActionPRUpdateBranch, conflict, detailMap)
				return nil, conflict
			case strings.EqualFold(st.MergeStateStatus, "CLEAN"):
				clean := errors.New("branch is already up to date with the base")
				s.userMCPAuditPR(p, audit.ActionPRUpdateBranch, clean, detailMap)
				return nil, clean
			}
		}
	}
	res, err := ghpr.UpdatePRBranchWith(ctx, s.ghRun(), ref.CWD, snap, method, argString(args, "expectedHead"))
	if err != nil {
		s.userMCPAuditPR(p, audit.ActionPRUpdateBranch, err, detailMap)
		return nil, err
	}
	s.userMCPAuditPR(p, audit.ActionPRUpdateBranch, nil, detailMap)
	if s.bot != nil {
		s.bot.ScheduleRepoFetch(ref.Project, ref.CWD, fmt.Sprintf("project=%s %s/%s", ref.Project, ref.Owner, ref.Repo))
	}
	return map[string]any{
		"ok": true, "method": string(res.Method),
		"owner": ref.Owner, "repo": ref.Repo, "number": ref.Number, "project": ref.Project,
	}, nil
}

func (s *Server) userMCPPRMerge(p userMCPPrincipal, args map[string]any) (map[string]any, error) {
	if !s.cfg.FeatureMerge() {
		err := errUserMCPNotFound
		s.userMCPAuditPR(p, audit.ActionAccessDeny, err, map[string]any{
			"tool": usermcp.ToolPRMerge, "reason": "feature_off",
		})
		return nil, err
	}
	ref, err := s.userMCPResolvePR(p, args)
	if err != nil {
		s.userMCPAuditPR(p, audit.ActionPRMerge, err, map[string]any{
			"owner": argString(args, "owner"), "repo": argString(args, "repo"),
			"number": userMCPPRInt(args, "number"), "project": argString(args, "project"),
		})
		return nil, err
	}
	if err := s.userMCPMayMerge(p, audit.ActionPRMerge, ref); err != nil {
		return nil, err
	}
	method := ghpr.NormalizeMergeMethod(argString(args, "method"))
	if strings.TrimSpace(argString(args, "method")) == "" {
		method = ghpr.NormalizeMergeMethod(s.cfg.WebMergeMethodValue())
	}
	if s.bot == nil {
		return nil, errors.New("bot unavailable")
	}
	ctx := context.Background()
	detail := s.bot.OfflineMergeDetail(ctx, ref.Project, ref.CWD, ref.Owner, ref.Repo, ref.Number)
	pre := ghpr.CheckMergeEnqueuePreflight(detail)
	if !pre.Allow {
		err := errors.New(pre.Reason)
		s.userMCPAuditPR(p, audit.ActionPRMerge, err, map[string]any{
			"owner": ref.Owner, "repo": ref.Repo, "number": ref.Number, "phase": "preflight",
		})
		return nil, err
	}
	job, err := s.bot.StartMerge(bot.StartMergeOpts{
		Project: ref.Project, Owner: ref.Owner, Repo: ref.Repo, Number: ref.Number,
		CWD: ref.CWD, Method: method, Actor: userMCPPRActor(p), Runner: s.ghRun(),
	})
	detailMap := map[string]any{
		"owner": ref.Owner, "repo": ref.Repo, "number": ref.Number, "method": string(method),
		"project": ref.Project, "phase": "queued",
	}
	s.userMCPAuditPR(p, audit.ActionPRMerge, err, detailMap)
	if err != nil {
		return nil, err
	}
	out := s.userMCPMergeJobJSON(job)
	out["ok"] = true
	return out, nil
}

// userMCPMayMerge refuses a person whose role on the project may not merge, and
// records the refusal.
func (s *Server) userMCPMayMerge(p userMCPPrincipal, action string, ref userMCPPRRef) error {
	if s.cfg.ResolveCapabilities(ref.Project, p.ActorID).CanMergePRs() {
		return nil
	}
	denied := errors.New("not allowed to merge pull requests for this project")
	s.userMCPAuditPR(p, action, denied, userMCPPRDetailMap(ref.Owner, ref.Repo, ref.Number, ref.Project))
	return denied
}

// userMCPPRMergeCancel takes a pull request out of the merge queue. Whoever may
// merge may do it: the queue is shared, and one stuck merge holds up the rest.
func (s *Server) userMCPPRMergeCancel(p userMCPPrincipal, args map[string]any) (map[string]any, error) {
	if !s.cfg.FeatureMerge() {
		err := errUserMCPNotFound
		s.userMCPAuditPR(p, audit.ActionAccessDeny, err, map[string]any{
			"tool": usermcp.ToolPRMergeCancel, "reason": "feature_off",
		})
		return nil, err
	}
	ref, err := s.userMCPResolvePR(p, args)
	if err != nil {
		s.userMCPAuditPR(p, audit.ActionPRMergeCancel, err, map[string]any{
			"owner": argString(args, "owner"), "repo": argString(args, "repo"),
			"number": userMCPPRInt(args, "number"), "project": argString(args, "project"),
		})
		return nil, err
	}
	if err := s.userMCPMayMerge(p, audit.ActionPRMergeCancel, ref); err != nil {
		return nil, err
	}
	if s.bot == nil {
		return nil, errors.New("bot unavailable")
	}
	job, err := s.bot.CancelMerge(ref.Owner, ref.Repo, ref.Number)
	s.userMCPAuditPR(p, audit.ActionPRMergeCancel, err, userMCPPRDetailMap(ref.Owner, ref.Repo, ref.Number, ref.Project))
	if err != nil {
		return nil, err
	}
	out := s.userMCPMergeJobJSON(job)
	out["ok"] = true
	return out, nil
}

// errPRPickerRequired is bot.ErrPickerRequired worded for a pull request.
var errPRPickerRequired error = prPickerError{}

type prPickerError struct{}

func (prPickerError) Error() string {
	return "multiple sessions bind this PR — pick one or force a new thread"
}
func (prPickerError) Unwrap() error { return bot.ErrPickerRequired }

func (s *Server) userMCPAddressResult(p userMCPPrincipal, startErr error, res bot.FixStartResult, kind string, ref userMCPPRRef, model string) (map[string]any, error) {
	detail := map[string]any{
		"kind": kind, "project": ref.Project,
		"owner": ref.Owner, "repo": ref.Repo, "number": ref.Number, "model": model,
		"threadId": res.ThreadID, "status": string(res.Status),
		"queuePos": res.QueuePos, "created": res.Created,
	}
	if errors.Is(startErr, bot.ErrPickerRequired) {
		s.userMCPAuditPR(p, audit.ActionSessionStart, startErr, detail)
		return nil, userMCPPickerError(p, errPRPickerRequired, res.Hits)
	}
	s.userMCPAuditPR(p, audit.ActionSessionStart, startErr, detail)
	if startErr != nil {
		return nil, startErr
	}
	return s.userMCPFixStartJSON(res), nil
}

func (s *Server) userMCPFixStartJSON(res bot.FixStartResult) map[string]any {
	return map[string]any{
		"sessionId":  res.ThreadID,
		"status":     string(res.Status),
		"queuePos":   res.QueuePos,
		"created":    res.Created,
		"url":        s.sessionPublicURL(res.ThreadID),
		"discordUrl": res.DiscordURL,
	}
}

func userMCPPRInt(args map[string]any, key string) int {
	if args == nil {
		return 0
	}
	v, ok := args[key]
	if !ok || v == nil {
		return 0
	}
	switch t := v.(type) {
	case float64:
		return int(t)
	case float32:
		return int(t)
	case int:
		return t
	case int64:
		return int(t)
	case int32:
		return int(t)
	case string:
		n, _ := strconv.Atoi(strings.TrimSpace(t))
		return n
	default:
		n, _ := strconv.Atoi(strings.TrimSpace(fmt.Sprint(t)))
		return n
	}
}

func userMCPPRBool(args map[string]any, key string) bool {
	if args == nil {
		return false
	}
	v, ok := args[key]
	if !ok || v == nil {
		return false
	}
	switch t := v.(type) {
	case bool:
		return t
	case string:
		return formBool(t)
	default:
		return formBool(fmt.Sprint(t))
	}
}

func truncateRunes(s string, n int) string {
	if n <= 0 || utf8.RuneCountInString(s) <= n {
		return s
	}
	var b strings.Builder
	b.Grow(n)
	i := 0
	for _, r := range s {
		if i >= n {
			break
		}
		b.WriteRune(r)
		i++
	}
	return b.String() + "\n…(truncated)"
}

func formBool(v string) bool {
	v = strings.ToLower(strings.TrimSpace(v))
	return v == "1" || v == "true" || v == "on" || v == "yes"
}

const prAskPatchCap = 80_000
