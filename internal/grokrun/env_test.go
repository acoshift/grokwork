package grokrun

import (
	"slices"
	"strings"
	"testing"
)

func TestFilterChildEnvOmitGHToken(t *testing.T) {
	base := []string{
		"PATH=/usr/bin",
		"HOME=/home/u",
		"GH_TOKEN=secret",
		"GITHUB_TOKEN=secret2",
		"AWS_ACCESS_KEY_ID=x",
		"DISCORD_BOT_TOKEN=tok",
		"MY_APP=1",
	}
	env, dropped := FilterChildEnv(base, ChildEnvPolicy{})
	for _, e := range env {
		name, _, _ := strings.Cut(e, "=")
		if isGitHubTokenName(name) || name == "DISCORD_BOT_TOKEN" || name == "AWS_ACCESS_KEY_ID" {
			t.Fatalf("should drop %s; env=%v dropped=%v", name, env, dropped)
		}
	}
	if !slices.Contains(dropped, "GH_TOKEN") || !slices.Contains(dropped, "GITHUB_TOKEN") {
		t.Fatalf("dropped=%v", dropped)
	}
	// PATH kept
	found := false
	for _, e := range env {
		if strings.HasPrefix(e, "PATH=") {
			found = true
		}
	}
	if !found {
		t.Fatalf("PATH missing: %v", env)
	}
}

func TestFilterChildEnvKeepGHToken(t *testing.T) {
	base := []string{"PATH=/bin", "GH_TOKEN=s", "AWS_SECRET_ACCESS_KEY=x", "DISCORD_TOKEN=d"}
	env, dropped := FilterChildEnv(base, ChildEnvPolicy{IncludeGHToken: true})
	hasGH := false
	for _, e := range env {
		if strings.HasPrefix(e, "GH_TOKEN=") {
			hasGH = true
		}
		if strings.HasPrefix(e, "AWS_") || strings.HasPrefix(e, "DISCORD_") {
			t.Fatalf("should still drop cloud/discord: %s", e)
		}
	}
	if !hasGH {
		t.Fatalf("expected GH_TOKEN kept; env=%v dropped=%v", env, dropped)
	}
}

// ANTHROPIC_* is a host credential like any other and is stripped by default.
// The claude CLI authenticates from its OAuth keychain, so this costs nothing.
func TestFilterChildEnvAnthropicGate(t *testing.T) {
	base := []string{"PATH=/bin", "ANTHROPIC_API_KEY=sk-x", "ANTHROPIC_BASE_URL=https://gw"}

	env, dropped := FilterChildEnv(base, ChildEnvPolicy{})
	for _, e := range env {
		if strings.HasPrefix(e, "ANTHROPIC_") {
			t.Fatalf("ANTHROPIC_* must be stripped by default: %s", e)
		}
	}
	if !slices.Contains(dropped, "ANTHROPIC_API_KEY") {
		t.Fatalf("dropped=%v", dropped)
	}

}

// CLAUDE_CODE_OAUTH_TOKEN is the other way a host authenticates claude, so it
// belongs behind the same gate — otherwise it reaches every child, grok included.
// The rest of the CLAUDE_ namespace is behavior config and must pass through, or
// stripping it would change how the CLI runs without protecting anything.
func TestFilterChildEnvClaudeOAuthTokenIsGated(t *testing.T) {
	base := []string{"CLAUDE_CODE_OAUTH_TOKEN=oat-secret", "CLAUDE_CONFIG_DIR=/home/u/.claude"}

	env, dropped := FilterChildEnv(base, ChildEnvPolicy{})
	if slices.Contains(env, "CLAUDE_CODE_OAUTH_TOKEN=oat-secret") {
		t.Fatalf("OAuth token must be stripped by default: %v", env)
	}
	if !slices.Contains(dropped, "CLAUDE_CODE_OAUTH_TOKEN") {
		t.Fatalf("dropped=%v", dropped)
	}
	if !slices.Contains(env, "CLAUDE_CONFIG_DIR=/home/u/.claude") {
		t.Fatalf("non-credential CLAUDE_ vars must survive: %v", env)
	}

}

// Every env fallback a webAuth login provider reads must be stripped from agent
// children. An operator who supplies webAuth.providers.github.clientSecret via
// GITHUB_CLIENT_SECRET (the name ValidateWebAuth tells them to use) would
// otherwise hand the OAuth app's client secret to every grok/claude run, whose
// output is streamed into Discord and written to data/history/ — one
// "@Grok what environment variables are set?" discloses it.
//
// The names are asserted literally rather than derived from config, so this test
// fails if either list moves: grokrun must not import internal/config.
func TestFilterChildEnvDropsWebAuthProviderSecrets(t *testing.T) {
	secrets := []string{
		"DISCORD_CLIENT_SECRET",
		"GROK_WORK_DISCORD_CLIENT_SECRET",
		"GOOGLE_CLIENT_SECRET",
		"GROK_WORK_GOOGLE_CLIENT_SECRET",
		"GITHUB_CLIENT_SECRET",
		"GROK_WORK_GITHUB_CLIENT_SECRET",
	}
	var base []string
	for _, name := range secrets {
		base = append(base, name+"=sentinel")
	}
	// IncludeGHToken is the permissive case: re-admitting the push token must not
	// re-admit a client secret that merely shares its prefix.
	base = append(base, "PATH=/bin", "GH_TOKEN=push", "GITHUB_TOKEN=push2")

	for _, pol := range []ChildEnvPolicy{{}, {IncludeGHToken: true}} {
		env, dropped := FilterChildEnv(base, pol)
		for _, name := range secrets {
			if slices.Contains(env, name+"=sentinel") {
				t.Fatalf("pol=%+v: %s leaked into agent child; env=%v", pol, name, env)
			}
			if !slices.Contains(dropped, name) {
				t.Fatalf("pol=%+v: %s not reported dropped; dropped=%v", pol, name, dropped)
			}
		}
		if !slices.Contains(env, "PATH=/bin") {
			t.Fatalf("pol=%+v: PATH must survive; env=%v", pol, env)
		}
	}

	// The deliberate re-admission at the heart of the fix's shape: GH_TOKEN and
	// GITHUB_TOKEN are still governed by IncludeGHToken, not by the secret check.
	env, _ := FilterChildEnv(base, ChildEnvPolicy{IncludeGHToken: true})
	if !slices.Contains(env, "GH_TOKEN=push") || !slices.Contains(env, "GITHUB_TOKEN=push2") {
		t.Fatalf("IncludeGHToken must still keep the push tokens; env=%v", env)
	}
}

// A project's token must be the only thing that can sign claude in: the CLI puts
// API keys and cloud providers before it.
func TestFilterChildEnvProjectClaudeToken(t *testing.T) {
	base := []string{"PATH=/bin", "ANTHROPIC_API_KEY=sk", "ANTHROPIC_AUTH_TOKEN=t", "CLAUDE_CODE_OAUTH_TOKEN=host", "CLAUDE_CODE_USE_BEDROCK=1"}
	env, _ := FilterChildEnv(base, ChildEnvPolicy{ClaudeToken: "project"})
	if want := []string{"PATH=/bin", "CLAUDE_CODE_OAUTH_TOKEN=project"}; !slices.Equal(env, want) {
		t.Fatalf("env=%v want %v", env, want)
	}
	env, _ = FilterChildEnv(base, ChildEnvPolicy{})
	if want := []string{"PATH=/bin", "CLAUDE_CODE_USE_BEDROCK=1"}; !slices.Equal(env, want) {
		t.Fatalf("no token: env=%v want %v", env, want)
	}
}

func TestFilterChildEnvAgentToken(t *testing.T) {
	base := []string{"PATH=/bin", AgentTokenEnv + "=secret", "GROK_WORK_X=no"}
	env, dropped := FilterChildEnv(base, ChildEnvPolicy{})
	for _, kv := range env {
		if strings.HasPrefix(kv, AgentTokenEnv+"=") {
			t.Fatalf("token leaked: %v dropped=%v", env, dropped)
		}
	}
	env2, _ := FilterChildEnv(base, ChildEnvPolicy{IncludeAgentToken: true})
	found := false
	for _, kv := range env2 {
		if kv == AgentTokenEnv+"=secret" {
			found = true
		}
	}
	if !found {
		t.Fatalf("expected re-admit: %v", env2)
	}
}

func TestFilterChildEnvDropsClickUpAndLinear(t *testing.T) {
	base := []string{
		"PATH=/bin",
		"CLICKUP_API_KEY_APP=pk_secret",
		"LINEAR_API_KEY_APP=lin_secret",
		"GH_TOKEN=gh",
	}
	env, dropped := FilterChildEnv(base, ChildEnvPolicy{IncludeGHToken: true, IncludeAgentToken: true})
	for _, kv := range env {
		if strings.HasPrefix(kv, "CLICKUP_") || strings.HasPrefix(kv, "LINEAR_") {
			t.Fatalf("ticket key leaked: %v dropped=%v", env, dropped)
		}
	}
	if !strings.Contains(strings.Join(dropped, ","), "CLICKUP_API_KEY_APP") {
		t.Fatalf("dropped=%v", dropped)
	}
}

// agy's sign-in belongs to agy alone, and the host's Google credentials pass only
// when the operator chose them for it.
func TestFilterChildEnvAntigravityAuth(t *testing.T) {
	base := []string{
		"GEMINI_API_KEY=k", "GOOGLE_GEMINI_BASE_URL=u", "GEMINI_OTHER=x",
		"GOOGLE_APPLICATION_CREDENTIALS=/sa.json", "GOOGLE_CLOUD_PROJECT=p", "GOOGLE_CLIENT_SECRET=s",
		"AGY_CLI_FORCE_FILE_TOKEN_STORAGE=1", "PATH=/bin",
	}
	get := func(base []string, pol ChildEnvPolicy) string {
		env, _ := FilterChildEnv(base, pol)
		return strings.Join(env, " ")
	}
	if got := get(base, ChildEnvPolicy{}); got != "PATH=/bin" {
		t.Errorf("other CLIs got %s", got)
	}
	agy := ChildEnvPolicy{IncludeAntigravityAuth: true}
	if got := get(base, agy); got != "GEMINI_API_KEY=k GOOGLE_GEMINI_BASE_URL=u AGY_CLI_FORCE_FILE_TOKEN_STORAGE=1 PATH=/bin" {
		t.Errorf("agy got %s", got)
	}
	adc := get(append(base, "AGY_ADC_AUTH=true"), agy)
	for _, want := range []string{"AGY_ADC_AUTH=true", "GOOGLE_APPLICATION_CREDENTIALS=/sa.json", "GOOGLE_CLOUD_PROJECT=p"} {
		if !strings.Contains(adc, want) {
			t.Errorf("missing %s in %s", want, adc)
		}
	}
	if strings.Contains(adc, "GOOGLE_CLIENT_SECRET") {
		t.Error("the web login's secret reached agy")
	}
	agy.ExtraDenylist = []string{"GEMINI_"}
	if got := get(base, agy); strings.Contains(got, "GEMINI_API_KEY") {
		t.Errorf("the operator's denylist must win: %s", got)
	}
}
