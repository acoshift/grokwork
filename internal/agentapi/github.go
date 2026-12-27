package agentapi

import (
	"cmp"
	"context"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/acoshift/grokwork/internal/agentauth"
	"github.com/acoshift/grokwork/internal/ghpr"
)

// GitHub reads for in-session agents. Every call names a repository through
// GitHubRepo, so the project's catalog is the limit of what a token reaches
// with the host's gh login.

const (
	ghBodyMaxRunes = 16_000
	// ghThreadMaxRunes bounds all comments of one kind in one result, so a long
	// conversation does not push the body out of the agent's context.
	ghThreadMaxRunes = 24_000
	ciLogMaxRunes    = 30_000
	ciRunsDefault    = 10
	ciRunsMax        = 30
	diffHunkMaxRunes = 60_000

	// MaxWaitSeconds is the longest a read waits for a run to finish. The bridge
	// client gives up on a call after two minutes.
	MaxWaitSeconds = 90
)

// ciPollInterval is how often a waiting ci_run_get asks GitHub again.
var ciPollInterval = 15 * time.Second

// GitHubRepo is one catalog repository. Dir is where gh runs.
type GitHubRepo struct {
	Owner string
	Repo  string
	Dir   string
}

func (r GitHubRepo) slug() string { return r.Owner + "/" + r.Repo }

func (r GitHubRepo) prURL(number int) string {
	return fmt.Sprintf("https://github.com/%s/%s/pull/%d", r.Owner, r.Repo, number)
}

// CommentRow is one comment on an issue, a pull request, or a ticket.
type CommentRow struct {
	Author    string    `json:"author,omitempty"`
	Body      string    `json:"body"`
	URL       string    `json:"url,omitempty"`
	CreatedAt time.Time `json:"createdAt,omitzero"`
}

// IssueList is issues_list's result. It names the repository that was read.
type IssueList struct {
	Owner  string     `json:"owner"`
	Repo   string     `json:"repo"`
	Issues []IssueRow `json:"issues"`
}

// IssueLinkedPR is a pull request that closes the issue.
type IssueLinkedPR struct {
	Number int    `json:"number"`
	Title  string `json:"title,omitempty"`
	State  string `json:"state,omitempty"`
	URL    string `json:"url,omitempty"`
}

// Issue is one GitHub issue with its conversation.
type Issue struct {
	Owner           string          `json:"owner"`
	Repo            string          `json:"repo"`
	Number          int             `json:"number"`
	Title           string          `json:"title"`
	State           string          `json:"state"`
	URL             string          `json:"url,omitempty"`
	Author          string          `json:"author,omitempty"`
	Labels          []string        `json:"labels,omitempty"`
	Body            string          `json:"body"`
	Comments        []CommentRow    `json:"comments,omitempty"`
	CommentsOmitted int             `json:"commentsOmitted,omitzero"`
	LinkedPRs       []IssueLinkedPR `json:"linkedPRs,omitempty"`
	Truncated       bool            `json:"truncated,omitzero"`
}

// CheckRow is one CI check. RunID and JobID are set for GitHub Actions jobs.
type CheckRow struct {
	Name   string `json:"name"`
	State  string `json:"state,omitempty"`
	Bucket string `json:"bucket,omitempty"`
	URL    string `json:"url,omitempty"`
	RunID  int64  `json:"runId,omitzero"`
	JobID  int64  `json:"jobId,omitzero"`
}

// ReviewRow is one submitted GitHub review.
type ReviewRow struct {
	Author      string    `json:"author,omitempty"`
	State       string    `json:"state"`
	Body        string    `json:"body,omitempty"`
	SubmittedAt time.Time `json:"submittedAt,omitzero"`
}

// ReviewThreadRow is the latest comment of one unresolved review thread.
type ReviewThreadRow struct {
	Path   string `json:"path"`
	Line   int    `json:"line,omitzero"`
	Author string `json:"author,omitempty"`
	Body   string `json:"body"`
	URL    string `json:"url,omitempty"`
}

// PullRequest is one pull request with its checks, reviews, and conversation.
// Errors lists the parts that could not be read, so an empty list is not taken
// for "there are none".
type PullRequest struct {
	Owner             string            `json:"owner"`
	Repo              string            `json:"repo"`
	Number            int               `json:"number"`
	Title             string            `json:"title"`
	State             string            `json:"state"`
	Draft             bool              `json:"draft,omitzero"`
	URL               string            `json:"url,omitempty"`
	Author            string            `json:"author,omitempty"`
	HeadRef           string            `json:"headRef,omitempty"`
	HeadSHA           string            `json:"headSha,omitempty"`
	BaseRef           string            `json:"baseRef,omitempty"`
	Additions         int               `json:"additions"`
	Deletions         int               `json:"deletions"`
	ChangedFiles      int               `json:"changedFiles"`
	Body              string            `json:"body"`
	ReviewDecision    string            `json:"reviewDecision,omitempty"`
	ChecksSummary     string            `json:"checksSummary,omitempty"`
	Checks            []CheckRow        `json:"checks,omitempty"`
	Reviews           []ReviewRow       `json:"reviews,omitempty"`
	ReviewsOmitted    int               `json:"reviewsOmitted,omitzero"`
	UnresolvedThreads []ReviewThreadRow `json:"unresolvedThreads,omitempty"`
	ThreadsOmitted    int               `json:"threadsOmitted,omitzero"`
	Comments          []CommentRow      `json:"comments,omitempty"`
	CommentsOmitted   int               `json:"commentsOmitted,omitzero"`
	Truncated         bool              `json:"truncated,omitzero"`
	Errors            []string          `json:"errors,omitempty"`
}

// PRDiffFile is one changed file without its patch.
type PRDiffFile struct {
	Path      string `json:"path"`
	OldPath   string `json:"oldPath,omitempty"`
	Status    string `json:"status"`
	Additions int    `json:"additions"`
	Deletions int    `json:"deletions"`
	Binary    bool   `json:"binary,omitzero"`
}

// PRDiff is the file list, or one file's patch when a path was asked for.
type PRDiff struct {
	Owner     string       `json:"owner"`
	Repo      string       `json:"repo"`
	Number    int          `json:"number"`
	Files     []PRDiffFile `json:"files,omitempty"`
	Path      string       `json:"path,omitempty"`
	Patch     string       `json:"patch,omitempty"`
	Truncated bool         `json:"truncated,omitzero"`
}

// CIRun is one GitHub Actions run.
type CIRun struct {
	ID         int64     `json:"id"`
	Title      string    `json:"title,omitempty"`
	Workflow   string    `json:"workflow,omitempty"`
	Branch     string    `json:"branch,omitempty"`
	HeadSHA    string    `json:"headSha,omitempty"`
	Event      string    `json:"event,omitempty"`
	Status     string    `json:"status"`
	Conclusion string    `json:"conclusion,omitempty"`
	URL        string    `json:"url,omitempty"`
	CreatedAt  time.Time `json:"createdAt,omitzero"`
}

// CIRunList is ci_runs' result.
type CIRunList struct {
	Owner string  `json:"owner"`
	Repo  string  `json:"repo"`
	Runs  []CIRun `json:"runs"`
}

// CIJob is one job. FailedSteps names the steps that did not pass.
type CIJob struct {
	ID          int64    `json:"id"`
	Name        string   `json:"name"`
	Status      string   `json:"status"`
	Conclusion  string   `json:"conclusion,omitempty"`
	FailedSteps []string `json:"failedSteps,omitempty"`
}

// CIRunDetail is one run with its jobs. Done means it will not change by itself.
type CIRunDetail struct {
	Owner string `json:"owner"`
	Repo  string `json:"repo"`
	CIRun
	Done bool    `json:"done"`
	Jobs []CIJob `json:"jobs"`
}

// CILog is the end of one job's log.
type CILog struct {
	RunID   int64  `json:"runId"`
	JobID   int64  `json:"jobId"`
	Log     string `json:"log"`
	Clipped bool   `json:"clipped,omitzero"`
}

func (s *Service) gitHubRepo(ctx context.Context, cred agentauth.Cred, owner, repo string) (GitHubRepo, error) {
	if s.GitHubRepo == nil {
		return GitHubRepo{}, fmt.Errorf("repo resolver unavailable")
	}
	return s.GitHubRepo(ctx, cred.Project, strings.TrimSpace(owner), strings.TrimSpace(repo))
}

// ListIssues lists GitHub issues in one of the project's repositories.
func (s *Service) ListIssues(ctx context.Context, token, owner, repo, state string, limit int) (IssueList, error) {
	cred, err := s.verify(token)
	if err != nil {
		return IssueList{}, err
	}
	if !cred.Caps.IssuesList {
		return IssueList{}, fmt.Errorf("forbidden: issues list")
	}
	r, err := s.gitHubRepo(ctx, cred, owner, repo)
	if err != nil {
		return IssueList{}, err
	}
	if limit <= 0 {
		limit = 20
	}
	infos, err := ghpr.ListIssuesWith(ctx, s.GH, r.Dir, ghpr.IssueListOpts{
		Owner: r.Owner, Repo: r.Repo, State: state, Limit: min(limit, 50),
	})
	if err != nil {
		return IssueList{}, err
	}
	out := IssueList{Owner: r.Owner, Repo: r.Repo, Issues: make([]IssueRow, 0, len(infos))}
	for _, i := range infos {
		out.Issues = append(out.Issues, IssueRow{
			Number: i.Number, Title: i.Title, State: i.State, URL: i.URL, Labels: i.Labels,
		})
	}
	return out, nil
}

// GetIssue reads one GitHub issue with its body and comments.
func (s *Service) GetIssue(ctx context.Context, token, owner, repo string, number int) (Issue, error) {
	cred, err := s.verify(token)
	if err != nil {
		return Issue{}, err
	}
	if !cred.Caps.IssuesList {
		return Issue{}, fmt.Errorf("forbidden: issue read")
	}
	if number <= 0 {
		return Issue{}, fmt.Errorf("number required")
	}
	r, err := s.gitHubRepo(ctx, cred, owner, repo)
	if err != nil {
		return Issue{}, err
	}
	info, err := ghpr.ViewIssueWith(ctx, s.GH, r.Dir, number, r.Owner, r.Repo)
	if err != nil {
		return Issue{}, err
	}
	out := Issue{
		Owner: r.Owner, Repo: r.Repo, Number: info.Number, Title: info.Title, State: info.State,
		URL: info.URL, Author: info.Author, Labels: info.Labels, Truncated: info.Truncated,
	}
	var cut bool
	out.Body, cut = clipRunes(info.Body, ghBodyMaxRunes)
	out.Truncated = out.Truncated || cut
	out.Comments, out.CommentsOmitted = gitHubComments(info.Comments)
	for _, pr := range info.LinkedPRs {
		out.LinkedPRs = append(out.LinkedPRs, IssueLinkedPR{Number: pr.Number, Title: pr.Title, State: pr.State, URL: pr.URL})
	}
	return out, nil
}

func (s *Service) prRepo(ctx context.Context, token, owner, repo string, number int) (GitHubRepo, error) {
	cred, err := s.verify(token)
	if err != nil {
		return GitHubRepo{}, err
	}
	if !cred.Caps.PRsList {
		return GitHubRepo{}, fmt.Errorf("forbidden: pull request read")
	}
	if number <= 0 {
		return GitHubRepo{}, fmt.Errorf("number required")
	}
	return s.gitHubRepo(ctx, cred, owner, repo)
}

// GetPR reads one pull request with its checks, reviews, and conversation.
func (s *Service) GetPR(ctx context.Context, token, owner, repo string, number int) (PullRequest, error) {
	r, err := s.prRepo(ctx, token, owner, repo, number)
	if err != nil {
		return PullRequest{}, err
	}
	sel := r.prURL(number)
	d, err := ghpr.ViewPRDetailOpts(ctx, s.GH, r.Dir, sel, ghpr.PRDetailOptions{Comments: true})
	if err != nil {
		return PullRequest{}, err
	}
	out := PullRequest{
		Owner: r.Owner, Repo: r.Repo, Number: d.Number, Title: d.Title, State: d.State, Draft: d.IsDraft,
		URL: d.URL, Author: d.Author, HeadRef: d.HeadRef, HeadSHA: d.HeadSHA, BaseRef: d.BaseRef,
		Additions: d.Additions, Deletions: d.Deletions, ChangedFiles: d.ChangedFiles,
		ReviewDecision: d.ReviewDecision, ChecksSummary: d.Checks, Truncated: d.Truncated,
	}
	var cut bool
	out.Body, cut = clipRunes(d.Body, ghBodyMaxRunes)
	out.Truncated = out.Truncated || cut
	out.Comments, out.CommentsOmitted = gitHubComments(d.Comments)
	out.CommentsOmitted += d.CommentsOmitted

	var (
		wg                              sync.WaitGroup
		checks                          []ghpr.Check
		reviews                         []ghpr.Review
		threads                         []ghpr.ReviewComment
		checksErr, reviewsErr, threadsE error
	)
	// The summary already says it all when every check passed or there are none.
	if d.Checks != "none" && !ghpr.ChecksAllGreen(d.Checks) {
		wg.Go(func() { checks, checksErr = ghpr.ListChecksWith(ctx, s.GH, r.Dir, sel) })
	}
	wg.Go(func() { reviews, reviewsErr = ghpr.ListReviewsWith(ctx, s.GH, r.Dir, sel) })
	wg.Go(func() {
		threads, threadsE = ghpr.ListUnresolvedReviewCommentsWith(ctx, s.GH, r.Dir, r.Owner, r.Repo, number)
	})
	wg.Wait()
	for _, p := range []struct {
		name string
		err  error
	}{{"checks", checksErr}, {"reviews", reviewsErr}, {"unresolved threads", threadsE}} {
		if p.err != nil {
			out.Errors = append(out.Errors, p.name+": "+p.err.Error())
		}
	}
	for _, c := range checks {
		row := CheckRow{Name: c.Name, State: c.State, Bucket: c.Bucket, URL: c.Link}
		row.RunID, row.JobID = actionsIDs(c.Link)
		out.Checks = append(out.Checks, row)
	}
	for _, v := range reviews {
		out.Reviews = append(out.Reviews, ReviewRow{Author: v.Author, State: v.State, Body: v.Body, SubmittedAt: v.SubmittedAt})
	}
	out.Reviews, out.ReviewsOmitted = keepNewest(out.Reviews, func(v *ReviewRow) *string { return &v.Body })
	for _, t := range threads {
		out.UnresolvedThreads = append(out.UnresolvedThreads, ReviewThreadRow{
			Path: t.Path, Line: t.Line, Author: t.Author, Body: t.Body, URL: t.URL,
		})
	}
	out.UnresolvedThreads, out.ThreadsOmitted = keepNewest(out.UnresolvedThreads, func(t *ReviewThreadRow) *string { return &t.Body })
	return out, nil
}

// GetPRDiff lists a pull request's files, or returns one file's patch.
func (s *Service) GetPRDiff(ctx context.Context, token, owner, repo string, number int, path string) (PRDiff, error) {
	r, err := s.prRepo(ctx, token, owner, repo, number)
	if err != nil {
		return PRDiff{}, err
	}
	raw, err := ghpr.PRPatchWith(ctx, s.GH, r.Dir, r.prURL(number))
	if err != nil {
		return PRDiff{}, err
	}
	out := PRDiff{Owner: r.Owner, Repo: r.Repo, Number: number}
	if path = strings.TrimSpace(path); path == "" {
		idx := ghpr.StatPatch(raw, ghpr.DefaultMaxIndexFiles)
		out.Truncated = idx.Truncated
		for _, f := range idx.Files {
			out.Files = append(out.Files, PRDiffFile{
				Path: f.Path, OldPath: f.OldPath, Status: f.Status, Additions: f.Adds, Deletions: f.Dels, Binary: f.Binary,
			})
		}
		return out, nil
	}
	patch := ghpr.ExtractFilePatch(raw, path)
	if patch == nil {
		return PRDiff{}, fmt.Errorf("%q is not changed in this pull request", path)
	}
	out.Path = path
	out.Patch, out.Truncated = clipRunes(strings.ToValidUTF8(string(patch), "\uFFFD"), diffHunkMaxRunes)
	return out, nil
}

// ciRepo resolves the repository and a runner that names it. gh otherwise picks
// a repository from the checkout it runs in, which may be another one.
func (s *Service) ciRepo(ctx context.Context, token, owner, repo string) (GitHubRepo, ghpr.Runner, error) {
	cred, err := s.verify(token)
	if err != nil {
		return GitHubRepo{}, nil, err
	}
	if !cred.Caps.CIRead {
		return GitHubRepo{}, nil, fmt.Errorf("forbidden: ci read")
	}
	r, err := s.gitHubRepo(ctx, cred, owner, repo)
	if err != nil {
		return GitHubRepo{}, nil, err
	}
	return r, ghpr.WithRepo(s.GH, r.Owner, r.Repo), nil
}

// ListCIRuns lists recent GitHub Actions runs, newest first.
func (s *Service) ListCIRuns(ctx context.Context, token, owner, repo, workflow, branch string, limit int) (CIRunList, error) {
	r, run, err := s.ciRepo(ctx, token, owner, repo)
	if err != nil {
		return CIRunList{}, err
	}
	branch = strings.TrimSpace(branch)
	if strings.HasPrefix(branch, "-") {
		return CIRunList{}, fmt.Errorf("invalid branch %q", branch)
	}
	opts := ghpr.RunListOpts{Branch: branch, Limit: min(cmp.Or(max(limit, 0), ciRunsDefault), ciRunsMax)}
	if workflow = strings.TrimSpace(workflow); workflow != "" {
		list, err := ghpr.ListWorkflowsWith(ctx, run, r.Dir)
		if err != nil {
			return CIRunList{}, err
		}
		w := ghpr.FindWorkflow(list, workflow)
		if w == nil {
			return CIRunList{}, fmt.Errorf("workflow %q not found in %s", workflow, r.slug())
		}
		opts.WorkflowID = w.ID
	}
	rows, err := ghpr.ListRunsWith(ctx, run, r.Dir, opts)
	if err != nil {
		return CIRunList{}, err
	}
	out := CIRunList{Owner: r.Owner, Repo: r.Repo, Runs: make([]CIRun, 0, len(rows))}
	for _, x := range rows {
		out.Runs = append(out.Runs, CIRun{
			ID: x.ID, Title: x.Title, Workflow: x.WorkflowName, Branch: x.Branch, HeadSHA: x.HeadSHA, Event: x.Event,
			Status: x.Status, Conclusion: x.Conclusion, URL: x.URL, CreatedAt: x.CreatedAt,
		})
	}
	return out, nil
}

// GetCIRun reads one run. With waitSeconds it waits that long for it to finish.
func (s *Service) GetCIRun(ctx context.Context, token, owner, repo string, runID int64, waitSeconds int) (CIRunDetail, error) {
	r, run, err := s.ciRepo(ctx, token, owner, repo)
	if err != nil {
		return CIRunDetail{}, err
	}
	deadline := time.Now().Add(WaitFor(waitSeconds))
	for {
		d, err := ghpr.RunDetailWith(ctx, run, r.Dir, runID)
		if err != nil {
			return CIRunDetail{}, err
		}
		done := strings.EqualFold(d.Status, "completed")
		left := time.Until(deadline)
		if done || left <= 0 {
			return ciRunDetail(r, d, done), nil
		}
		select {
		case <-ctx.Done():
			return CIRunDetail{}, ctx.Err()
		case <-time.After(min(left, ciPollInterval)):
		}
	}
}

func ciRunDetail(r GitHubRepo, d ghpr.RunDetail, done bool) CIRunDetail {
	out := CIRunDetail{
		Owner: r.Owner, Repo: r.Repo, Done: done,
		CIRun: CIRun{
			ID: d.ID, Title: d.Title, Workflow: d.WorkflowName, Branch: d.Branch, HeadSHA: d.HeadSHA, Event: d.Event,
			Status: d.Status, Conclusion: d.Conclusion, URL: d.URL, CreatedAt: d.CreatedAt,
		},
		Jobs: make([]CIJob, 0, len(d.Jobs)),
	}
	for _, j := range d.Jobs {
		job := CIJob{ID: j.ID, Name: j.Name, Status: j.Status, Conclusion: j.Conclusion}
		for _, st := range j.Steps {
			switch strings.ToLower(st.Conclusion) {
			case "failure", "cancelled", "timed_out":
				job.FailedSteps = append(job.FailedSteps, st.Name)
			}
		}
		out.Jobs = append(out.Jobs, job)
	}
	return out
}

// GetCILog returns the end of one job's log.
func (s *Service) GetCILog(ctx context.Context, token, owner, repo string, runID, jobID int64) (CILog, error) {
	r, run, err := s.ciRepo(ctx, token, owner, repo)
	if err != nil {
		return CILog{}, err
	}
	// One rune more than is returned shows whether anything was cut.
	text, err := ghpr.JobLogWith(ctx, run, r.Dir, runID, jobID, ciLogMaxRunes+1)
	if err != nil {
		return CILog{}, err
	}
	out := CILog{RunID: runID, JobID: jobID}
	out.Log, out.Clipped = TailRunes(text, ciLogMaxRunes)
	return out, nil
}

// WaitFor turns a waitSeconds argument into a duration within the limit.
func WaitFor(seconds int) time.Duration {
	return time.Duration(min(max(seconds, 0), MaxWaitSeconds)) * time.Second
}

var actionsJobRE = regexp.MustCompile(`/actions/runs/(\d+)(?:/job/(\d+))?`)

// actionsIDs reads the run and job from a check's link. Checks from other
// services have none.
func actionsIDs(link string) (runID, jobID int64) {
	m := actionsJobRE.FindStringSubmatch(link)
	if m == nil {
		return 0, 0
	}
	runID, _ = strconv.ParseInt(m[1], 10, 64)
	jobID, _ = strconv.ParseInt(m[2], 10, 64)
	return runID, jobID
}

func gitHubComments(in []ghpr.IssueComment) ([]CommentRow, int) {
	rows := make([]CommentRow, 0, len(in))
	for _, c := range in {
		rows = append(rows, CommentRow{Author: c.Author, Body: c.Body, URL: c.URL, CreatedAt: c.CreatedAt})
	}
	return newestComments(rows)
}

// newestComments keeps the newest rows that fit. rows are oldest first.
func newestComments(rows []CommentRow) ([]CommentRow, int) {
	return keepNewest(rows, func(c *CommentRow) *string { return &c.Body })
}

// keepNewest keeps the last rows whose text fits ghThreadMaxRunes, and reports
// how many it dropped. The newest row always stays, clipped if it must be.
func keepNewest[T any](rows []T, text func(*T) *string) ([]T, int) {
	left := ghThreadMaxRunes
	for i := range slices.Backward(rows) {
		body := text(&rows[i])
		n := utf8.RuneCountInString(*body)
		if n > left {
			if i < len(rows)-1 {
				return rows[i+1:], i + 1
			}
			*body, _ = clipRunes(*body, left)
			n = left
		}
		left -= n
	}
	return rows, 0
}

// clipRunes cuts s to n runes, marks the cut, and reports it.
func clipRunes(s string, n int) (string, bool) {
	if utf8.RuneCountInString(s) <= n {
		return s, false
	}
	return capRunes(s, n) + "\n… (cut)", true
}

// TailRunes keeps the last n runes of s and reports whether it cut any.
func TailRunes(s string, n int) (string, bool) {
	over := utf8.RuneCountInString(s) - n
	if over <= 0 {
		return s, false
	}
	for i := range s {
		if over == 0 {
			return s[i:], true
		}
		over--
	}
	return "", true
}
