package alerts

import (
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/models"
)

func hostTelemetryGapSample(memory, cpu, disk float64) models.Host {
	return models.Host{
		ID: "gap-host", Hostname: "gap-host", DisplayName: "Gap host", Status: "online",
		CPUUsage: cpu,
		Memory:   models.Memory{Total: 1000, Used: int64(memory * 10), Free: 1000 - int64(memory*10), Usage: memory},
		Disks:    []models.Disk{{Mountpoint: "/", Device: "/dev/sda1", Total: 1000, Used: int64(disk * 10), Usage: disk}},
	}
}

// A memory alert's recovery window is continuous healthy evidence. When the
// agent's reporting lease expires, the monitor hands the host to
// HandleHostOffline; the healthy run measured before the silence must not
// count the silence itself, so the first report afterwards restarts it.
func TestHostMetricRecoveryWindowRestartsAfterReportingLeaseExpires(t *testing.T) {
	t.Parallel()
	m, clock := newMetricStatusTestManager(t)
	m.mu.Lock()
	m.config.AgentDefaults = ThresholdConfig{Memory: &HysteresisThreshold{Trigger: 85, Clear: 80}}
	m.mu.Unlock()
	alertID := canonicalMetricStateID(hostResourceID("gap-host"), "memory")

	m.CheckHost(hostTelemetryGapSample(99, 10, 10))
	testRequireActiveAlert(t, m, alertID)

	clock.advance(30 * time.Second)
	m.CheckHost(hostTelemetryGapSample(50, 10, 10)) // recovery run starts
	testRequireActiveAlert(t, m, alertID)

	// Ten silent minutes: the lease expires and the offline path runs.
	clock.advance(10 * time.Minute)
	offline := hostTelemetryGapSample(50, 10, 10)
	offline.Status = "offline"
	m.HandleHostOffline(offline)

	clock.advance(30 * time.Second)
	m.CheckHost(hostTelemetryGapSample(50, 10, 10))
	alert := testRequireActiveAlert(t, m, alertID)
	if alert.MetricStatus == nil || alert.MetricStatus.RecoveryElapsedSeconds != 0 {
		t.Fatalf("recovery after the gap = %+v, want a restarted healthy run", alert.MetricStatus)
	}

	clock.advance(4*time.Minute + 59*time.Second)
	m.CheckHost(hostTelemetryGapSample(50, 10, 10))
	testRequireActiveAlert(t, m, alertID)

	clock.advance(time.Second)
	m.CheckHost(hostTelemetryGapSample(50, 10, 10))
	assertAlertMissing(t, m, alertID)
}

// A sustained-for delay is continuous breaching evidence too. CPU and filesystem
// runs pending before the lease expired must not open on the first report after
// it merely because the silence pushed wall time past the delay.
func TestHostMetricSustainedForRunRestartsAfterReportingLeaseExpires(t *testing.T) {
	t.Parallel()
	m, clock := newMetricStatusTestManager(t)
	m.mu.Lock()
	m.config.AgentDefaults = ThresholdConfig{
		CPU:  &HysteresisThreshold{Trigger: 80, Clear: 70},
		Disk: &HysteresisThreshold{Trigger: 80, Clear: 70},
	}
	m.config.MetricTimeThresholds = map[string]map[string]int{"all": {"cpu": 120, "disk": 120}}
	m.mu.Unlock()
	host := hostTelemetryGapSample(10, 95, 95)
	diskResourceID, _ := hostDiskResourceID(host, host.Disks[0])
	cpuID := canonicalMetricStateID(hostResourceID("gap-host"), "cpu")
	diskID := canonicalMetricStateID(diskResourceID, "disk")

	m.CheckHost(host) // both runs start pending
	assertAlertMissing(t, m, cpuID)
	assertAlertMissing(t, m, diskID)

	clock.advance(10 * time.Minute)
	offline := hostTelemetryGapSample(10, 95, 95)
	offline.Status = "offline"
	m.HandleHostOffline(offline)

	clock.advance(30 * time.Second)
	m.CheckHost(hostTelemetryGapSample(10, 95, 95)) // fresh runs start
	assertAlertMissing(t, m, cpuID)
	assertAlertMissing(t, m, diskID)

	clock.advance(119 * time.Second)
	m.CheckHost(hostTelemetryGapSample(10, 95, 95))
	assertAlertMissing(t, m, cpuID)
	assertAlertMissing(t, m, diskID)

	clock.advance(time.Second)
	m.CheckHost(hostTelemetryGapSample(10, 95, 95))
	testRequireActiveAlert(t, m, cpuID)
	testRequireActiveAlert(t, m, diskID)
}
