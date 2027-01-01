package grokrun

import (
	"bytes"
	"cmp"
	"context"
	"fmt"
	"os/exec"
	"regexp"
	"slices"
	"strings"
	"time"
)

// A model that an admin adds is only a name, like the curated ones: the name says which
// CLI runs it, the CLI's own id, and the effort. An id that would read as another CLI's
// model, such as gpt-6.2-sol on grok, gets the program in front: grok/gpt-6.2-sol-low.
// Nothing has to be looked up, so a session keeps working after its model is removed.
var programPrefixes = map[string]Agent{"grok/": AgentGrok, "claude/": AgentClaude, "gemini/": AgentAntigravity}

// cutProgram splits a name that says its program. ok is false for every other name.
func cutProgram(name string) (a Agent, id string, ok bool) {
	name = strings.TrimSpace(name)
	i := strings.IndexByte(name, '/') + 1
	a, ok = programPrefixes[strings.ToLower(name[:i])]
	if !ok || name[i:] == "" {
		return "", "", false
	}
	return a, name[i:], true
}

// cliModel is what a's driver tells its CLI for name.
func cliModel(a Agent, name string) (model, effort string) {
	switch a.Resolve() {
	case AgentClaude:
		return claudeCLIModel(name)
	case AgentAntigravity:
		return antigravityCLIModel(name), ""
	default:
		return grokCLIModel(name)
	}
}

// Efforts are the levels a model can be added with, lowest first. Gemini has none: its
// CLI has the effort in the model's own id.
func Efforts(a Agent) []string {
	if a.Resolve() == AgentAntigravity {
		return nil
	}
	return []string{"low", "medium", "high", "xhigh", "max"}
}

// The first character keeps an id from being read as a flag.
var modelIDRe = regexp.MustCompile(`^[a-z0-9][a-z0-9._:/@\[\]-]{0,99}$`)

// CustomModelName is our name for a model as a's CLI knows it. An empty effort leaves
// the choice to the CLI.
func CustomModelName(a Agent, id, effort string) (string, error) {
	id = strings.ToLower(strings.TrimSpace(id))
	effort = strings.ToLower(strings.TrimSpace(effort))
	if !modelIDRe.MatchString(id) {
		return "", fmt.Errorf("%q is not a model name: use the name that the %s program knows", id, a.Label())
	}
	if effort != "" && !slices.Contains(Efforts(a), effort) {
		return "", fmt.Errorf("%s models have no effort %q", a.Label(), effort)
	}
	wantID, wantEffort := id, effort
	name := id
	if effort != "" {
		name += "-" + effort
	} else if a.Resolve() != AgentAntigravity {
		// An id typed with its effort is that model with that effort.
		wantID, wantEffort = splitEffortSuffix(id)
	}
	prefix := strings.ToLower(a.Label()) + "/"
	for _, n := range []string{name, "grok-" + name, prefix + name} {
		if owner, ok := AgentForModel(n); !ok || owner != a.Resolve() {
			continue
		}
		if m, e := cliModel(a, n); m == wantID && e == wantEffort {
			return n, nil
		}
	}
	return "", fmt.Errorf("the %s program cannot be given the model %q with effort %q", a.Label(), id, effort)
}

// SameModel reports whether two names give the same run.
func SameModel(x, y string) bool {
	a, ok := AgentForModel(x)
	b, ok2 := AgentForModel(y)
	if !ok || !ok2 || a != b {
		return false
	}
	xm, xe := cliModel(a, x)
	ym, ye := cliModel(b, y)
	return xm == ym && xe == ye
}

const listModelsTimeout = 30 * time.Second

// ListModels asks a CLI for the models its account can use. Claude Code has no such
// command, so its list is empty.
func ListModels(ctx context.Context, cli CLI) ([]string, error) {
	cli = cli.Resolved()
	if cli.Agent == AgentClaude {
		return nil, nil
	}
	if cli.Agent == AgentAntigravity {
		out, stderr, err := antigravityQuery(ctx, cli, "models")
		if err != nil {
			return nil, fmt.Errorf("agy models: %w: %s", err, truncate(stderr, 200))
		}
		return parseModelList(out), nil
	}
	ctx, cancel := context.WithTimeout(ctx, listModelsTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, cli.Bin, "models")
	cmd.Env = cli.Env
	setProcessGroup(cmd)
	cmd.Cancel = func() error {
		KillProcessGroup(cmd.Process.Pid)
		return nil
	}
	cmd.WaitDelay = 2 * time.Second
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		return nil, fmt.Errorf("grok models: %w: %s", err, truncate(cmp.Or(strings.TrimSpace(stderr.String()), strings.TrimSpace(stdout.String())), 200))
	}
	// Above the list is who is signed in, and the default model, which the list repeats.
	_, list, ok := bytes.Cut(stdout.Bytes(), []byte("Available models:"))
	if !ok {
		return nil, fmt.Errorf("grok models: the answer has no list of models")
	}
	return parseModelList(list), nil
}

// parseModelList takes the first word of each line, after grok's bullet.
func parseModelList(out []byte) []string {
	var models []string
	for line := range strings.Lines(string(out)) {
		fields := strings.Fields(line)
		if len(fields) > 0 && (fields[0] == "-" || fields[0] == "*") {
			fields = fields[1:]
		}
		if len(fields) == 0 || fields[0] == "default" || !modelIDRe.MatchString(fields[0]) || slices.Contains(models, fields[0]) {
			continue
		}
		models = append(models, fields[0])
	}
	return models
}
