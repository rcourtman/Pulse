package monitoring

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promhttp"
	"github.com/rcourtman/pulse-go-rewrite/internal/alerts"
	"github.com/rcourtman/pulse-go-rewrite/internal/models"
	"github.com/rs/zerolog"
)

func TestSchedulerScrapeSeparatesOrdinaryCycleSlotsFromAvailabilityPlanning(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		m := newScheduleFixture(ctx, false, nil)
		reg := prometheus.NewRegistry()
		m.pollMetrics = newPollMetrics(reg)

		manager := alerts.NewManagerWithDataDir(t.TempDir())
		defer manager.Stop()
		m.alertManager = manager
		m.state.AddRemovedDockerHost(models.RemovedDockerHost{ID: "orphan", RemovedAt: time.Now()})
		for range 3 {
			manager.HandleDockerHostOffline(models.DockerHost{ID: "orphan", DisplayName: "fixture"})
		}
		resumePostPlan := make(chan struct{})
		releasePostPlan := sync.OnceFunc(func() { close(resumePostPlan) })
		restore := setPackageTestLogOutput(t, heldPollLifecycleWriter{
			message: "pruned stale docker alerts during sync", resume: resumePostPlan,
		}, zerolog.DebugLevel)
		defer restore()
		defer releasePostPlan()

		resumeAvailability := make(chan struct{})
		releaseAvailability := sync.OnceFunc(func() { close(resumeAvailability) })
		defer releaseAvailability()
		if err := m.RegisterPollProvider(heldAvailabilityRoster{
			hold: func() { <-resumeAvailability },
		}); err != nil {
			t.Fatal(err)
		}
		resumeOrdinary := make(chan struct{})
		releaseOrdinary := sync.OnceFunc(func() { close(resumeOrdinary) })
		defer releaseOrdinary()
		var rosterReads atomic.Int32
		if err := m.RegisterPollProvider(heldPlanningRoster{
			testPollProvider: testPollProvider{providerType: "fixture"},
			hold: func() {
				if rosterReads.Add(1) == 2 {
					<-resumeOrdinary
				}
			},
		}); err != nil {
			t.Fatal(err)
		}

		handler := promhttp.HandlerFor(reg, promhttp.HandlerOpts{})
		scrape := func(lines ...string) {
			t.Helper()
			response := httptest.NewRecorder()
			handler.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/metrics", nil))
			if response.Code != http.StatusOK {
				t.Fatalf("scrape returned HTTP %d", response.Code)
			}
			body := "\n" + response.Body.String()
			for _, line := range lines {
				if !strings.Contains(body, "\n"+line+"\n") {
					t.Errorf("scrape missing %q", line)
				}
			}
		}

		go m.poll(ctx, nil)
		synctest.Wait()
		time.Sleep(20 * time.Second)
		go m.poll(ctx, nil)
		synctest.Wait()
		time.Sleep(12 * time.Second)
		m.poll(ctx, nil) // Saturated: neither roster nor cycle may start.
		if rosterReads.Load() != 2 || atomic.LoadInt32(&m.activePollCount) != 2 {
			t.Fatal("expected both ordinary slots to be occupied and third cycle skipped")
		}
		scrape(
			"pulse_scheduler_poll_planning_age_seconds 32", // old aggregate includes detached Availability
			"pulse_scheduler_poll_post_plan_age_seconds 32",
			`pulse_scheduler_poll_phase_age_seconds{phase="planning"} 12`,
			`pulse_scheduler_poll_phase_age_seconds{phase="post_plan"} 32`,
			`pulse_scheduler_poll_phase_age_seconds{phase="availability_planning"} 32`,
			`pulse_scheduler_poll_phase_active{phase="planning"} 1`,
			`pulse_scheduler_poll_phase_active{phase="post_plan"} 1`,
			`pulse_scheduler_poll_phase_active{phase="availability_planning"} 1`,
		)

		// Cancellation is not a return. Release the two ordinary slots and
		// verify the detached Availability read still shows up on its own.
		cancel()
		scrape(
			`pulse_scheduler_poll_phase_active{phase="planning"} 1`,
			`pulse_scheduler_poll_phase_active{phase="post_plan"} 1`,
			`pulse_scheduler_poll_phase_active{phase="availability_planning"} 1`,
		)
		releaseOrdinary()
		releasePostPlan()
		synctest.Wait()
		scrape(
			"pulse_scheduler_poll_planning_age_seconds 32",
			"pulse_scheduler_poll_post_plan_age_seconds 0",
			`pulse_scheduler_poll_phase_age_seconds{phase="planning"} 0`,
			`pulse_scheduler_poll_phase_age_seconds{phase="post_plan"} 0`,
			`pulse_scheduler_poll_phase_age_seconds{phase="availability_planning"} 32`,
			`pulse_scheduler_poll_phase_active{phase="planning"} 0`,
			`pulse_scheduler_poll_phase_active{phase="post_plan"} 0`,
			`pulse_scheduler_poll_phase_active{phase="availability_planning"} 1`,
		)
		releaseAvailability()
		synctest.Wait()
		scrape(
			"pulse_scheduler_poll_planning_age_seconds 0",
			`pulse_scheduler_poll_phase_age_seconds{phase="availability_planning"} 0`,
			`pulse_scheduler_poll_phase_active{phase="availability_planning"} 0`,
		)
	})
}
