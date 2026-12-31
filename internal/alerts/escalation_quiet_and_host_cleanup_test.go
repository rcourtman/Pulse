package alerts

import (
	"reflect"
	"sync/atomic"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/models"
)

func TestEscalationPausesDuringQuietHoursAndCountsAfterEnd(t *testing.T) {
	t.Parallel()

	t.Run("warning alert pauses through quiet hours then escalates sequentially", func(t *testing.T) {
		t.Parallel()
		m := newTestManager(t)
		base := time.Date(2026, 12, 31, 22, 0, 0, 0, time.UTC)
		clock := newTestClock(base)
		m.now = clock.now

		cfg := m.GetConfig()
		cfg.Enabled = true
		cfg.ActivationState = ActivationActive
		cfg.Schedule.QuietHours = QuietHours{
			Enabled:  true,
			Start:    "22:00",
			End:      "06:59",
			Timezone: "UTC",
			Days: map[string]bool{
				"sunday": true, "monday": true, "tuesday": true, "wednesday": true,
				"thursday": true, "friday": true, "saturday": true,
			},
		}
		cfg.Schedule.Escalation = EscalationConfig{
			Enabled: true,
			Levels: []EscalationLevel{
				{After: 5, Notify: "email"},
				{After: 10, Notify: "webhook", DestinationIDs: []string{"webhook:oncall"}},
			},
		}
		m.UpdateConfig(cfg)

		var escalated atomic.Int32
		m.SetEscalateCallback(func(*Alert, int) { escalated.Add(1) })
		m.SetAlertCallback(func(*Alert) {})

		alert := &Alert{
			ID:           "qh-warn-esc",
			Type:         "cpu",
			Level:        AlertLevelWarning,
			ResourceID:   "pve1-node1",
			ResourceName: "node1",
			StartTime:    base,
			LastSeen:     base,
		}
		m.mu.Lock()
		m.setActiveAlertNoLock(alert.ID, alert)
		m.dispatchAlertLocked(alert, false, nil)
		m.mu.Unlock()

		// Tick through quiet hours (22:01..06:59): no escalation may fire.
		for range 30 {
			clock.advance(time.Minute)
			m.checkEscalations()
		}
		m.mu.RLock()
		active := testRequireActiveAlert(t, m, alert.ID)
		snapshot := cloneAlertForOutput(active)
		lastEsc := active.LastEscalation
		m.mu.RUnlock()
		if lastEsc != 0 || escalated.Load() != 0 {
			t.Fatalf("escalated during quiet hours: lastEsc=%d callbacks=%d", lastEsc, escalated.Load())
		}
		if _, _, eligible := m.PrepareEscalationNotification(snapshot, 1); eligible {
			t.Fatal("PrepareEscalationNotification admitted a warning alert during quiet hours")
		}

		// Jump straight across the rest of quiet hours (simulating restart/sleep)
		// to 07:02 UTC: replay boundary (07:00) must keep levels from firing overdue.
		clock.advance(8*time.Hour + 32*time.Minute) // 07:02 UTC
		m.checkEscalations()
		m.mu.RLock()
		gotAt702 := m.activeAlerts[alert.ID].LastEscalation
		m.mu.RUnlock()
		if gotAt702 != 0 {
			t.Fatalf("LastEscalation = %d at 07:02 (2m after quiet hours), want 0", gotAt702)
		}

		// 07:06 UTC (6m after 07:00 replay boundary): Level 1 fires, not Level 2.
		clock.advance(4 * time.Minute)
		m.checkEscalations()
		m.mu.RLock()
		gotAt706 := m.activeAlerts[alert.ID].LastEscalation
		m.mu.RUnlock()
		if gotAt706 != 1 {
			t.Fatalf("LastEscalation = %d at 07:06, want 1", gotAt706)
		}

		// 07:11 UTC (11m after 07:00): Level 2 fires.
		clock.advance(5 * time.Minute)
		m.checkEscalations()
		m.mu.RLock()
		gotAt711 := m.activeAlerts[alert.ID].LastEscalation
		m.mu.RUnlock()
		if gotAt711 != 2 {
			t.Fatalf("LastEscalation = %d at 07:11, want 2", gotAt711)
		}
	})

	t.Run("critical quiet-hours suppression gates escalation while unsuppressed uppercase CRITICAL escalates", func(t *testing.T) {
		t.Parallel()
		m := newTestManager(t)
		base := time.Date(2026, 12, 31, 23, 0, 0, 0, time.UTC)
		clock := newTestClock(base)
		m.now = clock.now

		cfg := m.GetConfig()
		cfg.Enabled = true
		cfg.ActivationState = ActivationActive
		cfg.Schedule.QuietHours = QuietHours{
			Enabled:  true,
			Start:    "22:00",
			End:      "06:59",
			Timezone: "UTC",
			Days: map[string]bool{
				"sunday": true, "monday": true, "tuesday": true, "wednesday": true,
				"thursday": true, "friday": true, "saturday": true,
			},
			Suppress: QuietHoursSuppression{
				Performance: true,
				Offline:     false,
			},
		}
		cfg.Schedule.Escalation = EscalationConfig{
			Enabled:        true,
			RepeatCritical: true,
			RepeatEvery:    5,
			Levels:         []EscalationLevel{{After: 5, Notify: "all"}},
		}
		m.UpdateConfig(cfg)

		perfAlert := &Alert{
			ID:         "qh-crit-perf",
			Type:       "cpu",
			Level:      AlertLevelCritical,
			ResourceID: "pve1-node1",
			StartTime:  base.Add(-10 * time.Minute),
			LastSeen:   base,
		}
		offlineAlert := &Alert{
			ID:         "qh-crit-offline",
			Type:       "offline",
			Level:      AlertLevel("CRITICAL"),
			ResourceID: "pve1-node2",
			StartTime:  base.Add(-10 * time.Minute),
			LastSeen:   base,
		}
		m.mu.Lock()
		m.setActiveAlertNoLock(perfAlert.ID, perfAlert)
		m.setActiveAlertNoLock(offlineAlert.ID, offlineAlert)
		m.mu.Unlock()

		// Uppercase CRITICAL offline alert must not be treated as non-critical by quiet hours.
		if m.ShouldSuppressNotification(offlineAlert) {
			t.Fatal("ShouldSuppressNotification dropped unsuppressed uppercase CRITICAL alert")
		}
		if offlineAlert.QuietHoursReplayAfter(base) != nil {
			t.Fatalf("uppercase CRITICAL offline alert was deferred by quiet hours: %+v", offlineAlert.Metadata)
		}

		m.checkEscalations()
		m.mu.RLock()
		perfLevel := m.activeAlerts[perfAlert.ID].LastEscalation
		offlineLevel := m.activeAlerts[offlineAlert.ID].LastEscalation
		m.mu.RUnlock()
		if perfLevel != 0 {
			t.Fatalf("suppressed critical performance alert escalated to level %d during quiet hours, want 0", perfLevel)
		}
		if offlineLevel != 1 {
			t.Fatalf("unsuppressed uppercase CRITICAL offline alert escalated to level %d, want 1", offlineLevel)
		}
	})
}

func TestCriticalEscalationRepeatResumesOnRepeatEveryAfterPause(t *testing.T) {
	t.Parallel()

	m := newTestManager(t)
	now := time.Date(2026, 12, 31, 10, 0, 0, 0, time.UTC)
	m.now = func() time.Time { return now }

	cfg := m.GetConfig()
	cfg.Enabled = true
	cfg.ActivationState = ActivationActive
	cfg.Schedule.Escalation = EscalationConfig{
		Enabled:        true,
		RepeatCritical: true,
		RepeatEvery:    10,
		Levels: []EscalationLevel{
			{After: 15, Notify: "email"},
			{After: 60, Notify: "webhook"},
		},
	}
	m.UpdateConfig(cfg)

	alert := &Alert{
		ID:         "crit-repeat-pause",
		Type:       "offline",
		Level:      AlertLevelCritical,
		ResourceID: "pve1-node1",
		StartTime:  now.Add(-65 * time.Minute),
		LastSeen:   now,
	}
	m.mu.Lock()
	m.setActiveAlertNoLock(alert.ID, alert)
	m.mu.Unlock()

	// Reach final escalation level at 10:00.
	m.checkEscalations()
	m.mu.RLock()
	active := testRequireActiveAlert(t, m, alert.ID)
	if active.LastEscalation != 2 || len(active.EscalationTimes) != 2 {
		m.mu.RUnlock()
		t.Fatalf("initial escalation state = (level=%d times=%d), want (2, 2)", active.LastEscalation, len(active.EscalationTimes))
	}
	m.mu.RUnlock()

	// Snooze for 10 minutes (10:05..10:15).
	now = now.Add(5 * time.Minute)
	if err := m.SnoozeAlert(alert.ID, "operator", now.Add(10*time.Minute)); err != nil {
		t.Fatalf("SnoozeAlert: %v", err)
	}
	now = now.Add(5 * time.Minute) // 10:10 (inside snooze)
	m.checkEscalations()

	// Expire snooze at 10:16: must not fire immediately overdue.
	now = now.Add(6 * time.Minute) // 10:16
	m.checkEscalations()
	m.mu.RLock()
	if got := len(m.activeAlerts[alert.ID].EscalationTimes); got != 2 {
		m.mu.RUnlock()
		t.Fatalf("EscalationTimes = %d immediately after snooze expiry, want 2", got)
	}
	m.mu.RUnlock()

	// 11 minutes after snooze ended (10:27): repeat must fire on RepeatEvery (10m),
	// not wait an extra lastLevel.After (60m).
	now = now.Add(11 * time.Minute) // 10:27
	m.checkEscalations()
	m.mu.RLock()
	gotTimes := len(m.activeAlerts[alert.ID].EscalationTimes)
	m.mu.RUnlock()
	if gotTimes != 3 {
		t.Fatalf("EscalationTimes = %d at +11m after snooze end, want 3 (repeatEvery=10m)", gotTimes)
	}
}

func TestDisabledSilentHostClearsAllEvaluationAlertsAndLegacyRAIDAndK8sReset(t *testing.T) {
	t.Parallel()

	m := newTestManager(t)
	cfg := m.GetConfig()
	cfg.Enabled = true
	cfg.TimeThresholds = map[string]int{"all": 0, "agent": 0, "agent-disk": 0}
	cfg.MetricEvaluationWindows = map[string]map[string]int{"all": {"cpu": 0}}
	m.UpdateConfig(cfg)

	host := models.Host{
		ID:       "silent-host-1",
		Hostname: "silent-host-1",
		CPUUsage: 95,
		Memory:   models.Memory{Total: 1000, Used: 950, Free: 50, Usage: 95},
		Disks:    []models.Disk{{Mountpoint: "/", Device: "/dev/sda1", Total: 1000, Used: 950, Free: 50, Usage: 95}},
		Sensors: models.HostSensorSummary{
			SMART: []models.HostDiskSMART{{
				Device:      "/dev/sda",
				Model:       "TestDisk",
				Serial:      "SER1",
				Health:      "FAILED",
				Temperature: 75,
			}},
		},
	}
	m.CheckHost(host)

	// Also seed a legacy host RAID alert without CanonicalSpecID and a k8s absence entry.
	legacyRAIDID := "host-silent-host-1-raid-md0"
	m.mu.Lock()
	m.activeAlerts[legacyRAIDID] = &Alert{
		ID:         legacyRAIDID,
		Type:       "raid",
		Level:      AlertLevelCritical,
		ResourceID: legacyRAIDID,
	}
	m.kubernetesAbsences = map[string]kubernetesAbsence{
		"k8s-pod-1": {reports: 2, lastSeen: time.Now()},
	}
	if len(m.activeAlerts) < 4 {
		m.mu.Unlock()
		t.Fatalf("expected seeded host alerts, got %d", len(m.activeAlerts))
	}
	// Disable host directly in config (bypassing UpdateConfig's reevaluation)
	// to test HandleHostTelemetryExpired's disabled branch directly.
	if m.config.Overrides == nil {
		m.config.Overrides = make(map[string]ThresholdConfig)
	}
	m.config.Overrides[hostResourceID(host.ID)] = ThresholdConfig{Disabled: true}
	m.mu.Unlock()

	m.HandleHostTelemetryExpired(host)

	if remaining := m.GetActiveAlerts(); len(remaining) != 0 {
		t.Fatalf("HandleHostTelemetryExpired on disabled host left %d active alerts: %+v", len(remaining), remaining)
	}

	// Verify ClearActiveAlerts resets kubernetesAbsences even when activeAlerts is empty.
	m.ClearActiveAlerts()
	m.mu.RLock()
	k8sAbsences := len(m.kubernetesAbsences)
	m.mu.RUnlock()
	if k8sAbsences != 0 {
		t.Fatalf("ClearActiveAlerts left %d kubernetesAbsences entries, want 0", k8sAbsences)
	}
}

func TestUnifiedStorageForecastPreservesResourceTags(t *testing.T) {
	t.Parallel()

	m := newTestManager(t)
	m.ClearActiveAlerts()
	m.mu.Lock()
	m.config.TimeThresholds = map[string]int{}
	m.config.TrueNASDefaults.Usage = &HysteresisThreshold{Trigger: 85, Clear: 75}
	m.mu.Unlock()

	wantTags := []string{"prod", "storage-ops"}
	input := &UnifiedResourceInput{
		ID:       "truenas:nas1/pool:tank",
		Type:     "truenas-pool",
		Name:     "tank",
		Node:     "nas1",
		Instance: "TrueNAS",
		Tags:     wantTags,
		Disk:     &UnifiedResourceMetric{Percent: 72},
	}
	trend := CapacityTrendObservation{
		Ready:        true,
		Reason:       "increasing",
		ObservedAt:   time.Now(),
		DailyChange:  6,
		Confidence:   0.98,
		SampleCount:  300,
		BucketCount:  48,
		CoverageSpan: 48 * time.Hour,
	}

	m.CheckUnifiedResourceWithCapacityTrend(input, trend)
	m.CheckUnifiedResourceWithCapacityTrend(input, trend)

	alert := testRequireActiveAlert(t, m, canonicalMetricStateID(input.ID, "usage"))
	gotTags, ok := alert.Metadata["tags"].([]string)
	if !ok || !reflect.DeepEqual(gotTags, wantTags) {
		t.Fatalf("forecast alert metadata tags = %#v, want %#v", alert.Metadata["tags"], wantTags)
	}
}
