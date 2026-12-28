package fanout

import (
	"context"
	"time"
)

// Outcome is one item's result in a fan-out. Answered is false when the fan-out returned early
// without waiting for the item.
type Outcome[T any] struct {
	Value    T
	Err      error
	Answered bool
}

type item[T any] struct {
	value T
	err   error
}

// Run calls work once per index, with at most concurrency calls in flight and timeout per call. It
// returns once every call has answered, or early per Collect. Calls still running at that point are
// cancelled and reported as not answered.
func Run[T any](parent context.Context, n, concurrency int, timeout, early time.Duration, work func(ctx context.Context, i int) (T, error)) []Outcome[T] {
	ctx, cancel := context.WithCancel(parent)
	defer cancel()
	done := make(chan Result[item[T]], n)
	sem := make(chan struct{}, concurrency)
	for i := 0; i < n; i++ {
		go func(i int) {
			sem <- struct{}{}
			defer func() { <-sem }()
			callCtx, cancelCall := context.WithTimeout(ctx, timeout)
			defer cancelCall()
			v, err := work(callCtx, i)
			done <- Result[item[T]]{Index: i, Value: item[T]{value: v, err: err}}
		}(i)
	}
	values, answered := Collect(n, done, early)
	out := make([]Outcome[T], n)
	for i := range out {
		out[i] = Outcome[T]{Value: values[i].value, Err: values[i].err, Answered: answered[i]}
	}
	return out
}
