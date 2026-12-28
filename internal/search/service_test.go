package search

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/dx616b/musicx/internal/jackett"
	"github.com/dx616b/musicx/internal/prowlarr"
)

func TestSearchSlowSourceDoesNotBlockOthers(t *testing.T) {
	t.Setenv("SEARCH_SOURCE_TIMEOUT_SECONDS", "1")

	fast := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`[{"title":"Artist - Album FLAC","size":100,"seeders":5,"infoHash":"aaaa","guid":"g1","indexer":"x"}]`))
	}))
	defer fast.Close()

	slow := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-r.Context().Done():
		case <-time.After(10 * time.Second):
		}
	}))
	defer slow.Close()

	svc := &Service{
		Prowlarr: prowlarr.New(fast.URL, "key", nil),
		Jackett:  jackett.New(slow.URL, "key", nil),
	}

	start := time.Now()
	if _, err := svc.Search(context.Background(), "artist album", false); err != nil {
		t.Fatal(err)
	}
	if elapsed := time.Since(start); elapsed > 3*time.Second {
		t.Fatalf("search took %v, expected slow source to time out near 1s", elapsed)
	}
}

func TestSearchDropsSameUploadWithDifferentGUIDs(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`[
			{"title":"Artist - Album FLAC","size":100,"seeders":5,"guid":"g1","indexer":"x"},
			{"title":"Artist - Album FLAC","size":100,"seeders":4,"guid":"g2","indexer":"x"},
			{"title":"Artist - Album FLAC","size":100,"seeders":3,"guid":"g3","indexer":"y"}]`))
	}))
	defer srv.Close()

	svc := &Service{Prowlarr: prowlarr.New(srv.URL, "key", nil)}
	res, err := svc.Search(context.Background(), "artist album", false)
	if err != nil {
		t.Fatal(err)
	}
	if len(res) != 2 {
		t.Fatalf("expected the duplicate from indexer x to be dropped, got %d results", len(res))
	}
}
