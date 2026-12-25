package alerts

import (
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/models"
)

func dockerTelemetryGapSample(cpu, memory, disk float64) models.DockerHost {
	return models.DockerHost{
		ID: "gap-docker", AgentID: "gap-agent", Hostname: "gap-docker", DisplayName: "Gap docker", Status: "online", CPUs: 1,
		Containers: []models.DockerContainer{{
			ID: "c0ffee000001", Name: "web", State: "running",
			CPUPercent: cpu, MemoryPercent: memory, MemoryUsage: int64(memory * 10), MemoryLimit: 1000,
			RootFilesystemBytes: 1000, WritableLayerBytes: int64(disk * 10),
		}},
	}
}

func dockerTelemetryGapOffline(cpu, memory, disk float64) models.DockerHost {
	host := dockerTelemetryGapSample(cpu, memory, disk)
	host.Status = "offline"
	return host
}

// A container memory alert's recovery window is continuous healthy evidence.
// When the Docker agent's reporting lease expires, the monitor hands the host to
// HandleDockerHostOffline. The healthy run measured before the silence must not
// count the silence, whether or not Docker host offline alerts are enabled.
func TestDockerContainerRecoveryWindowRestartsAfterReportingLeaseExpires(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name   string
		policy func(*AlertConfig)
	}{
		{name: "offline alerts enabled", policy: func(*AlertConfig) {}},
		{name: "all docker host offline alerts disabled", policy: func(c *AlertConfig) { c.DisableAllDockerHostsOffline = true }},
		{name: "host connectivity disabled", policy: func(c *AlertConfig) {
			c.Overrides = map[string]ThresholdConfig{"gap-docker": {DisableConnectivity: true}}
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			m, clock := newMetricStatusTestManager(t)
			m.mu.Lock()
			m.config.DockerDefaults.Memory = HysteresisThreshold{Trigger: 85, Clear: 80}
			tc.policy(&m.config)
			m.mu.Unlock()
			resourceID := DockerContainerResourceID("gap-docker", "c0ffee000001", "web")
			alertID := canonicalMetricStateID(resourceID, "memory")

			// Critical evidence bypasses the default memory activation delay.
			m.CheckDockerHost(dockerTelemetryGapSample(10, 99, 10))
			testRequireActiveAlert(t, m, alertID)

			clock.advance(30 * time.Second)
			m.CheckDockerHost(dockerTelemetryGapSample(10, 50, 10)) // recovery run starts
			testRequireActiveAlert(t, m, alertID)

			// Ten silent minutes: the lease expires and the offline path runs once,
			// below the connectivity confirmation floor.
			clock.advance(10 * time.Minute)
			m.HandleDockerHostOffline(dockerTelemetryGapOffline(10, 50, 10))

			clock.advance(30 * time.Second)
			m.CheckDockerHost(dockerTelemetryGapSample(10, 50, 10))
			alert := testRequireActiveAlert(t, m, alertID)
			if alert.MetricStatus == nil || alert.MetricStatus.RecoveryElapsedSeconds != 0 {
				t.Fatalf("recovery after the gap = %+v, want a restarted healthy run", alert.MetricStatus)
			}

			clock.advance(4*time.Minute + 59*time.Second)
			m.CheckDockerHost(dockerTelemetryGapSample(10, 50, 10))
			testRequireActiveAlert(t, m, alertID)

			clock.advance(time.Second)
			m.CheckDockerHost(dockerTelemetryGapSample(10, 50, 10))
			assertAlertMissing(t, m, alertID)
		})
	}
}

// A sustained-for delay is continuous breaching evidence too. Container CPU and
// disk runs pending before the lease expired must not open on the first report
// after it merely because the silence pushed wall time past the delay.
func TestDockerContainerSustainedForRunRestartsAfterReportingLeaseExpires(t *testing.T) {
	t.Parallel()
	for name, silent := range map[string]func(*Manager, models.DockerHost){
		"offline": (*Manager).HandleDockerHostOffline,
		"awaited": (*Manager).HandleDockerHostAwaited,
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			m, clock := newMetricStatusTestManager(t)
			m.mu.Lock()
			m.config.DockerDefaults.CPU = HysteresisThreshold{Trigger: 80, Clear: 70}
			m.config.DockerDefaults.Disk = HysteresisThreshold{Trigger: 80, Clear: 70}
			m.config.MetricTimeThresholds = map[string]map[string]int{"all": {"cpu": 120, "disk": 120}}
			m.config.DisableAllDockerHostsOffline = true
			m.mu.Unlock()
			resourceID := DockerContainerResourceID("gap-docker", "c0ffee000001", "web")
			cpuID := canonicalMetricStateID(resourceID, "cpu")
			diskID := canonicalMetricStateID(resourceID, "disk")

			m.CheckDockerHost(dockerTelemetryGapSample(95, 10, 95)) // both runs start pending
			assertAlertMissing(t, m, cpuID)
			assertAlertMissing(t, m, diskID)

			clock.advance(10 * time.Minute)
			silent(m, dockerTelemetryGapOffline(95, 10, 95))

			clock.advance(30 * time.Second)
			m.CheckDockerHost(dockerTelemetryGapSample(95, 10, 95)) // fresh runs start
			assertAlertMissing(t, m, cpuID)
			assertAlertMissing(t, m, diskID)

			clock.advance(119 * time.Second)
			m.CheckDockerHost(dockerTelemetryGapSample(95, 10, 95))
			assertAlertMissing(t, m, cpuID)
			assertAlertMissing(t, m, diskID)

			clock.advance(time.Second)
			m.CheckDockerHost(dockerTelemetryGapSample(95, 10, 95))
			testRequireActiveAlert(t, m, cpuID)
			testRequireActiveAlert(t, m, diskID)
		})
	}
}
