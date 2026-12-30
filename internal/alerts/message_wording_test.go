package alerts

import (
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/models"
)

func TestAlertMessagesNameThingsInPlainWords(t *testing.T) {
	average := metricWindowObservation{WindowSeconds: 300, Value: 91, CurrentValue: 95}
	window := func(metric, resource string) string {
		return metricWindowOptions(nil, metric, resource, average).Message
	}
	message := func(resource, metric string, value float64) string {
		text, _ := metricAlertMessage(resource, metric, value, nil)
		return text
	}
	for _, tc := range []struct{ got, want string }{
		{message("vm", "diskRead", 120), "VM disk read at 120.0 MB/s"},
		{message("vm", "networkOut", 120), "VM network out at 120.0 MB/s"},
		{message("vm", "cpu", 90), "VM CPU at 90.0%"},
		{message("agent", "diskTemperature", 60), "Agent disk temperature at 60.0°C"},
		{message("node", "temperature", 80), "Node temperature at 80.0°C"},
		{message("storage", "usage", 88), "Storage usage at 88.0%"},
		{message("node", "disk", 95), "Node disk at 95.0%"},
		{message("Node", "disk", 95), "Node disk at 95.0%"},
		{message("Container", "disk", 95), "Container disk at 95.0%"},
		{message("vm", "disk", 95), "VM disk at 95.0%"},
		{message("agent-disk", "disk", 92.3), "Disk usage at 92.3%"},
		{window("cpu", "vm"), "VM CPU 5-minute average at 91.0% (current 95.0%)"},
		{window("networkIn", "vm"), "VM network in 5-minute average at 91.0 MB/s (current 95.0 MB/s)"},
		{window("temperature", "node"), "Node temperature 5-minute average at 91.0°C (current 95.0°C)"},
		{pendingUpdateAge(1), "1 hour"},
		{pendingUpdateAge(28), "28 hours"},
		{pendingUpdateAge(312), "13 days"},
	} {
		if tc.got != tc.want {
			t.Errorf("got %q, want %q", tc.got, tc.want)
		}
	}
}

func TestDockerAlertsAvoidRawStatesAndLongHourCounts(t *testing.T) {
	m := newTestManager(t)
	cfg := m.GetConfig()
	cfg.Enabled = true
	cfg.DockerDefaults.UpdateAlertDelayHours = 24
	m.UpdateConfig(cfg)
	host := models.DockerHost{ID: "swarm", DisplayName: "Swarm", Hostname: "swarm", Services: []models.DockerService{{
		ID: "web", Name: "web", DesiredTasks: 1, RunningTasks: 1,
		UpdateStatus: &models.DockerServiceUpdate{State: "rollback_paused"},
	}}}
	m.CheckDockerHost(host)
	active := m.GetActiveAlerts()
	if len(active) != 1 || active[0].Message != "Docker service 'web' rollback paused" || active[0].Summary != "Rollback paused" {
		t.Fatalf("alerts = %+v", active)
	}

	container := models.DockerContainer{ID: "c1", Name: "nas", UpdateStatus: &models.DockerContainerUpdateStatus{UpdateAvailable: true, LastChecked: time.Now()}}
	resourceID := "docker:swarm/c1"
	m.mu.Lock()
	m.dockerUpdateFirstSeen[resourceID] = time.Now().Add(-312 * time.Hour)
	m.mu.Unlock()
	m.checkDockerContainerImageUpdate(host, container, resourceID, "nas", "i", "n")
	for _, alert := range m.GetActiveAlerts() {
		if alert.Type == "docker-container-update" {
			if alert.Message != "Docker container 'nas' has an image update available for 13 days" {
				t.Fatalf("message = %q", alert.Message)
			}
			return
		}
	}
	t.Fatal("no update alert")
}

func TestDefaultMetricReadingRequiresTheWholeCurrentMessage(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		resource, kind, reading string
	}{
		{"agent", "cpu", "Agent CPU at 96.0%"},
		{"node", "disk", "Node disk at 96.0%"},
		{"vm", "diskRead", "VM disk read at 96.0 MB/s"},
		{"agent", "temperature", "Agent temperature at 96.0°C"},
	} {
		a := &Alert{
			Type: tc.kind, Value: 96, Message: tc.reading,
			Metadata: map[string]interface{}{"resourceType": tc.resource},
		}
		if a.DefaultMetricReading(false) != tc.reading || a.DefaultMetricReading(true) != "" {
			t.Errorf("firing message %q", a.Message)
		}
		a.Message = "Resolved: " + tc.reading
		if a.DefaultMetricReading(true) != tc.reading || a.DefaultMetricReading(false) != "" {
			t.Errorf("recovery message %q", a.Message)
		}
		a.Message = tc.reading + " during backup"
		if a.DefaultMetricReading(false) != "" {
			t.Errorf("lost context in %q", a.Message)
		}
		a.Message, a.Value = tc.reading, 90
		if a.DefaultMetricReading(false) != "" {
			t.Errorf("accepted a different reading for %q", a.Message)
		}
	}
}
