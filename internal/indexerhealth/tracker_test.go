package indexerhealth

import (
	"testing"
	"time"
)

func TestSkipsAfterThresholdAndRecoversAfterWindow(t *testing.T) {
	tr := NewTracker[string](3, 15*time.Minute)
	now := time.Now()
	tr.MarkFailed("a", now)
	tr.MarkFailed("a", now)
	if tr.Skipped("a", now) {
		t.Fatal("two failures should not skip")
	}
	tr.MarkFailed("a", now)
	if !tr.Skipped("a", now.Add(time.Minute)) {
		t.Fatal("third failure should skip for the window")
	}
	if tr.Skipped("a", now.Add(16*time.Minute)) {
		t.Fatal("skip should end after the window")
	}
}

func TestSuccessResetsCount(t *testing.T) {
	tr := NewTracker[string](3, time.Minute)
	now := time.Now()
	tr.MarkFailed("a", now)
	tr.MarkFailed("a", now)
	tr.MarkOK("a")
	tr.MarkFailed("a", now)
	tr.MarkFailed("a", now)
	if tr.Skipped("a", now) {
		t.Fatal("success should reset the failure count")
	}
}

func TestPartitionSplitsSkipped(t *testing.T) {
	tr := NewTracker[int](1, time.Minute)
	now := time.Now()
	tr.MarkFailed(2, now)
	active, skipped := Partition(tr, []int{1, 2, 3}, func(v int) int { return v }, now)
	if len(active) != 2 || len(skipped) != 1 || skipped[0] != 2 {
		t.Fatalf("unexpected partition active=%v skipped=%v", active, skipped)
	}
}

func TestRateLimitBackoffEscalatesAndResets(t *testing.T) {
	tr := NewTracker[string](3, 30*time.Second)
	now := time.Now()
	want := []time.Duration{30 * time.Second, 2 * time.Minute, 8 * time.Minute, 30 * time.Minute, 30 * time.Minute}
	for i, d := range want {
		tr.MarkRateLimited("a", now)
		if !tr.Skipped("a", now.Add(d-time.Second)) {
			t.Fatalf("step %d: should still be skipped just before %v", i, d)
		}
		if tr.Skipped("a", now.Add(d)) {
			t.Fatalf("step %d: should be allowed again at %v", i, d)
		}
		now = now.Add(d)
	}
	tr.MarkOK("a")
	tr.MarkRateLimited("a", now)
	if tr.Skipped("a", now.Add(30*time.Second)) {
		t.Fatal("success should reset the backoff to the first step")
	}
}

func TestRateLimitInsideSkipWindowDoesNotEscalate(t *testing.T) {
	tr := NewTracker[string](3, 30*time.Second)
	now := time.Now()
	tr.MarkRateLimited("a", now)
	tr.MarkRateLimited("a", now.Add(5*time.Second))
	if tr.Skipped("a", now.Add(30*time.Second)) {
		t.Fatal("late rate limit must not extend or escalate the window")
	}
}

func TestLateFailureInsideSkipWindowIsNotCounted(t *testing.T) {
	tr := NewTracker[string](3, 15*time.Minute)
	now := time.Now()
	for i := 0; i < 3; i++ {
		tr.MarkFailed("a", now)
	}
	later := now.Add(time.Minute)
	for i := 0; i < 5; i++ {
		tr.MarkFailed("a", later)
	}
	if !tr.Skipped("a", later) {
		t.Fatal("skip window must still be active")
	}
	if tr.Skipped("a", now.Add(16*time.Minute)) {
		t.Fatal("late failures must not extend the skip window")
	}
}
