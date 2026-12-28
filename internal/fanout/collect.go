// Package fanout collects the answers of a parallel search: it waits for every indexer, or returns
// early once at least one has answered and the cutoff has passed.
package fanout

import (
	"os"
	"strconv"
	"strings"
	"time"
)

// Result is one indexer's answer, tagged with its position in the fan-out.
type Result[T any] struct {
	Index int
	Value T
}

// Collect reads up to n results from ch. It returns the values by index and which indexers answered.
// With early > 0, after that long it returns as soon as at least one indexer has answered. Until then
// it keeps waiting, so an empty result is never returned early.
func Collect[T any](n int, ch <-chan Result[T], early time.Duration) (values []T, answered []bool) {
	values = make([]T, n)
	answered = make([]bool, n)
	var cutoff <-chan time.Time
	if early > 0 {
		timer := time.NewTimer(early)
		defer timer.Stop()
		cutoff = timer.C
	}
	count := 0
	for count < n {
		select {
		case r := <-ch:
			if !answered[r.Index] {
				answered[r.Index] = true
				count++
			}
			values[r.Index] = r.Value
		case <-cutoff:
			cutoff = nil
			if count > 0 {
				return values, answered
			}
		}
	}
	return values, answered
}

// EarlyReturnAfter is how long a search waits for every indexer before returning with the ones that
// answered. Set SEARCH_EARLY_RETURN_SECONDS to change it; 0 waits for all indexers up to the search
// deadline.
func EarlyReturnAfter() time.Duration {
	const defaultSeconds = 10
	raw := strings.TrimSpace(os.Getenv("SEARCH_EARLY_RETURN_SECONDS"))
	if raw == "" {
		return defaultSeconds * time.Second
	}
	if n, err := strconv.Atoi(raw); err == nil && n >= 0 {
		return time.Duration(n) * time.Second
	}
	return defaultSeconds * time.Second
}
