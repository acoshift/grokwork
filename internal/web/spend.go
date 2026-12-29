package web

import (
	"maps"
	"slices"
	"strconv"
	"strings"

	"github.com/acoshift/grokwork/internal/config"
	"github.com/acoshift/grokwork/internal/history"
	"github.com/acoshift/grokwork/internal/spend"
)

// Spend reporting: what the agent runs cost.
//
// One rollup serves the global page (/spend) and each project's own
// (/projects/{p}/spend).
//
// Visibility is enforced by handing spend.Build a per-project gate rather than by
// filtering rows afterwards. A rollup is a cross-project read: the actor and
// session tables would otherwise carry another project's spend even when its own
// row is hidden, and a member could read a project's burn rate by looking at who
// works on it.

// spendVisibleFunc is the per-project gate for a rollup, or nil when the viewer
// may see everything (allowed is nil: auth off, or an admin).
func spendVisibleFunc(allowed map[string]struct{}) func(string) bool {
	if allowed == nil {
		return nil
	}
	return func(project string) bool {
		_, ok := allowed[project]
		return ok
	}
}

// spendCacheKey identifies one finished rollup. visible is "*" when the viewer
// is unrestricted and otherwise the sorted project names — an admin and a
// member must not share an entry. rates is the price table: SetModelRates does
// not bump history.Rev, and a price edit must not keep serving the old dollars.
type spendCacheKey struct {
	rev     uint64
	quick   uint64 // of the quick reviews, which are not in the history
	project string
	actor   string
	visible string
	rates   string
}

// spendReport builds the rollup for a query over the projects the viewer may
// see (nil: every project). The project filter is applied on top of the gate,
// never instead of it.
//
// The finished report is cached. The history rev is captured before the walk;
// a walk whose rev moved is returned but not stored, because caching it under
// the new rev would hide the turn that landed during the walk. Errors and a
// nil history are not cached.
func (s *Server) spendReport(allowed map[string]struct{}, project, actorID string) (spend.Report, error) {
	if s.history == nil {
		return spend.Report{}, nil
	}
	project = strings.TrimSpace(project)
	actorID = strings.TrimSpace(actorID)
	key := spendCacheKey{
		rev:     s.history.Rev(),
		quick:   s.bot.QuickReviews().UsageRev(),
		project: project,
		actor:   actorID,
		visible: spendVisibilityFingerprint(allowed),
		rates:   spendRatesFingerprint(s.cfg),
	}
	s.spendMu.Lock()
	if rep, ok := s.spendReports[key]; ok {
		s.spendMu.Unlock()
		return spend.CloneReport(rep), nil
	}
	s.spendMu.Unlock()

	rep, err := spend.Build(spendSources{s.history, s.bot.QuickReviews()}, s.cfg, spend.Query{
		Project: project,
		ActorID: actorID,
		Visible: spendVisibleFunc(allowed),
	})
	if err != nil {
		return spend.Report{}, err
	}
	if s.history.Rev() != key.rev {
		return rep, nil
	}
	s.spendMu.Lock()
	// Re-check under the lock. A newer walk may have stored this rev while we
	// built, and an older walk must not evict that entry to insert a stale one.
	if s.history.Rev() != key.rev {
		s.spendMu.Unlock()
		return rep, nil
	}
	if s.spendReports == nil {
		s.spendReports = make(map[spendCacheKey]spend.Report)
	}
	// Lookup always uses the current rev, so every other rev is unreachable.
	// Drop them or a long-lived process keeps one rollup per turn it displayed.
	for k := range s.spendReports {
		if k.rev != key.rev || k.quick != key.quick {
			delete(s.spendReports, k)
		}
	}
	s.spendReports[key] = spend.CloneReport(rep)
	s.spendMu.Unlock()
	return rep, nil
}

// spendSources reads several sources as one.
type spendSources []spend.ThreadSource

func (l spendSources) Walk(fn func(history.Thread) error) error {
	for _, src := range l {
		if err := src.Walk(fn); err != nil {
			return err
		}
	}
	return nil
}

// hidePrivateSpendLabels blanks the prompt text on rows for other people's
// private units. The cost stays: it is the project's bill, but the label is the
// first thing someone typed into a chat only they may open. It runs on the
// caller's copy, after the cache, because two viewers share one cached report.
func (s *Server) hidePrivateSpendLabels(rows []spend.Row, userID string) {
	for i := range rows {
		if !s.threadReadableBy(rows[i].Key, userID) {
			rows[i].Label = "Private chat"
		}
	}
}

// spendVisibilityFingerprint is "*" for an unrestricted viewer (nil set: auth
// off, or an admin). Otherwise it is the sorted project names, one per line.
func spendVisibilityFingerprint(allowed map[string]struct{}) string {
	if allowed == nil {
		return "*"
	}
	return strings.Join(slices.Sorted(maps.Keys(allowed)), "\n")
}

// spendRatesFingerprint encodes the stored rate table, not the config page's
// rows: those leave out removed models, whose rates still price old runs.
// An empty field is a nil rate, not zero — unset and free must not share a cache
// entry.
func spendRatesFingerprint(cfg *config.Config) string {
	if cfg == nil {
		return ""
	}
	rates := cfg.ModelRatesCopy()
	var b strings.Builder
	for _, model := range slices.Sorted(maps.Keys(rates)) {
		r := rates[model]
		b.WriteString(model)
		for _, v := range []*float64{r.InputPerMTok, r.OutputPerMTok, r.CacheReadPerMTok, r.CacheWritePerMTok} {
			b.WriteByte('\t')
			if v == nil {
				b.WriteString("nil")
				continue
			}
			b.WriteString(strconv.FormatFloat(*v, 'g', -1, 64))
		}
		b.WriteByte('\n')
	}
	return b.String()
}
