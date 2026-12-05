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
			providers := make(map[InstanceType]PollProvider)
			for _, kind := range []InstanceType{InstanceTypePVE, InstanceTypePBS, InstanceTypePMG} {
				providers[kind] = pollProviderAdapter{
					instanceType: kind,
					buildPollTask: func(_ *Monitor, name string) (PollTask, error) {
						return PollTask{Run: func(context.Context) { <-holds[name] }}, nil
					},
				}
			}
			m := &Monitor{
				taskQueue:     NewTaskQueue(),
				pollMetrics:   metrics,
				pollTimeout:   budget,
				pollProviders: providers,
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
		schedule := func(m *Monitor, kind InstanceType, name string, at time.Time) {
			m.taskQueue.Upsert(ScheduledTask{
				InstanceType: kind, InstanceName: name, NextRun: at, Interval: time.Hour,
			})
		}
		type bucket struct{ provider, stage, budget string }
		veWithin := bucket{"pve", "running", "within"}
		veLate := bucket{"pve", "running", "overdue"}
		pbsWithin := bucket{"pbs", "running", "within"}
		pbsLate := bucket{"pbs", "running", "overdue"}
		pmgWaiting := bucket{"pmg", "waiting_for_slot", "within"}
		pmgWaitingLate := bucket{"pmg", "waiting_for_slot", "overdue"}
		pmgWithin := bucket{"pmg", "running", "within"}
		scrape := func(at string, runningWithin, runningOverdue, waitingWithin, waitingOverdue int, runningAge, waitingAge int, occupied ...bucket) {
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
			want := map[string]string{
				`pulse_scheduler_claimed_poll_count{budget="within",stage="running"}`:           fmt.Sprint(runningWithin),
				`pulse_scheduler_claimed_poll_count{budget="overdue",stage="running"}`:          fmt.Sprint(runningOverdue),
				`pulse_scheduler_claimed_poll_count{budget="within",stage="waiting_for_slot"}`:  fmt.Sprint(waitingWithin),
				`pulse_scheduler_claimed_poll_count{budget="overdue",stage="waiting_for_slot"}`: fmt.Sprint(waitingOverdue),
				`pulse_scheduler_claimed_poll_overdue_seconds{stage="running"}`:                 fmt.Sprint(runningAge),
				`pulse_scheduler_claimed_poll_overdue_seconds{stage="waiting_for_slot"}`:        fmt.Sprint(waitingAge),
			}
			for _, provider := range []string{"pve", "pbs", "pmg", "availability", "unknown"} {
				for _, stage := range []string{"waiting_for_slot", "running"} {
					for _, budget := range []string{"within", "overdue"} {
						want[fmt.Sprintf(`pulse_scheduler_claimed_poll_count_by_type{budget=%q,instance_type=%q,stage=%q}`, budget, provider, stage)] = "0"
					}
				}
			}
			for _, b := range occupied {
				want[fmt.Sprintf(`pulse_scheduler_claimed_poll_count_by_type{budget=%q,instance_type=%q,stage=%q}`, b.budget, b.provider, b.stage)] = "1"
			}
			assert.Equal(t, want, fields, at)
		}

		scrape("idle", 0, 0, 0, 0, 0, 0)
		schedule(old, InstanceTypePVE, "old", time.Now())
		go old.dispatchTaskWorkers(oldCtx, limiter)
		synctest.Wait()
		time.Sleep(5 * time.Second)
		schedule(current, InstanceTypePBS, "current", time.Now().Add(-time.Second))
		schedule(current, InstanceTypePMG, "waiting", time.Now())
		schedule(current, InstanceTypePVE, "future", time.Now().Add(time.Hour))
		go current.dispatchTaskWorkers(ctx, limiter)
		synctest.Wait()
		time.Sleep(5 * time.Second)
		scrape("exactly at first worker budget", 2, 0, 1, 0, 0, 0, veWithin, pbsWithin, pmgWaiting)
		time.Sleep(time.Second)
		scrape("one overdue worker and one still within budget", 1, 1, 1, 0, 1, 0, veLate, pbsWithin, pmgWaiting)

		old.taskQueue.Remove(InstanceTypePVE, "old")
		retire()
		time.Sleep(5 * time.Second)
		synctest.Wait()
		scrape("timed-out workers and waiter still outstanding after retirement", 0, 2, 0, 1, 6, 1, veLate, pbsLate, pmgWaitingLate)

		releaseOld()
		synctest.Wait()
		scrape("waiting poll admitted with its own running budget", 1, 1, 0, 0, 1, 0, pbsLate, pmgWithin)
		releaseCurrent()
		releaseWaiting()
		synctest.Wait()
		scrape("all claims returned; queued work is not counted", 0, 0, 0, 0, 0, 0)
		_, queued := current.taskQueue.Get(InstanceTypePVE, "future")
		require.True(t, queued)
	})
}

func TestSchedulerScrapeBoundsClaimProviderLabels(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		reg := prometheus.NewPedanticRegistry()
		const kind InstanceType = "noncanonical-provider-fixture"
		hold := make(chan struct{})
		release := sync.OnceFunc(func() { close(hold) })
		defer release()
		m := &Monitor{
			taskQueue:   NewTaskQueue(),
			pollMetrics: newPollMetrics(reg),
			pollProviders: map[InstanceType]PollProvider{
				kind: pollProviderAdapter{
					instanceType: kind,
					buildPollTask: func(_ *Monitor, _ string) (PollTask, error) {
						return PollTask{Run: func(context.Context) { <-hold }}, nil
					},
				},
			},
		}
		m.SetExecutor(nil)
		m.taskQueue.Upsert(ScheduledTask{
			InstanceType: kind, InstanceName: "connection-fixture", NextRun: time.Now(), Interval: time.Hour,
		})
		go m.taskWorker(ctx, 0)
		synctest.Wait()

		check := func(want string) {
			t.Helper()
			res := httptest.NewRecorder()
			promhttp.HandlerFor(reg, promhttp.HandlerOpts{}).ServeHTTP(res, httptest.NewRequest(http.MethodGet, "/metrics", nil))
			require.Equal(t, http.StatusOK, res.Code)
			found := false
			for line := range strings.SplitSeq(res.Body.String(), "\n") {
				if !strings.HasPrefix(line, "pulse_scheduler_claimed_poll_count_by_type{") {
					continue
				}
				assert.NotContains(t, line, string(kind))
				assert.NotContains(t, line, "connection-fixture")
				if strings.HasPrefix(line, `pulse_scheduler_claimed_poll_count_by_type{budget="within",instance_type="unknown",stage="running"} `) {
					found = true
					assert.True(t, strings.HasSuffix(line, " "+want), line)
				}
			}
			assert.True(t, found, "unknown provider bucket missing")
		}
		check("1")
		release()
		synctest.Wait()
		check("0")
	})
}
