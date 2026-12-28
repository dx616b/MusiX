package prowlarr

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestPerIndexerSlowIndexerDoesNotBlockOthers(t *testing.T) {
	t.Setenv("SEARCH_EARLY_RETURN_SECONDS", "1")
	t.Setenv("SEARCH_INDEXER_TIMEOUT_SECONDS", "5")

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/v1/indexer":
			_, _ = w.Write([]byte(`[{"id":1,"name":"fast","enable":true},{"id":2,"name":"slow","enable":true}]`))
		case "/api/v1/search":
			if r.URL.Query().Get("indexerIds") == "2" {
				select {
				case <-r.Context().Done():
				case <-time.After(10 * time.Second):
				}
				return
			}
			_, _ = w.Write([]byte(`[{"title":"Artist - Album","size":1,"seeders":3,"infoHash":"aa","guid":"g"}]`))
		}
	}))
	defer srv.Close()

	p := New(srv.URL, "key", nil)
	start := time.Now()
	res, err := p.SearchTorrentsAllIndexers(context.Background(), "artist", false)
	var pe *PartialError
	if !errors.As(err, &pe) {
		t.Fatalf("expected PartialError, got %v", err)
	}
	if len(pe.Pending) != 1 || pe.Pending[0] != "slow" {
		t.Fatalf("expected slow indexer pending, got %+v", pe)
	}
	if len(res) != 1 {
		t.Fatalf("expected 1 result from fast indexer, got %d", len(res))
	}
	if elapsed := time.Since(start); elapsed > 4*time.Second {
		t.Fatalf("took %v, expected return near the 1s early cutoff", elapsed)
	}
}
