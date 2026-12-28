package search

import (
	"os"
	"strconv"
	"strings"
	"sync"
	"time"
)

type cacheEntry struct {
	results []Result
	expires time.Time
}

type inflightCall struct {
	done    chan struct{}
	results []Result
	err     error
}

// resultCache keeps recent search results and shares one upstream call between identical concurrent searches.
type resultCache struct {
	mu       sync.Mutex
	entries  map[string]cacheEntry
	inflight map[string]*inflightCall
}

const maxCacheEntries = 64

func cacheTTL() time.Duration {
	if raw := strings.TrimSpace(os.Getenv("SEARCH_CACHE_TTL_SECONDS")); raw != "" {
		if n, err := strconv.Atoi(raw); err == nil && n >= 0 {
			return time.Duration(n) * time.Second
		}
	}
	return 5 * time.Minute
}

func cacheKey(query string, musicOnly bool) string {
	k := strings.ToLower(strings.Join(strings.Fields(query), " "))
	if musicOnly {
		return "m:" + k
	}
	return "a:" + k
}

func (c *resultCache) get(key string) ([]Result, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	e, ok := c.entries[key]
	if !ok {
		return nil, false
	}
	if time.Now().After(e.expires) {
		delete(c.entries, key)
		return nil, false
	}
	return e.results, true
}

func (c *resultCache) put(key string, results []Result, ttl time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.entries == nil {
		c.entries = make(map[string]cacheEntry)
	}
	now := time.Now()
	if len(c.entries) >= maxCacheEntries {
		for k, e := range c.entries {
			if now.After(e.expires) {
				delete(c.entries, k)
			}
		}
		for k := range c.entries {
			if len(c.entries) < maxCacheEntries {
				break
			}
			delete(c.entries, k)
		}
	}
	c.entries[key] = cacheEntry{results: results, expires: now.Add(ttl)}
}

// do returns cached results, joins an identical in-flight call, or runs fn.
// fn reports whether its results are complete; incomplete (partial) results are not cached.
func (c *resultCache) do(key string, ttl time.Duration, fn func() ([]Result, bool, error)) ([]Result, error) {
	if ttl <= 0 {
		res, _, err := fn()
		return res, err
	}
	if res, ok := c.get(key); ok {
		return res, nil
	}

	c.mu.Lock()
	if call, ok := c.inflight[key]; ok {
		c.mu.Unlock()
		<-call.done
		return call.results, call.err
	}
	if c.inflight == nil {
		c.inflight = make(map[string]*inflightCall)
	}
	call := &inflightCall{done: make(chan struct{})}
	c.inflight[key] = call
	c.mu.Unlock()

	var complete bool
	call.results, complete, call.err = fn()
	if call.err == nil && complete && len(call.results) > 0 {
		c.put(key, call.results, ttl)
	}

	c.mu.Lock()
	delete(c.inflight, key)
	c.mu.Unlock()
	close(call.done)
	return call.results, call.err
}
