package handlers

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dx616b/musicx/internal/store"
	"github.com/dx616b/musicx/internal/transmission"
)

// Transmission ids are not stable across daemon restarts. A stored id that now belongs to another
// torrent must not leak that torrent's progress into the download row.
func TestSyncUsesInfoHashNotStoredTransmissionID(t *testing.T) {
	const mine = "1111111111111111111111111111111111111111"
	const other = "2222222222222222222222222222222222222222"

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Method string `json:"method"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		_ = json.NewEncoder(w).Encode(map[string]interface{}{
			"result": "success",
			"arguments": map[string]interface{}{"torrents": []interface{}{
				map[string]interface{}{"id": 7, "hashString": mine, "percentDone": 0.5, "status": 4},
				map[string]interface{}{"id": 99, "hashString": other, "percentDone": 1.0, "status": 6},
			}},
		})
	}))
	defer srv.Close()

	st, err := store.Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	// Stored id 99 is stale: today it belongs to the unrelated, finished torrent.
	row, err := st.CreateDownload("q", "mine", "magnet:?xt=urn:btih:"+mine, strings.ToUpper(mine), "idx", 99)
	if err != nil {
		t.Fatal(err)
	}

	a := &API{Store: st, Transmission: transmission.New(srv.URL, "", "")}
	live, ok := a.syncTransmissionProgress(context.Background())
	if !ok || len(live) != 2 {
		t.Fatalf("unexpected live map ok=%v %v", ok, live)
	}
	got, err := st.GetDownload(row.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.PercentDone != 50 || got.Status != "downloading" {
		t.Fatalf("row took progress from the wrong torrent: %v%% %s", got.PercentDone, got.Status)
	}
}
