package jackett

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/url"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/dx616b/musicx/internal/fanout"
	"github.com/dx616b/musicx/internal/indexerhealth"
	log "github.com/dx616b/musicx/internal/log"
	"github.com/dx616b/musicx/internal/prowlarr"
)

const (
	perIndexerConcurrency = 32
	indexerListTTL        = 5 * time.Minute
)

var (
	// recentIndexerFailures skips Jackett indexers that failed several searches in a row.
	recentIndexerFailures = indexerhealth.NewTracker[string](3, 30*time.Second)

	errIndexerListUnavailable = errors.New("jackett indexer list unavailable")

	torznabErrorDescription = regexp.MustCompile(`<error[^>]*description="([^"]*)"`)
)

func indexerTimeout() time.Duration {
	if n, err := strconv.Atoi(strings.TrimSpace(os.Getenv("SEARCH_INDEXER_TIMEOUT_SECONDS"))); err == nil && n > 0 {
		return time.Duration(n) * time.Second
	}
	return 20 * time.Second
}

func (j *Jackett) cachedIndexers(ctx context.Context) ([]IndexerSummary, error) {
	j.listMu.Lock()
	if j.listCache != nil && time.Since(j.listFetched) < indexerListTTL {
		list := j.listCache
		j.listMu.Unlock()
		return list, nil
	}
	j.listMu.Unlock()

	list, err := j.ListIndexers(ctx, true)
	if err != nil {
		return nil, err
	}
	j.listMu.Lock()
	j.listCache = list
	j.listFetched = time.Now()
	j.listMu.Unlock()
	return list, nil
}

// searchPerIndexer queries each configured Jackett indexer on its own and merges what returns.
// One slow indexer only loses its own results. Returns early per fanout.EarlyReturnAfter.
func (j *Jackett) searchPerIndexer(ctx context.Context, q string, musicOnly bool) ([]*prowlarr.Torrent, error) {
	if j == nil || j.client == nil {
		return nil, errors.New("jackett client is nil")
	}
	if ctx == nil {
		ctx = context.Background()
	}
	indexers, err := j.cachedIndexers(ctx)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", errIndexerListUnavailable, err)
	}
	if len(indexers) == 0 {
		return nil, fmt.Errorf("%w: no configured indexers", errIndexerListUnavailable)
	}

	now := time.Now()
	active, skippedIdx := indexerhealth.Split(indexers, func(ix IndexerSummary) bool {
		return recentIndexerFailures.Skipped(ix.ID, now)
	})
	var skipped []string
	for _, ix := range skippedIdx {
		skipped = append(skipped, ix.Name)
	}

	var categories []string
	if musicOnly {
		categories = j.musicCategories
	}

	j.ensureIndexerNameMap(ctx)
	started := time.Now()
	outcomes := fanout.Run(ctx, len(active), perIndexerConcurrency, indexerTimeout(), fanout.EarlyReturnAfter(),
		func(callCtx context.Context, i int) ([]*prowlarr.Torrent, error) {
			return j.searchOneIndexer(callCtx, active[i], q, categories)
		})

	var out []*prowlarr.Torrent
	var pending, failedNames []string
	answered, failed := 0, 0
	for i, o := range outcomes {
		ix := active[i]
		if !o.Answered {
			pending = append(pending, ix.Name)
			continue
		}
		answered++
		tag := ""
		if o.Err != nil {
			failed++
			failedNames = append(failedNames, ix.Name)
			summary := summarizeSearchError(o.Err)
			tag = indexerhealth.FailureTag(summary, "")
			log.Warnf("Jackett: search on %s failed [%s]: %s", ix.Name, tag, summary)
		}
		recentIndexerFailures.Observe(ix.ID, o.Err, tag, ctx.Err() == nil, now)
		if o.Err == nil {
			out = append(out, o.Value...)
		}
	}
	log.Infof("Jackett: search '%s' in %v - %d torrents from %d/%d indexers%s%s",
		truncateForLog(q, 120), time.Since(started).Round(time.Millisecond), len(out), answered-failed, len(active),
		indexerhealth.SkippedNote(skipped), indexerhealth.PendingNote(pending))

	if answered > 0 && failed == answered {
		return nil, fmt.Errorf("search failed on all %d jackett indexers", failed)
	}
	if len(pending) > 0 || failed > 0 {
		return out, &prowlarr.PartialError{Pending: pending, Failed: failedNames}
	}
	return out, nil
}

func (j *Jackett) searchOneIndexer(ctx context.Context, ix IndexerSummary, q string, categories []string) ([]*prowlarr.Torrent, error) {
	params := url.Values{}
	params.Set("t", "search")
	params.Set("q", q)
	params.Set("apikey", j.apiKey)
	params.Set("offset", "0")
	params.Set("limit", "1000")
	params.Set("extended", "1")
	for _, c := range categories {
		if c = strings.TrimSpace(c); c != "" {
			params.Add("cat", c)
		}
	}

	path := "/api/v2.0/indexers/" + url.PathEscape(ix.ID) + "/results/torznab/"
	resp, err := j.client.R().SetContext(ctx).SetQueryParamsFromValues(params).Get(path)
	if err != nil {
		return nil, err
	}
	body := resp.Body()
	if resp.IsError() {
		return nil, fmt.Errorf("HTTP %d: %s", resp.StatusCode(), torznabErrorText(string(body)))
	}
	if bytes.Contains(body, []byte("<error")) {
		return nil, fmt.Errorf("torznab error: %s", torznabErrorText(string(body)))
	}

	torrents, err := parseTorznabRSS(bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	for _, t := range torrents {
		if strings.TrimSpace(t.IndexerName) == "" {
			t.IndexerName = ix.Name
		}
	}
	j.applyIndexerNameMapToTorrents(torrents)
	return torrents, nil
}

func torznabErrorText(body string) string {
	if m := torznabErrorDescription.FindStringSubmatch(body); len(m) == 2 {
		return truncateForLog(m[1], 160)
	}
	return truncateForLog(strings.TrimSpace(strings.SplitN(body, "\n", 2)[0]), 160)
}

func summarizeSearchError(err error) string {
	switch {
	case errors.Is(err, context.DeadlineExceeded):
		return "timed out"
	case errors.Is(err, context.Canceled):
		return "canceled"
	}
	return truncateForLog(strings.TrimSpace(strings.SplitN(err.Error(), "\n", 2)[0]), 160)
}
