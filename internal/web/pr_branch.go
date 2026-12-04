package web

import (
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"github.com/moonrhythm/hime"

	"github.com/acoshift/grokwork/internal/audit"
	"github.com/acoshift/grokwork/internal/bot"
	"github.com/acoshift/grokwork/internal/ghpr"
	"github.com/acoshift/grokwork/internal/gitworktree"
)

func (s *Server) postPRResolveConflicts(ctx *hime.Context) error {
	owner := strings.TrimSpace(ctx.PathValue("owner"))
	repo := strings.TrimSpace(ctx.PathValue("repo"))
	n, err := strconv.Atoi(strings.TrimSpace(ctx.PathValue("n")))
	if err != nil || n <= 0 {
		return ctx.Status(http.StatusBadRequest).Error("invalid PR number")
	}
	project := strings.TrimSpace(ctx.PostFormValue("project"))
	project, ref, cwd, err := s.resolveCatalogRepoAccess(ctx, project, owner, repo)
	if err != nil {
		return s.prAddressRedirect(ctx, owner, repo, n, project, "", err, http.StatusFound)
	}
	owner, repo = ref.Owner, ref.Repo

	if err := s.checkStartRate(ctx); err != nil {
		s.auditAction(ctx, audit.ActionSessionStart, err, map[string]any{
			"kind": "resolve_conflicts", "project": project, "owner": owner, "repo": repo, "number": n,
		})
		return ctx.Status(http.StatusTooManyRequests).Error(err.Error())
	}

	selector := fmt.Sprintf("https://github.com/%s/%s/pull/%d", owner, repo, n)
	detail, viewErr := ghpr.ViewPRDetailOpts(ctx.Context(), s.ghRun(), cwd, selector, ghpr.PRDetailOptions{})
	if viewErr != nil {
		s.auditAction(ctx, audit.ActionSessionStart, viewErr, map[string]any{
			"kind": "resolve_conflicts", "project": project, "owner": owner, "repo": repo, "number": n,
		})
		return s.prAddressRedirect(ctx, owner, repo, n, project, "", viewErr, http.StatusFound)
	}
	if ghpr.IsTerminal(detail.State) {
		closed := fmt.Errorf("pull request is %s", strings.ToLower(detail.State))
		s.auditAction(ctx, audit.ActionSessionStart, closed, map[string]any{
			"kind": "resolve_conflicts", "project": project, "owner": owner, "repo": repo, "number": n,
		})
		return s.prAddressRedirect(ctx, owner, repo, n, project, "", closed, http.StatusFound)
	}
	primary := ""
	if s.cfg != nil {
		primary = s.cfg.ProjectPrimaryBranch(project)
	}
	if gitworktree.IsProtectedBranch(detail.HeadRef, primary) {
		denied := fmt.Errorf("refusing to resolve conflicts on protected branch %q", detail.HeadRef)
		s.auditAction(ctx, audit.ActionSessionStart, denied, map[string]any{
			"kind": "resolve_conflicts", "project": project, "owner": owner, "repo": repo, "number": n,
		})
		return s.prAddressRedirect(ctx, owner, repo, n, project, "", denied, http.StatusFound)
	}

	actor := s.fixActor(ctx)
	model := strings.TrimSpace(ctx.PostFormValue("model"))
	res, startErr := s.bot.StartResolveConflicts(bot.ResolveConflictsOpts{
		Project: project, Actor: actor,
		Owner: owner, Repo: repo, Number: n,
		Title: detail.Title, URL: detail.URL, State: detail.State,
		HeadSHA: detail.HeadSHA, HeadRef: detail.HeadRef, BaseRef: detail.BaseRef,
		Model: model,
		Extra: ctx.PostFormValue("extra"),
	})
	return s.handleAddressResult(ctx, startErr, res, addressRedirectContext{
		Kind: "resolve_conflicts", Project: project, Owner: owner, Repo: repo, Number: n, Model: model,
	})
}

func (s *Server) postPRUpdateBranch(ctx *hime.Context) error {
	owner := strings.TrimSpace(ctx.PathValue("owner"))
	repo := strings.TrimSpace(ctx.PathValue("repo"))
	n, err := strconv.Atoi(strings.TrimSpace(ctx.PathValue("n")))
	if err != nil || n <= 0 {
		return ctx.Status(http.StatusBadRequest).Error("invalid PR number")
	}
	project := strings.TrimSpace(ctx.PostFormValue("project"))
	method, methodOK := ghpr.NormalizeBranchUpdateMethod(ctx.PostFormValue("method"))

	fail := func(err error) error {
		return s.prRedirectAlert(ctx, owner, repo, n, project, userFacingErr(err), "Update branch failed")
	}

	project, ref, cwd, err := s.resolveCatalogRepoAccess(ctx, project, owner, repo)
	if err != nil {
		return fail(err)
	}
	owner, repo = ref.Owner, ref.Repo
	detailMap := map[string]any{
		"owner": owner, "repo": repo, "number": n, "project": project,
		"method": string(method),
	}
	userID, _ := s.sessionIdentity(ctx)
	if !s.cfg.ResolveCapabilities(project, userID).GithubWrites {
		denied := errors.New("not allowed to update branches for this project")
		s.auditAction(ctx, audit.ActionPRUpdateBranch, denied, detailMap)
		return ctx.Status(http.StatusForbidden).Error("forbidden: " + denied.Error())
	}
	if !methodOK {
		bad := errors.New("choose merge or rebase")
		s.auditAction(ctx, audit.ActionPRUpdateBranch, bad, detailMap)
		return fail(bad)
	}

	snap, viewErr := ghpr.ViewPRBranchWith(ctx.Context(), s.ghRun(), cwd, owner, repo, n)
	if viewErr != nil {
		s.auditAction(ctx, audit.ActionPRUpdateBranch, viewErr, detailMap)
		return fail(viewErr)
	}
	primary := ""
	if s.cfg != nil {
		primary = s.cfg.ProjectPrimaryBranch(project)
	}
	if gitworktree.IsProtectedBranch(snap.HeadName, primary) {
		denied := fmt.Errorf("refusing to update protected branch %q", snap.HeadName)
		s.auditAction(ctx, audit.ActionPRUpdateBranch, denied, detailMap)
		return fail(denied)
	}
	if s.bot != nil && snap.HeadOID != "" && snap.BaseOID != "" {
		if st, ok := s.bot.CurrentMergeStatus(owner, repo, n, snap.HeadOID, snap.BaseOID); ok {
			switch {
			case strings.EqualFold(st.MergeStateStatus, "DIRTY"), strings.EqualFold(st.Mergeable, "CONFLICTING"):
				conflict := errors.New("this pull request has merge conflicts; use Resolve conflicts")
				s.auditAction(ctx, audit.ActionPRUpdateBranch, conflict, detailMap)
				return fail(conflict)
			case strings.EqualFold(st.MergeStateStatus, "CLEAN"):
				clean := errors.New("branch is already up to date with the base")
				s.auditAction(ctx, audit.ActionPRUpdateBranch, clean, detailMap)
				return fail(clean)
			}
		}
	}

	res, err := ghpr.UpdatePRBranchWith(ctx.Context(), s.ghRun(), cwd, snap, method, ctx.PostFormValue("expected_head"))
	if err != nil {
		s.auditAction(ctx, audit.ActionPRUpdateBranch, err, detailMap)
		return fail(err)
	}
	s.auditAction(ctx, audit.ActionPRUpdateBranch, nil, detailMap)
	if s.bot != nil {
		s.bot.ScheduleRepoFetch(project, cwd, fmt.Sprintf("project=%s %s/%s", project, owner, repo))
	}
	msg := "Updated branch (" + string(res.Method) + ")"
	return s.prRedirect(ctx, owner, repo, n, project, msg, nil)
}
