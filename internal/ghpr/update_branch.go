package ghpr

import (
	"cmp"
	"context"
	jsonv2 "encoding/json/v2"
	"errors"
	"fmt"
	"net/url"
	"strings"
)

// BranchUpdateMethod is how GitHub brings a pull request's head up to date
// with its base. It is not a pull-request merge: the base is applied onto
// the head, and the pull request stays open.
type BranchUpdateMethod string

const (
	BranchUpdateMerge  BranchUpdateMethod = "merge"
	BranchUpdateRebase BranchUpdateMethod = "rebase"
)

// NormalizeBranchUpdateMethod accepts merge or rebase. Anything else,
// including a pull-request merge method such as squash, is refused.
func NormalizeBranchUpdateMethod(s string) (BranchUpdateMethod, bool) {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "merge":
		return BranchUpdateMerge, true
	case "rebase":
		return BranchUpdateRebase, true
	default:
		return "", false
	}
}

func (m BranchUpdateMethod) graphql() (string, bool) {
	switch m {
	case BranchUpdateMerge:
		return "MERGE", true
	case BranchUpdateRebase:
		return "REBASE", true
	default:
		return "", false
	}
}

// PRBranchSnapshot is the head GitHub currently has for one pull request.
// Update branch reads it, then the caller decides whether that head may move.
type PRBranchSnapshot struct {
	ID       string
	State    string
	HeadOID  string
	HeadName string
	BaseName string
	BaseOID  string
}

// BranchUpdateResult is a GitHub-accepted update of the pull request head.
type BranchUpdateResult struct {
	Method  BranchUpdateMethod
	HeadOID string
	URL     string
}

// updateBranchQuery is GitHub's updatePullRequestBranch. The head oid and
// method are variables, never interpolated, so a crafted sha cannot change
// the mutation.
const updateBranchQuery = `
mutation($id: ID!, $oid: GitObjectID!, $method: PullRequestBranchUpdateMethod!) {
  updatePullRequestBranch(input: {pullRequestId: $id, expectedHeadOid: $oid, updateMethod: $method}) {
    pullRequest { url }
  }
}`

// ViewPRBranchWith reads the pull request head GitHub will update.
func ViewPRBranchWith(ctx context.Context, run Runner, repoDir, owner, repo string, number int) (PRBranchSnapshot, error) {
	if run == nil {
		run = defaultRunner
	}
	owner = strings.TrimSpace(owner)
	repo = strings.TrimSpace(repo)
	if owner == "" || repo == "" || number <= 0 {
		return PRBranchSnapshot{}, fmt.Errorf("invalid pull request")
	}
	// A URL, not a bare number: gh treats a bare number as the pull request
	// in the current checkout, and a numeric owner would collide with that.
	selector := fmt.Sprintf("https://github.com/%s/%s/pull/%d", owner, repo, number)
	raw, err := run(ctx, repoDir, "gh", "pr", "view", selector, "--json",
		"id,state,headRefOid,headRefName,baseRefName,baseRefOid")
	if err != nil {
		return PRBranchSnapshot{}, err
	}
	var view struct {
		ID          string `json:"id"`
		State       string `json:"state"`
		HeadRefOid  string `json:"headRefOid"`
		HeadRefName string `json:"headRefName"`
		BaseRefName string `json:"baseRefName"`
		BaseRefOid  string `json:"baseRefOid"`
	}
	if err := jsonv2.Unmarshal(raw, &view); err != nil {
		return PRBranchSnapshot{}, fmt.Errorf("gh pr view branch json: %w", err)
	}
	return PRBranchSnapshot{
		ID:       strings.TrimSpace(view.ID),
		State:    strings.TrimSpace(view.State),
		HeadOID:  strings.TrimSpace(view.HeadRefOid),
		HeadName: strings.TrimSpace(view.HeadRefName),
		BaseName: strings.TrimSpace(view.BaseRefName),
		BaseOID:  strings.TrimSpace(view.BaseRefOid),
	}, nil
}

// BehindByWith is how many commits of the base branch the head does not have.
func BehindByWith(ctx context.Context, run Runner, repoDir, owner, repo, base, head string) (int, error) {
	if run == nil {
		run = defaultRunner
	}
	if !validRepoSegment(owner) || !validRepoSegment(repo) || strings.TrimSpace(base) == "" || !validGitOID(head) {
		return 0, fmt.Errorf("invalid comparison")
	}
	raw, err := run(ctx, repoDir, "gh", "api",
		fmt.Sprintf("repos/%s/%s/compare/%s...%s?per_page=1", owner, repo, url.PathEscape(base), head))
	if err != nil {
		return 0, err
	}
	// gh prints GitHub's error body on stdout, and the runner returns it as
	// success, so a missing count is an error and not zero.
	var resp struct {
		BehindBy *int   `json:"behind_by"`
		Message  string `json:"message"`
	}
	if err := jsonv2.Unmarshal(raw, &resp); err != nil {
		return 0, fmt.Errorf("compare response: %w", err)
	}
	if resp.BehindBy == nil {
		return 0, errors.New(cmp.Or(strings.TrimSpace(resp.Message), "GitHub did not compare the branches"))
	}
	return *resp.BehindBy, nil
}

// UpdatePRBranchWith asks GitHub to merge or rebase the base into the head
// from snap. expectedSHA, when set, must be that head; a mismatch refuses
// before the mutation. The oid in the mutation is the one snap just read,
// so a push that lands between the read and the mutation is a refusal
// rather than a silent rewrite.
func UpdatePRBranchWith(ctx context.Context, run Runner, repoDir string, snap PRBranchSnapshot, method BranchUpdateMethod, expectedSHA string) (BranchUpdateResult, error) {
	if run == nil {
		run = defaultRunner
	}
	gqlMethod, ok := method.graphql()
	if !ok {
		return BranchUpdateResult{}, fmt.Errorf("invalid update method")
	}
	expectedSHA = strings.TrimSpace(expectedSHA)
	if expectedSHA != "" && !validGitOID(expectedSHA) {
		return BranchUpdateResult{}, fmt.Errorf("invalid expected head")
	}
	switch strings.ToUpper(strings.TrimSpace(snap.State)) {
	case "OPEN":
	case "":
		return BranchUpdateResult{}, fmt.Errorf("pull request state is unknown")
	default:
		return BranchUpdateResult{}, fmt.Errorf("pull request is %s", strings.ToLower(snap.State))
	}
	if !validNodeID(snap.ID) {
		return BranchUpdateResult{}, fmt.Errorf("pull request id is missing")
	}
	head := strings.TrimSpace(snap.HeadOID)
	if !validGitOID(head) {
		return BranchUpdateResult{}, fmt.Errorf("pull request head is missing")
	}
	if expectedSHA != "" && !strings.EqualFold(expectedSHA, head) {
		return BranchUpdateResult{}, fmt.Errorf("the branch moved; reload the page and try again")
	}

	out, err := run(ctx, repoDir, "gh",
		"api", "graphql",
		"-f", "query="+strings.TrimSpace(updateBranchQuery),
		"-f", "id="+snap.ID,
		"-f", "oid="+head,
		"-f", "method="+gqlMethod,
	)
	if err != nil {
		return BranchUpdateResult{}, err
	}
	url, err := parseUpdateBranch(out)
	if err != nil {
		return BranchUpdateResult{}, err
	}
	return BranchUpdateResult{Method: method, HeadOID: head, URL: url}, nil
}

func parseUpdateBranch(raw []byte) (string, error) {
	var env struct {
		Data struct {
			Update *struct {
				PullRequest *struct {
					URL string `json:"url"`
				} `json:"pullRequest"`
			} `json:"updatePullRequestBranch"`
		} `json:"data"`
		Errors []struct {
			Message string `json:"message"`
		} `json:"errors"`
	}
	if err := jsonv2.Unmarshal(raw, &env); err != nil {
		return "", fmt.Errorf("update branch response: %w", err)
	}
	if len(env.Errors) > 0 {
		msg := strings.TrimSpace(env.Errors[0].Message)
		if msg == "" {
			msg = "GitHub refused to update the branch"
		}
		return "", fmt.Errorf("%s", msg)
	}
	if env.Data.Update == nil {
		return "", fmt.Errorf("GitHub did not update the branch")
	}
	url := ""
	if env.Data.Update.PullRequest != nil {
		url = strings.TrimSpace(env.Data.Update.PullRequest.URL)
	}
	return url, nil
}

func validGitOID(s string) bool {
	if len(s) < 7 || len(s) > 64 {
		return false
	}
	for _, c := range s {
		switch {
		case c >= '0' && c <= '9', c >= 'a' && c <= 'f', c >= 'A' && c <= 'F':
		default:
			return false
		}
	}
	return true
}

func validNodeID(id string) bool {
	if id == "" || len(id) > 200 {
		return false
	}
	for _, r := range id {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9':
		case r == '_' || r == '-' || r == '+' || r == '/' || r == '=':
		default:
			return false
		}
	}
	return true
}
