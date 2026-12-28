// Package indexerhealth skips indexers that keep failing searches, so they are not queried
// again until a cool-down ends. It is shared by the Prowlarr and Jackett clients.
package indexerhealth

import (
	"sync"
	"time"
)

type health struct {
	consecutiveFailures int
	rateLimitStreak     int
	skipUntil           time.Time
}

// Tracker counts consecutive failed searches per indexer key.
type Tracker[K comparable] struct {
	failuresBeforeSkip int
	skipFor            time.Duration

	mu    sync.Mutex
	state map[K]*health
}

// NewTracker skips an indexer for skipFor after failuresBeforeSkip failed searches in a row.
func NewTracker[K comparable](failuresBeforeSkip int, skipFor time.Duration) *Tracker[K] {
	return &Tracker[K]{
		failuresBeforeSkip: failuresBeforeSkip,
		skipFor:            skipFor,
		state:              map[K]*health{},
	}
}

// Skipped reports whether key is inside its skip window at now.
func (t *Tracker[K]) Skipped(key K, now time.Time) bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	h, ok := t.state[key]
	return ok && now.Before(h.skipUntil)
}

// MarkFailed counts a failed search. When the count reaches the threshold the key is skipped for
// skipFor, and the count starts over once that window ends. Failures reported during the skip
// window are ignored.
func (t *Tracker[K]) MarkFailed(key K, now time.Time) {
	t.mu.Lock()
	defer t.mu.Unlock()
	h, ok := t.state[key]
	if !ok {
		h = &health{}
		t.state[key] = h
	}
	// Searches that were already running when the indexer was skipped report their failure late.
	// They must not count again, or they would extend the skip window.
	if now.Before(h.skipUntil) {
		return
	}
	h.consecutiveFailures++
	if h.consecutiveFailures >= t.failuresBeforeSkip {
		h.skipUntil = now.Add(t.skipFor)
		h.consecutiveFailures = 0
	}
}

// MarkOK clears the failure count for key after a successful search.
func (t *Tracker[K]) MarkOK(key K) {
	t.mu.Lock()
	defer t.mu.Unlock()
	delete(t.state, key)
}

// Reset forgets all failure state.
func (t *Tracker[K]) Reset() {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.state = map[K]*health{}
}

// Partition splits items into those to query now and those still inside their skip window.
func Partition[K comparable, T any](t *Tracker[K], items []T, key func(T) K, now time.Time) (active, skipped []T) {
	for _, item := range items {
		if t.Skipped(key(item), now) {
			skipped = append(skipped, item)
			continue
		}
		active = append(active, item)
	}
	return active, skipped
}

const (
	rateLimitBackoffFactor = 4
	maxRateLimitSkip       = 30 * time.Minute
)

// MarkRateLimited skips key at once. A rate limit is not retried first: the indexer has asked us
// to stop. The first skip lasts skipFor; each further rate limit in a row multiplies it by
// rateLimitBackoffFactor, up to maxRateLimitSkip. A success (MarkOK) resets the streak. Rate limits
// reported inside an existing skip window come from searches already running and are ignored.
func (t *Tracker[K]) MarkRateLimited(key K, now time.Time) {
	t.mu.Lock()
	defer t.mu.Unlock()
	h, ok := t.state[key]
	if !ok {
		h = &health{}
		t.state[key] = h
	}
	if now.Before(h.skipUntil) {
		return
	}
	d := t.skipFor
	for i := 0; i < h.rateLimitStreak && d < maxRateLimitSkip; i++ {
		d *= rateLimitBackoffFactor
	}
	if d > maxRateLimitSkip && t.skipFor <= maxRateLimitSkip {
		d = maxRateLimitSkip
	}
	h.rateLimitStreak++
	h.consecutiveFailures = 0
	h.skipUntil = now.Add(d)
}
