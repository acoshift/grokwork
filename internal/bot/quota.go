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
	grokQuotaInterval     = 5 * time.Minute
	grokQuotaInitialDelay = 5 * time.Second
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

// startGrokQuotaPoll asks grok for its plan usage in the background. Its runs do
// not report it, and asking takes seconds, so nothing waits for the answer.
func (b *Bot) startGrokQuotaPoll() {
	b.grokQuotaOnce.Do(func() {
		go func() {
			ctx := b.bgContext()
			for delay := grokQuotaInitialDelay; sleepCtx(ctx, delay); delay = grokQuotaInterval {
				if b.cfg.UsesGrok() {
					b.pollGrokQuota(ctx)
				}
			}
		}()
	})
}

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
