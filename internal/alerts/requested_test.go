package alerts

import (
	"sync/atomic"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/unifiedresources"
)

func newRequestedTestManager(t *testing.T) (*Manager, *[]string) {
	t.Helper()
	m := NewManagerWithDataDir(t.TempDir())
	t.Cleanup(m.Stop)
	config := m.GetConfig()
	config.Enabled, config.ActivationState = true, ActivationActive
	m.UpdateConfig(config)
	sent := &[]string{}
	m.SetAlertCallback(func(alert *Alert) { *sent = append(*sent, alert.Type) })
	m.SetResourceIntentIdentityResolver(func(ref string) (string, bool) {
		return "system-container-1", ref == "lab:pve1:101" || ref == "system-container-1"
	})
	return m, sent
}

func requestedAlert(alertType string, threshold float64, mountpoint string) RequestedAlert {
	return RequestedAlert{
		RequestID: "o1", Request: "Tell me", Type: alertType, Level: AlertLevelWarning,
		Resource: unifiedresources.Resource{ID: "system-container-1", Name: "pihole", Type: unifiedresources.ResourceTypeSystemContainer},
		Message:  "pihole needs a look.", Threshold: threshold, Mountpoint: mountpoint,
	}
}

func (m *Manager) dispatchForTest(alert *Alert) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.setActiveAlertNoLock(alert.ID, alert)
	m.dispatchAlertLocked(alert, false, nil)
}

func pulseAlert(alertType, resourceID string, level AlertLevel, threshold float64, mountpoint string) *Alert {
	now := time.Now()
	return &Alert{ID: "pulse-own-alert", Type: alertType, Level: level, ResourceID: resourceID, ResourceName: "pihole", Node: "pve1",
		Threshold: threshold, StartTime: now, LastSeen: now, Metadata: map[string]interface{}{"mountpoint": mountpoint, "resourceType": "system-container"}}
}

func TestRequestedAlertTellsOnceWhicheverComesFirst(t *testing.T) {
	const guest, disk = "lab:pve1:101", "lab:pve1:101-disk-data"
	for name, tc := range map[string]struct {
		request RequestedAlert
		own     *Alert
		// told counts notifications when the request, or Pulse's alert, is first.
		requestFirst, ownFirst int
	}{
		"stopped":            {requestedAlert(RequestedDownAlertType, 0, ""), pulseAlert("powered-off", guest, AlertLevelWarning, 0, ""), 1, 1},
		"more serious":       {requestedAlert(RequestedDownAlertType, 0, ""), pulseAlert("powered-off", guest, AlertLevelCritical, 0, ""), 2, 1},
		"higher limit":       {requestedAlert(RequestedDiskAlertType, 95, ""), pulseAlert("disk", disk, AlertLevelWarning, 90, "/data"), 1, 2},
		"lower limit":        {requestedAlert(RequestedDiskAlertType, 80, ""), pulseAlert("disk", disk, AlertLevelWarning, 90, "/data"), 2, 1},
		"other filesystem":   {requestedAlert(RequestedDiskAlertType, 90, "/"), pulseAlert("disk", disk, AlertLevelWarning, 90, "/data"), 2, 2},
		"other condition":    {requestedAlert(RequestedCPUAlertType, 80, ""), pulseAlert("memory", guest, AlertLevelWarning, 80, ""), 2, 2},
		"other machine":      {requestedAlert(RequestedDownAlertType, 0, ""), pulseAlert("powered-off", "lab:pve1:102", AlertLevelWarning, 0, ""), 2, 2},
		"a forecast is news": {requestedAlert(RequestedDiskForecastAlertType, 0, ""), pulseAlert("disk", disk, AlertLevelWarning, 90, ""), 2, 2},
	} {
		t.Run(name, func(t *testing.T) {
			m, sent := newRequestedTestManager(t)
			m.RaiseRequestedAlert(tc.request, time.Now())
			m.RaiseRequestedAlert(tc.request, time.Now())
			m.dispatchForTest(tc.own.Clone())
			if len(*sent) != tc.requestFirst {
				t.Errorf("request first: sent %v, want %d", *sent, tc.requestFirst)
			}

			m, sent = newRequestedTestManager(t)
			m.dispatchForTest(tc.own.Clone())
			if _, told := m.RaiseRequestedAlert(tc.request, time.Now()); !told {
				t.Error("the request does not know since when they were told")
			}
			if len(*sent) != tc.ownFirst {
				t.Errorf("Pulse's alert first: sent %v, want %d", *sent, tc.ownFirst)
			}
		})
	}
}

func TestRequestedAlertIsNotAnsweredByAnAlertNobodyGot(t *testing.T) {
	m, sent := newRequestedTestManager(t)
	own := pulseAlert("powered-off", "lab:pve1:101", AlertLevelWarning, 0, "")
	m.mu.Lock()
	m.setActiveAlertNoLock(own.ID, own)
	m.mu.Unlock()
	config := m.GetConfig()
	config.ActivationState = ActivationPending
	m.UpdateConfig(config)
	m.RaiseRequestedAlert(requestedAlert(RequestedDownAlertType, 0, ""), time.Now())
	if len(*sent) != 0 || len(m.GetActiveAlerts()) != 1 {
		t.Fatalf("two lines for one problem while notifications are off: %+v", m.GetActiveAlerts())
	}
	config.ActivationState = ActivationActive
	m.UpdateConfig(config)
	m.RaiseRequestedAlert(requestedAlert(RequestedDownAlertType, 0, ""), time.Now())
	if len(*sent) != 1 || (*sent)[0] != RequestedDownAlertType {
		t.Fatalf("sent %v", *sent)
	}
}

func TestRequestedAlertOutlivesSettingsAndSweeps(t *testing.T) {
	m, sent := newRequestedTestManager(t)
	m.RaiseRequestedAlert(requestedAlert(RequestedDownAlertType, 0, ""), time.Now())
	config := m.GetConfig()
	config.DisableAllGuests, config.DisableAllGuestsOffline = true, true
	m.UpdateConfig(config)
	m.CleanupAlertsForNodes(map[string]bool{"elsewhere": true})
	if open := m.RequestedAlertsOpen("o1"); len(open) != 1 || len(*sent) != 1 {
		t.Fatalf("open %v, sent %v", open, *sent)
	}

	var recovered atomic.Int32
	m.SetResolvedCallback(func(string) { recovered.Add(1) })
	m.RecoverRequestedAlert("o1", "system-container-1", time.Now())
	if open := m.RequestedAlertsOpen("o1"); len(open) != 0 {
		t.Fatalf("still open: %v", open)
	}
	deadline := time.Now().Add(5 * time.Second)
	for recovered.Load() == 0 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if recovered.Load() != 1 {
		t.Fatalf("recovered %d times", recovered.Load())
	}
}

func TestRequestedAlertWaitsForQuietHours(t *testing.T) {
	m, _ := newRequestedTestManager(t)
	config := m.GetConfig()
	config.Schedule.QuietHours.Enabled = true
	config.Schedule.QuietHours.Start, config.Schedule.QuietHours.End = "00:00", "23:59"
	config.Schedule.QuietHours.Timezone = "UTC"
	config.Schedule.QuietHours.Days = map[string]bool{"monday": true, "tuesday": true, "wednesday": true, "thursday": true, "friday": true, "saturday": true, "sunday": true}
	m.UpdateConfig(config)
	m.now = func() time.Time { return time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC) }
	m.RaiseRequestedAlert(requestedAlert(RequestedDownAlertType, 0, ""), time.Now())
	open := m.GetActiveAlerts()
	if len(open) != 1 || !hasQuietHoursNotificationReplay(&open[0]) {
		t.Fatalf("not held for the end of quiet hours: %+v", open)
	}
}

func TestRequestedAlertLeavesRoomForTheCriticalOne(t *testing.T) {
	m, _ := newRequestedTestManager(t)
	sent := make(chan string, 50)
	m.SetAlertCallback(func(alert *Alert) { sent <- alert.Type + " " + string(alert.Level) })
	config := m.GetConfig()
	config.TimeThresholds = map[string]int{}
	config.MetricTimeThresholds = map[string]map[string]int{"all": {"memory": 0}}
	m.UpdateConfig(config)
	limit := &HysteresisThreshold{Trigger: 85, Clear: 80}
	m.RaiseRequestedAlert(requestedAlert(RequestedMemoryAlertType, 85, ""), time.Now())
	for range config.Schedule.MaxAlertsHour + 5 {
		m.checkMetric("lab:pve1:101", "pihole", "pve1", "lab", "guest", "memory", 88, limit, nil)
	}
	m.checkMetric("lab:pve1:101", "pihole", "pve1", "lab", "guest", "memory", 99, limit, nil)
	for _, want := range []string{"requested-memory warning", "memory critical"} {
		select {
		case got := <-sent:
			if got != want {
				t.Fatalf("sent %q, want %q", got, want)
			}
		case <-time.After(5 * time.Second):
			t.Fatalf("%q was never sent", want)
		}
	}
}

func TestCriticalLevelIsToldWhenSendingWasRefusedBefore(t *testing.T) {
	for name, setup := range map[string]func(*Manager, func(float64)){
		"snoozed": func(m *Manager, check func(float64)) {
			id := m.GetActiveAlerts()[0].ID
			if err := m.SnoozeAlert(id, "me", time.Now().Add(time.Hour)); err != nil {
				t.Fatal(err)
			}
			for range m.GetConfig().Schedule.MaxAlertsHour + 5 {
				check(99)
			}
			if err := m.UnsnoozeAlert(id, "me"); err != nil {
				t.Fatal(err)
			}
		},
		"answered by a request that was removed": func(m *Manager, check func(float64)) {
			request := requestedAlert(RequestedMemoryAlertType, 85, "")
			request.Level = AlertLevelCritical
			m.RaiseRequestedAlert(request, time.Now())
			check(99)
			m.sendHeldNotifications()
			m.RetireRequestedAlerts(func(string, string) bool { return false })
		},
	} {
		t.Run(name, func(t *testing.T) {
			m, _ := newRequestedTestManager(t)
			sent := make(chan string, 50)
			m.SetAlertCallback(func(alert *Alert) { sent <- alert.Type + " " + string(alert.Level) })
			config := m.GetConfig()
			config.TimeThresholds = map[string]int{}
			config.MetricTimeThresholds = map[string]map[string]int{"all": {"memory": 0}}
			m.UpdateConfig(config)
			limit := &HysteresisThreshold{Trigger: 85, Clear: 80}
			check := func(value float64) {
				m.checkMetric("lab:pve1:101", "pihole", "pve1", "lab", "guest", "memory", value, limit, nil)
			}
			check(88)
			setup(m, check)
			m.sendHeldNotifications()
			for {
				select {
				case got := <-sent:
					if got == "memory critical" {
						return
					}
				case <-time.After(5 * time.Second):
					t.Fatal("the critical level was never sent")
				}
			}
		})
	}
}
