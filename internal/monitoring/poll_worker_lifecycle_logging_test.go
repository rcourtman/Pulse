package monitoring

import (
	"context"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/pkg/proxmox"
	"github.com/rs/zerolog"
)

// Routine worker lifecycle logs must not be a prerequisite for collection or
// worker exit. Other diagnostics still flow, including logs from real polls.
func TestPollWorkerLifecycleDoesNotWaitForDebugSink(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		startLog, stopLog := make(chan struct{}), make(chan struct{})
		releaseStart := sync.OnceFunc(func() { close(startLog) })
		releaseStop := sync.OnceFunc(func() { close(stopLog) })
		defer setPackageTestLogOutput(t, pollRecoveryWriter(func(p []byte) (int, error) {
			switch {
			case strings.Contains(string(p), "task worker started"):
				<-startLog
			case strings.Contains(string(p), "task worker stopping"):
				<-stopLog
			}
			return len(p), nil
		}), zerolog.DebugLevel)()
		defer releaseStart()
		defer releaseStop()

		var reads atomic.Int32
		m := newScheduleFixture(ctx, false, func(context.Context) ([]proxmox.Node, error) {
			reads.Add(1)
			return []proxmox.Node{{Node: scheduleFixtureNode, Status: "online", Uptime: 36000}}, nil
		})
		m.poll(ctx, nil)
		done := make(chan struct{})
		go func() {
			defer close(done)
			m.taskWorker(ctx, 0)
		}()

		synctest.Wait()
		if got := reads.Load(); got != 1 {
			t.Errorf("ready provider reads while worker startup log is held = %d, want 1", got)
		}
		releaseStart() // Allow the before-control to exercise shutdown too.
		synctest.Wait()
		time.Sleep(scheduleFixtureCadence)
		synctest.Wait()
		if got := reads.Load(); got != 2 {
			t.Errorf("provider reads after one more ordinary interval = %d, want 2", got)
		}

		cancel()
		synctest.Wait()
		select {
		case <-done:
		default:
			t.Error("canceled worker did not exit while its shutdown log was held")
		}
		releaseStop()
		synctest.Wait()
	})
}
