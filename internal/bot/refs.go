package bot

import (
	"fmt"
	"slices"
	"strings"
)

// GitHubKey names a pull request or an issue. GitHub numbers both in one series for
// each repository, so a number is never two things.
func GitHubKey(owner, repo string, n int) string {
	return strings.ToLower(fmt.Sprintf("%s/%s#%d", owner, repo, n))
}

// KnownGitHubRefs returns the pull requests that grokwork tracks in those projects, and
// the issues that their sessions are about, by GitHubKey. It asks GitHub nothing.
func (b *Bot) KnownGitHubRefs(projects []string) (prs map[string]ShipPRRow, issues map[string]bool) {
	prs, issues = map[string]ShipPRRow{}, map[string]bool{}
	if b == nil || b.sessions == nil {
		return prs, issues
	}
	// Not nil: that would mean every project.
	projects = append([]string{}, projects...)
	for _, r := range b.ListShipBoardAmong("", "all", projects).Rows {
		if r.GHOwner != "" && r.GHRepo != "" && r.Number > 0 {
			prs[GitHubKey(r.GHOwner, r.GHRepo, r.Number)] = r
		}
	}
	for _, l := range b.sessions.List() {
		if !slices.Contains(projects, l.Project) {
			continue
		}
		for _, iss := range l.Issues {
			if !iss.IsLinear() && !iss.IsClickUp() && iss.Owner != "" && iss.Repo != "" && iss.Number > 0 {
				issues[GitHubKey(iss.Owner, iss.Repo, iss.Number)] = true
			}
		}
	}
	return prs, issues
}
