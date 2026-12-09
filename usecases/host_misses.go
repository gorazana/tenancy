package usecases

import (
	"sync"
	"sync/atomic"
	"time"
)

// Defaults for the unknown-host cache (PERF-F15d).
const (
	DefaultHostMissTTL  = 5 * time.Second
	defaultHostMissSize = 4096
)

// HostMisses remembers, for a short time, hosts the routing lookup did not
// find, so a repeated unknown host (a scanner, a stale DNS record) does not
// query the landlord on every request. Only "not found" answers are stored:
// never infrastructure errors (they answer 503, PERF-F2), busy tenants or
// found tenants. It is bounded: when full and nothing has expired, a new
// miss is not stored and the host is simply looked up again.
//
// The generation guards a race with invalidation: Resolve.Host records the
// generation before its lookup, and a miss is dropped if Forget ran
// meanwhile (the domain may have been added after the lookup read).
//
// A nil *HostMisses, or a TTL of zero, stores nothing.
type HostMisses struct {
	// Now replaces time.Now in tests.
	Now   func() time.Time
	mu    sync.Mutex
	until map[string]time.Time
	gen   atomic.Uint64
	// nextSweep limits full-cache sweeps to one per sweepGap, so a flood
	// of new keys never scans the whole map on every Add.
	nextSweep time.Time
	ttl       time.Duration
	max       int
}

// NewHostMisses keeps unknown hosts for ttl; zero turns the cache off.
func NewHostMisses(ttl time.Duration) *HostMisses {
	return &HostMisses{until: map[string]time.Time{}, ttl: ttl, max: defaultHostMissSize}
}

// HostMissTTLFrom reads tenancy.resolver.host_miss_ttl (seconds, default 5).
func HostMissTTLFrom(cfg interface {
	GetInt(string, ...int) int
}) time.Duration {
	seconds := cfg.GetInt("tenancy.resolver.host_miss_ttl", int(DefaultHostMissTTL/time.Second))
	if seconds <= 0 {
		return 0
	}
	return time.Duration(seconds) * time.Second
}

func (c *HostMisses) now() time.Time {
	if c.Now != nil {
		return c.Now()
	}
	return time.Now()
}

// Hit reports whether host is a recent miss, dropping it once expired.
func (c *HostMisses) Hit(host string) bool {
	if c == nil || c.ttl <= 0 {
		return false
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	until, ok := c.until[host]
	if !ok {
		return false
	}
	if !c.now().Before(until) {
		delete(c.until, host)
		return false
	}
	return true
}

// Gen is the generation to pass to Add for a lookup starting now.
func (c *HostMisses) Gen() uint64 {
	if c == nil {
		return 0
	}
	return c.gen.Load()
}

// Add stores a miss found by a lookup that started at generation gen.
func (c *HostMisses) Add(host string, gen uint64) {
	if c == nil || c.ttl <= 0 {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if gen != c.gen.Load() {
		return
	}
	now := c.now()
	if _, exists := c.until[host]; !exists && len(c.until) >= c.max {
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
	c.until[host] = now.Add(c.ttl)
}

// Forget drops host and invalidates every lookup still in progress.
func (c *HostMisses) Forget(host string) {
	if c == nil {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	delete(c.until, host)
	c.gen.Add(1)
}

// Len is the number of stored hosts.
func (c *HostMisses) Len() int {
	if c == nil {
		return 0
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.until)
}

// sweepGap is the shortest time between two sweeps of a full cache: the
// TTL, capped at one second.
func sweepGap(ttl time.Duration) time.Duration {
	return min(ttl, time.Second)
}
