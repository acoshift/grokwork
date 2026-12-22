package ghpr

import (
	"bytes"
	"context"
	"encoding/json"
	jsonv2 "encoding/json/v2"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// MergeMethod is a gh pr merge strategy.
type MergeMethod string

const (
	MergeSquash MergeMethod = "squash"
	MergeMerge  MergeMethod = "merge"
	MergeRebase MergeMethod = "rebase"
)

// NormalizeMergeMethod returns squash/merge/rebase (default squash).
func NormalizeMergeMethod(m string) MergeMethod {
	switch strings.ToLower(strings.TrimSpace(m)) {
	case "merge":
		return MergeMerge
	case "rebase":
		return MergeRebase
	default:
		return MergeSquash
	}
}

// ReviewVerdict is a gh pr review action. Unlike a grokwork team review
// (internal/reviewstore), a review submitted through here is a *real* GitHub
// review by the authenticated gh user, so an approval can satisfy branch
// protection. The values are spelled exactly as gh's flag names so the flag is
// derived from the verdict rather than mapped in a second switch that could
// drift (and turn a request-changes into an approve).
type ReviewVerdict string

const (
	ReviewApprove        ReviewVerdict = "approve"
	ReviewRequestChanges ReviewVerdict = "request-changes"
	// ReviewCommentOnly is named around the ReviewComment struct above; its
	// value is still gh's "comment" flag name.
	ReviewCommentOnly ReviewVerdict = "comment"
)

// NormalizeReviewVerdict maps loose input (a form value, a reviewstore verdict)
// onto a gh review action. Unrecognized input returns "" and is never defaulted:
// every default here is a wrong review submitted under the bot's identity.
func NormalizeReviewVerdict(v string) ReviewVerdict {
	switch strings.ToLower(strings.ReplaceAll(strings.TrimSpace(v), "_", "-")) {
	case "approve", "approved":
		return ReviewApprove
	case "request-changes", "changes-requested", "request-change":
		return ReviewRequestChanges
	case "comment", "commented", "comment-only":
		return ReviewCommentOnly
	}
	return ""
}

// SubmitReview submits a GitHub pull request review as the authenticated gh user.
func SubmitReview(ctx context.Context, repoDir, owner, repo string, number int, verdict ReviewVerdict, body string) error {
	return SubmitReviewWith(ctx, defaultRunner, repoDir, owner, repo, number, verdict, body)
}

// SubmitReviewWith is SubmitReview with an injectable runner.
// Equivalent to: gh pr review N --approve|--request-changes|--comment
// [--body-file …] [--repo owner/repo]
func SubmitReviewWith(ctx context.Context, run Runner, repoDir, owner, repo string, number int, verdict ReviewVerdict, body string) error {
	if run == nil {
		run = defaultRunner
	}
	if number <= 0 {
		return fmt.Errorf("invalid PR number")
	}
	v := NormalizeReviewVerdict(string(verdict))
	if v == "" {
		return fmt.Errorf("invalid review verdict %q", truncateForErr(string(verdict), 40))
	}
	body = strings.TrimSpace(body)
	// gh refuses --request-changes and --comment without a body. Refusing here
	// names the missing field; letting gh do it surfaces an argument error that
	// reads like a bug in the caller.
	if body == "" && v != ReviewApprove {
		return fmt.Errorf("a %q review requires a body", v)
	}
	args := []string{"pr", "review", strconv.Itoa(number), "--" + string(v)}
	if body != "" {
		// Body via temp file, never argv: a review body is arbitrary prose and
		// routinely carries backticks, `#`, and newlines.
		path, cleanup, err := writeBodyFile(body)
		if err != nil {
			return err
		}
		defer cleanup()
		args = append(args, "--body-file", path)
	}
	if o, r := strings.TrimSpace(owner), strings.TrimSpace(repo); o != "" && r != "" {
		args = append(args, "--repo", o+"/"+r)
	}
	if _, err := run(ctx, repoDir, "gh", args...); err != nil {
		// gh's stderr is the entire diagnostic — "not a collaborator", "can not
		// approve your own pull request", a protected-branch refusal — and it is
		// what the PR page shows, so it is kept rather than replaced. Bounded so
		// one verbose refusal cannot fill a flash message.
		return errors.New(truncateForErr(err.Error(), 500))
	}
	return nil
}

// CreateIssueOpts is input for gh issue create.
type CreateIssueOpts struct {
	Title  string
	Body   string
	Labels []string
}

// CreateIssue creates a GitHub issue and returns its number and URL.
func CreateIssue(ctx context.Context, repoDir, owner, repo string, opts CreateIssueOpts) (number int, url string, err error) {
	return CreateIssueWith(ctx, defaultRunner, repoDir, owner, repo, opts)
}

// CreateIssueWith is CreateIssue with an injectable runner.
func CreateIssueWith(ctx context.Context, run Runner, repoDir, owner, repo string, opts CreateIssueOpts) (number int, url string, err error) {
	if run == nil {
		run = defaultRunner
	}
	title := strings.TrimSpace(opts.Title)
	if title == "" {
		return 0, "", fmt.Errorf("empty issue title")
	}
	path, cleanup, err := writeBodyFile(opts.Body)
	if err != nil {
		return 0, "", err
	}
	defer cleanup()
	// gh issue create does not support --json; it prints the new issue URL on success.
	args := []string{"issue", "create", "--title", title, "--body-file", path}
	if o, r := strings.TrimSpace(owner), strings.TrimSpace(repo); o != "" && r != "" {
		args = append(args, "--repo", o+"/"+r)
	}
	var labels []string
	for _, lab := range opts.Labels {
		lab = strings.TrimSpace(lab)
		if lab == "" {
			continue
		}
		labels = append(labels, lab)
		args = append(args, "--label", lab)
	}
	out, err := run(ctx, repoDir, "gh", args...)
	if err != nil {
		// A missing repo label used to drop --label and file unlabeled. Create
		// the label instead so kind (feature/bug) survives a fresh repo.
		if len(labels) == 0 || !isMissingLabelErr(err) {
			return 0, "", err
		}
		if e := ensureIssueLabels(ctx, run, repoDir, owner, repo, labels); e != nil {
			return 0, "", fmt.Errorf("create missing labels: %w", e)
		}
		out, err = run(ctx, repoDir, "gh", args...)
		if err != nil {
			return 0, "", err
		}
	}
	return parseCreateIssueOutput(out)
}

func ensureIssueLabels(ctx context.Context, run Runner, repoDir, owner, repo string, labels []string) error {
	var repoSlug string
	if o, r := strings.TrimSpace(owner), strings.TrimSpace(repo); o != "" && r != "" {
		repoSlug = o + "/" + r
	}
	for _, lab := range labels {
		args := []string{"label", "create", lab}
		if repoSlug != "" {
			args = append(args, "--repo", repoSlug)
		}
		if _, err := run(ctx, repoDir, "gh", args...); err != nil && !isLabelExistsErr(err) {
			return err
		}
	}
	return nil
}

func isMissingLabelErr(err error) bool {
	if err == nil {
		return false
	}
	s := strings.ToLower(err.Error())
	if strings.Contains(s, "could not add label") {
		return true
	}
	if !strings.Contains(s, "label") {
		return false
	}
	return strings.Contains(s, "not found") ||
		strings.Contains(s, "does not exist") ||
		strings.Contains(s, "unknown label")
}

func isLabelExistsErr(err error) bool {
	if err == nil {
		return false
	}
	s := strings.ToLower(err.Error())
	return strings.Contains(s, "already_exists") ||
		strings.Contains(s, "already exists") ||
		strings.Contains(s, "already been taken")
}

func parseCreateIssueOutput(out []byte) (number int, url string, err error) {
	out = bytes.TrimSpace(out)
	if len(out) == 0 {
		return 0, "", fmt.Errorf("gh issue create: empty output")
	}
	// JSON: {"number":1,"url":"https://..."}
	if looksLikeJSON(out) {
		var v struct {
			Number int    `json:"number"`
			URL    string `json:"url"`
		}
		if jerr := json.Unmarshal(out, &v); jerr == nil && v.Number > 0 {
			return v.Number, strings.TrimSpace(v.URL), nil
		}
	}
	// Plain URL line: https://github.com/o/r/issues/12
	line := strings.TrimSpace(string(out))
	if i := strings.LastIndex(line, "/issues/"); i >= 0 {
		nStr := strings.TrimSpace(line[i+len("/issues/"):])
		if slash := strings.IndexAny(nStr, " \t\n?#"); slash >= 0 {
			nStr = nStr[:slash]
		}
		n, nerr := strconv.Atoi(nStr)
		if nerr == nil && n > 0 {
			return n, line, nil
		}
	}
	return 0, "", fmt.Errorf("gh issue create: could not parse output %q", truncateForErr(string(out), 200))
}

func truncateForErr(s string, n int) string {
	s = strings.TrimSpace(s)
	if len(s) <= n {
		return s
	}
	return s[:n] + "…"
}

// EditIssueBody replaces a GitHub issue body via body-file.
func EditIssueBody(ctx context.Context, repoDir, owner, repo string, number int, body string) error {
	return EditIssueBodyWith(ctx, defaultRunner, repoDir, owner, repo, number, body)
}

// EditIssueBodyWith is EditIssueBody with an injectable runner.
func EditIssueBodyWith(ctx context.Context, run Runner, repoDir, owner, repo string, number int, body string) error {
	if run == nil {
		run = defaultRunner
	}
	if number <= 0 {
		return fmt.Errorf("invalid issue number")
	}
	path, cleanup, err := writeBodyFile(body)
	if err != nil {
		return err
	}
	defer cleanup()
	args := []string{"issue", "edit", strconv.Itoa(number), "--body-file", path}
	if o, r := strings.TrimSpace(owner), strings.TrimSpace(repo); o != "" && r != "" {
		args = append(args, "--repo", o+"/"+r)
	}
	_, err = run(ctx, repoDir, "gh", args...)
	return err
}

// CommentIssue posts a comment on a GitHub issue via body-file.
func CommentIssue(ctx context.Context, repoDir, owner, repo string, number int, body string) error {
	return CommentIssueWith(ctx, defaultRunner, repoDir, owner, repo, number, body)
}

// CommentIssueWith is CommentIssue with an injectable runner.
func CommentIssueWith(ctx context.Context, run Runner, repoDir, owner, repo string, number int, body string) error {
	if run == nil {
		run = defaultRunner
	}
	body = strings.TrimSpace(body)
	if body == "" {
		return fmt.Errorf("empty comment body")
	}
	if number <= 0 {
		return fmt.Errorf("invalid issue number")
	}
	path, cleanup, err := writeBodyFile(body)
	if err != nil {
		return err
	}
	defer cleanup()
	args := []string{"issue", "comment", strconv.Itoa(number), "--body-file", path}
	if o, r := strings.TrimSpace(owner), strings.TrimSpace(repo); o != "" && r != "" {
		args = append(args, "--repo", o+"/"+r)
	}
	_, err = run(ctx, repoDir, "gh", args...)
	return err
}

// CommentPR posts a comment on a pull request via body-file.
func CommentPR(ctx context.Context, repoDir, owner, repo string, number int, body string) error {
	return CommentPRWith(ctx, defaultRunner, repoDir, owner, repo, number, body)
}

// CommentPRWith is CommentPR with an injectable runner.
func CommentPRWith(ctx context.Context, run Runner, repoDir, owner, repo string, number int, body string) error {
	_, err := CommentPRWithURL(ctx, run, repoDir, owner, repo, number, body)
	return err
}

// CommentPRWithURL posts a PR comment and returns the comment URL when gh prints one.
func CommentPRWithURL(ctx context.Context, run Runner, repoDir, owner, repo string, number int, body string) (commentURL string, err error) {
	if run == nil {
		run = defaultRunner
	}
	body = strings.TrimSpace(body)
	if body == "" {
		return "", fmt.Errorf("empty comment body")
	}
	if number <= 0 {
		return "", fmt.Errorf("invalid PR number")
	}
	path, cleanup, err := writeBodyFile(body)
	if err != nil {
		return "", err
	}
	defer cleanup()
	args := []string{"pr", "comment", strconv.Itoa(number), "--body-file", path}
	if o, r := strings.TrimSpace(owner), strings.TrimSpace(repo); o != "" && r != "" {
		args = append(args, "--repo", o+"/"+r)
	}
	out, err := run(ctx, repoDir, "gh", args...)
	if err != nil {
		return "", err
	}
	return firstHTTPURL(string(out)), nil
}

func firstHTTPURL(s string) string {
	for line := range strings.SplitSeq(s, "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "https://") || strings.HasPrefix(line, "http://") {
			return line
		}
	}
	// Sometimes URL is embedded mid-line.
	for field := range strings.FieldsSeq(s) {
		if strings.HasPrefix(field, "https://") || strings.HasPrefix(field, "http://") {
			return field
		}
	}
	return ""
}

// CloseIssue closes a GitHub issue. If body is non-empty, posts it as a comment first.
func CloseIssue(ctx context.Context, repoDir, owner, repo string, number int, body string) error {
	return CloseIssueWith(ctx, defaultRunner, repoDir, owner, repo, number, body)
}

// CloseIssueWith is CloseIssue with an injectable runner.
func CloseIssueWith(ctx context.Context, run Runner, repoDir, owner, repo string, number int, body string) error {
	if run == nil {
		run = defaultRunner
	}
	if number <= 0 {
		return fmt.Errorf("invalid issue number")
	}
	body = strings.TrimSpace(body)
	if body != "" {
		if err := CommentIssueWith(ctx, run, repoDir, owner, repo, number, body); err != nil {
			return err
		}
	}
	args := []string{"issue", "close", strconv.Itoa(number)}
	if o, r := strings.TrimSpace(owner), strings.TrimSpace(repo); o != "" && r != "" {
		args = append(args, "--repo", o+"/"+r)
	}
	_, err := run(ctx, repoDir, "gh", args...)
	return err
}

// RequestReviewers adds GitHub PR reviewers by login (host gh auth).
// Equivalent to: gh pr edit N --add-reviewer login[,login…] [--repo owner/repo]
func RequestReviewers(ctx context.Context, repoDir, owner, repo string, number int, logins ...string) error {
	return RequestReviewersWith(ctx, defaultRunner, repoDir, owner, repo, number, logins...)
}

// RequestReviewersWith is RequestReviewers with an injectable runner.
func RequestReviewersWith(ctx context.Context, run Runner, repoDir, owner, repo string, number int, logins ...string) error {
	if run == nil {
		run = defaultRunner
	}
	if number <= 0 {
		return fmt.Errorf("invalid PR number")
	}
	cleaned := make([]string, 0, len(logins))
	for _, l := range logins {
		l = strings.TrimPrefix(strings.TrimSpace(l), "@")
		if l == "" {
			continue
		}
		cleaned = append(cleaned, l)
	}
	if len(cleaned) == 0 {
		return fmt.Errorf("no reviewers")
	}
	args := []string{"pr", "edit", strconv.Itoa(number), "--add-reviewer", strings.Join(cleaned, ",")}
	if o, r := strings.TrimSpace(owner), strings.TrimSpace(repo); o != "" && r != "" {
		args = append(args, "--repo", o+"/"+r)
	}
	_, err := run(ctx, repoDir, "gh", args...)
	return err
}

// ClosePR closes a pull request (no comment required).
func ClosePR(ctx context.Context, repoDir, owner, repo string, number int) error {
	return ClosePRWith(ctx, defaultRunner, repoDir, owner, repo, number)
}

// ClosePRWith is ClosePR with an injectable runner.
func ClosePRWith(ctx context.Context, run Runner, repoDir, owner, repo string, number int) error {
	if run == nil {
		run = defaultRunner
	}
	if number <= 0 {
		return fmt.Errorf("invalid PR number")
	}
	args := []string{"pr", "close", strconv.Itoa(number)}
	if o, r := strings.TrimSpace(owner), strings.TrimSpace(repo); o != "" && r != "" {
		args = append(args, "--repo", o+"/"+r)
	}
	_, err := run(ctx, repoDir, "gh", args...)
	return err
}

// MergeOpts controls a pull-request merge. The call is the REST merge
// endpoint, never an admin or rules bypass.
type MergeOpts struct {
	Method        MergeMethod
	AttemptAnyway bool // allow when checks failing; still no protection bypass
}

// MergePreflight is the pure allow/deny decision before calling gh.
type MergePreflight struct {
	Allow  bool
	Reason string
}

// CheckMergePreflight decides whether a merge may proceed.
// Never authorizes bypass of GitHub branch protection; only gates our call.
// Prefer MergeStateStatus (protection-aware) over Mergeable (git trees only).
func CheckMergePreflight(d PRDetail, attemptAnyway bool) MergePreflight {
	st := strings.ToUpper(strings.TrimSpace(d.State))
	if st != "OPEN" {
		return MergePreflight{Allow: false, Reason: "PR is not OPEN (state=" + st + ")"}
	}
	if d.IsDraft {
		return MergePreflight{Allow: false, Reason: "PR is a draft"}
	}
	if reason := MergeStateBlockReason(d.MergeStateStatus, d.ReviewDecision); reason != "" {
		return MergePreflight{Allow: false, Reason: reason}
	}
	m := strings.ToUpper(strings.TrimSpace(d.Mergeable))
	if m == "CONFLICTING" {
		return MergePreflight{Allow: false, Reason: "PR has merge conflicts"}
	}
	if ChecksFailing(d.Checks) && !attemptAnyway {
		return MergePreflight{Allow: false, Reason: "checks failing; enable attempt anyway to retry plain merge"}
	}
	return MergePreflight{Allow: true}
}

// CheckOfflineMergePreflight is the merge gate that does not ask GitHub
// whether the pull request is mergeable. Git can prove a conflict. It cannot
// see branch protection, so BEHIND, BLOCKED, HAS_HOOKS, and UNKNOWN are not
// refusals here: the merge call is that gate. An empty state is not a refusal
// either — a pull request we have not stored yet still gets one merge call.
func CheckOfflineMergePreflight(d PRDetail, attemptAnyway bool) MergePreflight {
	st := strings.ToUpper(strings.TrimSpace(d.State))
	if st != "" && st != "OPEN" {
		return MergePreflight{Allow: false, Reason: "PR is not OPEN (state=" + st + ")"}
	}
	if d.IsDraft {
		return MergePreflight{Allow: false, Reason: "PR is a draft"}
	}
	status := strings.ToUpper(strings.TrimSpace(d.MergeStateStatus))
	if status == "DIRTY" || strings.EqualFold(strings.TrimSpace(d.Mergeable), "CONFLICTING") {
		return MergePreflight{Allow: false, Reason: "PR has merge conflicts"}
	}
	if ChecksFailing(d.Checks) && !attemptAnyway {
		return MergePreflight{Allow: false, Reason: "checks failing; enable attempt anyway to retry plain merge"}
	}
	return MergePreflight{Allow: true}
}

// ChecksFailing reports whether a checks rollup string indicates failures.
func ChecksFailing(checks string) bool {
	c := strings.TrimSpace(checks)
	if c == "" || c == "none" {
		return false
	}
	// SummarizeChecks format: "✓ n · ✗ n · … n"
	return strings.Contains(c, "✗") || strings.Contains(strings.ToLower(c), "fail")
}

// ChecksPending reports whether a checks rollup still has unfinished jobs.
func ChecksPending(checks string) bool {
	return strings.Contains(checks, "…")
}

// ChecksReadyToMerge is true when checks have been read and none are failing
// or pending. Empty means the rollup is not known yet, so a merge must wait.
// "none" means GitHub reported no checks.
func ChecksReadyToMerge(checks string) bool {
	c := strings.TrimSpace(checks)
	if c == "" {
		return false
	}
	if strings.EqualFold(c, "none") {
		return true
	}
	return !ChecksFailing(c) && !ChecksPending(c)
}

// CheckMergeEnqueuePreflight is the only local refusal before a background
// merge starts. Conflicts and failing checks are handled by the job: it waits,
// starts a fix session, and continues. Draft and terminal pull requests still
// refuse immediately.
func CheckMergeEnqueuePreflight(d PRDetail) MergePreflight {
	st := strings.ToUpper(strings.TrimSpace(d.State))
	if st != "" && st != "OPEN" {
		return MergePreflight{Allow: false, Reason: "PR is not OPEN (state=" + st + ")"}
	}
	if d.IsDraft {
		return MergePreflight{Allow: false, Reason: "PR is a draft"}
	}
	return MergePreflight{Allow: true}
}

// MergePR merges a PR with the given method (default squash).
// The request is PUT /repos/{owner}/{repo}/pulls/{n}/merge, which draws on
// the REST core rate limit rather than the GraphQL point budget. It never
// bypasses branch protection.
func MergePR(ctx context.Context, repoDir, owner, repo string, number int, opts MergeOpts) error {
	return MergePRWith(ctx, defaultRunner, repoDir, owner, repo, number, opts)
}

// MergePRWith is MergePR with an injectable runner.
func MergePRWith(ctx context.Context, run Runner, repoDir, owner, repo string, number int, opts MergeOpts) error {
	if run == nil {
		run = defaultRunner
	}
	if number <= 0 {
		return fmt.Errorf("invalid PR number")
	}
	owner = strings.TrimSpace(owner)
	repo = strings.TrimSpace(repo)
	if !validRepoSegment(owner) || !validRepoSegment(repo) {
		return fmt.Errorf("invalid repository")
	}
	method := NormalizeMergeMethod(string(opts.Method))
	// Sync merge only. The async endpoint can enqueue a merge queue and
	// accepts bypass_rules; a 200 here means the pull request merged.
	endpoint := fmt.Sprintf("repos/%s/%s/pulls/%d/merge", owner, repo, number)
	args := []string{
		"api", "--method", "PUT",
		endpoint,
		"-f", "merge_method=" + string(method),
	}
	for _, a := range args {
		// Match the flag, not the repository path: a repo named "bypass"
		// is a normal merge target.
		if a == "--admin" || strings.Contains(a, "bypass_rules") {
			return fmt.Errorf("refusing merge args that bypass protection")
		}
	}
	raw, err := run(ctx, repoDir, "gh", args...)
	if err != nil {
		return err
	}
	// gh writes an error JSON body to stdout and exits non-zero. The runner
	// treats that stdout as success, so merged:false is the refusal.
	return parseRESTMerge(raw)
}

func parseRESTMerge(raw []byte) error {
	var resp struct {
		Merged  bool   `json:"merged"`
		Message string `json:"message"`
	}
	if err := jsonv2.Unmarshal(raw, &resp); err != nil {
		return fmt.Errorf("merge response: %w", err)
	}
	if resp.Merged {
		return nil
	}
	msg := strings.TrimSpace(resp.Message)
	if msg == "" {
		msg = "GitHub did not merge the pull request"
	}
	return errors.New(msg)
}

func validRepoSegment(s string) bool {
	if s == "" || s == "." || s == ".." || len(s) > 100 {
		return false
	}
	for _, r := range s {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9':
		case r == '.' || r == '_' || r == '-':
		default:
			return false
		}
	}
	return true
}

func writeBodyFile(body string) (path string, cleanup func(), err error) {
	dir, err := os.MkdirTemp("", "ghpr-body-*")
	if err != nil {
		return "", func() {}, err
	}
	path = filepath.Join(dir, "body.md")
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		_ = os.RemoveAll(dir)
		return "", func() {}, err
	}
	return path, func() { _ = os.RemoveAll(dir) }, nil
}
