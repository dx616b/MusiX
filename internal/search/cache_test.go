package search

import (
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestResultCacheSharesInflightAndCaches(t *testing.T) {
	var c resultCache
	var calls int32
	fn := func() ([]Result, error) {
		atomic.AddInt32(&calls, 1)
		time.Sleep(100 * time.Millisecond)
		return []Result{{Title: "x"}}, nil
	}

	var wg sync.WaitGroup
	for i := 0; i < 5; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := c.do("k", time.Minute, fn); err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	if _, err := c.do("k", time.Minute, fn); err != nil {
		t.Fatal(err)
	}
	if n := atomic.LoadInt32(&calls); n != 1 {
		t.Fatalf("expected 1 upstream call, got %d", n)
	}
}
