package deploy

import (
	"bytes"
	"slices"
	"strings"
	"testing"
)

func envMap(t *testing.T, env []string) map[string]string {
	t.Helper()
	out := map[string]string{}
	for _, kv := range env {
		k, v, ok := strings.Cut(kv, "=")
		if !ok {
			t.Fatalf("malformed env entry %q", kv)
		}
		out[k] = v
	}
	return out
}

// TestEnvAllowlistDropsHostCredentials is the whole reason BuildEnv is an
// allowlist: the operator chose per-environment credentials over inheriting the
// host, so a step must not see the box's cloud keys just because nothing named
// them.
func TestEnvAllowlistDropsHostCredentials(t *testing.T) {
	for _, name := range []string{
		"AWS_SECRET_ACCESS_KEY", "GOOGLE_APPLICATION_CREDENTIALS", "KUBECONFIG",
		"GH_TOKEN", "ANTHROPIC_API_KEY", "DISCORD_BOT_TOKEN", "NPM_TOKEN",
		"GROK_WORK_CONFIG", "SOME_RANDOM_THING",
	} {
		t.Setenv(name, "leaked-"+name)
	}
	t.Setenv("PATH", "/usr/bin:/bin")
	t.Setenv("HOME", "/home/test")

	env := BuildEnv(RunVars{Project: "p", Service: "s", Env: "prod"}, nil)
	got := envMap(t, env)

	for _, name := range []string{
		"AWS_SECRET_ACCESS_KEY", "GOOGLE_APPLICATION_CREDENTIALS", "KUBECONFIG",
		"GH_TOKEN", "ANTHROPIC_API_KEY", "DISCORD_BOT_TOKEN", "NPM_TOKEN",
		"GROK_WORK_CONFIG", "SOME_RANDOM_THING",
	} {
		if v, ok := got[name]; ok {
			t.Errorf("host credential %s leaked into the step env as %q", name, v)
		}
	}
	// Without these nothing resolves and the CLIs cannot find their configs.
	if got["PATH"] != "/usr/bin:/bin" {
		t.Errorf("PATH = %q, want it inherited", got["PATH"])
	}
	if got["HOME"] != "/home/test" {
		t.Errorf("HOME = %q, want it inherited", got["HOME"])
	}
	if got["TERM"] != "dumb" {
		t.Errorf("TERM = %q, want dumb so tools do not emit escape codes", got["TERM"])
	}
}

func TestBuildEnvInjectsRunVars(t *testing.T) {
	got := envMap(t, BuildEnv(RunVars{
		Project: "shop", Service: "api", Env: "prod",
		Ref: "main", SHA: "abcdef1234567890", RunID: "d_1", Step: "rollout", Actor: "Alice",
	}, nil))
	want := map[string]string{
		"GW_PROJECT": "shop", "GW_SERVICE": "api", "GW_ENV": "prod",
		"GW_REF": "main", "GW_SHA": "abcdef1234567890", "GW_SHORT_SHA": "abcdef1",
		"GW_RUN_ID": "d_1", "GW_STEP": "rollout", "GW_ACTOR": "Alice",
	}
	for k, v := range want {
		if got[k] != v {
			t.Errorf("%s = %q, want %q", k, got[k], v)
		}
	}
}

// TestBuildEnvPerEnvironmentWins pins the precedence: an environment may point
// KUBECONFIG or HOME somewhere specific, and the operator who configured it is
// more authoritative than the host default.
func TestBuildEnvPerEnvironmentWins(t *testing.T) {
	t.Setenv("HOME", "/home/host")
	got := envMap(t, BuildEnv(RunVars{Env: "prod"}, map[string]string{
		"HOME":       "/srv/deploy-home",
		"KUBECONFIG": "/etc/grokwork/prod.conf",
	}))
	if got["HOME"] != "/srv/deploy-home" {
		t.Errorf("HOME = %q, want the environment override to win", got["HOME"])
	}
	if got["KUBECONFIG"] != "/etc/grokwork/prod.conf" {
		t.Errorf("KUBECONFIG = %q", got["KUBECONFIG"])
	}
}

func TestBuildEnvExtraPath(t *testing.T) {
	t.Setenv("PATH", "/usr/bin:/bin")
	vars := RunVars{ExtraPath: []string{"/sdk/bin", "/opt/x"}}
	// After the host's, so that nothing there can stand in for git or sh.
	if got := envMap(t, BuildEnv(vars, nil))["PATH"]; got != "/usr/bin:/bin:/sdk/bin:/opt/x" {
		t.Errorf("PATH = %q", got)
	}
	if got := envMap(t, BuildEnv(vars, map[string]string{"PATH": "/own"}))["PATH"]; got != "/own" {
		t.Errorf("an environment's own PATH = %q", got)
	}
}

func TestBuildEnvIsSorted(t *testing.T) {
	env := BuildEnv(RunVars{Env: "dev"}, map[string]string{"Z": "1", "A": "2"})
	if !slices.IsSorted(env) {
		t.Fatalf("env is not sorted, so a run's environment is not reproducible: %v", env)
	}
}

func TestEnvNames(t *testing.T) {
	got := EnvNames([]string{"B=2", "A=1", "C=has=equals"})
	if strings.Join(got, ",") != "A,B,C" {
		t.Fatalf("EnvNames = %v", got)
	}
}

func TestCapWriterKeepsHeadAndTailOnOverflow(t *testing.T) {
	var buf bytes.Buffer
	c := newCapWriter(&buf, 10, 10)
	head := strings.Repeat("H", 10)
	middle := strings.Repeat("M", 50)
	tail := strings.Repeat("T", 10)
	if _, err := c.Write([]byte(head + middle + tail)); err != nil {
		t.Fatal(err)
	}
	if err := c.Close(); err != nil {
		t.Fatal(err)
	}
	got := buf.String()
	if !strings.HasPrefix(got, head) {
		t.Fatalf("head lost: %q", got)
	}
	if !strings.HasSuffix(got, tail) {
		t.Fatalf("tail lost — the bytes that explain a failure: %q", got)
	}
	if !strings.Contains(got, "bytes elided") {
		t.Fatalf("no elision marker: %q", got)
	}
	if !c.Truncated() {
		t.Fatal("Truncated() false after overflow")
	}
}

func TestCapWriterPassesThroughUnderCap(t *testing.T) {
	var buf bytes.Buffer
	c := newCapWriter(&buf, 100, 100)
	_, _ = c.Write([]byte("short output"))
	_ = c.Close()
	if buf.String() != "short output" {
		t.Fatalf("got %q", buf.String())
	}
	if c.Truncated() {
		t.Fatal("Truncated() true without overflow")
	}
	if c.Written() != int64(len("short output")) {
		t.Fatalf("Written = %d", c.Written())
	}
}
