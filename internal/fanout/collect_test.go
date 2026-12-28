package fanout

import (
	"testing"
	"time"
)

func TestCollectWaitsForAllWithoutCutoff(t *testing.T) {
	ch := make(chan Result[int], 2)
	go func() {
		ch <- Result[int]{Index: 0, Value: 1}
		time.Sleep(50 * time.Millisecond)
		ch <- Result[int]{Index: 1, Value: 2}
	}()
	values, answered := Collect(2, ch, 0)
	if !answered[0] || !answered[1] || values[0] != 1 || values[1] != 2 {
		t.Fatalf("expected both answers, got %v %v", values, answered)
	}
}

func TestCollectReturnsEarlyWithPartialAnswers(t *testing.T) {
	ch := make(chan Result[int], 2)
	ch <- Result[int]{Index: 0, Value: 7}
	start := time.Now()
	values, answered := Collect(2, ch, 30*time.Millisecond)
	if elapsed := time.Since(start); elapsed > time.Second {
		t.Fatalf("should return at the cutoff, took %v", elapsed)
	}
	if !answered[0] || answered[1] || values[0] != 7 {
		t.Fatalf("expected only index 0, got %v %v", values, answered)
	}
}

func TestCollectKeepsWaitingWhenNothingAnswered(t *testing.T) {
	ch := make(chan Result[int], 1)
	go func() {
		time.Sleep(80 * time.Millisecond)
		ch <- Result[int]{Index: 0, Value: 3}
	}()
	values, answered := Collect(1, ch, 20*time.Millisecond)
	if !answered[0] || values[0] != 3 {
		t.Fatalf("must not return empty before the first answer, got %v %v", values, answered)
	}
}

func TestEarlyReturnAfterFromEnv(t *testing.T) {
	t.Setenv("SEARCH_EARLY_RETURN_SECONDS", "5")
	if got := EarlyReturnAfter(); got != 5*time.Second {
		t.Fatalf("got %v", got)
	}
	t.Setenv("SEARCH_EARLY_RETURN_SECONDS", "0")
	if got := EarlyReturnAfter(); got != 0 {
		t.Fatalf("0 should disable early return, got %v", got)
	}
}
