package storage

import (
	"sync"
	"sync/atomic"
	"time"
)

// Defaults for the connection-name miss cache (PERF-F15d).
const (
	DefaultMissTTL  = 5 * time.Second
	defaultMissSize = 1024
)

// missCache remembers, for a short time, connection names the resolver did
// not find in the landlord registry, so a repeated unknown tdb_ name does
// not query the landlord each time. Only "not found" answers are stored,
// never errors. It is bounded: when full and nothing has expired, a new
// miss is simply not stored (behaviour falls back to querying).
//
// The generation guards a race with invalidation: a lookup records the
// generation before it queries, and its miss is dropped if Forget ran
// meanwhile (the name may have been registered after the query read).
//
// A nil cache, or a TTL of zero, stores nothing.
type missCache struct {
	mu    sync.Mutex
	until map[string]time.Time
	gen   atomic.Uint64
	// nextSweep limits full-cache sweeps to one per sweepGap, so a flood
	// of new keys never scans the whole map on every Add.
	nextSweep time.Time
	ttl       time.Duration
	max       int
	now       func() time.Time
}

func newMissCache(ttl time.Duration, size int) *missCache {
	if size <= 0 {
		size = defaultMissSize
	}
	return &missCache{until: map[string]time.Time{}, ttl: ttl, max: size}
}

func (c *missCache) clock() time.Time {
	if c.now != nil {
		return c.now()
	}
	return time.Now()
}

// Hit reports whether name is a recent miss, dropping it once expired.
func (c *missCache) Hit(name string) bool {
	if c == nil || c.ttl <= 0 {
		return false
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	until, ok := c.until[name]
	if !ok {
		return false
	}
	if !c.clock().Before(until) {
		delete(c.until, name)
		return false
	}
	return true
}

// Gen is the generation to pass to Add for a lookup starting now.
func (c *missCache) Gen() uint64 {
	if c == nil {
		return 0
	}
	return c.gen.Load()
}

// Add stores a miss found by a lookup that started at generation gen.
func (c *missCache) Add(name string, gen uint64) {
	if c == nil || c.ttl <= 0 {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if gen != c.gen.Load() {
		return
	}
	now := c.clock()
	if _, exists := c.until[name]; !exists && len(c.until) >= c.max {
		// Full: sweep expired entries at most once per sweepGap. Between
		// sweeps a new miss is not stored (it is simply looked up again).
		if now.Before(c.nextSweep) {
			return
		}
		c.nextSweep = now.Add(sweepGap(c.ttl))
		for key, until := range c.until {
			if !now.Before(until) {
				delete(c.until, key)
			}
		}
		if len(c.until) >= c.max {
			return
		}
	}
	c.until[name] = now.Add(c.ttl)
}

// Forget drops name and invalidates every lookup still in progress.
func (c *missCache) Forget(name string) {
	if c == nil {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	delete(c.until, name)
	c.gen.Add(1)
}

// Len is the number of stored entries (tests).
func (c *missCache) Len() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.until)
}

// MissTTLFrom reads tenancy.resolver.miss_ttl (seconds, default 5). Zero
// turns the connection-name miss cache off.
func MissTTLFrom(cfg interface {
	GetInt(string, ...int) int
}) time.Duration {
	seconds := cfg.GetInt("tenancy.resolver.miss_ttl", int(DefaultMissTTL/time.Second))
	if seconds <= 0 {
		return 0
	}
	return time.Duration(seconds) * time.Second
}

// sweepGap is the shortest time between two sweeps of a full cache: the
// TTL, capped at one second.
func sweepGap(ttl time.Duration) time.Duration {
	return min(ttl, time.Second)
}
