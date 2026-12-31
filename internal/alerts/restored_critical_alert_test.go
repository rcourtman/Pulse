package alerts

import (
	"testing"
	"testing/synctest"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/models"
)

// A restart is not news. Pulse sends a restored critical alert again only when
// nobody was told about it, and leaves a metric to its next reading.
func TestRestoredCriticalAlertIsNotSentAgain(t *testing.T) {
	t.Parallel()
	const resource = "pve1"
	metric := func() *Alert {
		a := &Alert{ID: canonicalMetricStateID(resource, "memory"), Type: "memory", ResourceID: resource, ResourceName: "pve1", Value: 95}
		applyCanonicalIdentity(a, canonicalMetricSpecID(resource, "memory"), "metric-threshold")
		a.Metadata = map[string]interface{}{"resourceType": "node"}
		return a
	}
	offline := func() *Alert {
		a := &Alert{ID: canonicalConnectivityStateID(resource), Type: "connectivity", ResourceID: resource, ResourceName: "pve1", Value: 95}
		applyCanonicalIdentity(a, canonicalConnectivitySpecID(resource), "connectivity")
		return a
	}
	for _, tc := range []struct {
		name     string
		alert    *Alert
		notified time.Duration // before the restart, 0 for never
		held     bool
		want     int
	}{
		{"offline alert sent a minute ago", offline(), time.Minute, false, 0},
		{"offline alert sent hours ago", offline(), 6 * time.Hour, false, 0},
		{"offline alert never sent", offline(), 0, false, 1},
		{"memory alert sent hours ago", metric(), 6 * time.Hour, false, 0},
		{"memory alert never sent", metric(), 0, false, 0},
		// The warning was sent, and the rise to critical waited for a pause to end.
		{"offline alert whose rise to critical was held", offline(), 6 * time.Hour, true, 1},
		{"memory alert whose rise to critical was held", metric(), 6 * time.Hour, true, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			synctest.Test(t, func(t *testing.T) {
				now := time.Now()
				tc.alert.Level, tc.alert.StartTime, tc.alert.LastSeen = AlertLevelCritical, now.Add(-7*time.Hour), now
				if tc.notified > 0 {
					at := now.Add(-tc.notified)
					tc.alert.LastNotified = &at
				}
				tc.alert.NotificationHeld = tc.held
				writeActiveRecoveryFixture(t, dir, []*Alert{tc.alert})
				m := NewManagerWithDataDir(dir)
				defer m.Stop()
				config := m.GetConfig()
				config.Enabled, config.ActivationState = true, ActivationActive
				m.UpdateConfig(config)
				sent := 0
				m.SetAlertCallback(func(*Alert) { sent++ })
				if active := m.GetActiveAlerts(); len(active) != 1 || active[0].NotificationHeld {
					t.Fatalf("restored alerts = %+v, want 1 without the internal mark", active)
				}
				time.Sleep(90 * time.Second)
				synctest.Wait()
				if sent != tc.want {
					t.Fatalf("messages after the restart = %d, want %d", sent, tc.want)
				}
			})
		})
	}
}

// The memory of a node recovered before the restart and its alert is only
// waiting out the recovery window. A reading over the limit still counts.
func TestRestoredMemoryAlertWaitsForAReading(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	synctest.Test(t, func(t *testing.T) {
		config := AlertConfig{Enabled: true, ActivationState: ActivationActive,
			NodeDefaults: ThresholdConfig{Memory: &HysteresisThreshold{Trigger: 85, Clear: 80}},
			Schedule:     ScheduleConfig{Cooldown: 60}}
		node := models.Node{ID: "pve1", Name: "pve1", Status: "online", Memory: models.Memory{Usage: 99, Total: 100}}
		start := func() (*Manager, *int) {
			m := NewManagerWithDataDir(dir)
			m.UpdateConfig(config)
			sent := new(int)
			m.SetAlertCallback(func(*Alert) { *sent++ })
			return m, sent
		}
		before, sent := start()
		before.CheckNode(node)
		time.Sleep(10 * time.Minute)
		before.CheckNode(node)
		synctest.Wait()
		if *sent != 1 {
			t.Fatalf("messages before the restart = %d, want 1", *sent)
		}
		before.Stop()

		after, sent := start()
		defer after.Stop()
		time.Sleep(90 * time.Second)
		node.Memory.Usage = 31
		after.CheckNode(node)
		synctest.Wait()
		if *sent != 0 || len(after.GetActiveAlerts()) != 1 {
			t.Fatalf("after the restart: messages = %d, alerts = %d, want 0 and 1 still recovering", *sent, len(after.GetActiveAlerts()))
		}
		time.Sleep(time.Hour)
		node.Memory.Usage = 99
		after.CheckNode(node)
		synctest.Wait()
		if *sent != 1 {
			t.Fatalf("reminders for a reading over the limit = %d, want 1", *sent)
		}
	})
}

func TestRestoredCriticalAlertRespectsGlobalDisableAndEasedSeverity(t *testing.T) {
	t.Parallel()

	t.Run("global_disabled_holds_until_reenabled", func(t *testing.T) {
		dir := t.TempDir()
		synctest.Test(t, func(t *testing.T) {
			now := time.Now()
			a := &Alert{
				ID:           canonicalConnectivityStateID("pve-paused"),
				Type:         "connectivity",
				Level:        AlertLevelCritical,
				ResourceID:   "pve-paused",
				ResourceName: "pve-paused",
				StartTime:    now.Add(-time.Hour),
				LastSeen:     now,
			}
			applyCanonicalIdentity(a, canonicalConnectivitySpecID("pve-paused"), "connectivity")
			writeActiveRecoveryFixture(t, dir, []*Alert{a})

			m := NewManagerWithDataDir(dir)
			defer m.Stop()
			cfg := m.GetConfig()
			cfg.Enabled = false
			cfg.ActivationState = ActivationActive
			m.UpdateConfig(cfg)

			sent := 0
			m.SetAlertCallback(func(*Alert) { sent++ })

			time.Sleep(15 * time.Second)
			synctest.Wait()
			if sent != 0 {
				t.Fatalf("dispatches while global alerts disabled = %d, want 0", sent)
			}

			// Re-enabling global alerts allows sendHeldNotifications to deliver the held critical alert.
			cfg.Enabled = true
			m.UpdateConfig(cfg)
			m.sendHeldNotifications()
			synctest.Wait()
			if sent != 1 {
				t.Fatalf("dispatches after re-enabling alerts = %d, want 1", sent)
			}
		})
	})

	t.Run("eased_to_warning_before_startup_timer_skips_dispatch", func(t *testing.T) {
		dir := t.TempDir()
		synctest.Test(t, func(t *testing.T) {
			now := time.Now()
			a := &Alert{
				ID:           canonicalConnectivityStateID("pve-eased"),
				Type:         "connectivity",
				Level:        AlertLevelCritical,
				ResourceID:   "pve-eased",
				ResourceName: "pve-eased",
				StartTime:    now.Add(-time.Hour),
				LastSeen:     now,
			}
			applyCanonicalIdentity(a, canonicalConnectivitySpecID("pve-eased"), "connectivity")
			writeActiveRecoveryFixture(t, dir, []*Alert{a})

			m := NewManagerWithDataDir(dir)
			defer m.Stop()
			cfg := m.GetConfig()
			cfg.Enabled = true
			cfg.ActivationState = ActivationActive
			m.UpdateConfig(cfg)

			sent := 0
			m.SetAlertCallback(func(*Alert) { sent++ })

			// Alert eases to warning before the 10-second restored-critical timer elapses.
			m.mu.Lock()
			if active, ok := m.getActiveAlertNoLock(a.ID); ok {
				active.Level = AlertLevelWarning
			}
			m.mu.Unlock()

			time.Sleep(15 * time.Second)
			synctest.Wait()
			if sent != 0 {
				t.Fatalf("dispatches after easing to warning = %d, want 0", sent)
			}
		})
	})
}
