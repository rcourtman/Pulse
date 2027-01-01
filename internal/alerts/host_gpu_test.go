package alerts

import (
	"strings"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/models"
)

const gpuModel = "NVIDIA GeForce RTX 4090"

func gpuSensor(id string, temperature, utilization, memoryPercent float64) models.HostGPUSensor {
	used, total := int64(memoryPercent*1e8), int64(1e10)
	return models.HostGPUSensor{ID: id, Name: gpuModel, TemperatureCelsius: &temperature, UtilizationPercent: &utilization, MemoryUsedBytes: &used, MemoryTotalBytes: &total}
}

func gpuHost(gpus ...models.HostGPUSensor) models.Host {
	return models.Host{ID: "host-gpu", Hostname: "gpubox", DisplayName: "GPU box", Status: "online", LinkedNodeID: "node-gpu",
		Memory: models.Memory{Total: 100, Used: 10, Usage: 10}, Sensors: models.HostSensorSummary{GPU: gpus}}
}

func gpuLimits(temperature, utilization, memory float64) ThresholdConfig {
	limit := func(trigger float64) *HysteresisThreshold {
		if trigger == 0 {
			return nil
		}
		return &HysteresisThreshold{Trigger: trigger, Clear: trigger - 5}
	}
	return ThresholdConfig{Temperature: limit(temperature), GPU: limit(utilization), Memory: limit(memory)}
}

func setGPULimits(m *Manager, gpuID string, limits ThresholdConfig) {
	cfg := m.GetConfig()
	cfg.Overrides[HostGPUResourceID("host-gpu", gpuID)] = limits
	m.UpdateConfig(cfg)
}

func gpuAlerts(m *Manager) map[string]Alert {
	out := make(map[string]Alert)
	for _, alert := range m.GetActiveAlerts() {
		if isHostGPUResourceID(alert.ResourceID) {
			out[strings.TrimPrefix(alert.ResourceID, "agent:host-gpu/gpu:")+"/"+alert.Type] = alert
		}
	}
	return out
}

// instantGPUManager judges every reading at once.
func instantGPUManager(t *testing.T) *Manager {
	t.Helper()
	m, _ := continuityManager(t, false)
	cfg := m.GetConfig()
	cfg.MetricTimeThresholds = map[string]map[string]int{"agent-gpu": {"temperature": 0, "gpu": 0, "memory": 0}}
	m.UpdateConfig(cfg)
	return m
}

func TestHostGPURaisesOnlyFromItsOwnLimits(t *testing.T) {
	t.Parallel()
	m := instantGPUManager(t)
	// Two identical cards; neither the machine's memory limit nor its linked
	// node's temperature limit applies to them.
	host := gpuHost(gpuSensor("0", 91, 99, 97), gpuSensor("1", 91, 99, 97))
	cfg := m.GetConfig()
	cfg.Overrides[host.LinkedNodeID] = ThresholdConfig{Temperature: &HysteresisThreshold{Trigger: 30, Clear: 25}}
	m.UpdateConfig(cfg)
	m.CheckHost(host)
	if got := gpuAlerts(m); len(got) != 0 {
		t.Fatalf("GPUs without limits raised %+v", got)
	}

	setGPULimits(m, "1", gpuLimits(85, 95, 90))
	m.CheckHost(host)
	got := gpuAlerts(m)
	if len(got) != 3 {
		t.Fatalf("alerts = %+v, want temperature, utilization and memory of GPU 1 only", got)
	}
	for metric, want := range map[string]string{
		"temperature": "GPU temperature at 91.0°C",
		"gpu":         "GPU utilization at 99.0%",
		"memory":      "GPU memory at 97.0%",
	} {
		alert := got["31/"+metric]
		if alert.Message != want || alert.ResourceName != "GPU box (Host Agent) (RTX 4090, GPU 1)" || alert.Node != "gpubox" {
			t.Errorf("%s alert = %q on %q (node %q)", metric, alert.Message, alert.ResourceName, alert.Node)
		}
		if alert.Metadata["resourceType"] != "agent-gpu" || alert.Metadata["gpuId"] != "1" || alert.Metadata["hostId"] != "host-gpu" {
			t.Errorf("%s metadata = %+v", metric, alert.Metadata)
		}
		if quietHoursCategoryForAlert(&alert) != "performance" {
			t.Errorf("%s is not in the performance quiet hours category", metric)
		}
		if alert.DefaultMetricReading(false) != want {
			t.Errorf("%s reading = %q", metric, alert.DefaultMetricReading(false))
		}
	}

	// Each limit is its own switch: turning one off leaves the others open,
	// and a save keeps alerts their limits still hold.
	setGPULimits(m, "1", gpuLimits(85, 0, 90))
	if got := gpuAlerts(m); len(got) != 2 || got["31/gpu"].ID != "" {
		t.Fatalf("after turning utilization off: %+v", got)
	}
	// Between clear and trigger the alert stays open; at or below it closes.
	m.CheckHost(gpuHost(gpuSensor("0", 91, 99, 97), gpuSensor("1", 82, 99, 80)))
	if got := gpuAlerts(m); len(got) != 1 || got["31/temperature"].ID == "" {
		t.Fatalf("hysteresis: %+v", got)
	}
	m.CheckHost(gpuHost(gpuSensor("0", 91, 99, 97), gpuSensor("1", 79, 99, 80)))
	if got := gpuAlerts(m); len(got) != 0 {
		t.Fatalf("recovered GPU kept %+v", got)
	}
}

func TestHostGPULabelNamesTheCard(t *testing.T) {
	t.Parallel()
	one, two := gpuSensor("0", 50, 1, 1), gpuSensor("1", 50, 1, 1)
	unnamed := models.HostGPUSensor{ID: "2"}
	for _, tc := range []struct {
		gpu  models.HostGPUSensor
		all  []models.HostGPUSensor
		want string
	}{
		{one, []models.HostGPUSensor{one, unnamed}, "RTX 4090"},
		{two, []models.HostGPUSensor{one, two}, "RTX 4090, GPU 1"},
		{models.HostGPUSensor{ID: "0", Name: "Tesla T4"}, nil, "Tesla T4"},
		{unnamed, []models.HostGPUSensor{one, unnamed}, "GPU 2"},
	} {
		if got := hostGPULabel(tc.gpu, tc.all); got != tc.want {
			t.Errorf("label = %q, want %q", got, tc.want)
		}
	}
}

func TestHostGPUGapsHoldAndPolicyResolves(t *testing.T) {
	t.Parallel()
	hot := gpuHost(gpuSensor("0", 91, 99, 97))
	for name, gapped := range map[string]models.Host{
		"no readings":  gpuHost(models.HostGPUSensor{ID: "0", Name: gpuModel}),
		"gpu missing":  gpuHost(),
		"implausible":  gpuHost(gpuSensor("0", 400, 101, 130)),
		"agent silent": hot,
	} {
		for policy, apply := range map[string]func(*Manager){
			"limits removed": func(m *Manager) {
				cfg := m.GetConfig()
				delete(cfg.Overrides, HostGPUResourceID("host-gpu", "0"))
				m.UpdateConfig(cfg)
			},
			"host disabled": func(m *Manager) {
				cfg := m.GetConfig()
				cfg.Overrides["host-gpu"] = ThresholdConfig{Disabled: true}
				m.UpdateConfig(cfg)
			},
			"all agents disabled": func(m *Manager) {
				cfg := m.GetConfig()
				cfg.DisableAllAgents = true
				m.UpdateConfig(cfg)
			},
			"host removed": func(m *Manager) { m.HandleHostRemoved(hot) },
		} {
			t.Run(name+"/"+policy, func(t *testing.T) {
				m := instantGPUManager(t)
				setGPULimits(m, "0", gpuLimits(85, 95, 90))
				m.CheckHost(hot)
				if len(gpuAlerts(m)) != 3 {
					t.Fatal("control must fire")
				}
				if name == "agent silent" {
					m.HandleHostTelemetryExpired(hot)
				} else {
					m.CheckHost(gapped)
				}
				if got := gpuAlerts(m); len(got) != 3 {
					t.Fatalf("the gap changed the held alerts: %+v", got)
				}
				apply(m)
				if got := gpuAlerts(m); len(got) != 0 {
					t.Fatalf("policy left %+v", got)
				}
			})
		}
	}
}

// One metric's missing reading restarts its own timing only.
func TestHostGPUSustainedDelayIsPerMetric(t *testing.T) {
	t.Parallel()
	m, elapsed := continuityManager(t, false)
	cfg := m.GetConfig()
	cfg.MetricTimeThresholds = map[string]map[string]int{"agent": {"temperature": 60, "gpu": 60, "memory": 60}}
	m.UpdateConfig(cfg)
	setGPULimits(m, "0", gpuLimits(85, 80, 80))
	at := func(seconds int, gpu models.HostGPUSensor) map[string]Alert {
		elapsed.Store(int64(time.Duration(seconds) * time.Second))
		m.CheckHost(gpuHost(gpu))
		return gpuAlerts(m)
	}
	// 99% memory is over the critical level and still waits.
	hot := gpuSensor("0", 91, 99, 99)
	if got := at(0, hot); len(got) != 0 {
		t.Fatalf("fired without waiting: %+v", got)
	}
	noTemperature := hot
	noTemperature.TemperatureCelsius = nil
	at(40, noTemperature)
	if got := at(61, hot); len(got) != 2 || got["30/temperature"].ID != "" {
		t.Fatalf("after 61s: %+v, want utilization and memory only", got)
	}
	// Switching the pending limit off and on again starts it over.
	setGPULimits(m, "0", gpuLimits(0, 80, 80))
	setGPULimits(m, "0", gpuLimits(85, 80, 80))
	if got := at(110, hot); len(got) != 2 {
		t.Fatalf("re-enabled limit reused earlier timing: %+v", got)
	}
	if got := at(171, hot); len(got) != 3 {
		t.Fatalf("sustained temperature did not fire: %+v", got)
	}
}

func TestHostGPUAlertSurvivesRestart(t *testing.T) {
	t.Parallel()
	dataDir := t.TempDir()
	start := func() *Manager {
		// Pulse applies the saved limits in one step, before the first report.
		m := NewManagerWithDataDir(dataDir)
		t.Cleanup(m.Stop)
		cfg := unifiedEvalBaseConfig()
		cfg.MetricTimeThresholds = map[string]map[string]int{"agent-gpu": {"temperature": 0, "gpu": 0, "memory": 0}}
		cfg.Overrides = map[string]ThresholdConfig{HostGPUResourceID("host-gpu", "0"): gpuLimits(85, 95, 90)}
		m.UpdateConfig(cfg)
		return m
	}
	m := start()
	hot := gpuHost(gpuSensor("0", 91, 99, 97))
	m.CheckHost(hot)
	before := gpuAlerts(m)
	if len(before) != 3 {
		t.Fatalf("control: %+v", before)
	}
	if err := m.SaveActiveAlerts(); err != nil {
		t.Fatal(err)
	}
	m.Stop()

	m = start()
	if err := m.LoadActiveAlerts(); err != nil {
		t.Fatal(err)
	}
	m.CheckHost(hot)
	after := gpuAlerts(m)
	if len(after) != 3 {
		t.Fatalf("after restart: %+v", after)
	}
	for key, alert := range after {
		if !alert.StartTime.Equal(before[key].StartTime) {
			t.Errorf("%s restarted as a new alert", key)
		}
	}
	m.CheckHost(gpuHost(gpuSensor("0", 50, 5, 10)))
	if got := gpuAlerts(m); len(got) != 0 {
		t.Fatalf("restored alerts did not recover: %+v", got)
	}
}
