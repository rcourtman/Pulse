package monitoring

import (
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/config"
	"github.com/rcourtman/pulse-go-rewrite/internal/unifiedresources"
	"github.com/stretchr/testify/require"
)

func newPushTestMonitor() *Monitor {
	return &Monitor{
		availabilityStatuses:   make(map[string]AvailabilityProbeStatus),
		availabilityByLocation: make(map[string]map[string]AvailabilityProbeStatus),
		availabilityPushStates: make(map[string]availabilityPushState),
		pollStatusMap:          make(map[string]*pollStatus),
		failureCounts:          make(map[string]int),
		lastOutcome:            make(map[string]taskOutcome),
	}
}

func TestMonitorPushAvailabilityLifecycleIntervalAndStartDuration(t *testing.T) {
	t.Parallel()
	m := newPushTestMonitor()
	target := config.NormalizeAvailabilityTarget(config.AvailabilityTarget{
		ID:       "push-backup",
		Name:     "Nightly backup",
		Protocol: config.AvailabilityProbePush,
		Enabled:  true,
		Push: &config.AvailabilityPushConfig{
			Token:           "abcdefghijklmnopqrstuvwxyz123456",
			ScheduleType:    config.AvailabilityPushScheduleInterval,
			IntervalSeconds: 3600,
			GraceSeconds:    300,
		},
	})

	base := time.Date(2026, 11, 24, 2, 0, 0, 0, time.UTC)

	// Before any ping arrives, evaluation should not create a false failure.
	m.evaluatePushAvailabilityTarget(target, base)
	if _, ok := m.availabilityStatuses[target.ID]; ok {
		t.Fatalf("expected no failure status before first ping")
	}

	// Job starts at 02:00 and succeeds 2500ms later.
	startRes := m.RecordAvailabilityPushPing(target, AvailabilityPushEventStart, "starting backup", nil, base)
	if !startRes.Accepted || startRes.Ignored {
		t.Fatalf("unexpected start ping result: %+v", startRes)
	}
	doneAt := base.Add(2500 * time.Millisecond)
	okRes := m.RecordAvailabilityPushPing(target, AvailabilityPushEventSuccess, "backup complete", nil, doneAt)
	if !okRes.Accepted || okRes.DurationMillis != 2500 {
		t.Fatalf("unexpected success ping result: %+v", okRes)
	}

	status := m.availabilityStatuses[target.ID]
	if !status.Available || status.Outcome != string(AvailabilityProbeReachable) || status.LatencyMillis != 2500 {
		t.Fatalf("expected reachable status with 2500ms duration, got %+v", status)
	}

	// Within interval + grace (1h 4m after doneAt): still healthy.
	m.evaluatePushAvailabilityTarget(target, doneAt.Add(64*time.Minute))
	if !m.availabilityStatuses[target.ID].Available {
		t.Fatalf("expected target to remain available within grace window")
	}

	// Past interval + grace (1h 6m after doneAt): transitions to unreachable + incident.
	overdueAt := doneAt.Add(66 * time.Minute)
	m.evaluatePushAvailabilityTarget(target, overdueAt)
	missed := m.availabilityStatuses[target.ID]
	if missed.Available || missed.Outcome != string(AvailabilityProbeUnreachable) {
		t.Fatalf("expected unreachable status after missed deadline, got %+v", missed)
	}
	resource, _ := availabilityResourceFromTarget(target, missed, "default", overdueAt)
	if resource.Status != unifiedresources.StatusOffline {
		t.Fatalf("resource.Status = %q, want offline", resource.Status)
	}
	if len(resource.Incidents) != 1 || resource.Incidents[0].Code != "availability_unreachable" {
		t.Fatalf("expected availability_unreachable incident, got %+v", resource.Incidents)
	}

	// Explicit /fail also transitions to unreachable immediately.
	m.RecordAvailabilityPushPing(target, AvailabilityPushEventSuccess, "recovered", nil, overdueAt.Add(time.Minute))
	if !m.availabilityStatuses[target.ID].Available {
		t.Fatalf("expected recovery ping to restore Available=true")
	}
	m.RecordAvailabilityPushPing(target, AvailabilityPushEventFail, "disk full", nil, overdueAt.Add(2*time.Minute))
	failed := m.availabilityStatuses[target.ID]
	if failed.Available || failed.LastError != "Push check reported failure: disk full" {
		t.Fatalf("unexpected explicit fail status: %+v", failed)
	}
}

func TestMonitorPushAvailabilityIntervalCountsEachMissedDeadline(t *testing.T) {
	t.Parallel()
	m := newPushTestMonitor()
	target := config.NormalizeAvailabilityTarget(config.AvailabilityTarget{
		ID: "push-two", Name: "Nightly backup", Protocol: config.AvailabilityProbePush,
		Enabled: true, FailureThreshold: 2,
		Push: &config.AvailabilityPushConfig{
			ScheduleType: config.AvailabilityPushScheduleInterval, IntervalSeconds: 3600, GraceSeconds: 300,
		},
	})
	base := time.Date(2026, 11, 24, 2, 0, 0, 0, time.UTC)
	m.RecordAvailabilityPushPing(target, AvailabilityPushEventSuccess, "", nil, base)

	for _, step := range []struct {
		after    time.Duration
		failures int
	}{
		{65 * time.Minute, 0},
		{66 * time.Minute, 1},
		{90 * time.Minute, 1},
		{125 * time.Minute, 1},
		{126 * time.Minute, 2},
		{127 * time.Minute, 2},
	} {
		now := base.Add(step.after)
		m.evaluatePushAvailabilityTarget(target, now)
		status := m.availabilityStatuses[target.ID]
		if status.ConsecutiveFailures != step.failures {
			t.Fatalf("after %s: %d failures, want %d", step.after, status.ConsecutiveFailures, step.failures)
		}
		resource, _ := availabilityResourceFromTarget(target, status, "default", now)
		if got, want := len(resource.Incidents) == 1, step.failures == 2; got != want {
			t.Fatalf("after %s: incident open = %v, want %v", step.after, got, want)
		}
	}
}

func TestMonitorPushAvailabilityCronSchedule(t *testing.T) {
	t.Parallel()
	m := newPushTestMonitor()
	target := config.NormalizeAvailabilityTarget(config.AvailabilityTarget{
		ID:       "push-cron",
		Name:     "03:00 DB dump",
		Protocol: config.AvailabilityProbePush,
		Enabled:  true,
		Push: &config.AvailabilityPushConfig{
			Token:          "abcdefghijklmnopqrstuvwxyz123456",
			ScheduleType:   config.AvailabilityPushScheduleCron,
			CronExpression: "0 3 * * *",
			GraceSeconds:   300, // 5m grace -> deadline 03:05 UTC
		},
	})

	// Initial healthy ping at 03:02 UTC on Nov 23.
	m.RecordAvailabilityPushPing(target, AvailabilityPushEventSuccess, "", nil, time.Date(2026, 11, 23, 3, 2, 0, 0, time.UTC))
	if !m.availabilityStatuses[target.ID].Available {
		t.Fatalf("expected healthy after Nov 23 ping")
	}

	// At 03:04 UTC on Nov 24 (within 5m grace): still healthy.
	m.evaluatePushAvailabilityTarget(target, time.Date(2026, 11, 24, 3, 4, 0, 0, time.UTC))
	if !m.availabilityStatuses[target.ID].Available {
		t.Fatalf("expected healthy during grace window at 03:04 UTC")
	}

	// At 03:06 UTC on Nov 24 (past 03:05 UTC deadline): missed!
	m.evaluatePushAvailabilityTarget(target, time.Date(2026, 11, 24, 3, 6, 0, 0, time.UTC))
	if m.availabilityStatuses[target.ID].Available {
		t.Fatalf("expected unreachable after 03:05 UTC cron deadline passed")
	}
}

func TestMonitorPushAvailabilityPausedTargetIgnoresPings(t *testing.T) {
	t.Parallel()
	m := newPushTestMonitor()
	target := config.NormalizeAvailabilityTarget(config.AvailabilityTarget{
		ID:       "push-paused",
		Name:     "Paused job",
		Protocol: config.AvailabilityProbePush,
		Enabled:  false,
		Push: &config.AvailabilityPushConfig{
			Token:           "abcdefghijklmnopqrstuvwxyz123456",
			ScheduleType:    config.AvailabilityPushScheduleInterval,
			IntervalSeconds: 3600,
			GraceSeconds:    300,
		},
	})
	res := m.RecordAvailabilityPushPing(target, AvailabilityPushEventFail, "ignored", nil, time.Now().UTC())
	if !res.Accepted || !res.Ignored || res.Reason != "paused" {
		t.Fatalf("expected paused ping to be accepted+ignored, got %+v", res)
	}
	if _, exists := m.availabilityStatuses[target.ID]; exists {
		t.Fatalf("paused target should not mutate availabilityStatuses")
	}
}

// pushTestInstall is one data directory that successive monitors open, as
// successive starts of Pulse do.
type pushTestInstall struct {
	t       *testing.T
	persist *config.ConfigPersistence
}

func newPushTestInstall(t *testing.T) pushTestInstall {
	t.Helper()
	t.Setenv("PULSE_LEGACY_KEY_PATH", filepath.Join(t.TempDir(), "no-legacy-key"))
	return pushTestInstall{t, config.NewConfigPersistence(t.TempDir())}
}

func (i pushTestInstall) start(at time.Time) *Monitor {
	m := newPushTestMonitor()
	m.configPersist = i.persist
	m.startTime = at
	m.restoreAvailabilityPushStates()
	return m
}

func (i pushTestInstall) save(m *Monitor, target config.AvailabilityTarget) {
	i.t.Helper()
	require.NoError(i.t, i.persist.SaveAvailabilityTargets([]config.AvailabilityTarget{target}))
	require.True(i.t, m.refreshAvailabilityRuntime())
}

func dailyPushTarget(threshold int) config.AvailabilityTarget {
	return config.NormalizeAvailabilityTarget(config.AvailabilityTarget{
		ID: "push-daily", Name: "Nightly backup", Protocol: config.AvailabilityProbePush,
		Enabled: true, FailureThreshold: threshold,
		Push: &config.AvailabilityPushConfig{
			ScheduleType: config.AvailabilityPushScheduleInterval, IntervalSeconds: 86400, GraceSeconds: 300,
		},
	})
}

func pushIncidentOpen(m *Monitor, target config.AvailabilityTarget, now time.Time) bool {
	status := m.availabilityStatusSnapshotForTargets([]config.AvailabilityTarget{target}, now)[target.ID]
	resource, _ := availabilityResourceFromTarget(target, status, "default", now)
	return len(resource.Incidents) == 1
}

func TestMonitorPushAvailabilityRestartKeepsSchedule(t *testing.T) {
	base := time.Date(2026, 12, 1, 3, 0, 0, 0, time.UTC)
	day := 24 * time.Hour
	cron := dailyPushTarget(1)
	cron.Push = &config.AvailabilityPushConfig{ScheduleType: config.AvailabilityPushScheduleCron, CronExpression: "0 3 * * *", GraceSeconds: 300}

	for name, target := range map[string]config.AvailabilityTarget{"interval": dailyPushTarget(1), "cron": cron} {
		for _, event := range []AvailabilityPushEvent{AvailabilityPushEventSuccess, AvailabilityPushEventStart} {
			t.Run(name+" "+string(event), func(t *testing.T) {
				install := newPushTestInstall(t)
				m := install.start(base.Add(-time.Hour))
				install.save(m, target)
				m.RecordAvailabilityPushPing(target, event, "", nil, base)

				m = install.start(base.Add(time.Hour))
				m.evaluatePushAvailabilityTarget(target, base.Add(day+4*time.Minute))
				require.False(t, pushIncidentOpen(m, target, base.Add(day+4*time.Minute)))
				m.evaluatePushAvailabilityTarget(target, base.Add(day+6*time.Minute))
				require.True(t, pushIncidentOpen(m, target, base.Add(day+6*time.Minute)))
			})
		}
	}

	t.Run("never pinged", func(t *testing.T) {
		install, target := newPushTestInstall(t), dailyPushTarget(1)
		install.save(install.start(base), target)
		m := install.start(base.Add(time.Hour))
		m.evaluatePushAvailabilityTarget(target, base.Add(30*day))
		require.Empty(t, m.availabilityStatuses)
	})

	t.Run("failure count and reported failure", func(t *testing.T) {
		install, target := newPushTestInstall(t), dailyPushTarget(2)
		m := install.start(base)
		install.save(m, target)
		m.RecordAvailabilityPushPing(target, AvailabilityPushEventSuccess, "", nil, base)
		m.evaluatePushAvailabilityTarget(target, base.Add(day+time.Hour))

		m = install.start(base.Add(day + 2*time.Hour))
		m.evaluatePushAvailabilityTarget(target, base.Add(day+3*time.Hour))
		require.Equal(t, 1, m.availabilityStatuses[target.ID].ConsecutiveFailures, "one missed deadline counts once")
		m.evaluatePushAvailabilityTarget(target, base.Add(2*day+time.Hour))
		require.True(t, pushIncidentOpen(m, target, base.Add(2*day+time.Hour)))

		target = dailyPushTarget(1)
		install.save(m, target)
		m.RecordAvailabilityPushPing(target, AvailabilityPushEventFail, "disk full", nil, base.Add(3*day))
		m = install.start(base.Add(3*day + time.Hour))
		require.True(t, pushIncidentOpen(m, target, base.Add(3*day+time.Hour)))
		require.Equal(t, "Push check reported failure: disk full", m.availabilityStatuses[target.ID].LastError)
	})

	t.Run("deadline passed while Pulse was down", func(t *testing.T) {
		install, target := newPushTestInstall(t), dailyPushTarget(1)
		m := install.start(base)
		install.save(m, target)
		m.RecordAvailabilityPushPing(target, AvailabilityPushEventSuccess, "", nil, base)
		started := base.Add(day + time.Hour)
		m = install.start(started)
		m.evaluatePushAvailabilityTarget(target, started.Add(4*time.Minute))
		require.False(t, pushIncidentOpen(m, target, started.Add(4*time.Minute)), "jobs get a chance to report first")
		m.evaluatePushAvailabilityTarget(target, started.Add(5*time.Minute))
		require.True(t, pushIncidentOpen(m, target, started.Add(5*time.Minute)))
	})
}

func TestMonitorPushAvailabilityResumeRestartsSchedule(t *testing.T) {
	base := time.Date(2026, 12, 1, 3, 0, 0, 0, time.UTC)
	day := 24 * time.Hour
	for _, before := range []AvailabilityPushEvent{AvailabilityPushEventSuccess, AvailabilityPushEventFail} {
		for _, restart := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s restart=%v", before, restart), func(t *testing.T) {
				install, target := newPushTestInstall(t), dailyPushTarget(1)
				m := install.start(base)
				install.save(m, target)
				m.RecordAvailabilityPushPing(target, before, "", nil, base)
				paused := target
				paused.Enabled = false
				install.save(m, paused)
				if restart {
					m = install.start(base.Add(day))
				}

				resumed := base.Add(3*day + time.Hour)
				install.save(m, target)
				m.evaluatePushAvailabilityTarget(target, resumed)
				require.False(t, pushIncidentOpen(m, target, resumed), "paused time is not missed time")
				if restart {
					m = install.start(resumed.Add(time.Hour))
				}
				m.evaluatePushAvailabilityTarget(target, resumed.Add(day+4*time.Minute))
				require.False(t, pushIncidentOpen(m, target, resumed.Add(day+4*time.Minute)))
				m.evaluatePushAvailabilityTarget(target, resumed.Add(day+6*time.Minute))
				require.True(t, pushIncidentOpen(m, target, resumed.Add(day+6*time.Minute)), "a job that died while paused still alerts")
			})
		}
	}
}

func TestMonitorPushAvailabilityStateIsEncryptedAndForgetsRemovedChecks(t *testing.T) {
	install, target := newPushTestInstall(t), dailyPushTarget(1)
	now := time.Now().UTC()
	m := install.start(now)
	install.save(m, target)
	m.RecordAvailabilityPushPing(target, AvailabilityPushEventFail, "customer-db", nil, now)
	raw, err := os.ReadFile(filepath.Join(install.persist.DataDir(), "availability_push_state.enc"))
	require.NoError(t, err)
	require.NotContains(t, string(raw), "customer-db")

	// A real start reads the same file.
	started, err := New(&config.Config{DataPath: install.persist.DataDir(), ConfigPath: install.persist.DataDir()})
	require.NoError(t, err)
	defer started.Stop()
	require.True(t, now.Equal(started.availabilityPushStates[target.ID].LastExplicitFailAt))

	require.NoError(t, install.persist.SaveAvailabilityTargets(nil))
	require.True(t, m.refreshAvailabilityRuntime())
	require.Empty(t, install.start(now).availabilityPushStates)
}

// A ping can arrive in the same moment as the check for missed deadlines. In
// either order, a job that has just reported success must end up available.
func TestMonitorPushAvailabilityPingWinsOverConcurrentDeadlineCheck(t *testing.T) {
	t.Parallel()
	target := dailyPushTarget(1)
	base := time.Date(2026, 11, 24, 3, 2, 0, 0, time.UTC)
	late := base.Add(24*time.Hour + 30*time.Minute)

	for range 2000 {
		m := newPushTestMonitor()
		m.RecordAvailabilityPushPing(target, AvailabilityPushEventSuccess, "", nil, base)

		start := make(chan struct{})
		var wg sync.WaitGroup
		wg.Go(func() {
			<-start
			m.evaluatePushAvailabilityTarget(dailyPushTarget(1), late)
		})
		wg.Go(func() {
			<-start
			m.RecordAvailabilityPushPing(dailyPushTarget(1), AvailabilityPushEventSuccess, "", nil, late)
		})
		close(start)
		wg.Wait()

		status := m.availabilityStatuses[target.ID]
		require.True(t, status.Available, "last error: %s", status.LastError)
		require.True(t, m.availabilityPushStates[target.ID].LastMissedDeadline.IsZero())
	}
}
