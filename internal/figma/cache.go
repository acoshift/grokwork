package figma

import (
	"crypto/sha256"
	"sync"
	"time"
)

const (
	cacheTTL      = 5 * time.Minute
	cacheMaxBytes = 64 << 20
	// outlineCost stands in for an outline's size, which decodeOutline bounds.
	outlineCost = 64 << 10
)

// Cache keeps recent reads, so several sessions looking at one design spend one
// request of the account's limit. Entries belong to the token that read them: a
// token never gets an answer it did not have access to. Values are shared, so
// callers must not change them.
type Cache struct {
	mu      sync.Mutex
	entries map[cacheKey]cacheEntry
	bytes   int
}

type cacheKey struct {
	token [sha256.Size]byte
	path  string
}

type cacheEntry struct {
	value any
	cost  int
	at    time.Time
}

// NewCache returns an empty cache.
func NewCache() *Cache { return &Cache{entries: map[cacheKey]cacheEntry{}} }

func (c *Cache) get(k cacheKey) (any, time.Duration, bool) {
	if c == nil {
		return nil, 0, false
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	e, ok := c.entries[k]
	age := time.Since(e.at)
	if !ok || age >= cacheTTL {
		return nil, 0, false
	}
	return e.value, age, true
}

func (c *Cache) put(k cacheKey, v any, cost int) {
	if c == nil || cost > cacheMaxBytes {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.drop(k)
	for old, e := range c.entries {
		if time.Since(e.at) >= cacheTTL {
			c.drop(old)
		}
	}
	for c.bytes+cost > cacheMaxBytes {
		var oldest cacheKey
		var at time.Time
		for old, e := range c.entries {
			if at.IsZero() || e.at.Before(at) {
				oldest, at = old, e.at
			}
		}
		c.drop(oldest)
	}
	c.entries[k] = cacheEntry{value: v, cost: cost, at: time.Now()}
	c.bytes += cost
}

// drop removes k. The caller holds mu.
func (c *Cache) drop(k cacheKey) {
	if e, ok := c.entries[k]; ok {
		c.bytes -= e.cost
		delete(c.entries, k)
	}
}

func (c *Client) cacheKey(path string) cacheKey {
	return cacheKey{token: sha256.Sum256([]byte(c.APIKey)), path: c.apiBase() + path}
}
