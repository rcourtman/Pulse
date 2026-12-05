package monitoring

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promhttp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestSchedulerScrapeShowsClaimOccupancy(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		oldCtx, retire := context.WithCancel(ctx)
		defer retire()
		limiter := newPollTaskWorkerLimiter(2)
		reg := prometheus.NewPedanticRegistry()
		metrics := newPollMetrics(reg)
		handler := promhttp.HandlerFor(reg, promhttp.HandlerOpts{})

		// Use real dispatchers sharing a two-slot process limit. The
		// runner that times out will not return until the fixture releases it.
		const budget = 10 * time.Second
		newMonitor := func(holds map[string]chan struct{}) *Monitor {
			m := &Monitor{
				taskQueue:   NewTaskQueue(),
				pollMetrics: metrics,
				pollTimeout: budget,
				pollProviders: map[InstanceType]PollProvider{
					InstanceTypePVE: pollProviderAdapter{
						instanceType: InstanceTypePVE,
						buildPollTask: func(_ *Monitor, name string) (PollTask, error) {
							return PollTask{Run: func(context.Context) { <-holds[name] }}, nil
						},
					},
				},
			}
			m.SetExecutor(nil)
			return m
		}
		holdOld, holdCurrent, holdWaiting := make(chan struct{}), make(chan struct{}), make(chan struct{})
		releaseOld := sync.OnceFunc(func() { close(holdOld) })
		releaseCurrent := sync.OnceFunc(func() { close(holdCurrent) })
		releaseWaiting := sync.OnceFunc(func() { close(holdWaiting) })
		defer releaseOld()
		defer releaseCurrent()
		defer releaseWaiting()
		old := newMonitor(map[string]chan struct{}{"old": holdOld})
		current := newMonitor(map[string]chan struct{}{"current": holdCurrent, "waiting": holdWaiting})
		schedule := func(m *Monitor, name string, at time.Time) {
			m.taskQueue.Upsert(ScheduledTask{
				InstanceType: InstanceTypePVE, InstanceName: name, NextRun: at, Interval: time.Hour,
			})
		}
		scrape := func(at string, runningWithin, runningOverdue, waitingWithin, waitingOverdue int, runningAge, waitingAge int) {
			t.Helper()
			r := httptest.NewRequest(http.MethodGet, "/metrics", nil)
			r.Header.Set("Accept", "text/plain; version=0.0.4")
			res := httptest.NewRecorder()
			handler.ServeHTTP(res, r)
			require.Equal(t, http.StatusOK, res.Code)
			fields := make(map[string]string)
			for line := range strings.SplitSeq(res.Body.String(), "\n") {
				if strings.HasPrefix(line, "pulse_scheduler_claimed_poll_") {
					key, value, _ := strings.Cut(line, " ")
					fields[key] = value
				}
			}
			t.Logf("%s: %v", at, fields)
			assert.Equal(t, map[string]string{
				`pulse_scheduler_claimed_poll_count{budget="within",stage="running"}`:           fmt.Sprint(runningWithin),
				`pulse_scheduler_claimed_poll_count{budget="overdue",stage="running"}`:          fmt.Sprint(runningOverdue),
				`pulse_scheduler_claimed_poll_count{budget="within",stage="waiting_for_slot"}`:  fmt.Sprint(waitingWithin),
				`pulse_scheduler_claimed_poll_count{budget="overdue",stage="waiting_for_slot"}`: fmt.Sprint(waitingOverdue),
				`pulse_scheduler_claimed_poll_overdue_seconds{stage="running"}`:                 fmt.Sprint(runningAge),
				`pulse_scheduler_claimed_poll_overdue_seconds{stage="waiting_for_slot"}`:        fmt.Sprint(waitingAge),
			}, fields, at)
		}

		scrape("idle", 0, 0, 0, 0, 0, 0)
		schedule(old, "old", time.Now())
		go old.dispatchTaskWorkers(oldCtx, limiter)
		synctest.Wait()
		time.Sleep(5 * time.Second)
		schedule(current, "current", time.Now().Add(-time.Second))
		schedule(current, "waiting", time.Now())
		schedule(current, "future", time.Now().Add(time.Hour))
		go current.dispatchTaskWorkers(ctx, limiter)
		synctest.Wait()
		time.Sleep(5 * time.Second)
		scrape("exactly at first worker budget", 2, 0, 1, 0, 0, 0)
		time.Sleep(time.Second)
		scrape("one overdue worker and one still within budget", 1, 1, 1, 0, 1, 0)

		old.taskQueue.Remove(InstanceTypePVE, "old")
		retire()
		time.Sleep(5 * time.Second)
		synctest.Wait()
		scrape("timed-out workers and waiter still outstanding after retirement", 0, 2, 0, 1, 6, 1)

		releaseOld()
		synctest.Wait()
		scrape("waiting poll admitted with its own running budget", 1, 1, 0, 0, 1, 0)
		releaseCurrent()
		releaseWaiting()
		synctest.Wait()
		scrape("all claims returned; queued work is not counted", 0, 0, 0, 0, 0, 0)
		_, queued := current.taskQueue.Get(InstanceTypePVE, "future")
		require.True(t, queued)
	})
}
