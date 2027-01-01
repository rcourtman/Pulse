package monitoring

import (
	"context"
	"reflect"
	"sync"
	"testing"
	"testing/synctest"
	"time"
)

func TestPlatformPollerLoopCancellationBoundaries(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, cancelAt string
		deadline       bool
		want           []string
	}{
		{name: "already canceled", cancelAt: "before"},
		{name: "already expired", deadline: true},
		{name: "during sync", cancelAt: "sync", want: []string{"sync"}},
		{name: "during poll", cancelAt: "poll", want: []string{"sync", "poll"}},
		{name: "during wait calculation", cancelAt: "wait", want: []string{"sync", "poll", "wait"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				ctx, cancel := context.WithCancel(t.Context())
				defer cancel()
				if tc.deadline {
					var expire context.CancelFunc
					ctx, expire = context.WithDeadline(ctx, time.Now().Add(-time.Second))
					defer expire()
				}
				if tc.cancelAt == "before" {
					cancel()
				}
				var mu sync.Mutex
				var cancelSlot context.CancelFunc
				var stopped chan struct{}
				var calls []string
				call := func(stage string) {
					calls = append(calls, stage)
					if stage == tc.cancelAt {
						cancel()
					}
				}
				startPollerLoop(ctx, &mu, &cancelSlot, &stopped,
					func() { call("sync") },
					func(context.Context) { call("poll") },
					func(time.Time) time.Duration {
						call("wait")
						return 0 // A ready timer must not win over cancellation.
					},
					nil,
				)
				select {
				case <-stopped:
				case <-time.After(time.Second):
					t.Fatal("canceled poller did not stop")
				}
				if !reflect.DeepEqual(calls, tc.want) {
					t.Fatalf("callbacks = %v; want %v", calls, tc.want)
				}
				mu.Lock()
				stillRunning := cancelSlot != nil
				mu.Unlock()
				if stillRunning {
					t.Fatal("completed loop retained its running marker")
				}
			})
		})
	}
}

func TestPlatformPollerLoopCadenceAndRestart(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		var mu sync.Mutex
		var cancelSlot context.CancelFunc
		var stopped chan struct{}
		// Run twice against the same lifecycle slots: a canceled old loop
		// must neither retain the start guard nor cancel its replacement.
		for run := 0; run < 2; run++ {
			ctx, cancel := context.WithCancel(t.Context())
			var calls []string
			var polls []time.Time
			started := time.Now()
			startPollerLoop(ctx, &mu, &cancelSlot, &stopped,
				func() { calls = append(calls, "sync") },
				func(context.Context) {
					calls = append(calls, "poll")
					polls = append(polls, time.Now())
					if len(polls) == 2 {
						cancel()
					}
				},
				func(time.Time) time.Duration {
					calls = append(calls, "wait")
					return time.Minute
				},
				nil,
			)
			// Starting an already running loop must not replace its lifetime.
			done := stopped
			unexpected := func() { panic("duplicate start ran a callback") }
			startPollerLoop(ctx, &mu, &cancelSlot, &stopped,
				unexpected, func(context.Context) { unexpected() },
				func(time.Time) time.Duration { unexpected(); return 0 },
				nil,
			)
			if stopped != done {
				t.Fatal("duplicate start replaced the active lifetime")
			}
			select {
			case <-done:
			case <-time.After(2 * time.Minute):
				cancel()
				t.Fatal("ordinary two-poll run did not finish")
			}
			cancel()
			want := []string{"sync", "poll", "wait", "sync", "poll"}
			if !reflect.DeepEqual(calls, want) {
				t.Fatalf("run %d callbacks = %v; want %v", run, calls, want)
			}
			if !polls[0].Equal(started) || polls[1].Sub(polls[0]) != time.Minute {
				t.Fatalf("run %d changed immediate/periodic cadence: %v", run, polls)
			}
		}
	})
}
