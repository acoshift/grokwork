package grokrun

import (
	"bytes"
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"os/exec"
	"strings"
	"time"

	"github.com/acoshift/grokwork/internal/quota"
)

const grokUsageTimeout = 20 * time.Second

// GrokUsage asks the grok CLI how much of the plan is used. It costs no model
// call but takes seconds, so never make a run wait for it. An error means unknown:
// the CLI cannot say on every login, and older ones cannot say at all.
func GrokUsage(ctx context.Context, cli CLI) (quota.Update, error) {
	ctx, cancel := context.WithTimeout(ctx, grokUsageTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, cli.Resolved().Bin, "usage", "--json")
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
		return quota.Update{}, fmt.Errorf("grok usage: %w: %s", err, truncate(strings.TrimSpace(stderr.String()), 200))
	}
	return parseGrokUsage(stdout.Bytes())
}

func parseGrokUsage(out []byte) (quota.Update, error) {
	var v struct {
		Status      string    `json:"status"`
		Period      string    `json:"period"`
		UsedPercent *float64  `json:"usedPercent"`
		ResetsAt    time.Time `json:"resetsAt"`
	}
	if err := json.Unmarshal(out, &v); err != nil {
		return quota.Update{}, errors.New("grok usage: the answer is not the expected JSON")
	}
	if v.Status != "ok" || v.UsedPercent == nil {
		return quota.Update{}, fmt.Errorf("grok usage: no plan usage (status %q)", v.Status)
	}
	name := v.Period
	if name == "" {
		name = "plan"
	}
	return quota.Update{Windows: []quota.Window{{Name: name, UsedPercent: *v.UsedPercent, ResetsAt: v.ResetsAt}}}, nil
}
