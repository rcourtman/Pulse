package monitoring

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/alerts"
	"github.com/rcourtman/pulse-go-rewrite/internal/config"
	"github.com/rcourtman/pulse-go-rewrite/internal/mock"
	"github.com/rcourtman/pulse-go-rewrite/internal/models"
	agentshost "github.com/rcourtman/pulse-go-rewrite/pkg/agents/host"
	"github.com/rcourtman/pulse-go-rewrite/pkg/metrics"
)

func nativeTemperature(chip string, channel int, label string, value *float64) agentshost.NativeSensor {
	name := fmt.Sprintf("temp%d", channel)
	return agentshost.NativeSensor{
		ID: chip + "/" + name, Chip: chip, Channel: name, Label: label,
		Kind: agentshost.NativeSensorKindTemperature, Unit: agentshost.NativeSensorUnitCelsius, Value: value,
	}
}

func TestApplyHostReportRecordsOnlyChosenSensors(t *testing.T) {
	previous := mock.IsMockEnabled()
	mustSetMockEnabled(t, false)
	t.Cleanup(func() { mustSetMockEnabled(t, previous) })
	m := newTestMonitor(t)
	store, err := metrics.NewStore(metrics.DefaultConfig(t.TempDir()))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	m.metricsStore = store
	m.hostMetadataStore = config.NewHostMetadataStore(t.TempDir(), nil)

	celsius := func(value float64) *float64 { return &value }
	start := time.Now().UTC().Add(-time.Minute)
	reports := 0
	var hostID string
	send := func(native ...agentshost.NativeSensor) {
		t.Helper()
		report := issue1654Report(start.Add(time.Duration(reports) * 10 * time.Second))
		reports++
		report.Sensors.Native = native
		host, err := m.ApplyHostReport(report, nil)
		if err != nil {
			t.Fatal(err)
		}
		hostID = host.ID
	}
	stored := func() map[string][]float64 {
		t.Helper()
		store.Flush()
		all, err := store.QueryAll("agent", hostID, start.Add(-time.Hour), time.Now().Add(time.Hour), 0)
		if err != nil {
			t.Fatal(err)
		}
		values := make(map[string][]float64)
		for metricType, points := range all {
			if sensorID, ok := metrics.SensorIDFromMetricType(metricType); ok {
				for _, point := range points {
					values[sensorID] = append(values[sensorID], point.Value)
				}
			}
		}
		return values
	}

	first := nativeTemperature("nvme-pci-0100", 1, "Composite", celsius(41))
	second := nativeTemperature("nvme-pci-0200", 1, "Composite", celsius(52))
	send(first, second)
	if got := stored(); len(got) != 0 {
		t.Fatalf("sensors nobody chose were recorded: %v", got)
	}

	preferences := map[string]config.HostSensorPreference{
		"nvme-pci-0200/temp1": {Name: "Backup drive", History: true},
		"nvme-pci-0100/temp1": {Name: "Boot drive"},
		"usb-hid-0/temp1":     {History: true},
	}
	if err := m.hostMetadataStore.SetUserMetadata(hostID, &config.HostMetadata{SensorPreferences: preferences}); err != nil {
		t.Fatal(err)
	}
	send(first, second)
	got := stored()
	if len(got) != 1 || fmt.Sprint(got["nvme-pci-0200/temp1"]) != "[52]" {
		t.Fatalf("recorded sensors = %v, want only nvme-pci-0200/temp1 [52]", got)
	}

	// Turning history off stops new points and keeps the old ones.
	if err := m.hostMetadataStore.SetUserMetadata(hostID, &config.HostMetadata{}); err != nil {
		t.Fatal(err)
	}
	send(first, nativeTemperature("nvme-pci-0200", 1, "Composite", celsius(60)))
	if got := stored(); fmt.Sprint(got["nvme-pci-0200/temp1"]) != "[52]" {
		t.Fatalf("history after switching off = %v", got)
	}
}

func TestHostSensorHistoryReadingsLeaveGapsForUnusableReadings(t *testing.T) {
	value := 41.0
	implausible := -127.0
	host := models.Host{Sensors: models.HostSensorSummary{Native: convertAgentNativeSensorsToModels([]agentshost.NativeSensor{
		nativeTemperature("chip", 1, "", &value),
		nativeTemperature("chip", 2, "", nil),
		nativeTemperature("chip", 3, "", &implausible),
	})}}
	preferences := map[string]config.HostSensorPreference{
		"chip/temp1": {History: true}, "chip/temp2": {History: true}, "chip/temp3": {History: true}, "gone/temp1": {History: true},
	}
	got := hostSensorHistoryReadings(host, preferences)
	if len(got) != 1 || got[metrics.SensorMetricType("chip/temp1")] != value {
		t.Fatalf("readings = %v, want only chip/temp1", got)
	}
}

func TestHostSensorHistoryReadingsStopAtTheCap(t *testing.T) {
	m := newTestMonitor(t)
	value := 40.0
	preferences := make(map[string]config.HostSensorPreference)
	var native []agentshost.NativeSensor
	for channel := 1; channel <= config.MaxHostSensorHistory+3; channel++ {
		sensor := nativeTemperature("chip", channel, "", &value)
		native = append(native, sensor)
		preferences[sensor.ID] = config.HostSensorPreference{History: true}
	}
	report := issue1654Report(time.Now().UTC())
	report.Sensors.Native = native
	host, err := m.ApplyHostReport(report, nil)
	if err != nil {
		t.Fatal(err)
	}
	if got := hostSensorHistoryReadings(host, preferences); len(got) != config.MaxHostSensorHistory {
		t.Fatalf("recorded %d sensors, want %d", len(got), config.MaxHostSensorHistory)
	}
}

func TestSensorAlertUsesSavedNameWithoutChangingIdentity(t *testing.T) {
	m := newTestMonitor(t)
	m.hostMetadataStore = config.NewHostMetadataStore(t.TempDir(), nil)
	value := 50.0
	report := issue1654Report(time.Now().UTC())
	report.Sensors.Native = []agentshost.NativeSensor{nativeTemperature("applesmc-isa-0300", 1, "TB0T", &value)}
	host, err := m.ApplyHostReport(report, nil)
	if err != nil {
		t.Fatal(err)
	}
	named := hostWithSensorNames(host, map[string]config.HostSensorPreference{"applesmc-isa-0300/temp1": {Name: "Battery"}})
	if got := named.Sensors.Native[0]; got.Label != "Battery" || got.ID != "applesmc-isa-0300/temp1" {
		t.Fatalf("named sensor = %+v", got)
	}
	if got := host.Sensors.Native[0].Label; got != "TB0T" {
		t.Fatalf("naming changed the stored host: %q", got)
	}

	resourceID := alerts.HostNativeSensorResourceID(host.ID, "applesmc-isa-0300/temp1")
	cfg := m.alertManager.GetConfig()
	cfg.Enabled = true
	cfg.ActivationState = alerts.ActivationActive
	cfg.TimeThresholds = map[string]int{}
	cfg.MetricTimeThresholds = map[string]map[string]int{"all": {"temperature": 0}}
	cfg.Overrides = map[string]alerts.ThresholdConfig{resourceID: {Temperature: &alerts.HysteresisThreshold{Trigger: 45, Clear: 40}}}
	m.alertManager.UpdateConfig(cfg)
	if err := m.hostMetadataStore.SetUserMetadata(host.ID, &config.HostMetadata{SensorPreferences: map[string]config.HostSensorPreference{
		"applesmc-isa-0300/temp1": {Name: "Battery"},
	}}); err != nil {
		t.Fatal(err)
	}
	for i := 1; i <= 3; i++ {
		report.Timestamp = report.Timestamp.Add(time.Second)
		if _, err := m.ApplyHostReport(report, nil); err != nil {
			t.Fatal(err)
		}
	}
	for _, alert := range m.alertManager.GetActiveAlerts() {
		if alert.ResourceID == resourceID {
			if !strings.HasPrefix(alert.Message, "Battery temperature at") {
				t.Fatalf("alert message = %q", alert.Message)
			}
			return
		}
	}
	t.Fatalf("no alert for the named sensor: %+v", m.alertManager.GetActiveAlerts())
}
