package grokrun

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"maps"
	"os/exec"
	"slices"
	"strings"
	"time"

	"github.com/acoshift/grokwork/internal/quota"
)

const antigravityQueryTimeout = 30 * time.Second

func antigravityQuery(ctx context.Context, cli CLI, args ...string) (stdout []byte, stderr string, err error) {
	ctx, cancel := context.WithTimeout(ctx, antigravityQueryTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, cli.Resolved().Bin, args...)
	cmd.Env = antigravityDriver{}.childEnv(cli.Env)
	setProcessGroup(cmd)
	cmd.Cancel = func() error {
		KillProcessGroup(cmd.Process.Pid)
		return nil
	}
	cmd.WaitDelay = 2 * time.Second
	var out, errOut bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errOut
	err = cmd.Run()
	return out.Bytes(), strings.TrimSpace(errOut.String()), err
}

// AntigravitySignedIn reports whether agy can sign in, with its stored login or with
// the API key its settings ask for. An error means that it is unknown.
func AntigravitySignedIn(ctx context.Context, cli CLI) (bool, error) {
	_, _, err := antigravityQuery(ctx, cli, "login", "--status")
	if err == nil {
		return true, nil
	}
	if ee, ok := errors.AsType[*exec.ExitError](err); ok && ee.ExitCode() == 1 {
		return false, nil
	}
	return false, fmt.Errorf("agy login --status: %w", err)
}

// AntigravityUsage asks the agy CLI how much of the plan is used. It costs no model
// call. An error means unknown: an API key and pay-as-you-go have no plan limits.
func AntigravityUsage(ctx context.Context, cli CLI) (quota.Update, error) {
	stdout, stderr, err := antigravityQuery(ctx, cli, "usage", "--json")
	if err != nil {
		return quota.Update{}, fmt.Errorf("agy usage: %w: %s", err, truncate(stderr, 200))
	}
	return parseAntigravityUsage(stdout, time.Now())
}

// parseAntigravityUsage finds the plan's limits in what agy prints. Google documents
// the fields of a limit but not where they are in the answer, so every object that
// has remaining_fraction counts as one. A plan also covers other vendors' models,
// with limits of their own, which are left out when the names tell them apart.
func parseAntigravityUsage(out []byte, now time.Time) (quota.Update, error) {
	var root any
	if err := json.Unmarshal(out, &root); err != nil {
		return quota.Update{}, errors.New("agy usage: the answer is not JSON")
	}
	var all, gemini []quota.Window
	var walk func(name string, v any)
	walk = func(name string, v any) {
		switch v := v.(type) {
		case []any:
			for _, item := range v {
				walk(name, item)
			}
		case map[string]any:
			for _, key := range []string{"id", "bucket_id", "name", "display_name", "limit"} {
				if s, ok := v[key].(string); ok && s != "" {
					name = strings.TrimSpace(name + " " + s)
					break
				}
			}
			if left, ok := v["remaining_fraction"].(float64); ok && left >= 0 && left <= 1 && v["disabled"] != true {
				w := quota.Window{Name: antigravityWindow(name), UsedPercent: (1 - left) * 100}
				if s, ok := v["reset_time"].(string); ok {
					w.ResetsAt, _ = time.Parse(time.RFC3339, s)
				} else if sec, ok := v["reset_in_seconds"].(float64); ok && sec > 0 {
					w.ResetsAt = now.Add(time.Duration(sec) * time.Second)
				}
				all = append(all, w)
				if strings.Contains(strings.ToLower(name), antigravityModelMarker) {
					gemini = append(gemini, w)
				}
				return
			}
			for _, key := range slices.Sorted(maps.Keys(v)) {
				walk(strings.TrimSpace(name+" "+key), v[key])
			}
		}
	}
	walk("", root)
	if len(gemini) > 0 {
		all = gemini
	}
	if len(all) == 0 {
		return quota.Update{}, errors.New("agy usage: no plan limits in the answer")
	}
	// One reading per window name: the fullest one decides.
	slices.SortStableFunc(all, func(a, b quota.Window) int {
		return cmp.Or(cmp.Compare(a.Name, b.Name), cmp.Compare(b.UsedPercent, a.UsedPercent))
	})
	all = slices.CompactFunc(all, func(a, b quota.Window) bool { return a.Name == b.Name })
	return quota.Update{Windows: all}, nil
}

// antigravityWindow names a limit the way claude's are named, so that they are
// labeled alike.
func antigravityWindow(name string) string {
	lower := strings.ToLower(name)
	switch {
	case strings.Contains(lower, "week"), strings.Contains(lower, "7d"), strings.Contains(lower, "seven"):
		return "seven_day"
	case strings.Contains(lower, "five"), strings.Contains(lower, "5h"), strings.Contains(lower, "5-h"), strings.Contains(lower, "5 h"):
		return "five_hour"
	default:
		return "plan"
	}
}
