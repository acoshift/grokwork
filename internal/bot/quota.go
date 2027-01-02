package bot

import (
	"cmp"
	"context"
	"log"
	"strings"
	"time"

	"github.com/acoshift/grokwork/internal/config"
	"github.com/acoshift/grokwork/internal/grokrun"
	"github.com/acoshift/grokwork/internal/quota"
)

const (
	quotaPollInterval     = 5 * time.Minute
	quotaPollInitialDelay = 5 * time.Second

	// A reading of a project's own account costs a request to a model.
	projectQuotaMaxAge = 30 * time.Minute
	projectQuotaRetry  = 10 * time.Minute
	projectQuotaWait   = time.Minute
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

// pollClaudeQuota asks for the login on the host only. See RefreshProjectQuotas for the
// accounts of projects.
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

// RefreshProjectQuotas reads the plan of each project's own Claude account whose reading
// is old or missing, in the background. Call it when a person looks at the limits, and
// not on a timer: a token made with setup-token may not ask for them, so the answer to
// the shortest possible request has to bring them, and each one uses the plan a little.
func (b *Bot) RefreshProjectQuotas() {
	if b == nil || b.stopping.Load() {
		return
	}
	cli, ok := b.smallClaude()
	if !ok {
		return // nothing may run on these accounts
	}
	now := time.Now()
	for _, a := range b.cfg.QuotaAccounts() {
		if a.Agent != grokrun.AgentClaude || len(a.Projects) == 0 || !b.projectQuotaDue(a.Key, now) {
			continue
		}
		project := a.Projects[0]
		go func() {
			ctx, cancel := context.WithTimeout(b.bgContext(), projectQuotaWait)
			defer cancel()
			if err := b.TryModels(ctx, project, cli, false, func(cli config.AgentCLI) error {
				_, _, err := grokrun.AnswerOnce(ctx, b.OneOffCLI(project, cli, "Plan limits"), "Reply with: ok", projectQuotaWait, b.recordQuota(project, cli))
				return err
			}); err != nil {
				log.Printf("quota: claude usage of project=%s is unknown: %v", project, err)
			}
			b.quotaRev.Add(1)
		}()
	}
}

// ProjectQuotaRev moves when RefreshProjectQuotas has an answer.
func (b *Bot) ProjectQuotaRev() int64 { return b.quotaRev.Load() }

// projectQuotaDue reports whether an account should be read now, and counts it as tried.
func (b *Bot) projectQuotaDue(account string, now time.Time) bool {
	r := b.quotas.Get(account, now)
	if _, blocked := r.Blocked(""); blocked || r.Known() && now.Sub(r.ObservedAt) < projectQuotaMaxAge {
		return false
	}
	b.quotaTriedMu.Lock()
	defer b.quotaTriedMu.Unlock()
	if now.Sub(b.quotaTried[account]) < projectQuotaRetry {
		return false
	}
	if b.quotaTried == nil {
		b.quotaTried = map[string]time.Time{}
	}
	b.quotaTried[account] = now
	return true
}

// smallClaude is the smallest Claude model that may be used here. Its full name matters,
// because a request without a price would count as unknown cost.
func (b *Bot) smallClaude() (config.AgentCLI, bool) {
	best := ""
	for _, o := range b.cfg.ModelOptions() {
		if o.Agent != grokrun.AgentClaude || !b.cfg.ModelAllowed(o.Value) {
			continue
		}
		if strings.Contains(o.Value, "haiku") {
			best = o.Value
			break
		}
		best = cmp.Or(best, o.Value)
	}
	if best == "" {
		return config.AgentCLI{}, false
	}
	cli, err := b.cfg.RequestedAgentCLI(best)
	return cli, err == nil
}
