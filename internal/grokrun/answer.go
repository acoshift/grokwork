package grokrun

import (
	"context"
	"fmt"
	"os"
	"time"

	"github.com/acoshift/grokwork/internal/quota"
)

// AnswerOnce asks cli one question that it answers from the prompt alone: one turn,
// no tools, no files, no memory. The prompt may hold text that others wrote, because
// nothing in it can make the model do anything. The Result carries the usage, also
// when there is an error.
func AnswerOnce(ctx context.Context, cli CLI, prompt string, timeout time.Duration, onRateLimit func(quota.Update)) (string, Result, error) {
	noTools := ""
	cli = cli.Resolved()
	res := Run(ctx, Options{
		Agent: cli.Agent, Bin: cli.Bin, Model: cli.Model, Env: cli.Env,
		Prompt: prompt, Cwd: os.TempDir(), MaxTurns: 1, Timeout: timeout,
		// See SummarizeTitle for why the tools-off pin is denied too.
		Tools: &noTools, DisallowedTools: toolsOffAllowlist,
		NoSubagents: true, NoPlan: true, NoMemory: true, DisableWebSearch: true,
		// Only a streaming run reports the account's limits.
		OnTextDelta: func(string) {}, OnRateLimit: onRateLimit,
	})
	if res.Cancelled || res.Code != 0 || res.Error != "" {
		return "", res, res.failure(fmt.Errorf("exit %d: %s", res.Code, truncate(firstNonEmpty(res.Error, res.Stderr, res.Text), 200)))
	}
	return res.Text, res, nil
}
