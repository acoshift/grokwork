package ghpr

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
)

// CreatePROpts is one pull request from a branch that is already on GitHub.
type CreatePROpts struct {
	Head  string
	Base  string
	Title string
	Body  string
}

// CreatePRWith opens a pull request. owner and repo may be empty to use the
// checkout's own remote.
func CreatePRWith(ctx context.Context, run Runner, repoDir, owner, repo string, opts CreatePROpts) (ParsedURL, error) {
	if run == nil {
		run = defaultRunner
	}
	if opts.Head == "" || opts.Base == "" || strings.TrimSpace(opts.Title) == "" {
		return ParsedURL{}, fmt.Errorf("pull request needs a head, a base, and a title")
	}
	path, cleanup, err := writeBodyFile(opts.Body)
	if err != nil {
		return ParsedURL{}, err
	}
	defer cleanup()
	args := []string{"pr", "create", "--head", opts.Head, "--base", opts.Base, "--title", opts.Title, "--body-file", path}
	raw, err := run(ctx, repoDir, "gh", repoArgs(args, owner, repo)...)
	if err != nil {
		return ParsedURL{}, err
	}
	urls := ParseGitHubPRURLs(string(raw))
	if len(urls) == 0 {
		return ParsedURL{}, fmt.Errorf("gh pr create: could not parse output %q", truncateForErr(string(raw), 200))
	}
	return urls[len(urls)-1], nil
}

// OpenPRForHeadWith finds the open pull request from head into base.
func OpenPRForHeadWith(ctx context.Context, run Runner, repoDir, owner, repo, head, base string) (ParsedURL, bool, error) {
	if run == nil {
		run = defaultRunner
	}
	args := []string{"pr", "list", "--head", head, "--base", base, "--state", "open", "--json", "url", "--limit", "1"}
	raw, err := run(ctx, repoDir, "gh", repoArgs(args, owner, repo)...)
	if err != nil {
		return ParsedURL{}, false, err
	}
	var list []struct {
		URL string `json:"url"`
	}
	if err := json.Unmarshal(raw, &list); err != nil {
		return ParsedURL{}, false, fmt.Errorf("gh pr list json: %w", err)
	}
	if len(list) == 0 {
		return ParsedURL{}, false, nil
	}
	urls := ParseGitHubPRURLs(list[0].URL)
	if len(urls) == 0 {
		return ParsedURL{}, false, fmt.Errorf("gh pr list: unexpected url %q", truncateForErr(list[0].URL, 200))
	}
	return urls[0], true, nil
}

func repoArgs(args []string, owner, repo string) []string {
	if owner == "" || repo == "" {
		return args
	}
	return append(args, "--repo", owner+"/"+repo)
}
