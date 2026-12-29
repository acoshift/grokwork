package web

import (
	"cmp"
	"context"
	"errors"
	"regexp"
	"strings"
	"time"

	"github.com/acoshift/grokwork/internal/bot"
	"github.com/acoshift/grokwork/internal/config"
	"github.com/acoshift/grokwork/internal/ghapp"
)

// The GitHub App that sends check results (internal/bot/github_app.go): one for all
// projects, or a project's own.

// githubAppCheckMax is how many repositories one check asks GitHub about.
const githubAppCheckMax = 40

// GitHub takes the App ID, and also the newer client ID.
var githubAppIDRe = regexp.MustCompile(`^[A-Za-z0-9.]{1,64}$`)

func githubAppJSON(a config.GitHubAppConfig) map[string]any {
	return map[string]any{"appId": a.AppID, "name": a.Name, "url": a.URL, "keySet": a.PrivateKey != ""}
}

func (s *Server) globalGitHubAppJSON() map[string]any {
	app, _ := s.cfg.GlobalGitHubApp()
	return githubAppJSON(app)
}

func (s *Server) projectGitHubAppJSON(project string) map[string]any {
	mode, own := s.cfg.ProjectGitHubAppMode(project)
	out := githubAppJSON(own)
	uses, _ := s.cfg.GitHubAppFor(project)
	out["mode"], out["uses"], out["problem"] = mode, uses.Name, s.bot.GitHubAppProblem(project)
	return out
}

// githubAppFromArgs reads an app that somebody enters, and asks GitHub about it: a wrong
// key would otherwise only show as a missing logo. An empty key keeps the stored one.
func (s *Server) githubAppFromArgs(args map[string]any, stored config.GitHubAppConfig) (config.GitHubAppConfig, error) {
	app := config.GitHubAppConfig{AppID: strings.TrimSpace(argStringOrStored(args, "appId", stored.AppID)), PrivateKey: stored.PrivateKey}
	if !githubAppIDRe.MatchString(app.AppID) {
		return app, errors.New("enter the App ID: it is on the app's page on GitHub, under About")
	}
	if raw := argString(args, "privateKey"); strings.TrimSpace(raw) != "" {
		key, err := ghapp.NormalizeKey(raw)
		if err != nil {
			return app, err
		}
		app.PrivateKey = key
	}
	if app.PrivateKey == "" {
		return app, errors.New("choose the private key: a .pem file that GitHub gives you on the app's page")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	info, err := s.bot.GitHubApps().App(ctx, bot.AppCred(app))
	if err != nil {
		return app, err
	}
	if !info.CanWrite {
		return app, errors.New("the app may not write commit statuses: on GitHub, give it the repository permission Commit statuses, Read and write")
	}
	app.Name, app.URL = cmp.Or(info.Name, "GitHub App"), info.URL
	return app, nil
}

func (s *Server) setGlobalGitHubApp(args map[string]any) (map[string]any, error) {
	app := config.GitHubAppConfig{}
	if clear, _ := opsArgBool(args, "clear"); !clear {
		stored, _ := s.cfg.GlobalGitHubApp()
		var err error
		if app, err = s.githubAppFromArgs(args, stored); err != nil {
			return nil, err
		}
	}
	err := s.cfg.SetGlobalGitHubApp(app)
	for _, name := range s.cfg.ProjectNames() {
		s.bot.ForgetGitHubAppProblem(name)
	}
	return map[string]any{"ok": err == nil, "name": app.Name}, err
}

func (s *Server) setProjectGitHubApp(project string, args map[string]any) (map[string]any, error) {
	mode := strings.TrimSpace(argString(args, "mode"))
	app := config.GitHubAppConfig{}
	if mode == config.GitHubAppOwn {
		_, stored := s.cfg.ProjectGitHubAppMode(project)
		var err error
		if app, err = s.githubAppFromArgs(args, stored); err != nil {
			return nil, err
		}
	}
	err := s.cfg.SetProjectGitHubApp(project, mode, app)
	s.bot.ForgetGitHubAppProblem(project)
	return map[string]any{"ok": err == nil, "name": app.Name}, err
}

// checkGitHubApp says in which repositories the app is installed: those of one project,
// or of every project that reports check results.
func (s *Server) checkGitHubApp(project string) (map[string]any, error) {
	names := []string{project}
	if project == "" {
		names = names[:0]
		for _, name := range s.cfg.ProjectNames() {
			if s.cfg.ProjectChecksReport(name) {
				names = append(names, name)
			}
		}
	} else if _, ok := s.cfg.ProjectPath(project); !ok {
		return nil, errUserMCPNotFound
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	rows := []map[string]any{}
	for _, name := range names {
		app, ok := s.cfg.GitHubAppFor(name)
		if !ok {
			continue
		}
		repos, err := s.cfg.ProjectRepoCatalog(ctx, name)
		if err != nil {
			return nil, errors.New("could not read the repositories of " + name)
		}
		for _, r := range repos {
			if len(rows) == githubAppCheckMax {
				break
			}
			row := map[string]any{"project": name, "owner": r.Owner, "repo": r.Repo, "app": app.Name, "ok": true}
			if err := s.bot.GitHubApps().Check(ctx, bot.AppCred(app), r.Owner, r.Repo); err != nil {
				row["ok"], row["error"] = false, err.Error()
			} else {
				s.bot.ForgetGitHubAppProblem(name)
			}
			rows = append(rows, row)
		}
	}
	return map[string]any{"ok": true, "repos": rows}, nil
}
