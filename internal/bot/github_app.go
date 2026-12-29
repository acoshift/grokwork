package bot

import (
	"context"
	"log"

	"github.com/acoshift/grokwork/internal/checks"
	"github.com/acoshift/grokwork/internal/config"
	"github.com/acoshift/grokwork/internal/ghapp"
	"github.com/acoshift/grokwork/internal/ghpr"
)

// GitHub shows the logo of the app that sent a commit status, so the results of checks go
// out as the project's GitHub App. When that does not work, the gh login sends them: a
// result without the logo is better than none.

// GitHubApps is the client for GitHub Apps.
func (b *Bot) GitHubApps() *ghapp.Client { return &b.ghApps }

// AppCred is what ghapp needs of a stored app.
func AppCred(a config.GitHubAppConfig) ghapp.Cred {
	return ghapp.Cred{AppID: a.AppID, Key: a.PrivateKey}
}

// sendStatus tells GitHub one result of a run.
func (b *Bot) sendStatus(ctx context.Context, r checks.Run, st ghpr.CommitStatus) error {
	if app, ok := b.cfg.GitHubAppFor(r.Project); ok {
		err := ghpr.SetCommitStatusAs(r.Owner, r.Repo, r.SHA, st, func(st ghpr.CommitStatus) error {
			return b.ghApps.SetStatus(ctx, AppCred(app), r.Owner, r.Repo, r.SHA, ghapp.Status{
				State: st.State, Context: st.Context, Description: st.Description, TargetURL: st.URL,
			})
		})
		b.noteGitHubApp(r.Project, r.Owner+"/"+r.Repo, err)
		if err == nil {
			return nil
		}
		log.Printf("warn: checks: the GitHub App could not send %s of %s/%s@%.7s, so the gh login does: %v", st.Context, r.Owner, r.Repo, r.SHA, err)
	}
	dir := b.checksRepoDir(ctx, r)
	ctx, cancel := context.WithTimeout(ctx, checksReportTimeout)
	defer cancel()
	return ghpr.SetCommitStatusWith(ctx, b.ghRun(), dir, r.Owner, r.Repo, r.SHA, st)
}

// noteGitHubApp keeps why the app could not send a project's last result.
func (b *Bot) noteGitHubApp(project, repo string, err error) {
	b.ghAppMu.Lock()
	defer b.ghAppMu.Unlock()
	if err == nil {
		delete(b.ghAppProblem, project)
		return
	}
	if b.ghAppProblem == nil {
		b.ghAppProblem = map[string]string{}
	}
	b.ghAppProblem[project] = repo + ": " + err.Error()
}

// GitHubAppProblem is why the gh login sent the project's last result, or empty.
func (b *Bot) GitHubAppProblem(project string) string {
	if b == nil {
		return ""
	}
	b.ghAppMu.Lock()
	defer b.ghAppMu.Unlock()
	return b.ghAppProblem[project]
}

// ForgetGitHubAppProblem is called when the settings change.
func (b *Bot) ForgetGitHubAppProblem(project string) { b.noteGitHubApp(project, "", nil) }
