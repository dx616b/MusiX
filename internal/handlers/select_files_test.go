package handlers

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/dx616b/musicx/internal/transmission"
)

func TestSelectFilesWhenReady(t *testing.T) {
	var mu sync.Mutex
	var methods []string
	var setArgs map[string]interface{}
	gets := 0

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Method    string                 `json:"method"`
			Arguments map[string]interface{} `json:"arguments"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		mu.Lock()
		methods = append(methods, req.Method)
		resp := map[string]interface{}{"result": "success", "arguments": map[string]interface{}{}}
		switch req.Method {
		case "torrent-get":
			gets++
			files := []interface{}{}
			if gets > 1 {
				files = []interface{}{map[string]interface{}{}, map[string]interface{}{}, map[string]interface{}{}, map[string]interface{}{}}
			}
			resp["arguments"] = map[string]interface{}{"torrents": []interface{}{map[string]interface{}{"id": 5, "files": files}}}
		case "torrent-set":
			setArgs = req.Arguments
		}
		mu.Unlock()
		_ = json.NewEncoder(w).Encode(resp)
	}))
	defer srv.Close()

	a := &API{Transmission: transmission.New(srv.URL, "", "")}
	a.preparing.Store("abc", struct{}{})
	done := make(chan struct{})
	go func() { a.selectFilesWhenReady("abc", []int{1, 3, 3, 99}); close(done) }()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("selectFilesWhenReady did not finish")
	}

	mu.Lock()
	defer mu.Unlock()
	if setArgs == nil {
		t.Fatalf("torrent-set not called; methods=%v", methods)
	}
	wanted, _ := setArgs["files-wanted"].([]interface{})
	unwanted, _ := setArgs["files-unwanted"].([]interface{})
	if len(wanted) != 2 || len(unwanted) != 2 {
		t.Fatalf("wanted=%v unwanted=%v", wanted, unwanted)
	}
	if methods[len(methods)-1] != "torrent-start" {
		t.Fatalf("torrent must be started last, got %v", methods)
	}
	if _, still := a.preparing.Load("abc"); still {
		t.Fatal("preparing flag should be cleared")
	}
}
