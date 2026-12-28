package grokrun

import (
	"strings"
)

// DefaultEnvDenylistPrefixes are always stripped from agent children (Layer A / K26)
// except credentials a ChildEnvPolicy explicitly re-admits.
var DefaultEnvDenylistPrefixes = []string{
	"AWS_", "AZURE_", "GOOGLE_", "GCP_", "OPENAI_", "ANTHROPIC_", "XAI_",
	"GEMINI_", "AGY_",
	"DISCORD_", "GROK_WORK_", "CLICKUP_", "LINEAR_",
	"NPM_TOKEN", "NODE_AUTH_TOKEN", "DOCKER_AUTH", "KUBECONFIG",
}

// ChildEnvPolicy decides which host credentials survive into an agent child.
// Everything is denied by default; each field re-admits one namespace.
type ChildEnvPolicy struct {
	// IncludeGHToken keeps GH_TOKEN / GITHUB_TOKEN so the agent can push and open PRs.
	IncludeGHToken bool
	// ClaudeToken signs the claude CLI in to a project's own account, in place of
	// the host's stored login. The host's own ANTHROPIC_* never pass.
	ClaudeToken string
	// IncludeAntigravityAuth keeps what the agy CLI needs when its sign-in is set up
	// in the environment instead of in its own login. No other CLI may get it.
	IncludeAntigravityAuth bool
	// IncludeAgentToken keeps GROKWORK_AGENT_TOKEN for the in-session MCP bridge.
	// The name is intentionally not under GROK_WORK_* (that prefix is denylisted).
	IncludeAgentToken bool
	// ExtraDenylist is additional configured name prefixes to strip.
	ExtraDenylist []string
}

// AgentTokenEnv is the child env var name for the session-bound agent API token.
const AgentTokenEnv = "GROKWORK_AGENT_TOKEN"

// claudeTokenEnv is what the claude CLI reads a `claude setup-token` token from.
// It comes before the login stored on the host, and the CLI hides it from the
// commands it runs.
const claudeTokenEnv = "CLAUDE_CODE_OAUTH_TOKEN"

// AgentSockEnv is the Unix socket path for the in-session MCP bridge.
const AgentSockEnv = "GROKWORK_AGENT_SOCK"

// FilterChildEnv builds a child environment from base (usually os.Environ())
// under pol. Returns the env slice and dropped variable names (for logging;
// never values).
func FilterChildEnv(base []string, pol ChildEnvPolicy) (env []string, dropped []string) {
	prefixes := make([]string, 0, len(DefaultEnvDenylistPrefixes)+len(pol.ExtraDenylist))
	prefixes = append(prefixes, DefaultEnvDenylistPrefixes...)
	prefixes = append(prefixes, pol.ExtraDenylist...)
	keepAntigravity := map[string]bool{}
	if pol.IncludeAntigravityAuth {
		keepAntigravity = antigravityAuthNames(base)
	}

	for _, kv := range base {
		name, _, ok := strings.Cut(kv, "=")
		if !ok || name == "" {
			continue
		}
		if isGitHubTokenName(name) {
			if pol.IncludeGHToken {
				env = append(env, kv)
			} else {
				dropped = append(dropped, name)
			}
			continue
		}
		if isClaudeCredentialName(name) {
			dropped = append(dropped, name)
			continue
		}
		if pol.ClaudeToken != "" && isClaudeProviderName(name) {
			dropped = append(dropped, name)
			continue
		}
		if name == AgentTokenEnv {
			if pol.IncludeAgentToken {
				env = append(env, kv)
			} else {
				dropped = append(dropped, name)
			}
			continue
		}
		if isHostSecretName(name) {
			dropped = append(dropped, name)
			continue
		}
		if keepAntigravity[name] && !matchesDenylist(name, pol.ExtraDenylist) {
			env = append(env, kv)
			continue
		}
		if matchesDenylist(name, prefixes) {
			dropped = append(dropped, name)
			continue
		}
		env = append(env, kv)
	}
	if pol.ClaudeToken != "" {
		env = append(env, claudeTokenEnv+"="+pol.ClaudeToken)
	}
	return env, dropped
}

// antigravityFileTokenEnv makes agy read its sign-in from the file it writes when
// somebody signs in over SSH. Without it agy on macOS looks only in an unlocked
// Keychain, and says that nobody is signed in.
const antigravityFileTokenEnv = "AGY_CLI_FORCE_FILE_TOKEN_STORAGE"

// antigravityAuthNames are the variables in base that sign agy in. An API key counts
// only when agy's own settings choose it. The Google Cloud ones also belong to other
// parts of the host, so they pass only when the operator turned on that sign-in.
func antigravityAuthNames(base []string) map[string]bool {
	names := map[string]bool{"GEMINI_API_KEY": true, "GOOGLE_GEMINI_BASE_URL": true, "AGY_ADC_AUTH": true, antigravityFileTokenEnv: true}
	for _, kv := range base {
		if v, ok := strings.CutPrefix(kv, "AGY_ADC_AUTH="); ok && (v == "1" || strings.EqualFold(v, "true")) {
			for _, name := range []string{
				"GOOGLE_APPLICATION_CREDENTIALS", "GOOGLE_CLOUD_PROJECT",
				"GOOGLE_CLOUD_LOCATION", "GOOGLE_CLOUD_QUOTA_PROJECT",
			} {
				names[name] = true
			}
		}
	}
	return names
}

// setDefaultEnv adds name to env unless the operator set it.
func setDefaultEnv(env []string, name, value string) []string {
	for _, kv := range env {
		if n, _, ok := strings.Cut(kv, "="); ok && n == name {
			return env
		}
	}
	return append(env, name+"="+value)
}

// isClaudeCredentialName reports whether name carries Anthropic credentials.
//
// CLAUDE_CODE_OAUTH_TOKEN is matched by name rather than by a CLAUDE_ prefix on
// purpose: the rest of that namespace is behavior config (CLAUDE_CONFIG_DIR,
// CLAUDE_CODE_USE_BEDROCK, …), and stripping those would change how the CLI runs
// instead of protecting anything. Add new credential names here.
func isClaudeCredentialName(name string) bool {
	return strings.HasPrefix(name, "ANTHROPIC_") || name == claudeTokenEnv
}

// isClaudeProviderName reports whether name sends claude to a cloud provider,
// which the CLI puts before any token.
func isClaudeProviderName(name string) bool {
	switch name {
	case "CLAUDE_CODE_USE_BEDROCK", "CLAUDE_CODE_USE_VERTEX", "CLAUDE_CODE_USE_FOUNDRY":
		return true
	default:
		return false
	}
}

// isHostSecretName reports whether name carries a grokwork host credential that
// no agent child may ever see. These are matched by exact name rather than by a
// prefix because their namespaces are shared with variables that must pass
// through: a "GITHUB_" denylist prefix would swallow GH_TOKEN/GITHUB_TOKEN,
// which IncludeGHToken deliberately re-admits so the agent can push and open PRs.
//
// INVARIANT: every env fallback a webAuth login provider reads must be listed
// here. config.OAuthProviderCreds resolves each provider's secret from config
// first and then from the environment (see internal/config/webauth_providers.go);
// a name that appears there and not here is handed verbatim to every coding
// agent, whose output is streamed into Discord and persisted to data/history/.
// GOOGLE_CLIENT_SECRET and GROK_WORK_* are already covered by the GOOGLE_ and
// GROK_WORK_ denylist prefixes; TestFilterChildEnvDropsWebAuthProviderSecrets
// pins the whole set so the two lists cannot drift apart again.
func isHostSecretName(name string) bool {
	switch name {
	case "DISCORD_BOT_TOKEN", "DISCORD_TOKEN", "DISCORD_CLIENT_SECRET", "GITHUB_CLIENT_SECRET":
		return true
	default:
		return false
	}
}

func isGitHubTokenName(name string) bool {
	switch name {
	case "GH_TOKEN", "GITHUB_TOKEN", "GH_ENTERPRISE_TOKEN", "GITHUB_ENTERPRISE_TOKEN":
		return true
	default:
		return false
	}
}

func matchesDenylist(name string, prefixes []string) bool {
	for _, p := range prefixes {
		p = strings.TrimSpace(p)
		if p == "" {
			continue
		}
		if name == p {
			return true
		}
		if strings.HasSuffix(p, "_") && strings.HasPrefix(name, p) {
			return true
		}
	}
	return false
}
