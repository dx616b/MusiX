package indexerhealth

import (
	"context"
	"errors"
	"strings"
)

// FailureTag names the kind of failure for logs, so rate limits and outages are easy to tell apart.
func FailureTag(errSummary, prowlarrReason string) string {
	text := strings.ToLower(errSummary + " " + prowlarrReason)
	switch {
	case strings.Contains(text, "timed out"):
		return "timeout"
	case strings.Contains(text, "request limit") || strings.Contains(text, "429"):
		return "rate-limited"
	case strings.Contains(text, "unavailable"):
		return "unavailable"
	default:
		return "error"
	}
}

// IsCountedFailure reports whether a failed search should count against the indexer. Timeouts and
// cancellations don't: a slow search is not necessarily the indexer's fault.
func IsCountedFailure(err error) bool {
	if err == nil {
		return false
	}
	return !errors.Is(err, context.DeadlineExceeded) && !errors.Is(err, context.Canceled)
}

// SkippedNote names the indexers left out of a search, for a summary line.
func SkippedNote(names []string) string {
	if len(names) == 0 {
		return ""
	}
	return " (skipped after recent failures: " + strings.Join(names, ", ") + ")"
}

// PendingNote names the indexers a search returned without waiting for.
func PendingNote(names []string) string {
	if len(names) == 0 {
		return ""
	}
	return " (returned early, still pending: " + strings.Join(names, ", ") + ")"
}
