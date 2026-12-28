package fanout

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestRunReturnsEveryOutcomeWithoutCutoff(t *testing.T) {
	out := Run(context.Background(), 3, 2, time.Second, 0, func(_ context.Context, i int) (int, error) {
		if i == 1 {
			return 0, errors.New("boom")
		}
		return i * 10, nil
	})
	if len(out) != 3 || !out[0].Answered || out[0].Value != 0 || out[2].Value != 20 || out[1].Err == nil {
		t.Fatalf("unexpected outcomes %+v", out)
	}
}

func TestRunReturnsEarlyAndMarksStragglers(t *testing.T) {
	out := Run(context.Background(), 2, 2, time.Second, 30*time.Millisecond, func(ctx context.Context, i int) (int, error) {
		if i == 1 {
			<-ctx.Done()
			return 0, ctx.Err()
		}
		return 7, nil
	})
	if !out[0].Answered || out[0].Value != 7 || out[1].Answered {
		t.Fatalf("expected index 0 answered and index 1 pending, got %+v", out)
	}
}

func TestRunRespectsPerCallTimeout(t *testing.T) {
	out := Run(context.Background(), 1, 1, 20*time.Millisecond, 0, func(ctx context.Context, _ int) (int, error) {
		<-ctx.Done()
		return 0, ctx.Err()
	})
	if !out[0].Answered || !errors.Is(out[0].Err, context.DeadlineExceeded) {
		t.Fatalf("expected a timeout error, got %+v", out[0])
	}
}
