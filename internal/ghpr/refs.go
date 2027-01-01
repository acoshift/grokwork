package ghpr

import (
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"strings"
)

// maxRefsPerQuery keeps one GraphQL query small enough for GitHub to answer.
const maxRefsPerQuery = 50

// Ref is the state of an issue or a pull request, whichever the number is.
type Ref struct {
	// Missing means that the repository has nothing with that number.
	Missing bool
	IsPR    bool
	Title   string
	State   string // OPEN, CLOSED, MERGED

	// For a pull request.
	IsDraft          bool
	Conflicts        bool
	ChangesRequested bool
	ChecksFailing    bool
	ChecksPending    bool
}

// RefsWith reads what the numbers of one repository are. A number that GitHub did not
// answer for is left out, which is not the same as Missing.
func RefsWith(ctx context.Context, run Runner, owner, repo string, numbers []int) (map[int]Ref, error) {
	if run == nil {
		run = defaultRunner
	}
	out := make(map[int]Ref, len(numbers))
	for len(numbers) > 0 {
		part := numbers[:min(len(numbers), maxRefsPerQuery)]
		numbers = numbers[len(part):]
		var q strings.Builder
		q.WriteString("query($owner: String!, $repo: String!) { repository(owner: $owner, name: $repo) {")
		for _, n := range part {
			fmt.Fprintf(&q, " n%d: issueOrPullRequest(number: %d) { ...ref }", n, n)
		}
		q.WriteString(` } }
fragment ref on IssueOrPullRequest {
  __typename
  ... on Issue { title issueState: state }
  ... on PullRequest {
    title prState: state isDraft mergeable reviewDecision
    commits(last: 1) { nodes { commit { statusCheckRollup { state } } } }
  }
}`)
		raw, err := run(ctx, "", "gh", "api", "graphql", "-f", "query="+q.String(), "-f", "owner="+owner, "-f", "repo="+repo)
		if err != nil {
			return out, err
		}
		if err := parseRefs(raw, part, out); err != nil {
			return out, err
		}
	}
	return out, nil
}

func parseRefs(raw []byte, numbers []int, out map[int]Ref) error {
	var env struct {
		Data struct {
			Repository map[string]*struct {
				Type       string `json:"__typename"`
				Title      string `json:"title"`
				IssueState string `json:"issueState"`
				PRState    string `json:"prState"`
				IsDraft    bool   `json:"isDraft"`
				Mergeable  string `json:"mergeable"`
				Review     string `json:"reviewDecision"`
				Commits    struct {
					Nodes []struct {
						Commit struct {
							Rollup *struct {
								State string `json:"state"`
							} `json:"statusCheckRollup"`
						} `json:"commit"`
					} `json:"nodes"`
				} `json:"commits"`
			} `json:"repository"`
		} `json:"data"`
		Errors []struct {
			Type    string `json:"type"`
			Message string `json:"message"`
			Path    []any  `json:"path"`
		} `json:"errors"`
	}
	if err := json.Unmarshal(raw, &env); err != nil {
		return fmt.Errorf("read issues and pull requests: %w", err)
	}
	// One number that does not exist is an error beside the answers for the others.
	gone := map[string]bool{}
	for _, e := range env.Errors {
		if len(e.Path) == 2 && e.Type == "NOT_FOUND" {
			gone[fmt.Sprint(e.Path[1])] = true
		}
	}
	if env.Data.Repository == nil {
		if len(env.Errors) > 0 {
			return fmt.Errorf("graphql: %s", env.Errors[0].Message)
		}
		return errors.New("graphql: no answer")
	}
	for _, n := range numbers {
		name := fmt.Sprintf("n%d", n)
		v := env.Data.Repository[name]
		if v == nil {
			if gone[name] {
				out[n] = Ref{Missing: true}
			}
			continue
		}
		r := Ref{IsPR: v.Type == "PullRequest", Title: v.Title, State: v.IssueState + v.PRState}
		if r.IsPR {
			r.IsDraft = v.IsDraft
			r.Conflicts = v.Mergeable == "CONFLICTING"
			r.ChangesRequested = v.Review == "CHANGES_REQUESTED"
			for _, c := range v.Commits.Nodes {
				if c.Commit.Rollup != nil {
					r.ChecksFailing = c.Commit.Rollup.State == "FAILURE" || c.Commit.Rollup.State == "ERROR"
					r.ChecksPending = c.Commit.Rollup.State == "PENDING" || c.Commit.Rollup.State == "EXPECTED"
				}
			}
		}
		out[n] = r
	}
	return nil
}

// RunState is the state of one GitHub Actions run.
type RunState struct {
	Missing    bool
	Status     string // queued, in_progress, completed, …
	Conclusion string // success, failure, …, when completed
}

// RunStateWith reads the state of a run and nothing of its jobs.
func RunStateWith(ctx context.Context, run Runner, owner, repo string, id int64) (RunState, error) {
	if run == nil {
		run = defaultRunner
	}
	raw, err := run(ctx, "", "gh", "api", fmt.Sprintf("repos/%s/%s/actions/runs/%d", owner, repo, id))
	if err != nil {
		if strings.Contains(err.Error(), "HTTP 404") {
			return RunState{Missing: true}, nil
		}
		return RunState{}, err
	}
	var v struct {
		Status     string `json:"status"`
		Conclusion string `json:"conclusion"`
		Message    string `json:"message"` // in place of the others, for an error
	}
	if err := json.Unmarshal(raw, &v); err != nil {
		return RunState{}, fmt.Errorf("read run: %w", err)
	}
	if v.Message == "Not Found" {
		return RunState{Missing: true}, nil
	}
	if v.Message != "" || v.Status == "" {
		return RunState{}, fmt.Errorf("read run: %s", v.Message)
	}
	return RunState{Status: v.Status, Conclusion: v.Conclusion}, nil
}
