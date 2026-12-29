package alerts

import (
	"sync/atomic"
	"testing"
	"time"
)

type testClock struct {
	base   time.Time
	offset atomic.Int64
}

func newTestClock(base time.Time) *testClock {
	return &testClock{base: base}
}

func (c *testClock) now() time.Time {
	return c.base.Add(time.Duration(c.offset.Load()))
}

func (c *testClock) advance(d time.Duration) {
	c.offset.Add(int64(d))
}

func TestEscalationRespectsFlappingPauseAndCountsAfterRelease(t *testing.T) {
	t.Parallel()
	rig := newSteadyAlertRig(t, ActivationActive, 5)
	m := rig.m
	clock := newTestClock(time.Now().UTC().Truncate(time.Second))
	m.mu.Lock()
	m.now = clock.now
	m.config.FlappingEnabled = true
	m.config.FlappingThreshold = 5
	m.config.FlappingWindowSeconds = 600
	m.config.FlappingCooldownMinutes = 30
	m.config.Schedule.Escalation = EscalationConfig{
		Enabled:        true,
		RepeatCritical: true,
		RepeatEvery:    5,
		Levels: []EscalationLevel{
			{After: 5, Notify: "all"},
			{After: 10, Notify: "all"},
		},
	}
	m.mu.Unlock()

	var escalated atomic.Int32
	m.SetEscalateCallback(func(*Alert, int) { escalated.Add(1) })

	for range 4 {
		rig.goesOffline()
		rig.comesBack()
	}
	rig.goesOffline()
	rig.waitFor("four announced outages", func() bool { return rig.delivered.Load() == 4 })

	id := rig.activeAlertID()
	if diag := rig.diagnosis(); !diag.FlappingActive || diag.Reason != AlertDeliveryReasonFlapping {
		t.Fatalf("expected active flapping pause, got %+v", diag)
	}

	// Simulate 25 minutes inside the 30-minute flapping cooldown: neither
	// initial delivery nor escalation/critical-repeat may fire.
	for range 25 {
		clock.advance(time.Minute)
		m.checkEscalations()
	}

	if got := escalated.Load(); got != 0 {
		t.Fatalf("escalated %d times during flapping pause, want 0", got)
	}
	if got := rig.delivered.Load(); got != 4 {
		t.Fatalf("delivered %d notifications during flapping pause, want 4", got)
	}

	m.mu.RLock()
	active, ok := m.getActiveAlertNoLock(id)
	if !ok || active == nil {
		m.mu.RUnlock()
		t.Fatalf("active alert %s missing", id)
	}
	snapshot := cloneAlertForOutput(active)
	lastEsc := active.LastEscalation
	m.mu.RUnlock()

	if lastEsc != 0 {
		t.Fatalf("LastEscalation = %d during flapping pause, want 0", lastEsc)
	}
	if _, _, eligible := m.PrepareEscalationNotification(snapshot, 1); eligible {
		t.Fatal("PrepareEscalationNotification admitted a flapping-suppressed alert")
	}
	if !m.ShouldSuppressNotification(snapshot) {
		t.Fatal("ShouldSuppressNotification allowed a flapping-suppressed alert")
	}

	// Cross the 30-minute flapping cooldown boundary: sendHeldNotifications
	// announces the still-active outage, and escalation levels must count from
	// that release rather than firing immediately overdue.
	clock.advance(6 * time.Minute)
	m.checkEscalations()
	rig.waitFor("fifth outage announced after flapping pause", func() bool { return rig.delivered.Load() == 5 })
	if got := escalated.Load(); got != 0 {
		t.Fatalf("escalated %d times right as flapping pause ended, want 0", got)
	}

	for _, step := range []struct{ minutes, wantLevel int }{
		{4, 0},
		{2, 1},
		{3, 1},
		{2, 2},
	} {
		for range step.minutes {
			clock.advance(time.Minute)
			m.checkEscalations()
		}
		m.mu.RLock()
		active, _ := m.getActiveAlertNoLock(id)
		got := active.LastEscalation
		m.mu.RUnlock()
		if got != step.wantLevel {
			t.Fatalf("LastEscalation = %d, want %d after +%d minutes", got, step.wantLevel, step.minutes)
		}
	}

	rig.drain()
	if got := escalated.Load(); got != 2 {
		t.Fatalf("escalated %d times total after flapping pause ended, want 2", got)
	}
}

func TestEscalationRespectsOperatorSuppressionAndMaintenance(t *testing.T) {
	t.Parallel()
	m := newTestManager(t)
	base := time.Date(2026, 12, 29, 2, 0, 0, 0, time.UTC)
	clock := newTestClock(base)
	m.now = clock.now

	cfg := m.GetConfig()
	cfg.Enabled = true
	cfg.ActivationState = ActivationActive
	cfg.Schedule.Escalation = EscalationConfig{
		Enabled:        true,
		RepeatCritical: true,
		RepeatEvery:    5,
		Levels: []EscalationLevel{
			{After: 5, Notify: "webhook", DestinationIDs: []string{"webhook:ops"}},
		},
	}
	m.UpdateConfig(cfg)

	maintStart := base.Add(2 * time.Minute)
	maintEnd := base.Add(20 * time.Minute)
	m.SetOperatorIntentContextResolver(func(resourceID string, _ time.Time) (OperatorIntentContext, bool) {
		if resourceID != "pve1-nfs" {
			return OperatorIntentContext{}, false
		}
		return OperatorIntentContext{
			MaintenanceStartAt: &maintStart,
			MaintenanceEndAt:   &maintEnd,
			MaintenanceReason:  "storage maintenance",
		}, true
	})

	alert := &Alert{
		ID:           "maint-esc",
		Type:         "usage",
		Level:        AlertLevelCritical,
		ResourceID:   "pve1-nfs",
		ResourceName: "nfs",
		StartTime:    base,
		LastSeen:     base,
	}
	m.mu.Lock()
	m.setActiveAlertNoLock(alert.ID, alert)
	m.mu.Unlock()

	var escalated atomic.Int32
	m.SetEscalateCallback(func(*Alert, int) { escalated.Add(1) })

	// Advance into the active maintenance window (minute 1..18): escalation
	// must pause without burning LastEscalation or firing callbacks.
	for range 18 {
		clock.advance(time.Minute)
		m.checkEscalations()
	}
	m.mu.RLock()
	active, _ := m.getActiveAlertNoLock(alert.ID)
	snapshot := cloneAlertForOutput(active)
	lastEsc := active.LastEscalation
	timesCount := len(active.EscalationTimes)
	m.mu.RUnlock()

	if lastEsc != 0 || timesCount != 0 || escalated.Load() != 0 {
		t.Fatalf("escalation fired during maintenance: level=%d times=%d callbacks=%d", lastEsc, timesCount, escalated.Load())
	}
	if _, _, eligible := m.PrepareEscalationNotification(snapshot, 1); eligible {
		t.Fatal("PrepareEscalationNotification admitted an alert under active maintenance")
	}

	// After maintenance ends, escalation must count from the end of the hold.
	clock.advance(5 * time.Minute) // minute 23 (maintEnd + 3m)
	m.checkEscalations()
	m.mu.RLock()
	gotBefore := m.activeAlerts[alert.ID].LastEscalation
	m.mu.RUnlock()
	if gotBefore != 0 {
		t.Fatalf("LastEscalation = %d immediately after maintenance, want 0", gotBefore)
	}

	clock.advance(6 * time.Minute)
	m.checkEscalations()
	m.mu.RLock()
	gotAfter := m.activeAlerts[alert.ID].LastEscalation
	m.mu.RUnlock()
	if gotAfter != 1 {
		t.Fatalf("LastEscalation = %d after post-maintenance delay, want 1", gotAfter)
	}
}

func TestEscalationWaitsForHourlyRateHeldInitialNotification(t *testing.T) {
	t.Parallel()
	rig := newSteadyAlertRig(t, ActivationActive, 5)
	m := rig.m
	clock := newTestClock(time.Now().UTC().Truncate(time.Second))
	m.mu.Lock()
	m.now = clock.now
	m.config.FlappingEnabled = false
	m.config.Schedule.MaxAlertsHour = 2
	m.config.Schedule.Escalation = EscalationConfig{
		Enabled: true,
		Levels:  []EscalationLevel{{After: 5, Notify: "all"}},
	}
	m.mu.Unlock()

	var escalated atomic.Int32
	m.SetEscalateCallback(func(*Alert, int) { escalated.Add(1) })

	for range 2 {
		rig.goesOffline()
		rig.comesBack()
	}
	rig.goesOffline()
	rig.waitFor("two announced outages", func() bool { return rig.delivered.Load() == 2 })

	// Third outage is held by MaxAlertsHour (LastNotified == nil, NotificationHeld == true).
	// Escalation must wait until the hourly hold clears and the initial firing goes out.
	for range 20 {
		clock.advance(time.Minute)
		m.checkEscalations()
	}
	if got := escalated.Load(); got != 0 {
		t.Fatalf("escalated %d times while initial firing was held by hourly limit, want 0", got)
	}
	if got := rig.delivered.Load(); got != 2 {
		t.Fatalf("delivered %d notifications while hourly limit active, want 2", got)
	}

	id := rig.activeAlertID()
	m.mu.RLock()
	snapshot := cloneAlertForOutput(m.activeAlerts[id])
	m.mu.RUnlock()
	if _, _, eligible := m.PrepareEscalationNotification(snapshot, 1); eligible {
		t.Fatal("PrepareEscalationNotification admitted an unannounced rate-held alert")
	}

	// Advance past the 1-hour rate window: initial notification goes out first,
	// then escalation fires 6 minutes later.
	clock.advance(45 * time.Minute)
	m.checkEscalations()
	rig.waitFor("third outage announced after hourly window", func() bool { return rig.delivered.Load() == 3 })
	if got := escalated.Load(); got != 0 {
		t.Fatalf("escalated %d times immediately upon release, want 0", got)
	}

	for range 6 {
		clock.advance(time.Minute)
		m.checkEscalations()
	}
	rig.drain()
	m.mu.RLock()
	gotLevel := m.activeAlerts[id].LastEscalation
	m.mu.RUnlock()
	if gotLevel != 1 {
		t.Fatalf("LastEscalation = %d after 6 minutes post-release, want 1", gotLevel)
	}
	if got := escalated.Load(); got != 1 {
		t.Fatalf("escalated %d times after 6 minutes post-release, want 1", got)
	}
}
