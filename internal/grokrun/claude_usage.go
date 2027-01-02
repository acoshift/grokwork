package grokrun

import (
	"bytes"
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"time"

	"github.com/acoshift/grokwork/internal/quota"
)

const claudeUsageTimeout = 30 * time.Second

const claudeUsageRequest = `{"type":"control_request","request_id":"usage","request":{"subtype":"get_usage"}}` + "\n"

// ClaudeUsage asks the claude CLI how much of the plan is used. Runs report it too,
// but only as they go. It costs no model call but takes seconds, so never make a run
// wait for it. An error means unknown: an API key has no plan, a token made with
// setup-token may not be allowed to ask, and older CLIs cannot say.
func ClaudeUsage(ctx context.Context, cli CLI) (quota.Update, error) {
	ctx, cancel := context.WithTimeout(ctx, claudeUsageTimeout)
	defer cancel()
	// No settings, so that none of the user's hooks run for this.
	cmd := exec.CommandContext(ctx, cli.Resolved().Bin, "--print",
		"--input-format", "stream-json", "--output-format", "stream-json", "--verbose",
		"--no-session-persistence", "--strict-mcp-config", "--setting-sources", "")
	cmd.Env = cli.Env
	cmd.Dir = os.TempDir()
	cmd.Stdin = strings.NewReader(claudeUsageRequest)
	setProcessGroup(cmd)
	cmd.Cancel = func() error {
		KillProcessGroup(cmd.Process.Pid)
		return nil
	}
	cmd.WaitDelay = 2 * time.Second
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		return quota.Update{}, fmt.Errorf("claude usage: %w: %s", err, truncate(strings.TrimSpace(stderr.String()), 200))
	}
	return parseClaudeUsage(stdout.Bytes())
}

// parseClaudeUsage reads the limits that cover every model, as claudeRateLimit does.
// Here they are in percent and not a fraction.
func parseClaudeUsage(out []byte) (quota.Update, error) {
	type limit struct {
		Utilization *float64  `json:"utilization"`
		ResetsAt    time.Time `json:"resets_at"`
	}
	for line := range bytes.Lines(out) {
		var v struct {
			Type     string `json:"type"`
			Response struct {
				Error    string `json:"error"`
				Response struct {
					RateLimits struct {
						FiveHour *limit `json:"five_hour"`
						SevenDay *limit `json:"seven_day"`
					} `json:"rate_limits"`
				} `json:"response"`
			} `json:"response"`
		}
		if json.Unmarshal(line, &v) != nil || v.Type != "control_response" {
			continue
		}
		if v.Response.Error != "" {
			return quota.Update{}, fmt.Errorf("claude usage: %s", truncate(v.Response.Error, 200))
		}
		u := quota.Update{Asked: true}
		limits := v.Response.Response.RateLimits
		for i, l := range []*limit{limits.FiveHour, limits.SevenDay} {
			if l != nil && l.Utilization != nil {
				u.Windows = append(u.Windows, quota.Window{Name: claudeAccountLimits[i], UsedPercent: *l.Utilization, ResetsAt: l.ResetsAt})
			}
		}
		if len(u.Windows) == 0 {
			return quota.Update{}, errors.New("claude usage: no plan limits")
		}
		return u, nil
	}
	return quota.Update{}, errors.New("claude usage: no answer")
}
