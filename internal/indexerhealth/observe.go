package indexerhealth

import "time"

// Observe records one search outcome for key. A success clears the count. A failure counts unless the
// search itself ended (searchAlive false): a search that ran out of time says nothing about the indexer.
// A rate limit skips at once; any other counted failure counts toward the threshold.
func (t *Tracker[K]) Observe(key K, err error, tag string, searchAlive bool, now time.Time) {
	if err == nil {
		t.MarkOK(key)
		return
	}
	if !searchAlive || !IsCountedFailure(err) {
		return
	}
	if tag == "rate-limited" {
		t.MarkRateLimited(key, now)
		return
	}
	t.MarkFailed(key, now)
}

// Split divides items into those to query and those to leave out, using skip for each item. If every
// item would be left out, nothing is left out: a search always has something to query.
func Split[T any](items []T, skip func(T) bool) (active []T, skipped []T) {
	for _, item := range items {
		if skip(item) {
			skipped = append(skipped, item)
			continue
		}
		active = append(active, item)
	}
	if len(active) == 0 {
		return items, nil
	}
	return active, skipped
}
