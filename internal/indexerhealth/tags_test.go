package indexerhealth

import (
	"context"
	"errors"
	"testing"
)

func TestFailureTag(t *testing.T) {
	cases := []struct {
		summary, reason, want string
	}{
		{"timed out", "", "timeout"},
		{"HTTP 429: too many", "", "rate-limited"},
		{"HTTP 400: Search failed due to all selected indexers being unavailable", "Request Limit reached for Magnet Cat", "rate-limited"},
		{"HTTP 400: Search failed due to all selected indexers being unavailable", "", "unavailable"},
		{"connection refused", "", "error"},
	}
	for _, c := range cases {
		if got := FailureTag(c.summary, c.reason); got != c.want {
			t.Errorf("FailureTag(%q, %q) = %q, want %q", c.summary, c.reason, got, c.want)
		}
	}
	if IsCountedFailure(context.DeadlineExceeded) || !IsCountedFailure(errors.New("x")) {
		t.Fatal("failure counting sanity check failed")
	}
}

func TestSplitLeavesOutSkippedButNeverEverything(t *testing.T) {
	items := []string{"a", "b", "c"}
	active, skipped := Split(items, func(s string) bool { return s == "b" })
	if len(active) != 2 || len(skipped) != 1 || skipped[0] != "b" {
		t.Fatalf("unexpected split %v %v", active, skipped)
	}
	active, skipped = Split(items, func(string) bool { return true })
	if len(active) != 3 || skipped != nil {
		t.Fatalf("when everything is skipped nothing must be left out, got %v %v", active, skipped)
	}
}
