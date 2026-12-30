package alerts

import (
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/alerts/eventlog"
	alertspecs "github.com/rcourtman/pulse-go-rewrite/internal/alerts/specs"
)

func TestQuietHoursDeliverySnapshotIsCurrentIndependentAndReadOnly(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 10, 25, 1, 45, 0, 0, time.UTC)
	quiet := QuietHours{Enabled: true, Start: "01:30", End: "02:00", Timezone: "Europe/London",
		Days: map[string]bool{"sunday": true}, Suppress: QuietHoursSuppression{Storage: true}}
	m := fixedQuietHoursTestManager(t, now, quiet)
	defer m.Stop()
	policy := m.QuietHoursNotificationPolicy()
	for _, tc := range []struct {
		kind  string
		level AlertLevel
		held  bool
	}{
		{"cpu", AlertLevelWarning, true},
		{"cpu", AlertLevelCritical, false},
		{"connectivity", AlertLevelCritical, false},
		{"disk-health", AlertLevelCritical, true},
	} {
		alert := &Alert{ID: tc.kind, Type: tc.kind, Level: tc.level, Acknowledged: true,
			Metadata: map[string]interface{}{MetadataQuietHoursReplayAt: "old-admission", "unchanged": "value"}}
		before := alert.Clone()
		at := policy(alert, now)
		if (at != nil) != tc.held || (at != nil && !at.Equal(time.Date(2026, 10, 25, 2, 1, 0, 0, time.UTC))) {
			t.Fatalf("%s level=%s held=%t replay=%v", tc.kind, tc.level, tc.held, at)
		}
		if !reflect.DeepEqual(before, alert) {
			t.Fatal("delivery policy mutated acknowledgement or original occurrence metadata")
		}
	}
	if at := policy(nil, now); at != nil {
		t.Fatalf("nil alert acquired a hold: %v", at)
	}
	config := m.GetConfig()
	config.Schedule.QuietHours = QuietHours{}
	m.UpdateConfig(config)
	alert := &Alert{Type: "cpu", Level: AlertLevelWarning}
	if at := policy(alert, now); at == nil {
		t.Fatal("immutable policy snapshot changed after configuration update")
	}
	if at := m.QuietHoursNotificationPolicy()(alert, now); at != nil {
		t.Fatal("fresh delivery snapshot did not pick up disabled quiet hours")
	}
}

func TestDeliveryRehearsalUsesPerformanceQuietHoursPolicy(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 11, 16, 18, 0, 0, 0, time.UTC)
	for _, suppressCritical := range []bool{false, true} {
		quiet := QuietHours{Enabled: true, Start: "17:00", End: "20:00", Timezone: "UTC",
			Days: map[string]bool{"monday": true}, Suppress: QuietHoursSuppression{Performance: suppressCritical}}
		m := fixedQuietHoursTestManager(t, now, quiet)
		for _, level := range []AlertLevel{AlertLevelInfo, AlertLevelWarning, AlertLevelCritical} {
			at := m.QuietHoursNotificationPolicy()(&Alert{Type: "notification-rehearsal", Level: level}, now)
			wantHeld := level != AlertLevelCritical || suppressCritical
			if (at != nil) != wantHeld {
				t.Fatalf("level=%s suppressCritical=%t held=%t", level, suppressCritical, at != nil)
			}
		}
		m.Stop()
	}
}

func TestQuietHoursDeliverySnapshotConcurrentConfigUpdates(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 10, 2, 0, 0, 0, 0, time.UTC)
	m := newManagerWithQuietHoursSuppress(t, QuietHoursSuppression{})
	defer m.Stop()
	config := m.GetConfig()
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			for range 20 {
				if i == 0 {
					m.UpdateConfig(config)
				} else {
					at := m.QuietHoursNotificationPolicy()(&Alert{Type: "cpu", Level: AlertLevelWarning}, now)
					if at == nil || !at.After(now) {
						t.Errorf("continuous schedule acquired an invented open minute: %v", at)
					}
				}
			}
		}(i)
	}
	wg.Wait()
}

func fixedQuietHoursTestManager(t *testing.T, now time.Time, quietHours QuietHours) *Manager {
	t.Helper()
	m := newTestManager(t)
	m.now = func() time.Time { return now }
	m.config.Schedule.QuietHours = quietHours
	return m
}

func newManagerWithQuietHoursSuppress(t *testing.T, s QuietHoursSuppression) *Manager {
	t.Helper()
	// The event store prunes old rows at startup using its own wall clock.
	// Freeze policy time at a recent noon, inside the daily window and retention.
	year, month, day := time.Now().UTC().AddDate(0, 0, -1).Date()
	return fixedQuietHoursTestManager(
		t,
		time.Date(year, month, day, 12, 0, 0, 0, time.UTC),
		QuietHours{
			Enabled:  true,
			Start:    "00:00",
			End:      "23:59",
			Timezone: "UTC",
			Days: map[string]bool{
				"monday":    true,
				"tuesday":   true,
				"wednesday": true,
				"thursday":  true,
				"friday":    true,
				"saturday":  true,
				"sunday":    true,
			},
			Suppress: s,
		},
	)
}

func TestShouldSuppressNotificationQuietHours(t *testing.T) {
	t.Parallel()
	t.Run("non-critical alerts suppressed by default", func(t *testing.T) {
		m := newManagerWithQuietHoursSuppress(t, QuietHoursSuppression{})
		alert := &Alert{ID: "warn", Type: "cpu", Level: AlertLevelWarning}
		suppressed, reason := m.shouldSuppressNotificationWithDiagnostics(alert, nil)
		if !suppressed || reason != "non-critical" {
			t.Fatalf("expected non-critical alert to be suppressed, got suppressed=%t reason=%q", suppressed, reason)
		}
	})

	t.Run("critical offline alerts suppressed when configured", func(t *testing.T) {
		m := newManagerWithQuietHoursSuppress(t, QuietHoursSuppression{Offline: true})
		alert := &Alert{ID: "offline", Type: "connectivity", Level: AlertLevelCritical}
		suppressed, reason := m.shouldSuppressNotificationWithDiagnostics(alert, nil)
		if !suppressed || reason != "offline" {
			t.Fatalf("expected offline alert suppression, got suppressed=%t reason=%q", suppressed, reason)
		}
	})

	t.Run("critical performance alerts require opt-in", func(t *testing.T) {
		m := newManagerWithQuietHoursSuppress(t, QuietHoursSuppression{})
		alert := &Alert{ID: "perf", Type: "cpu", Level: AlertLevelCritical}
		suppressed, reason := m.shouldSuppressNotificationWithDiagnostics(alert, nil)
		if suppressed {
			t.Fatalf("expected performance alert not to be suppressed, got reason=%q", reason)
		}
	})

	t.Run("critical performance alerts suppressed when enabled", func(t *testing.T) {
		m := newManagerWithQuietHoursSuppress(t, QuietHoursSuppression{Performance: true})
		alert := &Alert{ID: "perf-enabled", Type: "cpu", Level: AlertLevelCritical}
		suppressed, reason := m.shouldSuppressNotificationWithDiagnostics(alert, nil)
		if !suppressed || reason != "performance" {
			t.Fatalf("expected performance alert suppression, got suppressed=%t reason=%q", suppressed, reason)
		}
	})

	t.Run("critical storage alerts suppressed when enabled", func(t *testing.T) {
		m := newManagerWithQuietHoursSuppress(t, QuietHoursSuppression{Storage: true})
		alert := &Alert{ID: "storage", Type: "usage", Level: AlertLevelCritical}
		suppressed, reason := m.shouldSuppressNotificationWithDiagnostics(alert, nil)
		if !suppressed || reason != "storage" {
			t.Fatalf("expected storage alert suppression, got suppressed=%t reason=%q", suppressed, reason)
		}
	})

	t.Run("public suppression helper defers quiet hours through queue metadata", func(t *testing.T) {
		m := newManagerWithQuietHoursSuppress(t, QuietHoursSuppression{Offline: true})
		alert := &Alert{ID: "offline-public", Type: "connectivity", Level: AlertLevelCritical}
		if m.ShouldSuppressNotification(alert) {
			t.Fatal("expected public quiet-hours helper to defer rather than drop")
		}
		if alert.Metadata[MetadataQuietHoursSuppressed] != true {
			t.Fatalf("expected quiet-hours replay metadata, got %#v", alert.Metadata)
		}
		if alert.Metadata[MetadataQuietHoursSuppressionReason] != "offline" {
			t.Fatalf("expected offline suppression reason, got %#v", alert.Metadata[MetadataQuietHoursSuppressionReason])
		}
	})

	t.Run("dispatch annotates quiet-hours replay instead of dropping callback", func(t *testing.T) {
		m := newManagerWithQuietHoursSuppress(t, QuietHoursSuppression{})
		enableTestAlertEvents(t, m)
		m.config.ActivationState = ActivationActive
		var dispatched *Alert
		m.SetAlertCallback(func(alert *Alert) {
			dispatched = alert
		})

		alert := &Alert{ID: "warn-deferred", Type: "cpu", Level: AlertLevelWarning}
		if !m.dispatchAlert(alert, false) {
			t.Fatal("expected quiet-hours suppressed alert to dispatch for queued replay")
		}
		if dispatched == nil {
			t.Fatal("expected alert callback to receive quiet-hours deferred alert")
		}
		events := queryAlertEvents(t, m, eventlog.Filter{AlertID: alert.ID, Types: []string{eventlog.TypeNotificationDeferred}})
		if len(events) != 1 || events[0].Reason != AlertDeliveryReasonQuietHours+":non-critical" ||
			!strings.Contains(events[0].Message, "whether the alert is still active when quiet hours end") {
			t.Errorf("want one quiet-hours event explaining the recheck, got %+v", events)
		}
		if dispatched.Metadata[MetadataQuietHoursSuppressed] != true {
			t.Fatalf("expected quiet-hours suppression metadata on dispatched alert, got %#v", dispatched.Metadata)
		}
		if dispatched.Metadata[MetadataQuietHoursSuppressionReason] != "non-critical" {
			t.Fatalf("expected non-critical suppression reason, got %#v", dispatched.Metadata[MetadataQuietHoursSuppressionReason])
		}
		rawReplayAt, ok := dispatched.Metadata[MetadataQuietHoursReplayAt].(string)
		if !ok || rawReplayAt == "" {
			t.Fatalf("expected replay timestamp metadata, got %#v", dispatched.Metadata[MetadataQuietHoursReplayAt])
		}
		replayAt, err := time.Parse(time.RFC3339, rawReplayAt)
		if err != nil {
			t.Fatalf("expected RFC3339 replay timestamp, got %q: %v", rawReplayAt, err)
		}
		if !replayAt.After(m.now()) {
			t.Fatalf("expected replay timestamp after quiet-hours suppression time, got %s", replayAt)
		}
	})

	t.Run("resolved notifications are suppressed for acknowledged alerts", func(t *testing.T) {
		m := newManagerWithQuietHoursSuppress(t, QuietHoursSuppression{})
		alert := &Alert{
			ID:           "resolved-ack",
			Type:         "cpu",
			Level:        AlertLevelCritical,
			Acknowledged: true,
			LastNotified: ptrTime(time.Now().Add(-time.Minute)),
		}
		if !m.ShouldSuppressResolvedNotification(alert) {
			t.Fatal("expected recovery notification to be suppressed for acknowledged alert")
		}
	})

	t.Run("resolved notifications are not dropped when firing alert was deferred for quiet hours", func(t *testing.T) {
		m := newManagerWithQuietHoursSuppress(t, QuietHoursSuppression{})
		alert := &Alert{
			ID:    "resolved-deferred",
			Type:  "cpu",
			Level: AlertLevelWarning,
			Metadata: map[string]interface{}{
				MetadataQuietHoursSuppressed:        true,
				MetadataQuietHoursSuppressionReason: "non-critical",
				MetadataQuietHoursReplayAt:          m.now().Add(time.Hour).UTC().Format(time.RFC3339),
			},
		}
		if m.ShouldSuppressResolvedNotification(alert) {
			t.Fatal("expected recovery notification to enter quiet-hours replay queue")
		}
	})

	t.Run("manual re-dispatch of offline alert keeps quiet-hours replay metadata", func(t *testing.T) {
		m := newManagerWithQuietHoursSuppress(t, QuietHoursSuppression{Offline: true})
		m.config.ActivationState = ActivationActive

		received := make(chan *Alert, 1)
		m.SetAlertCallback(func(alert *Alert) {
			received <- alert
		})

		state, alert := testNewCanonicalAlert("pbs1", canonicalConnectivitySpecID("pbs1"), string(alertspecs.AlertSpecKindConnectivity), "offline")
		alert.Level = AlertLevelCritical
		alert.Metadata = map[string]interface{}{
			"resourceType": "pbs",
		}

		m.mu.Lock()
		m.setActiveAlertNoLock(state, alert)
		m.mu.Unlock()

		m.NotifyExistingAlert(state)

		select {
		case dispatched := <-received:
			if dispatched.Metadata[MetadataQuietHoursSuppressed] != true {
				t.Fatalf("expected quiet-hours replay metadata, got %#v", dispatched.Metadata)
			}
			if dispatched.Metadata[MetadataQuietHoursSuppressionReason] != "offline" {
				t.Fatalf("expected offline suppression reason, got %#v", dispatched.Metadata[MetadataQuietHoursSuppressionReason])
			}
			rawReplayAt, ok := dispatched.Metadata[MetadataQuietHoursReplayAt].(string)
			if !ok || rawReplayAt == "" {
				t.Fatalf("expected quiet-hours replay timestamp, got %#v", dispatched.Metadata[MetadataQuietHoursReplayAt])
			}
			replayAt, err := time.Parse(time.RFC3339, rawReplayAt)
			if err != nil {
				t.Fatalf("expected RFC3339 replay timestamp, got %q: %v", rawReplayAt, err)
			}
			if !replayAt.After(m.now()) {
				t.Fatalf("expected replay timestamp after quiet-hours dispatch time, got %s", replayAt)
			}
		case <-time.After(time.Second):
			t.Fatal("expected quiet-hours annotated re-dispatch callback")
		}
	})
}

func TestIsInQuietHours(t *testing.T) {
	t.Parallel()
	// t.Parallel()

	t.Run("disabled returns false", func(t *testing.T) {
		m := fixedQuietHoursTestManager(t,
			time.Date(2026, time.April, 12, 12, 0, 0, 0, time.UTC),
			QuietHours{Enabled: false},
		)
		result := m.isInQuietHoursWithDiagnostics(nil)

		if result {
			t.Errorf("isInQuietHoursWithDiagnostics() = true, want false when disabled")
		}
	})

	t.Run("invalid timezone falls back to local", func(t *testing.T) {
		m := fixedQuietHoursTestManager(t,
			time.Date(2026, time.April, 12, 12, 0, 0, 0, time.Local),
			QuietHours{
				Enabled:  true,
				Start:    "00:00",
				End:      "23:59",
				Timezone: "Invalid/Timezone",
				Days: map[string]bool{
					"monday": true, "tuesday": true, "wednesday": true,
					"thursday": true, "friday": true, "saturday": true, "sunday": true,
				},
			},
		)

		result := m.isInQuietHoursWithDiagnostics(nil)
		if !result {
			t.Errorf("isInQuietHoursWithDiagnostics() = false, want true (invalid timezone should fall back to local)")
		}
	})

	t.Run("day not enabled returns false", func(t *testing.T) {
		now := time.Date(2026, time.April, 13, 12, 0, 0, 0, time.UTC)
		currentDay := now.Format("Monday")
		m := fixedQuietHoursTestManager(t, now, QuietHours{
			Enabled:  true,
			Start:    "00:00",
			End:      "23:59",
			Timezone: "UTC",
			Days:     map[string]bool{}, // No days enabled
		})
		result := m.isInQuietHoursWithDiagnostics(nil)

		if result {
			t.Errorf("isInQuietHoursWithDiagnostics() = true, want false (day %s not enabled)", currentDay)
		}
	})

	t.Run("invalid start time returns false", func(t *testing.T) {
		m := fixedQuietHoursTestManager(t,
			time.Date(2026, time.April, 12, 12, 0, 0, 0, time.UTC),
			QuietHours{
				Enabled:  true,
				Start:    "invalid",
				End:      "23:59",
				Timezone: "UTC",
				Days: map[string]bool{
					"monday": true, "tuesday": true, "wednesday": true,
					"thursday": true, "friday": true, "saturday": true, "sunday": true,
				},
			},
		)
		result := m.isInQuietHoursWithDiagnostics(nil)

		if result {
			t.Errorf("isInQuietHoursWithDiagnostics() = true, want false (invalid start time)")
		}
	})

	t.Run("invalid end time returns false", func(t *testing.T) {
		m := fixedQuietHoursTestManager(t,
			time.Date(2026, time.April, 12, 12, 0, 0, 0, time.UTC),
			QuietHours{
				Enabled:  true,
				Start:    "00:00",
				End:      "invalid",
				Timezone: "UTC",
				Days: map[string]bool{
					"monday": true, "tuesday": true, "wednesday": true,
					"thursday": true, "friday": true, "saturday": true, "sunday": true,
				},
			},
		)
		result := m.isInQuietHoursWithDiagnostics(nil)

		if result {
			t.Errorf("isInQuietHoursWithDiagnostics() = true, want false (invalid end time)")
		}
	})

	t.Run("overnight quiet hours spanning midnight", func(t *testing.T) {
		m := fixedQuietHoursTestManager(t,
			time.Date(2026, time.April, 12, 23, 30, 0, 0, time.UTC),
			QuietHours{
				Enabled:  true,
				Start:    "22:00",
				End:      "06:00", // End before start = overnight
				Timezone: "UTC",
				Days: map[string]bool{
					"monday": true, "tuesday": true, "wednesday": true,
					"thursday": true, "friday": true, "saturday": true, "sunday": true,
				},
			},
		)
		if !m.isInQuietHoursWithDiagnostics(nil) {
			t.Errorf("isInQuietHoursWithDiagnostics() = false, want true for overnight quiet hours")
		}
	})

	t.Run("normal daytime quiet hours", func(t *testing.T) {
		m := fixedQuietHoursTestManager(t,
			time.Date(2026, time.April, 12, 10, 0, 0, 0, time.UTC),
			QuietHours{
				Enabled:  true,
				Start:    "09:00",
				End:      "17:00",
				Timezone: "UTC",
				Days: map[string]bool{
					"monday": true, "tuesday": true, "wednesday": true,
					"thursday": true, "friday": true, "saturday": true, "sunday": true,
				},
			},
		)
		if !m.isInQuietHoursWithDiagnostics(nil) {
			t.Errorf("isInQuietHoursWithDiagnostics() = false, want true for daytime quiet hours")
		}
	})

	t.Run("outside quiet hours window", func(t *testing.T) {
		m := fixedQuietHoursTestManager(t,
			time.Date(2026, time.April, 12, 4, 0, 0, 0, time.UTC),
			QuietHours{
				Enabled:  true,
				Start:    "03:00",
				End:      "03:01",
				Timezone: "UTC",
				Days: map[string]bool{
					"monday": true, "tuesday": true, "wednesday": true,
					"thursday": true, "friday": true, "saturday": true, "sunday": true,
				},
			},
		)
		result := m.isInQuietHoursWithDiagnostics(nil)
		if result {
			t.Errorf("isInQuietHoursWithDiagnostics() = true, want false outside the configured window")
		}
	})

	t.Run("end minute remains inclusive", func(t *testing.T) {
		m := fixedQuietHoursTestManager(t,
			time.Date(2026, time.April, 12, 23, 59, 31, 0, time.UTC),
			QuietHours{
				Enabled:  true,
				Start:    "00:00",
				End:      "23:59",
				Timezone: "UTC",
				Days: map[string]bool{
					"monday": true, "tuesday": true, "wednesday": true,
					"thursday": true, "friday": true, "saturday": true, "sunday": true,
				},
			},
		)
		if !m.isInQuietHoursWithDiagnostics(nil) {
			t.Errorf("isInQuietHoursWithDiagnostics() = false, want true through the configured end minute")
		}
	})
}

// Local-clock schedules apply to both copies of a repeated minute. Missing
// minutes do not move a configured start or end into some other wall-clock hour.
func TestQuietHoursDaylightSavingClockAndReplay(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, zone, start, end, now, replay string
		quiet                               bool
	}{
		{"london-first-repeated-hour", "Europe/London", "01:00", "02:00", "2026-10-25T00:30:00Z", "2026-10-25T02:01:00Z", true},
		{"london-second-repeated-hour", "Europe/London", "01:00", "02:00", "2026-10-25T01:30:00Z", "2026-10-25T02:01:00Z", true},
		{"london-first-repeated-end", "Europe/London", "00:00", "01:30", "2026-10-25T00:15:00Z", "2026-10-25T00:31:00Z", true},
		{"london-second-repeated-end", "Europe/London", "00:00", "01:30", "2026-10-25T01:15:00Z", "2026-10-25T01:31:00Z", true},
		{"london-after-first-end", "Europe/London", "00:00", "01:30", "2026-10-25T00:45:00Z", "", false},
		{"london-after-second-end", "Europe/London", "00:00", "01:30", "2026-10-25T01:45:00Z", "", false},
		{"london-missing-start", "Europe/London", "01:30", "02:30", "2026-03-29T01:15:00Z", "2026-03-29T01:31:00Z", true},
		{"london-missing-end-replay", "Europe/London", "00:00", "01:30", "2026-03-29T00:55:30Z", "2026-03-29T01:00:00Z", true},
		{"london-after-missing-end", "Europe/London", "00:00", "01:30", "2026-03-29T01:15:00Z", "", false},
		{"london-overnight-missing-end", "Europe/London", "22:00", "01:30", "2026-03-28T23:00:00Z", "2026-03-29T01:00:00Z", true},
		{"london-overnight-repeated-end", "Europe/London", "22:00", "01:30", "2026-10-24T23:15:00Z", "2026-10-25T00:31:00Z", true},
		{"london-end-minute-before-jump", "Europe/London", "00:00", "00:59", "2026-03-29T00:59:59Z", "2026-03-29T01:00:00Z", true},
		{"new-york-first-repeated-end", "America/New_York", "00:00", "01:30", "2026-11-01T05:15:00Z", "2026-11-01T05:31:00Z", true},
		{"new-york-second-repeated-end", "America/New_York", "00:00", "01:30", "2026-11-01T06:15:00Z", "2026-11-01T06:31:00Z", true},
		{"new-york-after-first-end", "America/New_York", "00:00", "01:30", "2026-11-01T05:45:00Z", "", false},
		{"new-york-after-second-end", "America/New_York", "00:00", "01:30", "2026-11-01T06:45:00Z", "", false},
		{"new-york-missing-start", "America/New_York", "02:30", "03:30", "2026-03-08T07:15:00Z", "2026-03-08T07:31:00Z", true},
		{"new-york-missing-end", "America/New_York", "00:00", "02:30", "2026-03-08T06:55:00Z", "2026-03-08T07:00:00Z", true},
		{"new-york-after-missing-end", "America/New_York", "00:00", "02:30", "2026-03-08T07:15:00Z", "", false},
		{"lord-howe-first-repeated-half-hour", "Australia/Lord_Howe", "01:30", "02:00", "2026-04-04T14:40:00Z", "2026-04-04T15:31:00Z", true},
		{"lord-howe-second-repeated-half-hour", "Australia/Lord_Howe", "01:30", "02:00", "2026-04-04T15:10:00Z", "2026-04-04T15:31:00Z", true},
		{"lord-howe-missing-start", "Australia/Lord_Howe", "02:00", "02:45", "2026-10-03T15:35:00Z", "2026-10-03T15:46:00Z", true},
		{"lord-howe-after-missing-end", "Australia/Lord_Howe", "00:00", "02:15", "2026-10-03T15:40:00Z", "", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			now, err := time.Parse(time.RFC3339, tc.now)
			if err != nil {
				t.Fatal(err)
			}
			m := newTestManager(t)
			m.now = func() time.Time { return now }
			cfg := m.GetConfig()
			cfg.Schedule.QuietHours = QuietHours{Enabled: true, Start: tc.start, End: tc.end, Timezone: tc.zone,
				Days: map[string]bool{"monday": true, "tuesday": true, "wednesday": true, "thursday": true, "friday": true, "saturday": true, "sunday": true}}
			m.UpdateConfig(cfg)
			m.mu.Lock()
			defer m.mu.Unlock()
			if got := m.isInQuietHoursWithDiagnostics(nil); got != tc.quiet {
				t.Errorf("quiet at %s for %s %s-%s = %v, want %v", now, tc.zone, tc.start, tc.end, got, tc.quiet)
			}
			if tc.replay == "" {
				return
			}
			want, err := time.Parse(time.RFC3339, tc.replay)
			if err != nil {
				t.Fatal(err)
			}
			got := m.quietHoursReplayAtWithDiagnostics(nil)
			if !got.Equal(want) {
				t.Errorf("replay = %s, want first eligible real minute %s", got, want)
			}
			if !got.After(now) {
				t.Error("replay must be in the future")
			}
			now = want.Add(-time.Nanosecond)
			if !m.isInQuietHoursWithDiagnostics(nil) {
				t.Error("quiet hours ended before the final included minute finished")
			}
			now = want
			if m.isInQuietHoursWithDiagnostics(nil) {
				t.Error("computed replay minute is still quiet")
			}
		})
	}
}

func TestQuietHoursOvernightSelectedCalendarDays(t *testing.T) {
	t.Parallel()
	m := newTestManager(t)
	now := time.Date(2026, 10, 2, 23, 30, 0, 0, time.UTC) // Friday
	m.now = func() time.Time { return now }
	cfg := m.GetConfig()
	cfg.Schedule.QuietHours = QuietHours{Enabled: true, Start: "22:00", End: "06:00", Timezone: "UTC", Days: map[string]bool{"friday": true}}
	m.UpdateConfig(cfg)
	m.mu.Lock()
	defer m.mu.Unlock()
	if !m.isInQuietHoursWithDiagnostics(nil) {
		t.Fatal("selected Friday evening must be quiet")
	}
	want := time.Date(2026, 10, 3, 0, 0, 0, 0, time.UTC)
	if got := m.quietHoursReplayAtWithDiagnostics(nil); !got.Equal(want) {
		t.Fatalf("unselected Saturday must end suppression at midnight: got %s, want %s", got, want)
	}
	now = want
	if m.isInQuietHoursWithDiagnostics(nil) {
		t.Fatal("overnight settings must not silently enable an unselected day")
	}
	now = now.AddDate(0, 0, 6).Add(6*time.Hour + 59*time.Second) // Friday's inclusive 06:00 minute
	if !m.isInQuietHoursWithDiagnostics(nil) || !m.quietHoursReplayAtWithDiagnostics(nil).Equal(now.Truncate(time.Minute).Add(time.Minute)) {
		t.Fatal("selected morning must keep the inclusive end minute")
	}
}

func TestQuietHoursReplaySkipsNonexistentGap(t *testing.T) {
	t.Parallel()
	// This overnight window has a one-minute daily gap, 01:29. London's
	// spring jump skips that entire gap, so the next real exit is Monday.
	now := time.Date(2026, 3, 28, 23, 0, 0, 0, time.UTC)
	m := fixedQuietHoursTestManager(t, now, QuietHours{Enabled: true, Start: "01:30", End: "01:28", Timezone: "Europe/London",
		Days: map[string]bool{"saturday": true, "sunday": true, "monday": true}})
	want := time.Date(2026, 3, 30, 0, 29, 0, 0, time.UTC)
	if !m.isInQuietHoursWithDiagnostics(nil) || !m.quietHoursReplayAtWithDiagnostics(nil).Equal(want) {
		t.Fatalf("skipped gap must not release a notification into quiet hours: replay=%s want=%s", m.quietHoursReplayAtWithDiagnostics(nil), want)
	}
}

func TestQuietHoursFullDayRetainsDailyReplayBoundary(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ start, end, now, replay string }{
		{"00:00", "23:59", "2026-10-01T12:30:00Z", "2026-10-02T00:00:00Z"},
		{"22:00", "21:59", "2026-10-01T23:30:00Z", "2026-10-02T22:00:00Z"},
		{"22:00", "21:59", "2026-10-01T12:30:00Z", "2026-10-01T22:00:00Z"},
	} {
		t.Run(tc.start+"/"+tc.now, func(t *testing.T) {
			now, _ := time.Parse(time.RFC3339, tc.now)
			want, _ := time.Parse(time.RFC3339, tc.replay)
			m := fixedQuietHoursTestManager(t, now, QuietHours{Enabled: true, Start: tc.start, End: tc.end, Timezone: "UTC", Days: map[string]bool{"thursday": true, "friday": true}})
			if !m.isInQuietHoursWithDiagnostics(nil) || !m.quietHoursReplayAtWithDiagnostics(nil).Equal(want) {
				t.Fatalf("daily replay changed: %s, want %s", m.quietHoursReplayAtWithDiagnostics(nil), want)
			}
		})
	}
}

func TestQuietHoursClockDispatchAndDiagnosis(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, now, start, end, replay string
		quiet                         bool
	}{
		{"repeated-hour", "2026-10-25T00:30:00Z", "01:00", "02:00", "2026-10-25T02:01:00Z", true},
		{"skipped-end", "2026-03-29T00:55:00Z", "00:00", "01:30", "2026-03-29T01:00:00Z", true},
		{"after-skipped-end", "2026-03-29T01:15:00Z", "00:00", "01:30", "", false},
	} {
		for _, critical := range []bool{false, true} {
			name := tc.name + "/warning"
			if critical {
				name = tc.name + "/unsuppressed-critical"
			}
			t.Run(name, func(t *testing.T) {
				now, _ := time.Parse(time.RFC3339, tc.now)
				m := newTestManager(t)
				m.now = func() time.Time { return now }
				cfg := m.GetConfig()
				cfg.Enabled = true
				cfg.ActivationState = ActivationActive
				cfg.FlappingEnabled = false
				cfg.Schedule.QuietHours = QuietHours{Enabled: true, Start: tc.start, End: tc.end, Timezone: "Europe/London", Days: map[string]bool{"sunday": true}}
				m.UpdateConfig(cfg)
				_, alert := testNewCanonicalAlert("vm-100", "vm-100-cpu", "vm", "cpu")
				alert.Level = AlertLevelWarning
				if critical {
					alert.Level = AlertLevelCritical
				}
				alert.StartTime = now
				alert.LastSeen = now
				// Old metadata must be cleared when quiet hours no longer apply.
				alert.Metadata = map[string]interface{}{MetadataQuietHoursSuppressed: true, MetadataQuietHoursReplayAt: "2099-01-01T00:00:00Z"}
				m.mu.Lock()
				m.setActiveAlertNoLock(alert.ID, alert)
				m.mu.Unlock()
				deferred := tc.quiet && !critical
				diagnosis, found := m.DiagnoseAlertDelivery(alert.ID)
				if !found {
					t.Fatal("active occurrence unavailable")
				}
				if deferred {
					want, _ := time.Parse(time.RFC3339, tc.replay)
					if diagnosis.Status != AlertDeliveryStatusDeferred || diagnosis.Reason != AlertDeliveryReasonQuietHours+":non-critical" || diagnosis.QuietHoursReplayAt == nil || !diagnosis.QuietHoursReplayAt.Equal(want) {
						t.Fatalf("diagnosis disagrees with local-clock policy: %+v", diagnosis)
					}
				} else if diagnosis.Status != AlertDeliveryStatusWouldSend || diagnosis.Reason != AlertDeliveryReasonReady {
					t.Fatalf("eligible alert was diagnosed as held: %+v", diagnosis)
				}
				var dispatched *Alert
				m.SetAlertCallback(func(a *Alert) { dispatched = a })
				m.mu.Lock()
				admitted := m.dispatchAlert(alert, false)
				m.mu.Unlock()
				if !admitted || dispatched == nil {
					t.Fatal("quiet-hours replay must enter the existing delivery pipeline, not be dropped")
				}
				if deferred {
					if dispatched.Metadata[MetadataQuietHoursSuppressed] != true || dispatched.Metadata[MetadataQuietHoursReplayAt] != tc.replay {
						t.Fatalf("pipeline replay timestamp = %#v, want %s", dispatched.Metadata, tc.replay)
					}
					// Dispatch sets LastNotified even though the queue must wait.
					// The limit on reminders must not hide that first hold.
					got, ok := m.DiagnoseAlertDelivery(alert.ID)
					if !ok || got.LastNotified == nil || got.Status != AlertDeliveryStatusDeferred ||
						got.QuietHoursReplayAt == nil || !got.QuietHoursReplayAt.Equal(*diagnosis.QuietHoursReplayAt) {
						t.Errorf("diagnosis lost quiet hours after dispatch: %+v", got)
					}
				} else if hasQuietHoursNotificationReplay(dispatched) {
					t.Fatalf("eligible alert kept stale deferral metadata: %#v", dispatched.Metadata)
				}
				// Escalation/bypass sends consult this same public helper.
				bypass := cloneAlertForOutput(dispatched)
				if m.ShouldSuppressNotification(bypass) || hasQuietHoursNotificationReplay(bypass) != deferred {
					t.Fatal("public bypass helper did not apply the same clock policy")
				}
			})
		}
	}
}

func TestQuietHoursDiagnosisDistinguishesHeldDispatchFromReminder(t *testing.T) {
	t.Parallel()
	m, now := newDeliveryDiagnosisManager(t)
	cfg := m.GetConfig()
	cfg.Schedule.Cooldown = 0
	cfg.Schedule.MaxAlertsHour = 1
	cfg.Schedule.QuietHours = QuietHours{
		Enabled: true, Start: "11:00", End: "12:29", Timezone: "UTC",
		Days: map[string]bool{"monday": true},
	}
	m.UpdateConfig(cfg)
	m.now = func() time.Time { return now }
	last := now.Add(-time.Minute)
	for _, tc := range []struct {
		id     string
		replay time.Duration
		want   string
	}{
		{"already-sent", 0, AlertDeliveryReasonCooldown},
		{"expired", -time.Minute, AlertDeliveryReasonCooldown},
		{"original-end-moved", time.Hour, AlertDeliveryReasonQuietHours + ":non-critical"},
	} {
		// Saving the schedule also reevaluates thresholds. Keep these
		// alerts above the limit so the post-save checks have live rows.
		a := &Alert{
			ID: tc.id, ResourceID: tc.id, Type: "cpu", Level: AlertLevelWarning,
			Value: 87, Threshold: 80, StartTime: last, LastSeen: now, LastNotified: &last,
		}
		if tc.replay != 0 {
			markQuietHoursNotificationReplay(a, "non-critical", now.Add(tc.replay))
		}
		addDeliveryDiagnosisAlert(m, a)
		if tc.replay > 0 {
			m.mu.Lock()
			m.alertRateLimit[canonicalTrackingKeyForAlert(a)] = []time.Time{last}
			m.mu.Unlock()
		}
		d, ok := m.DiagnoseAlertDelivery(a.ID)
		if !ok || d.Reason != tc.want {
			t.Errorf("%s: %+v, want %s", a.ID, d, tc.want)
		}
		if tc.want == AlertDeliveryReasonCooldown && (d.NextEligibleAt != nil ||
			!strings.Contains(d.Message, "Reminders are off") || !strings.Contains(d.Message, "Recent delivery activity")) {
			t.Errorf("disabled reminders must not imply the first send is waiting: %+v", d)
		}
		if tc.replay > 0 && (d.QuietHoursReplayAt == nil || !d.QuietHoursReplayAt.Equal(now.Add(30*time.Minute))) {
			t.Errorf("expected the current schedule, got %+v", d)
		}
	}
	cfg.Schedule.QuietHours.Enabled = false
	m.UpdateConfig(cfg)
	m.now = func() time.Time { return now }
	diagnoses := m.DiagnoseActiveAlertDeliveries()
	if len(diagnoses) != 3 {
		t.Fatalf("schedule edit left %d active alerts, want 3", len(diagnoses))
	}
	for _, d := range diagnoses {
		if d.QuietHoursReplayAt != nil || d.Status == AlertDeliveryStatusDeferred {
			t.Errorf("stale quiet hours after turning them off: %+v", d)
		}
	}

	cfg.Schedule.Cooldown = 5
	m.UpdateConfig(cfg)
	m.now = func() time.Time { return now }
	d, ok := m.DiagnoseAlertDelivery("already-sent")
	if !ok || d.Reason != AlertDeliveryReasonCooldown || d.NextEligibleAt == nil ||
		!d.NextEligibleAt.Equal(last.Add(5*time.Minute)) || !strings.Contains(d.Message, "reminders") {
		t.Errorf("a reminder delay must name what waits and preserve the deadline: %+v", d)
	}
}

func TestQuietHoursConcurrentUncachedReaders(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 10, 25, 0, 30, 0, 0, time.UTC)
	m := fixedQuietHoursTestManager(t, now, QuietHours{Enabled: true, Start: "01:00", End: "02:00", Timezone: "Europe/London", Days: map[string]bool{"sunday": true}})
	start := make(chan struct{})
	var wg sync.WaitGroup
	for worker := 0; worker < 32; worker++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			for i := 0; i < 25; i++ {
				alert := &Alert{ID: "uncached-reader", Type: "cpu", Level: AlertLevelWarning}
				if m.ShouldSuppressNotification(alert) || alert.Metadata[MetadataQuietHoursReplayAt] != "2026-10-25T02:01:00Z" {
					t.Error("concurrent reader disagrees with quiet-hours replay")
					return
				}
			}
		}()
	}
	close(start)
	wg.Wait()
	if m.quietHoursLoc != nil {
		t.Fatal("read-locked evaluation mutated the configuration-owned location cache")
	}
}

func hasQuietHoursNotificationReplay(alert *Alert) bool {
	if alert == nil || alert.Metadata == nil {
		return false
	}
	if replayAt, ok := alert.Metadata[MetadataQuietHoursReplayAt].(string); ok && strings.TrimSpace(replayAt) != "" {
		return true
	}
	if suppressed, ok := alert.Metadata[MetadataQuietHoursSuppressed].(bool); ok {
		return suppressed
	}
	return false
}
