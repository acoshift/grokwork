package deploy

import (
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// baseEnvNames are the host variables a step inherits, by name.
//
// This is an allowlist, not a denylist, and that is the whole point. The
// operator chose per-environment credentials over inheriting the host
// environment, so a step must not see the box's cloud credentials just because
// nobody thought to name them. grokrun.FilterChildEnv takes the opposite
// approach for agent children — a denylist — which still passes anything it has
// not heard of. Do not "unify" the two.
//
// Everything here is needed for a command to run at all: without PATH nothing
// resolves, and without HOME docker cannot find its own configuration. kubectl and
// gcloud get settings of their own for each run (see toolSettings).
var baseEnvNames = []string{
	"PATH",
	"HOME",
	"USER",
	"LOGNAME",
	"SHELL",
	"LANG",
	"LC_ALL",
	"TZ",
	"TMPDIR",
	// Deploys that push over ssh (git, rsync) need the agent socket.
	"SSH_AUTH_SOCK",
}

// RunVars are the identifying values injected into every step.
type RunVars struct {
	Project string
	Service string
	Env     string
	Ref     string
	SHA     string
	RunID   string
	Step    string
	// Actor is a display name. Never a Discord snowflake: step output can reach
	// a log an operator reads, and an internal id there is noise at best.
	Actor string
	// ToolDir is the run's own folder for the settings of command-line tools.
	ToolDir string
	// ExtraPath is folders searched for programs after those of the host's PATH, so
	// that they add programs and replace none.
	ExtraPath []string
}

// toolSettings points the tools that remember a target at the run's own folder.
//
// With the host's settings, two deploys share one current cluster:
// "gcloud container clusters get-credentials" in one of them, or an operator's own
// kubectl, moves it for the other between two steps, which then changes the wrong
// cluster. The folder starts empty, so a pipeline that selects no cluster, or does
// not sign in, fails instead of using what the host has selected or its login.
func (v RunVars) toolSettings() map[string]string {
	if v.ToolDir == "" {
		return nil
	}
	return map[string]string{
		"KUBECONFIG":      filepath.Join(v.ToolDir, "kubeconfig"),
		"CLOUDSDK_CONFIG": filepath.Join(v.ToolDir, "gcloud"),
	}
}

// injected returns the GW_* pairs for a step.
func (v RunVars) injected() map[string]string {
	short := v.SHA
	if len(short) > 7 {
		short = short[:7]
	}
	return map[string]string{
		"GW_PROJECT":   v.Project,
		"GW_SERVICE":   v.Service,
		"GW_ENV":       v.Env,
		"GW_REF":       v.Ref,
		"GW_SHA":       v.SHA,
		"GW_SHORT_SHA": short,
		"GW_RUN_ID":    v.RunID,
		"GW_STEP":      v.Step,
		"GW_ACTOR":     v.Actor,
	}
}

// BuildEnv assembles a step's environment from four layers, in increasing
// precedence: the host base allowlist, the run's own tool settings, the injected
// run vars, then the project's per-environment map.
//
// The per-environment map wins last on purpose: an environment may need to
// point HOME or KUBECONFIG somewhere specific, and the operator who configured
// it is more authoritative than this default list. It cannot forge the injected
// identity, because config rejects GW_*/GROK_WORK_* keys on the way in.
func BuildEnv(vars RunVars, envMap map[string]string) []string {
	merged := make(map[string]string, len(baseEnvNames)+len(envMap)+9)
	for _, name := range baseEnvNames {
		if v, ok := os.LookupEnv(name); ok {
			merged[name] = v
		}
	}
	if len(vars.ExtraPath) > 0 {
		dirs := vars.ExtraPath
		if merged["PATH"] != "" {
			dirs = slices.Concat([]string{merged["PATH"]}, dirs)
		}
		merged["PATH"] = strings.Join(dirs, string(os.PathListSeparator))
	}
	// Not inherited from the host: a deploy step is not interactive, and a
	// leftover TERM makes tools emit escape codes into the log.
	merged["TERM"] = "dumb"
	maps.Copy(merged, vars.toolSettings())
	maps.Copy(merged, vars.injected())
	maps.Copy(merged, envMap)

	out := make([]string, 0, len(merged))
	for k, v := range merged {
		out = append(out, k+"="+v)
	}
	// Sorted so a run's environment is reproducible and diffable.
	slices.Sort(out)
	return out
}

// EnvNames returns just the names in a built environment, for logging what a
// step was given without logging what it was given.
func EnvNames(env []string) []string {
	out := make([]string, 0, len(env))
	for _, kv := range env {
		if k, _, ok := strings.Cut(kv, "="); ok {
			out = append(out, k)
		}
	}
	slices.Sort(out)
	return out
}
