package alerts

import (
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/models"
)

func unreadSectionAlert(t *testing.T, m *Manager, alertType string) *Alert {
	t.Helper()
	for _, alert := range m.GetActiveAlerts() {
		if alert.Type == alertType {
			return &alert
		}
	}
	return nil
}

func unreadSectionManager(t *testing.T) *Manager {
	t.Helper()
	m := newTestManager(t)
	m.ClearActiveAlerts()
	m.UpdateConfig(unifiedEvalBaseConfig())
	return m
}

func TestUnraidAlertSurvivesAReportWithoutTheArray(t *testing.T) {
	bad := models.Host{ID: "tower", Hostname: "tower", Unraid: &models.HostUnraidStorage{
		ArrayStarted: true,
		Disks: []models.HostUnraidDisk{
			{Name: "parity", Role: "parity", Status: "online"},
			{Name: "disk1", Role: "data", Status: "disabled"},
		},
	}}
	without, failed := bad, bad
	without.Unraid = nil
	failed.Unraid = nil
	failed.UnraidUnavailable = true

	m := unreadSectionManager(t)
	m.CheckHost(bad)
	first := unreadSectionAlert(t, m, "storage-topology")
	if first == nil {
		t.Fatalf("no array alert, active %+v", m.GetActiveAlerts())
	}

	// A read that keeps failing is never a recovery.
	for range hostRAIDAbsenceConfirmations + 2 {
		m.CheckHost(failed)
	}
	// An older agent does not say why the section is missing.
	for range hostRAIDAbsenceConfirmations - 1 {
		m.CheckHost(without)
	}
	m.CheckHost(bad)
	for range hostRAIDAbsenceConfirmations - 1 {
		m.CheckHost(without)
	}
	kept := unreadSectionAlert(t, m, "storage-topology")
	if kept == nil || !kept.StartTime.Equal(first.StartTime) {
		t.Fatalf("array alert = %+v, want the first one still open", kept)
	}

	m.CheckHost(without)
	if alert := unreadSectionAlert(t, m, "storage-topology"); alert != nil {
		t.Fatalf("array alert still open on a machine without an array: %+v", alert)
	}
}

func TestCustomSensorAlertSurvivesAFailedRead(t *testing.T) {
	value := 97.0
	host := func(status string, alertOnError bool) models.Host {
		sensor := models.HostCustomSensorMetric{ID: "ups", Name: "UPS load", Status: status, AlertOnError: alertOnError}
		if status != "error" {
			sensor.Value = &value
		}
		return models.Host{ID: "h", Hostname: "h", Sensors: models.HostSensorSummary{Custom: []models.HostCustomSensorMetric{sensor}}}
	}

	m := unreadSectionManager(t)
	m.CheckHost(host("error", false))
	if alert := unreadSectionAlert(t, m, "custom-sensor"); alert != nil {
		t.Fatalf("a failed read alerted: %+v", alert)
	}
	m.CheckHost(host("critical", false))
	m.CheckHost(host("error", false))
	if alert := unreadSectionAlert(t, m, "custom-sensor"); alert == nil || alert.Level != AlertLevelCritical {
		t.Fatalf("alert after a failed read = %+v, want it still critical", alert)
	}
	m.CheckHost(host("ok", false))
	if alert := unreadSectionAlert(t, m, "custom-sensor"); alert != nil {
		t.Fatalf("alert survived a good reading: %+v", alert)
	}

	// A sensor that stays broken does not hold its last value for ever.
	m.CheckHost(host("critical", false))
	m.mu.Lock()
	for _, alert := range m.activeAlerts {
		alert.LastSeen = alert.LastSeen.Add(-25 * time.Hour)
	}
	m.mu.Unlock()
	m.CheckHost(host("error", false))
	m.cleanupStaleMaps()
	if alert := unreadSectionAlert(t, m, "custom-sensor"); alert != nil {
		t.Fatalf("alert is still open a day after the last reading: %+v", alert)
	}

	// Turning off alerts on errors still closes an alert about an error.
	m.CheckHost(host("error", true))
	if unreadSectionAlert(t, m, "custom-sensor") == nil {
		t.Fatal("no alert for an error with alerts on errors on")
	}
	m.CheckHost(host("error", false))
	if alert := unreadSectionAlert(t, m, "custom-sensor"); alert != nil {
		t.Fatalf("error alert survived turning it off: %+v", alert)
	}
}

func TestDockerAlertsSurviveContainersAndServicesThatCouldNotBeRead(t *testing.T) {
	const id = "c0ffee000001"
	bad := models.DockerHost{
		ID: "d", AgentID: "a", Hostname: "d", DisplayName: "d", Status: "online",
		Containers: []models.DockerContainer{{
			ID: id, Name: "db", State: "running", Health: "unhealthy", RestartCount: 3,
			UpdateStatus: &models.DockerContainerUpdateStatus{UpdateAvailable: true, CurrentDigest: "a", LatestDigest: "b", LastChecked: time.Now()},
		}},
		Services: []models.DockerService{{ID: "svc", Name: "shop", Mode: "replicated", DesiredTasks: 4, RunningTasks: 1}},
	}
	m := unreadSectionManager(t)
	m.mu.Lock()
	m.config.DockerDefaults.RestartCount = 3
	m.config.DockerDefaults.RestartWindow = 300
	m.mu.Unlock()
	for range 3 {
		m.CheckDockerHost(bad)
	}
	before := map[string]time.Time{}
	for _, alert := range m.GetActiveAlerts() {
		before[alert.ID] = alert.StartTime
	}
	if unreadSectionAlert(t, m, "docker-container-health") == nil || unreadSectionAlert(t, m, "docker-service-health") == nil {
		t.Fatalf("setup alerts = %+v", m.GetActiveAlerts())
	}
	trackingKey := dockerUpdateTrackingKey(bad, bad.Containers[0])
	m.mu.RLock()
	firstSeen, tracked := m.dockerUpdateFirstSeenByIdentity[trackingKey]
	m.mu.RUnlock()
	if !tracked {
		t.Fatal("update is not tracked")
	}

	unread := bad
	unread.Containers = nil
	unread.UnreadContainers = []string{id}
	// Only this node's own task is known, which looks like a healthy service.
	unread.Services = []models.DockerService{{ID: "svc", Name: "shop", DesiredTasks: 1, RunningTasks: 1}}
	unread.ServicesUnavailable = true
	m.CheckDockerHost(unread)

	after := m.GetActiveAlerts()
	if len(after) != len(before) {
		t.Fatalf("alerts after an unread report = %+v, want %d", after, len(before))
	}
	for _, alert := range after {
		if start, ok := before[alert.ID]; !ok || !start.Equal(alert.StartTime) {
			t.Fatalf("alert %s was replaced", alert.ID)
		}
	}
	m.mu.RLock()
	_, restarts := m.dockerRestartTracking[DockerContainerResourceID("d", id, "")]
	stillSeen := m.dockerUpdateFirstSeenByIdentity[trackingKey]
	m.mu.RUnlock()
	if !restarts || !stillSeen.Equal(firstSeen) {
		t.Fatalf("restart history kept = %v, update first seen %v, want %v", restarts, stillSeen, firstSeen)
	}

	// Without the marks the same report means they are gone.
	gone := bad
	gone.Containers, gone.Services = nil, nil
	m.CheckDockerHost(gone)
	if left := m.GetActiveAlerts(); len(left) != 0 {
		t.Fatalf("alerts for removed objects still open: %+v", left)
	}
}

func TestPausedServiceUpdateStaysOpenWhileTasksAreMissing(t *testing.T) {
	m := unreadSectionManager(t)
	host := recreatedTestHost()
	host.Services = []models.DockerService{{ID: "s", Name: "api", DesiredTasks: 2, RunningTasks: 2, UpdateStatus: &models.DockerServiceUpdate{State: "paused"}}}
	m.CheckDockerHost(host)
	if open := m.GetActiveAlerts(); len(open) != 1 {
		t.Fatalf("open = %+v, want the paused update", open)
	}
	m.mu.Lock()
	for _, alert := range m.activeAlerts {
		alert.LastSeen = time.Now().Add(-25 * time.Hour)
	}
	m.mu.Unlock()

	host.Services[0].RunningTasks = 0
	m.CheckDockerHost(host)
	m.cleanupStaleMaps()
	if closed := m.GetRecentlyResolved(); len(closed) != 0 {
		t.Fatalf("closed while the update is still paused: %+v", closed)
	}
}
