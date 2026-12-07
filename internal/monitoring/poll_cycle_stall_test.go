package monitoring

import (
	"encoding/json"
	"net/http"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/alerts"
	"github.com/rcourtman/pulse-go-rewrite/internal/notifications"
)

func TestWatchdogReportsBothOrdinaryPollCyclesStalled(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		ctx := t.Context()
		m := newScheduleFixture(ctx, true, nil)
		m.pollTimeout = 60 * time.Second
		budget := m.pollTimeout + deadManPollStallGrace
		first, second, availability := make(chan struct{}), make(chan struct{}), make(chan struct{})
		releaseFirst := sync.OnceFunc(func() { close(first) })
		releaseSecond := sync.OnceFunc(func() { close(second) })
		releaseAvailability := sync.OnceFunc(func() { close(availability) })
		defer releaseFirst()
		defer releaseSecond()
		defer releaseAvailability()

		runs := 0
		if err := m.RegisterPollProvider(heldPlanningRoster{
			testPollProvider: testPollProvider{providerType: "held-ordinary"},
			hold: func() {
				runs++
				switch runs {
				case 1:
					<-first
				case 2:
					<-second
				}
			},
		}); err != nil {
			t.Fatal(err)
		}
		if err := m.RegisterPollProvider(heldPlanningRoster{
			testPollProvider: testPollProvider{providerType: InstanceTypeAvailability},
			hold:             func() { <-availability },
		}); err != nil {
			t.Fatal(err)
		}

		// Do not use a metrics collector: watchdog evidence is monitor-local
		// and must work without Prometheus. Hold the real roster reads before
		// any ordinary cycle publishes a queue claim.
		manager := alerts.NewManagerWithDataDir(t.TempDir(), alerts.WithoutPersistedAlertRestore())
		defer manager.Stop()
		var path string
		m.deadMan = newDeadManTestRuntime(t, time.Now(), deadManRoundTripFunc(func(r *http.Request) (*http.Response, error) {
			path = r.URL.Path
			return deadManResponse(http.StatusOK, "ok"), nil
		}))
		m.deadMan.now = time.Now
		m.deadManConfig = notifications.DeadManConfig{PingURL: "https://watchdog.example.com/ping/fixture"}
		check := func(phase string, wantStall bool, wantProgress time.Time) {
			t.Helper()
			m.markDeadManMonitoringProgress(time.Now())
			m.deadMan.runCycle(ctx, func() string { return m.DeadManConfig().PingURL }, m.deadManMonitoringProgress)
			m.deadMan.alertProjection.drain(manager)
			status := m.DeadManStatus()
			payload, err := json.Marshal(status)
			if err != nil {
				t.Fatal(err)
			}
			t.Logf("WATCHDOG_STATUS %s %s", phase, payload)
			active := false
			for _, alert := range manager.GetActiveAlerts() {
				active = active || alert.Type == alerts.DeadManMonitoringStalledAlertType
			}
			wantPath, wantState := "/ping/fixture", "healthy"
			if wantStall {
				wantPath, wantState = "/ping/fixture/fail", "monitor_stalled"
			}
			if path != wantPath || status.State != wantState || active != wantStall {
				t.Errorf("%s: signal=%q state=%q alert=%t, want %q %q %t", phase, path, status.State, active, wantPath, wantState, wantStall)
			}
			if status.LastMonitoringProgress == nil || !status.LastMonitoringProgress.Equal(wantProgress) {
				t.Errorf("%s: progress=%v, want %s", phase, status.LastMonitoringProgress, wantProgress)
			}
		}

		go m.poll(ctx, nil)
		synctest.Wait()
		time.Sleep(budget)
		check("single-and-availability", false, time.Now())
		newerStart := time.Now()
		go m.poll(ctx, nil)
		synctest.Wait()
		time.Sleep(budget - time.Second)
		check("inside-budget", false, time.Now())
		time.Sleep(time.Second)

		m.poll(ctx, nil) // The exhausted cycle budget must refuse this pass.
		if runs != 2 || m.taskQueue.Size() != 0 {
			t.Fatalf("expected two held ordinary cycles, an empty queue, and no third roster read; runs=%d depth=%d", runs, m.taskQueue.Size())
		}
		check("both-held", true, newerStart)
		time.Sleep(time.Minute)
		check("still-held", true, newerStart)

		releaseSecond()
		synctest.Wait()
		if _, queued := m.taskQueue.Get(InstanceTypePVE, scheduleFixtureNode); !queued {
			t.Fatal("resumed cycle did not plan the next PVE poll")
		}
		check("recovered", false, time.Now())
	})
}
