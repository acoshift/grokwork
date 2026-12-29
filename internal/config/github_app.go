package config

import (
	"errors"
	"fmt"
	"strings"
)

// GitHubAppConfig is the GitHub App that sends check results, so GitHub shows its name
// and logo. Name and URL are what GitHub said about it when it was saved.
type GitHubAppConfig struct {
	AppID string `json:"appId"`
	// PrivateKey is the app's PEM key. It is never shown again.
	PrivateKey string `json:"privateKey"`
	Name       string `json:"name,omitempty"`
	URL        string `json:"url,omitempty"`
}

func (a *GitHubAppConfig) set() bool { return a != nil && a.AppID != "" && a.PrivateKey != "" }

const (
	// GitHubAppDefault uses the app of all projects, GitHubAppOwn one of the project's
	// own, and GitHubAppOff the gh login.
	GitHubAppDefault = "default"
	GitHubAppOwn     = "own"
	GitHubAppOff     = "off"
)

// ProjectGitHubApp is what a project uses instead of the app of all projects.
type ProjectGitHubApp struct {
	Off bool             `json:"off,omitzero"`
	App *GitHubAppConfig `json:"app,omitempty"`
}

func (p *ProjectGitHubApp) mode() string {
	switch {
	case p == nil:
		return GitHubAppDefault
	case p.Off:
		return GitHubAppOff
	default:
		return GitHubAppOwn
	}
}

func cloneGitHubApp(a *GitHubAppConfig) *GitHubAppConfig {
	if a == nil {
		return nil
	}
	return new(*a)
}

func cloneProjectGitHubApp(p *ProjectGitHubApp) *ProjectGitHubApp {
	if p == nil {
		return nil
	}
	return &ProjectGitHubApp{Off: p.Off, App: cloneGitHubApp(p.App)}
}

// GlobalGitHubApp is the app of all projects.
func (c *Config) GlobalGitHubApp() (GitHubAppConfig, bool) {
	if c == nil {
		return GitHubAppConfig{}, false
	}
	c.mu.RLock()
	defer c.mu.RUnlock()
	if !c.GitHubApp.set() {
		return GitHubAppConfig{}, false
	}
	return *c.GitHubApp, true
}

// ProjectGitHubAppMode is what the project uses, and its own app when it uses that.
func (c *Config) ProjectGitHubAppMode(name string) (mode string, own GitHubAppConfig) {
	if c == nil {
		return GitHubAppDefault, GitHubAppConfig{}
	}
	c.mu.RLock()
	defer c.mu.RUnlock()
	p := c.Projects[name].GitHubApp
	if p != nil && p.App != nil {
		own = *p.App
	}
	return p.mode(), own
}

// GitHubAppFor is the app that sends the project's check results. Without one the gh
// login does.
func (c *Config) GitHubAppFor(project string) (GitHubAppConfig, bool) {
	switch mode, own := c.ProjectGitHubAppMode(project); mode {
	case GitHubAppOff:
		return GitHubAppConfig{}, false
	case GitHubAppOwn:
		return own, own.set()
	default:
		return c.GlobalGitHubApp()
	}
}

// SetGlobalGitHubApp stores the app of all projects, or removes it when app is empty.
func (c *Config) SetGlobalGitHubApp(app GitHubAppConfig) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.GitHubApp = nil
	if app.set() {
		c.GitHubApp = &app
	}
	return c.saveLocked()
}

// SetProjectGitHubApp says what a project uses. own is only for GitHubAppOwn. A key is
// removed as soon as the project uses something else.
func (c *Config) SetProjectGitHubApp(name, mode string, own GitHubAppConfig) error {
	var p *ProjectGitHubApp
	switch strings.TrimSpace(mode) {
	case "", GitHubAppDefault:
	case GitHubAppOff:
		p = &ProjectGitHubApp{Off: true}
	case GitHubAppOwn:
		if !own.set() {
			return errors.New("the project's own app needs an App ID and a private key")
		}
		p = &ProjectGitHubApp{App: &own}
	default:
		return fmt.Errorf("unknown choice %q", mode)
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	pc, ok := c.Projects[name]
	if !ok {
		return fmt.Errorf("project %q not found", name)
	}
	pc.GitHubApp = p
	c.Projects[name] = pc
	return c.saveLocked()
}
