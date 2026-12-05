package monitoring

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/testutil"
	"github.com/rcourtman/pulse-go-rewrite/internal/notifications"
	"github.com/rs/zerolog"
)

func TestPollCyclePanicRecoveryRemainsVisibleAndBounded(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx := t.Context()
		m := newScheduleFixture(ctx, true, nil)
		m.pollTimeout = time.Minute
		reg := prometheus.NewPedanticRegistry()
		m.pollMetrics = newPollMetrics(reg)

		entered := make(chan struct{}, 2)
		releases := []chan struct{}{make(chan struct{}), make(chan struct{})}
		unblockFirst := sync.OnceFunc(func() { close(releases[0]) })
		unblockSecond := sync.OnceFunc(func() { close(releases[1]) })
		var diagnostics int
		defer setPackageTestLogOutput(t, pollRecoveryWriter(func(p []byte) (int, error) {
			if strings.Contains(string(p), `"goroutine":"poll"`) {
				i := diagnostics
				diagnostics++
				entered <- struct{}{}
				<-releases[i]
			}
			return len(p), nil
		}), zerolog.ErrorLevel)()
		defer unblockFirst()
		defer unblockSecond()

		var rosterReads int
		m.pollProviders = map[InstanceType]PollProvider{"fixture": heldPlanningRoster{
			testPollProvider: testPollProvider{providerType: "fixture"},
			hold: func() {
				rosterReads++
				if rosterReads <= 2 {
					panic("fixture poll planner panic")
				}
			},
		}}

		var path string
		m.deadMan = newDeadManTestRuntime(t, time.Now(), deadManRoundTripFunc(func(r *http.Request) (*http.Response, error) {
			path = r.URL.Path
			return deadManResponse(http.StatusOK, "ok"), nil
		}))
		m.deadMan.now = time.Now
		m.deadManConfig = notifications.DeadManConfig{PingURL: "https://watchdog.example.com/ping/fixture"}
		checkWatchdog := func(sample, wantState, wantPath string) {
			t.Helper()
			m.markDeadManMonitoringProgress(time.Now())
			m.deadMan.runCycle(ctx, func() string { return m.DeadManConfig().PingURL }, m.deadManMonitoringProgress)
			status := m.DeadManStatus()
			payload, err := json.Marshal(status)
			if err != nil {
				t.Fatal(err)
			}
			t.Logf("WATCHDOG_STATUS %s %s", sample, payload)
			if status.State != wantState || path != wantPath {
				t.Errorf("%s: status=%q signal=%q; want %q %q", sample, status.State, path, wantState, wantPath)
			}
		}
		checkPlanningSlots := func(want int) {
			t.Helper()
			const metric = "pulse_scheduler_poll_phase_active"
			expected := fmt.Sprintf("# HELP %[1]s Number of active poll cycles or detached Availability plans in each phase.\n"+
				"# TYPE %[1]s gauge\n%[1]s{phase=\"availability_planning\"} 0\n%[1]s{phase=\"planning\"} %[2]d\n%[1]s{phase=\"post_plan\"} 0\n", metric, want)
			if err := testutil.GatherAndCompare(reg, strings.NewReader(expected), metric); err != nil {
				t.Error(err)
			}
		}
		startPanic := func() {
			go m.poll(ctx, nil)
			synctest.Wait()
			select {
			case <-entered:
			default:
				t.Fatal("ordinary cycle did not enter the held panic diagnostic")
			}
		}

		startPanic()
		checkPlanningSlots(1)
		time.Sleep(m.pollTimeout + deadManPollStallGrace)
		checkWatchdog("single", "healthy", "/ping/fixture")
		startPanic()
		checkPlanningSlots(2)
		time.Sleep(m.pollTimeout + deadManPollStallGrace)
		checkWatchdog("both", "monitor_stalled", "/ping/fixture/fail")
		for range 8 {
			m.poll(ctx, nil)
		}
		if rosterReads != 2 || diagnostics != 2 {
			t.Errorf("excess ticks admitted work: roster reads=%d, panic diagnostics=%d", rosterReads, diagnostics)
		}

		unblockFirst()
		synctest.Wait()
		checkPlanningSlots(1)
		checkWatchdog("recovered", "healthy", "/ping/fixture")
		m.poll(ctx, nil)
		if got := m.state.GetSnapshot().Stats.PollingCycles; got != 1 {
			t.Errorf("released slot did not admit a complete poll: cycles=%d; want 1", got)
		}
		checkPlanningSlots(1)
		unblockSecond()
		synctest.Wait()
		checkPlanningSlots(0)
		if got := m.activePollCount; got != 0 {
			t.Errorf("active cycles after recovery=%d; want 0", got)
		}
	})
}

type pollRecoveryWriter func([]byte) (int, error)

func (w pollRecoveryWriter) Write(p []byte) (int, error) { return w(p) }
