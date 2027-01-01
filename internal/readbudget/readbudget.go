// Package readbudget keeps one unresponsive part of a server from using up the
// time a poll has for all the others.
package readbudget

import (
	"context"
	"sync"
	"time"
)

// Each calls read for 0 to n-1 and returns when every call has returned.
//
// It reads one part at a time, like a plain loop. When a part is slow, the next
// one starts while the slow one keeps waiting for its answer, so nothing loses
// its chance and nothing holds up the rest. How long that takes depends on the
// time there is: all parts are to be started within half of it.
//
// Only once all are started do late answers meet a limit: half of the time has
// to be left for whatever the poll does next or, later on, half of what
// remains. Their context then ends. Without a deadline there is no such limit.
//
// Calls can overlap, so each must write only to its own result.
func Each(ctx context.Context, n int, read func(ctx context.Context, i int)) {
	const defaultTime = 2 * time.Minute
	readCtx, cancel := context.WithCancel(ctx)
	defer cancel()

	deadline, limited := ctx.Deadline()
	if !limited {
		deadline = time.Now().Add(defaultTime)
	}
	half := time.Now().Add(time.Until(deadline) / 2)
	longestWait := time.Until(half) / 12

	var wg sync.WaitGroup
	var panicOnce sync.Once
	var panicked any
	for i := range n {
		answered := make(chan struct{})
		wg.Add(1)
		go func() {
			defer wg.Done()
			defer close(answered)
			// The caller's recovery must see a panic, as without goroutines.
			defer func() {
				if r := recover(); r != nil {
					panicOnce.Do(func() { panicked = r })
				}
			}()
			read(readCtx, i)
		}()
		if i == n-1 {
			break
		}
		wait := time.NewTimer(min(longestWait, time.Until(half)/time.Duration(n-i)))
		select {
		case <-answered:
		case <-wait.C:
		}
		wait.Stop()
	}

	if limited {
		if rest := time.Now().Add(time.Until(deadline) / 2); rest.After(half) {
			half = rest
		}
		limit := time.AfterFunc(time.Until(half), cancel)
		defer limit.Stop()
	}
	wg.Wait()
	if panicked != nil {
		panic(panicked)
	}
}
