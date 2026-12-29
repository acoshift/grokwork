package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/acoshift/grokwork/internal/gitworktree"
)

// ProjectLinearConfig is per-project Linear integration settings (opt-in).
type ProjectLinearConfig struct {
	Enabled bool   `json:"enabled,omitempty"`
	APIKey  string `json:"apiKey,omitempty"`  // secret; never log or send to Discord
	TeamKey string `json:"teamKey,omitempty"` // e.g. "ENG"
}

// ProjectClickUpConfig is per-project ClickUp integration settings (opt-in).
type ProjectClickUpConfig struct {
	Enabled        bool   `json:"enabled,omitempty"`
	APIKey         string `json:"apiKey,omitempty"`         // secret; never log or send to Discord
	WorkspaceID    string `json:"workspaceId,omitempty"`    // ClickUp workspace (API team_id)
	ListID         string `json:"listId,omitempty"`         // home list for web list page
	CustomIdPrefix string `json:"customIdPrefix,omitempty"` // e.g. "DEV" for bare PREFIX-N bind
}

// ProjectFigmaConfig is per-project Figma read access (opt-in).
// APIKey is the account: a personal access token or a plan access token.
// Different projects store different tokens and never share one.
type ProjectFigmaConfig struct {
	Enabled      bool   `json:"enabled,omitempty"`
	APIKey       string `json:"apiKey,omitempty"`       // secret; never log or send to Discord
	AccountLabel string `json:"accountLabel,omitempty"` // operator-typed name for the account, not a secret
}

// ProjectConfig is one named project entry (path + optional integrations).
type ProjectConfig struct {
	Path             string `json:"path"`
	DiscordChannelID string `json:"discordChannelId,omitempty"` // preferred channel for web-created threads
	DiscordGuildID   string `json:"discordGuildId,omitempty"`   // Discord server for deep links (multi-guild)
	// AllowedUserIDs are this project's direct members (namespaced actor ids;
	// a bare id still means Discord). Together with Teams they are the whole
	// allowlist: no members and no team with members → fail-closed (no one may
	// @Grok on this project's channels).
	AllowedUserIDs []string `json:"allowedUserIds,omitempty"`
	// Teams grant access + capabilities. Key is a stable id, lowercased.
	Teams map[string]TeamConfig `json:"teams,omitempty"`
	// RepoFetchIntervalMinutes controls idle background git fetch for this
	// project's main checkout. nil/omitted → DefaultRepoFetchIntervalMinutes (5).
	// 0 disables the idle loop. Merging a pull request in the web UI still
	// fetches that checkout once. New worktrees always
	// fetch with a short hardcoded throttle (see gitworktree.CreateFetchThrottle).
	RepoFetchIntervalMinutes *int `json:"repoFetchIntervalMinutes,omitempty"`
	// PreferGrokOrigin fetches remote-tracking refs from the configured Grok
	// Origin repo before GitHub. It does nothing when GrokOriginRepo is empty.
	// Pushes still go to GitHub.
	PreferGrokOrigin bool `json:"preferGrokOrigin,omitzero"`
	// GrokOriginRepo is "owner/repo" on Grok Origin. Empty means fetches stay
	// on GitHub: no preferred read and no rate-limit backup. The transport
	// (SSH or HTTPS) still follows the GitHub origin remote. Pushes are unchanged.
	GrokOriginRepo string `json:"grokOriginRepo,omitempty"`
	// Disabled turns off this project's background git fetch and GitHub PR
	// sync (open-PR import and status refresh). Absent or false leaves those
	// jobs on. Discord, the web UI, deploys, manual fetches, and worktree
	// creation are unchanged. A positive repoFetchIntervalMinutes still does
	// not fetch while this is set.
	Disabled bool `json:"disabled,omitzero"`
	// DirectToPrimary, when true, new sessions stamp ShipMode=direct and ship
	// via fast-forward push to the project primary (no PR). nil/false = PR mode.
	DirectToPrimary *bool `json:"directToPrimary,omitempty"`
	// AgentMCPAlways, when true, grokwork MCP attaches on Grok investigate and
	// plan as well as ship/fix. That drops --deny MCPTool, so every MCP server
	// in the operator's user config and any worktree .grok/config.toml also
	// attaches — trusted internal projects only. nil/false keeps the default
	// (Grok investigate stays off). Host agentMCP: false still kills every attach.
	AgentMCPAlways *bool `json:"agentMCPAlways,omitempty"`
	// QuickReview has a small model look at every pull request (Config.QuickReviewModel).
	// nil means off.
	QuickReview *bool `json:"quickReview,omitempty"`
	// SensitivePaths are globs for code that must not go wrong. A quick review of a
	// change there suggests a deep one.
	SensitivePaths []string `json:"sensitivePaths,omitempty"`
	// Checks has this machine run the checks that the repository names in
	// .grokwork/checks.yaml, for each pull request. nil means off.
	Checks *bool `json:"checks,omitempty"`
	// ChecksReport tells GitHub the results of Checks. nil means off.
	ChecksReport *bool `json:"checksReport,omitempty"`
	// RetestBeforeMerge makes the merge queue bring a pull request up to date with
	// its base branch and wait for its checks again before it merges. nil means off.
	RetestBeforeMerge *bool `json:"retestBeforeMerge,omitempty"`
	// RepoWorktrees, when true, gives sessions their own worktrees in a project
	// folder that a person made and that holds several repositories. Folders made
	// by grokwork always work so.
	RepoWorktrees *bool `json:"repoWorktrees,omitempty"`
	// Memory lets agents read and write the project's notes. nil means on.
	Memory *bool `json:"memory,omitempty"`
	// ClaudeToken is a `claude setup-token` token. This project's claude runs use
	// its account in place of the one signed in on the host. Secret: never log it
	// or send it to a client.
	ClaudeToken string `json:"claudeToken,omitempty"`
	// SafeTeamMode enables capability templates (K16). nil/false → legacy builder default.
	SafeTeamMode            *bool  `json:"safeTeamMode,omitempty"`
	SafeTeamDefaultTemplate string `json:"safeTeamDefaultTemplate,omitempty"` // default investigator
	DefaultMode             string `json:"defaultMode,omitempty"`             // investigate|fix|… empty=legacy
	// CaseKey overrides the prefix new case keys take. Empty derives it from
	// the project name (see ProjectCaseKeyPrefix).
	CaseKey string `json:"caseKey,omitempty"`
	// PrimaryBranch is the short git branch grokwork treats as this project's
	// primary (worktree base, direct ship, /sync, commits default, deploy empty
	// allowlist, Actions tip). Empty = origin/HEAD heuristic. Single path
	// component only; never include "origin/" or refs/ prefixes.
	PrimaryBranch string `json:"primaryBranch,omitempty"`
	// CherryPickTargets are short branch names the commits UI may cherry-pick
	// onto (typically staging/production). Empty = feature off. Primary is
	// never a valid runtime target even if listed. Single path component each.
	CherryPickTargets []string `json:"cherryPickTargets,omitempty"`
	// ForcePushTargets, when true, the commits UI points one SHA at
	// CherryPickTargets instead of cherry-picking. A missing remote branch is
	// created; an existing one is fast-forwarded or moved with a lease.
	// nil/false = cherry-pick.
	ForcePushTargets *bool `json:"forcePushTargets,omitempty"`
	// SLA are this project's per-severity case deadlines, keyed by severity
	// (see sla.go). Absent or empty means this project has no SLAs, which is
	// deliberately different from having ones nobody can meet.
	SLA                 map[string]SLATarget    `json:"sla,omitempty"`
	CapabilityTemplates map[string]Capabilities `json:"capabilityTemplates,omitempty"`
	CapabilityByUser    map[string]string       `json:"capabilityByUser,omitempty"` // actor ID → template
	InvestigateTools    string                  `json:"investigateTools,omitempty"` // comma tools allowlist
	// VerifyCommands are project shell checks run by @Grok /verify (no Grok).
	VerifyCommands []VerifyCommand       `json:"verifyCommands,omitempty"`
	GitHub         *ProjectGitHubConfig  `json:"github,omitempty"`
	Linear         *ProjectLinearConfig  `json:"linear,omitempty"`
	ClickUp        *ProjectClickUpConfig `json:"clickup,omitempty"`
	Figma          *ProjectFigmaConfig   `json:"figma,omitempty"`
	// Errors is per-provider production error-source opt-in (GCP / Sentry / deploys.app).
	// nil means none configured. This is not grokwork's own deploy pipeline.
	Errors *ProjectErrorsConfig `json:"errors,omitempty"`
	// Deploy is per-project deploy policy and credentials. The pipeline itself
	// lives in the repo at .grokwork/deploy.yaml (see internal/deploy).
	Deploy *ProjectDeployConfig `json:"deploy,omitempty"`
	// Actions is per-project GitHub Actions policy (branch locks for dispatch).
	// nil means unset — no locks.
	Actions *ProjectActionsConfig `json:"actions,omitempty"`
	// Storage is a whole-block override of the host default (or disabled).
	// nil means inherit GlobalStorage when set. An override may omit
	// CredentialsFile; EffectiveStorage then uses the global key (GCS with
	// no key at either layer is host gcloud ADC).
	Storage *StorageConfig `json:"storage,omitempty"`
}

// ProjectActionsConfig is per-project GitHub Actions settings.
type ProjectActionsConfig struct {
	DispatchRules []ActionsDispatchRule `json:"dispatchRules,omitempty"`
}

// ActionsDispatchRule restricts which refs a workflow may be dispatched on.
// Workflow is a file name (e.g. "deploy.yml"), matched against filepath.Base
// of the workflow path, case-insensitively. Repo is optional ("name" or
// "owner/name"); empty means any repo in the project.
type ActionsDispatchRule struct {
	Repo     string   `json:"repo,omitempty"`
	Workflow string   `json:"workflow"`
	Branches []string `json:"branches"`
}

// VerifyCommand is one named verify harness entry.
type VerifyCommand struct {
	Name      string `json:"name"`
	Command   string `json:"command"`
	TimeoutMs int    `json:"timeoutMs,omitempty"` // default 600000
}

// ProjectsMap is project name → config. JSON accepts either a path string or a full object.
type ProjectsMap map[string]ProjectConfig

// PathProjects builds a ProjectsMap from name→path only (tests and simple setups).
func PathProjects(m map[string]string) ProjectsMap {
	if m == nil {
		return ProjectsMap{}
	}
	out := make(ProjectsMap, len(m))
	for name, path := range m {
		out[name] = ProjectConfig{Path: path}
	}
	return out
}

func (m *ProjectsMap) UnmarshalJSON(b []byte) error {
	if string(b) == "null" {
		*m = nil
		return nil
	}
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(b, &raw); err != nil {
		return err
	}
	out := make(ProjectsMap, len(raw))
	for name, rb := range raw {
		var path string
		if err := json.Unmarshal(rb, &path); err == nil {
			out[name] = ProjectConfig{Path: path}
			continue
		}
		var pc ProjectConfig
		if err := json.Unmarshal(rb, &pc); err != nil {
			return fmt.Errorf("projects[%q]: %w", name, err)
		}
		if strings.TrimSpace(pc.Path) == "" {
			return fmt.Errorf("projects[%q]: path is required", name)
		}
		pc.Path = strings.TrimSpace(pc.Path)
		pc.DiscordChannelID = strings.TrimSpace(pc.DiscordChannelID)
		pc.DiscordGuildID = strings.TrimSpace(pc.DiscordGuildID)
		pc.AllowedUserIDs = cleanIDList(pc.AllowedUserIDs)
		teams, err := normalizeTeams(pc.Teams)
		if err != nil {
			return fmt.Errorf("projects[%q]: %w", name, err)
		}
		pc.Teams = teams
		sla, err := normalizeSLA(pc.SLA)
		if err != nil {
			return fmt.Errorf("projects[%q]: %w", name, err)
		}
		pc.SLA = sla
		if pc.Linear != nil {
			pc.Linear.TeamKey = strings.TrimSpace(pc.Linear.TeamKey)
			pc.Linear.APIKey = strings.TrimSpace(pc.Linear.APIKey)
		}
		if pc.ClickUp != nil {
			pc.ClickUp.APIKey = strings.TrimSpace(pc.ClickUp.APIKey)
			pc.ClickUp.WorkspaceID = strings.TrimSpace(pc.ClickUp.WorkspaceID)
			pc.ClickUp.ListID = strings.TrimSpace(pc.ClickUp.ListID)
			pc.ClickUp.CustomIdPrefix = strings.ToUpper(strings.TrimSpace(pc.ClickUp.CustomIdPrefix))
		}
		if pc.Figma != nil {
			pc.Figma.APIKey = strings.TrimSpace(pc.Figma.APIKey)
			pc.Figma.AccountLabel = cleanFigmaAccountLabel(pc.Figma.AccountLabel)
			if utf8.RuneCountInString(pc.Figma.AccountLabel) > figmaAccountLabelMax {
				pc.Figma.AccountLabel = string([]rune(pc.Figma.AccountLabel)[:figmaAccountLabelMax])
			}
			if !pc.Figma.Enabled && pc.Figma.APIKey == "" && pc.Figma.AccountLabel == "" {
				pc.Figma = nil
			}
		}
		if pc.GitHub != nil {
			for i := range pc.GitHub.Repos {
				pc.GitHub.Repos[i].Owner = strings.TrimSpace(pc.GitHub.Repos[i].Owner)
				pc.GitHub.Repos[i].Repo = strings.TrimSpace(pc.GitHub.Repos[i].Repo)
			}
			pc.GitHub.Owner = strings.TrimSpace(pc.GitHub.Owner)
			pc.GitHub.Repo = strings.TrimSpace(pc.GitHub.Repo)
			if len(pc.GitHub.NormalizedRepos()) == 0 {
				pc.GitHub = nil
			}
		}
		pc.Deploy = normalizeProjectDeploy(pc.Deploy)
		pc.Actions = normalizeProjectActions(pc.Actions)
		errs, err := normalizeProjectErrors(pc.Errors)
		if err != nil {
			return fmt.Errorf("projects[%q]: errors: %w", name, err)
		}
		pc.Errors = errs
		st, err := normalizeStorage(pc.Storage, true)
		if err != nil {
			return fmt.Errorf("projects[%q]: storage: %w", name, err)
		}
		pc.Storage = st
		pc.CherryPickTargets = cleanIDList(pc.CherryPickTargets)
		if len(pc.CherryPickTargets) == 0 {
			pc.CherryPickTargets = nil
		}
		repo, ok := gitworktree.NormalizeGrokOriginRepo(pc.GrokOriginRepo)
		if !ok {
			return fmt.Errorf("projects[%q]: grokOriginRepo must be owner/repo", name)
		}
		pc.GrokOriginRepo = repo
		out[name] = pc
	}
	*m = out
	return nil
}

func (m ProjectsMap) MarshalJSON() ([]byte, error) {
	if m == nil {
		return []byte("null"), nil
	}
	// Always write object form so Linear/GitHub fields round-trip.
	type outObj struct {
		Path                     string                  `json:"path"`
		DiscordChannelID         string                  `json:"discordChannelId,omitempty"`
		DiscordGuildID           string                  `json:"discordGuildId,omitempty"`
		AllowedUserIDs           []string                `json:"allowedUserIds,omitempty"`
		Teams                    map[string]TeamConfig   `json:"teams,omitempty"`
		RepoFetchIntervalMinutes *int                    `json:"repoFetchIntervalMinutes,omitempty"`
		PreferGrokOrigin         bool                    `json:"preferGrokOrigin,omitzero"`
		GrokOriginRepo           string                  `json:"grokOriginRepo,omitempty"`
		Disabled                 bool                    `json:"disabled,omitzero"`
		DirectToPrimary          *bool                   `json:"directToPrimary,omitempty"`
		AgentMCPAlways           *bool                   `json:"agentMCPAlways,omitempty"`
		QuickReview              *bool                   `json:"quickReview,omitempty"`
		SensitivePaths           []string                `json:"sensitivePaths,omitempty"`
		Checks                   *bool                   `json:"checks,omitempty"`
		ChecksReport             *bool                   `json:"checksReport,omitempty"`
		RetestBeforeMerge        *bool                   `json:"retestBeforeMerge,omitempty"`
		RepoWorktrees            *bool                   `json:"repoWorktrees,omitempty"`
		Memory                   *bool                   `json:"memory,omitempty"`
		ClaudeToken              string                  `json:"claudeToken,omitempty"`
		SafeTeamMode             *bool                   `json:"safeTeamMode,omitempty"`
		SafeTeamDefaultTemplate  string                  `json:"safeTeamDefaultTemplate,omitempty"`
		DefaultMode              string                  `json:"defaultMode,omitempty"`
		CaseKey                  string                  `json:"caseKey,omitempty"`
		PrimaryBranch            string                  `json:"primaryBranch,omitempty"`
		CherryPickTargets        []string                `json:"cherryPickTargets,omitempty"`
		ForcePushTargets         *bool                   `json:"forcePushTargets,omitempty"`
		SLA                      map[string]SLATarget    `json:"sla,omitempty"`
		CapabilityTemplates      map[string]Capabilities `json:"capabilityTemplates,omitempty"`
		CapabilityByUser         map[string]string       `json:"capabilityByUser,omitempty"`
		InvestigateTools         string                  `json:"investigateTools,omitempty"`
		VerifyCommands           []VerifyCommand         `json:"verifyCommands,omitempty"`
		GitHub                   *ProjectGitHubConfig    `json:"github,omitempty"`
		Linear                   *ProjectLinearConfig    `json:"linear,omitempty"`
		ClickUp                  *ProjectClickUpConfig   `json:"clickup,omitempty"`
		Figma                    *ProjectFigmaConfig     `json:"figma,omitempty"`
		Errors                   *ProjectErrorsConfig    `json:"errors,omitempty"`
		Deploy                   *ProjectDeployConfig    `json:"deploy,omitempty"`
		Actions                  *ProjectActionsConfig   `json:"actions,omitempty"`
		Storage                  *StorageConfig          `json:"storage,omitempty"`
	}
	out := make(map[string]outObj, len(m))
	for name, pc := range m {
		out[name] = outObj{
			Path:                     pc.Path,
			DiscordChannelID:         pc.DiscordChannelID,
			DiscordGuildID:           pc.DiscordGuildID,
			AllowedUserIDs:           slices.Clone(pc.AllowedUserIDs),
			Teams:                    cloneTeams(pc.Teams),
			RepoFetchIntervalMinutes: cloneIntPtr(pc.RepoFetchIntervalMinutes),
			PreferGrokOrigin:         pc.PreferGrokOrigin,
			GrokOriginRepo:           pc.GrokOriginRepo,
			Disabled:                 pc.Disabled,
			DirectToPrimary:          cloneBoolPtr(pc.DirectToPrimary),
			AgentMCPAlways:           cloneBoolPtr(pc.AgentMCPAlways),
			QuickReview:              cloneBoolPtr(pc.QuickReview),
			SensitivePaths:           slices.Clone(pc.SensitivePaths),
			Checks:                   cloneBoolPtr(pc.Checks),
			ChecksReport:             cloneBoolPtr(pc.ChecksReport),
			RetestBeforeMerge:        cloneBoolPtr(pc.RetestBeforeMerge),
			RepoWorktrees:            cloneBoolPtr(pc.RepoWorktrees),
			Memory:                   cloneBoolPtr(pc.Memory),
			ClaudeToken:              pc.ClaudeToken,
			SafeTeamMode:             cloneBoolPtr(pc.SafeTeamMode),
			SafeTeamDefaultTemplate:  pc.SafeTeamDefaultTemplate,
			DefaultMode:              pc.DefaultMode,
			CaseKey:                  pc.CaseKey,
			PrimaryBranch:            pc.PrimaryBranch,
			CherryPickTargets:        slices.Clone(pc.CherryPickTargets),
			ForcePushTargets:         cloneBoolPtr(pc.ForcePushTargets),
			SLA:                      cloneSLA(pc.SLA),
			CapabilityTemplates:      cloneCapabilitiesMap(pc.CapabilityTemplates),
			CapabilityByUser:         cloneStringMap(pc.CapabilityByUser),
			InvestigateTools:         pc.InvestigateTools,
			VerifyCommands:           cloneVerifyCommands(pc.VerifyCommands),
			GitHub:                   cloneProjectGitHub(pc.GitHub),
			Linear:                   cloneProjectLinear(pc.Linear),
			ClickUp:                  cloneProjectClickUp(pc.ClickUp),
			Figma:                    cloneProjectFigma(pc.Figma),
			Errors:                   cloneProjectErrors(pc.Errors),
			Deploy:                   cloneProjectDeploy(pc.Deploy),
			Actions:                  cloneProjectActions(pc.Actions),
			Storage:                  cloneStorage(pc.Storage),
		}
	}
	return json.Marshal(out)
}

func cloneVerifyCommands(in []VerifyCommand) []VerifyCommand {
	if len(in) == 0 {
		return nil
	}
	return slices.Clone(in)
}

func cloneProjectLinear(l *ProjectLinearConfig) *ProjectLinearConfig {
	if l == nil {
		return nil
	}
	cp := *l
	return &cp
}

func cloneProjectClickUp(c *ProjectClickUpConfig) *ProjectClickUpConfig {
	if c == nil {
		return nil
	}
	cp := *c
	return &cp
}

func cloneProjectFigma(f *ProjectFigmaConfig) *ProjectFigmaConfig {
	if f == nil {
		return nil
	}
	cp := *f
	return &cp
}

func cloneProjectsMap(m ProjectsMap) ProjectsMap {
	if m == nil {
		return ProjectsMap{}
	}
	out := make(ProjectsMap, len(m))
	for k, v := range m {
		out[k] = ProjectConfig{
			Path:                     v.Path,
			DiscordChannelID:         v.DiscordChannelID,
			DiscordGuildID:           v.DiscordGuildID,
			AllowedUserIDs:           slices.Clone(v.AllowedUserIDs),
			Teams:                    cloneTeams(v.Teams),
			RepoFetchIntervalMinutes: cloneIntPtr(v.RepoFetchIntervalMinutes),
			PreferGrokOrigin:         v.PreferGrokOrigin,
			GrokOriginRepo:           v.GrokOriginRepo,
			Disabled:                 v.Disabled,
			DirectToPrimary:          cloneBoolPtr(v.DirectToPrimary),
			AgentMCPAlways:           cloneBoolPtr(v.AgentMCPAlways),
			QuickReview:              cloneBoolPtr(v.QuickReview),
			SensitivePaths:           slices.Clone(v.SensitivePaths),
			Checks:                   cloneBoolPtr(v.Checks),
			ChecksReport:             cloneBoolPtr(v.ChecksReport),
			RetestBeforeMerge:        cloneBoolPtr(v.RetestBeforeMerge),
			RepoWorktrees:            cloneBoolPtr(v.RepoWorktrees),
			Memory:                   cloneBoolPtr(v.Memory),
			ClaudeToken:              v.ClaudeToken,
			SafeTeamMode:             cloneBoolPtr(v.SafeTeamMode),
			SafeTeamDefaultTemplate:  v.SafeTeamDefaultTemplate,
			DefaultMode:              v.DefaultMode,
			CaseKey:                  v.CaseKey,
			PrimaryBranch:            v.PrimaryBranch,
			CherryPickTargets:        slices.Clone(v.CherryPickTargets),
			ForcePushTargets:         cloneBoolPtr(v.ForcePushTargets),
			SLA:                      cloneSLA(v.SLA),
			CapabilityTemplates:      cloneCapabilitiesMap(v.CapabilityTemplates),
			CapabilityByUser:         cloneStringMap(v.CapabilityByUser),
			InvestigateTools:         v.InvestigateTools,
			VerifyCommands:           cloneVerifyCommands(v.VerifyCommands),
			GitHub:                   cloneProjectGitHub(v.GitHub),
			Linear:                   cloneProjectLinear(v.Linear),
			ClickUp:                  cloneProjectClickUp(v.ClickUp),
			Figma:                    cloneProjectFigma(v.Figma),
			Errors:                   cloneProjectErrors(v.Errors),
			Deploy:                   cloneProjectDeploy(v.Deploy),
			Actions:                  cloneProjectActions(v.Actions),
			Storage:                  cloneStorage(v.Storage),
		}
	}
	return out
}

// ProjectVerifyCommands returns a copy of projects.*.verifyCommands.
func (c *Config) ProjectVerifyCommands(name string) []VerifyCommand {
	if c == nil {
		return nil
	}
	c.mu.RLock()
	defer c.mu.RUnlock()
	pc, ok := c.Projects[name]
	if !ok {
		return nil
	}
	return cloneVerifyCommands(pc.VerifyCommands)
}

// SetProjectVerifyCommands replaces verify commands and persists.
// Each entry needs non-empty name and command. Empty list clears.
func (c *Config) SetProjectVerifyCommands(name string, cmds []VerifyCommand) error {
	name = strings.TrimSpace(name)
	if name == "" {
		return fmt.Errorf("project name is required")
	}
	clean := make([]VerifyCommand, 0, len(cmds))
	for _, cmd := range cmds {
		n := strings.TrimSpace(cmd.Name)
		co := strings.TrimSpace(cmd.Command)
		if n == "" || co == "" {
			return fmt.Errorf("verify command requires name and command")
		}
		to := cmd.TimeoutMs
		if to < 0 {
			return fmt.Errorf("timeoutMs must be >= 0")
		}
		clean = append(clean, VerifyCommand{Name: n, Command: co, TimeoutMs: to})
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	pc, ok := c.Projects[name]
	if !ok {
		return fmt.Errorf("project %q not found", name)
	}
	if len(clean) == 0 {
		pc.VerifyCommands = nil
	} else {
		pc.VerifyCommands = clean
	}
	c.Projects[name] = pc
	return c.saveLocked()
}

// FormatVerifyCommandsText renders commands for the project config textarea.
// Each line: "name | command" or "name | command | timeoutMs".
func FormatVerifyCommandsText(cmds []VerifyCommand) string {
	if len(cmds) == 0 {
		return ""
	}
	var b strings.Builder
	for i, cmd := range cmds {
		if i > 0 {
			b.WriteByte('\n')
		}
		b.WriteString(cmd.Name)
		b.WriteString(" | ")
		b.WriteString(cmd.Command)
		if cmd.TimeoutMs > 0 {
			b.WriteString(" | ")
			b.WriteString(strconv.Itoa(cmd.TimeoutMs))
		}
	}
	return b.String()
}

// ParseVerifyCommandsText parses the project config textarea format.
// Lines: "name | command" or "name | command | timeoutMs".
// Also accepts "name: command" for simple entries (no timeout).
// Blank lines and lines starting with # are ignored.
func ParseVerifyCommandsText(text string) ([]VerifyCommand, error) {
	text = strings.ReplaceAll(text, "\r\n", "\n")
	text = strings.ReplaceAll(text, "\r", "\n")
	var out []VerifyCommand
	i := -1
	for line := range strings.SplitSeq(text, "\n") {
		i++
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		var name, command, timeoutStr string
		if strings.Contains(line, "|") {
			parts := strings.SplitN(line, "|", 3)
			name = strings.TrimSpace(parts[0])
			if len(parts) < 2 {
				return nil, fmt.Errorf("line %d: expected name | command", i+1)
			}
			command = strings.TrimSpace(parts[1])
			if len(parts) == 3 {
				timeoutStr = strings.TrimSpace(parts[2])
			}
		} else if idx := strings.Index(line, ":"); idx > 0 {
			name = strings.TrimSpace(line[:idx])
			command = strings.TrimSpace(line[idx+1:])
		} else {
			return nil, fmt.Errorf("line %d: use \"name | command\" or \"name: command\"", i+1)
		}
		if name == "" || command == "" {
			return nil, fmt.Errorf("line %d: name and command are required", i+1)
		}
		cmd := VerifyCommand{Name: name, Command: command}
		if timeoutStr != "" {
			ms, err := strconv.Atoi(timeoutStr)
			if err != nil || ms < 0 {
				return nil, fmt.Errorf("line %d: timeoutMs must be a non-negative integer", i+1)
			}
			cmd.TimeoutMs = ms
		}
		out = append(out, cmd)
	}
	return out, nil
}

// ProjectRepoFetchIntervalMinutes returns the effective idle auto-fetch
// interval in minutes for a project. Unknown/empty project uses the default.
// Explicit 0 disables idle auto-fetch.
func (c *Config) ProjectRepoFetchIntervalMinutes(name string) int {
	if c == nil {
		return DefaultRepoFetchIntervalMinutes
	}
	c.mu.RLock()
	defer c.mu.RUnlock()
	pc, ok := c.Projects[name]
	if !ok || pc.RepoFetchIntervalMinutes == nil {
		return DefaultRepoFetchIntervalMinutes
	}
	if *pc.RepoFetchIntervalMinutes < 0 {
		return DefaultRepoFetchIntervalMinutes
	}
	return *pc.RepoFetchIntervalMinutes
}

// ProjectRepoFetchInterval returns the idle auto-fetch throttle as a duration.
// 0 means idle auto-fetch is disabled for this project.
func (c *Config) ProjectRepoFetchInterval(name string) time.Duration {
	mins := c.ProjectRepoFetchIntervalMinutes(name)
	if mins <= 0 {
		return 0
	}
	return time.Duration(mins) * time.Minute
}

// IdleRepoFetchTarget is one project main checkout for the idle fetch loop.
type IdleRepoFetchTarget struct {
	Name             string
	Path             string
	Interval         time.Duration // 0 = disabled
	PreferGrokOrigin bool
	GrokOriginRepo   string
	// FastForward keeps the files of the main checkout current as well, for a
	// folder grokwork made. PrimaryBranch is the project's setting, or empty.
	FastForward   bool
	PrimaryBranch string
}

// IdleRepoFetchTargets returns projects with their idle-fetch intervals.
// Paths are unique by absolute path when possible so shared checkouts fetch once.
func (c *Config) IdleRepoFetchTargets() []IdleRepoFetchTarget {
	if c == nil {
		return nil
	}
	c.mu.RLock()
	defer c.mu.RUnlock()
	names := make([]string, 0, len(c.Projects))
	for n := range c.Projects {
		names = append(names, n)
	}
	slices.Sort(names)
	seen := make(map[string]struct{}, len(names))
	out := make([]IdleRepoFetchTarget, 0, len(names))
	for _, n := range names {
		pc := c.Projects[n]
		path := strings.TrimSpace(pc.Path)
		if path == "" {
			continue
		}
		mins := DefaultRepoFetchIntervalMinutes
		if pc.Disabled {
			// Same as an explicit 0: this project is not fetched, and the path
			// stays unmarked so an enabled project on the same checkout still is.
			mins = 0
		} else if pc.RepoFetchIntervalMinutes != nil {
			if *pc.RepoFetchIntervalMinutes < 0 {
				mins = DefaultRepoFetchIntervalMinutes
			} else {
				mins = *pc.RepoFetchIntervalMinutes
			}
		}
		var interval time.Duration
		if mins > 0 {
			interval = time.Duration(mins) * time.Minute
		}
		key := path
		if interval <= 0 {
			// Still list disabled projects so callers can count them, but skip
			// path dedupe so another project sharing the path can stay enabled.
			out = append(out, IdleRepoFetchTarget{Name: n, Path: path, Interval: 0})
			continue
		}
		if _, ok := seen[key]; ok {
			continue
		}
		seen[key] = struct{}{}
		out = append(out, IdleRepoFetchTarget{
			Name:             n,
			Path:             path,
			Interval:         interval,
			PreferGrokOrigin: pc.PreferGrokOrigin,
			GrokOriginRepo:   pc.GrokOriginRepo,
			FastForward:      c.managedPathLocked(path),
			PrimaryBranch:    strings.TrimSpace(pc.PrimaryBranch),
		})
	}
	return out
}

// SetProjectRepoFetchIntervalMinutes sets the per-project idle auto-fetch
// interval and persists. 0 disables idle auto-fetch. Negative values are rejected.
func (c *Config) SetProjectRepoFetchIntervalMinutes(name string, minutes int) error {
	name = strings.TrimSpace(name)
	if name == "" {
		return fmt.Errorf("project name is required")
	}
	if minutes < 0 {
		return fmt.Errorf("repoFetchIntervalMinutes must be >= 0 (0 disables idle auto-fetch)")
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	pc, ok := c.Projects[name]
	if !ok {
		return fmt.Errorf("project %q not found", name)
	}
	d := minutes
	pc.RepoFetchIntervalMinutes = &d
	c.Projects[name] = pc
	return c.saveLocked()
}

// GrokOriginSettings is how this project's data fetches talk to Grok Origin.
// An empty Repo leaves fetches on GitHub.
type GrokOriginSettings struct {
	// Prefer reads Repo before GitHub. Ignored when Repo is empty.
	Prefer bool
	// Repo is "owner/repo" on Grok Origin. Empty leaves fetches on GitHub.
	Repo string
}

// ProjectGrokOriginSettings reports the preference and owner/repo override
// for one project. An unknown project returns the zero value.
func (c *Config) ProjectGrokOriginSettings(name string) GrokOriginSettings {
	if c == nil {
		return GrokOriginSettings{}
	}
	c.mu.RLock()
	defer c.mu.RUnlock()
	pc, ok := c.Projects[name]
	if !ok {
		return GrokOriginSettings{}
	}
	return GrokOriginSettings{Prefer: pc.PreferGrokOrigin, Repo: pc.GrokOriginRepo}
}

// GrokOriginSettingsForPath reports the settings for the checkout at path.
// Shared checkouts follow the idle-fetch rule: the first enabled project
// in name order that uses the path supplies both values.
func (c *Config) GrokOriginSettingsForPath(path string) GrokOriginSettings {
	path = strings.TrimSpace(path)
	if c == nil || path == "" {
		return GrokOriginSettings{}
	}
	// The setting names one repository, so it also covers the only one in a
	// folder grokwork made, and none when there are several.
	folder := ""
	if dir := filepath.Dir(path); slices.Equal(ProjectCheckouts(dir), []string{path}) {
		folder = dir
	}
	c.mu.RLock()
	defer c.mu.RUnlock()
	names := make([]string, 0, len(c.Projects))
	for n := range c.Projects {
		names = append(names, n)
	}
	slices.Sort(names)
	for _, n := range names {
		pc := c.Projects[n]
		own := strings.TrimSpace(pc.Path)
		if pc.Disabled || own != path && (folder == "" || own != folder || !c.managedPathLocked(own)) {
			continue
		}
		return GrokOriginSettings{Prefer: pc.PreferGrokOrigin, Repo: pc.GrokOriginRepo}
	}
	return GrokOriginSettings{}
}

// ProjectPreferGrokOrigin reports whether this project's data fetches read
// Grok Origin before GitHub. An unknown project does not.
func (c *Config) ProjectPreferGrokOrigin(name string) bool {
	return c.ProjectGrokOriginSettings(name).Prefer
}

// PreferGrokOriginForPath reports the flag for the checkout at path.
// Shared checkouts follow the idle-fetch rule: the first enabled project
// in name order that uses the path supplies the flag.
func (c *Config) PreferGrokOriginForPath(path string) bool {
	return c.GrokOriginSettingsForPath(path).Prefer
}

// SetProjectRepoFetch sets the idle interval, the Grok Origin preference,
// and the owner/repo together, so saving the settings form cannot clear
// one and leave the others. An empty grokOriginRepo turns Grok Origin off.
func (c *Config) SetProjectRepoFetch(name string, minutes int, preferGrokOrigin bool, grokOriginRepo string) error {
	name = strings.TrimSpace(name)
	if name == "" {
		return fmt.Errorf("project name is required")
	}
	if minutes < 0 {
		return fmt.Errorf("repoFetchIntervalMinutes must be >= 0 (0 disables idle auto-fetch)")
	}
	repo, ok := gitworktree.NormalizeGrokOriginRepo(grokOriginRepo)
	if !ok {
		return fmt.Errorf("grokOriginRepo must be owner/repo")
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	pc, found := c.Projects[name]
	if !found {
		return fmt.Errorf("project %q not found", name)
	}
	pc.RepoFetchIntervalMinutes = new(minutes)
	pc.PreferGrokOrigin = preferGrokOrigin
	pc.GrokOriginRepo = repo
	c.Projects[name] = pc
	return c.saveLocked()
}

// ProjectDisabled reports whether background git fetch and GitHub PR sync
// are off for this project. An unknown project is not disabled.
func (c *Config) ProjectDisabled(name string) bool {
	if c == nil {
		return false
	}
	c.mu.RLock()
	defer c.mu.RUnlock()
	pc, ok := c.Projects[name]
	return ok && pc.Disabled
}

// SetProjectDisabled turns background git fetch and GitHub PR sync on or off
// for one project and persists. The next cron cycle reads the new value.
func (c *Config) SetProjectDisabled(name string, disabled bool) error {
	name = strings.TrimSpace(name)
	if name == "" {
		return fmt.Errorf("project name is required")
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	pc, ok := c.Projects[name]
	if !ok {
		return fmt.Errorf("project %q not found", name)
	}
	pc.Disabled = disabled
	c.Projects[name] = pc
	return c.saveLocked()
}

// caseKeyOverridePattern is the shape a hand-set case-key prefix must have: a
// letter, then up to nine more letters or digits.
//
// The length bound matters as much as the character set. sessionstore's
// CaseKeyPrefix caps a prefix at MaxCaseKeyPrefixLen runes, so an override
// longer than that would be stored whole and minted truncated — the settings
// page would show SUPPORTDESKPORTAL while cases came out SUPPORTDES-1. Config
// deliberately does not import sessionstore (turning a name into a prefix is
// sessionstore's job, not config's), so the two constants are kept in step by
// TestCaseKeyOverrideMatchesMintedPrefix instead.
var caseKeyOverridePattern = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9]{0,9}$`)

// ProjectCaseKey returns the configured case-key prefix override, or "" when
// the project has none and keys should derive from its name.
//
// It is deliberately consulted only when a key is *minted*: changing it later
// renames nothing, because keys already written into commits and into other
// cases have to keep resolving.
func (c *Config) ProjectCaseKey(name string) string {
	if c == nil {
		return ""
	}
	c.mu.RLock()
	defer c.mu.RUnlock()
	pc, ok := c.Projects[name]
	if !ok {
		return ""
	}
	return strings.TrimSpace(pc.CaseKey)
}

// SetProjectCaseKey sets the case-key prefix override and persists it. An empty
// value clears the override (back to deriving from the project name).
func (c *Config) SetProjectCaseKey(name, prefix string) error {
	name = strings.TrimSpace(name)
	if name == "" {
		return fmt.Errorf("project name is required")
	}
	prefix = strings.TrimSpace(prefix)
	if prefix != "" && !caseKeyOverridePattern.MatchString(prefix) {
		return fmt.Errorf("case key must start with a letter, contain only letters and digits, and be at most 10 characters")
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	pc, ok := c.Projects[name]
	if !ok {
		return fmt.Errorf("unknown project %q", name)
	}
	pc.CaseKey = strings.ToUpper(prefix)
	c.Projects[name] = pc
	return c.saveLocked()
}

// MaxPrimaryBranchLen is the max rune length for projects.*.primaryBranch.
const MaxPrimaryBranchLen = 128

// ValidatePrimaryBranchName is a documented best-effort subset of
// `git check-ref-format --branch` for a single path component (no '/').
func ValidatePrimaryBranchName(branch string) error {
	branch = strings.TrimSpace(branch)
	if branch == "" {
		return fmt.Errorf("primary branch is empty")
	}
	if len([]rune(branch)) > MaxPrimaryBranchLen {
		return fmt.Errorf("primary branch is longer than %d characters", MaxPrimaryBranchLen)
	}
	if branch == "HEAD" {
		return fmt.Errorf("primary branch cannot be HEAD")
	}
	if strings.Contains(branch, "/") {
		return fmt.Errorf("primary branch must be a single path component (no '/')")
	}
	if strings.HasPrefix(branch, "-") {
		return fmt.Errorf("primary branch cannot start with '-'")
	}
	if strings.HasPrefix(branch, ".") {
		return fmt.Errorf("primary branch cannot start with '.'")
	}
	if strings.HasSuffix(branch, ".") {
		return fmt.Errorf("primary branch cannot end with '.'")
	}
	if strings.HasSuffix(branch, ".lock") {
		return fmt.Errorf("primary branch cannot end with '.lock'")
	}
	if branch == "@" {
		return fmt.Errorf("primary branch cannot be '@'")
	}
	if strings.Contains(branch, "..") || strings.Contains(branch, "@{") {
		return fmt.Errorf("primary branch contains disallowed sequence")
	}
	for _, r := range branch {
		if r <= 0x1f || r == 0x7f || r == ' ' || r == '~' || r == '^' || r == ':' ||
			r == '?' || r == '*' || r == '[' || r == '\\' {
			return fmt.Errorf("primary branch contains disallowed character")
		}
	}
	return nil
}

// ProjectPrimaryBranch returns the effective primary branch override for a
// project, or "" when unset or invalid (invalid values stay on disk for repair).
func (c *Config) ProjectPrimaryBranch(name string) string {
	if c == nil {
		return ""
	}
	c.mu.RLock()
	defer c.mu.RUnlock()
	pc, ok := c.Projects[name]
	if !ok {
		return ""
	}
	raw := strings.TrimSpace(pc.PrimaryBranch)
	if raw == "" {
		return ""
	}
	if err := ValidatePrimaryBranchName(raw); err != nil {
		return ""
	}
	return raw
}

// SetProjectPrimaryBranch sets the project primary branch override and
// persists. Empty clears the override (back to origin/HEAD heuristic).
func (c *Config) SetProjectPrimaryBranch(name, branch string) error {
	name = strings.TrimSpace(name)
	if name == "" {
		return fmt.Errorf("project name is required")
	}
	branch = strings.TrimSpace(branch)
	if branch != "" {
		if err := ValidatePrimaryBranchName(branch); err != nil {
			return err
		}
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	pc, ok := c.Projects[name]
	if !ok {
		return fmt.Errorf("project %q not found", name)
	}
	pc.PrimaryBranch = branch
	c.Projects[name] = pc
	return c.saveLocked()
}

// MaxCherryPickTargets is the max length of projects.*.cherryPickTargets.
const MaxCherryPickTargets = 8

func effectiveCherryPickTargets(raw []string) []string {
	var out []string
	for _, n := range raw {
		n = strings.TrimSpace(n)
		if n == "" {
			continue
		}
		if ValidatePrimaryBranchName(n) != nil {
			continue
		}
		if slices.Contains(out, n) {
			continue
		}
		out = append(out, n)
		if len(out) >= MaxCherryPickTargets {
			break
		}
	}
	return out
}

func cherryPickTargetsInvalid(raw []string) bool {
	for _, n := range raw {
		n = strings.TrimSpace(n)
		if n == "" {
			continue
		}
		if ValidatePrimaryBranchName(n) != nil {
			return true
		}
	}
	return false
}

// ProjectCherryPickTargets returns valid target branch names (empty = off).
func (c *Config) ProjectCherryPickTargets(name string) []string {
	if c == nil {
		return nil
	}
	c.mu.RLock()
	defer c.mu.RUnlock()
	pc, ok := c.Projects[name]
	if !ok {
		return nil
	}
	return effectiveCherryPickTargets(pc.CherryPickTargets)
}

func cleanCherryPickTargets(targets []string) ([]string, error) {
	cleaned := cleanIDList(targets)
	if len(cleaned) > MaxCherryPickTargets {
		return nil, fmt.Errorf("at most %d cherry-pick targets", MaxCherryPickTargets)
	}
	for _, t := range cleaned {
		if err := ValidatePrimaryBranchName(t); err != nil {
			return nil, fmt.Errorf("cherry-pick target %q: %w", t, err)
		}
	}
	if len(cleaned) == 0 {
		return nil, nil
	}
	return cleaned, nil
}

// SetProjectCherryPickTargets replaces the allowlist and persists. Empty clears
// (feature off). Every non-empty name must pass ValidatePrimaryBranchName.
// Does not change ForcePushTargets.
func (c *Config) SetProjectCherryPickTargets(name string, targets []string) error {
	return c.setProjectCherryPick(name, targets, nil)
}

// SetProjectCherryPickConfig replaces the allowlist and force-push mode in one
// persist. force true → commits UI force-pushes one SHA onto the targets.
func (c *Config) SetProjectCherryPickConfig(name string, targets []string, force bool) error {
	return c.setProjectCherryPick(name, targets, &force)
}

func (c *Config) setProjectCherryPick(name string, targets []string, force *bool) error {
	name = strings.TrimSpace(name)
	if name == "" {
		return fmt.Errorf("project name is required")
	}
	cleaned, err := cleanCherryPickTargets(targets)
	if err != nil {
		return err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	pc, ok := c.Projects[name]
	if !ok {
		return fmt.Errorf("project %q not found", name)
	}
	pc.CherryPickTargets = cleaned
	if force != nil {
		if *force {
			pc.ForcePushTargets = new(true)
		} else {
			pc.ForcePushTargets = nil
		}
	}
	c.Projects[name] = pc
	return c.saveLocked()
}

// ProjectForcePushTargets reports whether the commits UI force-pushes onto
// cherryPickTargets instead of cherry-picking. nil/false → cherry-pick.
func (c *Config) ProjectForcePushTargets(name string) bool {
	if c == nil {
		return false
	}
	c.mu.RLock()
	defer c.mu.RUnlock()
	pc, ok := c.Projects[name]
	return ok && pc.ForcePushTargets != nil && *pc.ForcePushTargets
}

// ProjectDirectToPrimary reports whether new sessions for this project use
// direct-to-primary ship mode (no PR). nil/false → false (PR mode).
func (c *Config) ProjectDirectToPrimary(name string) bool {
	if c == nil {
		return false
	}
	c.mu.RLock()
	defer c.mu.RUnlock()
	pc, ok := c.Projects[name]
	return ok && pc.DirectToPrimary != nil && *pc.DirectToPrimary
}

// SetProjectDirectToPrimary sets per-project direct-to-primary mode and persists.
// true enables No-PR ship; false clears the opt-in (PR mode).
func (c *Config) SetProjectDirectToPrimary(name string, enabled bool) error {
	name = strings.TrimSpace(name)
	if name == "" {
		return fmt.Errorf("project name is required")
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	pc, ok := c.Projects[name]
	if !ok {
		return fmt.Errorf("project %q not found", name)
	}
	if enabled {
		pc.DirectToPrimary = new(true)
	} else {
		pc.DirectToPrimary = nil
	}
	c.Projects[name] = pc
	return c.saveLocked()
}

// ProjectAgentMCPAlways reports whether this project attaches grokwork MCP on
// Grok investigate/plan as well as ship/fix. nil/false → default (Grok
// investigate stays off). Host AgentMCPEnabled still gates every attach.
func (c *Config) ProjectAgentMCPAlways(name string) bool {
	if c == nil {
		return false
	}
	c.mu.RLock()
	defer c.mu.RUnlock()
	pc, ok := c.Projects[name]
	return ok && pc.AgentMCPAlways != nil && *pc.AgentMCPAlways
}

// SetProjectAgentMCPAlways sets per-project always-attach MCP and persists.
// true enables Grok investigate/plan attach; false clears the opt-in.
func (c *Config) SetProjectAgentMCPAlways(name string, enabled bool) error {
	name = strings.TrimSpace(name)
	if name == "" {
		return fmt.Errorf("project name is required")
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	pc, ok := c.Projects[name]
	if !ok {
		return fmt.Errorf("project %q not found", name)
	}
	if enabled {
		pc.AgentMCPAlways = new(true)
	} else {
		pc.AgentMCPAlways = nil
	}
	c.Projects[name] = pc
	return c.saveLocked()
}

// ProjectQuickReview reports whether a small model looks at every pull request of
// the project.
func (c *Config) ProjectQuickReview(name string) bool {
	if c == nil {
		return false
	}
	c.mu.RLock()
	defer c.mu.RUnlock()
	pc, ok := c.Projects[name]
	return ok && pc.QuickReview != nil && *pc.QuickReview
}

// ProjectSensitivePaths are the globs of code that wants a deep review.
func (c *Config) ProjectSensitivePaths(name string) []string {
	if c == nil {
		return nil
	}
	c.mu.RLock()
	defer c.mu.RUnlock()
	return slices.Clone(c.Projects[name].SensitivePaths)
}

const maxSensitivePaths = 100

// SetProjectQuickReview turns quick reviews on or off, sets the sensitive paths, and
// persists. Turning them on needs a model, or nothing would happen and nobody would
// see why.
func (c *Config) SetProjectQuickReview(name string, enabled bool, sensitive []string) error {
	name = strings.TrimSpace(name)
	if name == "" {
		return fmt.Errorf("project name is required")
	}
	var paths []string
	for _, p := range sensitive {
		if p = strings.TrimSpace(p); p != "" && !slices.Contains(paths, p) {
			paths = append(paths, p)
		}
	}
	if len(paths) > maxSensitivePaths {
		return fmt.Errorf("too many sensitive paths: %d is the limit", maxSensitivePaths)
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	pc, ok := c.Projects[name]
	if !ok {
		return fmt.Errorf("project %q not found", name)
	}
	if enabled && strings.TrimSpace(c.QuickReviewModel) == "" {
		return fmt.Errorf("choose a model for quick reviews first, in Settings under Agent and models")
	}
	pc.QuickReview = nil
	if enabled {
		pc.QuickReview = new(true)
	}
	pc.SensitivePaths = paths
	c.Projects[name] = pc
	return c.saveLocked()
}

// ProjectRetestBeforeMerge reports whether the merge queue tests a pull request
// again on the latest base branch before it merges.
func (c *Config) ProjectRetestBeforeMerge(name string) bool {
	if c == nil {
		return false
	}
	c.mu.RLock()
	defer c.mu.RUnlock()
	pc, ok := c.Projects[name]
	return ok && pc.RetestBeforeMerge != nil && *pc.RetestBeforeMerge
}

// SetProjectRetestBeforeMerge sets it and persists.
func (c *Config) SetProjectRetestBeforeMerge(name string, enabled bool) error {
	name = strings.TrimSpace(name)
	if name == "" {
		return fmt.Errorf("project name is required")
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	pc, ok := c.Projects[name]
	if !ok {
		return fmt.Errorf("project %q not found", name)
	}
	pc.RetestBeforeMerge = nil
	if enabled {
		pc.RetestBeforeMerge = new(true)
	}
	c.Projects[name] = pc
	return c.saveLocked()
}

// SetProjectRepoWorktrees turns on worktrees per session for a folder of several
// repositories that grokwork did not make, and persists.
func (c *Config) SetProjectRepoWorktrees(name string, enabled bool) error {
	name = strings.TrimSpace(name)
	c.mu.Lock()
	defer c.mu.Unlock()
	pc, ok := c.Projects[name]
	switch {
	case !ok:
		return fmt.Errorf("project %q not found", name)
	case enabled && c.managedPathLocked(pc.Path):
		return errors.New("this project already works this way")
	case enabled && (hasGitDir(pc.Path) || len(childRepos(pc.Path)) == 0):
		return errors.New("only for a folder that holds repositories and is not one itself")
	}
	pc.RepoWorktrees = nil
	if enabled {
		pc.RepoWorktrees = new(true)
	}
	c.Projects[name] = pc
	return c.saveLocked()
}

// ProjectMemoryEnabled reports whether agents see and change the project's notes.
// Unset means on. An unknown project has none.
func (c *Config) ProjectMemoryEnabled(name string) bool {
	if c == nil {
		return false
	}
	c.mu.RLock()
	defer c.mu.RUnlock()
	pc, ok := c.Projects[name]
	return ok && (pc.Memory == nil || *pc.Memory)
}

// SetProjectMemory turns the project's notes on or off for agents and persists.
// The notes themselves are kept.
func (c *Config) SetProjectMemory(name string, enabled bool) error {
	name = strings.TrimSpace(name)
	if name == "" {
		return fmt.Errorf("project name is required")
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	pc, ok := c.Projects[name]
	if !ok {
		return fmt.Errorf("project %q not found", name)
	}
	if enabled {
		pc.Memory = nil
	} else {
		pc.Memory = new(false)
	}
	c.Projects[name] = pc
	return c.saveLocked()
}

// ValidDefaultModes are accepted projects.*.defaultMode values (empty = legacy fix).
var ValidDefaultModes = map[string]bool{
	"":            true,
	"investigate": true,
	"fix":         true,
	"explain":     true,
	"case":        true,
}

// SetProjectSafeTeam sets SafeTeamMode, default template, and defaultMode and persists.
// enabled=false clears SafeTeamMode (legacy builder default for unmapped).
// defaultTemplate empty → "investigator". defaultMode must be empty or a known mode.
func (c *Config) SetProjectSafeTeam(name string, enabled bool, defaultTemplate, defaultMode string) error {
	name = strings.TrimSpace(name)
	if name == "" {
		return fmt.Errorf("project name is required")
	}
	defaultTemplate = strings.TrimSpace(strings.ToLower(defaultTemplate))
	if defaultTemplate == "" {
		defaultTemplate = "investigator"
	}
	defaultMode = strings.TrimSpace(strings.ToLower(defaultMode))
	if !ValidDefaultModes[defaultMode] {
		return fmt.Errorf("defaultMode must be empty, investigate, fix, explain, or case")
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	pc, ok := c.Projects[name]
	if !ok {
		return fmt.Errorf("project %q not found", name)
	}
	// Reject unknown templates (builtin or project overlay).
	if _, ok := lookupTemplate(defaultTemplate, pc.CapabilityTemplates); !ok {
		return fmt.Errorf("unknown capability template %q", defaultTemplate)
	}
	if enabled {
		pc.SafeTeamMode = new(true)
	} else {
		pc.SafeTeamMode = nil
	}
	if defaultTemplate == "investigator" {
		pc.SafeTeamDefaultTemplate = ""
	} else {
		pc.SafeTeamDefaultTemplate = defaultTemplate
	}
	pc.DefaultMode = defaultMode
	c.Projects[name] = pc
	return c.saveLocked()
}

// SetProjectSafeTeamPolicy sets SafeTeamMode and the unmapped default template
// without touching DefaultMode (the web Access tab posts policy alone).
// enabled=false clears SafeTeamMode (legacy builder default for unmapped).
// defaultTemplate empty → "investigator".
func (c *Config) SetProjectSafeTeamPolicy(name string, enabled bool, defaultTemplate string) error {
	name = strings.TrimSpace(name)
	if name == "" {
		return fmt.Errorf("project name is required")
	}
	defaultTemplate = strings.TrimSpace(strings.ToLower(defaultTemplate))
	if defaultTemplate == "" {
		defaultTemplate = "investigator"
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	pc, ok := c.Projects[name]
	if !ok {
		return fmt.Errorf("project %q not found", name)
	}
	if _, ok := lookupTemplate(defaultTemplate, pc.CapabilityTemplates); !ok {
		return fmt.Errorf("unknown capability template %q", defaultTemplate)
	}
	if enabled {
		pc.SafeTeamMode = new(true)
	} else {
		pc.SafeTeamMode = nil
	}
	if defaultTemplate == "investigator" {
		pc.SafeTeamDefaultTemplate = ""
	} else {
		pc.SafeTeamDefaultTemplate = defaultTemplate
	}
	c.Projects[name] = pc
	return c.saveLocked()
}

// SetProjectDefaultMode sets projects.*.defaultMode alone (the web Workflow
// tab posts it apart from safe-team policy). Must be empty or a known mode.
func (c *Config) SetProjectDefaultMode(name, defaultMode string) error {
	name = strings.TrimSpace(name)
	if name == "" {
		return fmt.Errorf("project name is required")
	}
	defaultMode = strings.TrimSpace(strings.ToLower(defaultMode))
	if !ValidDefaultModes[defaultMode] {
		return fmt.Errorf("defaultMode must be empty, investigate, fix, explain, or case")
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	pc, ok := c.Projects[name]
	if !ok {
		return fmt.Errorf("project %q not found", name)
	}
	pc.DefaultMode = defaultMode
	c.Projects[name] = pc
	return c.saveLocked()
}

// SetProjectCapabilityByUser sets or clears a user → template map entry.
// template empty removes the mapping.
func (c *Config) SetProjectCapabilityByUser(name, userID, template string) error {
	return c.setProjectCapabilityMap(name, userID, template)
}

// RemoveProjectCapabilityByUser removes a user capability map entry.
func (c *Config) RemoveProjectCapabilityByUser(name, userID string) error {
	return c.setProjectCapabilityMap(name, userID, "")
}

func (c *Config) setProjectCapabilityMap(name, id, template string) error {
	name = strings.TrimSpace(name)
	id = strings.TrimSpace(id)
	template = strings.TrimSpace(strings.ToLower(template))
	if name == "" {
		return fmt.Errorf("project name is required")
	}
	if id == "" {
		return fmt.Errorf("user id is required")
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	pc, ok := c.Projects[name]
	if !ok {
		return fmt.Errorf("project %q not found", name)
	}
	if template != "" {
		if _, ok := lookupTemplate(template, pc.CapabilityTemplates); !ok {
			return fmt.Errorf("unknown capability template %q", template)
		}
	}
	m := cloneStringMap(pc.CapabilityByUser)
	if template == "" {
		delete(m, id)
	} else {
		m[id] = template
	}
	if len(m) == 0 {
		m = nil
	}
	pc.CapabilityByUser = m
	c.Projects[name] = pc
	return c.saveLocked()
}

// ProjectEnvKeySuffix maps a project name to the env suffix for LINEAR_API_KEY_<SUFFIX>.
// Example: "homeconnect" → "HOMECONNECT", "hah-platform" → "HAH_PLATFORM".
func ProjectEnvKeySuffix(project string) string {
	project = strings.TrimSpace(project)
	if project == "" {
		return ""
	}
	var b strings.Builder
	b.Grow(len(project))
	for _, r := range project {
		switch {
		case unicode.IsLetter(r) || unicode.IsDigit(r):
			b.WriteRune(unicode.ToUpper(r))
		default:
			b.WriteByte('_')
		}
	}
	return b.String()
}

func linearAPIKeyFromEnv(project string) string {
	suf := ProjectEnvKeySuffix(project)
	if suf == "" {
		return ""
	}
	return strings.TrimSpace(os.Getenv("LINEAR_API_KEY_" + suf))
}

// ProjectLinearEnabled reports whether Linear is opted in for the project.
func (c *Config) ProjectLinearEnabled(name string) bool {
	if c == nil {
		return false
	}
	c.mu.RLock()
	defer c.mu.RUnlock()
	pc, ok := c.Projects[name]
	return ok && pc.Linear != nil && pc.Linear.Enabled
}

// ProjectLinearAPIKey returns the effective API key for the project:
// config value if set, else LINEAR_API_KEY_<PROJECT> env.
func (c *Config) ProjectLinearAPIKey(name string) string {
	if c == nil {
		return ""
	}
	c.mu.RLock()
	var fromConfig string
	if pc, ok := c.Projects[name]; ok && pc.Linear != nil {
		fromConfig = strings.TrimSpace(pc.Linear.APIKey)
	}
	c.mu.RUnlock()
	if fromConfig != "" {
		return fromConfig
	}
	return linearAPIKeyFromEnv(name)
}

// ProjectLinearTeamKey returns the configured team key (e.g. "ENG"), or empty.
func (c *Config) ProjectLinearTeamKey(name string) string {
	if c == nil {
		return ""
	}
	c.mu.RLock()
	defer c.mu.RUnlock()
	pc, ok := c.Projects[name]
	if !ok || pc.Linear == nil {
		return ""
	}
	return strings.TrimSpace(pc.Linear.TeamKey)
}

// ProjectLinearCanResolve is true when Linear is enabled and an API key is available.
func (c *Config) ProjectLinearCanResolve(name string) bool {
	return c.ProjectLinearEnabled(name) && c.ProjectLinearAPIKey(name) != ""
}

// SetProjectLinear updates Linear settings for an existing project and persists.
// apiKey empty means leave the stored key unchanged; clearAPIKey true clears it.
func (c *Config) SetProjectLinear(name string, enabled bool, teamKey, apiKey string, clearAPIKey bool) error {
	name = strings.TrimSpace(name)
	if name == "" {
		return fmt.Errorf("project name is required")
	}
	teamKey = strings.TrimSpace(teamKey)
	apiKey = strings.TrimSpace(apiKey)

	c.mu.Lock()
	defer c.mu.Unlock()
	pc, ok := c.Projects[name]
	if !ok {
		return fmt.Errorf("project %q not found", name)
	}
	lin := pc.Linear
	if lin == nil {
		lin = &ProjectLinearConfig{}
	} else {
		cp := *lin
		lin = &cp
	}
	lin.Enabled = enabled
	lin.TeamKey = teamKey
	if clearAPIKey {
		lin.APIKey = ""
	} else if apiKey != "" {
		lin.APIKey = apiKey
	}
	if !lin.Enabled && lin.APIKey == "" && lin.TeamKey == "" {
		pc.Linear = nil
	} else {
		pc.Linear = lin
	}
	c.Projects[name] = pc
	return c.saveLocked()
}

// AnyProjectLinearEnabled reports whether any project has Linear opted in.
func (c *Config) AnyProjectLinearEnabled() bool {
	if c == nil {
		return false
	}
	c.mu.RLock()
	defer c.mu.RUnlock()
	for _, pc := range c.Projects {
		if pc.Linear != nil && pc.Linear.Enabled {
			return true
		}
	}
	return false
}

func clickupAPIKeyFromEnv(project string) string {
	suf := ProjectEnvKeySuffix(project)
	if suf == "" {
		return ""
	}
	return strings.TrimSpace(os.Getenv("CLICKUP_API_KEY_" + suf))
}

// ProjectClickUpEnabled reports whether ClickUp is opted in for the project.
func (c *Config) ProjectClickUpEnabled(name string) bool {
	if c == nil {
		return false
	}
	c.mu.RLock()
	defer c.mu.RUnlock()
	pc, ok := c.Projects[name]
	return ok && pc.ClickUp != nil && pc.ClickUp.Enabled
}

// ProjectClickUpAPIKey returns config key or CLICKUP_API_KEY_<PROJECT> env.
func (c *Config) ProjectClickUpAPIKey(name string) string {
	if c == nil {
		return ""
	}
	c.mu.RLock()
	var fromConfig string
	if pc, ok := c.Projects[name]; ok && pc.ClickUp != nil {
		fromConfig = strings.TrimSpace(pc.ClickUp.APIKey)
	}
	c.mu.RUnlock()
	if fromConfig != "" {
		return fromConfig
	}
	return clickupAPIKeyFromEnv(name)
}

// ProjectClickUpWorkspaceID returns the configured workspace id.
func (c *Config) ProjectClickUpWorkspaceID(name string) string {
	if c == nil {
		return ""
	}
	c.mu.RLock()
	defer c.mu.RUnlock()
	pc, ok := c.Projects[name]
	if !ok || pc.ClickUp == nil {
		return ""
	}
	return strings.TrimSpace(pc.ClickUp.WorkspaceID)
}

// ProjectClickUpListID returns the configured list id.
func (c *Config) ProjectClickUpListID(name string) string {
	if c == nil {
		return ""
	}
	c.mu.RLock()
	defer c.mu.RUnlock()
	pc, ok := c.Projects[name]
	if !ok || pc.ClickUp == nil {
		return ""
	}
	return strings.TrimSpace(pc.ClickUp.ListID)
}

// ProjectClickUpCustomIdPrefix returns the configured custom task id prefix (uppercased).
func (c *Config) ProjectClickUpCustomIdPrefix(name string) string {
	if c == nil {
		return ""
	}
	c.mu.RLock()
	defer c.mu.RUnlock()
	pc, ok := c.Projects[name]
	if !ok || pc.ClickUp == nil {
		return ""
	}
	return strings.ToUpper(strings.TrimSpace(pc.ClickUp.CustomIdPrefix))
}

// ProjectClickUpCanResolve is true when ClickUp is enabled and an API key is available.
func (c *Config) ProjectClickUpCanResolve(name string) bool {
	return c.ProjectClickUpEnabled(name) && c.ProjectClickUpAPIKey(name) != ""
}

// ProjectClickUpPrefixParseEnabled is true when free-text PREFIX-N should bind as ClickUp.
// Disabled when prefix collides with Linear teamKey on the same project (Linear wins).
func (c *Config) ProjectClickUpPrefixParseEnabled(name string) bool {
	if !c.ProjectClickUpEnabled(name) {
		return false
	}
	prefix := c.ProjectClickUpCustomIdPrefix(name)
	if prefix == "" {
		return false
	}
	if c.ProjectLinearEnabled(name) {
		team := strings.ToUpper(strings.TrimSpace(c.ProjectLinearTeamKey(name)))
		if team != "" && team == prefix {
			return false
		}
	}
	return true
}

// SetProjectClickUp updates ClickUp settings for an existing project and persists.
// apiKey empty means leave the stored key unchanged; clearAPIKey true clears it.
func (c *Config) SetProjectClickUp(name string, enabled bool, workspaceID, listID, customIdPrefix, apiKey string, clearAPIKey bool) error {
	name = strings.TrimSpace(name)
	if name == "" {
		return fmt.Errorf("project name is required")
	}
	workspaceID = strings.TrimSpace(workspaceID)
	listID = strings.TrimSpace(listID)
	customIdPrefix = strings.ToUpper(strings.TrimSpace(customIdPrefix))
	apiKey = strings.TrimSpace(apiKey)

	c.mu.Lock()
	defer c.mu.Unlock()
	pc, ok := c.Projects[name]
	if !ok {
		return fmt.Errorf("project %q not found", name)
	}
	cu := pc.ClickUp
	if cu == nil {
		cu = &ProjectClickUpConfig{}
	} else {
		cp := *cu
		cu = &cp
	}
	cu.Enabled = enabled
	cu.WorkspaceID = workspaceID
	cu.ListID = listID
	cu.CustomIdPrefix = customIdPrefix
	if clearAPIKey {
		cu.APIKey = ""
	} else if apiKey != "" {
		cu.APIKey = apiKey
	}
	if !cu.Enabled && cu.APIKey == "" && cu.WorkspaceID == "" && cu.ListID == "" && cu.CustomIdPrefix == "" {
		pc.ClickUp = nil
	} else {
		pc.ClickUp = cu
	}
	c.Projects[name] = pc
	return c.saveLocked()
}

// figmaAccountLabelMax is the cap for the operator-typed account name.
// It is shown on the integrations card and in the agent prompt.
const figmaAccountLabelMax = 80

// cleanFigmaAccountLabel collapses whitespace. It does not enforce the
// length cap; callers that persist a label check figmaAccountLabelMax.
func cleanFigmaAccountLabel(s string) string {
	return strings.Join(strings.Fields(s), " ")
}

func figmaTokenFromEnv(project string) string {
	suf := ProjectEnvKeySuffix(project)
	if suf == "" {
		return ""
	}
	return strings.TrimSpace(os.Getenv("FIGMA_TOKEN_" + suf))
}

// ProjectFigmaEnabled reports whether Figma is opted in for the project.
func (c *Config) ProjectFigmaEnabled(name string) bool {
	if c == nil {
		return false
	}
	c.mu.RLock()
	defer c.mu.RUnlock()
	pc, ok := c.Projects[name]
	return ok && pc.Figma != nil && pc.Figma.Enabled
}

// ProjectFigmaAPIKey returns the effective token for the project:
// config value if set, else FIGMA_TOKEN_<PROJECT> env.
func (c *Config) ProjectFigmaAPIKey(name string) string {
	if c == nil {
		return ""
	}
	c.mu.RLock()
	var fromConfig string
	if pc, ok := c.Projects[name]; ok && pc.Figma != nil {
		fromConfig = strings.TrimSpace(pc.Figma.APIKey)
	}
	c.mu.RUnlock()
	if fromConfig != "" {
		return fromConfig
	}
	return figmaTokenFromEnv(name)
}

// ProjectFigmaAccountLabel returns the operator-typed account name, or empty.
func (c *Config) ProjectFigmaAccountLabel(name string) string {
	if c == nil {
		return ""
	}
	c.mu.RLock()
	defer c.mu.RUnlock()
	pc, ok := c.Projects[name]
	if !ok || pc.Figma == nil {
		return ""
	}
	return cleanFigmaAccountLabel(pc.Figma.AccountLabel)
}

// ProjectFigmaCanResolve is true when Figma is enabled and a token is available.
func (c *Config) ProjectFigmaCanResolve(name string) bool {
	return c.ProjectFigmaEnabled(name) && c.ProjectFigmaAPIKey(name) != ""
}

// SetProjectFigma updates Figma settings for an existing project and persists.
// apiKey empty means leave the stored token unchanged; clearAPIKey true clears it.
func (c *Config) SetProjectFigma(name string, enabled bool, accountLabel, apiKey string, clearAPIKey bool) error {
	name = strings.TrimSpace(name)
	if name == "" {
		return fmt.Errorf("project name is required")
	}
	accountLabel = cleanFigmaAccountLabel(accountLabel)
	if utf8.RuneCountInString(accountLabel) > figmaAccountLabelMax {
		return fmt.Errorf("figma account label is too long")
	}
	if strings.Contains(strings.ToLower(accountLabel), "figd_") {
		return fmt.Errorf("figma account label must not contain a token")
	}
	apiKey = strings.TrimSpace(apiKey)

	c.mu.Lock()
	defer c.mu.Unlock()
	pc, ok := c.Projects[name]
	if !ok {
		return fmt.Errorf("project %q not found", name)
	}
	fg := pc.Figma
	if fg == nil {
		fg = &ProjectFigmaConfig{}
	} else {
		cp := *fg
		fg = &cp
	}
	fg.Enabled = enabled
	fg.AccountLabel = accountLabel
	if clearAPIKey {
		fg.APIKey = ""
	} else if apiKey != "" {
		fg.APIKey = apiKey
	}
	if fg.APIKey != "" && fg.APIKey == fg.AccountLabel {
		return fmt.Errorf("figma account label must not be the token")
	}
	if !fg.Enabled && fg.APIKey == "" && fg.AccountLabel == "" {
		pc.Figma = nil
	} else {
		pc.Figma = fg
	}
	c.Projects[name] = pc
	return c.saveLocked()
}

// AnyProjectClickUpEnabled reports whether any project has ClickUp opted in.
func (c *Config) AnyProjectClickUpEnabled() bool {
	if c == nil {
		return false
	}
	c.mu.RLock()
	defer c.mu.RUnlock()
	for _, pc := range c.Projects {
		if pc.ClickUp != nil && pc.ClickUp.Enabled {
			return true
		}
	}
	return false
}
