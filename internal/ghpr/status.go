package ghpr

import (
	"cmp"
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"regexp"
	"strings"
)

// CommitStatus is one check result that GitHub shows on a commit.
type CommitStatus struct {
	Context string
	// State is pending, success, failure, or error.
	State       string
	Description string
	URL         string
}

// maxStatusDescription is GitHub's limit.
const maxStatusDescription = 140

var commitSHARe = regexp.MustCompile(`^[0-9a-fA-F]{40}([0-9a-fA-F]{24})?$`)

// check refuses what GitHub would, and cuts a text that is too long for it.
func (st CommitStatus) check(owner, repo, sha string) (CommitStatus, error) {
	switch {
	case !validRepoSegment(owner) || !validRepoSegment(repo):
		return st, errors.New("invalid repository")
	case !commitSHARe.MatchString(sha):
		return st, errors.New("invalid commit")
	case st.Context == "" || st.State == "":
		return st, errors.New("a status needs a context and a state")
	}
	if r := []rune(st.Description); len(r) > maxStatusDescription {
		st.Description = string(r[:maxStatusDescription-1]) + "…"
	}
	return st, nil
}

// SetCommitStatusAs posts a status through send, which speaks for somebody other than the
// gh login.
func SetCommitStatusAs(owner, repo, sha string, st CommitStatus, send func(CommitStatus) error) error {
	st, err := st.check(owner, repo, sha)
	if err != nil {
		return err
	}
	return send(st)
}

// SetCommitStatusWith posts a status. The newest one of a context replaces those before.
func SetCommitStatusWith(ctx context.Context, run Runner, repoDir, owner, repo, sha string, st CommitStatus) error {
	if run == nil {
		run = defaultRunner
	}
	st, err := st.check(owner, repo, sha)
	if err != nil {
		return err
	}
	args := []string{
		"api", "--method", "POST", fmt.Sprintf("repos/%s/%s/statuses/%s", owner, repo, sha),
		"-f", "state=" + st.State, "-f", "context=" + st.Context, "-f", "description=" + st.Description,
	}
	if st.URL != "" {
		args = append(args, "-f", "target_url="+st.URL)
	}
	raw, err := run(ctx, repoDir, "gh", args...)
	if err != nil {
		return err
	}
	// gh prints the body of an error too, and the runner takes any output for success.
	var resp struct {
		State   string `json:"state"`
		Message string `json:"message"`
	}
	if err := json.Unmarshal(raw, &resp); err != nil {
		return errors.New("GitHub gave no answer to the status")
	}
	if !strings.EqualFold(resp.State, st.State) {
		return fmt.Errorf("GitHub refused the status: %s", cmp.Or(resp.Message, "no reason given"))
	}
	return nil
}
