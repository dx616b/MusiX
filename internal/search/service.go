package search

import (
	"context"
	"errors"
	"os"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/dx616b/musicx/internal/jackett"
	log "github.com/dx616b/musicx/internal/log"
	"github.com/dx616b/musicx/internal/prowlarr"
)

// Service queries Prowlarr and Jackett for music torrents.
type Service struct {
	Prowlarr *prowlarr.Prowlarr
	Jackett  *jackett.Jackett

	cache resultCache
}

type Result struct {
	Title       string `json:"title"`
	Size        uint   `json:"size"`
	Seeders     uint   `json:"seeders"`
	Peers       uint   `json:"peers"`
	Indexer     string `json:"indexer"`
	MagnetURI   string `json:"magnetUri,omitempty"`
	InfoHash    string `json:"infoHash,omitempty"`
	DownloadURL string `json:"downloadUrl,omitempty"`
	GUID        string `json:"guid,omitempty"`
}

// sourceTimeout is a safety net per upstream source. Per-indexer timeouts and early return
// (see fanout) normally finish a search well before this.
func sourceTimeout() time.Duration {
	if raw := strings.TrimSpace(os.Getenv("SEARCH_SOURCE_TIMEOUT_SECONDS")); raw != "" {
		if n, err := strconv.Atoi(raw); err == nil && n > 0 {
			return time.Duration(n) * time.Second
		}
	}
	return 45 * time.Second
}

// Outcome is a search result set plus which indexers did not contribute.
type Outcome struct {
	Results []Result
	Pending []string // still running when the search returned early
	Failed  []string // failed or timed out
}

// Partial reports whether some indexers are missing from Results.
func (o Outcome) Partial() bool { return len(o.Pending)+len(o.Failed) > 0 }

func (s *Service) Search(ctx context.Context, query string, musicOnly bool) ([]Result, error) {
	o, err := s.SearchDetailed(ctx, query, musicOnly, true)
	return o.Results, err
}

// SearchDetailed is Search plus the names of indexers that were slow or failed.
// With relevantOnly, titles that do not contain every meaningful word of the query are dropped.
func (s *Service) SearchDetailed(ctx context.Context, query string, musicOnly, relevantOnly bool) (Outcome, error) {
	query = strings.TrimSpace(query)
	if query == "" {
		return Outcome{}, nil
	}

	return s.cache.do(cacheKey(query, musicOnly, relevantOnly), cacheTTL(), func() (Outcome, error) {
		return s.search(ctx, query, musicOnly, relevantOnly)
	})
}

func (s *Service) search(ctx context.Context, query string, musicOnly, relevantOnly bool) (Outcome, error) {
	var (
		mu      sync.Mutex
		pending []string
		failed  []string
		merged  []*prowlarr.Torrent
		wg      sync.WaitGroup
	)

	run := func(source string, fn func(context.Context) ([]*prowlarr.Torrent, error)) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			sctx, cancel := context.WithTimeout(ctx, sourceTimeout())
			defer cancel()
			started := time.Now()
			ts, err := fn(sctx)
			var pe *prowlarr.PartialError
			switch {
			case errors.As(err, &pe):
				mu.Lock()
				for _, n := range pe.Pending {
					pending = append(pending, source+": "+n)
				}
				for _, n := range pe.Failed {
					failed = append(failed, source+": "+n)
				}
				mu.Unlock()
			case err != nil:
				log.Warnf("search %s failed after %v: %v", source, time.Since(started).Round(time.Millisecond), err)
				mu.Lock()
				failed = append(failed, source)
				mu.Unlock()
				return
			}
			log.Debugf("search %s: %d results in %v", source, len(ts), time.Since(started).Round(time.Millisecond))
			if len(ts) == 0 {
				return
			}
			for _, t := range ts {
				if t != nil {
					t.Source = source
				}
			}
			mu.Lock()
			merged = append(merged, ts...)
			mu.Unlock()
		}()
	}

	if s.Prowlarr != nil {
		run("prowlarr", func(ctx context.Context) ([]*prowlarr.Torrent, error) {
			return s.Prowlarr.SearchTorrentsAllIndexers(ctx, query, musicOnly)
		})
	}
	if s.Jackett != nil {
		run("jackett", func(ctx context.Context) ([]*prowlarr.Torrent, error) {
			return s.Jackett.SearchTorrentsAllIndexers(ctx, query, musicOnly)
		})
	}
	wg.Wait()

	filtered := merged
	if relevantOnly {
		m := newTitleMatcher(query)
		kept := make([]*prowlarr.Torrent, 0, len(filtered))
		for _, t := range filtered {
			if t != nil && m.Matches(t.Title) {
				kept = append(kept, t)
			}
		}
		if dropped := len(filtered) - len(kept); dropped > 0 {
			log.Debugf("search '%s': dropped %d unrelated results", query, dropped)
		}
		filtered = kept
	}
	if musicOnly {
		categorized := map[string]bool{
			"prowlarr": s.Prowlarr != nil && len(s.Prowlarr.MusicCategories()) > 0,
			"jackett":  s.Jackett != nil && len(s.Jackett.MusicCategories()) > 0,
		}
		filtered = FilterMusicTorrents(filtered, categorized)
	}
	matcher := newTitleMatcher(query)
	tiers := make(map[*prowlarr.Torrent]int, len(filtered))
	for _, t := range filtered {
		tiers[t] = matcher.Tier(t.Title)
	}
	sort.SliceStable(filtered, func(i, j int) bool {
		if ti, tj := tiers[filtered[i]], tiers[filtered[j]]; ti != tj {
			return ti > tj
		}
		if filtered[i].Seeders != filtered[j].Seeders {
			return filtered[i].Seeders > filtered[j].Seeders
		}
		return filtered[i].Size > filtered[j].Size
	})

	out := make([]Result, 0, len(filtered))
	seen := make(map[string]struct{})
	for _, t := range filtered {
		key := t.InfoHash
		if key == "" {
			key = t.Guid
		}
		if key == "" {
			key = t.Title
		}
		if _, ok := seen[key]; ok {
			continue
		}
		// The same upload often shows up twice from one indexer with different GUIDs.
		alt := "ts:" + strings.ToLower(t.IndexerName) + "|" + strings.ToLower(t.Title) + "|" + strconv.FormatUint(uint64(t.Size), 10)
		if _, ok := seen[alt]; ok {
			continue
		}
		seen[key] = struct{}{}
		seen[alt] = struct{}{}
		out = append(out, Result{
			Title:       t.Title,
			Size:        t.Size,
			Seeders:     t.Seeders,
			Peers:       t.Peers,
			Indexer:     t.IndexerName,
			MagnetURI:   t.MagnetUri,
			InfoHash:    t.InfoHash,
			DownloadURL: t.Link,
			GUID:        t.Guid,
		})
	}
	return Outcome{Results: out, Pending: pending, Failed: failed}, nil
}
