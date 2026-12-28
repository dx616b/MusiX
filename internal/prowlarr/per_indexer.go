package prowlarr

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/dx616b/musicx/internal/fanout"
	"github.com/dx616b/musicx/internal/indexerhealth"
	log "github.com/dx616b/musicx/internal/log"
)

const (
	perIndexerConcurrency = 32
	indexerListTTL        = 5 * time.Minute
)

// recentIndexerFailures skips Prowlarr indexers that failed several searches in a row.
var recentIndexerFailures = indexerhealth.NewTracker[int](3, 30*time.Second)

// PartialError accompanies usable results when some indexers were slow or failed.
// Callers should use the results but avoid caching them.
type PartialError struct {
	Pending []string
	Failed  []string
}

func (e *PartialError) Error() string {
	return fmt.Sprintf("partial results: %d indexers pending, %d failed", len(e.Pending), len(e.Failed))
}

func indexerTimeout() time.Duration {
	if n, err := strconv.Atoi(strings.TrimSpace(os.Getenv("SEARCH_INDEXER_TIMEOUT_SECONDS"))); err == nil && n > 0 {
		return time.Duration(n) * time.Second
	}
	return 20 * time.Second
}

func (j *Prowlarr) cachedIndexers(ctx context.Context) ([]*Indexer, error) {
	j.idxMu.Lock()
	if j.idxList != nil && time.Since(j.idxFetched) < indexerListTTL {
		list := j.idxList
		j.idxMu.Unlock()
		return list, nil
	}
	j.idxMu.Unlock()

	list, err := j.GetAllIndexers(ctx)
	if err != nil {
		return nil, err
	}
	j.idxMu.Lock()
	j.idxList = list
	j.idxFetched = time.Now()
	j.idxMu.Unlock()
	return list, nil
}

// searchPerIndexer queries each enabled indexer separately, so one slow indexer only loses its own
// results. It returns early once at least one indexer answered and the early-return cutoff passed.
// Falls back to a single aggregate request when the indexer list is unavailable.
func (j *Prowlarr) searchPerIndexer(ctx context.Context, name string, musicOnly bool) ([]*Torrent, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	indexers, err := j.cachedIndexers(ctx)
	if err != nil {
		log.Warnf("Prowlarr: could not list indexers, using single aggregate request: %v", err)
		return j.searchAggregate(ctx, name, musicOnly)
	}
	enabled := make([]*Indexer, 0, len(indexers))
	for _, idx := range indexers {
		if idx != nil && idx.Enable {
			enabled = append(enabled, idx)
		}
	}
	if len(enabled) == 0 {
		return j.searchAggregate(ctx, name, musicOnly)
	}

	now := time.Now()
	active, skippedIdx := indexerhealth.Split(enabled, func(idx *Indexer) bool {
		return recentIndexerFailures.Skipped(idx.ID, now)
	})
	var skipped []string
	for _, idx := range skippedIdx {
		skipped = append(skipped, idx.Name)
	}

	started := time.Now()
	outcomes := fanout.Run(ctx, len(active), perIndexerConcurrency, indexerTimeout(), fanout.EarlyReturnAfter(),
		func(callCtx context.Context, i int) ([]*Torrent, error) {
			return j.searchIndexer(callCtx, active[i], name, musicOnly)
		})

	var out []*Torrent
	var pending, failedNames []string
	answered, failed := 0, 0
	for i, o := range outcomes {
		idx := active[i]
		if !o.Answered {
			pending = append(pending, idx.Name)
			continue
		}
		answered++
		tag := ""
		if o.Err != nil {
			failed++
			failedNames = append(failedNames, idx.Name)
			summary := summarizeError(o.Err)
			tag = indexerhealth.FailureTag(summary, "")
			log.Warnf("Prowlarr: search on %s failed [%s]: %s", idx.Name, tag, summary)
		}
		recentIndexerFailures.Observe(idx.ID, o.Err, tag, ctx.Err() == nil, now)
		if o.Err == nil {
			out = append(out, o.Value...)
		}
	}
	log.Infof("Prowlarr: search '%s' in %v - %d torrents from %d/%d indexers%s%s",
		name, time.Since(started).Round(time.Millisecond), len(out), answered-failed, len(active),
		indexerhealth.SkippedNote(skipped), indexerhealth.PendingNote(pending))

	if answered > 0 && failed == answered {
		return nil, fmt.Errorf("search failed on all %d indexers", failed)
	}
	if len(pending) > 0 || failed > 0 {
		return out, &PartialError{Pending: pending, Failed: failedNames}
	}
	return out, nil
}

func (j *Prowlarr) searchIndexer(ctx context.Context, idx *Indexer, name string, musicOnly bool) ([]*Torrent, error) {
	result := []*Torrent{}
	req := j.restyR(ctx).
		SetQueryParam("query", name).
		SetQueryParam("limit", strconv.Itoa(searchLimit())).
		SetQueryParam("indexerIds", strconv.Itoa(idx.ID)).
		SetResult(&result)
	if musicOnly {
		if len(j.musicCategories) > 0 {
			req = req.SetQueryParam("categories", strings.Join(j.musicCategories, ","))
		} else {
			req = req.SetQueryParam("type", "music")
		}
	}
	resp, err := req.Get("/api/v1/search")
	if err != nil {
		return nil, err
	}
	if resp.IsError() {
		return nil, fmt.Errorf("HTTP %d: %s", resp.StatusCode(), errorMessage(resp.Body()))
	}
	for _, t := range result {
		normaliseTorrent(t, j.apiURL)
	}
	return result, nil
}

func errorMessage(body []byte) string {
	var parsed struct {
		Message string `json:"message"`
	}
	if err := json.Unmarshal(body, &parsed); err == nil && parsed.Message != "" {
		return truncate(parsed.Message)
	}
	return truncate(strings.TrimSpace(strings.SplitN(string(body), "\n", 2)[0]))
}

func summarizeError(err error) string {
	switch {
	case isDeadline(err):
		return "timed out"
	case isCanceled(err):
		return "canceled"
	}
	return truncate(strings.TrimSpace(strings.SplitN(err.Error(), "\n", 2)[0]))
}

func truncate(s string) string {
	if len(s) <= 160 {
		return s
	}
	return s[:160] + "..."
}

func isDeadline(err error) bool { return errors.Is(err, context.DeadlineExceeded) }
func isCanceled(err error) bool { return errors.Is(err, context.Canceled) }
