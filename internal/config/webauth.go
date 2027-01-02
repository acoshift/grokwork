package config

import (
	"fmt"
	"os"
	"slices"
	"strings"
)

// WebRole is the private web UI authorization level for a Discord user.
type WebRole string

const (
	WebRoleNone   WebRole = ""
	WebRoleViewer WebRole = "viewer"
	WebRoleMember WebRole = "member"
	WebRoleAdmin  WebRole = "admin"
)

// WebAuthFeatures are request-time feature gates for write routes.
// Fail-closed when webAuth is disabled (open LAN cannot enable writes).
type WebAuthFeatures struct {
	GitHubWrites  bool `json:"githubWrites,omitempty"`
	Merge         bool `json:"merge,omitempty"`
	StartSessions bool `json:"startSessions,omitempty"`
	PRReviews     bool `json:"prReviews,omitempty"` // team PR review (local SOT + optional GH comment)
	Deploy        bool `json:"deploy,omitempty"`    // trigger deploys from the web UI
	Storage       bool `json:"storage,omitempty"`   // upload/delete on the project Files page
	// ProjectAgent is the per-user chat with a project's agent. Its tools are
	// still gated by the flags above.
	ProjectAgent bool `json:"projectAgent,omitempty"`
}

// WebAuthConfig is login for the web UI. It is on by default (see Load). When it is
// off, everyone who can open the address is an admin, and the write features are off.
type WebAuthConfig struct {
	// Enabled is always written, or a saved "off" would read as on again.
	Enabled       bool   `json:"enabled"`
	SessionSecret string `json:"sessionSecret,omitempty"`
	// AdminDiscordIDs / MemberDiscordIDs / ViewerDiscordIDs are namespaced actor
	// ids: a bare snowflake still means Discord, and "oidc:alice" works too. The
	// JSON keys keep their historical names so no config has to be rewritten —
	// matching goes through containsID/SameActor, never a raw string compare.
	AdminDiscordIDs  []string        `json:"adminDiscordIds,omitempty"`
	MemberDiscordIDs []string        `json:"memberDiscordIds,omitempty"`
	ViewerDiscordIDs []string        `json:"viewerDiscordIds,omitempty"`
	Features         WebAuthFeatures `json:"features,omitempty"`
	// Providers holds the login providers beside Discord (whose credentials keep
	// their historical top-level keys). Pointer + omitempty so a Discord-only
	// config round-trips unchanged through the web config UI's save.
	Providers *WebAuthProviders `json:"providers,omitempty"`
}

// WebAuthEnabled reports whether people have to log in to the web UI.
func (c *Config) WebAuthEnabled() bool {
	if c == nil {
		return false
	}
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.WebAuth != nil && c.WebAuth.Enabled
}

// DiscordClientSecretValue returns the OAuth client secret (config or env).
func (c *Config) DiscordClientSecretValue() string {
	if c == nil {
		return ""
	}
	c.mu.RLock()
	secret := strings.TrimSpace(c.DiscordClientSecret)
	c.mu.RUnlock()
	if secret != "" {
		return secret
	}
	// Plain Discord name first, then product env.
	return firstEnv(
		"DISCORD_CLIENT_SECRET",
		"GROK_WORK_DISCORD_CLIENT_SECRET",
	)
}

// WebPublicBaseURLValue returns the public base URL for OAuth redirect_uri construction.
func (c *Config) WebPublicBaseURLValue() string {
	if c == nil {
		return ""
	}
	c.mu.RLock()
	base := strings.TrimSpace(c.WebPublicBaseURL)
	c.mu.RUnlock()
	if base != "" {
		return strings.TrimRight(base, "/")
	}
	if v := EnvWork("PUBLIC_BASE_URL"); v != "" {
		return strings.TrimRight(v, "/")
	}
	return ""
}

// SessionSecretValue returns the web session HMAC/store secret (config or env).
func (c *Config) SessionSecretValue() string {
	if c == nil {
		return ""
	}
	c.mu.RLock()
	var secret string
	if c.WebAuth != nil {
		secret = strings.TrimSpace(c.WebAuth.SessionSecret)
	}
	c.mu.RUnlock()
	if secret != "" {
		return secret
	}
	return EnvWork("SESSION_SECRET")
}

// WebAuthAdminIDs returns a copy of admin Discord user IDs (after bootstrap merge).
func (c *Config) WebAuthAdminIDs() []string {
	if c == nil {
		return nil
	}
	c.mu.RLock()
	defer c.mu.RUnlock()
	if c.WebAuth == nil {
		return nil
	}
	return slices.Clone(c.WebAuth.AdminDiscordIDs)
}

// FeatureGitHubWrites / FeatureMerge / FeatureStartSessions / FeaturePRReviews
// are request-time gates. Always false when webAuth is disabled (fail-closed for open LAN).
func (c *Config) FeatureGitHubWrites() bool {
	return c.featureFlag(func(f WebAuthFeatures) bool { return f.GitHubWrites })
}
func (c *Config) FeatureMerge() bool {
	return c.featureFlag(func(f WebAuthFeatures) bool { return f.Merge })
}
func (c *Config) FeatureStartSessions() bool {
	return c.featureFlag(func(f WebAuthFeatures) bool { return f.StartSessions })
}
func (c *Config) FeaturePRReviews() bool {
	return c.featureFlag(func(f WebAuthFeatures) bool { return f.PRReviews })
}

// FeatureDeploy gates triggering deploys from the web UI. Like every other write
// feature it is false whenever webAuth is disabled, so enabling deploys requires
// enabling web auth — deliberate: a production deploy needs an identity for the
// audit trail and for the per-environment capability check.
func (c *Config) FeatureDeploy() bool {
	return c.featureFlag(func(f WebAuthFeatures) bool { return f.Deploy })
}

// FeatureStorage gates upload/delete on the project Files page. Read/list/
// download stay open to project members; writes need an identity for the audit
// trail, so the flag is false whenever webAuth is disabled.
func (c *Config) FeatureStorage() bool {
	return c.featureFlag(func(f WebAuthFeatures) bool { return f.Storage })
}

// FeatureProjectAgent gates the chat with a project's agent. The agent acts as
// the person talking to it, so the flag is false whenever webAuth is disabled.
func (c *Config) FeatureProjectAgent() bool {
	return c.featureFlag(func(f WebAuthFeatures) bool { return f.ProjectAgent })
}

func (c *Config) featureFlag(fn func(WebAuthFeatures) bool) bool {
	if c == nil || !c.WebAuthEnabled() {
		return false
	}
	c.mu.RLock()
	defer c.mu.RUnlock()
	if c.WebAuth == nil {
		return false
	}
	return fn(c.WebAuth.Features)
}

// WebMergeMethodValue returns squash|merge|rebase (default squash).
func (c *Config) WebMergeMethodValue() string {
	if c == nil {
		return "squash"
	}
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.webMergeMethodLocked()
}

func (c *Config) webMergeMethodLocked() string {
	switch strings.ToLower(strings.TrimSpace(c.WebMergeMethod)) {
	case "merge", "rebase", "squash":
		return strings.ToLower(strings.TrimSpace(c.WebMergeMethod))
	default:
		return "squash"
	}
}

// AnyWriteFeatureEnabled reports githubWrites|merge|startSessions|prReviews when auth is on.
func (c *Config) AnyWriteFeatureEnabled() bool {
	return c.FeatureGitHubWrites() || c.FeatureMerge() || c.FeatureStartSessions() || c.FeaturePRReviews()
}

// RoleResolveInput is the pure input for ResolveWebRole (unit-testable).
type RoleResolveInput struct {
	AdminIDs       []string
	MemberIDs      []string
	ViewerIDs      []string
	ProjectUserIDs []string // union of projects.*.allowedUserIds → member
	ProjectUserSet map[string]struct{}
}

// ResolveWebRole maps a Discord user id to a web role.
// Order: admin list → member list → viewer list → any project user allowlist → deny.
// Returns (role, ok). ok=false means login must be denied.
func ResolveWebRole(discordUserID string, in RoleResolveInput) (WebRole, bool) {
	id := strings.TrimSpace(discordUserID)
	if id == "" {
		return WebRoleNone, false
	}
	if containsID(in.AdminIDs, id) {
		return WebRoleAdmin, true
	}
	if containsID(in.MemberIDs, id) {
		return WebRoleMember, true
	}
	if containsID(in.ViewerIDs, id) {
		return WebRoleViewer, true
	}
	if in.ProjectUserSet != nil {
		// Normalized probe: the three lists above go through containsID, so this
		// raw map lookup would otherwise be the one place where "discord:123" and
		// "123" stop matching.
		if _, ok := in.ProjectUserSet[id]; ok {
			return WebRoleMember, true
		}
		if _, ok := in.ProjectUserSet[NormalizeActorID(id)]; ok {
			return WebRoleMember, true
		}
	} else if containsID(in.ProjectUserIDs, id) {
		return WebRoleMember, true
	}
	return WebRoleNone, false
}

// ResolveWebRoleForConfig uses live webAuth lists + project membership.
func (c *Config) ResolveWebRoleForConfig(discordUserID string) (WebRole, bool) {
	if c == nil {
		return WebRoleNone, false
	}
	c.mu.RLock()
	defer c.mu.RUnlock()
	in := RoleResolveInput{}
	if c.WebAuth != nil {
		in.AdminIDs = c.WebAuth.AdminDiscordIDs
		in.MemberIDs = c.WebAuth.MemberDiscordIDs
		in.ViewerIDs = c.WebAuth.ViewerDiscordIDs
	}
	set := map[string]struct{}{}
	for _, pc := range c.Projects {
		// Teams are a membership grant like allowedUserIds, so they have to seed
		// this set too: a team-only member would otherwise be unable to log in at
		// all, no matter what the project pages later allow them to see.
		for _, id := range projectActorIDsLocked(pc) {
			set[id] = struct{}{}
		}
	}
	in.ProjectUserSet = set
	return ResolveWebRole(discordUserID, in)
}

// RoleAtLeast reports whether have is at least want (admin > member > viewer).
func RoleAtLeast(have, want WebRole) bool {
	return roleRank(have) >= roleRank(want)
}

func roleRank(r WebRole) int {
	switch r {
	case WebRoleAdmin:
		return 3
	case WebRoleMember:
		return 2
	case WebRoleViewer:
		return 1
	default:
		return 0
	}
}

// ValidateWebAuth checks OAuth prerequisites when web auth is enabled.
// Call after bootstrap admin merge. Nil/disabled is always ok.
func (c *Config) ValidateWebAuth() error {
	if c == nil || !c.WebAuthEnabled() {
		return nil
	}
	var missing []string
	// sessionSecret is optional: sessions are opaque server-side IDs, not signed cookies.
	// At least one login provider must be fully configured — which one is up to
	// the deployment, so a Google-only install needs no Discord OAuth app.
	missing = append(missing, c.missingProviderFields()...)
	if c.WebPublicBaseURLValue() == "" {
		missing = append(missing, "webPublicBaseURL (or GROK_WORK_PUBLIC_BASE_URL): the address that people open")
	}
	admins := c.WebAuthAdminIDs()
	if len(admins) == 0 {
		missing = append(missing, "webAuth.adminDiscordIds (or GROK_WORK_BOOTSTRAP_ADMIN_DISCORD_ID): the id of the first admin, such as github:583231")
	}
	if len(missing) > 0 {
		return fmt.Errorf("login is on, which is the default, and config.json does not have what it needs:\n"+
			"  - %s\n"+
			"docs/login.md explains how to set them.\n"+
			`To start without a login, set "webAuth": {"enabled": false}. Everyone who can open the address is then an admin.`,
			strings.Join(missing, "\n  - "))
	}
	return nil
}

// EffectiveClientID returns configured client id or decodes from bot token (best effort).
func (c *Config) EffectiveClientID() string {
	if c == nil {
		return ""
	}
	c.mu.RLock()
	explicit := strings.TrimSpace(c.DiscordClientID)
	token := c.DiscordToken
	c.mu.RUnlock()
	if explicit != "" {
		return explicit
	}
	id, err := ClientIDFromToken(token)
	if err != nil {
		return ""
	}
	return id
}

// applyWebAuthBootstrap merges bootstrap env into admin list and env secrets when needed.
// Must be called under no lock or with ownership of c during Load.
func (c *Config) applyWebAuthBootstrap() {
	if c.WebAuth == nil {
		c.WebAuth = &WebAuthConfig{}
	}
	// Bootstrap admin when list empty.
	if len(c.WebAuth.AdminDiscordIDs) == 0 {
		if v := EnvWork("BOOTSTRAP_ADMIN_DISCORD_ID"); v != "" {
			c.WebAuth.AdminDiscordIDs = []string{v}
			fmt.Fprintf(os.Stderr, "[info] webAuth: bootstrapped admin Discord id from GROK_WORK_BOOTSTRAP_ADMIN_DISCORD_ID\n")
		}
	}
	// Normalize ID slices (trim empties).
	c.WebAuth.AdminDiscordIDs = cleanIDList(c.WebAuth.AdminDiscordIDs)
	c.WebAuth.MemberDiscordIDs = cleanIDList(c.WebAuth.MemberDiscordIDs)
	c.WebAuth.ViewerDiscordIDs = cleanIDList(c.WebAuth.ViewerDiscordIDs)
	if c.WebAuth.Enabled {
		c.warnHalfConfiguredProviders()
	}
}

func cleanIDList(ids []string) []string {
	if len(ids) == 0 {
		return ids
	}
	out := make([]string, 0, len(ids))
	seen := map[string]struct{}{}
	for _, id := range ids {
		id = strings.TrimSpace(id)
		if id == "" {
			continue
		}
		if _, ok := seen[id]; ok {
			continue
		}
		seen[id] = struct{}{}
		out = append(out, id)
	}
	return out
}

// containsID reports whether want is in ids, comparing actor ids by their
// normalized form so an allowlist written as "discord:123" matches a runtime id
// of "123" (and vice versa). Every caller here compares actor ids.
func containsID(ids []string, want string) bool {
	want = strings.TrimSpace(want)
	if want == "" {
		return false
	}
	for _, id := range ids {
		if SameActor(id, want) {
			return true
		}
	}
	return false
}

func cloneWebAuth(w *WebAuthConfig) *WebAuthConfig {
	if w == nil {
		return nil
	}
	out := *w
	out.AdminDiscordIDs = slices.Clone(w.AdminDiscordIDs)
	out.MemberDiscordIDs = slices.Clone(w.MemberDiscordIDs)
	out.ViewerDiscordIDs = slices.Clone(w.ViewerDiscordIDs)
	out.Features = w.Features
	// Deep-copy, and never drop: saveLocked marshals webAuth through this clone,
	// so a field missing here is silently deleted from config.json the next time
	// anyone saves from the web config UI — locking out every provider user with
	// no error anywhere.
	out.Providers = cloneWebAuthProviders(w.Providers)
	return &out
}
