package bot

import (
	"context"
	"log"
	"time"

	"github.com/acoshift/grokwork/internal/config"
	"github.com/acoshift/grokwork/internal/grokrun"
	"github.com/acoshift/grokwork/internal/quota"
)

const (
	quotaPollInterval     = 5 * time.Minute
	quotaPollInitialDelay = 5 * time.Second
)

// recordQuota is the OnRateLimit callback for a run of cli in project. The account
// is read now: the token can be replaced while the run goes on with the old one.
func (b *Bot) recordQuota(project string, cli config.AgentCLI) func(quota.Update) {
	account, model := b.cfg.QuotaAccount(project, cli.Agent), grokrun.RateModel(cli.Model)
	return func(u quota.Update) { b.quotas.Record(account, model, u, time.Now()) }
}

// AccountQuota is what is known of an account named by config.QuotaAccount.
func (b *Bot) AccountQuota(account string, now time.Time) quota.Reading {
	if b == nil {
		return quota.Reading{}
	}
	return b.quotas.Get(account, now)
}

// startQuotaPoll asks the CLIs for their plan usage in the background. Only claude's
// runs report it, and a restart forgets that. Asking takes seconds, so nothing waits
// for the answer.
func (b *Bot) startQuotaPoll() {
	b.quotaPollOnce.Do(func() {
		go func() {
			ctx := b.bgContext()
			for delay := quotaPollInitialDelay; sleepCtx(ctx, delay); delay = quotaPollInterval {
				if b.cfg.UsesAgent(grokrun.AgentClaude) {
					b.pollClaudeQuota(ctx)
				}
				if b.cfg.UsesAgent(grokrun.AgentGrok) {
					b.pollGrokQuota(ctx)
				}
				if b.cfg.GeminiAvailable() {
					b.pollAntigravity(ctx)
				}
			}
		}()
	})
}

// pollAntigravity asks agy whether it is signed in and how much of the plan is used.
func (b *Bot) pollAntigravity(ctx context.Context) {
	cli := b.cfg.ProjectCLI("", b.cfg.ResolveAgentCLI(grokrun.AgentAntigravity.String()))
	signedIn, err := grokrun.AntigravitySignedIn(ctx, cli)
	if ctx.Err() != nil {
		return
	}
	b.agySignedOut.Store(err == nil && !signedIn)
	if err != nil || !signedIn {
		log.Printf("quota: agy is not ready: signedIn=%v err=%v", signedIn, err)
		return
	}
	u, err := grokrun.AntigravityUsage(ctx, cli)
	if err != nil {
		if ctx.Err() == nil {
			log.Printf("quota: agy usage is unknown: %v", err)
		}
		return
	}
	b.quotas.Record(b.cfg.QuotaAccount("", grokrun.AgentAntigravity), "", u, time.Now())
}

// AntigravitySignedOut reports whether agy said, when it was last asked, that nobody
// is signed in on this host.
func (b *Bot) AntigravitySignedOut() bool { return b != nil && b.agySignedOut.Load() }

func (b *Bot) pollGrokQuota(ctx context.Context) {
	cli := b.cfg.ProjectCLI("", b.cfg.ResolveAgentCLI(grokrun.AgentGrok.String()))
	u, err := grokrun.GrokUsage(ctx, cli)
	if err != nil {
		if ctx.Err() == nil {
			log.Printf("quota: grok usage is unknown: %v", err)
		}
		return
	}
	b.quotas.Record(b.cfg.QuotaAccount("", grokrun.AgentGrok), "", u, time.Now())
}

// pollClaudeQuota asks for the login on the host only. Accounts of projects are known
// from their runs.
func (b *Bot) pollClaudeQuota(ctx context.Context) {
	cli := b.cfg.ProjectCLI("", b.cfg.ResolveAgentCLI(grokrun.AgentClaude.String()))
	u, err := grokrun.ClaudeUsage(ctx, cli)
	if err != nil {
		if ctx.Err() == nil {
			log.Printf("quota: claude usage is unknown: %v", err)
		}
		return
	}
	b.quotas.Record(b.cfg.QuotaAccount("", grokrun.AgentClaude), "", u, time.Now())
}
