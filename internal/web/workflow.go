package web

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/moonrhythm/hime"

	"github.com/acoshift/grokwork/internal/bot"
	"github.com/acoshift/grokwork/internal/clickup"
	"github.com/acoshift/grokwork/internal/config"
	"github.com/acoshift/grokwork/internal/ghpr"
	"github.com/acoshift/grokwork/internal/gitworktree"
	"github.com/acoshift/grokwork/internal/linear"
	"github.com/acoshift/grokwork/internal/reviewstore"
	"github.com/acoshift/grokwork/internal/sessionstore"
)

// ghRun returns the injectable Runner (tests set s.ghRunner).
func (s *Server) ghRun() ghpr.Runner {
	if s != nil && s.ghRunner != nil {
		return s.ghRunner
	}
	return nil // ghpr *With treats nil as default
}

func (s *Server) linearClient(project string) *linear.Client {
	key := s.cfg.ProjectLinearAPIKey(project)
	if s.linearNew != nil {
		return s.linearNew(key)
	}
	return linear.New(key)
}

func (s *Server) clickupClient(project string) *clickup.Client {
	key := s.cfg.ProjectClickUpAPIKey(project)
	if s.clickupNew != nil {
		return s.clickupNew(key)
	}
	return clickup.New(key)
}

func (s *Server) projectPath(name string) (string, error) {
	path, ok := s.cfg.ProjectPath(name)
	if !ok {
		return "", fmt.Errorf("unknown project %q", name)
	}
	return path, nil
}

// resolveCatalogRepo ensures owner/repo is in the project's GitHub catalog (authorization boundary).
// If project is empty, finds the first project whose catalog contains the repo.
// cwd is the local git checkout for that repo (project root for single-repo projects;
// project root/<repo> for multi-repo folder layouts).
func (s *Server) resolveCatalogRepo(ctx context.Context, project, owner, repo string) (proj string, ref config.GitHubRepoRef, cwd string, err error) {
	owner = strings.TrimSpace(owner)
	repo = strings.TrimSpace(repo)
	project = strings.TrimSpace(project)
	if owner == "" || repo == "" {
		return "", config.GitHubRepoRef{}, "", fmt.Errorf("owner and repo are required")
	}
	if project != "" {
		root, pErr := s.projectPath(project)
		if pErr != nil {
			return "", config.GitHubRepoRef{}, "", pErr
		}
		cat, cErr := s.cfg.ProjectRepoCatalogWith(ctx, project, nil)
		if cErr != nil {
			return "", config.GitHubRepoRef{}, "", cErr
		}
		ref, err = config.ResolveRepoPicker(cat, owner, repo)
		if err != nil {
			return "", config.GitHubRepoRef{}, "", fmt.Errorf("repository %s/%s is not in project %q catalog", owner, repo, project)
		}
		// Prefer the local checkout for the selected repo (multi-repo folder
		// layout). Fall back to the project root so gh --repo callers still work
		// when a child checkout is missing or the path is not a git root.
		if local, lErr := gitworktree.ResolveLocalRepo(ctx, root, ref.Owner, ref.Repo); lErr == nil {
			return project, ref, local, nil
		}
		return project, ref, root, nil
	}
	for _, name := range s.cfg.ProjectNames() {
		cat, cErr := s.cfg.ProjectRepoCatalogWith(ctx, name, nil)
		if cErr != nil || len(cat) == 0 {
			continue
		}
		r, rErr := config.ResolveRepoPicker(cat, owner, repo)
		if rErr != nil {
			continue
		}
		root, pErr := s.projectPath(name)
		if pErr != nil {
			continue
		}
		local, lErr := gitworktree.ResolveLocalRepo(ctx, root, r.Owner, r.Repo)
		if lErr != nil {
			// Catalog match is enough for authorization; fall back to project root
			// so gh --repo callers still work when the local checkout is missing.
			return name, r, root, nil
		}
		return name, r, local, nil
	}
	return "", config.GitHubRepoRef{}, "", fmt.Errorf("repository %s/%s is not in any project catalog", owner, repo)
}

// issuesList renders the issues page shell immediately. The table is loaded via
// /partials/issues/table (hx-trigger=load) so navigation is not blocked on gh.
func (s *Server) issuesList(ctx *hime.Context) error {
	d, err := s.issuesPageShell(ctx)
	if err != nil {
		return err
	}
	return s.viewPage(ctx, "issues", d)
}

// partialIssuesTable streams the issues table (and Fix bar) after the shell paints.
func (s *Server) partialIssuesTable(ctx *hime.Context) error {
	d, err := s.issuesPageShell(ctx)
	if err != nil {
		return err
	}
	if d.Error != "" && d.ActiveOwner == "" {
		// Catalog/access error already set; still render empty table region.
		return s.viewFragment(ctx, "issues", "issues_table", d)
	}
	s.loadIssuesInto(&d, ctx)
	return s.viewFragment(ctx, "issues", "issues_table", d)
}

// issuesPageShell resolves project access, catalog, and filter UI state without
// calling GitHub. Shared by the full page and the table partial.
func (s *Server) issuesPageShell(ctx *hime.Context) (pageData, error) {
	project := strings.TrimSpace(ctx.PathValue("project"))
	if project == "" {
		// Partial uses query param so it can be shared with filter form values.
		project = strings.TrimSpace(ctx.FormValue("project"))
	}
	if err := s.ensureProjectAccess(ctx, project); err != nil {
		return pageData{}, ctx.Status(http.StatusForbidden).Error(err.Error())
	}
	if _, err := s.projectPath(project); err != nil {
		return pageData{}, ctx.Status(http.StatusNotFound).Error(err.Error())
	}
	catalog, err := s.cfg.ProjectRepoCatalogWith(ctx.Context(), project, nil)
	if err != nil {
		return pageData{}, ctx.Status(http.StatusBadRequest).Error(err.Error())
	}
	owner := strings.TrimSpace(ctx.FormValue("owner"))
	repo := strings.TrimSpace(ctx.FormValue("repo"))
	active, err := config.ResolveRepoPicker(catalog, owner, repo)
	d := s.basePage(ctx)
	d.Title = project + " · Issues"
	d.IsIssues = true
	d.Project = project
	d.RepoCatalog = catalog
	d.Flash = strings.TrimSpace(ctx.FormValue("ok"))
	d.CanCreateIssue = s.canCreateIssue(d, project)
	// Bulk Fix is a ship task; the confirm modal's Default names the task model.
	s.attachModelPicker(&d, project, s.cfg.TaskModel())
	if err != nil {
		// Still render page with error if catalog empty / bad picker.
		d.Error = err.Error()
		return d, nil
	}
	state := strings.TrimSpace(ctx.FormValue("state"))
	if state == "" {
		state = defaultIssueListState
	}
	d.ActiveOwner = active.Owner
	d.ActiveRepo = active.Repo
	d.IssueState = state
	if e := strings.TrimSpace(ctx.FormValue("err")); e != "" {
		d.Error = e
	}
	return d, nil
}

const (
	issueListTTL          = 20 * time.Second
	issueListMaxEntries   = 32
	issueListLimit        = 40
	defaultIssueListState = "active"
)

type issueListCacheEntry struct {
	issues []ghpr.IssueInfo
	at     time.Time
}

// loadIssuesInto fetches (or reuses a short-TTL cache of) GitHub issues and
// applies the FIXING overlay. state=active is GitHub-open (both partitions);
// state=open and state=fixing split that set by whether a non-terminal Fixes
// session is bound.
func (s *Server) loadIssuesInto(d *pageData, ctx *hime.Context) {
	if d == nil || d.ActiveOwner == "" || d.ActiveRepo == "" {
		return
	}
	project := d.Project
	path, err := s.projectPath(project)
	if err != nil {
		d.Error = err.Error()
		return
	}
	state := d.IssueState
	if state == "" {
		state = defaultIssueListState
	}
	// "fixing" is a grokwork overlay on open GitHub issues. "active" is the
	// union; "open" and "fixing" partition it: open = no active Fixes session;
	// fixing = has one.
	ghState := state
	if state == "active" || state == "fixing" {
		ghState = "open"
	}
	cacheKey := project + "\x00" + d.ActiveOwner + "\x00" + d.ActiveRepo + "\x00" + ghState

	issues, listErr := s.cachedListIssues(ctx.Context(), cacheKey, path, ghpr.IssueListOpts{
		Owner: d.ActiveOwner,
		Repo:  d.ActiveRepo,
		State: ghState,
		Limit: issueListLimit,
	})
	if listErr == nil {
		issues = s.annotateGitHubIssueWorkState(project, d.ActiveOwner, d.ActiveRepo, issues)
		switch state {
		case "fixing":
			filtered := issues[:0]
			for _, iss := range issues {
				if iss.WorkState == bot.IssueWorkStateFixing {
					filtered = append(filtered, iss)
				}
			}
			issues = filtered
		case "open":
			filtered := issues[:0]
			for _, iss := range issues {
				if iss.WorkState != bot.IssueWorkStateFixing {
					filtered = append(filtered, iss)
				}
			}
			issues = filtered
		}
		d.Issues = issues
	} else if d.Error == "" {
		d.Error = listErr.Error()
	}
}

func (s *Server) cachedListIssues(ctx context.Context, key, path string, opts ghpr.IssueListOpts) ([]ghpr.IssueInfo, error) {
	now := time.Now()
	s.issueListMu.Lock()
	if e, ok := s.issueLists[key]; ok && now.Sub(e.at) < issueListTTL {
		issues := append([]ghpr.IssueInfo(nil), e.issues...)
		s.issueListMu.Unlock()
		return issues, nil
	}
	s.issueListMu.Unlock()

	issues, err := ghpr.ListIssuesWith(ctx, s.ghRun(), path, opts)
	if err != nil {
		// Do not cache failures — retries should hit GitHub again.
		return nil, err
	}

	s.issueListMu.Lock()
	if s.issueLists == nil {
		s.issueLists = map[string]issueListCacheEntry{}
	}
	for k, e := range s.issueLists {
		if now.Sub(e.at) >= issueListTTL {
			delete(s.issueLists, k)
		}
	}
	if len(s.issueLists) >= issueListMaxEntries {
		oldest, oldestAt := "", now
		for k, e := range s.issueLists {
			if e.at.Before(oldestAt) {
				oldest, oldestAt = k, e.at
			}
		}
		delete(s.issueLists, oldest)
	}
	s.issueLists[key] = issueListCacheEntry{
		issues: append([]ghpr.IssueInfo(nil), issues...),
		at:     now,
	}
	s.issueListMu.Unlock()
	return issues, nil
}

// invalidateIssueListCache drops cached lists for a repo (after write mutations).
func (s *Server) invalidateIssueListCache(project, owner, repo string) {
	project = strings.TrimSpace(project)
	owner = strings.TrimSpace(owner)
	repo = strings.TrimSpace(repo)
	if project == "" || owner == "" || repo == "" {
		return
	}
	prefix := project + "\x00" + owner + "\x00" + repo + "\x00"
	s.issueListMu.Lock()
	defer s.issueListMu.Unlock()
	for k := range s.issueLists {
		if strings.HasPrefix(k, prefix) {
			delete(s.issueLists, k)
		}
	}
}

func (s *Server) issueDetail(ctx *hime.Context) error {
	project := strings.TrimSpace(ctx.PathValue("project"))
	if err := s.ensureProjectAccess(ctx, project); err != nil {
		return forbiddenProject(ctx, err)
	}
	nStr := strings.TrimSpace(ctx.PathValue("n"))
	n, err := strconv.Atoi(nStr)
	if err != nil || n <= 0 {
		return ctx.Status(http.StatusBadRequest).Error("invalid issue number")
	}
	path, err := s.projectPath(project)
	if err != nil {
		return ctx.Status(http.StatusNotFound).Error(err.Error())
	}
	catalog, _ := s.cfg.ProjectRepoCatalogWith(ctx.Context(), project, nil)
	owner := strings.TrimSpace(ctx.FormValue("owner"))
	repo := strings.TrimSpace(ctx.FormValue("repo"))
	_, active, _, err := s.resolveCatalogRepo(ctx.Context(), project, owner, repo)
	if err != nil {
		// default first catalog entry when owner/repo omitted
		if owner == "" && repo == "" && len(catalog) > 0 {
			active = catalog[0]
		} else {
			return ctx.Status(http.StatusForbidden).Error(err.Error())
		}
	}
	info, viewErr := ghpr.ViewIssueWith(ctx.Context(), s.ghRun(), path, n, active.Owner, active.Repo)
	if viewErr == nil {
		annotated := s.annotateGitHubIssueWorkState(project, active.Owner, active.Repo, []ghpr.IssueInfo{info})
		if len(annotated) > 0 {
			info = annotated[0]
		}
	}
	d := s.basePage(ctx)
	d.Title = fmt.Sprintf("%s/%s#%d", active.Owner, active.Repo, n)
	d.IsIssues = true
	d.Project = project
	d.RepoCatalog = catalog
	d.ActiveOwner = active.Owner
	d.ActiveRepo = active.Repo
	d.Issue = info
	d.Flash = strings.TrimSpace(ctx.FormValue("ok"))
	if e := strings.TrimSpace(ctx.FormValue("err")); e != "" {
		d.Error = e
	} else if viewErr != nil {
		d.Error = viewErr.Error()
	}
	d.ShowFixPicker = ctx.FormValue("picker") == "1"
	s.attachFixPicker(&d, project, active.Owner, active.Repo, n, "")
	if d.ShowFixPicker || len(d.FixHits) > 1 {
		d.ShowFixPicker = true
	}
	// Feature hub: every bound session (including done/abandoned) plus a
	// provenance URL for session-row crumbs. includeTerminal is deliberate —
	// finished units are the history of the feature, not clutter.
	if s.bot != nil {
		d.IssueSessions = s.bot.FindByIssue(project, active.Owner, active.Repo, n, true)
	}
	d.IssueBackURL = "/projects/" + url.PathEscape(project) + "/issues/" + nStr +
		"?owner=" + url.QueryEscape(active.Owner) + "&repo=" + url.QueryEscape(active.Repo)
	// Phase 2 breakdown: parse any tasklist in the body (marker is documentation
	// only — the parser does not require <!-- grokwork:tasklist -->).
	d.IssueTasklist = bot.ParseTasklist(d.Issue.Body)
	d.CanPlanFeature = d.CanStartSession
	d.IsPlanIssue = bot.HasPlanLabel(d.Issue.Labels)
	d.TasklistTotal = len(d.IssueTasklist)
	for _, it := range d.IssueTasklist {
		if it.Checked {
			d.TasklistDone++
		}
	}
	// Implement is a ship task, so the modal's Default names the task model (not review).
	s.attachModelPicker(&d, project, s.cfg.TaskModel())
	return s.viewPage(ctx, "issue_detail", d)
}

// annotateGitHubIssueWorkState marks issues FIXING when a non-terminal session binds them with Fixes.
func (s *Server) annotateGitHubIssueWorkState(project, owner, repo string, issues []ghpr.IssueInfo) []ghpr.IssueInfo {
	if s == nil || s.bot == nil || len(issues) == 0 {
		return issues
	}
	active := s.bot.ActiveFixGitHubIssues(project, owner, repo)
	if len(active) == 0 {
		return issues
	}
	for i := range issues {
		// Only overlay FIXING on still-open GitHub issues.
		if !strings.EqualFold(issues[i].State, "open") {
			continue
		}
		if _, ok := active[issues[i].Number]; ok {
			issues[i].WorkState = bot.IssueWorkStateFixing
		}
	}
	return issues
}

// annotateLinearIssueWorkState marks Linear issues FIXING for active Fixes sessions.
func (s *Server) annotateLinearIssueWorkState(project string, issues []linear.Issue) []linear.Issue {
	if s == nil || s.bot == nil || len(issues) == 0 {
		return issues
	}
	active := s.bot.ActiveFixLinearIssues(project)
	if len(active) == 0 {
		return issues
	}
	for i := range issues {
		id := sessionstore.NormalizeLinearIdentifier(issues[i].Identifier)
		if _, ok := active[id]; ok {
			issues[i].WorkState = bot.IssueWorkStateFixing
		}
	}
	return issues
}

func (s *Server) linearList(ctx *hime.Context) error {
	project := strings.TrimSpace(ctx.PathValue("project"))
	if err := s.ensureProjectAccess(ctx, project); err != nil {
		return forbiddenProject(ctx, err)
	}
	if !s.cfg.ProjectLinearEnabled(project) {
		return ctx.Status(http.StatusNotFound).Error("Linear is not enabled for this project")
	}
	if !s.cfg.ProjectLinearCanResolve(project) {
		d := s.basePage(ctx)
		d.Title = "Linear · " + project
		d.IsLinear = true
		d.Project = project
		d.Error = "Linear enabled but no API key (config or LINEAR_API_KEY_<PROJECT>)"
		return s.viewPage(ctx, "linear_issues", d)
	}
	team := s.cfg.ProjectLinearTeamKey(project)
	client := s.linearClient(project)
	issues, listErr := client.ListTeamIssues(ctx.Context(), team, 40)
	if listErr == nil {
		issues = s.annotateLinearIssueWorkState(project, issues)
	}
	d := s.basePage(ctx)
	d.Title = "Linear · " + project
	d.IsLinear = true
	d.Project = project
	d.LinearTeam = team
	d.LinearIssues = issues
	d.LinearEnabled = true
	if listErr != nil {
		d.Error = listErr.Error()
	}
	return s.viewPage(ctx, "linear_issues", d)
}

func (s *Server) linearDetail(ctx *hime.Context) error {
	project := strings.TrimSpace(ctx.PathValue("project"))
	if err := s.ensureProjectAccess(ctx, project); err != nil {
		return forbiddenProject(ctx, err)
	}
	id := strings.TrimSpace(ctx.PathValue("identifier"))
	if !s.cfg.ProjectLinearEnabled(project) {
		return ctx.Status(http.StatusNotFound).Error("Linear is not enabled for this project")
	}
	client := s.linearClient(project)
	issue, err := client.GetByIdentifier(ctx.Context(), id)
	if strings.TrimSpace(issue.Identifier) == "" {
		issue.Identifier = id
	}
	if err == nil {
		annotated := s.annotateLinearIssueWorkState(project, []linear.Issue{issue})
		if len(annotated) > 0 {
			issue = annotated[0]
		}
	}
	d := s.basePage(ctx)
	d.Title = id + " · " + project
	d.IsLinear = true
	d.Project = project
	d.LinearTeam = s.cfg.ProjectLinearTeamKey(project)
	d.LinearIssue = issue
	d.LinearEnabled = true
	d.Flash = strings.TrimSpace(ctx.FormValue("ok"))
	if e := strings.TrimSpace(ctx.FormValue("err")); e != "" {
		d.Error = e
	} else if err != nil {
		d.Error = err.Error()
	}
	d.ShowFixPicker = ctx.FormValue("picker") == "1"
	s.attachFixPicker(&d, project, "", "", 0, id)
	if d.ShowFixPicker || len(d.FixHits) > 1 {
		d.ShowFixPicker = true
	}
	s.attachModelPicker(&d, project, s.cfg.TaskModel())
	return s.viewPage(ctx, "linear_detail", d)
}

func (s *Server) prDetail(ctx *hime.Context) error {
	d, err := s.prDetailPageData(ctx, true)
	if err != nil {
		return err
	}
	return s.viewPage(ctx, "pr_detail", d)
}

// partialPRGates re-renders the shippability strip (Checks / reviews / mergeable)
// after an sse:ship tick. The PR poller updates session store checks; this partial
// re-views GitHub so the detail page reflects live CI without a full reload.
// Merge status comes from the retained cache, not from this view.
func (s *Server) partialPRGates(ctx *hime.Context) error {
	d, err := s.prDetailPageData(ctx, false)
	if err != nil {
		return err
	}
	return s.viewFragment(ctx, "pr_detail", "pr_gates", d)
}

// partialPRBranch re-renders Resolve conflicts / Update branch when the
// retained merge status changes. The actions live in the rail, which the
// gates strip does not include, and a page that opened on "calculating"
// would otherwise keep them hidden until a full reload.
func (s *Server) partialPRBranch(ctx *hime.Context) error {
	d, err := s.prDetailPageData(ctx, false)
	if err != nil {
		return err
	}
	s.attachModelPicker(&d, d.Project, s.cfg.EffectiveReviewModel())
	return s.viewFragment(ctx, "pr_detail", "pr_branch_actions", d)
}

// partialPRMerge re-renders the ship rail while a background merge is running.
func (s *Server) partialPRMerge(ctx *hime.Context) error {
	d, err := s.prDetailPageData(ctx, true)
	if err != nil {
		return err
	}
	return s.viewFragment(ctx, "pr_detail", "pr_merge_rail", d)
}

// partialPRState re-renders the OPEN / MERGING / MERGED badge.
func (s *Server) partialPRState(ctx *hime.Context) error {
	d, err := s.prDetailPageData(ctx, false)
	if err != nil {
		return err
	}
	return s.viewFragment(ctx, "pr_detail", "pr_state_badge", d)
}

// partialPRFlash re-renders the merge flash so "Merging — Waiting for checks"
// can disappear on the sse:ship tick that reports the merge finished.
func (s *Server) partialPRFlash(ctx *hime.Context) error {
	d, err := s.prDetailPageData(ctx, false)
	if err != nil {
		return err
	}
	d.Flash = visiblePRFlash(strings.TrimSpace(ctx.FormValue("ok")), d.PRMerging)
	return s.viewFragment(ctx, "pr_detail", "pr_flash", d)
}

// prDetailPageData loads PR detail for the full page or the gates partial.
// full=true attaches flash/error query params, fix picker, team review table,
// and reviewer options; the gates partial only needs the strip fields.
func (s *Server) prDetailPageData(ctx *hime.Context, full bool) (pageData, error) {
	owner := strings.TrimSpace(ctx.PathValue("owner"))
	repo := strings.TrimSpace(ctx.PathValue("repo"))
	nStr := strings.TrimSpace(ctx.PathValue("n"))
	n, err := strconv.Atoi(nStr)
	if err != nil || n <= 0 || owner == "" || repo == "" {
		return pageData{}, ctx.BadRequest("invalid PR path")
	}
	project := strings.TrimSpace(ctx.FormValue("project"))
	project, ref, cwd, err := s.resolveCatalogRepoAccess(ctx, project, owner, repo)
	if err != nil {
		return pageData{}, ctx.Forbidden(err.Error())
	}
	owner, repo = ref.Owner, ref.Repo
	selector := fmt.Sprintf("https://github.com/%s/%s/pull/%d", owner, repo, n)
	// The gates partial repaints the strip on sse:ship. It does not render the
	// conversation, so it must not pay for comments on every tick.
	// A fresh poller snapshot is enough for that strip. Mergeability is not on
	// the live call either: GitHub calculates it lazily, and the page reads a
	// status the background cycle already retained.
	var detail ghpr.PRDetail
	var viewErr error
	cached := false
	if !full && s.bot != nil {
		if d, ok := s.bot.FreshPolledPR(project, owner, repo, n); ok {
			detail = d
			cached = true
		}
	}
	if !cached {
		detail, viewErr = ghpr.ViewPRDetailOpts(ctx.Context(), s.ghRun(), cwd, selector, ghpr.PRDetailOptions{Comments: full})
	}
	if viewErr == nil {
		s.applyCachedMergeStatus(ctx.Context(), project, cwd, owner, repo, n, &detail)
	}
	d := s.basePage(ctx)
	d.Title = fmt.Sprintf("%s/%s#%d", owner, repo, n)
	d.IsShip = true
	d.Project = project
	d.ActiveOwner = owner
	d.ActiveRepo = repo
	d.PR = detail
	d.PRNumber = n
	// The branch rail refreshes from this same load (full page and the
	// sse:ship partial). The button must not render where the POST would 403.
	if project != "" {
		d.CanUpdateBranch = d.CanGitHubWrite && s.cfg.ResolveCapabilities(project, d.UserID).GithubWrites
	}
	if full {
		d.Flash = strings.TrimSpace(ctx.FormValue("ok"))
		if e := strings.TrimSpace(ctx.FormValue("err")); e != "" {
			d.Error = e
			// alert= title is set by action redirects (e.g. merge failed) so
			// the shell opens appAlert with the error text.
			d.ErrorAlertTitle = strings.TrimSpace(ctx.FormValue("alert"))
		} else if viewErr != nil {
			d.Error = viewErr.Error()
		}
		d.ShowFixPicker = ctx.FormValue("picker") == "1"
		if s.bot != nil && project != "" {
			// Address reuse: work units only (agent reviews are SessionKindPRReview).
			d.FixHits = s.bot.FindByPR(project, owner, repo, n, false)
			if d.ShowFixPicker || len(d.FixHits) > 1 {
				d.ShowFixPicker = true
			}
			// Sessions list + head link: every bind, including agent reviews and
			// terminal units (a merged PR must still lead back to the work that
			// produced it). Prefer a non-review unit for the head jump so "Go to
			// session" opens the Address target when both kinds are present.
			if bound := s.bot.FindPRSessions(project, owner, repo, n); len(bound) > 0 {
				d.PRSessions = bound
				d.PRSessionCount = len(bound)
				d.PRSessionThreadID = bound[0].ThreadID
				for _, h := range bound {
					if h.SessionKind != sessionstore.SessionKindPRReview {
						d.PRSessionThreadID = h.ThreadID
						break
					}
				}
			}
			d.PRBackURL = "/prs/" + url.PathEscape(owner) + "/" + url.PathEscape(repo) + "/" + nStr +
				"?project=" + url.QueryEscape(project)
			s.attachPRAsk(&d, project, owner, repo, n)
		}
		s.attachModelPicker(&d, project, s.cfg.EffectiveReviewModel())
		// Mirrors postPRGitHubReview's gate: feature + web role (CanGitHubWrite)
		// AND the per-project githubWrites capability.
		d.CanGitHubReview = d.CanGitHubWrite && s.cfg.ResolveCapabilities(project, d.UserID).GithubWrites
	} else if viewErr != nil {
		d.Error = viewErr.Error()
	}
	if store := s.reviewsStore(); store != nil {
		bucket := store.ListForPR(owner, repo, n)
		head := detail.HeadSHA
		if head == "" {
			head = bucket.LastHeadSHA
		}
		label, _, _ := reviewstore.TeamRollup(bucket, head)
		d.TeamRollup = label
		d.TeamRollupText = teamRollupText(label)
		d.TeamRollupBadge = teamRollupBadge(label)
		if full {
			d.TeamReviews = buildTeamReviewRows(bucket, head)
			for _, req := range bucket.Requests {
				if req.Status == reviewstore.StatusPending {
					d.TeamPendingRequests = append(d.TeamPendingRequests, req)
				}
			}
		}
	}
	if full && d.CanPRReview {
		d.ReviewerOptions = s.reviewerOptions(project)
	}
	if viewErr == nil {
		d.PRGates, d.PRShipReady = buildPRGates(detail, d.TeamRollup)
	}
	if s.bot != nil {
		if job, ok := s.bot.MergeJobFor(owner, repo, n); ok {
			d.PRMergeJob = job
			d.PRMerging = job.Active()
		}
	}
	d.Flash = visiblePRFlash(d.Flash, d.PRMerging)
	return d, nil
}

// visiblePRFlash hides the in-progress merge banner once that merge is no
// longer running. The redirect query still says "Merging — Waiting for checks"
// after success, and a full reload must not keep that banner up.
func visiblePRFlash(flash string, merging bool) string {
	flash = strings.TrimSpace(flash)
	if flash == "" || merging {
		return flash
	}
	if strings.HasPrefix(flash, "Merging") {
		return ""
	}
	return flash
}

// mergeStatusCalculating is a page-only stand-in, not a GitHub mergeStateStatus.
// An open PR on an active project with no current cache is still being calculated.
const mergeStatusCalculating = "CALCULATING"

// applyCachedMergeStatus fills mergeable and mergeStateStatus from the
// background cache when that status is still current for the view's head and
// base tip. The view payload's own merge fields are dropped: the page did not
// ask GitHub to calculate them, and a stale or missing cache must not look
// resolved. An open PR with no current status shows as calculating. An inactive
// project neither reads the cache nor starts a calculation, so it stays unresolved.
func (s *Server) applyCachedMergeStatus(ctx context.Context, project, cwd, owner, repo string, n int, detail *ghpr.PRDetail) {
	if detail == nil {
		return
	}
	detail.Mergeable = ""
	detail.MergeStateStatus = ""
	if s == nil || s.bot == nil || s.cfg == nil || s.cfg.ProjectDisabled(project) {
		return
	}
	if !ghpr.IsTerminal(detail.State) {
		detail.BaseSHA = s.bot.AlignMergeBaseSHA(ctx, project, cwd, owner, repo, detail.BaseRef, detail.BaseSHA)
	}
	st, ok := s.bot.CurrentMergeStatus(owner, repo, n, detail.HeadSHA, detail.BaseSHA)
	if !ok {
		if !ghpr.IsTerminal(detail.State) {
			detail.MergeStateStatus = mergeStatusCalculating
		}
		return
	}
	detail.Mergeable = st.Mergeable
	detail.MergeStateStatus = st.MergeStateStatus
}

// prGate is one fact on the PR detail shippability strip.
type prGate struct {
	Label string
	Value string
	Class string // "ok" | "warn" | "err" | "" (neutral / pending)
	Hint  string
}

// buildPRGates turns the PR snapshot + team rollup into the header gate strip
// and reports whether every gate is green (drives the merge affordance).
// Merge status prefers GitHub mergeStateStatus (BLOCKED/DIRTY/…) over mergeable.
func buildPRGates(pr ghpr.PRDetail, teamRollup string) ([]prGate, bool) {
	checks := strings.TrimSpace(pr.Checks)
	cg := prGate{Label: "Checks", Value: checks}
	switch {
	case checks == "":
		cg.Value = "—"
		cg.Hint = "no CI reported"
	case ghpr.ChecksFailing(checks):
		cg.Class = "err"
		cg.Hint = "failing"
	case strings.Contains(checks, "…"):
		cg.Hint = "running"
	default:
		cg.Class = "ok"
		cg.Hint = "green"
	}

	tg := prGate{Label: "Team review", Value: teamRollupText(teamRollup)}
	switch teamRollup {
	case reviewstore.RollupApproved:
		tg.Class = "ok"
	case reviewstore.RollupChangesRequested:
		tg.Class = "warn"
	case reviewstore.RollupStaleApprovals:
		tg.Hint = "head moved since approval"
	case reviewstore.RollupReviewRequested:
		tg.Hint = "waiting on reviewer"
	}

	gg := prGate{Label: "GitHub review", Value: pr.ReviewDecision}
	switch pr.ReviewDecision {
	case "APPROVED":
		gg.Class = "ok"
	case "CHANGES_REQUESTED":
		gg.Class = "warn"
	case "":
		gg.Value = "—"
		gg.Hint = "not required"
	}

	// Prefer mergeStateStatus (protection-aware) over mergeable (git trees only).
	status := strings.ToUpper(strings.TrimSpace(pr.MergeStateStatus))
	mg := prGate{Label: "Merge status", Value: status}
	switch status {
	case "CLEAN":
		mg.Class = "ok"
	case "UNSTABLE":
		mg.Class = "warn"
		mg.Hint = "non-required checks"
	case "BLOCKED":
		mg.Class = "err"
		mg.Hint = "protection or reviews"
	case "DIRTY":
		mg.Class = "err"
		mg.Hint = "resolve conflicts"
	case "BEHIND":
		mg.Class = "err"
		mg.Hint = "update branch"
	case "HAS_HOOKS":
		mg.Class = "err"
		mg.Hint = "hooks/checks not satisfied"
	case "UNKNOWN":
		mg.Class = "warn"
		mg.Hint = "computing — not ready"
	case mergeStatusCalculating:
		mg.Value = "calculating"
		mg.Class = "pending"
	case "":
		// Older fixtures / gh without the field — fall back to mergeable.
		mg.Label = "Mergeable"
		mg.Value = pr.Mergeable
		switch pr.Mergeable {
		case "MERGEABLE":
			mg.Class = "ok"
		case "CONFLICTING":
			mg.Class = "err"
			mg.Hint = "resolve conflicts"
		case "":
			mg.Value = "—"
		}
	}

	checksOK := cg.Class == "ok" || checks == ""
	approved := teamRollup == reviewstore.RollupApproved || pr.ReviewDecision == "APPROVED"
	mergeOK := pr.Mergeable != "CONFLICTING" && ghpr.MergeStateAllowsShip(status)
	if status == "" {
		mergeOK = pr.Mergeable == "MERGEABLE"
	}
	ready := pr.State == "OPEN" && !pr.IsDraft && checksOK && mergeOK && approved
	return []prGate{cg, tg, gg, mg}, ready
}

func (s *Server) prDiffPage(ctx *hime.Context) error {
	owner := strings.TrimSpace(ctx.PathValue("owner"))
	repo := strings.TrimSpace(ctx.PathValue("repo"))
	nStr := strings.TrimSpace(ctx.PathValue("n"))
	n, err := strconv.Atoi(nStr)
	if err != nil || n <= 0 {
		return ctx.Status(http.StatusBadRequest).Error("invalid PR number")
	}
	project := strings.TrimSpace(ctx.FormValue("project"))
	project, ref, cwd, err := s.resolveCatalogRepoAccess(ctx, project, owner, repo)
	if err != nil {
		return ctx.Status(http.StatusForbidden).Error(err.Error())
	}
	owner, repo = ref.Owner, ref.Repo
	selector := fmt.Sprintf("https://github.com/%s/%s/pull/%d", owner, repo, n)
	var index ghpr.DiffIndex
	raw, diffErr := s.prPatch(ctx.Context(), cwd, selector)
	if diffErr == nil {
		index = ghpr.StatPatch(raw, ghpr.DefaultMaxIndexFiles)
	}
	d := s.basePage(ctx)
	d.Title = fmt.Sprintf("Diff · %s/%s#%d", owner, repo, n)
	d.IsShip = true
	d.Project = project
	d.ActiveOwner = owner
	d.ActiveRepo = repo
	d.PRNumber = n
	extra := url.Values{}
	if project != "" {
		extra.Set("project", project)
	}
	fragBase := fmt.Sprintf("/prs/%s/%s/%d/diff/file", url.PathEscape(owner), url.PathEscape(repo), n)
	d.DiffReview = buildDiffReview(index, fmt.Sprintf("pr:%s/%s#%d", owner, repo, n), func(f ghpr.FileStat) string {
		return fragBase + "?" + fragQuery(f, extra)
	})
	if diffErr != nil {
		d.Error = diffErr.Error()
	}
	return s.viewPage(ctx, "diff", d)
}

func (s *Server) sessionDiffPage(ctx *hime.Context) error {
	threadID := strings.TrimSpace(ctx.PathValue("threadID"))
	if threadID == "" {
		return ctx.Status(http.StatusBadRequest).Error("missing thread id")
	}
	if _, err := s.ensureThreadAccess(ctx, threadID); err != nil {
		return forbiddenProject(ctx, err)
	}
	ent, ok := s.sessions.Get(threadID)
	if !ok {
		return ctx.Status(http.StatusNotFound).Error("unknown session/thread")
	}
	cwd, project := s.resolveSessionDiffCwd(ctx.Context(), ent, threadID)
	base := s.sessionDiffBase(ctx.Context(), ent, cwd, ctx.FormValue("base"))
	var index ghpr.DiffIndex
	var diffErr error
	if cwd == "" {
		diffErr = fmt.Errorf("worktree no longer on disk for this session (project=%q)", project)
	} else {
		index, diffErr = ghpr.WorktreeDiffIndexWith(ctx.Context(), s.ghRun(), cwd, base)
	}
	d := s.basePage(ctx)
	d.Title = "Worktree diff · " + threadID
	d.IsSessions = true
	if project == "" {
		project = d.NavProject
	}
	d.Project = project
	d.ThreadID = threadID
	d.DiffBase = base
	extra := url.Values{"base": {base}}
	if project != "" {
		extra.Set("project", project)
	}
	fragBase := "/sessions/" + url.PathEscape(threadID) + "/diff/file"
	d.DiffReview = buildDiffReview(index, "s:"+threadID+":"+base, func(f ghpr.FileStat) string {
		return fragBase + "?" + fragQuery(f, extra)
	})
	if diffErr != nil {
		d.Error = diffErr.Error()
	}
	return s.viewPage(ctx, "diff", d)
}

// sessionDiffBase resolves the diff base ref.
// Priority: ?base= query → tracked PR baseRefName → closest local base
// (fewest commits from merge-base to HEAD) → HEAD.
// Hardcoding origin/main is wrong for backports (e.g. → prod): the worktree
// then looks like it adds/removes hundreds of unrelated files.
func (s *Server) sessionDiffBase(ctx context.Context, ent sessionstore.Entry, cwd, requested string) string {
	if b := strings.TrimSpace(requested); b != "" {
		if cwd != "" {
			return ghpr.PreferOriginRef(ctx, s.ghRun(), cwd, b)
		}
		return b
	}
	preferred := s.sessionPRBaseName(ctx, ent, cwd)
	if preferred == "" && s.cfg != nil && ent.Project != "" {
		preferred = s.cfg.ProjectPrimaryBranch(ent.Project)
	}
	if cwd != "" {
		return ghpr.ResolveDiffBaseRef(ctx, s.ghRun(), cwd, preferred)
	}
	if preferred != "" {
		// No repo to probe origin/*; keep the PR's short name.
		return preferred
	}
	return "HEAD"
}

// sessionPRBaseName returns the GitHub PR base branch short name when known
// (e.g. "prod"), without origin/ prefix.
func (s *Server) sessionPRBaseName(ctx context.Context, ent sessionstore.Entry, cwd string) string {
	ent.NormalizePRs()
	pr, ok := ent.PrimaryPR()
	if !ok {
		return ""
	}
	sel := pr.Selector()
	if sel == "" {
		return ""
	}
	// Prefer worktree cwd so gh uses the right repo; fall back to main checkout.
	repoDir := strings.TrimSpace(cwd)
	if repoDir == "" {
		repoDir = strings.TrimSpace(ent.MainCwd)
	}
	if repoDir == "" && ent.Project != "" {
		repoDir, _ = s.cfg.ProjectPath(ent.Project)
	}
	if repoDir == "" {
		return ""
	}
	base, err := ghpr.PRBaseRefWith(ctx, s.ghRun(), repoDir, sel)
	if err != nil {
		return ""
	}
	return base
}

// resolveSessionDiffCwd picks the session's on-disk git worktree for the
// worktree-diff page. It never falls back to the main project checkout or the
// bot process cwd — a removed/pruned worktree returns empty so the UI can show
// an error instead of an empty or misleading main-branch diff.
//
// A multi-repo project path is not itself a git checkout. When the session's
// PR branch is checked out in one child repo, that child is the diff root.
// A sibling sitting on a different branch is not.
func (s *Server) resolveSessionDiffCwd(ctx context.Context, ent sessionstore.Entry, threadID string) (cwd, project string) {
	project = strings.TrimSpace(ent.Project)
	mainCwd := strings.TrimSpace(ent.MainCwd)
	if mainCwd == "" && project != "" {
		if p, ok := s.cfg.ProjectPath(project); ok {
			mainCwd = p
		}
	}

	// Canonical / healed worktree under worktrees root (requires real git root).
	if path, onDisk := gitworktree.ResolveSessionWorktreePath(s.cfg.WorktreesRoot(), project, threadID, ent.Cwd, mainCwd); onDisk {
		return path, project
	}

	// Session metadata may have lost project/cwd while the worktree still exists.
	if d, ok := gitworktree.FindOnDiskByUnitID(s.cfg.WorktreesRoot(), threadID); ok && gitworktree.IsRepo(d.Path) {
		if project == "" {
			project = d.Project
		}
		return d.Path, project
	}

	// Live session cwd (includes worktreeIsolation=false where cwd is the main
	// checkout). Do not invent mainCwd when ent.Cwd is gone — that path is the
	// "worktree already removed" case and must surface as an error.
	if c := strings.TrimSpace(ent.Cwd); gitworktree.IsRepo(c) {
		return c, project
	}
	if child := nestedDiffCheckout(ctx, ent, mainCwd); child != "" {
		return child, project
	}
	return "", project
}

// nestedDiffCheckout is the child repo of a multi-repo project whose HEAD is
// the session's PR branch. A project path that is itself a git repo returns
// empty so a pruned worktree cannot fall back to that checkout.
func nestedDiffCheckout(ctx context.Context, ent sessionstore.Entry, projectPath string) string {
	projectPath = strings.TrimSpace(projectPath)
	if projectPath == "" || gitworktree.IsRepo(projectPath) {
		return ""
	}
	ent.NormalizePRs()
	if len(ent.PRs) == 0 {
		return ""
	}
	ordered := make([]sessionstore.TrackedPR, 0, len(ent.PRs)+1)
	if pr, ok := ent.PrimaryPR(); ok {
		ordered = append(ordered, pr)
	}
	ordered = append(ordered, ent.PRs...)
	seen := map[string]bool{}
	for _, pr := range ordered {
		pr.FillOwnerRepoFromURL()
		branch := gitworktree.NormalizeAdoptBranch(pr.HeadRef)
		if branch == "" || pr.Repo == "" {
			continue
		}
		key := pr.Owner + "/" + pr.Repo + "@" + branch
		if seen[key] {
			continue
		}
		seen[key] = true
		local, err := gitworktree.ResolveLocalRepo(ctx, projectPath, pr.Owner, pr.Repo)
		if err != nil || !gitworktree.IsRepo(local) {
			continue
		}
		if gitworktree.HeadBranch(ctx, local) == branch {
			return local
		}
	}
	return ""
}

// annotateClickUpTaskWorkState marks ClickUp tasks FIXING for active Fixes sessions.
func (s *Server) annotateClickUpTaskWorkState(project string, tasks []clickup.Task) []clickup.Task {
	if s == nil || s.bot == nil || len(tasks) == 0 {
		return tasks
	}
	active := s.bot.ActiveFixClickUpIssues(project)
	if len(active) == 0 {
		return tasks
	}
	for i := range tasks {
		keys := []string{}
		if cid := sessionstore.NormalizeClickUpCustomID(tasks[i].CustomID); cid != "" {
			keys = append(keys, strings.ToLower(cid))
		}
		if id := strings.TrimSpace(tasks[i].ID); id != "" {
			keys = append(keys, strings.ToLower(id))
		}
		for _, k := range keys {
			if _, ok := active[k]; ok {
				tasks[i].WorkState = bot.IssueWorkStateFixing
				break
			}
		}
	}
	return tasks
}

func (s *Server) clickupList(ctx *hime.Context) error {
	project := strings.TrimSpace(ctx.PathValue("project"))
	if err := s.ensureProjectAccess(ctx, project); err != nil {
		return forbiddenProject(ctx, err)
	}
	if !s.cfg.ProjectClickUpEnabled(project) {
		return ctx.Status(http.StatusNotFound).Error("ClickUp is not enabled for this project")
	}
	if !s.cfg.ProjectClickUpCanResolve(project) {
		d := s.basePage(ctx)
		d.Title = "ClickUp · " + project
		d.IsClickUp = true
		d.Project = project
		d.Error = "ClickUp enabled but no API key (config or CLICKUP_API_KEY_<PROJECT>)"
		return s.viewPage(ctx, "clickup_issues", d)
	}
	listID := s.cfg.ProjectClickUpListID(project)
	client := s.clickupClient(project)
	tasks, listErr := client.ListTasks(ctx.Context(), listID, 40)
	if listErr == nil {
		tasks = s.annotateClickUpTaskWorkState(project, tasks)
	}
	d := s.basePage(ctx)
	d.Title = "ClickUp · " + project
	d.IsClickUp = true
	d.Project = project
	d.ClickUpListID = listID
	d.ClickUpTasks = tasks
	d.ClickUpEnabled = true
	if listErr != nil {
		d.Error = listErr.Error()
	}
	return s.viewPage(ctx, "clickup_issues", d)
}

func (s *Server) clickupDetail(ctx *hime.Context) error {
	project := strings.TrimSpace(ctx.PathValue("project"))
	if err := s.ensureProjectAccess(ctx, project); err != nil {
		return forbiddenProject(ctx, err)
	}
	id := strings.TrimSpace(ctx.PathValue("id"))
	if !s.cfg.ProjectClickUpEnabled(project) {
		return ctx.Status(http.StatusNotFound).Error("ClickUp is not enabled for this project")
	}
	client := s.clickupClient(project)
	opts := clickup.GetOpts{Markdown: true}
	// Prefer custom id when PREFIX-N shape.
	if sessionstore.NormalizeClickUpCustomID(id) != "" && strings.Contains(id, "-") {
		ws := s.cfg.ProjectClickUpWorkspaceID(project)
		if ws != "" {
			opts.CustomTaskIDs = true
			opts.WorkspaceID = ws
		}
	}
	task, err := client.GetTask(ctx.Context(), id, opts)
	if err == nil {
		annotated := s.annotateClickUpTaskWorkState(project, []clickup.Task{task})
		if len(annotated) > 0 {
			task = annotated[0]
		}
	} else {
		// Still show the id shell for fix when resolve fails.
		if task.ID == "" && task.CustomID == "" {
			if strings.Contains(id, "-") {
				task.CustomID = sessionstore.NormalizeClickUpCustomID(id)
			} else {
				task.ID = id
			}
		}
	}
	d := s.basePage(ctx)
	d.Title = id + " · " + project
	d.IsClickUp = true
	d.Project = project
	d.ClickUpListID = s.cfg.ProjectClickUpListID(project)
	d.ClickUpTask = task
	d.ClickUpEnabled = true
	d.Flash = strings.TrimSpace(ctx.FormValue("ok"))
	if e := strings.TrimSpace(ctx.FormValue("err")); e != "" {
		d.Error = e
	} else if err != nil {
		d.Error = err.Error()
	}
	d.ShowFixPicker = ctx.FormValue("picker") == "1"
	s.attachFixPickerClickUp(&d, project, task)
	if d.ShowFixPicker || len(d.FixHits) > 1 {
		d.ShowFixPicker = true
	}
	s.attachModelPicker(&d, project, s.cfg.TaskModel())
	return s.viewPage(ctx, "clickup_detail", d)
}
