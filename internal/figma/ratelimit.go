package figma

import (
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// maxRetryWait is the longest delay get waits out. With it, a render stays
// under the two minutes that the MCP bridge gives one call.
const maxRetryWait = 30 * time.Second

// rateLimitError is Figma's 429. RetryAfter is negative when Figma named no
// delay. Seat and Plan hold only values Figma documents.
type rateLimitError struct {
	RetryAfter time.Duration
	Seat       string // low (View, Collab) or high (Dev, Full)
	Plan       string // plan of the file, not of the token's owner
}

func newRateLimitError(h http.Header) *rateLimitError {
	e := &rateLimitError{RetryAfter: -1}
	if n, err := strconv.ParseInt(strings.TrimSpace(h.Get("Retry-After")), 10, 32); err == nil && n >= 0 {
		e.RetryAfter = time.Duration(n) * time.Second
	}
	switch v := strings.ToLower(strings.TrimSpace(h.Get("X-Figma-Rate-Limit-Type"))); v {
	case "low", "high":
		e.Seat = v
	}
	switch v := strings.ToLower(strings.TrimSpace(h.Get("X-Figma-Plan-Tier"))); v {
	case "enterprise", "org", "pro", "starter", "student":
		e.Plan = v
	}
	return e
}

func (e *rateLimitError) Error() string {
	var b strings.Builder
	b.WriteString("figma: rate limited by Figma (429)")
	if e.Plan != "" {
		fmt.Fprintf(&b, "; the file is in a %s plan", e.Plan)
	}
	switch e.Seat {
	case "low":
		b.WriteString("; the token's owner has a View or Collab seat, which allows only a few reads a month, so a person must set a token from a Dev or Full seat")
	case "high":
		b.WriteString("; the token's owner has a Dev or Full seat, so this is a per-minute limit")
	}
	if e.RetryAfter >= 0 {
		fmt.Fprintf(&b, "; do not retry for %s", max(e.RetryAfter, time.Second))
	} else {
		b.WriteString("; do not retry")
	}
	return b.String()
}
