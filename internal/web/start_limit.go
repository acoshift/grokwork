package web

import (
	"strings"
	"sync"
	"time"
)

// Default session-start rate limit: max starts per actor per window. Shared by
// every route that can launch an agent session (Fix, Start composer, case
// intake, commit/PR review, Address CI/review, Continue, deploy pipeline
// generation, …) — each spawns a real coding-CLI child process, so this is a
// cost gate, not a Fix-specific quirk.
//
// This was 5 while it only gated Fix. It is 10 because bulk Fix now consumes
// budget proportional to its batch size (see userMCPIssueFix), so a
// full-size bulk request must fit inside one window or the feature would be
// unusable at its own documented maximum. That is a deliberate doubling of the
// per-actor start budget, not an accident of the refactor.
//
// Deliberately NOT written as `= fixBulkMax`: coupling a rate limit to a batch
// size means raising the batch cap would silently raise the rate limit too.
// TestStartRateMaxCoversFullBulkBatch pins the invariant instead.
const (
	startRateMax    = 10
	startRateWindow = time.Minute
)

// startRateLimiter is a simple sliding-window per-actor limiter.
type startRateLimiter struct {
	mu     sync.Mutex
	hits   map[string][]time.Time
	max    int
	window time.Duration
	now    func() time.Time
}

func newStartRateLimiter(max int, window time.Duration) *startRateLimiter {
	if max <= 0 {
		max = startRateMax
	}
	if window <= 0 {
		window = startRateWindow
	}
	return &startRateLimiter{
		hits:   make(map[string][]time.Time),
		max:    max,
		window: window,
		now:    time.Now,
	}
}

// Allow reports whether actor may start one more now and records the hit when
// allowed. Equivalent to AllowN(actor, 1).
func (l *startRateLimiter) Allow(actor string) bool {
	return l.AllowN(actor, 1)
}

// AllowN reports whether actor may start n more sessions now and records all n
// hits when allowed. All-or-nothing: a batch that would not entirely fit in the
// window is refused outright rather than partially admitted, so a bulk starter
// consumes budget proportional to its batch size instead of a single token
// covering the whole batch (which would let bulk trivially bypass the limit).
func (l *startRateLimiter) AllowN(actor string, n int) bool {
	if l == nil {
		return true
	}
	if n <= 0 {
		n = 1
	}
	actor = strings.TrimSpace(actor)
	if actor == "" {
		actor = "anonymous"
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()
	cut := now.Add(-l.window)
	prev := l.hits[actor]
	kept := prev[:0]
	for _, t := range prev {
		if t.After(cut) {
			kept = append(kept, t)
		}
	}
	if len(kept)+n > l.max {
		l.hits[actor] = kept
		return false
	}
	for range n {
		kept = append(kept, now)
	}
	l.hits[actor] = kept
	return true
}

func (s *Server) startLimiter() *startRateLimiter {
	if s == nil {
		return nil
	}
	if s.startLimit == nil {
		s.startLimit = newStartRateLimiter(startRateMax, startRateWindow)
	}
	return s.startLimit
}

// Max issues accepted by list bulk Fix in one request.
const fixBulkMax = 10
