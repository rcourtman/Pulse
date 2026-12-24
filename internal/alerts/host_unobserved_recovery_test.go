package alerts

import (
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/models"
	agentshost "github.com/rcourtman/pulse-go-rewrite/pkg/agents/host"
	"github.com/rcourtman/pulse-go-rewrite/pkg/proxmox"
)

// newSilentAgentManager alerts on the first reading, so a test needs no waits.
func newSilentAgentManager(t *testing.T) (*Manager, *dockerAlertMessages) {
	t.Helper()
	m, sent := newDockerMessageManager(t)
	config := m.GetConfig()
	config.TimeThresholds = map[string]int{}
	config.MetricTimeThresholds = map[string]map[string]int{"all": {"cpu": 0, "memory": 0, "disk": 0, "diskTemperature": 0, "temperature": 0}}
	config.Overrides[HostNativeSensorResourceID("box", "chip/temp1")] = ThresholdConfig{Temperature: &HysteresisThreshold{Trigger: 70, Clear: 65}}
	m.UpdateConfig(config)
	return m, sent
}

func silentAgentHost(usage float64, broken bool) models.Host {
	temperature, status, raidState, parity, health := 40.0, "ok", "clean", "online", "PASSED"
	active, failed := 2, 0
	if broken {
		temperature, status, raidState, parity, health = 90, "critical", "degraded", "disabled", "FAILED"
		active, failed = 1, 1
	}
	return models.Host{
		ID: "box", Hostname: "box", DisplayName: "box", Status: "online",
		CPUUsage: usage,
		Memory:   models.Memory{Total: 1000, Used: int64(usage * 10), Free: 1000 - int64(usage*10), Usage: usage},
		Disks:    []models.Disk{{Mountpoint: "/", Device: "/dev/sda1", Total: 1000, Used: int64(usage * 10), Usage: usage}},
		RAID: []models.HostRAIDArray{{Device: "/dev/md0", Level: "raid1", State: raidState,
			TotalDevices: 2, ActiveDevices: active, FailedDevices: failed}},
		Unraid: &models.HostUnraidStorage{ArrayStarted: true, Disks: []models.HostUnraidDisk{{Name: "parity", Role: "parity", Status: parity}}},
		Sensors: models.HostSensorSummary{
			SMART:  []models.HostDiskSMART{{Device: "/dev/sda", Type: "sata", Temperature: int(temperature), Health: health}},
			Custom: []models.HostCustomSensorMetric{{ID: "queue", Name: "Queue", Status: status}},
			Native: []models.HostNativeSensor{{ID: "chip/temp1", Kind: agentshost.NativeSensorKindTemperature, Status: agentshost.NativeSensorStatusOK, Value: &temperature}},
		},
	}
}

func alertTypes(alerts []Alert) string {
	types := make([]string, 0, len(alerts))
	for _, alert := range alerts {
		types = append(types, alert.Type)
	}
	sort.Strings(types)
	return strings.Join(types, " ")
}

const everySilentAgentProblem = "cpu custom-sensor disk disk-health diskTemperature memory raid storage-topology temperature"

func agentWentSilent(t *testing.T, m *Manager, sent *dockerAlertMessages, host models.Host, want string) {
	t.Helper()
	m.CheckHost(host)
	if fired, _ := sent.drain(m); alertTypes(fired) != want {
		t.Fatalf("alerts sent for the broken machine = %q, want %q", alertTypes(fired), want)
	}
	silent := host
	silent.Status = "offline"
	for range 4 {
		m.HandleHostOffline(silent)
	}
	fired, resolved := sent.drain(m)
	if alertTypes(fired) != HostOfflineAlertType {
		t.Fatalf("alerts sent when the agent went silent = %q, want only its own", alertTypes(fired))
	}
	if len(resolved) != 0 {
		t.Fatalf("a silent agent sent recoveries: %q", alertTypes(resolved))
	}
}

func TestSilentAgentKeepsItsAlertsOpen(t *testing.T) {
	t.Parallel()
	silent := func(t *testing.T) (*Manager, *dockerAlertMessages) {
		m, sent := newSilentAgentManager(t)
		agentWentSilent(t, m, sent, silentAgentHost(95, true), everySilentAgentProblem)
		return m, sent
	}

	t.Run("still broken when it returns", func(t *testing.T) {
		t.Parallel()
		m, sent := silent(t)
		m.CheckHost(silentAgentHost(95, true))
		m.CheckHost(silentAgentHost(95, true))
		fired, resolved := sent.drain(m)
		if len(fired) != 0 {
			t.Fatalf("known problems were announced again: %q", alertTypes(fired))
		}
		if alertTypes(resolved) != HostOfflineAlertType {
			t.Fatalf("recoveries = %q, want only the agent's own", alertTypes(resolved))
		}
	})

	t.Run("recovered when it returns", func(t *testing.T) {
		t.Parallel()
		m, sent := silent(t)
		m.CheckHost(silentAgentHost(20, false))
		_, resolved := sent.drain(m)
		if len(resolved) != 10 || len(m.GetActiveAlerts()) != 0 {
			t.Fatalf("recoveries = %q, left open = %q", alertTypes(resolved), alertTypes(m.GetActiveAlerts()))
		}
		for _, alert := range resolved {
			if alert.Resolution != nil {
				t.Errorf("%s passed but closed as %+v", alert.Type, alert.Resolution)
			}
		}
	})

	t.Run("removed for good", func(t *testing.T) {
		t.Parallel()
		m, sent := silent(t)
		m.HandleHostRemoved(models.Host{ID: "box"})
		_, resolved := sent.drain(m)
		if len(resolved) != 10 || len(m.GetActiveAlerts()) != 0 {
			t.Fatalf("closes = %q, left open = %q", alertTypes(resolved), alertTypes(m.GetActiveAlerts()))
		}
		for _, alert := range resolved {
			if alert.Resolution == nil || alert.Resolution.Reason != AlertResolutionAgentRemoved || alert.Resolution.Summary() == "" {
				t.Errorf("%s of a removed agent closed as %+v", alert.Type, alert.Resolution)
			}
		}
	})

	t.Run("offline alerts switched off", func(t *testing.T) {
		t.Parallel()
		m, sent := newSilentAgentManager(t)
		m.CheckHost(silentAgentHost(95, true))
		sent.drain(m)
		config := m.GetConfig()
		config.DisableAllAgentsOffline = true
		m.UpdateConfig(config)
		for range 4 {
			m.HandleHostOffline(silentAgentHost(95, true))
		}
		if fired, resolved := sent.drain(m); len(fired)+len(resolved) != 0 || alertTypes(m.GetActiveAlerts()) != everySilentAgentProblem {
			t.Fatalf("fired %q, resolved %q, open %q", alertTypes(fired), alertTypes(resolved), alertTypes(m.GetActiveAlerts()))
		}
	})
}

// After a restart Pulse knows a dead agent only by name: no disks, arrays or
// sensors. That is neither recovery nor removal.
func TestSilentAgentKeepsItsAlertsOpenAfterRestart(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	before := NewManagerWithDataDir(dir)
	config := before.GetConfig()
	config.Enabled = true
	config.MetricTimeThresholds = map[string]map[string]int{"all": {"cpu": 0, "memory": 0, "disk": 0}}
	before.UpdateConfig(config)
	host := silentAgentHost(95, true)
	before.CheckHost(host)
	want := alertTypes(before.GetActiveAlerts())
	if err := before.SaveActiveAlerts(); err != nil {
		t.Fatal(err)
	}
	before.Stop()

	after := NewManagerWithDataDir(dir)
	defer after.Stop()
	after.UpdateConfig(config)
	for range 4 {
		after.HandleHostOffline(models.Host{ID: "box", Hostname: "box", Status: "offline"})
	}
	var open []Alert
	for _, alert := range after.GetActiveAlerts() {
		if alert.Type != HostOfflineAlertType {
			open = append(open, alert)
		}
	}
	resolved := after.GetRecentlyResolved()
	if !strings.Contains(want, "raid") || !strings.Contains(want, "storage-topology") || alertTypes(open) != want || len(resolved) != 0 {
		t.Fatalf("open after the restart = %q, want %q (%d resolved)", alertTypes(open), want, len(resolved))
	}
}

// A rebuild or parity check ends by itself, so its alert does not wait for a
// dead agent (#1485), but nobody saw it finish.
func TestSilentAgentClosesOperationAlertsWithoutCallingThemRecovered(t *testing.T) {
	t.Parallel()
	for _, known := range []bool{true, false} {
		m, sent := newDockerMessageManager(t)
		host := silentAgentHost(20, false)
		host.RAID[0].Operation = "recovery"
		host.Unraid.SyncAction = "check"
		m.CheckHost(host)
		if fired, _ := sent.drain(m); alertTypes(fired) != "raid storage-topology" {
			t.Fatalf("fired %q", alertTypes(fired))
		}
		if !known { // as after a restart
			host = models.Host{ID: "box", Hostname: "box"}
		}
		m.HandleHostOffline(host)
		_, resolved := sent.drain(m)
		if alertTypes(resolved) != "raid storage-topology" {
			t.Fatalf("closed %q", alertTypes(resolved))
		}
		for _, alert := range resolved {
			if alert.Resolution == nil || alert.Resolution.Reason != AlertResolutionAgentSilent || alert.Resolution.Summary() == "" {
				t.Errorf("%s closed as %+v", alert.Type, alert.Resolution)
			}
		}
	}
}

func silentAgentNode(usage float64) models.Node {
	return models.Node{
		ID: "pve-box", Name: "box", Instance: "pve", Status: "online", ConnectionHealth: "healthy",
		CPU:    usage / 100,
		Memory: models.Memory{Total: 1000, Used: int64(usage * 10), Free: 1000 - int64(usage*10), Usage: usage},
		Disk:   models.Disk{Total: 1000, Used: int64(usage * 10), Free: 1000 - int64(usage*10), Usage: usage},
	}
}

func TestProxmoxNodeReadingsJudgeASilentAgentsAlerts(t *testing.T) {
	t.Parallel()
	m, sent := newSilentAgentManager(t)
	host := silentAgentHost(95, true)
	host.LinkedNodeID = "pve-box"
	problems := strings.Replace(everySilentAgentProblem, " disk-health", "", 1) // a linked node owns disk health
	agentWentSilent(t, m, sent, host, problems)

	hot := ProxmoxDiskTemperatureReading{Disk: proxmox.Disk{DevPath: "/dev/sda", Type: "sata"}, Celsius: 90}
	for range 3 {
		m.HandleHostOffline(host)
		m.CheckNode(silentAgentNode(95))
		m.CheckProxmoxDiskTemperature("pve", "box", hot)
	}
	if fired, resolved := sent.drain(m); len(fired)+len(resolved) != 0 {
		t.Fatalf("Proxmox announced known problems again: fired %q, resolved %q", alertTypes(fired), alertTypes(resolved))
	}

	// An unreachable node says nothing either.
	down := silentAgentNode(0)
	down.Status = "offline"
	m.CheckNode(down)
	if _, resolved := sent.drain(m); len(resolved) != 0 {
		t.Fatalf("an unreachable node resolved %q", alertTypes(resolved))
	}

	cool := hot
	cool.Celsius = 40
	m.CheckNode(silentAgentNode(20))
	m.CheckProxmoxDiskTemperature("pve", "box", cool)
	_, resolved := sent.drain(m)
	if alertTypes(resolved) != "cpu disk diskTemperature memory" {
		t.Fatalf("resolved by Proxmox's readings = %q", alertTypes(resolved))
	}
	for _, alert := range resolved {
		if !strings.HasPrefix(alert.ResourceID, "agent:box") || alert.Resolution != nil {
			t.Errorf("resolved %s of %s as %+v", alert.Type, alert.ResourceID, alert.Resolution)
		}
	}

	// From here on the node alerts for itself.
	m.CheckNode(silentAgentNode(95))
	m.CheckProxmoxDiskTemperature("pve", "box", hot)
	fired, _ := sent.drain(m)
	if alertTypes(fired) != "cpu disk diskTemperature memory" {
		t.Fatalf("new problems announced = %q", alertTypes(fired))
	}
	for _, alert := range fired {
		if strings.HasPrefix(alert.ResourceID, "agent:") {
			t.Errorf("%s fired for the silent agent", alert.Type)
		}
	}
}

// The factory settings average CPU over five minutes and close memory after
// five healthy ones. The agent's history stopped, and every monitor tick
// reports it silent again, so neither may keep the alert open for good.
func TestProxmoxReadingsCloseASilentAgentsAlertsUnderFactoryDelays(t *testing.T) {
	t.Parallel()
	m, clock := newMetricStatusTestManager(t)
	config := m.GetConfig()
	config.Enabled = true
	m.UpdateConfig(config)
	series := map[string]float64{"agent:box": 95, "pve-box": 95}
	m.SetMetricWindowProvider(func(request MetricWindowRequest) ([]MetricWindowPoint, error) {
		var points []MetricWindowPoint
		if request.ResourceID == "agent:box" && request.ResourceType != "agent" || request.ResourceID == "pve-box" && request.ResourceType != "Node" {
			t.Errorf("history of %s read as %s", request.ResourceID, request.ResourceType)
		}
		if value, ok := series[request.ResourceID]; ok {
			for at := request.Start; at.Before(request.End); at = at.Add(30 * time.Second) {
				points = append(points, MetricWindowPoint{Timestamp: at, Value: value})
			}
		}
		return points, nil
	})
	host := silentAgentHost(95, false)
	host.LinkedNodeID = "pve-box"
	for range 13 {
		m.CheckHost(host)
		clock.advance(30 * time.Second)
	}
	open := func() string { return alertTypes(m.GetActiveAlerts()) }
	if open() != "cpu disk memory" {
		t.Fatalf("open = %q", open())
	}
	delete(series, "agent:box") // the agent died
	poll := func(minutes int, usage float64) {
		series["pve-box"] = usage
		for range minutes * 2 {
			m.HandleHostOffline(host)
			m.CheckNode(silentAgentNode(usage))
			clock.advance(30 * time.Second)
		}
	}
	poll(10, 95)
	if open() != "cpu disk host-offline memory" {
		t.Fatalf("open while Proxmox still sees the problem = %q", open())
	}
	poll(6, 20)
	if open() != HostOfflineAlertType {
		t.Fatalf("open after Proxmox saw it pass = %q", open())
	}
}

func TestProxmoxGuestReadingsJudgeASilentAgentsAlerts(t *testing.T) {
	t.Parallel()
	vm := func(usage float64) models.VM {
		return models.VM{
			ID: "pve:node2:101", VMID: 101, Name: "box", Node: "node2", Instance: "pve", Status: "running", Type: "qemu",
			CPU:    usage / 100,
			Memory: models.Memory{Total: 1000, Used: int64(usage * 10), Free: 1000 - int64(usage*10), Usage: usage},
			Disks:  []models.Disk{{Mountpoint: "/", Total: 1000, Used: int64(usage * 10), Usage: usage}},
		}
	}
	setup := func(t *testing.T) (*Manager, *dockerAlertMessages) {
		m, sent := newSilentAgentManager(t)
		host := silentAgentHost(95, false)
		host.LinkedVMID = "pve:node1:101" // it migrated after the agent died
		agentWentSilent(t, m, sent, host, "cpu disk memory")
		return m, sent
	}
	agentAlerts := func(m *Manager) string {
		var open []Alert
		for _, alert := range m.GetActiveAlerts() {
			if strings.HasPrefix(alert.ResourceID, "agent:") && alert.Type != HostOfflineAlertType {
				open = append(open, alert)
			}
		}
		return alertTypes(open)
	}

	t.Run("passed", func(t *testing.T) {
		t.Parallel()
		m, _ := setup(t)
		m.CheckGuest(vm(95), "pve")
		if got := agentAlerts(m); got != "cpu disk memory" {
			t.Fatalf("open while Proxmox still sees the problem = %q", got)
		}
		m.CheckGuest(vm(20), "pve")
		if got := agentAlerts(m); got != "" {
			t.Fatalf("open after Proxmox saw it pass = %q", got)
		}
	})
	t.Run("powered off", func(t *testing.T) {
		t.Parallel()
		m, _ := setup(t)
		off := vm(0)
		off.Status = "stopped"
		m.CheckGuest(off, "pve")
		if got := agentAlerts(m); got != "disk" {
			t.Fatalf("open while powered off = %q, want only the full disk", got)
		}
	})
}
